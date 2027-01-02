package api

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/cluster"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

// The Wi-Fi gateway's block as the contract gives it.
const agwBlockJSON = `{"sessions":12,"by_access_mode":{"auth_only":10,"tunnel":2,"vlan":0},"default_mode":"auth_only","tunnels":3,"aaa":{"address":"203.0.113.11","connected":true},"s2a":{"peer":"198.51.100.37","echo":"healthy"},"radsec":false}`

var testAGWKey = bytes.Repeat([]byte{0x3c}, 32)

// fakeAGW is one EasyAGW node: the EasyCore-HA controller built for EasyAGW
// (product agw), its role with the floating RADIUS address and its "agw"
// block, and the same signed switchover as the ePDG's.
type fakeAGW struct {
	*fakeEPDG
	product  string // "agw" unless set
	floating []string
	block    string // the role's agw block (JSON), "" for none
}

func (f *fakeAGW) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/ha/role" {
		f.fakeEPDG.ServeHTTP(w, r)
		return
	}
	product := f.product
	if product == "" {
		product = "agw"
	}
	role := map[string]any{"product": product, "version": "v0.2.0", "paired": true, "healthy": true, "node": f.node, "role": f.role, "hostname": "EASYAGW-00101" + map[string]string{"a": "", "b": "-B"}[f.node],
		"management": "198.51.100.7" + map[string]string{"a": "0", "b": "1"}[f.node], "loopback": "192.0.2.7" + map[string]string{"a": "0", "b": "1"}[f.node],
		"peer":     map[string]any{"node": f.peer, "role": map[string]string{"active": "standby", "standby": "active"}[f.role]},
		"floating": f.floating, "health": map[string]any{"link_up": true, "heartbeat_up": true}}
	if f.signed {
		role["switchover"] = map[string]any{"signed": 1, "key_id": epdgKeyID(f.key)}
	}
	if f.block != "" {
		role["agw"] = json.RawMessage(f.block)
	}
	_ = json.NewEncoder(w).Encode(role)
}

func agwNodes(t *testing.T, fs ...http.Handler) []string {
	t.Helper()
	agwPolls = epdgCache{}
	t.Cleanup(func() { agwPolls = epdgCache{} })
	var nodes []string
	for _, f := range fs {
		srv := httptest.NewServer(f)
		t.Cleanup(srv.Close)
		nodes = append(nodes, netip.MustParseAddrPort(strings.TrimPrefix(srv.URL, "http://")).String())
	}
	return nodes
}

func agwFakes(key []byte) (*fakeAGW, *fakeAGW) {
	a := &fakeAGW{fakeEPDG: &fakeEPDG{node: "a", peer: "b", role: "active", key: key, signed: true, code: "started", reason: "releasing"},
		floating: []string{"192.0.2.50", "192.0.2.51"}, block: agwBlockJSON}
	b := &fakeAGW{fakeEPDG: &fakeEPDG{node: "b", peer: "a", role: "standby", key: key, signed: true},
		floating: []string{}, block: `{"sessions":0}`}
	return a, b
}

