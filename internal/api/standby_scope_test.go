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
	"time"

	"github.com/Easy5GCore/EasyCore-HA/ha"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/appconfig"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/configengine"
	"github.com/Easy5GCore/EasyOpen5GS/internal/haendpoint"
	"github.com/Easy5GCore/EasyOpen5GS/internal/logs"
	"github.com/Easy5GCore/EasyOpen5GS/internal/observability"
	"github.com/Easy5GCore/EasyOpen5GS/internal/owner"
)

// scopeVerifier knows the owner's token (account 7, with every permission)
// and another service account's (account 9, also with every permission).
type scopeVerifier struct {
	fakeVerifier
	rec *owner.Record
}

func (f *scopeVerifier) VerifyToken(_ context.Context, tok, _ string, _ auth.Permission) (*auth.Principal, error) {
	perms := map[auth.Permission]bool{}
	for _, p := range auth.AllPermissions {
		perms[p.Name] = true
	}
	switch tok {
	case "edns_owner":
		return &auth.Principal{UserID: 7, Username: "easymanager", Via: "token", Kind: auth.KindService, Permissions: perms}, nil
	case "edns_other":
		return &auth.Principal{UserID: 9, Username: "other", Via: "token", Kind: auth.KindService, Permissions: perms}, nil
	}
	return nil, &auth.TokenError{Reason: "invalid"}
}

func (f *scopeVerifier) OwnerNodes(context.Context) ([]owner.NodePin, error) {
	return []owner.NodePin{
		{Letter: "a", Name: "core-a", URL: "https://192.0.2.10:8443", Fingerprint: "AA:BB"},
		{Letter: "b", Name: "core-b", URL: "https://192.0.2.11:8443", Fingerprint: "CC:DD"},
	}, nil
}

func (f *scopeVerifier) OwnerRecord(context.Context) (*owner.Record, error) { return f.rec, nil }

// scopeAgent answers the agent calls the scope's operations make and records them.
func scopeAgent(t *testing.T, calls *[]string) *agentapi.Client {
	t.Helper()
	var mu sync.Mutex
	sock := filepath.Join(t.TempDir(), "a.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*calls = append(*calls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/logs":
			// One entry of a unit outside the catalog, whose message is the query.
			_ = json.NewEncoder(w).Encode(agentapi.LogStreamItem{E: &agentapi.LogEntry{Cursor: "s=1", Unit: "sshd.service", Priority: 6, Message: r.URL.RawQuery}})
			_ = json.NewEncoder(w).Encode(agentapi.LogStreamItem{End: &agentapi.LogEnd{Cursor: "s=1", Scanned: 1, Matched: 1, Done: true}})
		case "/v1/host":
			_ = json.NewEncoder(w).Encode(agentapi.HostInfo{Hostname: "dns-b"})
		case "/v1/host/reboot":
			_ = json.NewEncoder(w).Encode(agentapi.RebootResult{})
		default:
			http.NotFound(w, r)
		}
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return agentapi.NewClient(sock)
}

type scopeRig struct {
	s      *Server
	h      http.Handler
	v      *scopeVerifier
	agent  []string
	state  string
	audits []audit.Entry
}

func newScopeRig(t *testing.T, tune ...func(*Deps)) *scopeRig {
	t.Helper()
	var calls []string
	r := &scopeRig{state: t.TempDir(), v: &scopeVerifier{rec: &owner.Record{Name: "core", AccountID: 7}}}
	r.s = &Server{d: Deps{Log: slog.New(slog.DiscardHandler), HA: haFixture(t, ha.RoleStandby, &calls), StandbyAuth: r.v,
		Agent: scopeAgent(t, &r.agent), Config: appconfig.Config{StateDir: r.state}, HostFeed: &observability.HostFeed{}}}
	for _, f := range tune {
		f(&r.s.d)
	}
	r.s.onAudit = func(e audit.Entry) { r.audits = append(r.audits, e) }
	r.h = r.s.StandbyHandler()
	return r
}

func (r *scopeRig) do(method, path, body, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "192.0.2.50:4444"
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	return w
}

