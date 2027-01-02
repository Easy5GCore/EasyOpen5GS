package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyCore-HA/ha"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

const ipInfoSiteJSON = `{"core_type":"both","identity":{"mcc":"001","mnc":"01","tacs":[1],"network_full":"Test","network_short":"Test","mme_gid":2,"mme_code":1,"amf_region":2,"amf_set":1,"amf_pointer":0,"slices":[{"sst":1,"sd":""}]},
"network":{"mode":"l3","l3":{"transit_interface":"ens19","transit_address":"192.0.2.10/24","area":"0.0.0.0","block":"198.51.100.0/26",
"nf_addresses":{"amf":"198.51.100.2","ausf":"198.51.100.11","bsf":"198.51.100.16","hss":"198.51.100.6","mme":"198.51.100.0","nrf":"198.51.100.10","nssf":"198.51.100.15","pcf":"198.51.100.14","pcrf":"198.51.100.4","scp":"198.51.100.5","sgwc":"198.51.100.8","sgwu":"198.51.100.1","smf":"198.51.100.7","udm":"198.51.100.12","udr":"198.51.100.13","upf":"198.51.100.3"},
"dns_address":"198.51.100.9","ntp_address":"198.51.100.19","hello":10,"dead":40,"auth":"none","source_nf":"scp"},"nat_interface":"eth0"},
"dnns":[{"name":"internet","subnet":"10.45.0.0/24","gateway":"10.45.0.1","dns":["198.51.100.9"],"mtu":1380,"nat":true,"announce":true},{"name":"ims","subnet":"10.46.0.0/24","gateway":"10.46.0.1","dns":["198.51.100.9"],"mtu":1380,"announce":true,"purpose":"ims"}],
"bgp":{"asn":65030,"neighbors":[]}}`

