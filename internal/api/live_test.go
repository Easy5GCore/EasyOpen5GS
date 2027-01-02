package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
)

// Every status topic serves a GET the API really has, and no status topic
// is slower than 5 s.
func TestLiveTopicsAreRealGETs(t *testing.T) {
	spec, err := OpenAPISpec()
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(spec, &doc); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, tp := range LiveTopics {
		if !strings.HasPrefix(tp.Name, "status:") || seen[tp.Name] {
			t.Errorf("bad or repeated topic name %q", tp.Name)
		}
		seen[tp.Name] = true
		if tp.Period > 5*time.Second {
			t.Errorf("%s: period %v is above 5 s", tp.Name, tp.Period)
		}
		path, _, _ := strings.Cut(tp.Path, "?")
		if _, ok := doc.Paths[path]["get"]; !ok {
			t.Errorf("%s: GET %s is not in the API", tp.Name, path)
		}
	}
}

func TestLiveTopicPermissions(t *testing.T) {
	viewer := &auth.Principal{Permissions: map[auth.Permission]bool{auth.PermConfigRead: true}}
	if !liveTopicAllowed(viewer, "status:core") {
		t.Error("config.read must allow status:core")
	}
	if liveTopicAllowed(viewer, "status:ran") {
		t.Error("status:ran carries UEs: it needs subscribers.read too")
	}
	if liveTopicAllowed(viewer, "status:ha") {
		t.Error("status:ha needs ha.read")
	}
	if liveTopicAllowed(viewer, "status:nope") || liveTopicAllowed(nil, "status:core") {
		t.Error("unknown topics and anonymous clients are denied")
	}
	if !topicAllowed(viewer, "status:core") {
		t.Error("topicAllowed must route status:* to the live table")
	}
	if !liveTopicAllowed(&auth.Principal{}, "status:owner") {
		t.Error("status:owner has no permission, like GET /owner")
	}
}

func TestInternalPrincipalHoldsEveryPermission(t *testing.T) {
	p := internalPrincipal()
	for _, a := range auth.AllPermissions {
		if !p.Can(a.Name) {
			t.Errorf("internal principal lacks %s", a.Name)
		}
	}
}

// A producer's request passes sign-in through the private context key; the
// same request without it does not.
func TestLiveProducerPassesAuthOnlyInProcess(t *testing.T) {
	s := NewServer(Deps{Log: slog.Default()})
	h := s.Handler()
	get := func(ctx context.Context) int {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/ha/cluster", nil).WithContext(ctx)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if c := get(context.Background()); c != http.StatusUnauthorized {
		t.Fatalf("anonymous GET /ha/cluster: %d", c)
	}
	if c := get(context.WithValue(context.Background(), liveInternalKey{}, true)); c == http.StatusUnauthorized || c == http.StatusForbidden {
		t.Fatalf("in-process GET /ha/cluster refused: %d", c)
	}
}