func TestStandbyScopeServesItsOperations(t *testing.T) {
	r := newScopeRig(t)
	w := r.do("GET", "/api/v1/system", "", "edns_owner")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "dns-b") {
		t.Fatalf("GET /system: %d %s", w.Code, w.Body)
	}
	// A state-changing call runs on the agent and is audited to the queue, not the database.
	w = r.do("POST", "/api/v1/system/reboot", `{"acknowledge":true,"reason":"upgrade"}`, "edns_owner")
	if w.Code != 200 || !strings.Contains(strings.Join(r.agent, ","), "POST /v1/host/reboot") {
		t.Fatalf("reboot: %d %s (agent %v)", w.Code, w.Body, r.agent)
	}
	q, err := audit.PeekQueue(audit.QueuePath(r.state), 10)
	if err != nil || len(q) != 1 || q[0].Entry.Action != "os.reboot" || q[0].Entry.Actor.Name != "easymanager" || q[0].Entry.Actor.Type != "token" {
		t.Fatalf("queue: %v %+v", err, q)
	}
	// Without acknowledge the operation's own validation still holds.
	if w := r.do("POST", "/api/v1/system/reboot", `{"acknowledge":false}`, "edns_owner"); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("reboot without acknowledge: %d", w.Code)
	}
}

func TestStandbyScopeServesActiveAlerts(t *testing.T) {
	r := newScopeRig(t)
	w := r.do("GET", "/api/v1/alerts/active", "", "edns_owner")
	if w.Code != 200 || !strings.HasPrefix(strings.TrimSpace(w.Body.String()), "[") {
		t.Fatalf("GET /alerts/active: %d %s", w.Code, w.Body)
	}
	if w := r.do("GET", "/api/v1/alerts/active", "", "edns_other"); w.Code == 200 {
		t.Errorf("another account's token read the alerts")
	}
}

func TestStandbyScopeRefusesWhatIsOutside(t *testing.T) {
	r := newScopeRig(t)
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/v1/users"}, {"GET", "/api/v1/config/components"}, {"POST", "/api/v1/dns/deploy"},
		{"GET", "/api/v1/jobs"}, {"POST", "/api/v1/ha/maintenance"}, {"GET", "/api/v1/logs/export"}, {"GET", "/api/v1/logs/destinations"}, {"GET", "/api/v1/nonsense"},
		{"DELETE", "/api/v1/system/time"},
	} {
		for _, tok := range []string{"edns_owner", "", "edns_other"} {
			w := r.do(tc.method, tc.path, "", tok)
			if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "ha.standby") {
				t.Errorf("%s %s (token %q): %d %s", tc.method, tc.path, tok, w.Code, w.Body)
			}
		}
	}
	// Starting a service is not a restart.
	w := r.do("POST", "/api/v1/services/named.service/action", `{"action":"start"}`, "edns_owner")
	if w.Code != http.StatusConflict {
		t.Errorf("start on a standby: %d %s", w.Code, w.Body)
	}
	if len(r.agent) != 0 {
		t.Errorf("the agent was called: %v", r.agent)
	}
}

func TestStandbyScopeOwnerTokenOnly(t *testing.T) {
	r := newScopeRig(t)
	for name, tc := range map[string]struct {
		token string
		code  int
		body  string
	}{
		"no token":          {"", 401, "standby.auth_required"},
		"unknown token":     {"edns_nope", 401, "standby.invalid_token"},
		"another account's": {"edns_other", 403, "standby.not_owner"},
	} {
		w := r.do("GET", "/api/v1/system", "", tc.token)
		if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.body) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	// A session cookie is no credential here.
	req := httptest.NewRequest("GET", "/api/v1/system", nil)
	req.AddCookie(&http.Cookie{Name: SessionCookie, Value: "abc"})
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	if w.Code != 401 {
		t.Errorf("a session cookie: %d", w.Code)
	}
	if len(r.agent) != 0 {
		t.Errorf("a refused request reached the agent: %v", r.agent)
	}
	// Refusals are audited (to the queue).
	q, _ := audit.PeekQueue(audit.QueuePath(r.state), 20)
	var denied int
	for _, e := range q {
		if e.Entry.Action == "standby.auth_denied" {
			denied++
		}
	}
	if denied != 4 {
		t.Errorf("%d refusals audited, want 4", denied)
	}
	// An unowned node: nobody.
	r.v.rec = nil
	if w := r.do("GET", "/api/v1/system", "", "edns_owner"); w.Code != 409 || !strings.Contains(w.Body.String(), "standby.not_owned") {
		t.Errorf("unowned: %d %s", w.Code, w.Body)
	}
	// From an address the owner record does not list.
	r.v.rec = &owner.Record{Name: "core", AccountID: 7, CallerAddresses: []string{"198.51.100.0/24"}}
	if w := r.do("GET", "/api/v1/system", "", "edns_owner"); w.Code != 403 || !strings.Contains(w.Body.String(), "standby.source_not_allowed") {
		t.Errorf("wrong address: %d %s", w.Code, w.Body)
	}
}

