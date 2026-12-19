package iperflog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/speedlog"
)

// IngestSocket is where the API listens for the iperf3 service's messages (a
// systemd RuntimeDirectory of the API unit, next to the speed test's).
const IngestSocket = "/run/easyopen5gs-api/iperf3.sock"

// IngestHandler is the HTTP side of the ingest socket: POST /ingest with a
// Message as JSON. It answers {"id": n} (the stored result's ID for an end
// message, 0 otherwise).
func IngestHandler(svc *Service) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /ingest", func(w http.ResponseWriter, r *http.Request) {
		var m Message
		dec := json.NewDecoder(io.LimitReader(r.Body, 2<<20))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&m); err != nil {
			http.Error(w, "invalid", http.StatusUnprocessableEntity)
			return
		}
		id, err := svc.Handle(r.Context(), m)
		switch {
		case err == nil:
		case errors.Is(err, ErrInvalid):
			http.Error(w, "invalid", http.StatusUnprocessableEntity)
			return
		case errors.Is(err, ErrNotAllowed):
			http.Error(w, "not allowed", http.StatusForbidden)
			return
		default:
			http.Error(w, "storage error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]uint64{"id": id})
	})
	return mux
}

// ServeIngest listens on the Unix socket at path until ctx ends.
func ServeIngest(ctx context.Context, path string, svc *Service) error {
	return speedlog.ServeHandler(ctx, path, IngestHandler(svc))
}

// Post sends a message to the API's ingest socket and returns the new
// result's ID (0 for anything but an end message).
func Post(ctx context.Context, socket string, m Message) (uint64, error) {
	status, body, err := speedlog.PostJSON(ctx, socket, "/ingest", m, 15*time.Second)
	if err != nil {
		return 0, err
	}
	switch status {
	case http.StatusCreated:
		var out struct {
			ID uint64 `json:"id"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			return 0, err
		}
		return out.ID, nil
	case http.StatusUnprocessableEntity:
		return 0, ErrInvalid
	case http.StatusForbidden:
		return 0, ErrNotAllowed
	}
	return 0, fmt.Errorf("iperflog: the API rejected the message: status %d", status)
}