func TestHAClusterAGWPoll(t *testing.T) {
	ctx := context.Background()
	a, b := agwFakes(testAGWKey)
	nodes := agwNodes(t, a, b)
	p := agwSpec.pair(ctx, nil, nodes)
	if p.Kind != cluster.KindAGW || p.Product != "EasyAGW" || p.Source != "poll" || p.State != "ok" || !p.Paired || p.Active != "a" || p.Name != "EASYAGW-00101" {
		t.Fatalf("pair %+v", p)
	}
	if len(p.Nodes) != 2 || p.Nodes[0].Role != "active" || p.Nodes[1].Role != "standby" || p.Nodes[1].Hostname != "EASYAGW-00101-B" || p.Nodes[0].Loopback != "192.0.2.70" {
		t.Fatalf("nodes %+v", p.Nodes)
	}
	// The first floating address is the RADIUS address (TWAG_IP), any other a service address; both on the active node.
	want := []cluster.Address{{Address: "192.0.2.50", Purpose: "agw", Holder: "a"}, {Address: "192.0.2.51", Purpose: "agw-service", Holder: "a"}}
	if got, _ := json.Marshal(p.Floating); string(got) != string(must(json.Marshal(want))) {
		t.Fatalf("floating %s", got)
	}
	// The active node's block, passed on as the contract shapes it (not the standby's).
	if got, _ := json.Marshal(p.AGW); string(got) != agwBlockJSON {
		t.Fatalf("agw block %s", got)
	}
	if p.Health == nil || p.Health.LinkUp == nil || !*p.Health.LinkUp {
		t.Fatalf("health %+v", p.Health)
	}

	// Node B active now: its block, and the address it holds.
	a.role, b.role, b.block, a.block = "standby", "active", agwBlockJSON, `{"sessions":0}`
	a.floating, b.floating = []string{}, []string{"192.0.2.50"}
	agwPolls = epdgCache{}
	p = agwSpec.pair(ctx, nil, nodes)
	if p.Active != "b" || p.AGW == nil || *p.AGW.Sessions != 12 || p.Floating[0].Holder != "b" {
		t.Fatalf("b active: %+v", p)
	}

	// An older controller (no agw block): the pair, without the block.
	b.block = ""
	agwPolls = epdgCache{}
	if p = agwSpec.pair(ctx, nil, nodes); p.AGW != nil || p.State != "ok" {
		t.Fatalf("no block: %+v", p)
	}
	if got, _ := json.Marshal(p); strings.Contains(string(got), `"agw":`) {
		t.Fatalf("an absent block is left out: %s", got)
	}

	// Node B silent: degraded, still the gateway; its block is gone with it.
	b.block = agwBlockJSON
	agwPolls = epdgCache{}
	one := agwNodes(t, a)
	one = append(one, "127.0.0.1:1")
	a.role, a.peer = "active", "b"
	a.block = agwBlockJSON
	p = agwSpec.pair(ctx, nil, one)
	if p.State != "degraded" || !strings.HasPrefix(p.Reason, "a Wi-Fi gateway node does not answer its role: ") || p.AGW == nil {
		t.Fatalf("b silent: %+v", p)
	}
}

func TestHAClusterAGWAbsentUnknownAndForeign(t *testing.T) {
	ctx := context.Background()
	// No nodes, no trusted Wi-Fi in the plan: not part of this stack.
	if p := agwSpec.pair(ctx, nil, nil); p.State != "absent" || p.Kind != "agw" || p.Product != "EasyAGW" {
		t.Fatalf("absent: %+v", p)
	}
	off := &core.Site{}
	if p := agwSpec.pair(ctx, off, []string{}); p.State != "absent" {
		t.Fatalf("plan without Wi-Fi: %+v", p)
	}
	// Trusted Wi-Fi on, nodes not set: unknown, with what to do.
	on := &core.Site{TWAG: core.TWAG{Enabled: true, Nodes: []string{"192.0.2.70"}}}
	p := agwSpec.pair(ctx, on, nil)
	if p.State != "unknown" || p.Source != "none" || p.Reason != "the Wi-Fi gateway nodes' management addresses are not set (PUT /ha/cluster/agw): its pair cannot be read" || len(p.Floating) != 0 {
		t.Fatalf("unknown: %+v", p)
	}
	// The ePDG's nodes set as the Wi-Fi gateway's: not its pair.
	e := &fakeAGW{fakeEPDG: &fakeEPDG{node: "a", peer: "b", role: "active"}, product: "epdg"}
	p = agwSpec.pair(ctx, nil, agwNodes(t, e))
	if p.State != "unknown" || !strings.Contains(p.Reason, "no Wi-Fi gateway node answers its role") || !strings.Contains(p.Reason, "it is the epdg controller, not the Wi-Fi gateway's") {
		t.Fatalf("foreign: %+v", p)
	}
	// And the other way round: a Wi-Fi gateway at the ePDG's nodes.
	g := &fakeAGW{fakeEPDG: &fakeEPDG{node: "a", peer: "b", role: "active"}}
	epdgPolls = epdgCache{}
	t.Cleanup(func() { epdgPolls = epdgCache{} })
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	ep := epdgSpec.pair(ctx, nil, []string{strings.TrimPrefix(srv.URL, "http://")})
	if ep.State != "unknown" || !strings.Contains(ep.Reason, "it is the agw controller, not the ePDG's") {
		t.Fatalf("agw at the ePDG's nodes: %+v", ep)
	}
}