func ipInfoFixture(t *testing.T) ipInfoInput {
	t.Helper()
	var site core.Site
	if err := json.Unmarshal([]byte(ipInfoSiteJSON), &site); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	nl := func(name string, cidrs ...string) agentapi.NetLink {
		l := agentapi.NetLink{Name: name}
		for _, c := range cidrs {
			l.Addresses = append(l.Addresses, agentapi.NetAddr{CIDR: c})
		}
		return l
	}
	node := &agentapi.HANode{Paired: true, Hostname: "node-b", TransitInterface: "ens19", UpstreamRID: "203.0.113.1",
		Self: agentapi.HAIdentity{ID: "b", Hostname: "node-b", Management: "192.0.2.22", Transit: "198.51.100.222", Loopback: "198.51.100.230", Link: "198.51.100.231"},
		Peer: agentapi.HAIdentity{ID: "a", Hostname: "node-a", Management: "192.0.2.21", Transit: "198.51.100.221", Loopback: "198.51.100.240", Link: "198.51.100.241"}}
	st := &ha.Status{Node: "b", Role: "active", Updated: now,
		Peer: ha.PeerView{Node: "a", Role: "standby", Attached: true, Upstream: "203.0.113.1", SeenLink: now.Add(-time.Second), SeenMgmt: now.Add(-10 * time.Second)}}
	st.Routing.Upstream = "203.0.113.1"
	m := network.Model{Routing: &network.Routing{BGP: &network.BGP{ASN: 65030, Neighbors: []network.Neighbor{{Address: "198.51.100.77", RemoteASN: 65010, Multihop: 2, BFD: true}}}}}
	peerRep := &HANodeReport{Node: "a", At: now, Host: &agentapi.HANode{TransitInterface: "ens19"},
		Links: []agentapi.NetLink{nl("lo", "127.0.0.1/8"), nl("eth0", "192.0.2.21/24"), nl("ens19", "198.51.100.221/24"), nl("ha0", "198.51.100.241/32"), nl("dummy-bgp", "198.51.100.240/32")},
		Routing: &network.RoutingStatus{
			OSPF: &network.OSPFStatus{
				Neighbors:  []network.OSPFNeighbor{{RouterID: "203.0.113.1", Interface: "ens19", Address: "198.51.100.1", State: "Full", Role: "DR"}, {RouterID: "198.51.100.222", Interface: "ens19", Address: "198.51.100.222", State: "2-Way", Role: "DROther"}},
				Interfaces: []network.OSPFInterface{{Name: "ens19", Area: "0.0.0.0", State: "DROther"}}},
			BGP: &network.BGPStatus{Neighbors: []network.BGPNeighbor{{Address: "198.51.100.77", RemoteAS: 65010, State: "Established", Sent: 0}}}}}
	return ipInfoInput{Now: now, Site: &site, Node: node, HA: st, Model: m, Peer: peerRep,
		Links: []agentapi.NetLink{nl("lo", "127.0.0.1/8"), nl("eth0", "192.0.2.22/24", "fe80::1/64"), nl("ens19", "198.51.100.222/24"), nl("ha0", "198.51.100.231/32"),
			nl("dummy-bgp", "198.51.100.230/32"), nl("dummy-amf", "198.51.100.2/32"), nl("ogstun", "10.45.0.1/24")},
		Pools: []network.CorePool{{DNN: "internet", Subnet: "10.45.0.0/24", Gateway: "10.45.0.1", Interface: "ogstun", NAT: true, Announced: true}},
		Routing: &network.RoutingStatus{
			OSPF: &network.OSPFStatus{
				Neighbors: []network.OSPFNeighbor{
					{RouterID: "203.0.113.1", Interface: "ens19", Address: "198.51.100.1", State: "Full", Role: "DR"},
					{RouterID: "198.51.100.221", Interface: "ens19", Address: "198.51.100.221", State: "2-Way", Role: "DROther"}},
				Interfaces: []network.OSPFInterface{{Name: "ens19", Area: "0.0.0.0", State: "DROther"}, {Name: "dummy-amf", Area: "0.0.0.0", Passive: true}}},
			BGP: &network.BGPStatus{ASN: 65030, Neighbors: []network.BGPNeighbor{{Address: "198.51.100.77", RemoteAS: 65010, State: "Established", Sent: 3}}},
		},
		IMS: &HAIMSBody{Paired: true, Linked: true,
			Link:  &HAIMSLink{Name: "ims-1", BGPAddress: "198.51.100.77", BGPAS: 65010, BGPSource: "plan", LastContactFrom: "192.0.2.50", LastContactNode: "b"},
			Nodes: []HAIMSNode{{Node: "a", Reported: true, Session: &HAIMSSession{State: "Established"}}, {Node: "b", Local: true, Reported: true, Session: &HAIMSSession{State: "Established", Sent: 3}}}},
	}
}

func findRow(g IPInfoGroup, addr string) *IPInfoRow {
	for _, s := range g.Sections {
		for i := range s.Rows {
			if s.Rows[i].Address == addr {
				return &s.Rows[i]
			}
		}
	}
	return nil
}