// The standby's audit queue goes to the active node; what cannot go while
// the link is down stays, and goes when the link is back, once.
func TestStandbyAuditReplayAfterOutage(t *testing.T) {
	const peerYAML = `id: b
hostname: dns-b
management: 192.0.2.11
transit: 198.51.100.11
loopback: 198.51.100.111
link: 192.0.2.111
peer:
  id: a
  hostname: dns-a
  management: 192.0.2.10
  transit: 198.51.100.10
  loopback: 198.51.100.110
  link: 192.0.2.110
`
	key := []byte("0123456789abcdef0123456789abcdef")
	keyFn := func(context.Context) ([]byte, error) { return key, nil }
	var calls []string
	// The active node (a) with its peer b.
	var got []audit.Entry
	active := &Server{d: Deps{Log: slog.New(slog.DiscardHandler), HA: haFixture(t, ha.RoleActive, &calls)}}
	active.d.Endpoints = &Endpoints{HA: active.d.HA, Key: keyFn}
	active.onAudit = func(e audit.Entry) { got = append(got, e) }
	var up sync.Mutex
	linkUp := false
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		up.Lock()
		ok := linkUp
		up.Unlock()
		if !ok {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		active.Handler().ServeHTTP(w, req)
	}))
	defer ts.Close()

	// The standby (b).
	state := t.TempDir()
	sb := &Server{d: Deps{Log: slog.New(slog.DiscardHandler), HA: haFixtureWith(t, ha.RoleStandby, &calls, peerYAML),
		Config: appconfig.Config{StateDir: state}}}
	sb.d.Endpoints = &Endpoints{HA: sb.d.HA, Key: keyFn, PeerURL: ts.URL}
	for _, a := range []string{"os.reboot", "host.settings", "tls.issue"} {
		if err := audit.AppendSpool(audit.QueuePath(state), time.Now().Add(-time.Hour), audit.Entry{
			Actor: audit.Actor{Type: "token", Name: "easymanager", IP: "192.0.2.50"}, Action: a, TargetType: "host", Result: audit.ResultSuccess}); err != nil {
			t.Fatal(err)
		}
	}
	// The link is down: nothing goes, nothing is lost.
	if n, err := sb.forwardStandbyAudit(context.Background()); err == nil || n != 0 {
		t.Fatalf("link down: %d %v", n, err)
	}
	if q, _ := audit.PeekQueue(audit.QueuePath(state), 10); len(q) != 3 || len(got) != 0 {
		t.Fatalf("after the outage: %d queued, %d written", len(q), len(got))
	}
	// The link is back: all three go, with the times they happened.
	up.Lock()
	linkUp = true
	up.Unlock()
	if n, err := sb.forwardStandbyAudit(context.Background()); err != nil || n != 3 {
		t.Fatalf("link up: %d %v", n, err)
	}
	if q, _ := audit.PeekQueue(audit.QueuePath(state), 10); len(q) != 0 {
		t.Errorf("%d still queued", len(q))
	}
	if len(got) != 3 || got[0].Action != "os.reboot" || got[0].Details["standby"] != "b" || got[0].Details["forwarded"] != true || got[0].Details["at"] == nil {
		t.Fatalf("written: %+v", got)
	}
	// A batch sent again (its answer was lost) is answered, not written twice.
	q := []audit.Queued{{ID: "dup1", At: time.Now(), Entry: audit.Entry{Action: "host.time", Result: audit.ResultSuccess}}}
	for range 2 {
		if _, err := active.takePeerAuditBatch(context.Background(), "b", q); err != nil {
			t.Fatal(err)
		}
	}
	if len(got) != 4 {
		t.Errorf("a repeated batch was written %d times", len(got)-3)
	}
	// A batch signed with another key, or from another node, is refused.
	if _, err := active.takePeerAuditSigned(context.Background(), []byte("another key another key another"), "b", q); err == nil {
		t.Error("a batch with another key was taken")
	}
	if _, err := active.takePeerAuditBatch(context.Background(), "a", q); err == nil {
		t.Error("a batch from this node itself was taken")
	}
	// The spool survives a restart: nothing stale is in the way of the import.
	if _, err := os.Stat(audit.QueuePath(state)); err != nil {
		t.Error(err)
	}
}

