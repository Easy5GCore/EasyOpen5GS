package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/Easy5GCore/EasyCore-HA/ha"
	"github.com/Easy5GCore/EasyCore-HA/hactl"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/cluster"
	"github.com/Easy5GCore/EasyOpen5GS/internal/link"
	"github.com/Easy5GCore/EasyOpen5GS/internal/secretstore"
)

// pairFixture is core node a with the status st and a fake controller that
// counts switchovers and answers res.
func pairFixture(t *testing.T, st ha.Status, res string) (hactl.Control, *int) {
	t.Helper()
	dir, err := os.MkdirTemp("", "hasw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	c := hactl.Control{NodePath: filepath.Join(dir, "node.yaml"), StatusPath: filepath.Join(dir, "status.json"), Socket: filepath.Join(dir, "c.sock")}
	if err := os.WriteFile(c.NodePath, []byte(haNodeYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	st.Node, st.Updated = "a", time.Now()
	b, _ := json.Marshal(st)
	if err := os.WriteFile(c.StatusPath, b, 0o644); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", c.Socket)
	if err != nil {
		t.Fatal(err)
	}
	calls := new(int)
	var mu sync.Mutex
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			_ = json.NewEncoder(w).Encode(st)
		case "/switchover":
			mu.Lock()
			*calls++
			mu.Unlock()
			_, _ = w.Write([]byte(res))
		}
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return c, calls
}

// readyPeer is node a active with node b heard, standby, eligible, caught up.
func readyPeer() ha.Status {
	return ha.Status{Role: ha.RoleActive, Term: 4, Peer: ha.PeerView{Node: "b", Role: ha.RoleStandby, Eligible: true, CaughtUp: true, SeenLink: time.Now()}}
}

func switchAPI(t *testing.T, c hactl.Control, audits *[]audit.Entry, perms ...auth.Permission) (humatest.TestAPI, *Server) {
	t.Helper()
	_, api := humatest.New(t)
	p := &auth.Principal{UserID: 1, Username: "pat", Permissions: map[auth.Permission]bool{}}
	for _, x := range perms {
		p.Permissions[x] = true
	}
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) { next(huma.WithValue(ctx, principalKey, p)) })
	s := &Server{api: api, d: Deps{Log: slog.New(slog.DiscardHandler), HA: c}, onAudit: func(e audit.Entry) { *audits = append(*audits, e) }}
	s.registerClusterSwitchover()
	return api, s
}

func problemOf(t *testing.T, b []byte) ProblemDetails {
	t.Helper()
	var p ProblemDetails
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	return p
}

func TestClusterSwitchoverCorePair(t *testing.T) {
	var audits []audit.Entry
	c, calls := pairFixture(t, readyPeer(), `{"accepted":true,"reason":"releasing"}`)
	api, _ := switchAPI(t, c, &audits, auth.PermHAWrite)

	resp := api.Post("/ha/cluster/switchover", map[string]any{"pair": "core", "node": "b"})
	var res HASwitchoverResult
	if resp.Code != http.StatusOK || json.Unmarshal(resp.Body.Bytes(), &res) != nil || !res.Accepted || *calls != 1 {
		t.Fatalf("switch to b: %d %s calls %d", resp.Code, resp.Body, *calls)
	}
	if len(audits) != 1 || audits[0].Action != switchoverAction || audits[0].TargetID != "core/b" || audits[0].Details["user"] != "pat" ||
		audits[0].Details["hop"] != "local" || !strings.HasPrefix(audits[0].Details["origin"].(string), "EasyOpen5GS ") || audits[0].Result != audit.ResultSuccess {
		t.Fatalf("audit %+v", audits)
	}

	// The node already active: 200, not accepted, nothing asked.
	resp = api.Post("/ha/cluster/switchover", map[string]any{"pair": "core", "node": "a"})
	if resp.Code != http.StatusOK || json.Unmarshal(resp.Body.Bytes(), &res) != nil || res.Accepted || res.Reason != "already active" || *calls != 1 {
		t.Fatalf("already active: %d %s", resp.Code, resp.Body)
	}
	// An unknown pair or node is refused by the schema.
	if resp := api.Post("/ha/cluster/switchover", map[string]any{"pair": "mme", "node": "b"}); resp.Code != http.StatusUnprocessableEntity {
		t.Fatalf("pair mme: %d", resp.Code)
	}
	// An absent pair says so.
	resp = api.Post("/ha/cluster/switchover", map[string]any{"pair": "ims", "node": "b"})
	if resp.Code != http.StatusNotFound || problemOf(t, resp.Body.Bytes()).Code != switchoverCode {
		t.Fatalf("absent ims: %d %s", resp.Code, resp.Body)
	}
}

