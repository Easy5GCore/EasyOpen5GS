package easydns

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/cluster"
)

func standaloneAddresses() *Addresses {
	return &Addresses{Auth: "192.0.2.53", Recursive: "192.0.2.54",
		Nodes: []NodeAddress{{Node: "a", TransitInterface: "ens18", Transit: "198.51.100.30/24", Loopback: "192.0.2.30"}}}
}

func pairAddresses() *Addresses {
	return &Addresses{Zone: "dns.example.net", UpstreamRID: "198.51.100.1", Auth: "192.0.2.53", Recursive: "192.0.2.54",
		Nodes: []NodeAddress{
			{Node: "a", TransitInterface: "ens18", Transit: "198.51.100.30/24", Loopback: "192.0.2.30", Link: "192.0.2.130"},
			{Node: "b", TransitInterface: "ens18", Transit: "198.51.100.31/24", Loopback: "192.0.2.31", Link: "192.0.2.131"},
		}}
}

// noSecrets fails when the record, the job notes or the status carry an
// owner code, an owner token, a join code or a pairing link.
func noSecrets(t *testing.T, h *harness, codes ...string) {
	t.Helper()
	rec, _ := json.Marshal(h.rec(t))
	st, _ := h.s.Status(context.Background())
	sb, _ := json.Marshal(st)
	h.jobs.mu.Lock()
	notes := strings.Join(h.jobs.notes, "\n")
	h.jobs.mu.Unlock()
	h.secrets.mu.Lock()
	var secrets []string
	for _, v := range h.secrets.m {
		secrets = append(secrets, v)
	}
	h.secrets.mu.Unlock()
	for _, where := range []struct{ name, text string }{{"record", string(rec)}, {"notes", notes}, {"status", string(sb)}} {
		for _, c := range codes {
			if c != "" && strings.Contains(where.text, c) {
				t.Fatalf("%s holds an owner code", where.name)
			}
		}
		for _, s := range secrets {
			if strings.Contains(where.text, s) {
				t.Fatalf("%s holds an owner token", where.name)
			}
		}
		for _, bad := range []string{"edns_", "SECRETCODE", "JOIN-", "edns-owner1:"} {
			if strings.Contains(where.text, bad) {
				t.Fatalf("%s holds %q", where.name, bad)
			}
		}
	}
}

func TestInspect(t *testing.T) {
	w := newWorld(t, false)
	infos := Inspect(Codes{A: "  " + w.nodes["a"].code() + "\n", B: "edns-owner1:nope"})
	if !infos[0].Given || !infos[0].Valid || infos[0].Address != "127.0.0.1" || infos[0].Fingerprint != w.nodes["a"].fp || infos[0].Port == 0 {
		t.Fatalf("a: %+v", infos[0])
	}
	if !infos[1].Given || infos[1].Valid || infos[1].Error == "" {
		t.Fatalf("b: %+v", infos[1])
	}
}

func TestStartValidation(t *testing.T) {
	h := newHarness(t, true)
	ctx := context.Background()
	_, err := h.s.Start(ctx, StartRequest{Codes: Codes{A: h.w.nodes["a"].code()}}, "admin")
	if e, ok := err.(*Error); !ok || e.Code != "easydns.code_needed" || e.Node != "b" {
		t.Fatalf("pair core with one code: %v", err)
	}
	_, err = h.s.Start(ctx, StartRequest{Codes: Codes{A: h.w.nodes["a"].code(), B: h.w.nodes["a"].code()}}, "admin")
	if e, ok := err.(*Error); !ok || e.Code != "easydns.invalid" {
		t.Fatalf("the same node twice: %v", err)
	}
	bad := pairAddresses()
	bad.Nodes[1].Loopback = bad.Nodes[0].Loopback
	_, err = h.s.Start(ctx, StartRequest{Codes: Codes{A: h.w.nodes["a"].code(), B: h.w.nodes["b"].code()}, Addresses: bad}, "admin")
	if e, ok := err.(*Error); !ok || e.Code != "easydns.invalid" || !strings.Contains(e.Detail, "nodes.b.loopback") {
		t.Fatalf("duplicate loopback: %v", err)
	}
	single := newHarness(t, false)
	_, err = single.s.Start(ctx, StartRequest{Codes: Codes{A: single.w.nodes["a"].code(), B: single.w.nodes["b"].code()}}, "admin")
	if e, ok := err.(*Error); !ok || e.Code != "easydns.invalid" {
		t.Fatalf("single core with two codes: %v", err)
	}
}