func TestHAClusterModelListsAGWOnlyWhenPresent(t *testing.T) {
	ctx := context.Background()
	s := epdgServer(t)
	m := s.clusterModel(ctx)
	kinds := []string{}
	for _, p := range m.Pairs {
		kinds = append(kinds, p.Kind)
	}
	if strings.Join(kinds, ",") != "core,ims,epdg,dns" {
		t.Fatalf("no Wi-Fi gateway: %v", kinds)
	}
	if strings.Join(cluster.Kinds, ",") != "core,ims,epdg,dns" {
		t.Fatalf("Kinds is the four always listed: %v", cluster.Kinds)
	}
	// Switching a Wi-Fi gateway the stack does not have.
	if _, _, err := s.clusterSwitchover(ctx, switchReq{Pair: "agw", Node: "b"}); err == nil || !strings.Contains(err.Error(), "not part of this stack") {
		t.Fatalf("absent: %v", err)
	}
	if _, _, err := s.clusterSwitchover(ctx, switchReq{Pair: "wifi", Node: "b"}); err == nil || !strings.Contains(err.Error(), "core, ims, epdg, dns or agw") {
		t.Fatalf("unknown pair: %v", err)
	}
	if sw := s.switchFor(ctx, cluster.Absent(cluster.KindAGW, "EasyAGW")); sw.Reason != cluster.SwitchAbsent {
		t.Fatalf("switch absent: %+v", sw)
	}
}

func TestAGWSwitchoverSigned(t *testing.T) {
	ctx := context.Background()
	s := epdgServer(t)
	a, b := agwFakes(testAGWKey)
	a.role, b.role = "standby", "active"
	b.code, b.reason = "started", "releasing"
	nodes := agwNodes(t, a, b)
	p := agwSpec.pair(ctx, nil, nodes)
	if sw := s.roleSwitch(ctx, agwSpec, nil, p); sw.Reason != "Wi-Fi Gateway Nodes Not Set" {
		t.Fatalf("no nodes: %+v", sw)
	}
	if sw := s.roleSwitch(ctx, agwSpec, nodes, p); sw.Available || sw.Reason != "Wi-Fi Gateway Switchover Key Not Set" {
		t.Fatalf("no key: %+v", sw)
	}
	if _, err := s.switchRole(ctx, agwSpec, nodes, switchReq{Pair: "agw", Node: "a"}); err == nil ||
		!strings.Contains(err.Error(), "the Wi-Fi gateway switchover key is not set: run easycore-ha switchover-key on a Wi-Fi gateway node and PUT /ha/cluster/agw/switchover-key") {
		t.Fatalf("no key switch: %v", err)
	}
	// The ePDG's key is not the Wi-Fi gateway's: kept apart.
	_, _ = s.secrets.Put(ctx, epdgKeySecret, hex.EncodeToString(testEPDGKey), "")
	if sw := s.roleSwitch(ctx, agwSpec, nodes, p); sw.Reason != "Wi-Fi Gateway Switchover Key Not Set" {
		t.Fatalf("the ePDG's key: %+v", sw)
	}
	// Another pair's key under the Wi-Fi gateway's name.
	_, _ = s.secrets.Put(ctx, agwKeySecret, hex.EncodeToString(testEPDGKey), "")
	if sw := s.roleSwitch(ctx, agwSpec, nodes, p); sw.Reason != "Wi-Fi Gateway Switchover Key Does Not Match" {
		t.Fatalf("other key: %+v", sw)
	}
	// Its own key: switchable, the call goes to the active node, signed.
	_, _ = s.secrets.Put(ctx, agwKeySecret, hex.EncodeToString(testAGWKey), "")
	if sw := s.roleSwitch(ctx, agwSpec, nodes, p); !sw.Available {
		t.Fatalf("key set: %+v", sw)
	}
	r, err := s.switchRole(ctx, agwSpec, nodes, switchReq{Pair: "agw", Node: "a", User: "pat", Origin: "EasyIMS ims-a"})
	if err != nil || !r.Accepted || r.Reason != "releasing" {
		t.Fatalf("switch: %+v %v", r, err)
	}
	if len(b.got) != 1 || b.got[0]["node"] != "a" || b.got[0]["user"] != "pat" || len(a.got) != 0 {
		t.Fatalf("calls: a %v b %v", a.got, b.got)
	}
	// A single node: nothing to switch.
	single := p
	single.Paired = false
	if sw := s.roleSwitch(ctx, agwSpec, nodes, single); sw.Reason != cluster.SwitchSingle {
		t.Fatalf("single: %+v", sw)
	}
	// An older controller without the signed call.
	a.signed, b.signed = false, false
	agwPolls = epdgCache{}
	if sw := s.roleSwitch(ctx, agwSpec, nodes, p); sw.Reason != "Wi-Fi Gateway Too Old To Switch" {
		t.Fatalf("old: %+v", sw)
	}
	// Nobody answers.
	agwPolls = epdgCache{}
	if sw := s.roleSwitch(ctx, agwSpec, []string{"127.0.0.1:1"}, p); sw.Reason != "Wi-Fi Gateway Not Answering" {
		t.Fatalf("silent: %+v", sw)
	}
}