func TestClusterSwitchoverChecksTheTarget(t *testing.T) {
	for name, tc := range map[string]struct {
		mod  func(*ha.Status)
		res  string
		code int
		want string
	}{
		"peer lost":       {mod: func(s *ha.Status) { s.Peer.Lost = true }, code: 409, want: "not heard"},
		"peer fault":      {mod: func(s *ha.Status) { s.Peer.Role = ha.RoleFault }, code: 409, want: "not standby"},
		"peer ineligible": {mod: func(s *ha.Status) { s.Peer.Eligible = false }, code: 409, want: "not eligible"},
		"peer behind":     {mod: func(s *ha.Status) { s.Peer.CaughtUp = false }, code: 409, want: "not caught up"},
		"action":          {mod: func(s *ha.Status) { s.Action = &ha.ActionStatus{Kind: "release"} }, code: 409, want: "in progress"},
		"refused":         {res: `{"accepted":false,"reason":"the peer cannot take over"}`, code: 409, want: "refused: the peer cannot take over"},
	} {
		st := readyPeer()
		if tc.mod != nil {
			tc.mod(&st)
		}
		res := tc.res
		if res == "" {
			res = `{"accepted":true,"reason":"releasing"}`
		}
		var audits []audit.Entry
		c, calls := pairFixture(t, st, res)
		api, _ := switchAPI(t, c, &audits, auth.PermHAWrite)
		resp := api.Post("/ha/cluster/switchover", map[string]any{"pair": "core", "node": "b"})
		p := problemOf(t, resp.Body.Bytes())
		if resp.Code != tc.code || p.Code != switchoverCode || !strings.Contains(p.Detail, tc.want) {
			t.Errorf("%s: %d %+v", name, resp.Code, p)
		}
		if (*calls > 0) != (tc.res != "") {
			t.Errorf("%s: controller asked %d times", name, *calls)
		}
		if len(audits) != 1 || audits[0].Result != audit.ResultFailure {
			t.Errorf("%s: audit %+v", name, audits)
		}
	}
}

func TestClusterSwitchoverNeedsHAWrite(t *testing.T) {
	var audits []audit.Entry
	c, calls := pairFixture(t, readyPeer(), `{"accepted":true}`)
	api, _ := switchAPI(t, c, &audits, auth.PermHARead)
	if resp := api.Post("/ha/cluster/switchover", map[string]any{"pair": "core", "node": "b"}); resp.Code != http.StatusForbidden || *calls != 0 {
		t.Fatalf("%d calls %d", resp.Code, *calls)
	}
	// A link token (link.peer) is not a user: it uses POST /link/cluster-switchover.
	api, _ = switchAPI(t, c, &audits, auth.PermLinkPeer)
	if resp := api.Post("/ha/cluster/switchover", map[string]any{"pair": "core", "node": "b"}); resp.Code != http.StatusForbidden {
		t.Fatalf("link token: %d", resp.Code)
	}
}

// The standby answers 503 ha.cluster_switchover and its model offers no
// switch at all.
func TestClusterSwitchoverStandby(t *testing.T) {
	st := readyPeer()
	st.Role, st.Peer.Role = ha.RoleStandby, ha.RoleActive
	c, _ := pairFixture(t, st, `{}`)
	s := &Server{d: Deps{Log: slog.New(slog.DiscardHandler), HA: c}}
	rec := httptest.NewRecorder()
	s.StandbyHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/ha/cluster/switchover", strings.NewReader(`{"pair":"core","node":"a"}`)))
	if rec.Code != http.StatusServiceUnavailable || problemOf(t, rec.Body.Bytes()).Code != switchoverCode {
		t.Fatalf("standby: %d %s", rec.Code, rec.Body)
	}
	m := s.standbyClusterModel(context.Background())
	for _, p := range m.Pairs {
		if p.Switch.Available || p.Switch.Reason != cluster.SwitchStandby {
			t.Fatalf("%s: %+v", p.Kind, p.Switch)
		}
	}
}

