package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// StandbyHandler is the whole API of a standby node: the database is a
// read-only replica, so there are no sessions and nothing may write. It
// serves the web UI (whose standby page is shown when GET /api/v1/ha/role says
// this node is not active), /healthz, GET /api/v1/ha/role and the read-only
// GET /api/v1/ha/status, both without a sign-in (neither holds a secret).
// Every other /api/ path answers 503 with the code ha.standby.
func (s *Server) StandbyHandler() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(s.securityHeaders)
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("ok\n"))
	})
	writeJSON := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(v)
	}
	r.Get("/api/v1/ha/role", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, haRoleInfo(s.d.HA)) })
	r.Get("/api/v1/ha/status", func(w http.ResponseWriter, req *http.Request) {
		writeJSON(w, haStatusBody(req.Context(), s.d.HA))
	})
	static := s.staticHandler()
	r.NotFound(func(w http.ResponseWriter, req *http.Request) {
		if strings.HasPrefix(req.URL.Path, "/api/") {
			writeProblem(w, problem(http.StatusServiceUnavailable, "ha.standby",
				"this node is the standby of a high-availability pair: use the active node"))
			return
		}
		static.ServeHTTP(w, req)
	})
	return r
}
