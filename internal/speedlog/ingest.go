package speedlog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"
)

// IngestSocket is where the API listens for the speed-test service's
// results (a systemd RuntimeDirectory of the API unit). Only the speed-test
// service (an unprivileged process on the UE pools' gateways, which has no
// database access) connects to it.
const IngestSocket = "/run/easyopen5gs-api/speedtest.sock"

// IngestHandler is the HTTP side of the ingest socket: POST /ingest with a
// Report as JSON. It answers {"id": n}; id 0 means an aborted test that was
// not stored.
func IngestHandler(svc *Service) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /ingest", func(w http.ResponseWriter, r *http.Request) {
		var rep Report
		dec := json.NewDecoder(io.LimitReader(r.Body, 128<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&rep); err != nil {
			http.Error(w, "invalid", http.StatusUnprocessableEntity)
			return
		}
		res, err := svc.Ingest(r.Context(), rep)
		var id uint64
		status := http.StatusCreated
		switch {
		case err == nil:
			id = res.ID
		case errors.Is(err, ErrAborted):
			status = http.StatusAccepted
		case errors.Is(err, ErrInvalid):
			http.Error(w, "invalid", http.StatusUnprocessableEntity)
			return
		case errors.Is(err, ErrNotAllowed):
			http.Error(w, "not allowed", http.StatusForbidden)
			return
		case errors.Is(err, ErrRateLimited):
			http.Error(w, "too many results", http.StatusTooManyRequests)
			return
		default:
			http.Error(w, "storage error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]uint64{"id": id})
	})
	return mux
}

// ServeIngest listens on the Unix socket at path until ctx ends. The socket
// is world-writable: its only client is the speed-test service, whose
// DynamicUser changes with each start; what it forwards is validated (UE
// pools only, rate limited) either way.
func ServeIngest(ctx context.Context, path string, svc *Service) error {
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if err := os.Chmod(path, 0o666); err != nil {
		_ = ln.Close()
		return err
	}
	srv := &http.Server{Handler: IngestHandler(svc), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		MaxHeaderBytes: 8 << 10}
	go func() {
		<-ctx.Done()
		sc, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(sc)
	}()
	err = srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Client status errors.
var (
	ErrRejected = errors.New("speedlog: the API rejected the result")
)

// Post sends a report to the API's ingest socket and returns the new
// result's ID (0: an aborted test, not stored). A rejection returns an error
// that wraps the matching ErrInvalid, ErrNotAllowed or ErrRateLimited.
func Post(ctx context.Context, socket string, rep Report) (uint64, error) {
	body, err := json.Marshal(rep)
	if err != nil {
		return 0, err
	}
	hc := &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		}, DisableKeepAlives: true}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://ingest/ingest", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusCreated, http.StatusAccepted:
		var out struct {
			ID uint64 `json:"id"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&out); err != nil {
			return 0, err
		}
		return out.ID, nil
	case http.StatusUnprocessableEntity:
		return 0, ErrInvalid
	case http.StatusForbidden:
		return 0, ErrNotAllowed
	case http.StatusTooManyRequests:
		return 0, ErrRateLimited
	}
	return 0, fmt.Errorf("%w: status %d", ErrRejected, resp.StatusCode)
}