func TestClusterSwitchAvailability(t *testing.T) {
	ctx := context.Background()
	// A single core: nothing to switch; the other pairs are absent.
	s := &Server{d: Deps{Log: slog.New(slog.DiscardHandler), HA: hactl.Control{NodePath: filepath.Join(t.TempDir(), "none.yaml"), StatusPath: filepath.Join(t.TempDir(), "s.json")}}}
	m := s.clusterModel(ctx)
	want := []string{cluster.SwitchSingle, cluster.SwitchAbsent, cluster.SwitchAbsent, cluster.SwitchAbsent}
	for i, p := range m.Pairs {
		if p.Switch.Available || p.Switch.Reason != want[i] {
			t.Errorf("single %s: %+v", p.Kind, p.Switch)
		}
	}
	// The active node of a pair: the core pair can be switched.
	c, _ := pairFixture(t, readyPeer(), `{}`)
	s.d.HA = c
	if sw := s.switchFor(ctx, s.clusterCore(ctx)); !sw.Available || sw.Reason != "" {
		t.Errorf("active core: %+v", sw)
	}
	// Its JSON carries switch on every pair.
	b, _ := json.Marshal(s.clusterModel(ctx))
	if strings.Count(string(b), `"switch":{"available":`) != 4 {
		t.Fatalf("switch missing: %s", b)
	}
	// A stale controller status.
	st := readyPeer()
	c2, _ := pairFixture(t, st, `{}`)
	old, _ := json.Marshal(ha.Status{Node: "a", Role: ha.RoleActive, Updated: time.Now().Add(-time.Hour)})
	_ = os.WriteFile(c2.StatusPath, old, 0o644)
	s.d.HA = c2
	if sw := s.switchFor(ctx, cluster.Pair{Kind: cluster.KindCore, State: "unknown"}); sw.Available || sw.Reason != "HA Controller Not Answering" {
		t.Errorf("stale: %+v", sw)
	}
	// EasyDNS linked but not owned, owned single, owned but silent.
	for _, tc := range []struct {
		p    cluster.Pair
		want string
	}{
		{cluster.Pair{Kind: cluster.KindDNS, State: "unknown", Source: "link"}, "EasyDNS Not Owned By This Core"},
		{cluster.Pair{Kind: cluster.KindDNS, State: "ok", Source: "owner"}, cluster.SwitchSingle},
		{cluster.Pair{Kind: cluster.KindDNS, State: "unknown", Source: "owner", Paired: true, Nodes: []cluster.Node{{ID: "a", Answering: cluster.Bool(false)}}}, "EasyDNS Not Answering"},
		{cluster.Pair{Kind: cluster.KindDNS, State: "ok", Source: "owner", Paired: true, Nodes: []cluster.Node{{ID: "a", Answering: cluster.Bool(true)}}}, ""},
		{cluster.Pair{Kind: cluster.KindDNS, State: "ok", Source: "owner", Paired: true, Owner: &cluster.Owner{Product: "easymanager", Name: "mgr"}, Nodes: []cluster.Node{{ID: "a", Answering: cluster.Bool(true)}}}, ""}, // a delegate still switches
	} {
		if sw := s.switchFor(ctx, tc.p); sw.Reason != tc.want || sw.Available != (tc.want == "") {
			t.Errorf("dns %+v: %+v", tc.p, sw)
		}
	}
}

// ------------------------------------------------------------ EasyIMS