func TestAGWClusterEndpoints(t *testing.T) {
	var audits []audit.Entry
	c, _ := pairFixture(t, readyPeer(), `{}`)
	_, api := humatest.New(t)
	p := &auth.Principal{UserID: 1, Username: "pat", Permissions: map[auth.Permission]bool{auth.PermHAWrite: true, auth.PermHARead: true}}
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) { next(huma.WithValue(ctx, principalKey, p)) })
	kv := &memKV{}
	s := &Server{api: api, d: Deps{Log: slog.New(slog.DiscardHandler), HA: c}, secrets: kv, onAudit: func(e audit.Entry) { audits = append(audits, e) }}
	s.registerCluster()
	key := hex.EncodeToString(testAGWKey)
	resp := api.Put("/ha/cluster/agw/switchover-key", map[string]any{"key": strings.ToUpper(key)})
	var v ClusterAGWView
	if resp.Code != http.StatusOK || json.Unmarshal(resp.Body.Bytes(), &v) != nil || !v.SwitchoverKey.Set || v.SwitchoverKey.KeyID != epdgKeyID(testAGWKey) {
		t.Fatalf("put: %d %s", resp.Code, resp.Body)
	}
	if strings.Contains(strings.ToLower(resp.Body.String()), key) || kv.m[agwKeySecret] != key || kv.m[epdgKeySecret] != "" {
		t.Fatal("the key is shown, not stored, or stored as the ePDG's")
	}
	if len(audits) != 1 || audits[0].Action != "ha.cluster.agw_key" {
		t.Fatalf("audit %+v", audits)
	}
	if resp := api.Get("/ha/cluster/agw"); resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), `"key_id":"`+epdgKeyID(testAGWKey)+`"`) || !strings.Contains(resp.Body.String(), `"nodes":[]`) {
		t.Fatalf("get: %d %s", resp.Code, resp.Body)
	}
	// The nodes: checked (an address each, each once); no database here.
	if resp := api.Put("/ha/cluster/agw", map[string]any{"nodes": []string{"not-an-address"}}); resp.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad node: %d", resp.Code)
	}
	if resp := api.Put("/ha/cluster/agw", map[string]any{"nodes": []string{"198.51.100.70", " 198.51.100.70"}}); resp.Code != http.StatusUnprocessableEntity {
		t.Fatalf("twice: %d", resp.Code)
	}
	if resp := api.Put("/ha/cluster/agw", map[string]any{"nodes": []string{"198.51.100.70", "198.51.100.71:7846"}}); resp.Code != http.StatusServiceUnavailable {
		t.Fatalf("no database: %d %s", resp.Code, resp.Body)
	}
	if resp := api.Delete("/ha/cluster/agw/switchover-key"); resp.Code != http.StatusOK || strings.Contains(resp.Body.String(), `"set":true`) || len(kv.m) != 0 {
		t.Fatalf("delete: %d %s", resp.Code, resp.Body)
	}
	p.Permissions = map[auth.Permission]bool{auth.PermHARead: true}
	if resp := api.Put("/ha/cluster/agw/switchover-key", map[string]any{"key": key}); resp.Code != http.StatusForbidden {
		t.Fatalf("ha.read only: %d", resp.Code)
	}
	if resp := api.Put("/ha/cluster/agw", map[string]any{"nodes": []string{}}); resp.Code != http.StatusForbidden {
		t.Fatalf("ha.read only nodes: %d", resp.Code)
	}
	// The switchover takes agw.
	p.Permissions = map[auth.Permission]bool{auth.PermHAWrite: true, auth.PermHARead: true}
	s.registerClusterSwitchover()
	if resp := api.Post("/ha/cluster/switchover", map[string]any{"pair": "agw", "node": "b"}); resp.Code != http.StatusNotFound || !strings.Contains(resp.Body.String(), "EasyAGW pair is not part of this stack") {
		t.Fatalf("switchover agw: %d %s", resp.Code, resp.Body)
	}
}

func TestClusterAGWStateJSON(t *testing.T) {
	var a cluster.AGWState
	if err := json.Unmarshal([]byte(agwBlockJSON), &a); err != nil {
		t.Fatal(err)
	}
	if got := string(must(json.Marshal(a))); got != agwBlockJSON {
		t.Fatalf("round trip: %s", got)
	}
	if *a.ByAccessMode.Tunnel != 2 || !*a.AAA.Connected || a.S2a.Echo != "healthy" || *a.RadSec {
		t.Fatalf("%+v", a)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
