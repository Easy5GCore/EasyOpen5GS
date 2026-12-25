package api

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/haendpoint"
	"github.com/Easy5GCore/EasyOpen5GS/internal/link"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

func TestLocalReportAndSession(t *testing.T) {
	e, _ := endpointFixture(t, "0.0.0.0:8443", true)
	e.BGP = func(context.Context) ([]network.BGPNeighbor, error) {
		return []network.BGPNeighbor{
			{Address: "203.0.113.5", RemoteAS: 65010, State: "Established", UpMs: 125_000, Sent: 3, Received: 1},
			{Address: "198.51.100.9", RemoteAS: 65000, State: "Active"},
		}, nil
	}
	r, err := e.LocalReport(context.Background())
	if err != nil || r.Node != "a" || len(r.Neighbors) != 2 {
		t.Fatalf("report %+v %v", r, err)
	}
	s := sessionOf(r, "203.0.113.5")
	if s == nil || s.State != "Established" || s.UpSeconds != 125 || s.Sent != 3 || s.Received != 1 {
		t.Errorf("session %+v", s)
	}
	if sessionOf(r, "203.0.113.99") != nil || sessionOf(r, "") != nil {
		t.Error("a session for an unknown or empty address")
	}
	// FRR unreadable: the report says why, never an empty "all fine".
	e.BGP = func(context.Context) ([]network.BGPNeighbor, error) { return nil, errors.New("bgpd is not running") }
	r, err = e.LocalReport(context.Background())
	if err != nil || r.Error != "bgpd is not running" || len(r.Neighbors) != 0 {
		t.Errorf("unreadable: %+v %v", r, err)
	}
	if v := nodeView("a", true, &r, nil, "203.0.113.5", nil); v.Reported || v.Session != nil || v.Detail == "" {
		t.Errorf("view of an unreadable node %+v", v)
	}
	// A single node has no report.
	single, _ := endpointFixture(t, "0.0.0.0:8443", false)
	if _, err := single.LocalReport(context.Background()); !errors.Is(err, errEndpointNotPaired) {
		t.Errorf("single node: %v", err)
	}
}

