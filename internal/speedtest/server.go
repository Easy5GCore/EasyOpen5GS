// Package speedtest is the speed-test service of the core: the LibreSpeed web
// client (ui/, LGPL-3.0, see ui/NOTICE.txt) and a small Go implementation of
// the three endpoints it calls. It serves the UE pools' gateway addresses so a
// phone types http://<gateway> and measures its radio and core path; nothing
// is stored (no telemetry, no results).
//
// It is run by systemd as "easyopen5gs-agent speedtest <ip:port>...".
package speedtest

import (
	"context"
	"crypto/rand"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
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
	s := &Server{garbage: g, static: http.FileServer(http.FS(sub))}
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
	default:
		s.static.ServeHTTP(w, r)
	}
}

// empty is the upload sink and the ping target: it reads and drops the body
// (any method) and answers with nothing.
func (s *Server) empty(w http.ResponseWriter, r *http.Request) {
	noStore(w.Header())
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
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if i := strings.IndexByte(host, '%'); i >= 0 {
		host = host[:i]
	}
	_, _ = io.WriteString(w, host)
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

// Command runs the service: args are the listen addresses (ip:port).
func Command(ctx context.Context, args []string) error {
	s, err := New()
	if err != nil {
		return err
	}
	return Serve(ctx, s, args)
}
