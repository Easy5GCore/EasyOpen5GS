package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/link"
)

func linkWithStatus(t *testing.T, status string) *link.Link {
	t.Helper()
	var st map[string]any
	if err := json.Unmarshal([]byte(status), &st); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return &link.Link{LastHeartbeat: &link.Heartbeat{Status: st}, LastHeartbeatAt: &at}
}

func TestIMSPairOf(t *testing.T) {
	l := linkWithStatus(t, `{"version":"v1","pair":{"node":"B","nodes":[
		{"id":"b","hostname":"ims-b","role":"Standby","management":"192.0.2.21","bgp_address":"198.51.100.30","version":"v1"},
		{"id":"a","hostname":"ims-a","role":"active","management":"192.0.2.20","bgp_address":"198.51.100.36","transit":"198.51.100.20","link":"not-an-ip","version":"v1","holds":true}],
		"health":{"link_up":true,"replication_ok":false,"replication_lag_seconds":4,"replication_from":"a","junk":"x"},
		"service":["203.0.113.32"," 203.0.113.30 ","203.0.113.32","not-an-ip",7]}}`)
	p := imsPairOf(l)
	if p == nil {
		t.Fatal("no pair")
	}
	if p.Node != "b" || p.At == nil || len(p.Nodes) != 2 || p.Nodes[0].ID != "a" || p.Nodes[1].ID != "b" {
		t.Fatalf("pair %+v", p)
	}
	if p.Nodes[1].Role != "standby" || p.Nodes[0].BGPAddress != "198.51.100.36" || p.Nodes[1].Management != "192.0.2.21" {
		t.Errorf("nodes %+v", p.Nodes)
	}
	if p.Nodes[0].Transit != "198.51.100.20" || p.Nodes[0].Link != "" || p.Nodes[1].Transit != "" {
		t.Errorf("transit and ha0 addresses %+v", p.Nodes)
	}
	if p.Nodes[0].Holds == nil || !*p.Nodes[0].Holds || p.Nodes[1].Holds != nil {
		t.Errorf("holds %+v", p.Nodes)
	}
	if len(p.Service) != 2 || p.Service[0] != "203.0.113.30" || p.Service[1] != "203.0.113.32" {
		t.Errorf("service %v", p.Service)
	}
	h := p.Health
	if h == nil || h.LinkUp == nil || !*h.LinkUp || h.ReplicationOK == nil || *h.ReplicationOK || h.HeartbeatUp != nil || h.ReplicationLagSeconds == nil || *h.ReplicationLagSeconds != 4 || h.ReplicationFrom != "a" {
		t.Errorf("health %+v", h)
	}

	// Anything short of two distinct nodes a and b, or no sender: no pair.
	for _, bad := range []string{
		`{}`,
		`{"pair":"yes"}`,
		`{"pair":{"node":"a","nodes":[{"id":"a"}]}}`,
		`{"pair":{"node":"a","nodes":[{"id":"a"},{"id":"a"}]}}`,
		`{"pair":{"node":"c","nodes":[{"id":"a"},{"id":"b"}]}}`,
		`{"pair":{"nodes":[{"id":"a"},{"id":"b"}]}}`,
	} {
		if p := imsPairOf(linkWithStatus(t, bad)); p != nil {
			t.Errorf("%s: pair %+v", bad, p)
		}
	}
	if imsPairOf(&link.Link{}) != nil || imsPairOf(nil) != nil {
		t.Error("a pair without a heartbeat")
	}

	// Bad addresses are dropped, long text is capped, no health keeps it absent.
	l = linkWithStatus(t, `{"pair":{"node":"a","nodes":[{"id":"a","bgp_address":"not-an-ip","hostname":"`+strings.Repeat("x", 300)+`"},{"id":"b","management":"::ffff:192.0.2.9"}],"health":{"junk":1}}}`)
	p = imsPairOf(l)
	if p == nil || p.Nodes[0].BGPAddress != "" || len([]rune(p.Nodes[0].Hostname)) != maxPairText || p.Nodes[1].Management != "192.0.2.9" || p.Health != nil {
		t.Errorf("sanitised pair %+v", p)
	}
}