func TestSignedReportRoundTrip(t *testing.T) {
	e, key := endpointFixture(t, "0.0.0.0:8443", true)
	e.BGP = func(context.Context) ([]network.BGPNeighbor, error) {
		return []network.BGPNeighbor{{Address: "203.0.113.5", State: "Established"}}, nil
	}
	s, err := e.SignedReport(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := haendpoint.VerifyReport(key, s); err != nil {
		t.Fatal(err)
	}
}

func TestPeerReport(t *testing.T) {
	e, _ := endpointFixture(t, "0.0.0.0:8443", true)
	calls := 0
	rep := HAIMSReport{Node: "b", At: time.Now(), Neighbors: []HAIMSNeighbor{{Address: "203.0.113.5", State: "Established", UpSeconds: 40}}}
	e.FetchReport = func(_ context.Context, base string, _ []byte, out any) error {
		calls++
		if base != "https://192.0.2.11:8443" {
			t.Errorf("asked %s", base)
		}
		*(out.(*HAIMSReport)) = rep
		return nil
	}
	got, err := e.PeerReport(context.Background())
	if err != nil || got.Node != "b" || len(got.Neighbors) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := e.PeerReport(context.Background()); err != nil || calls != 1 {
		t.Errorf("the second read within 5 s asked again (%d calls) %v", calls, err)
	}
	// The wrong node, a stale report and an unreachable peer are errors, not data.
	for name, mod := range map[string]func(){
		"wrong node": func() { rep.Node = "a" },
		"stale":      func() { rep.Node, rep.At = "b", time.Now().Add(-time.Hour) },
	} {
		mod()
		e.peerAt = time.Time{}
		if _, err := e.PeerReport(context.Background()); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	e.peerAt = time.Time{}
	e.FetchReport = func(context.Context, string, []byte, any) error { return errors.New("connection refused") }
	if _, err := e.PeerReport(context.Background()); err == nil {
		t.Error("unreachable peer: no error")
	}
	if v := nodeView("b", false, nil, errors.New("connection refused"), "203.0.113.5", nil); v.Reported || v.Detail == "" {
		t.Errorf("view of an unreachable peer %+v", v)
	}
}

func TestLinkOf(t *testing.T) {
	now := time.Now()
	l := &link.Link{ID: "lc_1", CreatedAt: now.Add(-time.Hour), Peer: link.Peer{Name: "ims.example.net", Version: "1.2.3"},
		LastContactAt: &now, LastContactNode: "b"}
	v := linkOf(l, nil)
	if v.ID != "lc_1" || v.Name != "ims.example.net" || v.LastContactNode != "b" || v.LastContactAt == nil || v.BGPAddress != "" {
		t.Errorf("%+v", v)
	}
}

func planWith(addrs ...string) *core.Site {
	s := &core.Site{BGP: &core.BGP{ASN: 64513}}
	for _, a := range addrs {
		s.BGP.Neighbors = append(s.BGP.Neighbors, core.BGPNeighbor{Address: a, RemoteASN: 65010})
	}
	return s
}

// EasyIMS's neighbor: the link's manifest first, then the plan.
func TestFindIMSBGP(t *testing.T) {
	// 1. The link's applied or intent manifest wins over the plan.
	withIntent := &link.Link{Intent: &link.IMSManifest{BGP: link.IMSBGP{Address: "203.0.113.5", ASN: 65010}}}
	if f := findIMSBGP(withIntent, planWith("203.0.113.9")); f.Address != "203.0.113.5" || f.Source != "link" || f.AS != 65010 {
		t.Errorf("intent: %+v", f)
	}
	withApplied := &link.Link{Applied: &link.IMSManifest{BGP: link.IMSBGP{Address: "203.0.113.6", ASN: 65011}},
		Intent: &link.IMSManifest{BGP: link.IMSBGP{Address: "203.0.113.5"}}}
	if f := findIMSBGP(withApplied, nil); f.Address != "203.0.113.6" || f.AS != 65011 {
		t.Errorf("applied: %+v", f)
	}
	// 2. An address EasyIMS reported that matches a plan neighbor.
	hb := &link.Link{LastHeartbeat: &link.Heartbeat{Status: map[string]any{"bgp": map[string]any{"peers": []any{"198.51.100.1", "203.0.113.7"}}}}}
	if f := findIMSBGP(hb, planWith("203.0.113.5", "203.0.113.7")); f.Address != "203.0.113.7" || f.Source != "heartbeat" || f.AS != 65010 {
		t.Errorf("heartbeat: %+v", f)
	}
	// 3. The only neighbor of the plan.
	if f := findIMSBGP(&link.Link{}, planWith("203.0.113.5")); f.Address != "203.0.113.5" || f.Source != "plan" || f.AS != 65010 {
		t.Errorf("single: %+v", f)
	}
	// Several neighbors, nothing to tell them apart: no address, all listed.
	f := findIMSBGP(&link.Link{}, planWith("203.0.113.5", "203.0.113.7"))
	if f.Address != "" || len(f.Candidates) != 2 {
		t.Errorf("ambiguous: %+v", f)
	}
	// No plan, or no BGP in it: nothing.
	if f := findIMSBGP(&link.Link{}, nil); f.Address != "" || f.Candidates != nil {
		t.Errorf("no plan: %+v", f)
	}
	if f := findIMSBGP(&link.Link{}, &core.Site{}); f.Address != "" {
		t.Errorf("no bgp: %+v", f)
	}
	v := linkOf(&link.Link{}, planWith("203.0.113.5"))
	if v.BGPAddress != "203.0.113.5" || v.BGPAS != 65010 || v.BGPSource != "plan" {
		t.Errorf("linkOf: %+v", v)
	}
}

// Each node names its own interfaces by role: transit from the identity
// (else the interface holding the transit address), management and the
// pair link by the address they hold, the BGP loopback by its name.
func TestNodeInterfaces(t *testing.T) {
	n := &agentapi.HANode{
		Self:             agentapi.HAIdentity{Management: "192.0.2.22", Transit: "198.51.100.22", Link: "203.0.113.31", Loopback: "203.0.113.30"},
		TransitInterface: "ens19",
		Interfaces: []agentapi.HAHostLink{
			{Name: "eth0", Addresses: []string{"192.0.2.22"}},
			{Name: "ens19", Addresses: []string{"198.51.100.22"}},
			{Name: "ha0", Addresses: []string{"203.0.113.31"}},
			{Name: "dummy-amf", Addresses: []string{"203.0.113.32"}},
			{Name: "dummy-bgp", Addresses: []string{"203.0.113.30"}},
		},
	}
	got := nodeInterfaces(n)
	want := HANodeInterfaces{Transit: "ens19", Management: "eth0", Link: "ha0", BGP: "dummy-bgp"}
	if got == nil || *got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	n.TransitInterface = ""
	if got := nodeInterfaces(n); got.Transit != "ens19" {
		t.Errorf("transit from its address: %q", got.Transit)
	}
	if nodeInterfaces(&agentapi.HANode{}) != nil || nodeInterfaces(nil) != nil {
		t.Error("a node with nothing known should report no interfaces")
	}
	// The view carries a report's interfaces, not a failed one's.
	r := &HAIMSReport{Node: "a", Interfaces: &want}
	if v := nodeView("a", true, r, nil, "", nil); v.Interfaces == nil || v.Interfaces.Link != "ha0" {
		t.Errorf("view interfaces: %+v", v.Interfaces)
	}
	if v := nodeView("b", false, r, errors.New("timeout"), "", nil); v.Interfaces != nil {
		t.Errorf("unreachable node kept interfaces: %+v", v.Interfaces)
	}
}

func TestPeerNodeReport(t *testing.T) {
	e, key := endpointFixture(t, "0.0.0.0:8443", true)
	calls := 0
	rep := HANodeReport{Node: "b", At: time.Now(), Links: []agentapi.NetLink{{Name: "ha0"}}}
	e.FetchNodeReport = func(_ context.Context, base string, _ []byte, out any) error {
		calls++
		*(out.(*HANodeReport)) = rep
		return nil
	}
	if got, err := e.PeerNodeReport(context.Background()); err != nil || got.Node != "b" || len(got.Links) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := e.PeerNodeReport(context.Background()); err != nil || calls != 1 {
		t.Errorf("the second read within 5 s asked again (%d calls) %v", calls, err)
	}
	e.nodeAt = time.Time{}
	rep.Node = "a"
	if _, err := e.PeerNodeReport(context.Background()); err == nil {
		t.Error("the wrong node's report was taken")
	}
	// A node's own report is signed: a wrong key does not verify.
	e.Live = func(context.Context) ([]agentapi.NetLink, *network.RoutingStatus, error) {
		return []agentapi.NetLink{{Name: "ha0"}}, nil, nil
	}
	sr, err := e.SignedNodeReport(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := haendpoint.VerifyReport(key, sr); err != nil {
		t.Fatal(err)
	}
	if err := haendpoint.VerifyReport([]byte("another key"), sr); err == nil {
		t.Error("a report verified under the wrong key")
	}
}