func TestStandaloneAdoption(t *testing.T) {
	h := newHarness(t, false)
	ctx := context.Background()
	code := h.w.nodes["a"].code()
	if _, err := h.s.Start(ctx, StartRequest{Codes: Codes{A: code}}, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err != nil {
		t.Fatal(err)
	}
	rec := h.rec(t)
	// Claimed, then waiting for the addresses (its network gives the
	// transit only).
	if rec.State != StateNeedsInput || rec.LastError == nil || rec.LastError.Code != "easydns.addresses_needed" {
		t.Fatalf("state %s %+v", rec.State, rec.LastError)
	}
	a := rec.node("a")
	if !a.Claimed || a.Secret != "easydns.owner.a" || a.TokenPrefix == "" || a.Hostname != "easydns-a" {
		t.Fatalf("node a: %+v", a)
	}
	if na := rec.Addresses.Node("a"); na.Transit != "198.51.100.30/24" || na.TransitInterface != "ens18" || na.Management != "127.0.0.1" {
		t.Fatalf("prefill: %+v", na)
	}
	if !slices.Contains(rec.node("a").Interfaces, "ens18") {
		t.Fatalf("interfaces: %v", rec.node("a").Interfaces)
	}
	if h.w.nodes["a"].db.owner == nil || h.w.nodes["a"].db.owner.InstanceID != "core-1" {
		t.Fatal("EasyDNS A has no owner")
	}
	// Retry with the confirmed addresses: the rest runs.
	if _, err := h.s.Retry(ctx, RetryRequest{Addresses: standaloneAddresses()}, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err != nil {
		t.Fatal(err)
	}
	rec = h.rec(t)
	if rec.State != StateDone || !rec.Verify.OK {
		t.Fatalf("state %s %+v %+v", rec.State, rec.LastError, rec.Verify)
	}
	for _, st := range rec.Steps {
		if st.State != SDone {
			t.Fatalf("step %s: %s", st.Name, st.State)
		}
	}
	if slices.ContainsFunc(rec.Steps, func(s StepRec) bool { return s.Name == StepPair || s.Name == StepToken }) {
		t.Fatal("a standalone adoption has no pair or token step")
	}
	// The network: loopback and the two floating addresses, OSPF.
	live := ReadNetwork(h.w.nodes["a"].db.model)
	if live.Loopback != "192.0.2.30" || live.Auth != "192.0.2.53" || live.Recursive != "192.0.2.54" || live.Transit != "198.51.100.30/24" {
		t.Fatalf("network: %+v", live)
	}
	if rec.Network.Outcome != "applied" {
		t.Fatalf("network outcome %q", rec.Network.Outcome)
	}
	// The DNS plan: listeners, no name servers on standalone, recursion.
	var plan map[string]any
	_ = json.Unmarshal(h.w.nodes["a"].db.applied, &plan)
	srv := plan["server"].(map[string]any)
	if _, ok := srv["name_servers"]; ok {
		t.Fatal("standalone plan has name_servers")
	}
	lb, _ := json.Marshal(srv["listeners"])
	for _, want := range []string{`"address":"192.0.2.53","node":"floating","role":"auth","service":"dns-auth"`, `"address":"192.0.2.54","node":"floating","role":"recursive","service":"dns-rec"`, `"address":"192.0.2.30","role":"both"`} {
		if !strings.Contains(string(lb), want) {
			t.Fatalf("listeners %s lack %s", lb, want)
		}
	}
	rb, _ := json.Marshal(srv["recursion"])
	if !strings.Contains(string(rb), "10.45.0.0/24") || !strings.Contains(string(rb), "198.51.100.5/32") || !strings.Contains(string(rb), `"enabled":true`) {
		t.Fatalf("recursion %s", rb)
	}
	// The source and the link token's allowed sources.
	if rec.Source.ID == "" || len(h.w.nodes["a"].db.sources) != 1 || h.w.nodes["a"].db.sources[0].Policy != "auto" {
		t.Fatalf("source: %+v", rec.Source)
	}
	for _, want := range []string{"127.0.0.1/32", "198.51.100.30/32", "192.0.2.30/32"} {
		if !slices.Contains(h.link.allowed, want) {
			t.Fatalf("allowed sources %v lack %s", h.link.allowed, want)
		}
	}
	noSecrets(t, h, code)
	// A second retry changes nothing on EasyDNS.
	applies, deploys, pairs := h.w.nodes["a"].count("POST /network/apply"), h.w.nodes["a"].count("POST /dns/plan/deploy"), len(h.w.links)
	if _, err := h.s.Retry(ctx, RetryRequest{}, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err != nil {
		t.Fatal(err)
	}
	if h.rec(t).State != StateDone || h.w.nodes["a"].count("POST /network/apply") != applies || h.w.nodes["a"].count("POST /dns/plan/deploy") != deploys || len(h.w.links) != pairs {
		t.Fatal("an idempotent rerun changed EasyDNS")
	}
	if h.w.nodes["a"].count("POST /owner/claim/hello") != 1 {
		t.Fatal("the rerun claimed again")
	}
	// The status and the cluster entry.
	h.s.refreshLive(ctx)
	st, err := h.s.Status(ctx)
	if err != nil || !st.Adopted || st.State != StateDone || st.Mode != "standalone" || len(st.Nodes) != 1 || st.Nodes[0].Role != "single" || st.Pair != nil {
		t.Fatalf("status: %+v %v", st, err)
	}
	if st.Source == nil || st.Source.State != "linked" || st.Floating.Auth != "192.0.2.53" {
		t.Fatalf("status source/floating: %+v %+v", st.Source, st.Floating)
	}
	cp := h.s.ClusterPair(ctx)
	if cp.Kind != cluster.KindDNS || cp.Paired || cp.State != "ok" || cp.Active != "a" || len(cp.Nodes) != 1 || cp.Nodes[0].Loopback != "192.0.2.30" || len(cp.Floating) != 2 || cp.Floating[0].Holder != "a" {
		t.Fatalf("cluster pair: %+v", cp)
	}
}

func TestPairAdoption(t *testing.T) {
	h := newHarness(t, true)
	h.w.failJoin = true // the join fails once: the run retries the session
	ctx := context.Background()
	ca, cb := h.w.nodes["a"].code(), h.w.nodes["b"].code()
	if _, err := h.s.Start(ctx, StartRequest{Codes: Codes{A: ca, B: cb}, Addresses: pairAddresses()}, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err != nil {
		t.Fatalf("%v (%+v)", err, h.rec(t).LastError)
	}
	rec := h.rec(t)
	if rec.State != StateDone || !rec.Pairing.Formed || rec.Pairing.Retries != 1 {
		t.Fatalf("state %s formed %t retries %d %+v", rec.State, rec.Pairing.Formed, rec.Pairing.Retries, rec.LastError)
	}
	// The owner record named both core nodes; node b's token is dropped.
	if o := h.w.nodes["a"].db.owner; o == nil || !slices.Contains(o.CallerAddresses, "198.51.100.6") {
		t.Fatalf("owner record: %+v", o)
	}
	if b := rec.node("b"); !b.Merged || b.Secret != "" {
		t.Fatalf("node b: %+v", b)
	}
	if _, err := h.secrets.Get(ctx, "easydns.owner.b"); err == nil {
		t.Fatal("token B is still kept")
	}
	if _, err := h.secrets.Get(ctx, "easydns.owner.a"); err != nil {
		t.Fatal("token A is gone")
	}
	// Node b's network was never pushed.
	if h.w.nodes["b"].count("POST /network/apply") != 0 {
		t.Fatal("node b's network was pushed")
	}
	// The pair session named both identities.
	if h.w.nodes["a"].count("POST /ha/pairing/session/retry") != 1 {
		t.Fatal("the failed join was not retried")
	}
	// The plan: ns1/ns2 per node, the per-node loopback listener.
	var plan map[string]any
	_ = json.Unmarshal(h.w.nodes["a"].db.applied, &plan)
	srv := plan["server"].(map[string]any)
	nb, _ := json.Marshal(srv["name_servers"])
	if string(nb) != `[{"name":"ns1.dns.example.net.","node":"a"},{"name":"ns2.dns.example.net.","node":"b"}]` {
		t.Fatalf("name servers %s", nb)
	}
	lb, _ := json.Marshal(srv["listeners"])
	if !strings.Contains(string(lb), `{"address":"","node":"loopback","role":"both"}`) || strings.Contains(string(lb), "198.51.100.30") {
		t.Fatalf("listeners %s", lb)
	}
	if !rec.Verify.OK || !slices.ContainsFunc(rec.Verify.Checks, func(c Check) bool { return c.Name == "lookup ns2.dns.example.net" && c.OK }) {
		t.Fatalf("verify %+v", rec.Verify)
	}
	// Both EasyDNS nodes may use the link token.
	for _, want := range []string{"198.51.100.30/32", "198.51.100.31/32", "192.0.2.30/32", "192.0.2.31/32"} {
		if !slices.Contains(h.link.allowed, want) {
			t.Fatalf("allowed sources %v lack %s", h.link.allowed, want)
		}
	}
	noSecrets(t, h, ca, cb)

	// The cluster entry.
	h.s.refreshLive(ctx)
	cp := h.s.ClusterPair(ctx)
	if !cp.Paired || cp.Active != "a" || cp.State != "ok" || len(cp.Nodes) != 2 {
		t.Fatalf("cluster pair: %+v", cp)
	}
	if cp.Nodes[0].NSName != "ns1.dns.example.net." || cp.Nodes[1].NSName != "ns2.dns.example.net." || cp.Nodes[1].Role != "standby" || cp.Nodes[0].Role != "active" {
		t.Fatalf("cluster nodes: %+v", cp.Nodes)
	}
	if cp.Nodes[1].Link != "192.0.2.131" || cp.Nodes[1].Management != "127.0.0.1" || cp.Health == nil || cp.Health.LastPulse == nil || cp.Nodes[1].LastHeard == nil {
		t.Fatalf("cluster node b / health: %+v %+v", cp.Nodes[1], cp.Health)
	}
	if cp.Health.LinkUp == nil || !*cp.Health.LinkUp || cp.Health.HeartbeatUp == nil || !*cp.Health.HeartbeatUp {
		t.Fatalf("the ha0 link and heartbeat from the active node's status: %+v", cp.Health)
	}

	// Switchover: node b is active, the pair answers there; a rerun (as
	// after a core failover) changes nothing and claims nothing.
	if res, err := h.s.Switchover(ctx, "admin"); err != nil || !res.Accepted {
		t.Fatalf("switchover: %+v %v", res, err)
	}
	h.s.refreshLive(ctx)
	if cp := h.s.ClusterPair(ctx); cp.Active != "b" || cp.Floating[0].Holder != "b" {
		t.Fatalf("after switchover: %+v", cp)
	}
	claims := h.w.nodes["a"].count("POST /owner/claim") + h.w.nodes["b"].count("POST /owner/claim")
	if _, err := h.s.Retry(ctx, RetryRequest{}, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err != nil {
		t.Fatalf("rerun: %v (%+v)", err, h.rec(t).LastError)
	}
	if h.rec(t).State != StateDone || h.w.nodes["a"].count("POST /owner/claim")+h.w.nodes["b"].count("POST /owner/claim") != claims {
		t.Fatalf("rerun: %s %+v", h.rec(t).State, h.rec(t).LastError)
	}
	st, _ := h.s.Status(ctx)
	if st.Pair == nil || !st.Pair.Formed || st.Pair.Active != "b" || st.Nodes[1].NSName != "ns2.dns.example.net." {
		t.Fatalf("status pair: %+v", st.Pair)
	}

	// Release: the source goes, ownership is released, tokens dropped.
	if _, err := h.s.Release(ctx, ReleaseRequest{}, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err != nil {
		t.Fatal(err)
	}
	if h.rec(t).State != StateReleased || h.w.nodes["b"].db.owner != nil || len(h.w.nodes["b"].db.sources) != 0 || h.link.active {
		t.Fatalf("release: %s owner %+v", h.rec(t).State, h.w.nodes["b"].db.owner)
	}
	if len(h.secrets.m) != 0 {
		t.Fatalf("secrets left: %d", len(h.secrets.m))
	}
	if cp := h.s.ClusterPair(ctx); cp.State != "absent" {
		t.Fatalf("released cluster pair: %+v", cp)
	}
}

func TestResumeAfterFailure(t *testing.T) {
	h := newHarness(t, false)
	ctx := context.Background()
	h.w.fail["a POST /sources/pair"] = &Problem{Status: 502, Code: "sources.unreachable", Detail: "the core did not answer"}
	if _, err := h.s.Start(ctx, StartRequest{Codes: Codes{A: h.w.nodes["a"].code()}, Addresses: standaloneAddresses()}, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err == nil {
		t.Fatal("the run did not fail")
	}
	rec := h.rec(t)
	if rec.State != StateFailed || rec.LastError == nil || rec.LastError.Step != StepSource || rec.LastError.Code != "easydns.source_pair" {
		t.Fatalf("state %s %+v", rec.State, rec.LastError)
	}
	// The core restarts (or fails over): Run's resume does not pick up a
	// failed record; the operator retries.
	h.s.resume(ctx)
	if h.s.Running() {
		t.Fatal("a failed record was resumed")
	}
	if _, err := h.s.Retry(ctx, RetryRequest{}, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err != nil {
		t.Fatal(err)
	}
	if h.rec(t).State != StateDone {
		t.Fatalf("state %s", h.rec(t).State)
	}
	// A running record whose runner is gone (lease run out) resumes.
	rec = h.rec(t)
	rec.State = StateRunning
	past := time.Now().Add(-time.Minute)
	rec.Runner = Lease{Node: "b", Until: &past}
	_ = h.store.Save(ctx, rec)
	h.s.resume(ctx)
	if err := h.jobs.wait(t); err != nil {
		t.Fatal(err)
	}
	if h.rec(t).State != StateDone {
		t.Fatalf("resumed: %s", h.rec(t).State)
	}
	// A live lease of the other node is left alone.
	rec = h.rec(t)
	rec.State = StateRunning
	future := time.Now().Add(time.Minute)
	rec.Runner = Lease{Node: "b", Until: &future}
	_ = h.store.Save(ctx, rec)
	h.s.resume(ctx)
	if h.s.Running() {
		t.Fatal("resumed despite the other node's lease")
	}
}

func TestReclaimNeedsNewCode(t *testing.T) {
	h := newHarness(t, false)
	ctx := context.Background()
	if _, err := h.s.Start(ctx, StartRequest{Codes: Codes{A: h.w.nodes["a"].code()}, Addresses: standaloneAddresses()}, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err != nil {
		t.Fatal(err)
	}
	// Released on the node (easydnsctl owner release): the token is dead.
	n := h.w.nodes["a"]
	h.w.mu.Lock()
	n.db.owner, n.db.tokens = nil, map[string]bool{}
	h.w.mu.Unlock()
	if _, err := h.s.Retry(ctx, RetryRequest{}, "admin"); err != nil {
		t.Fatal(err)
	}
	_ = h.jobs.wait(t)
	rec := h.rec(t)
	if rec.State != StateNeedsInput || rec.LastError.Code != "easydns.code_needed" || rec.LastError.Node != "a" {
		t.Fatalf("state %s %+v", rec.State, rec.LastError)
	}
	// The spent code is refused (no open code) until a new one is made.
	h.w.mu.Lock()
	code := n.newCode()
	h.w.mu.Unlock()
	if _, err := h.s.Retry(ctx, RetryRequest{Codes: &Codes{A: code}}, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err != nil {
		t.Fatal(err)
	}
	if h.rec(t).State != StateDone || n.db.owner == nil {
		t.Fatalf("state %s", h.rec(t).State)
	}
	noSecrets(t, h, code)
}

func TestClaimRetries(t *testing.T) {
	h := newHarness(t, false)
	ctx := context.Background()
	// A 429 waits for Retry-After; a 422 owner.invalid runs a fresh hello.
	h.w.fail["a POST /owner/claim/hello"] = &Problem{Status: 429, Code: "rate_limited", Detail: "slow down"}
	h.w.fail["a POST /owner/claim"] = &Problem{Status: 422, Code: "owner.invalid", Detail: "the caller 127.0.0.1"}
	start := time.Now()
	if _, err := h.s.Start(ctx, StartRequest{Codes: Codes{A: h.w.nodes["a"].code()}, Addresses: standaloneAddresses()}, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err != nil {
		t.Fatalf("%v %+v", err, h.rec(t).LastError)
	}
	if time.Since(start) < time.Second {
		t.Fatal("the 429's Retry-After was not honoured")
	}
	if h.w.nodes["a"].count("POST /owner/claim/hello") != 3 {
		t.Fatalf("hellos: %d", h.w.nodes["a"].count("POST /owner/claim/hello"))
	}
	if h.rec(t).State != StateDone {
		t.Fatalf("state %s", h.rec(t).State)
	}
}

func TestClaimRefusals(t *testing.T) {
	for _, tc := range []struct {
		code, want string
		pause      bool
	}{
		{"owner.code_expired", "easydns.code_needed", true},
		{"owner.bad_proof", "easydns.code_needed", true},
		{"owner.already_owned", "easydns.already_owned", false},
		{"owner.stale", "easydns.clock", false},
	} {
		t.Run(tc.code, func(t *testing.T) {
			h := newHarness(t, false)
			h.w.fail["a POST /owner/claim/hello"] = &Problem{Status: 409, Code: tc.code, Detail: "no"}
			if _, err := h.s.Start(context.Background(), StartRequest{Codes: Codes{A: h.w.nodes["a"].code()}}, "admin"); err != nil {
				t.Fatal(err)
			}
			_ = h.jobs.wait(t)
			rec := h.rec(t)
			want := StateFailed
			if tc.pause {
				want = StateNeedsInput
			}
			if rec.State != want || rec.LastError == nil || rec.LastError.Code != tc.want {
				t.Fatalf("state %s %+v", rec.State, rec.LastError)
			}
		})
	}
}

func TestBuildNetwork(t *testing.T) {
	raw := json.RawMessage(`{"$schema":"x","interfaces":[{"name":"ens18","kind":"ethernet","enabled":true,"dhcp4":true,"dhcp6":false,"accept_ra":false,"addresses":[]},{"name":"dummy-svc","kind":"dummy","enabled":true,"dhcp4":false,"dhcp6":false,"accept_ra":false,"addresses":["192.0.2.53/32"]}],"routes":[]}`)
	res, err := BuildNetwork(raw, NodeNet{TransitInterface: "ens18", Transit: "198.51.100.30/24", Loopback: "192.0.2.30"},
		[]FloatingAddr{{Interface: AuthInterface, Address: "192.0.2.53"}, {Interface: RecursiveInterface, Address: "192.0.2.54"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Floating[0].Interface != "dummy-svc" || res.Floating[1].Interface != RecursiveInterface {
		t.Fatalf("floating %+v", res.Floating)
	}
	s := string(res.Model)
	for _, want := range []string{`"router_id":"198.51.100.30"`, `"area":"0"`, `"priority":0`, `"dhcp4":false`, `"198.51.100.30/24"`, `"name":"dummy-loopback"`, `"192.0.2.30/32"`, `"prefix":"192.0.2.54/32"`, `"kind":"service-address"`} {
		if !strings.Contains(s, want) {
			t.Fatalf("model %s lacks %s", s, want)
		}
	}
	if strings.Contains(s, "$schema") {
		t.Fatal("the model keeps $schema")
	}
	live := ReadNetwork(res.Model)
	if live.Loopback != "192.0.2.30" || live.Auth != "" || live.Recursive != "192.0.2.54" || live.TransitInterface != "ens18" {
		t.Fatalf("read back %+v", live)
	}
	again, err := BuildNetwork(res.Model, NodeNet{TransitInterface: "ens18", Transit: "198.51.100.30/24", Loopback: "192.0.2.30"}, res.Floating)
	if err != nil || canon(again.Model) != canon(res.Model) {
		t.Fatalf("not idempotent: %v\n%s\n%s", err, again.Model, res.Model)
	}
}

func TestBuildDNSPlan(t *testing.T) {
	raw := json.RawMessage(`{"schema":1,"server":{"listeners":[{"address":"203.0.113.9","role":"auth"},{"address":"192.0.2.53","role":"both"}],"recursion":{"enabled":false,"dnssec_validation":"yes","allow_recursion":["10.9.0.0/16"]},"logging":{},"statistics":{}},"zones":[]}`)
	d := DNSServer{Pair: true, Zone: "dns.example.net", Loopback: "192.0.2.30", Auth: "192.0.2.53", AuthService: "dns-auth", Recursive: "192.0.2.54", RecursiveService: "dns-rec", AllowRecursion: []string{"10.45.0.0/24"}}
	out, changed, err := BuildDNSPlan(raw, d)
	if err != nil || !changed {
		t.Fatalf("%v %t", err, changed)
	}
	var p map[string]any
	_ = json.Unmarshal(out, &p)
	srv := p["server"].(map[string]any)
	lb, _ := json.Marshal(srv["listeners"])
	if !strings.HasPrefix(string(lb), `[{"address":"192.0.2.53","node":"floating","role":"auth"`) || !strings.Contains(string(lb), "203.0.113.9") {
		t.Fatalf("listeners %s", lb)
	}
	rb, _ := json.Marshal(srv["recursion"])
	if !strings.Contains(string(rb), "10.9.0.0/16") || !strings.Contains(string(rb), "10.45.0.0/24") || !strings.Contains(string(rb), `"dnssec_validation":"yes"`) {
		t.Fatalf("recursion %s", rb)
	}
	if PlanNSZone(out) != "dns.example.net" {
		t.Fatalf("zone %q", PlanNSZone(out))
	}
	if _, changed, _ := BuildDNSPlan(out, d); changed {
		t.Fatal("not idempotent")
	}
	if !SameServer(out, out) || SameServer(out, raw) {
		t.Fatal("SameServer")
	}
}

func TestValidate(t *testing.T) {
	rec := &Record{Mode: "pair", Nodes: []NodeRec{{Node: "a"}, {Node: "b"}}, Addresses: *pairAddresses()}
	if err := validate(rec); err != nil || len(missing(rec)) != 0 {
		t.Fatalf("%v %v", err, missing(rec))
	}
	rec.Addresses.Nodes[0].Transit = "198.51.100.30"
	if err := validate(rec); err == nil || !strings.Contains(err.Error(), "nodes.a.transit") {
		t.Fatalf("transit without a prefix: %v", err)
	}
	rec.Addresses = *pairAddresses()
	rec.Addresses.Zone = "nodots"
	if err := validate(rec); err == nil {
		t.Fatal("zone")
	}
	rec.Addresses = *pairAddresses()
	rec.Addresses.Nodes[1].Link = ""
	if m := missing(rec); !slices.Equal(m, []string{"nodes.b.link"}) {
		t.Fatalf("missing %v", m)
	}
}

// The live version of a node wins over the one stored at the claim, and the
// stored one is the fallback; a changed live version is persisted.
func TestLiveVersion(t *testing.T) {
	h := newHarness(t, false)
	ctx := context.Background()
	ca := h.w.nodes["a"].code()
	if _, err := h.s.Start(ctx, StartRequest{Codes: Codes{A: ca}}, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err != nil {
		t.Fatal(err)
	}
	rec, _ := h.s.d.Store.Load(ctx)
	rec.Nodes[0].Version = "old"
	_ = h.s.d.Store.Save(ctx, rec)
	// No live reading of the version: the stored one stands.
	h.w.nodes["a"].db.sysVersion = ""
	h.s.refreshLive(ctx)
	st, _ := h.s.Status(ctx)
	if st.Nodes[0].Version != "old" || h.s.ClusterPair(ctx).Nodes[0].Version != "old" {
		t.Fatalf("fallback: %q %q", st.Nodes[0].Version, h.s.ClusterPair(ctx).Nodes[0].Version)
	}
	// A live reading (the node was upgraded): both views say it, and it is stored.
	h.w.nodes["a"].db.sysVersion = "new"
	h.s.refreshLive(ctx)
	st, _ = h.s.Status(ctx)
	if st.Nodes[0].Version != "new" || h.s.ClusterPair(ctx).Nodes[0].Version != "new" {
		t.Fatalf("live: %q %q", st.Nodes[0].Version, h.s.ClusterPair(ctx).Nodes[0].Version)
	}
	if rec, _ := h.s.d.Store.Load(ctx); rec.Nodes[0].Version != "new" {
		t.Fatalf("stored %q", rec.Nodes[0].Version)
	}
}