func TestClusterSwitchoverIMSThroughTheLink(t *testing.T) {
	defer livePairs.set("", nil, time.Time{}, false)
	r := newLinkDNSRig(t)
	s := &Server{api: r.api, d: Deps{Link: r.svc, Log: slog.New(slog.DiscardHandler),
		HA: hactl.Control{NodePath: filepath.Join(t.TempDir(), "node.yaml"), StatusPath: filepath.Join(t.TempDir(), "status.json")}}}
	s.registerLinkPair()
	s.registerClusterSwitchover()
	ims := r.pair(t, link.PeerEasyIMS, "ims.example.net", "192.0.2.10", auth.PermLinkPeer)
	dns := r.pair(t, link.PeerEasyDNS, "dns.example.net", "192.0.2.53", auth.PermLinkPeer, auth.PermDNSRead)
	ctx := context.Background()
	pair := map[string]any{"node": "a", "nodes": []any{map[string]any{"id": "a", "role": "active"}, map[string]any{"id": "b", "role": "standby"}}}
	post := func(features string) *httptest.ResponseRecorder {
		r.as(ims)
		var hdr []any
		if features != "" {
			hdr = append(hdr, "X-EasyCore-Features: "+features)
		}
		return r.api.Post("/link/pair-state", append(hdr, map[string]any{"pair": pair})...)
	}

	// An older EasyIMS (no feature): the pair is live but cannot be switched.
	if resp := post(""); resp.Code != http.StatusOK || strings.Contains(resp.Body.String(), "switchover") {
		t.Fatalf("pair-state: %d %s", resp.Code, resp.Body)
	}
	if sw := s.switchFor(ctx, s.clusterIMS(ctx)); sw.Available || sw.Reason != "EasyIMS Too Old To Switch" {
		t.Fatalf("old EasyIMS: %+v", sw)
	}
	if _, err := s.switchIMS(ctx, switchReq{Pair: "ims", Node: "b", User: "pat", Origin: "EasyOpen5GS core-a"}); err == nil || !strings.Contains(err.Error(), "older EasyIMS") {
		t.Fatalf("old EasyIMS switch: %v", err)
	}
	// A new one.
	post(featureSwitchover)
	if sw := s.switchFor(ctx, s.clusterIMS(ctx)); !sw.Available {
		t.Fatalf("new EasyIMS: %+v", sw)
	}
	type out struct {
		res *HASwitchoverResult
		err error
	}
	done := make(chan out, 1)
	go func() {
		res, _, err := s.clusterSwitchover(ctx, switchReq{Pair: "ims", Node: "b", User: "pat", Origin: "EasyOpen5GS core-a"})
		done <- out{res, err}
	}()
	// The next post takes the command, once.
	var cmd *IMSSwitchCommand
	for i := 0; i < 100 && cmd == nil; i++ {
		var ans LinkPairStateAnswer
		resp := post("other, switchover")
		_ = json.Unmarshal(resp.Body.Bytes(), &ans)
		cmd = ans.Switchover
		if cmd == nil {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if cmd == nil || cmd.Pair != "ims" || cmd.Node != "b" || cmd.User != "pat" || cmd.Origin != "EasyOpen5GS core-a" || len(cmd.ID) != 32 || cmd.ExpiresIn < 1 {
		t.Fatalf("command %+v", cmd)
	}
	var again LinkPairStateAnswer
	_ = json.Unmarshal(post(featureSwitchover).Body.Bytes(), &again)
	if again.Switchover != nil {
		t.Fatal("the command was handed out twice")
	}
	// Another switchover waits its turn.
	if _, err := s.switchIMS(ctx, switchReq{Pair: "ims", Node: "a"}); err == nil || !strings.Contains(err.Error(), "in progress") {
		t.Fatalf("second: %v", err)
	}
	// EasyDNS's link cannot answer for EasyIMS; a wrong ID is unknown.
	r.as(dns)
	if resp := r.api.Post("/link/switchover-result", map[string]any{"id": cmd.ID, "accepted": true, "code": "started", "reason": "x"}); resp.Code != http.StatusForbidden {
		t.Fatalf("EasyDNS answered: %d", resp.Code)
	}
	r.as(ims)
	if resp := r.api.Post("/link/switchover-result", map[string]any{"id": strings.Repeat("0", 32), "accepted": true, "code": "started", "reason": "x"}); resp.Code != http.StatusNotFound {
		t.Fatalf("unknown id: %d", resp.Code)
	}
	if resp := r.api.Post("/link/switchover-result", map[string]any{"id": cmd.ID, "accepted": true, "code": "started", "reason": "releasing"}); resp.Code != http.StatusNoContent {
		t.Fatalf("result: %d %s", resp.Code, resp.Body)
	}
	got := <-done
	if got.err != nil || !got.res.Accepted || got.res.Reason != "releasing" {
		t.Fatalf("result %+v %v", got.res, got.err)
	}
	// EasyIMS's refusal is a 409 with its reason.
	go func() {
		res, err := s.switchIMS(ctx, switchReq{Pair: "ims", Node: "b"})
		done <- out{res, err}
	}()
	for cmd = nil; cmd == nil; time.Sleep(5 * time.Millisecond) {
		var ans LinkPairStateAnswer
		_ = json.Unmarshal(post(featureSwitchover).Body.Bytes(), &ans)
		cmd = ans.Switchover
	}
	r.api.Post("/link/switchover-result", map[string]any{"id": cmd.ID, "accepted": false, "code": "refused", "reason": "Node B is not eligible"})
	got = <-done
	var pd *ProblemDetails
	if !errors.As(got.err, &pd) || pd.Status != http.StatusConflict || pd.Code != switchoverCode || !strings.Contains(pd.Detail, "Node B is not eligible") {
		t.Fatalf("refusal %v", got.err)
	}
}

func TestIMSMailboxExpires(t *testing.T) {
	var m imsMailbox
	now := time.Now()
	c := &imsCommand{linkID: "l1", expires: now.Add(time.Second), done: make(chan imsSwitchResult, 1), cmd: IMSSwitchCommand{ID: "x"}}
	if !m.offer(c, now) || m.offer(&imsCommand{expires: now.Add(time.Second)}, now) {
		t.Fatal("offer")
	}
	if m.take("l2", now) != nil {
		t.Fatal("another link took it")
	}
	if m.take("l1", now.Add(2*time.Second)) != nil {
		t.Fatal("taken after it expired")
	}
	// Not taken and expired: a new one may wait.
	if !m.offer(&imsCommand{linkID: "l1", expires: now.Add(5 * time.Second), done: make(chan imsSwitchResult, 1)}, now.Add(2*time.Second)) {
		t.Fatal("an expired command blocks the mailbox")
	}
}

// ------------------------------------------------------------ the link hop

func TestLinkClusterSwitchover(t *testing.T) {
	r := newLinkDNSRig(t)
	var audits []audit.Entry
	c, calls := pairFixture(t, readyPeer(), `{"accepted":true,"reason":"releasing"}`)
	s := &Server{api: r.api, d: Deps{Link: r.svc, Log: slog.New(slog.DiscardHandler), HA: c}, onAudit: func(e audit.Entry) { audits = append(audits, e) }}
	s.registerClusterSwitchover()
	dns := r.pair(t, link.PeerEasyDNS, "dns.example.net", "192.0.2.53", auth.PermLinkPeer, auth.PermDNSRead)
	body := func(nonce string, at time.Time) map[string]any {
		return map[string]any{"pair": "core", "node": "b", "user": "ops", "host": "dns-a", "nonce": nonce, "issued_at": at.UTC().Format(time.RFC3339Nano)}
	}
	nonce := randomHex(16)

	// Not a link's token: a user without link.peer, or a principal with no link.
	r.as(viewer())
	if resp := r.api.Post("/link/cluster-switchover", body(nonce, time.Now())); resp.Code != http.StatusForbidden {
		t.Fatalf("session: %d", resp.Code)
	}
	r.as(&auth.Principal{UserID: 999, Username: "link:gone", Kind: auth.KindService, Via: "token", Permissions: map[auth.Permission]bool{auth.PermLinkPeer: true}})
	if resp := r.api.Post("/link/cluster-switchover", body(nonce, time.Now())); resp.Code != http.StatusUnauthorized || *calls != 0 {
		t.Fatalf("no link: %d", resp.Code)
	}
	r.as(dns)
	resp := r.api.Post("/link/cluster-switchover", body(nonce, time.Now()))
	if resp.Code != http.StatusOK || *calls != 1 {
		t.Fatalf("EasyDNS asks: %d %s", resp.Code, resp.Body)
	}
	last := audits[len(audits)-1]
	if last.Action != switchoverAction || last.Details["user"] != "ops" || last.Details["origin"] != "EasyDNS dns-a" || last.Details["hop"] != "local" {
		t.Fatalf("audit %+v", last)
	}
	// The same request again: refused, the controller is not asked.
	resp = r.api.Post("/link/cluster-switchover", body(nonce, time.Now()))
	if resp.Code != http.StatusConflict || !strings.Contains(problemOf(t, resp.Body.Bytes()).Detail, "already taken") || *calls != 1 {
		t.Fatalf("replay: %d %s", resp.Code, resp.Body)
	}
	// Too old, or from the future.
	for _, at := range []time.Time{time.Now().Add(-5 * time.Minute), time.Now().Add(5 * time.Minute)} {
		resp = r.api.Post("/link/cluster-switchover", body(randomHex(16), at))
		if resp.Code != http.StatusConflict || problemOf(t, resp.Body.Bytes()).Code != switchoverCode || *calls != 1 {
			t.Fatalf("issued_at %v: %d %s", at, resp.Code, resp.Body)
		}
	}
	// A malformed nonce is refused by the schema.
	if resp = r.api.Post("/link/cluster-switchover", body("XYZ", time.Now())); resp.Code != http.StatusUnprocessableEntity {
		t.Fatalf("nonce: %d", resp.Code)
	}
}

// ------------------------------------------------------------ the ePDG

type memKV struct {
	mu sync.Mutex
	m  map[string]string
}

func (k *memKV) Get(_ context.Context, n string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	v, ok := k.m[n]
	if !ok {
		return "", secretstore.ErrNotFound
	}
	return v, nil
}
func (k *memKV) Put(_ context.Context, n, v, _ string) (bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.m == nil {
		k.m = map[string]string{}
	}
	k.m[n] = v
	return true, nil
}
func (k *memKV) Delete(_ context.Context, n string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.m, n)
	return nil
}

var testEPDGKey = bytes.Repeat([]byte{0x5a}, 32)

// fakeEPDG is one ePDG node: its role and the signed switchover, as
// EasyCore-HA serves them.
type fakeEPDG struct {
	node, peer, role string
	key              []byte
	signed           bool // the role advertises the signed call
	badReply         bool
	code             string // the answer's code for a valid request
	reason           string
	got              []map[string]any
	mu               sync.Mutex
}

func (f *fakeEPDG) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/ha/role":
		role := map[string]any{"product": "epdg", "paired": true, "healthy": true, "node": f.node, "role": f.role, "hostname": "epdg-" + f.node,
			"peer": map[string]any{"node": f.peer, "role": map[string]string{"active": "standby", "standby": "active"}[f.role]}, "floating": []string{}}
		if f.signed {
			role["switchover"] = map[string]any{"signed": 1, "key_id": epdgKeyID(f.key)}
		}
		_ = json.NewEncoder(w).Encode(role)
	case epdgSwitchPath:
		body, _ := io.ReadAll(r.Body)
		nonce := r.Header.Get("X-EasyCore-Nonce")
		status, rep := http.StatusOK, map[string]any{"node": f.node, "role": f.role}
		ok := hmac.Equal([]byte(r.Header.Get("X-EasyCore-Signature")), []byte(epdgRequestSig(f.key, r.Method, r.URL.Path, r.Header.Get("X-EasyCore-Time"), nonce, body)))
		ts, _ := strconv.ParseInt(r.Header.Get("X-EasyCore-Time"), 10, 64)
		switch {
		case !ok || time.Since(time.Unix(ts, 0)).Abs() > time.Minute || len(nonce) != 32:
			status, rep["code"], rep["reason"] = http.StatusUnauthorized, "unauthorized", "bad signature"
		case f.role != "active":
			status, rep["code"], rep["reason"] = http.StatusConflict, "not_active", "this node is standby, not active: ask the other node"
		default:
			var in map[string]any
			_ = json.Unmarshal(body, &in)
			f.mu.Lock()
			f.got = append(f.got, in)
			f.mu.Unlock()
			rep["code"], rep["reason"] = f.code, f.reason
			switch f.code {
			case "started":
				rep["accepted"] = true
			case "refused":
				status = http.StatusConflict
			}
		}
		b, _ := json.Marshal(rep)
		sig := epdgReplySig(f.key, nonce, status, b)
		if f.badReply {
			sig = "v1=00"
		}
		w.Header().Set("X-EasyCore-Signature", sig)
		w.WriteHeader(status)
		_, _ = w.Write(b)
	default:
		http.NotFound(w, r)
	}
}

