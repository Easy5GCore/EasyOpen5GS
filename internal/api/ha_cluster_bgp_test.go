package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/cluster"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

// Each core node's neighbors become the sessions with the other pairs'
// nodes, matched on the node's loopback (else its transit address); a
// neighbor of no node (the upstream, a stranger) is left out.
func TestClusterSessions(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	pairs := []cluster.Pair{
		{Kind: cluster.KindCore, Nodes: []cluster.Node{{ID: "a", Loopback: "192.0.2.1"}, {ID: "b", Loopback: "192.0.2.2"}}},
		{Kind: cluster.KindIMS, Nodes: []cluster.Node{{ID: "a", Loopback: "192.0.2.36"}, {ID: "b", Loopback: "192.0.2.37"}}},
		{Kind: cluster.KindEPDG, Nodes: []cluster.Node{{ID: "a", Loopback: "192.0.2.50"}}},
		{Kind: cluster.KindDNS, Nodes: []cluster.Node{{ID: "a", Transit: "198.51.100.53"}, {ID: "b"}}},
	}
	readings := []bgpReading{
		{node: "b", at: at, ns: []HAIMSNeighbor{
			{Address: "192.0.2.36", State: "Established", UpSeconds: 3600, Sent: 3, Received: 1},
			{Address: "192.0.2.37", State: "Active"},
			{Address: "198.51.100.53", State: "Established", UpSeconds: 10, Sent: 3},
			{Address: "203.0.113.1", State: "Established"},
		}},
		{node: "a", at: at, ns: []HAIMSNeighbor{{Address: "192.0.2.36", State: "Idle"}}},
	}
	got := clusterSessions(readings, pairs)
	if len(got) != 4 {
		t.Fatalf("sessions %+v", got)
	}
	x := got[0]
	if x.From != (cluster.BGPEnd{Pair: "core", Node: "b"}) || x.To != (cluster.BGPEnd{Pair: "ims", Node: "a"}) || x.State != "Established" || x.UpSince == nil ||
		!x.UpSince.Equal(at.Add(-time.Hour)) || *x.PrefixesSent != 3 || *x.PrefixesReceived != 1 || x.Address != "192.0.2.36" {
		t.Errorf("b to ims a: %+v", x)
	}
	if got[1].To.Node != "b" || got[1].State != "Active" || got[1].UpSince != nil {
		t.Errorf("b to ims b: %+v", got[1])
	}
	if got[2].To != (cluster.BGPEnd{Pair: "dns", Node: "a"}) {
		t.Errorf("b to dns a (on its transit address): %+v", got[2])
	}
	if got[3].From.Node != "a" || got[3].State != "Idle" {
		t.Errorf("a to ims a: %+v", got[3])
	}
	// None: an empty list, never null (null is an older core).
	b, _ := json.Marshal(cluster.Model{BGP: clusterSessions(nil, pairs)})
	if !strings.Contains(string(b), `"bgp":[]`) {
		t.Fatalf("no sessions: %s", b)
	}
}

// This node's FRR is read at most every few seconds.
func TestLocalBGPCache(t *testing.T) {
	var l localBGP
	calls := 0
	read := func(context.Context) ([]network.BGPNeighbor, error) {
		calls++
		return []network.BGPNeighbor{{Address: "192.0.2.36", State: "Established", UpMs: 5000, Sent: 3}}, nil
	}
	for range 3 {
		ns, _, err := l.read(context.Background(), read)
		if err != nil || len(ns) != 1 || ns[0].UpSeconds != 5 || ns[0].Sent != 3 {
			t.Fatalf("read %+v %v", ns, err)
		}
	}
	if calls != 1 {
		t.Fatalf("FRR read %d times", calls)
	}
}