// takePeerAuditBatch hands the active node a batch from node, signed with its own key.
func (s *Server) takePeerAuditBatch(ctx context.Context, node string, q []audit.Queued) (*PeerAuditResult, error) {
	key, _ := s.d.Endpoints.endpointKey(ctx)
	return s.takePeerAuditSigned(ctx, key, node, q)
}

func (s *Server) takePeerAuditSigned(ctx context.Context, key []byte, node string, q []audit.Queued) (*PeerAuditResult, error) {
	sg, err := haendpoint.SignPeer(key, PeerAuditBatch{Node: node, Sent: time.Now().UTC(), Entries: q})
	if err != nil {
		return nil, err
	}
	return s.takePeerAudit(ctx, sg)
}

// The rendered files and the overrides are read only and open to the owner on a standby.
func TestStandbyScopeHasTheRawViews(t *testing.T) {
	for _, op := range []string{"listRenderedFiles", "getRenderedFile", "listConfigOverrides"} {
		if !standbyScopeOps[op] {
			t.Errorf("%s is not in the standby scope", op)
		}
	}
}

// Every operation in standbyScopeOps has a route on the standby's router: an
// operation listed but not registered would answer the generic 503
// ha.standby although the scope promises it.
func TestStandbyScopeServesEveryListedOperation(t *testing.T) {
	r := newScopeRig(t)
	_, served := r.s.standbyScope()
	for op := range standbyScopeOps {
		if !served[op] {
			t.Errorf("%s is in standbyScopeOps but the standby router has no handler for it", op)
		}
	}
	for op := range served {
		if !standbyScopeOps[op] {
			t.Errorf("%s is served but not in the scope", op)
		}
	}
}

// The rendered and override views route to their handlers on the standby
// (here without a provisioner: the views answer for themselves, not 503 ha.standby).
func TestStandbyScopeRoutesConfigViews(t *testing.T) {
	r := newScopeRig(t)
	for _, path := range []string{"/api/v1/config/rendered?hashes_only=true", "/api/v1/config/overrides", "/api/v1/diag"} {
		w := r.do("GET", path, "", "edns_owner")
		if strings.Contains(w.Body.String(), "ha.standby") {
			t.Errorf("GET %s: %d %s", path, w.Code, w.Body)
		}
	}
	if w := r.do("POST", "/api/v1/owner/pins/ack", `{"spki":"x"}`, "edns_owner"); strings.Contains(w.Body.String(), "ha.standby") {
		t.Errorf("POST /owner/pins/ack: %d %s", w.Code, w.Body)
	}
}

// A standby answers GET /owner/nodes to the owner token, from the replica:
// how EasyManager finds the active node when its claimed node is the standby.
func TestStandbyScopeServesOwnerNodes(t *testing.T) {
	r := newScopeRig(t)
	w := r.do("GET", "/api/v1/owner/nodes", "", "edns_owner")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "https://192.0.2.10:8443") || !strings.Contains(w.Body.String(), "https://192.0.2.11:8443") {
		t.Fatalf("owner token: %d %s", w.Code, w.Body)
	}
	if w := r.do("GET", "/api/v1/owner/nodes", "", "edns_other"); w.Code != 403 {
		t.Errorf("another account's token: %d %s", w.Code, w.Body)
	}
	if w := r.do("GET", "/api/v1/owner/nodes", "", ""); w.Code != 401 {
		t.Errorf("no token: %d", w.Code)
	}
}