func epdgPair(t *testing.T, a, b *fakeEPDG) ClusterEPDGSettings {
	t.Helper()
	epdgPolls = epdgCache{}
	t.Cleanup(func() { epdgPolls = epdgCache{} })
	var cfg ClusterEPDGSettings
	for _, f := range []*fakeEPDG{a, b} {
		srv := httptest.NewServer(f)
		t.Cleanup(srv.Close)
		ap := netip.MustParseAddrPort(strings.TrimPrefix(srv.URL, "http://"))
		cfg.Nodes = append(cfg.Nodes, ap.String())
	}
	return cfg
}

func epdgServer(t *testing.T) *Server {
	t.Helper()
	return &Server{d: Deps{Log: slog.New(slog.DiscardHandler), HA: hactl.Control{NodePath: filepath.Join(t.TempDir(), "n.yaml"), StatusPath: filepath.Join(t.TempDir(), "s.json")}},
		secrets: &memKV{}}
}

func TestEPDGSwitchoverSigned(t *testing.T) {
	ctx := context.Background()
	s := epdgServer(t)
	a := &fakeEPDG{node: "a", peer: "b", role: "standby", key: testEPDGKey, signed: true}
	b := &fakeEPDG{node: "b", peer: "a", role: "active", key: testEPDGKey, signed: true, code: "started", reason: "releasing"}
	cfg := epdgPair(t, a, b)
	p := s.clusterEPDGFrom(ctx, cfg)
	if !p.Paired || p.Active != "b" {
		t.Fatalf("pair %+v", p)
	}
	// No key yet.
	if sw := s.epdgSwitchFrom(ctx, cfg, p); sw.Available || sw.Reason != "ePDG Switchover Key Not Set" {
		t.Fatalf("no key: %+v", sw)
	}
	if _, err := s.switchEPDGFrom(ctx, cfg, switchReq{Pair: "epdg", Node: "a"}); err == nil || !strings.Contains(err.Error(), "not set") {
		t.Fatalf("no key switch: %v", err)
	}
	// Another pair's key.
	_, _ = s.secrets.Put(ctx, epdgKeySecret, hex.EncodeToString(bytes.Repeat([]byte{1}, 32)), "")
	if sw := s.epdgSwitchFrom(ctx, cfg, p); sw.Reason != "ePDG Switchover Key Does Not Match" {
		t.Fatalf("wrong key: %+v", sw)
	}
	_, err := s.switchEPDGFrom(ctx, cfg, switchReq{Pair: "epdg", Node: "a"})
	var pd *ProblemDetails
	if !errors.As(err, &pd) || pd.Status != http.StatusBadGateway || !strings.Contains(pd.Detail, "not this pair's") || len(a.got)+len(b.got) != 0 {
		t.Fatalf("wrong key switch: %v", err)
	}
	// The pair's key: available; the active node (b, asked first) switches
	// to a.
	_, _ = s.secrets.Put(ctx, epdgKeySecret, hex.EncodeToString(testEPDGKey), "")
	if sw := s.epdgSwitchFrom(ctx, cfg, p); !sw.Available {
		t.Fatalf("key set: %+v", sw)
	}
	res, err := s.switchEPDGFrom(ctx, cfg, switchReq{Pair: "epdg", Node: "a", User: "pat", Origin: "EasyIMS ims-a"})
	if err != nil || !res.Accepted || res.Reason != "releasing" || len(b.got) != 1 || len(a.got) != 0 {
		t.Fatalf("switch: %+v %v (a %v, b %v)", res, err, a.got, b.got)
	}
	if g := b.got[0]; g["node"] != "a" || g["user"] != "pat" || g["origin"] != "EasyIMS ims-a" || !strings.HasPrefix(g["via"].(string), "EasyOpen5GS ") {
		t.Fatalf("request %v", g)
	}
	// The roles moved since the last poll: b answers not_active and a,
	// active now, is asked next.
	a.role, b.role, a.code, a.reason = "active", "standby", "started", "releasing"
	res, err = s.switchEPDGFrom(ctx, cfg, switchReq{Pair: "epdg", Node: "b"})
	if err != nil || !res.Accepted || len(a.got) != 1 || len(b.got) != 1 {
		t.Fatalf("follow the active node: %+v %v", res, err)
	}
	a.role, b.role = "standby", "active"
	// The active node refuses: 409 with its reason.
	b.code, b.reason = "refused", "Node A has not caught up"
	if _, err := s.switchEPDGFrom(ctx, cfg, switchReq{Pair: "epdg", Node: "a"}); !errors.As(err, &pd) || pd.Status != http.StatusConflict || !strings.Contains(pd.Detail, "not caught up") {
		t.Fatalf("refused: %v", err)
	}
	// An answer not signed with the key is not believed.
	b.code, b.badReply = "started", true
	if _, err := s.switchEPDGFrom(ctx, cfg, switchReq{Pair: "epdg", Node: "a"}); !errors.As(err, &pd) || pd.Status != http.StatusBadGateway || !strings.Contains(pd.Detail, "not signed") {
		t.Fatalf("unsigned answer: %v", err)
	}
}

