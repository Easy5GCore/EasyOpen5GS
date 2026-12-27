package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
)

// itemsAgent answers the agent's mock restore calls and records the ids it is asked for.
func itemsAgent(t *testing.T, ids *[]string) *agentapi.Client {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "a.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/backup/items", func(w http.ResponseWriter, r *http.Request) {
		var req agentapi.MockItemRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = json.NewEncoder(w).Encode(agentapi.MockItems{Stage: req.Stage, Items: []agentapi.MockItem{{ID: "f:/etc/open5gs/amf.yaml", Group: "files", Kind: "file", Name: "/etc/open5gs/amf.yaml", Status: "changed", Diffable: true, Summary: "1 lines differ"}}})
	})
	mux.HandleFunc("POST /v1/backup/item", func(w http.ResponseWriter, r *http.Request) {
		var req agentapi.MockItemRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		*ids = append(*ids, req.Stage+"|"+req.ID)
		_ = json.NewEncoder(w).Encode(agentapi.MockItemDetail{ID: req.ID, Name: req.ID, Language: "yaml", Current: "a", Backup: "b"})
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return agentapi.NewClient(sock)
}

func TestMockRestoreItemEndpoints(t *testing.T) {
	var ids []string
	s := &Server{d: Deps{Log: slog.New(slog.DiscardHandler), Agent: itemsAgent(t, &ids)}}
	var perms []auth.Permission
	r := chi.NewRouter()
	r.Route("/api/v1", func(ar chi.Router) {
		ar.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				p := &auth.Principal{UserID: 1, Username: "pat", Permissions: map[auth.Permission]bool{}}
				for _, x := range perms {
					p.Permissions[x] = true
				}
				next.ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), principalKey, p)))
			})
		})
		s.api = humachi.New(ar, huma.DefaultConfig("t", "1"))
		s.registerBackup()
	})
	get := func(p string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, p, nil))
		return w
	}
	if w := get("/api/v1/backups/full/inspect/st1/items"); w.Code != http.StatusForbidden {
		t.Errorf("without backup.full: %d", w.Code)
	}
	perms = []auth.Permission{auth.PermBackupFull}
	w := get("/api/v1/backups/full/inspect/st1/items")
	var list agentapi.MockItems
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &list) != nil || list.Stage != "st1" || len(list.Items) != 1 {
		t.Fatalf("items: %d %s", w.Code, w.Body)
	}
	// An id holds slashes (and may hold spaces, colons and %): it arrives intact either way.
	for _, id := range []string{"f:/etc/open5gs/amf.yaml", "f:/etc/open5gs/hnet/curve25519-1.key", "db:easyopen5gs:users", "f:/etc/a b/c.conf"} {
		ids = nil
		w := get("/api/v1/backups/full/inspect/st1/items/" + url.PathEscape(id))
		var d agentapi.MockItemDetail
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &d) != nil || d.ID != id || len(ids) != 1 || ids[0] != "st1|"+id {
			t.Errorf("id %q: %d %s asked %v", id, w.Code, w.Body, ids)
		}
		_, _ = io.Discard.Write(nil)
	}
}