func TestStandbyScopeFeedsClusterHosts(t *testing.T) {
	r := newScopeRig(t)
	body := "# TYPE node_load1 gauge\nnode_load1 0.5\n"
	if w := r.do("PUT", "/api/v1/observability/hosts/ePDG-A?product=EasyCore-ePDG&pair=epdg&node=a", body, "edns_owner"); w.Code != http.StatusNoContent {
		t.Fatalf("PUT host: %d %s", w.Code, w.Body)
	}
	if w := r.do("PUT", "/api/v1/observability/hosts/ePDG-A", body, "edns_other"); w.Code == http.StatusNoContent {
		t.Errorf("another account fed a host")
	}
	if w := r.do("PUT", "/api/v1/observability/hosts/bad%2Fname", body, "edns_owner"); w.Code == http.StatusNoContent {
		t.Errorf("a bad host name was accepted")
	}
	if w := r.do("PUT", "/api/v1/observability/hosts/x", "not metrics", "edns_owner"); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("non-exporter text: %d", w.Code)
	}
	w := r.do("GET", "/api/v1/observability/hosts", "", "edns_owner")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"ePDG-A"`) || !strings.Contains(w.Body.String(), `"epdg"`) {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	if w := r.do("DELETE", "/api/v1/observability/hosts/ePDG-A", "", "edns_owner"); w.Code != http.StatusNoContent {
		t.Errorf("delete: %d", w.Code)
	}
	if w := r.do("DELETE", "/api/v1/observability/hosts/ePDG-A", "", "edns_owner"); w.Code != http.StatusNotFound {
		t.Errorf("delete twice: %d", w.Code)
	}
}

// A host EasyManager pushes to a standby core is served to the standby's own Prometheus (/hosts/sd and /hosts/m/{host}),
// so the standby records the cluster hosts too.
func TestStandbyHostFeedIsServedToPrometheus(t *testing.T) {
	r := newScopeRig(t)
	w := r.do("PUT", "/api/v1/observability/hosts/ims-a?product=EasyIMS&pair=ims&node=a", "# TYPE node_load1 gauge\nnode_load1 0.5\n", "edns_owner")
	if w.Code != 204 {
		t.Fatalf("PUT: %d %s", w.Code, w.Body)
	}
	h := observability.StandbyMetricsMux(r.s.d.HostFeed)
	req := httptest.NewRequest("GET", "http://127.0.0.1:9216/hosts/sd", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"host":"ims-a"`) || !strings.Contains(rec.Body.String(), `"product":"EasyIMS"`) {
		t.Fatalf("sd: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/hosts/m/ims-a", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "node_load1 0.5") {
		t.Fatalf("m: %d %s", rec.Code, rec.Body)
	}
}

// A standby serves the log read to the owner token, from the node's own
// journal through the agent and without a database: EasyManager reads every
// node's whole journal (fn=system) once a second.
func TestStandbyScopeServesLogs(t *testing.T) {
	r := newScopeRig(t, func(d *Deps) {
		comps := configengine.DefaultComponents()
		d.Logs = logs.NewService(nil, d.Agent, nil, nil, func() []configengine.Component { return comps }, d.Log)
	})
	w := r.do("GET", "/api/v1/logs?fn=system&after=s%3D0&limit=2000", "", "edns_owner")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"function":"system"`) || !strings.Contains(w.Body.String(), "all%3D1") && !strings.Contains(w.Body.String(), "all=1") {
		t.Fatalf("queryLogs: %d %s", w.Code, w.Body)
	}
	if w := r.do("GET", "/api/v1/logs/functions", "", "edns_owner"); w.Code != 200 || !strings.Contains(w.Body.String(), `"id":"system"`) {
		t.Errorf("listLogFunctions: %d %s", w.Code, w.Body)
	}
	if w := r.do("GET", "/api/v1/logs?fn=system", "", "edns_other"); w.Code != 403 {
		t.Errorf("another account's token: %d", w.Code)
	}
	if w := r.do("GET", "/api/v1/logs?fn=system", "", ""); w.Code != 401 {
		t.Errorf("no token: %d", w.Code)
	}
}