func TestEPDGSwitchReasons(t *testing.T) {
	ctx := context.Background()
	s := epdgServer(t)
	_, _ = s.secrets.Put(ctx, epdgKeySecret, hex.EncodeToString(testEPDGKey), "")
	// No nodes set.
	if sw := s.epdgSwitchFrom(ctx, ClusterEPDGSettings{}, cluster.Pair{Kind: cluster.KindEPDG, State: "unknown"}); sw.Reason != "ePDG Nodes Not Set" {
		t.Fatalf("no nodes: %+v", sw)
	}
	// An older controller: no signed call.
	a := &fakeEPDG{node: "a", peer: "b", role: "active", key: testEPDGKey}
	b := &fakeEPDG{node: "b", peer: "a", role: "standby", key: testEPDGKey}
	cfg := epdgPair(t, a, b)
	if sw := s.epdgSwitchFrom(ctx, cfg, s.clusterEPDGFrom(ctx, cfg)); sw.Reason != "ePDG Too Old To Switch" {
		t.Fatalf("old: %+v", sw)
	}
	// Nobody answers.
	epdgPolls = epdgCache{}
	dead := ClusterEPDGSettings{Nodes: []string{"127.0.0.1:1"}}
	if sw := s.epdgSwitchFrom(ctx, dead, s.clusterEPDGFrom(ctx, dead)); sw.Reason != "ePDG Not Answering" {
		t.Fatalf("silent: %+v", sw)
	}
}