func TestIPInfoPairGroups(t *testing.T) {
	b := ipInfoAssemble(ipInfoFixture(t))
	if !b.Paired || b.LocalNode != "b" {
		t.Fatalf("paired %v local %q", b.Paired, b.LocalNode)
	}
	var titles []string
	for _, g := range b.Groups {
		titles = append(titles, g.Title)
	}
	if got := strings.Join(titles, "|"); got != "Node A|Node B|Service Addresses (Floating)|Linked EasyIMS" {
		t.Fatalf("groups: %s", got)
	}
	a, bb, fl := b.Groups[0], b.Groups[1], b.Groups[2]
	if a.Role != "standby" || bb.Role != "active" || !bb.Local || a.Local {
		t.Fatalf("roles a=%s b=%s", a.Role, bb.Role)
	}
	// Node B is read live: the prefix and interface come from its links.
	if r := findRow(bb, "192.0.2.22/24"); r == nil || r.Interface != "eth0" || r.Source != srcLive {
		t.Fatalf("node b management: %+v", r)
	}
	// Node A is read live from its own report: prefix and interface included.
	if r := findRow(a, "192.0.2.21/24"); r == nil || r.Source != srcLive || r.Interface != "eth0" {
		t.Fatalf("node a management: %+v", r)
	}
	for _, g := range b.Groups {
		for _, sec := range g.Sections {
			for _, r := range sec.Rows {
				if r.Interface == "Not Reported" || r.Source == srcIdentity {
					t.Fatalf("a reachable peer leaves no identity row: %+v", r)
				}
			}
		}
	}
	if r := findRow(a, "198.51.100.241/32"); r == nil || r.Interface != "ha0" || !strings.Contains(r.Purpose, "Pair link") {
		t.Fatalf("node a link: %+v", r)
	}
	if r := findRow(a, "198.51.100.240/32"); r == nil || r.Interface != "dummy-bgp" {
		t.Fatalf("node a loopback: %+v", r)
	}
	// Each host lists the metrics loopbacks, one per NF, on 127.0.9.N:9090.
	if r := findRow(a, "127.0.9.8:9090"); r == nil || r.NF != "AMF" || !strings.Contains(r.Purpose, "Prometheus scrape endpoint for the AMF") {
		t.Fatalf("amf metrics: %+v", r)
	}
	// The floating group: who holds it, NF purposes, DNS, NTP and the pools.
	if !strings.Contains(fl.Note, "Node B holds") {
		t.Fatalf("floating note: %q", fl.Note)
	}
	r := findRow(fl, "198.51.100.2/32")
	if r == nil || !strings.Contains(r.Purpose, "NGAP (N2) from gNBs over SCTP 38412") || r.State != "Held by Node B" || r.Interface != "dummy-amf" {
		t.Fatalf("amf row: %+v", r)
	}
	if r := findRow(fl, "198.51.100.3/32"); r == nil || !strings.Contains(r.Purpose, "GTP-U (N3) user plane from gNBs") {
		t.Fatalf("upf row: %+v", r)
	}
	if r := findRow(fl, "198.51.100.19/32"); r == nil || !strings.Contains(r.Purpose, "NTP server for BBUs") {
		t.Fatalf("ntp row: %+v", r)
	}
	if r := findRow(fl, "10.45.0.0/24"); r == nil || r.NF != "UPF" || r.State != "Announced" || !strings.Contains(r.Purpose, "internet") {
		t.Fatalf("pool row: %+v", r)
	}
	ims := b.Groups[3]
	if r := findRow(ims, "198.51.100.77/32"); r == nil || !strings.Contains(r.Purpose, "AS 65010") {
		t.Fatalf("ims bgp: %+v", r)
	}
	if r := findRow(ims, "192.0.2.50"); r == nil || !strings.Contains(r.Purpose, "link API") {
		t.Fatalf("ims caller: %+v", r)
	}
}

