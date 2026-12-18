package agent

import (
	"context"
	"net/http"
	"time"

	"github.com/paulmataruso/easyopen5gs/internal/agentapi"
	"github.com/paulmataruso/easyopen5gs/internal/ranblock"
)

// hostRunner runs nft and systemctl for the radio block.
type hostRunner struct{}

func (hostRunner) Run(ctx context.Context, name string, args ...string) (string, error) {
	return run(ctx, name, args...)
}

func (s *Server) handleRANBlockGet(w http.ResponseWriter, r *http.Request) {
	st, err := s.block.Status(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed", err)
		return
	}
	writeJSON(w, st)
}

func (s *Server) handleRANBlockSet(w http.ResponseWriter, r *http.Request) {
	var req agentapi.RANBlockRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	st, err := s.block.Set(ctx, ranblock.Request{G4: req.G4, G5: req.G5}, req.By)
	if err != nil {
		// The state is returned with the error: the block may be in force.
		s.log.Error("radio block", "err", err)
		writeErr(w, http.StatusInternalServerError, "failed", err)
		return
	}
	s.log.Info("radio block changed", "4g", st.G4.Blocked, "5g", st.G5.Blocked, "by", req.By)
	writeJSON(w, st)
}
