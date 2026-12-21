package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/appconfig"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/ha"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hajoin"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hapair"
)

// fakeVerifier knows admin / pw.
type fakeVerifier struct{ calls int }

func (f *fakeVerifier) Verify(_ context.Context, user, pw, _, _ string, perm auth.Permission) (*auth.Principal, error) {
	f.calls++
	if user != "admin" || pw != "pw" || perm != auth.PermHAWrite {
		return nil, auth.ErrInvalidCredentials
	}
	return &auth.Principal{UserID: 1, Username: "admin"}, nil
}

// leaveAgent answers POST /v1/ha/leave with progress (and records the requests).
func leaveAgent(t *testing.T, progress hajoin.Progress, got *[]agentapi.HALeaveRequest) *agentapi.Client {
	t.Helper()
	var mu sync.Mutex
	sock := filepath.Join(t.TempDir(), "a.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/ha/leave", func(w http.ResponseWriter, r *http.Request) {
		var req agentapi.HALeaveRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		*got = append(*got, req)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(progress)
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return agentapi.NewClient(sock)
}

type leaveRig struct {
	h      http.Handler
	v      *fakeVerifier
	agent  []agentapi.HALeaveRequest
	audits []audit.Entry
	state  string
}

func newLeaveRig(t *testing.T, role ha.Role, progress hajoin.Progress) *leaveRig {
	t.Helper()
	var calls []string
	r := &leaveRig{v: &fakeVerifier{}, state: t.TempDir()}
	s := &Server{d: Deps{Log: slog.New(slog.DiscardHandler), HA: haFixture(t, role, &calls), StandbyAuth: r.v,
		Agent: leaveAgent(t, progress, &r.agent), Config: appconfig.Config{StateDir: r.state}}}
	s.onAudit = func(e audit.Entry) { r.audits = append(r.audits, e) }
	r.h = s.StandbyHandler()
	return r
}

func (r *leaveRig) token(t *testing.T) string {
	t.Helper()
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, httptest.NewRequest("GET", PathLeaveToken, nil))
	var out map[string]string
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out["csrf_token"]) != 64 {
		t.Fatalf("token: %d %s", w.Code, w.Body)
	}
	return out["csrf_token"]
}

func (r *leaveRig) post(body, token string, mod func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", PathLeave, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("X-CSRF-Token", token)
	}
	if mod != nil {
		mod(req)
	}
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	return w
}

const goodLeave = `{"username":"admin","password":"pw"}`

func TestStandbyLeaveCSRF(t *testing.T) {
	r := newLeaveRig(t, ha.RoleStandby, hajoin.Progress{State: hajoin.StateDone})
	tok := r.token(t)
	for name, tc := range map[string]struct {
		token string
		mod   func(*http.Request)
	}{
		"no token":           {"", nil},
		"unknown token":      {strings.Repeat("ab", 32), nil},
		"form post":          {tok, func(q *http.Request) { q.Header.Set("Content-Type", "application/x-www-form-urlencoded") }},
		"cross-site request": {tok, func(q *http.Request) { q.Header.Set("Origin", "https://evil.example") }},
	} {
		if w := r.post(goodLeave, tc.token, tc.mod); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "ha.csrf") {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if r.v.calls != 0 || len(r.agent) != 0 {
		t.Fatal("a request without a valid CSRF token reached the credential check")
	}
	// Each token works once.
	tok = r.token(t)
	if w := r.post(goodLeave, tok, nil); w.Code != 200 {
		t.Fatalf("leave: %d %s", w.Code, w.Body)
	}
	if w := r.post(goodLeave, tok, nil); w.Code != http.StatusForbidden {
		t.Errorf("a token used again: %d", w.Code)
	}
	// POST only.
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, httptest.NewRequest("GET", PathLeave, nil))
	if w.Code == 200 || len(r.agent) != 1 {
		t.Errorf("GET %s: %d", PathLeave, w.Code)
	}
}

func TestStandbyLeave(t *testing.T) {
	r := newLeaveRig(t, ha.RoleStandby, hajoin.Progress{State: hajoin.StateDone})
	// Wrong credentials: one generic answer, audited, the agent not asked.
	w := r.post(`{"username":"admin","password":"nope"}`, r.token(t), nil)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), auth.ErrInvalidCredentials.Error()) || len(r.agent) != 0 {
		t.Fatalf("bad password: %d %s", w.Code, w.Body)
	}
	// A forced leave needs the typed confirmation.
	if w := r.post(`{"username":"admin","password":"pw","force":true,"confirm":"yes"}`, r.token(t), nil); w.Code != http.StatusUnprocessableEntity || len(r.agent) != 0 {
		t.Fatalf("force, no phrase: %d %s", w.Code, w.Body)
	}
	if w := r.post(`{"username":"admin","password":"pw","force":true,"confirm":"Leave the pair"}`, r.token(t), nil); w.Code != 200 {
		t.Fatalf("forced leave: %d %s", w.Code, w.Body)
	}
	if len(r.agent) != 1 || !r.agent[0].Force || r.agent[0].DryRun {
		t.Fatalf("agent %+v", r.agent)
	}
	var actions []string
	for _, e := range r.audits {
		actions = append(actions, e.Action+"/"+e.Result)
	}
	if strings.Join(actions, ",") != "ha.leave.auth_failed/denied,ha.leave/success" {
		t.Errorf("audits %q", actions)
	}
	// Both are spooled for the audit log (the replica cannot take them).
	b, err := os.ReadFile(audit.SpoolPath(r.state))
	if err != nil || strings.Count(string(b), "\n") != 2 || strings.Contains(string(b), `"pw"`) {
		t.Errorf("spool: %v\n%s", err, b)
	}
}

func TestStandbyLeaveNeedsForce(t *testing.T) {
	r := newLeaveRig(t, ha.RoleStandby, hajoin.Progress{State: hajoin.StateFailed, Error: "step 1 (Check this node and the peer): " + hapair.ErrLeaveNeedsForce.Error() + ": node a answers on neither path"})
	w := r.post(`{"username":"admin","password":"pw","dry_run":true}`, r.token(t), nil)
	var res standbyLeaveResult
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &res) != nil || !res.NeedsForce {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if len(r.audits) != 0 {
		t.Errorf("a dry run was audited: %+v", r.audits)
	}
}

// The active node never leaves (it serves the core): refused before the
// credential check.
func TestStandbyLeaveRefusesTheActiveNode(t *testing.T) {
	r := newLeaveRig(t, ha.RoleActive, hajoin.Progress{State: hajoin.StateDone})
	if w := r.post(goodLeave, r.token(t), nil); w.Code != http.StatusConflict || r.v.calls != 0 || len(r.agent) != 0 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}