func TestPeerSessions(t *testing.T) {
	r := HAIMSReport{Node: "a", Neighbors: []HAIMSNeighbor{
		{Address: "198.51.100.36", State: "Established", UpSeconds: 60, Sent: 3},
		{Address: "198.51.100.30", State: "Active"},
	}}
	p := &HAIMSPair{Node: "a", Nodes: []HAIMSPairNode{{ID: "a", BGPAddress: "198.51.100.36"}, {ID: "b", BGPAddress: "198.51.100.30"}}}
	v := nodeView("a", true, &r, nil, "198.51.100.36", p)
	if !v.Reported || v.Session == nil || len(v.Peers) != 2 {
		t.Fatalf("view %+v", v)
	}
	if v.Peers[0].IMS != "a" || v.Peers[0].Session == nil || v.Peers[0].Session.Sent != 3 || v.Peers[1].Session == nil || v.Peers[1].Session.State != "Active" {
		t.Errorf("peers %+v", v.Peers)
	}
	// A node without a neighbor for an IMS node: that peer has no session.
	p.Nodes[1].BGPAddress = "198.51.100.99"
	v = nodeView("a", true, &r, nil, "198.51.100.36", p)
	if v.Peers[1].Session != nil || v.Peers[1].Address != "198.51.100.99" {
		t.Errorf("missing neighbor %+v", v.Peers[1])
	}
	// No pair: no peers.
	if v := nodeView("a", true, &r, nil, "198.51.100.36", nil); v.Peers != nil {
		t.Errorf("peers without a pair %+v", v.Peers)
	}
}

func TestIMSPairOfLive(t *testing.T) {
	l := linkWithStatus(t, `{"pair":{"node":"a","nodes":[{"id":"a","role":"active"},{"id":"b","role":"unknown"}]}}`)
	l.ID = "lnk_live"
	defer livePairs.set("", nil, time.Time{}, false)
	// A posted pair newer than the heartbeat wins.
	livePairs.set("lnk_live", map[string]any{"node": "a", "nodes": []any{
		map[string]any{"id": "a", "role": "active"}, map[string]any{"id": "b", "role": "standby"}}}, time.Now().UTC(), false)
	p := imsPairOf(l)
	if p == nil || p.Nodes[1].Role != "standby" || p.At == nil || !p.At.After(*l.LastHeartbeatAt) {
		t.Fatalf("live pair not used: %+v", p)
	}
	// Another link's post is not this link's.
	l.ID = "lnk_other"
	if p := imsPairOf(l); p == nil || p.Nodes[1].Role != "unknown" {
		t.Fatalf("heartbeat pair expected: %+v", p)
	}
	// A stale post gives way to the heartbeat's copy.
	l.ID = "lnk_live"
	livePairs.set("lnk_live", map[string]any{"node": "a", "nodes": []any{
		map[string]any{"id": "a", "role": "active"}, map[string]any{"id": "b", "role": "standby"}}}, time.Now().Add(-time.Hour), false)
	if p := imsPairOf(l); p == nil || p.Nodes[1].Role != "unknown" {
		t.Fatalf("stale live pair used: %+v", p)
	}
}

// A single EasyIMS tells the core who it is in status.single: its
// addresses and service /32s reach the cluster view; a hostile heartbeat
// is cut down to addresses that parse.
func TestIMSSingleOf(t *testing.T) {
	if imsSingleOf(nil) != nil || imsSingleOf(&link.Link{}) != nil {
		t.Fatal("no heartbeat, no single")
	}
	l := &link.Link{LastHeartbeat: &link.Heartbeat{Status: map[string]any{"single": map[string]any{
		"hostname": "ims-a", "management": "192.0.2.20", "transit": "198.51.100.20", "bgp_address": "not-an-address",
		"service": []any{"203.0.113.50", "bad", "203.0.113.50"}}}}}
	one := imsSingleOf(l)
	if one == nil || one.Hostname != "ims-a" || one.Management != "192.0.2.20" || one.Transit != "198.51.100.20" || one.BGPAddress != "" ||
		len(one.Service) != 1 || one.Service[0] != "203.0.113.50" {
		t.Fatalf("single %+v", one)
	}
}