func TestEPDGSwitchoverKeyEndpoints(t *testing.T) {
	var audits []audit.Entry
	c, _ := pairFixture(t, readyPeer(), `{}`)
	_, api := humatest.New(t)
	p := &auth.Principal{UserID: 1, Username: "pat", Permissions: map[auth.Permission]bool{auth.PermHAWrite: true, auth.PermHARead: true}}
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) { next(huma.WithValue(ctx, principalKey, p)) })
	kv := &memKV{}
	s := &Server{api: api, d: Deps{Log: slog.New(slog.DiscardHandler), HA: c}, secrets: kv, onAudit: func(e audit.Entry) { audits = append(audits, e) }}
	s.registerCluster()
	key := hex.EncodeToString(testEPDGKey)
	resp := api.Put("/ha/cluster/epdg/switchover-key", map[string]any{"key": strings.ToUpper(key)})
	var v ClusterEPDGView
	if resp.Code != http.StatusOK || json.Unmarshal(resp.Body.Bytes(), &v) != nil || !v.SwitchoverKey.Set || v.SwitchoverKey.KeyID != epdgKeyID(testEPDGKey) {
		t.Fatalf("put: %d %s", resp.Code, resp.Body)
	}
	if strings.Contains(strings.ToLower(resp.Body.String()), key) || kv.m[epdgKeySecret] != key {
		t.Fatal("the key is shown, or not stored")
	}
	if len(audits) != 1 || audits[0].Action != "ha.cluster.epdg_key" || strings.Contains(strings.ToLower(audits[0].Details["key_id"].(string)), key) {
		t.Fatalf("audit %+v", audits)
	}
	if resp := api.Get("/ha/cluster/epdg"); !strings.Contains(resp.Body.String(), `"key_id":"`+epdgKeyID(testEPDGKey)+`"`) {
		t.Fatalf("get: %s", resp.Body)
	}
	if resp := api.Put("/ha/cluster/epdg/switchover-key", map[string]any{"key": "abc"}); resp.Code != http.StatusUnprocessableEntity {
		t.Fatalf("short key: %d", resp.Code)
	}
	if resp := api.Delete("/ha/cluster/epdg/switchover-key"); resp.Code != http.StatusOK || strings.Contains(resp.Body.String(), `"set":true`) || len(kv.m) != 0 {
		t.Fatalf("delete: %d %s", resp.Code, resp.Body)
	}
	p.Permissions = map[auth.Permission]bool{auth.PermHARead: true}
	if resp := api.Put("/ha/cluster/epdg/switchover-key", map[string]any{"key": key}); resp.Code != http.StatusForbidden {
		t.Fatalf("ha.read only: %d", resp.Code)
	}
}

