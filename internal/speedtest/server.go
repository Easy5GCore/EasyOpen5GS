// Package speedtest is the speed-test service of the core: the LibreSpeed web
// client (ui/, LGPL-3.0, see ui/NOTICE.txt) and a small Go implementation of
// the endpoints it calls. It serves the UE pools' gateway addresses so a
// phone types http://<gateway> and measures its radio and core path. The page's
// telemetry post (backend/results) is forwarded to the API, which stores the
// result (internal/speedlog); this process has no database.
//
// It is run by systemd as "easyopen5gs-agent speedtest <ip:port>...".
package speedtest

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/speedlog"
)

//go:embed ui
var uiFS embed.FS

const (
	// DefaultPort is the port phones reach without typing one.
	DefaultPort = 80
	// MaxChunkMiB caps one download request (the client's ckSize), as the
	// upstream backend does. The client aborts the request when its time is up.
	MaxChunkMiB = 1024
	// defaultChunkMiB is the upstream default when ckSize is absent or invalid.
	defaultChunkMiB = 4
	// garbageBytes is the pre-generated random block a download streams from
	// (shared, read-only): random data a compressing path cannot shrink, with
	// no per-request generation cost.
	garbageBytes = 4 << 20
	// sinkBuf is the read buffer of the upload sink: large, so a fast upload
	// takes few reads.
	sinkBuf = 256 << 10
)

// Server is the HTTP side of the speed test.
type Server struct {
	garbage []byte
	sinks   sync.Pool
	static  http.Handler
	times   timings
	index   []byte // index.html with the plan's test parameters injected
	logOff  bool   // results are not kept (the plan's log_disabled)
	// Report forwards a finished test to the API (nil: results are not kept)
	// and returns the new result's ID.
	Report func(ctx context.Context, rep speedlog.Report) (uint64, error)
	// Whois looks up a client address's access and cell through the API (nil:
	// the page shows just the address). It never returns the subscriber.
	Whois func(ctx context.Context, ip string) (speedlog.Whois, error)
}

// New returns a Server with its random block generated.
func New() (*Server, error) {
	g := make([]byte, garbageBytes)
	if _, err := rand.Read(g); err != nil {
		return nil, fmt.Errorf("speedtest: random data: %w", err)
	}
	sub, err := fs.Sub(uiFS, "ui")
	if err != nil {
		return nil, err
	}
	page, err := fs.ReadFile(sub, "index.html")
	if err != nil {
		return nil, err
	}
	s := &Server{garbage: g, static: http.FileServer(http.FS(sub)), index: page}
	s.sinks.New = func() any { b := make([]byte, sinkBuf); return &b }
	return s, nil
}

func noStore(h http.Header) {
	h.Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	h.Add("Cache-Control", "post-check=0, pre-check=0")
	h.Set("Pragma", "no-cache")
}

// endpoint maps a request path to one of the client's endpoints: the client
// asks for backend/empty.php, backend/garbage.php and backend/getIP.php (and
// the same names without the .php or the backend/ directory are accepted).
func endpoint(path string) string {
	p := strings.TrimPrefix(path, "/")
	p = strings.TrimPrefix(p, "backend/")
	p = strings.TrimSuffix(p, ".php")
	switch strings.ToLower(p) {
	case "empty":
		return "empty"
	case "garbage":
		return "garbage"
	case "getip":
		return "getip"
	case "rat":
		return "rat"
	case "results", "results/telemetry":
		return "results"
	}
	return ""
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch endpoint(r.URL.Path) {
	case "empty":
		s.empty(w, r)
	case "garbage":
		s.download(w, r)
	case "getip":
		s.getIP(w, r)
	case "rat":
		s.rat(w, r)
	case "results":
		s.results(w, r)
	default:
		if p := r.URL.Path; p == "/" || p == "/index.html" {
			s.page(w)
			return
		}
		s.static.ServeHTTP(w, r)
	}
}

// page serves index.html with the plan's test parameters (SetParams).
func (s *Server) page(w http.ResponseWriter) {
	noStore(w.Header())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(s.index)
}

// paramMarker is where index.html takes the plan's test parameters.
const paramMarker = "//EASYOPEN5GS_PARAMS"

// paramKinds are the LibreSpeed parameters the plan sets (core.SpeedTestParams)
// and whether each is an integer or a number.
var paramKinds = map[string]bool{
	"time_dl_max": true, "time_ul_max": true, "xhr_dlMultistream": true, "xhr_ulMultistream": true,
	"count_ping": true, "garbagePhp_chunkSize": true, "overheadCompensationFactor": false, "telemetry_level": true,
}