func TestIPInfoLinks(t *testing.T) {
	b := ipInfoAssemble(ipInfoFixture(t))
	var kinds []string
	for _, l := range b.Links {
		kinds = append(kinds, l.Kind+":"+l.FromHost+"->"+l.ToHost)
	}
	want := "pair:Node A->Node B|heartbeat:Node A->Node B|ospf:Node A->Upstream Router|ospf:Node B->Upstream Router|bgp:Node A->EasyIMS|bgp:Node B->EasyIMS"
	if got := strings.Join(kinds, "|"); got != want {
		t.Fatalf("links:\n got %s\nwant %s", got, want)
	}
	by := map[string]IPInfoLink{}
	for _, l := range b.Links {
		by[l.Kind+l.FromHost] = l
	}
	if l := by["pairNode A"]; l.State != "Up" || l.Tone != "ok" || !strings.Contains(l.Purpose, "MariaDB and MongoDB replication") {
		t.Fatalf("pair: %+v", l)
	}
	// The management path was last heard 10 s ago.
	if l := by["heartbeatNode A"]; l.State != "Silent" || l.Tone != "bad" || !strings.Contains(l.Detail, "eth0") {
		t.Fatalf("heartbeat: %+v", l)
	}
	if l := by["ospfNode B"]; l.State != "Full" || l.ToAddress != "198.51.100.1" || !strings.Contains(l.Detail, "Area: 0.0.0.0") ||
		!strings.HasPrefix(l.Purpose, "Active: advertises its 1 service /32, its node /32 and BGP loopback (198.51.100.230/32)") {
		t.Fatalf("node b ospf: %+v", l)
	}
	if l := by["ospfNode A"]; l.Source != srcRouting || !strings.HasPrefix(l.Purpose, "Standby: advertises only its node /32") {
		t.Fatalf("node a ospf (from its own report): %+v", l)
	}
	if l := by["bgpNode B"]; l.Detail != "AS: 65030 to 65010; Multihop: 2" || l.Announces != "3 prefixes sent, 0 prefixes received" ||
		l.Purpose != "Advertises the UE pools (10.45.0.0/24) so EasyIMS reaches the phones without NAT." {
		t.Fatalf("node b bgp: %+v", l)
	}
	if l := by["bgpNode A"]; !strings.HasPrefix(l.Purpose, "Standby: session kept up, advertising nothing until failover") {
		t.Fatalf("node a bgp: %+v", l)
	}
}

func TestIPInfoBystandersAreNotListed(t *testing.T) {
	in := ipInfoFixture(t)
	in.Routing.OSPF.Neighbors = append(in.Routing.OSPF.Neighbors,
		network.OSPFNeighbor{RouterID: "192.0.2.77", Interface: "ens19", Address: "192.0.2.77", State: "2-Way", Role: "DROther"},
		network.OSPFNeighbor{RouterID: "192.0.2.78", Interface: "ens19", Address: "192.0.2.78", State: "2-Way", Role: "DROther"})
	b := ipInfoAssemble(in)
	for _, l := range b.Links {
		if strings.Contains(l.ToAddress, "192.0.2.7") || strings.Contains(l.ToHost, "Other") || strings.Contains(l.Purpose, "full adjacency") {
			t.Fatalf("a LAN bystander is listed: %+v", l)
		}
	}
	if len(b.Links) != 6 {
		t.Fatalf("a pair has exactly 6 links, got %d", len(b.Links))
	}
}

func TestIPInfoPeerUnreachable(t *testing.T) {
	in := ipInfoFixture(t)
	in.Peer, in.PeerErr = nil, "connection refused"
	b := ipInfoAssemble(in)
	a := b.Groups[0]
	if !strings.Contains(a.Note, "Node A Not Reachable: connection refused; Showing the Pair Identity") {
		t.Fatalf("note: %q", a.Note)
	}
	if r := findRow(a, "192.0.2.21"); r == nil || r.Source != srcIdentity || r.Interface != "Not Reported" {
		t.Fatalf("identity fallback: %+v", r)
	}
	var ospfA *IPInfoLink
	for i, l := range b.Links {
		if l.Kind == "ospf" && l.FromHost == "Node A" {
			ospfA = &b.Links[i]
		}
	}
	if ospfA == nil || ospfA.Source != srcHeartbeat || ospfA.State != "Attached" {
		t.Fatalf("peer ospf fallback: %+v", ospfA)
	}
}

func TestIPInfoSingleNode(t *testing.T) {
	in := ipInfoFixture(t)
	in.Node, in.HA, in.IMS = &agentapi.HANode{Hostname: "solo"}, nil, nil
	b := ipInfoAssemble(in)
	if b.Paired || len(b.Groups) != 2 || b.Groups[0].Title != "This Node" || b.Groups[0].Role != "single" || b.Groups[1].Title != "Service Addresses" {
		t.Fatalf("groups: %+v", b.Groups)
	}
	for _, l := range b.Links {
		if l.Kind == "pair" || l.Kind == "heartbeat" {
			t.Fatalf("a single node has no pair link: %+v", l)
		}
	}
}

