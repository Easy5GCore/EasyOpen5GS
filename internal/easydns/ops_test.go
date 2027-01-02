package easydns

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// adoptStandalone runs a standalone adoption to done.
func adoptStandalone(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, false)
	if _, err := h.s.Start(context.Background(), StartRequest{Codes: Codes{A: h.w.nodes["a"].code()}, Addresses: standaloneAddresses()}, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err != nil {
		t.Fatalf("%v (%+v)", err, h.rec(t).LastError)
	}
	if st := h.rec(t).State; st != StateDone {
		t.Fatalf("state %s", st)
	}
	return h
}

func TestNetworkViewAndApply(t *testing.T) {
	h := adoptStandalone(t)
	ctx := context.Background()
	v, err := h.s.Network(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Adopted || v.Pair || v.From != "a" || len(v.Nodes) != 1 || v.Nodes[0].Role != "single" || !v.Nodes[0].Answering {
		t.Fatalf("view: %+v", v)
	}
	if v.Summary.RouterID != "198.51.100.30" || len(v.Summary.Transits) != 1 || v.Summary.Transits[0].Priority != 0 || !v.Summary.Transits[0].OSPF {
		t.Fatalf("summary: %+v", v.Summary)
	}
	if len(v.Summary.Advertise) != 3 {
		t.Fatalf("advertise: %+v", v.Summary.Advertise)
	}
	// The same model: nothing to apply.
	model, _ := json.Marshal(v.Model)
	pv, err := h.s.PreviewNetwork(ctx, model)
	if err != nil || pv.Changed || len(pv.Problems) != 0 || pv.Node != "a" {
		t.Fatalf("preview %+v %v", pv, err)
	}
	if _, err := h.s.ApplyNetwork(ctx, model, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err != nil {
		t.Fatal(err)
	}
	if ch := h.rec(t).NetChange; ch == nil || ch.Outcome != "unchanged" {
		t.Fatalf("change: %+v", ch)
	}
	// An OSPF cost: applied and confirmed.
	v.Summary = NetSummary{}
	tr := v.Model["routing"].(map[string]any)["transits"].([]any)[0].(map[string]any)["ospf"].(map[string]any)
	tr["cost"] = 20
	model, _ = json.Marshal(v.Model)
	if _, err := h.s.ApplyNetwork(ctx, model, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err != nil {
		t.Fatal(err)
	}
	ch := h.rec(t).NetChange
	if ch == nil || ch.Outcome != "applied" || ch.TxID == "" || ch.By != "admin" {
		t.Fatalf("change: %+v", ch)
	}
	if got := Summarize(h.w.nodes["a"].db.model).Transits[0].Cost; got != 20 {
		t.Fatalf("the node's cost is %d", got)
	}
	// The adoption's own record is untouched.
	if rec := h.rec(t); rec.State != StateDone || rec.Network.TxID == ch.TxID {
		t.Fatalf("adoption record changed: %s %s", rec.State, rec.Network.TxID)
	}
	// Not a JSON object: refused before anything is sent.
	if _, err := h.s.ApplyNetwork(ctx, json.RawMessage(`[1]`), "admin"); err == nil {
		t.Fatal("a non-object model was accepted")
	}
}

func TestGuardManagement(t *testing.T) {
	m := json.RawMessage(`{"interfaces":[{"name":"ens18","kind":"ethernet","enabled":true,"addresses":["198.51.100.30/24"]}]}`)
	if g := guardManagement(m, "198.51.100.30"); g != "" {
		t.Fatal(g)
	}
	if g := guardManagement(m, "198.51.100.40"); !strings.Contains(g, "198.51.100.40") {
		t.Fatalf("guard: %q", g)
	}
	dhcp := json.RawMessage(`{"interfaces":[{"name":"ens18","kind":"ethernet","enabled":true,"dhcp4":true,"addresses":[]}]}`)
	if g := guardManagement(dhcp, "198.51.100.40"); g != "" {
		t.Fatal(g)
	}
}

func TestLookup(t *testing.T) {
	h := adoptStandalone(t)
	ctx := context.Background()
	r, err := h.s.Lookup(ctx, LookupRequest{Name: "amf.5gc.mnc001.mcc001.3gppnetwork.org", NoRec: true})
	if err != nil {
		t.Fatal(err)
	}
	if r.Server != "ns1" || r.Address != "192.0.2.30" || r.Node != "a" || r.Status != "NOERROR" || len(r.Answer) != 1 || r.Answer[0].Data != "203.0.113.8" {
		t.Fatalf("lookup: %+v", r)
	}
	if r, err := h.s.Lookup(ctx, LookupRequest{Name: "x.example.net", Server: "auth"}); err != nil || r.Address != "192.0.2.53" {
		t.Fatalf("auth: %+v %v", r, err)
	}
	for _, bad := range []LookupRequest{
		{Name: "x.example.net", Server: "ns2"},
		{Name: "x.example.net", Server: "dns"},
		{Name: "x.example.net", Server: "address", Address: "nope"},
		{Name: "x.example.net", Type: "AXFR"},
		{Name: "a b"},
	} {
		if _, err := h.s.Lookup(ctx, bad); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	// Nothing owned: 404.
	h2 := newHarness(t, false)
	if _, err := h2.s.Lookup(ctx, LookupRequest{Name: "x.example.net"}); !strings.Contains(err.Error(), "owns no EasyDNS") {
		t.Fatalf("unowned: %v", err)
	}
}