// SetParams injects "name=value" test parameters into the page as
// setParameter calls (before the page's own telemetry settings, so the plan's
// telemetry_level=0 wins). Unknown names and non-numeric values are errors:
// the page is never built from free text.
func (s *Server) SetParams(pairs []string) error {
	var js strings.Builder
	for _, kv := range pairs {
		k, v, ok := strings.Cut(kv, "=")
		isInt, known := paramKinds[k]
		if !ok || !known {
			return fmt.Errorf("speedtest: unknown parameter %q", kv)
		}
		if isInt {
			if _, err := strconv.Atoi(v); err != nil {
				return fmt.Errorf("speedtest: parameter %s: %q is not an integer", k, v)
			}
		} else if _, err := strconv.ParseFloat(v, 64); err != nil {
			return fmt.Errorf("speedtest: parameter %s: %q is not a number", k, v)
		}
		if k == "telemetry_level" && v == "0" {
			s.logOff = true
			continue // handled below: the page's own telemetry lines are replaced
		}
		fmt.Fprintf(&js, "s.setParameter(%q,%s);\n", k, v)
	}
	page := string(s.index)
	if s.logOff {
		page = strings.Replace(page, `s.setParameter("telemetry_level","full");`, `s.setParameter("telemetry_level",0);`, 1)
	}
	if !strings.Contains(page, paramMarker) {
		return errors.New("speedtest: index.html has no parameter marker")
	}
	s.index = []byte(strings.Replace(page, paramMarker, js.String(), 1))
	return nil
}

// empty is the upload sink and the ping target: it reads and drops the body
// (any method) and answers with nothing.
func (s *Server) empty(w http.ResponseWriter, r *http.Request) {
	noStore(w.Header())
	start := s.times.clock()
	ip := clientHost(r)
	defer func(p phase) { s.times.record(ip, p, start) }(requestPhase(r))
	if r.Body != nil {
		bp := s.sinks.Get().(*[]byte)
		_, _ = io.CopyBuffer(io.Discard, struct{ io.Reader }{r.Body}, *bp)
		s.sinks.Put(bp)
	}
	w.Header().Set("Content-Length", "0")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
}

// ChunkMiB is the download size a request asks for (ckSize, MiB).
func ChunkMiB(q string) int {
	n, err := strconv.Atoi(q)
	if err != nil || n < 1 {
		return defaultChunkMiB
	}
	return min(n, MaxChunkMiB)
}

// download streams ckSize MiB of random data as fast as the connection takes
// it: no sleeps, big writes from the shared block.
func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	n := ChunkMiB(r.URL.Query().Get("ckSize"))
	start, ip := s.times.clock(), clientHost(r)
	defer func() { s.times.record(ip, phaseDown, start) }()
	h := w.Header()
	noStore(h)
	h.Set("Content-Description", "File Transfer")
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", "attachment; filename=random.dat")
	h.Set("Content-Transfer-Encoding", "binary")
	h.Set("Content-Length", strconv.FormatInt(int64(n)<<20, 10))
	w.WriteHeader(http.StatusOK)
	for left := int64(n) << 20; left > 0; {
		chunk := s.garbage
		if int64(len(chunk)) > left {
			chunk = chunk[:left]
		}
		if _, err := w.Write(chunk); err != nil {
			return // the client stopped (its test time is up)
		}
		left -= int64(len(chunk))
	}
}

// getIP answers the client's address as plain text (the client shows it).
func (s *Server) getIP(w http.ResponseWriter, r *http.Request) {
	noStore(w.Header())
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	host := clientHost(r)
	s.times.restart(host) // the page asks first: a new test begins
	// The access the phone is on as the test begins; the page shows it (rat)
	// and the result keeps it next to the access when the test ends.
	s.lookup(r.Context(), host)
	_, _ = io.WriteString(w, host)
}

// lookupBudget bounds the access lookup: the page waits for its address.
const lookupBudget = 2 * time.Second

// lookup asks for the client's access and keeps the answer for the running
// test. A failed lookup keeps nothing (the page shows just the address).
func (s *Server) lookup(ctx context.Context, host string) (speedlog.Whois, bool) {
	if s.Whois == nil {
		return speedlog.Whois{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, lookupBudget)
	defer cancel()
	w, err := s.Whois(ctx, host)
	if err != nil {
		return speedlog.Whois{}, false
	}
	s.times.setStart(host, w)
	return w, true
}

// rat answers the page what is known about its own phone: the access and the
// cell, as looked up when the test began (JSON, no subscriber identity). An
// empty object when nothing is known.
func (s *Server) rat(w http.ResponseWriter, r *http.Request) {
	noStore(w.Header())
	w.Header().Set("Content-Type", "application/json")
	host := clientHost(r)
	who := s.times.start(host)
	if who == nil {
		if l, ok := s.lookup(r.Context(), host); ok {
			who = &l
		}
	}
	if who == nil || !who.Known {
		_ = json.NewEncoder(w).Encode(ratAnswer{Whois: speedlog.Whois{}, IP: host})
		return
	}
	_ = json.NewEncoder(w).Encode(ratAnswer{Whois: *who, IP: host})
}

// ratAnswer is the body of backend/rat: what the core knows about the
// client's session, plus the address the server saw it connect from (the
// phone's IP, which the page shows whether or not the core knows it).
type ratAnswer struct {
	speedlog.Whois
	IP string `json:"ip"`
}

// clientHost is the request's client address without port or zone.
func clientHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if i := strings.IndexByte(host, '%'); i >= 0 {
		host = host[:i]
	}
	return host
}