// An accepted switchover answers with the release reason as soon as EasyIMS
// posts it, the command is given once, and a result posted twice is refused.
func TestIMSSwitchAcceptedOnReleaseAndRedelivery(t *testing.T) {
	var m imsMailbox
	now := time.Now()
	c := &imsCommand{linkID: "l1", expires: now.Add(imsSwitchPickup), done: make(chan imsSwitchResult, 1), cmd: IMSSwitchCommand{ID: "x"}}
	if !m.offer(c, now) {
		t.Fatal("offer")
	}
	if m.take("l1", now) == nil {
		t.Fatal("first take")
	}
	if m.take("l1", now) != nil {
		t.Fatal("redelivered: the command was handed out twice")
	}
	if !m.answer("l1", "x", imsSwitchResult{Accepted: true, Code: "started"}) {
		t.Fatal("answer")
	}
	if m.answer("l1", "x", imsSwitchResult{Accepted: true, Code: "started"}) {
		t.Fatal("a second result was taken")
	}
	if r := <-c.done; r.Code != "started" {
		t.Fatalf("%+v", r)
	}
	if imsSwitchWait > 30*time.Second || imsSwitchWait < imsSwitchPickup+15*time.Second {
		t.Fatalf("wait %s has no headroom over pickup %s", imsSwitchWait, imsSwitchPickup)
	}
}

func TestIMSSwitchTimeouts(t *testing.T) {
	defer livePairs.set("", nil, time.Time{}, false)
	r := newLinkDNSRig(t)
	s := &Server{api: r.api, d: Deps{Link: r.svc, Log: slog.New(slog.DiscardHandler)}}
	s.registerLinkPair()
	s.registerClusterSwitchover()
	ims := r.pair(t, link.PeerEasyIMS, "ims.example.net", "192.0.2.10", auth.PermLinkPeer)
	r.as(ims)
	pair := map[string]any{"node": "a", "nodes": []any{map[string]any{"id": "a", "role": "active"}, map[string]any{"id": "b", "role": "standby"}}}
	post := func() *httptest.ResponseRecorder {
		return r.api.Post("/link/pair-state", "X-EasyCore-Features: switchover", map[string]any{"pair": pair})
	}
	post()
	w, p := imsSwitchWait, imsSwitchPickup
	defer func() { imsSwitchWait, imsSwitchPickup = w, p }()
	ctx := context.Background()
	var pd *ProblemDetails

	// Never picked up: a clear error naming the pickup time.
	imsSwitchWait, imsSwitchPickup = 300*time.Millisecond, 50*time.Millisecond
	_, err := s.switchIMS(ctx, switchReq{Pair: "ims", Node: "b"})
	if !errors.As(err, &pd) || pd.Status != http.StatusGatewayTimeout || !strings.Contains(pd.Detail, "did not pick up") {
		t.Fatalf("not picked up: %v", err)
	}
	// Picked up but never answered.
	imsSwitchWait, imsSwitchPickup = 200*time.Millisecond, 100*time.Millisecond
	errc := make(chan error, 1)
	go func() { _, err := s.switchIMS(ctx, switchReq{Pair: "ims", Node: "b"}); errc <- err }()
	for taken := false; !taken; time.Sleep(5 * time.Millisecond) {
		var ans LinkPairStateAnswer
		_ = json.Unmarshal(post().Body.Bytes(), &ans)
		taken = ans.Switchover != nil
	}
	err = <-errc
	if !errors.As(err, &pd) || pd.Status != http.StatusGatewayTimeout || !strings.Contains(pd.Detail, "did not confirm") {
		t.Fatalf("not answered: %v", err)
	}
	// An accepted answer without a reason gets the standard one.
	imsSwitchWait, imsSwitchPickup = 5*time.Second, 5*time.Second
	done := make(chan *HASwitchoverResult, 1)
	go func() { res, _ := s.switchIMS(ctx, switchReq{Pair: "ims", Node: "b"}); done <- res }()
	var cmd *IMSSwitchCommand
	for ; cmd == nil; time.Sleep(5 * time.Millisecond) {
		var ans LinkPairStateAnswer
		_ = json.Unmarshal(post().Body.Bytes(), &ans)
		cmd = ans.Switchover
	}
	r.api.Post("/link/switchover-result", map[string]any{"id": cmd.ID, "accepted": true, "code": "started", "reason": ""})
	if res := <-done; res == nil || !res.Accepted || res.Reason != imsStartedReason {
		t.Fatalf("accepted: %+v", res)
	}
}
