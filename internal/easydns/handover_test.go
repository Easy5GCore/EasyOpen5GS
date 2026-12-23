package easydns

import (
	"context"
	"encoding/json"
	"errors"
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
}

func (p *fakePlan) DNS(_ context.Context, servers []string) (PlanDNS, error) {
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

func (p *fakePlan) SetDNS(_ context.Context, servers []string, _ string) (uint64, error) {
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
	p := &fakePlan{address: "192.0.2.39", deployed: true, version: 7}
	r := &fakeResolver{plan: p, wrong: map[string]bool{}}
	h.s.d.Plan, h.s.d.Resolve, h.s.d.RouteWait = p, r.resolve, 300*time.Millisecond
	if corePaired {
		h.s.d.PeerResolve = func(ctx context.Context, req ResolveRequest) (*ResolveReport, error) {
			return &ResolveReport{Node: "b", At: time.Now(), Results: ResolveAll(ctx, r.resolve, req.Servers, req.Names)}, nil
		}
	}
	return p, r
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
	if ho.State != HStateDone || ho.Adopted != "192.0.2.39" || ho.AdoptInterface != AdoptInterface || ho.DeployJob == 0 || ho.PlanBefore != 7 {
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
	if ho := h.rec(t).Handover; ho.State != HStateDone || strings.Join(plan.servers, ",") != "192.0.2.30,192.0.2.31" {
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