// maxReportBytes caps a telemetry post (the page's log is a few KiB).
const maxReportBytes = 96 << 10

// results takes the page's telemetry post (LibreSpeed: dl, ul, ping, jitter,
// log, as a form) and forwards it with what only the server knows: the
// client's address (never the page's own claim), the address it connected to
// and its User-Agent. The API validates and stores it.
func (s *Server) results(w http.ResponseWriter, r *http.Request) {
	noStore(w.Header())
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if s.Report == nil || s.logOff {
		http.Error(w, "results are not kept", http.StatusServiceUnavailable)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxReportBytes)
	if err := r.ParseMultipartForm(maxReportBytes); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	if r.MultipartForm == nil { // urlencoded fallback of the page
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
	}
	host := clientHost(r)
	server := ""
	if a, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		server = a.String()
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	dl, ul, ping, startRAT := s.times.take(host)
	id, err := s.Report(ctx, speedlog.Report{ClientIP: host, ServerAddr: server, UserAgent: r.UserAgent(),
		DownPhaseMs: dl, UpPhaseMs: ul, PingPhaseMs: ping, RATStart: startRAT,
		Down: r.FormValue("dl"), Up: r.FormValue("ul"), Ping: r.FormValue("ping"), Jitter: r.FormValue("jitter"), Log: r.FormValue("log")})
	switch {
	case err == nil:
	case errors.Is(err, speedlog.ErrInvalid):
		http.Error(w, "invalid result", http.StatusUnprocessableEntity)
		return
	case errors.Is(err, speedlog.ErrNotAllowed):
		http.Error(w, "not allowed", http.StatusForbidden)
		return
	case errors.Is(err, speedlog.ErrRateLimited):
		http.Error(w, "too many results", http.StatusTooManyRequests)
		return
	default:
		http.Error(w, "result not stored", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = fmt.Fprintf(w, "id %d", id)
}

// Serve serves s on every address ("ip:port") until ctx ends. A listener is
// bound even while its address does not exist yet (IP_FREEBIND), so the
// service starts before the UPF's tunnel has its gateways. It returns the
// first listener error, or nil after a clean shutdown.
func Serve(ctx context.Context, s *Server, addrs []string) error {
	if len(addrs) == 0 {
		return errors.New("speedtest: no address to listen on")
	}
	var lns []net.Listener
	for _, a := range addrs {
		ln, err := Listen(ctx, a)
		if err != nil {
			for _, l := range lns {
				_ = l.Close()
			}
			return err
		}
		lns = append(lns, ln)
	}
	srv := &http.Server{
		Handler: s,
		// No read or write timeout: a download or upload runs for as long as
		// the client's test does. Idle connections are dropped.
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	errc := make(chan error, len(lns))
	for _, ln := range lns {
		go func() { errc <- srv.Serve(ln) }()
	}
	select {
	case <-ctx.Done():
		sc, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(sc)
		_ = srv.Close()
		return nil
	case err := <-errc:
		_ = srv.Close()
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// Command runs the service: args are "-set name=value" test parameters (any
// number, first) and then the listen addresses (ip:port).
func Command(ctx context.Context, args []string) error {
	s, err := New()
	if err != nil {
		return err
	}
	var params []string
	for len(args) >= 2 && args[0] == "-set" {
		params, args = append(params, args[1]), args[2:]
	}
	if err := s.SetParams(params); err != nil {
		return err
	}
	sock := os.Getenv("EASYOPEN5GS_SPEEDTEST_INGEST")
	if sock == "" {
		sock = speedlog.IngestSocket
	}
	s.Report = func(ctx context.Context, rep speedlog.Report) (uint64, error) { return speedlog.Post(ctx, sock, rep) }
	s.Whois = func(ctx context.Context, ip string) (speedlog.Whois, error) { return speedlog.Lookup(ctx, sock, ip) }
	return Serve(ctx, s, args)
}
