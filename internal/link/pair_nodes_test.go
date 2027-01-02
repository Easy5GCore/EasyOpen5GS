package link

import (
	"encoding/json"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyCore-HA/hanode"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

// pairNode is node id of a pair whose nodes have the transit addresses
// 192.0.2.20 (a) and 192.0.2.21 (b) and the loopbacks 198.51.100.47 (a)
// and 198.51.100.130 (b), as that node's node.yaml has it.
func pairNode(id hanode.ID) hanode.Node {
	a := hanode.Node{ID: hanode.A, Hostname: "core-a", Management: netip.MustParseAddr("198.51.100.20"),
		Transit: netip.MustParseAddr("192.0.2.20"), Loopback: netip.MustParseAddr("198.51.100.47"), Link: netip.MustParseAddr("192.0.2.120")}
	b := hanode.Node{ID: hanode.B, Hostname: "core-b", Management: netip.MustParseAddr("198.51.100.21"),
		Transit: netip.MustParseAddr("192.0.2.21"), Loopback: netip.MustParseAddr("198.51.100.130"), Link: netip.MustParseAddr("192.0.2.121")}
	peer := func(n hanode.Node) hanode.Peer {
		return hanode.Peer{ID: n.ID, Hostname: n.Hostname, Management: n.Management, Transit: n.Transit, Loopback: n.Loopback, Link: n.Link}
	}
	if id == hanode.A {
		a.Peer = peer(b)
		return a
	}
	b.Peer = peer(a)
	return b
}

func pairManifest(t *testing.T, s core.Site, p *PairView) CoreManifest {
	t.Helper()
	return BuildCoreManifest(ManifestInput{Site: s, Deployed: true, Host: testHost(), Pair: p,
		BGPStates: map[string]string{"192.0.2.10": "Established"}, Now: time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)})
}

// A single node: one speaker, role single, the UPF address is not floating;
// peering_addresses (what older EasyIMS clients read) is unchanged.
func TestCoreManifestBGPNodesSingle(t *testing.T) {
	s := TargetSite(testSite(), testManifest(t), DefaultPolicy)
	m := pairManifest(t, s, nil)
	want := []CoreBGPNode{{Address: "192.0.2.20", ASN: m.BGP.LocalASN, Role: "single"}}
	if !slices.Equal(m.BGP.Nodes, want) {
		t.Errorf("nodes %+v, want %+v", m.BGP.Nodes, want)
	}
	if !slices.Equal(m.BGP.PeeringAddresses, []string{"192.0.2.20"}) || m.UERouting.NextHopFloating {
		t.Errorf("peering_addresses %v, next_hop_floating %v", m.BGP.PeeringAddresses, m.UERouting.NextHopFloating)
	}
}

// Both nodes of a pair, whichever node answers: node a first with its own
// address, node b with its own, each with its role; the content (and so
// the revision) is the same on both nodes and doesn't change with the
// roles.
func TestCoreManifestBGPNodesPair(t *testing.T) {
	s := TargetSite(testSite(), testManifest(t), DefaultPolicy)
	fromA := pairManifest(t, s, &PairView{Node: pairNode(hanode.A), Role: "active", PeerRole: "standby"})
	fromB := pairManifest(t, s, &PairView{Node: pairNode(hanode.B), Role: "standby", PeerRole: "active"})
	want := []CoreBGPNode{
		{Node: "a", Hostname: "core-a", Address: "192.0.2.20", ASN: fromA.BGP.LocalASN, Role: "active"},
		{Node: "b", Hostname: "core-b", Address: "192.0.2.21", ASN: fromA.BGP.LocalASN, Role: "standby"},
	}
	for name, m := range map[string]CoreManifest{"node a": fromA, "node b": fromB} {
		if !slices.Equal(m.BGP.Nodes, want) {
			t.Errorf("%s: nodes %+v, want %+v", name, m.BGP.Nodes, want)
		}
		if !slices.Equal(m.BGP.PeeringAddresses, []string{"192.0.2.20", "192.0.2.21"}) {
			t.Errorf("%s: peering_addresses %v", name, m.BGP.PeeringAddresses)
		}
		if !m.UERouting.NextHopFloating || m.UERouting.NextHop == "" {
			t.Errorf("%s: ue_routing %+v: the UPF address floats on a pair", name, m.UERouting)
		}
		for _, a := range []string{"192.0.2.20", "192.0.2.21"} {
			if !slices.Contains(m.Egress, a) {
				t.Errorf("%s: egress_sources %v lacks %s (BGP from that node)", name, m.Egress, a)
			}
		}
	}
	if ContentHash(fromA) != ContentHash(fromB) {
		t.Error("the two nodes of a pair describe different content")
	}
	swapped := pairManifest(t, s, &PairView{Node: pairNode(hanode.A), Role: "standby", PeerRole: "active"})
	if ContentHash(swapped) != ContentHash(fromA) {
		t.Error("a switchover (roles only) changed the content hash")
	}
	if swapped.BGP.Nodes[0].Role != "standby" || swapped.BGP.Nodes[1].Role != "active" {
		t.Errorf("roles after a switchover: %+v", swapped.BGP.Nodes)
	}
	// An unknown role (stale status, peer not heard) is said so.
	if m := pairManifest(t, s, &PairView{Node: pairNode(hanode.A), Role: "active"}); m.BGP.Nodes[1].Role != "unknown" {
		t.Errorf("peer role %q, want unknown", m.BGP.Nodes[1].Role)
	}
}

