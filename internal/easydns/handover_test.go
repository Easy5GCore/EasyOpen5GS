package easydns

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakePlan is the core plan: its DNS mode, and the deployments asked.
type fakePlan struct {
	mu       sync.Mutex
	mode     string
	servers  []string
	address  string
	deployed bool
	busy     string
	calls    [][]string
	failNext error
	version  uint64
	// BGP: the core's speakers, the EasyDNS peers deployed.
	speakers   []BGPSpeaker
	peers      []BGPPeer
	bgpDeploys int
}

func (p *fakePlan) DNS(_ context.Context, servers []string, _ string) (PlanDNS, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	mode := p.mode
	if mode == "" {
		mode = "local"
	}
	return PlanDNS{Deployed: p.deployed, Mode: mode, Servers: p.servers, Address: p.address, BIND: p.address, Busy: p.busy, Version: p.version,
		Resolver: Change{Now: []string{"127.0.0.1"}, After: servers}, UE: []UEDNS{}, SMF: SMFChange{Now: []string{p.address}, After: servers, Dropped: []string{}},
		Names: []LookupName{{Name: "amf.5gc.mnc001.mcc001.3gppnetwork.org.", Type: "A", Data: "203.0.113.8"}, {Name: "upf.lo.example.", Type: "A", Data: "127.0.9.7"}}}, nil
}

func (p *fakePlan) SetDNS(_ context.Context, servers []string, _, _ string) (uint64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, slices.Clone(servers))
	if p.failNext != nil {
		err := p.failNext
		p.failNext = nil
		return 0, err
	}
	p.version++
	if len(servers) > 0 {
		p.mode, p.servers = "easydns", slices.Clone(servers)
	} else {
		p.mode, p.servers = "", nil
	}
	return 100 + p.version, nil
}

func (p *fakePlan) Wait(context.Context, uint64) error { return nil }

func (p *fakePlan) BGP(context.Context) (CoreBGP, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return CoreBGP{ASN: 65030, Speakers: slices.Clone(p.speakers), Pools: []string{"10.45.0.0/16"}, Peers: slices.Clone(p.peers)}, nil
}

func (p *fakePlan) SetBGP(_ context.Context, peers []BGPPeer, _ string) (uint64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.peers = slices.Clone(peers)
	p.version++
	p.bgpDeploys++
	return 200 + p.version, nil
}

func (p *fakePlan) local() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.mode == ""
}

// fakeResolver answers the names at the given servers (127.0.0.1 while
// BIND runs).
type fakeResolver struct {
	plan  *fakePlan
	wrong map[string]bool // servers that answer wrong
}

func (r *fakeResolver) resolve(_ context.Context, server, name string) ([]string, error) {
	if server == bindServer && !r.plan.local() {
		return nil, errors.New("connection refused")
	}
	if r.wrong[server] {
		return []string{"198.51.100.99"}, nil
	}
	switch name {
	case "amf.5gc.mnc001.mcc001.3gppnetwork.org.":
		return []string{"203.0.113.8"}, nil
	case "upf.lo.example.":
		return []string{"127.0.9.7"}, nil
	}
	return nil, errors.New("no such host")
}

func withHandover(h *harness, corePaired bool) (*fakePlan, *fakeResolver) {
	p := &fakePlan{address: "192.0.2.39", deployed: true, version: 7, speakers: []BGPSpeaker{{Address: "198.51.100.71"}}}
	if corePaired {
		p.speakers = []BGPSpeaker{{Node: "a", Address: "198.51.100.71"}, {Node: "b", Address: "198.51.100.72"}}
	}
	r := &fakeResolver{plan: p, wrong: map[string]bool{}}
	h.s.d.Plan, h.s.d.Resolve, h.s.d.RouteWait, h.s.d.BGPWait = p, r.resolve, 300*time.Millisecond, 300*time.Millisecond
	if corePaired {
		h.s.d.PeerResolve = func(ctx context.Context, req ResolveRequest) (*ResolveReport, error) {
			return &ResolveReport{Node: "b", At: time.Now(), Results: ResolveAll(ctx, r.resolve, req.Servers, req.Names)}, nil
		}
	}
	return p, r
}

