package api

import (
	"net/netip"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyCore-HA/ha"
	"github.com/Easy5GCore/EasyCore-HA/hanode"
)

func TestPairReport(t *testing.T) {
	now := time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)
	n := hanode.Node{ID: hanode.B, Hostname: "core-b", Management: netip.MustParseAddr("192.0.2.22"),
		Peer: hanode.Peer{ID: hanode.A, Hostname: "core-a", Management: netip.MustParseAddr("192.0.2.29")}}
	st := ha.Status{Node: "b", Role: ha.RoleActive, Position: ha.Position{MariaDB: "0-2-9"},
		Routing: ha.RoutingStatus{Known: true, OwnCost: 59998, Floating: []string{"198.51.100.31", "198.51.100.30", "bad"}},
		Peer:    ha.PeerView{Node: "a", Role: ha.RoleStandby, SeenLink: now.Add(-time.Second), SeenMgmt: now.Add(-time.Minute), CaughtUp: true}}
	r := pairReport(n, "active", "standby", st, true, now)
	if r.Node != "b" || len(r.Nodes) != 2 || r.Nodes[0].ID != "a" || r.Nodes[1].ID != "b" {
		t.Fatalf("report %+v", r)
	}
	a, b := r.Nodes[0], r.Nodes[1]
	if a.Role != "standby" || a.Management != "192.0.2.29" || a.Version != "" || a.Holds == nil || *a.Holds {
		t.Errorf("peer %+v", a)
	}
	if b.Role != "active" || b.Hostname != "core-b" || b.Version == "" || b.Holds == nil || !*b.Holds {
		t.Errorf("self %+v", b)
	}
	h := r.Health
	if h == nil || !*h.LinkUp || *h.HeartbeatUp || h.ReplicationFrom != "b" || h.ReplicationOK == nil || !*h.ReplicationOK {
		t.Errorf("health %+v", h)
	}
	if len(r.Service) != 2 || r.Service[0] != "198.51.100.30" {
		t.Errorf("service %v", r.Service)
	}

	// A standby that must re-seed: replication not in step.
	st.Peer.NeedReseed = 3
	if h := pairReport(n, "active", "standby", st, true, now).Health; h.ReplicationOK == nil || *h.ReplicationOK {
		t.Errorf("re-seed pending: %+v", h)
	}
	// Routing not known: nobody is said to hold the addresses.
	st.Routing.Known = false
	if r := pairReport(n, "active", "standby", st, true, now); r.Nodes[0].Holds != nil || r.Nodes[1].Holds != nil {
		t.Errorf("holds without routing: %+v", r.Nodes)
	}
	// A stale status: the nodes only.
	if r := pairReport(n, "unknown", "unknown", st, false, now); r.Health != nil || r.Service != nil || r.Nodes[1].Holds != nil {
		t.Errorf("stale: %+v", r)
	}
	// No active node: no replication direction.
	st.Role, st.Peer.Role = ha.RoleStandby, ha.RoleStandby
	if h := pairHealth(st, now); h.ReplicationFrom != "" || h.ReplicationOK != nil {
		t.Errorf("no active: %+v", h)
	}
}