// A multihop session from the BGP loopback, as planned on node a and read
// on node b: each node's own loopback.
func TestCoreManifestBGPNodesLoopback(t *testing.T) {
	s := TargetSite(testSite(), testManifest(t), DefaultPolicy)
	if s.IMS.BGP == nil {
		t.Fatal("no EasyIMS neighbor in the target site")
	}
	s.IMS.BGP.Multihop, s.IMS.BGP.UpdateSource = 2, "198.51.100.47"
	if s.BGP != nil {
		for i := range s.BGP.Neighbors {
			if s.BGP.Neighbors[i].Address == s.IMS.BGP.Address {
				s.BGP.Neighbors[i].Multihop, s.BGP.Neighbors[i].UpdateSource = 2, "198.51.100.47"
			}
		}
	}
	m := pairManifest(t, s, &PairView{Node: pairNode(hanode.B), Role: "active", PeerRole: "standby"})
	got := []string{}
	for _, n := range m.BGP.Nodes {
		got = append(got, n.Node+"="+n.Address+"/"+n.Role)
	}
	if !slices.Equal(got, []string{"a=198.51.100.47/standby", "b=198.51.100.130/active"}) {
		t.Errorf("nodes %v", got)
	}
}

// A source address both nodes share (a floating one) is one speaker.
func TestCoreManifestBGPNodesFloatingSource(t *testing.T) {
	nodes := bgpNodes("203.0.113.9", 64513, &PairView{Node: pairNode(hanode.A), Role: "active", PeerRole: "standby"})
	if len(nodes) != 1 || nodes[0].Role != "floating" || nodes[0].Node != "" || nodes[0].Address != "203.0.113.9" {
		t.Errorf("nodes %+v", nodes)
	}
}

// An older EasyIMS reads only what it knows: peering_addresses[0] stays
// the address it peered with before (node a's), and the new fields are
// extra keys it ignores.
func TestCoreManifestBGPNodesOldClient(t *testing.T) {
	s := TargetSite(testSite(), testManifest(t), DefaultPolicy)
	b, err := json.Marshal(pairManifest(t, s, &PairView{Node: pairNode(hanode.B), Role: "active", PeerRole: "standby"}))
	if err != nil {
		t.Fatal(err)
	}
	var old struct {
		BGP struct {
			LocalASN         uint32   `json:"local_asn"`
			PeeringAddresses []string `json:"peering_addresses"`
		} `json:"bgp"`
		UERouting struct {
			AnnouncesBGP bool   `json:"announces_bgp"`
			NextHop      string `json:"next_hop"`
		} `json:"ue_routing"`
	}
	if err := json.Unmarshal(b, &old); err != nil {
		t.Fatal(err)
	}
	if len(old.BGP.PeeringAddresses) == 0 || old.BGP.PeeringAddresses[0] != "192.0.2.20" || !old.UERouting.AnnouncesBGP {
		t.Errorf("old view %+v", old)
	}
}

