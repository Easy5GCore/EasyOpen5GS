package api

import (
	"context"
	"errors"
	"testing"
	"time"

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
	if v := nodeView("a", true, &r, nil, "203.0.113.5"); v.Reported || v.Session != nil || v.Detail == "" {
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
	if v := nodeView("b", false, nil, errors.New("connection refused"), "203.0.113.5"); v.Reported || v.Detail == "" {
		t.Errorf("view of an unreachable peer %+v", v)
	}
}

func TestLinkOf(t *testing.T) {
	now := time.Now()
	l := &link.Link{ID: "lc_1", CreatedAt: now.Add(-time.Hour), Peer: link.Peer{Name: "ims.example.net", Version: "1.2.3"},
		LastContactAt: &now, LastContactNode: "b"}
	v := linkOf(l)
	if v.ID != "lc_1" || v.Name != "ims.example.net" || v.LastContactNode != "b" || v.LastContactAt == nil || v.BGPAddress != "" {
		t.Errorf("%+v", v)
	}
}