// peered re-runs the adoption so its bgp step peers the core with EasyDNS.
func peered(t *testing.T, h *harness) {
	t.Helper()
	if _, err := h.s.Retry(context.Background(), RetryRequest{}, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err != nil {
		t.Fatalf("re-run: %v", err)
	}
	if st := h.rec(t).State; st != StateDone {
		t.Fatalf("re-run: %s %+v", st, h.rec(t).LastError)
	}
}

func listeners(t *testing.T, plan json.RawMessage) []string {
	t.Helper()
	m, err := decode(plan)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range list(child(m, "server"), "listeners") {
		if l, ok := e.(obj); ok {
			out = append(out, str(l, "address"))
		}
	}
	return out
}

func TestHandoverAndBack(t *testing.T) {
	h := adoptStandalone(t)
	plan, _ := withHandover(h, false)
	peered(t, h)
	ctx := context.Background()
	h.w.routes, h.w.routeHolds = []string{"192.0.2.39/32"}, 2 // withdrawn after two reads
	pv, err := h.s.HandoverPreview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !pv.Ready || len(pv.Blockers) != 0 || pv.Mode != "local" || !pv.Adopt || len(pv.Named) != 1 {
		t.Fatalf("preview: %+v", pv)
	}
	if strings.Join(pv.Steps, ",") != "checks,resolve,core,withdrawn,adopt,verify" {
		t.Fatalf("steps %v", pv.Steps)
	}
	if len(pv.Servers) != 1 || pv.Servers[0].Name != "ns1" || pv.Servers[0].Address != "192.0.2.30" {
		t.Fatalf("servers %+v", pv.Servers)
	}
	if _, err := h.s.Handover(ctx, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err != nil {
		t.Fatalf("%v (%+v)", err, h.rec(t).Handover)
	}
	ho := h.rec(t).Handover
	if ho.State != HStateDone || ho.Adopted != "192.0.2.39" || ho.AdoptInterface != AdoptInterface || ho.DeployJob == 0 || ho.PlanBefore != 8 {
		t.Fatalf("handover: %+v", ho)
	}
	for _, st := range ho.Steps {
		if st.State != SDone {
			t.Errorf("step %s: %s %s", st.Name, st.State, st.Detail)
		}
	}
	if plan.local() || strings.Join(plan.servers, ",") != "192.0.2.30" {
		t.Fatalf("plan %q %v", plan.mode, plan.servers)
	}
	n := h.w.nodes["a"]
	if !strings.Contains(string(n.db.model), `"192.0.2.39/32"`) || !strings.Contains(string(n.db.model), AdoptInterface) {
		t.Fatalf("network: %s", n.db.model)
	}
	if !slices.Contains(listeners(t, n.db.applied), "192.0.2.39") {
		t.Fatalf("listeners %v", listeners(t, n.db.applied))
	}
	if st, _ := h.s.Status(ctx); st.Handover == nil || st.Handover.State != HStateDone || st.Handover.Adopted != "192.0.2.39" {
		t.Fatalf("status: %+v", st.Handover)
	}
	// The core's names depend on EasyDNS now: no release, no second handover.
	if _, err := h.s.Release(ctx, ReleaseRequest{}, "admin"); err == nil || !strings.Contains(err.Error(), "take the DNS back") {
		t.Fatalf("release: %v", err)
	}
	if _, err := h.s.Handover(ctx, "admin"); err == nil {
		t.Fatal("a second handover ran")
	}
	// Take DNS Back.
	if _, err := h.s.Revert(ctx, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err != nil {
		t.Fatalf("%v (%+v)", err, h.rec(t).Handover.Rollback)
	}
	ho = h.rec(t).Handover
	if ho.State != HStateReverted || ho.Adopted != "" || ho.Rollback == nil || !ho.Rollback.OK {
		t.Fatalf("reverted: %+v %+v", ho, ho.Rollback)
	}
	var names []string
	for _, st := range ho.Rollback.Steps {
		names = append(names, st.Name+"="+st.State)
	}
	if strings.Join(names, ",") != "unadopt=done,restore=done,bind=done" {
		t.Fatalf("rollback steps %v", names)
	}
	if !plan.local() || strings.Contains(string(n.db.model), "192.0.2.39") || slices.Contains(listeners(t, n.db.applied), "192.0.2.39") {
		t.Fatalf("not taken back: plan %q, model %s", plan.mode, n.db.model)
	}
	if _, err := h.s.Revert(ctx, "admin"); err == nil {
		t.Fatal("took back twice")
	}
}

func TestHandoverRollsBack(t *testing.T) {
	h := adoptStandalone(t)
	plan, _ := withHandover(h, false)
	peered(t, h)
	ctx := context.Background()
	h.w.routes, h.w.routeHolds = []string{"192.0.2.39/32"}, -1 // another router keeps announcing it
	if _, err := h.s.Handover(ctx, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err == nil {
		t.Fatal("the handover succeeded")
	}
	ho := h.rec(t).Handover
	if ho.State != HStateRolledBack || ho.LastError == nil || ho.LastError.Code != "easydns.handover_route" || ho.LastError.Step != HStepWithdrawn {
		t.Fatalf("handover: %+v %+v", ho, ho.LastError)
	}
	if ho.Rollback == nil || !ho.Rollback.OK || len(ho.Rollback.Steps) != 2 || ho.Rollback.Steps[0].Name != HStepRestore || ho.Rollback.Steps[1].Name != HStepBIND {
		t.Fatalf("rollback: %+v", ho.Rollback)
	}
	if !plan.local() || len(plan.calls) != 2 || len(plan.calls[1]) != 0 {
		t.Fatalf("plan: %q %v", plan.mode, plan.calls)
	}
	// Nothing reached EasyDNS's network.
	if strings.Contains(string(h.w.nodes["a"].db.model), "192.0.2.39") {
		t.Fatal("EasyDNS took the address")
	}
	// A failed adoption is undone on EasyDNS too.
	h.w.routeHolds = 0
	h.w.fail = map[string]*Problem{"a POST /dns/plan/deploy": {Status: 500, Code: "internal", Detail: "boom"}}
	if _, err := h.s.Handover(ctx, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err == nil {
		t.Fatal("the handover succeeded")
	}
	ho = h.rec(t).Handover
	if ho.State != HStateRolledBack || ho.LastError.Code != "easydns.handover_adopt" || ho.Rollback.Steps[0].Name != HStepUnadopt {
		t.Fatalf("handover: %+v %+v", ho.LastError, ho.Rollback)
	}
	if strings.Contains(string(h.w.nodes["a"].db.model), "192.0.2.39") || slices.Contains(listeners(t, h.w.nodes["a"].db.plan), "192.0.2.39") || !plan.local() {
		t.Fatalf("not undone: %s", h.w.nodes["a"].db.model)
	}
}

func TestHandoverBlocked(t *testing.T) {
	h := adoptStandalone(t)
	plan, res := withHandover(h, false)
	ctx := context.Background()
	res.wrong["192.0.2.30"] = true
	pv, err := h.s.HandoverPreview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if pv.Ready || !slices.ContainsFunc(pv.Checks, func(c Check) bool { return !c.OK && strings.HasPrefix(c.Name, "this core node at") }) {
		t.Fatalf("preview: %+v", pv.Checks)
	}
	if _, err := h.s.Handover(ctx, "admin"); err == nil || !strings.Contains(err.Error(), "cannot run") {
		t.Fatalf("handover: %v", err)
	}
	delete(res.wrong, "192.0.2.30")
	plan.busy = "A deployment runs (job 3)"
	if pv, _ := h.s.HandoverPreview(ctx); pv.Ready || !slices.Contains(pv.Blockers, "A deployment runs (job 3)") {
		t.Fatalf("busy: %+v", pv.Blockers)
	}
	plan.busy, plan.deployed = "", false
	if pv, _ := h.s.HandoverPreview(ctx); pv.Ready {
		t.Fatal("ready undeployed")
	}
	if len(plan.calls) != 0 {
		t.Fatal("deployed while blocked")
	}
	// Nothing owned: 404.
	h2 := newHarness(t, false)
	withHandover(h2, false)
	if _, err := h2.s.HandoverPreview(ctx); err == nil {
		t.Fatal("preview without EasyDNS")
	}
}

// On an L2 core (no DNS /32) the phones' DNS moves to EasyDNS's floating
// recursive address: without one the handover refuses with a reason.
func TestHandoverL2NeedsRecursiveFloat(t *testing.T) {
	h := adoptStandalone(t)
	plan, _ := withHandover(h, false)
	plan.address = ""
	ctx := context.Background()
	rec := h.rec(t)
	rec.Addresses.Recursive = ""
	if err := h.s.d.Store.Save(ctx, rec); err != nil {
		t.Fatal(err)
	}
	pv, err := h.s.HandoverPreview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if pv.Ready || !slices.ContainsFunc(pv.Blockers, func(b string) bool { return strings.Contains(b, "floating recursive address") }) {
		t.Fatalf("blockers: %v", pv.Blockers)
	}
	// With the float (or on L3, with a /32) nothing blocks for it.
	rec.Addresses.Recursive = "192.0.2.54"
	_ = h.s.d.Store.Save(ctx, rec)
	pv, _ = h.s.HandoverPreview(ctx)
	if slices.ContainsFunc(pv.Blockers, func(b string) bool { return strings.Contains(b, "floating recursive address") }) {
		t.Fatalf("blockers: %v", pv.Blockers)
	}
}

func TestHandoverPairChecksPeer(t *testing.T) {
	h := newHarness(t, true)
	ctx := context.Background()
	if _, err := h.s.Start(ctx, StartRequest{Codes: Codes{A: h.w.nodes["a"].code(), B: h.w.nodes["b"].code()}, Addresses: pairAddresses()}, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err != nil {
		t.Fatal(err)
	}
	plan, res := withHandover(h, true)
	peered(t, h)
	pv, err := h.s.HandoverPreview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !pv.Ready || len(pv.Servers) != 2 || len(pv.Named) != 2 || !slices.Contains(pv.Steps, HStepPeer) {
		t.Fatalf("preview: %+v %+v", pv.Blockers, pv.Checks)
	}
	if _, err := h.s.Handover(ctx, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err != nil {
		t.Fatalf("%v (%+v)", err, h.rec(t).Handover)
	}
	if ho := h.rec(t).Handover; ho.State != HStateDone || strings.Join(plan.servers, ",") != "192.0.2.30,192.0.2.31" || plan.bgpDeploys != 1 {
		t.Fatalf("pair handover: %+v %v", ho, plan.servers)
	}
	// The peer answering wrong blocks the next one.
	if _, err := h.s.Revert(ctx, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err != nil {
		t.Fatal(err)
	}
	h.s.d.PeerResolve = func(context.Context, ResolveRequest) (*ResolveReport, error) {
		return nil, errors.New("the other core node does not answer")
	}
	_ = res
	if pv, _ := h.s.HandoverPreview(ctx); pv.Ready {
		t.Fatal("ready without the peer")
	}
}

func TestAdoptAndDropAddress(t *testing.T) {
	model := json.RawMessage(`{"interfaces":[{"name":"ens18","kind":"ethernet","enabled":true,"addresses":["198.51.100.30/24"]}],"routing":{"advertise":[{"prefix":"192.0.2.30/32","via":["ospf"]}]}}`)
	m, iface, err := AdoptAddress(model, AdoptInterface, "192.0.2.39")
	if err != nil || iface != AdoptInterface {
		t.Fatal(err, iface)
	}
	if !strings.Contains(string(m), `"192.0.2.39/32"`) || strings.Count(string(m), "192.0.2.39/32") != 2 {
		t.Fatalf("adopted: %s", m)
	}
	again, _, _ := AdoptAddress(m, AdoptInterface, "192.0.2.39")
	if strings.Count(string(again), "192.0.2.39/32") != 2 {
		t.Fatalf("adopted twice: %s", again)
	}
	back, _, err := DropAddress(m, "192.0.2.39")
	if err != nil || strings.Contains(string(back), "192.0.2.39") || strings.Contains(string(back), AdoptInterface) || !strings.Contains(string(back), "192.0.2.30/32") {
		t.Fatalf("dropped: %s %v", back, err)
	}
	if _, _, err := AdoptAddress(model, AdoptInterface, "nope"); err == nil {
		t.Fatal("bad address taken")
	}
	plan := json.RawMessage(`{"server":{"listeners":[{"address":"192.0.2.53","role":"auth","node":"floating"}]}}`)
	p, changed, err := AddListener(plan, "192.0.2.39", "dns-core")
	if err != nil || !changed || !slices.Contains(listeners(t, p), "192.0.2.39") {
		t.Fatalf("listener: %s %v", p, err)
	}
	if _, changed, _ := AddListener(p, "192.0.2.39", "dns-core"); changed {
		t.Fatal("added twice")
	}
	q, changed, _ := RemoveListener(p, "192.0.2.39")
	if !changed || slices.Contains(listeners(t, q), "192.0.2.39") || !slices.Contains(listeners(t, q), "192.0.2.53") {
		t.Fatalf("removed: %s", q)
	}
}

func TestBGPStep(t *testing.T) {
	h := adoptStandalone(t)
	plan, _ := withHandover(h, false)
	ctx := context.Background()
	// Without the peering the handover is blocked: no route back.
	if pv, _ := h.s.HandoverPreview(ctx); pv.Ready || !slices.ContainsFunc(pv.Checks, func(c Check) bool { return c.Name == "routes to the UE pools" && !c.OK }) {
		t.Fatalf("ready without BGP: %+v", pv.Checks)
	}
	peered(t, h)
	m, _ := decode(h.w.nodes["a"].db.model)
	b := child(child(m, "routing"), "bgp")
	if b == nil || num(b, "asn") != DefaultEasyDNSASN {
		t.Fatalf("EasyDNS BGP: %v", b)
	}
	nbs := list(b, "neighbors")
	if len(nbs) != 1 {
		t.Fatalf("neighbors %v", nbs)
	}
	n := nbs[0].(obj)
	imp := child(n, "import")
	if str(n, "address") != "198.51.100.71" || num(n, "remote_asn") != 65030 || num(n, "multihop") != 2 || str(n, "update_source") != "192.0.2.30" ||
		!flag(n, "bfd") || str(imp, "preset") != "custom" || strings.Join(strs(imp["accept"]), ",") != "10.45.0.0/16 le 32" {
		t.Fatalf("neighbor %v", n)
	}
	if len(plan.peers) != 1 || plan.peers[0] != (BGPPeer{Node: "a", Address: "192.0.2.30", ASN: DefaultEasyDNSASN, UpdateSource: "198.51.100.71", BFD: true, Multihop: 2}) || plan.bgpDeploys != 1 {
		t.Fatalf("core peers %+v (%d deploys)", plan.peers, plan.bgpDeploys)
	}
	v, err := h.s.BGP(ctx)
	if err != nil || len(v.Sessions) != 1 || v.Sessions[0].State != "Established" || len(v.Routes) != 1 || !v.Routes[0].OK {
		t.Fatalf("view %+v %v", v, err)
	}
	// A re-run changes nothing.
	peered(t, h)
	if plan.bgpDeploys != 1 || len(list(child(child(mustDecode(t, h.w.nodes["a"].db.model), "routing"), "bgp"), "neighbors")) != 1 {
		t.Fatal("the re-run deployed again")
	}
	// Sessions that never come up fail the step.
	h.w.bgpDown = true
	if _, err := h.s.Retry(ctx, RetryRequest{}, "admin"); err != nil {
		t.Fatal(err)
	}
	_ = h.jobs.wait(t)
	r := h.rec(t)
	if r.State != StateFailed || r.LastError == nil || r.LastError.Code != "easydns.bgp_down" || r.LastError.Step != StepBGP {
		t.Fatalf("bgp down: %s %+v", r.State, r.LastError)
	}
	// The same core AS on EasyDNS is refused.
	if _, _, err := PeerCore(json.RawMessage(`{"routing":{"bgp":{"asn":65030,"neighbors":[]}}}`), CoreBGP{ASN: 65030}, "192.0.2.30", DefaultEasyDNSASN); err == nil {
		t.Fatal("iBGP accepted")
	}
	out, err := UnpeerCore(h.w.nodes["a"].db.model)
	if err != nil || strings.Contains(string(out), "198.51.100.71") {
		t.Fatalf("unpeer: %s %v", out, err)
	}
}

func TestUESourceCheck(t *testing.T) {
	h := adoptStandalone(t)
	_, res := withHandover(h, false)
	peered(t, h)
	src := []UESource{{DNN: "internet", Pool: "10.45.0.0/16", Address: "10.45.0.1"}}
	var asked []string
	h.s.d.ResolveFrom = func(ctx context.Context, server, name, from string) ([]string, error) {
		asked = append(asked, server+"<"+from)
		return res.resolve(ctx, server, name)
	}
	servers := nameServers(h.rec(t))
	names := []LookupName{{Name: "amf.5gc.mnc001.mcc001.3gppnetwork.org.", Type: "A", Data: "203.0.113.8"}}
	cs := h.s.ueSourceChecks(context.Background(), servers, names, src)
	if len(cs) != 1 || !cs[0].OK || strings.Join(asked, ",") != "192.0.2.30<10.45.0.1" {
		t.Fatalf("checks %+v asked %v", cs, asked)
	}
	res.wrong["192.0.2.30"] = true
	if cs := h.s.ueSourceChecks(context.Background(), servers, names, src); cs[0].OK {
		t.Fatal("a wrong answer passed")
	}
}

func mustDecode(t *testing.T, raw json.RawMessage) obj {
	t.Helper()
	m, err := decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// The model EasyDNS (a pair's active node b) holds, in the shape the live
// one has: routing with OSPF only, the node's own loopback on
// dummy-loopback. The core's BGP neighbor must carry every field EasyDNS's
// schema requires (password_set) and a source that is an address of the
// node whose model it is, not node a's.
const liveShapedModel = `{"interfaces":[
 {"name":"eth0","kind":"ethernet","enabled":true,"addresses":["198.51.100.18/24"]},
 {"name":"ens19","kind":"ethernet","enabled":true,"addresses":["203.0.113.18/24"]},
 {"name":"dummy-loopback","kind":"dummy","enabled":true,"addresses":["192.0.2.31/32"]}],
 "routes":[],
 "routing":{"advanced":"","advertise":[],"bfd":{"multiplier":3,"rx_ms":300,"tx_ms":300},
  "import":{"accept":[],"preset":"all","prefer_learned_default":false},"ospf":{"graceful_restart":false,"ipv6":false},
  "router_id":"203.0.113.18","transits":[{"interface":"ens19"}]}}`

func TestPeerCoreLiveShape(t *testing.T) {
	c := CoreBGP{ASN: 65030, Speakers: []BGPSpeaker{{Node: "a", Address: "198.51.100.71"}, {Node: "b", Address: "198.51.100.72"}}, Pools: []string{"10.45.0.0/24"}}
	out, asn, err := PeerCore(json.RawMessage(liveShapedModel), c, "192.0.2.30", DefaultEasyDNSASN)
	if err != nil || asn != DefaultEasyDNSASN {
		t.Fatalf("%v %d", err, asn)
	}
	m, _ := decode(out)
	nbs := list(child(child(m, "routing"), "bgp"), "neighbors")
	if len(nbs) != 2 {
		t.Fatalf("neighbors %v", nbs)
	}
	for _, e := range nbs {
		n := e.(obj)
		// Every property EasyDNS's schema requires of a neighbor.
		for _, k := range []string{"address", "remote_asn", "auth", "password_set", "keepalive", "hold", "bfd", "bfd_strict", "multihop",
			"max_prefix", "max_prefix_mode", "max_prefix_retry", "shutdown"} {
			if _, ok := n[k]; !ok {
				t.Errorf("neighbor lacks %q: %v", k, n)
			}
		}
		if str(n, "update_source") != "192.0.2.31" {
			t.Errorf("update source %q, want the model's own loopback", str(n, "update_source"))
		}
	}
}

// EasyDNS's problem details (title, detail, every errors[] entry) reach the
// adoption step's error and the job's.
func TestProblemDetailsSurface(t *testing.T) {
	p := &Problem{Status: 422, Code: "invalid", Title: "Unprocessable Entity", Detail: "validation failed",
		Errors: []ProblemError{{Location: "body.routing.bgp.neighbors[0]", Message: "expected required property password_set to be present"}}}
	for _, want := range []string{"422", "invalid", "Unprocessable Entity", "validation failed", "body.routing.bgp.neighbors[0]", "password_set"} {
		if !strings.Contains(p.Error(), want) {
			t.Errorf("Error() lacks %q: %s", want, p.Error())
		}
	}
	h := adoptStandalone(t)
	withHandover(h, false)
	h.w.fail["a POST /network/preview"] = p
	if _, err := h.s.Retry(context.Background(), RetryRequest{}, "admin"); err != nil {
		t.Fatal(err)
	}
	_ = h.jobs.wait(t)
	r := h.rec(t)
	if r.State != StateFailed || r.LastError == nil || r.LastError.Code == "" ||
		!strings.Contains(r.LastError.Detail, "password_set") || !strings.Contains(r.LastError.Detail, "neighbors[0]") {
		t.Fatalf("%s %+v", r.State, r.LastError)
	}
}

// EasyDNS refuses a network change while a DNS deployment runs: the core
// waits for the revision to be accepted and retries the 503, noting each wait.
func TestNetworkWaitsForBusyEasyDNS(t *testing.T) {
	h := adoptStandalone(t)
	ctx := context.Background()
	rec := h.rec(t)
	p, err := h.s.ownPair(ctx, rec)
	if err != nil {
		t.Fatal(err)
	}
	change := func(m json.RawMessage) (json.RawMessage, string, error) {
		return AdoptAddress(m, AdoptInterface, "192.0.2.39")
	}
	var notes []string
	note := func(f string, a ...any) {
		s := fmt.Sprintf(f, a...)
		notes = append(notes, s)
		// EasyDNS takes the revision once the push has said it waits for it, not on a timer: a slow run (-race,
		// a busy CI host) let a timer fire before the push looked, so it never waited.
		if strings.Contains(s, "has accepted revision") {
			h.w.mu.Lock()
			h.w.nodes["a"].db.sources[0].AcceptedRevision = h.w.nodes["a"].db.sources[0].Revision
			h.w.mu.Unlock()
		}
	}

	// The revision is not accepted yet: it is waited for.
	h.w.mu.Lock()
	h.w.nodes["a"].db.sources[0].Revision = h.w.nodes["a"].db.sources[0].AcceptedRevision + 1
	h.w.mu.Unlock()
	// Then 503 busy twice, then 200.
	h.w.mu.Lock()
	h.w.busy = map[string]int{"a POST /network/apply": 2}
	h.w.mu.Unlock()
	if _, err := h.s.pushModel(ctx, rec, p, change, note); err != nil {
		t.Fatalf("%v (%q)", err, notes)
	}
	if !strings.Contains(string(h.w.nodes["a"].db.model), "192.0.2.39/32") {
		t.Fatal("the change never reached EasyDNS")
	}
	joined := strings.Join(notes, "\n")
	if strings.Count(joined, "EasyDNS is busy") != 2 || !strings.Contains(joined, "has accepted revision") {
		t.Fatalf("notes: %q", notes)
	}

	// Busy for longer than BusyWait: it fails, saying so.
	h.s.d.BusyWait = 30 * time.Millisecond
	h.w.mu.Lock()
	h.w.busy = map[string]int{"a POST /network/apply": 1000}
	h.w.mu.Unlock()
	drop := func(m json.RawMessage) (json.RawMessage, string, error) { return DropAddress(m, "192.0.2.39") }
	if _, err := h.s.pushModel(ctx, rec, p, drop, note); err == nil || !strings.Contains(err.Error(), "still busy") {
		t.Fatalf("err: %v", err)
	}
}