// peerOf is Own's inverse for the node's addresses; others pass through.
func TestPeerOf(t *testing.T) {
	n := hanode.Node{ID: hanode.A, Management: netip.MustParseAddr("192.0.2.10"), Transit: netip.MustParseAddr("198.51.100.10"),
		Loopback: netip.MustParseAddr("198.51.100.110"),
		Peer: hanode.Peer{ID: hanode.B, Management: netip.MustParseAddr("192.0.2.11"), Transit: netip.MustParseAddr("198.51.100.11"),
			Loopback: netip.MustParseAddr("198.51.100.111")}}
	for in, want := range map[string]string{"192.0.2.10": "192.0.2.11", "198.51.100.10": "198.51.100.11",
		"198.51.100.110": "198.51.100.111", "203.0.113.9": "203.0.113.9", "198.51.100.111": "198.51.100.111"} {
		if got := peerOf(n, netip.MustParseAddr(in)); got.String() != want {
			t.Errorf("peerOf(%s) = %s, want %s", in, got, want)
		}
	}
	stored := netip.MustParseAddr("198.51.100.111") // the peer's loopback, as planned there
	if own := n.Own(stored); own.String() != "198.51.100.110" || peerOf(n, own) != stored {
		t.Errorf("Own %s, peerOf %s", own, peerOf(n, own))
	}
}

// The pair report rides in the manifest with each node's BGP address from
// its speaker; it is status: a change of it leaves the content hash alone.
func TestCoreManifestPairReport(t *testing.T) {
	s := TargetSite(testSite(), testManifest(t), DefaultPolicy)
	up, down := true, false
	rep := &PairReport{Node: "a", Nodes: []PairReportNode{{ID: "a", Role: "active", Holds: &up}, {ID: "b", Role: "standby", Holds: &down}},
		Health: &PairReportHealth{LinkUp: &up, ReplicationFrom: "a"}, Service: []string{"203.0.113.30"}}
	m := pairManifest(t, s, &PairView{Node: pairNode(hanode.A), Role: "active", PeerRole: "standby", Report: rep})
	if m.Pair == nil || m.Pair.Nodes[0].BGPAddress != "192.0.2.20" || m.Pair.Nodes[1].BGPAddress != "192.0.2.21" || m.Pair.Service[0] != "203.0.113.30" {
		t.Fatalf("pair %+v", m.Pair)
	}
	if rep.Nodes[0].BGPAddress != "" {
		t.Error("the manifest wrote into its input's report")
	}
	other := &PairReport{Node: "a", Nodes: []PairReportNode{{ID: "a", Role: "standby"}, {ID: "b", Role: "active"}}, Health: &PairReportHealth{LinkUp: &down}}
	m2 := pairManifest(t, s, &PairView{Node: pairNode(hanode.A), Role: "active", PeerRole: "standby", Report: other})
	if ContentHash(m) != ContentHash(m2) {
		t.Error("a change of the pair report changed the content hash")
	}
	if m := pairManifest(t, s, &PairView{Node: pairNode(hanode.A), Role: "active", PeerRole: "standby"}); m.Pair != nil {
		t.Errorf("no report, pair %+v", m.Pair)
	}
	b, _ := json.Marshal(pairManifest(t, s, nil))
	if containsKey(b, "pair") {
		t.Error("a single node's manifest carries a pair")
	}
}

func containsKey(b []byte, k string) bool {
	var m map[string]json.RawMessage
	_ = json.Unmarshal(b, &m)
	_, ok := m[k]
	return ok
}

// The NTP service address goes to EasyIMS (its hosts take their time from
// it); without one the list is empty, never null.
func TestCoreManifestNTP(t *testing.T) {
	s := TargetSite(testSite(), testManifest(t), DefaultPolicy)
	s.Network.L3.NTPAddress = ""
	m := pairManifest(t, s, nil)
	if m.NTP.Servers == nil || len(m.NTP.Servers) != 0 {
		t.Fatalf("no NTP address: %#v", m.NTP)
	}
	s.Network.L3.NTPAddress = "203.0.113.20"
	m2 := pairManifest(t, s, nil)
	if a := core.NTPServiceAddress(s); a == "" || !slices.Equal(m2.NTP.Servers, []string{a}) {
		t.Fatalf("NTP %#v, want [%s]", m2.NTP, a)
	}
	if ContentHash(m) == ContentHash(m2) {
		t.Error("the NTP address is not part of the content hash")
	}
}