func TestIPInfoNoSeparatorDot(t *testing.T) {
	raw, _ := json.Marshal(ipInfoAssemble(ipInfoFixture(t)))
	if strings.Contains(string(raw), " \u00b7 ") {
		t.Fatal("the owner bans the middle dot separator")
	}
}

func TestIPInfoIMSPair(t *testing.T) {
	in := ipInfoFixture(t)
	in.IMS.Link.Pair = &HAIMSPair{Node: "a", Nodes: []HAIMSPairNode{
		{ID: "a", Hostname: "ims-a", Role: "active", Management: "192.0.2.50", BGPAddress: "198.51.100.77"},
		{ID: "b", Hostname: "ims-b", Role: "standby", Management: "192.0.2.51", BGPAddress: "198.51.100.78"}}}
	// Both core nodes peer with both EasyIMS nodes.
	in.Model.Routing.BGP.Neighbors = append(in.Model.Routing.BGP.Neighbors, network.Neighbor{Address: "198.51.100.78", RemoteASN: 65010, Multihop: 2})
	in.Routing.BGP.Neighbors = append(in.Routing.BGP.Neighbors, network.BGPNeighbor{Address: "198.51.100.78", RemoteAS: 65010, State: "Established", Sent: 3})
	in.Peer.Routing.BGP.Neighbors = append(in.Peer.Routing.BGP.Neighbors, network.BGPNeighbor{Address: "198.51.100.78", RemoteAS: 65010, State: "Active"})
	b := ipInfoAssemble(in)

	var ims []IPInfoGroup
	for _, g := range b.Groups {
		if g.Kind == "ims" {
			ims = append(ims, g)
		}
	}
	if len(ims) != 2 || ims[0].Title != "EasyIMS A" || ims[1].Title != "EasyIMS B" || ims[0].Role != "active" || ims[1].Role != "standby" || ims[1].Hostname != "ims-b" {
		t.Fatalf("EasyIMS groups: %+v", ims)
	}
	if r := findRow(ims[1], "198.51.100.78/32"); r == nil || !strings.Contains(r.Purpose, "both core nodes peer with it") {
		t.Fatalf("EasyIMS B loopback: %+v", r)
	}
	if r := findRow(ims[0], "192.0.2.50"); r == nil || !strings.Contains(r.Purpose, "it calls the core's link API from here (") {
		t.Fatalf("EasyIMS A management: %+v", r)
	}
	if r := findRow(ims[1], "192.0.2.51"); r == nil || !strings.Contains(r.Purpose, "once it is the active EasyIMS node") {
		t.Fatalf("EasyIMS B management: %+v", r)
	}

	var bgp []string
	by := map[string]IPInfoLink{}
	for _, l := range b.Links {
		if l.Kind == "bgp" {
			bgp = append(bgp, l.FromHost+"->"+l.ToHost+":"+l.State)
			by[l.FromHost+l.ToHost] = l
		}
	}
	want := "Node A->EasyIMS A:Established|Node A->EasyIMS B:Active|Node B->EasyIMS A:Established|Node B->EasyIMS B:Established"
	if got := strings.Join(bgp, "|"); got != want {
		t.Fatalf("bgp links:\n got %s\nwant %s", got, want)
	}
	if l := by["Node BEasyIMS B"]; l.Purpose != "Advertises the UE pools (10.45.0.0/24) to EasyIMS B (standby) so it already holds them when it takes over the IMS." {
		t.Errorf("active to the standby EasyIMS: %q", l.Purpose)
	}
	if l := by["Node BEasyIMS A"]; l.Purpose != "Advertises the UE pools (10.45.0.0/24) so EasyIMS A (active) reaches the phones without NAT." {
		t.Errorf("active to the active EasyIMS: %q", l.Purpose)
	}
	if l := by["Node AEasyIMS B"]; !strings.HasPrefix(l.Purpose, "Standby: session kept up") || l.Tone != "warn" {
		t.Errorf("standby to EasyIMS B: %+v", l)
	}
}
