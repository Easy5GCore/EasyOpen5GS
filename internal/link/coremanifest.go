package link

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyCore-HA/hanode"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

// ManifestInput is what the core manifest is built from.
type ManifestInput struct {
	// Site is the plan in force (or the draft when Deployed is false).
	Site       core.Site
	Deployed   bool
	Host       core.HostFacts
	InstanceID string
	UIURL      string
	Version    string
	Build      core.BuildInfo
	// BGPStates maps a neighbor's address to its session state.
	BGPStates map[string]string
	Pending   Pending
	Time      TimeStatus
	Revision  int64
	Now       time.Time
	// MetricsWanted: EasyIMS asked for metrics (for the L2 warning).
	MetricsWanted bool
	// Pair is this node's high-availability pair (nil on a single node).
	Pair *PairView
	// APINodes are the pair's API endpoints (nil on a single node).
	APINodes []CoreAPINode
	// EasyDNS is the EasyDNS this core owns (nil: none), with IMSZones
	// set when it serves EasyIMS's published zones.
	EasyDNS *EasyDNSInfo
}

// PairView is the high-availability pair as the manifest needs it: this
// node's identity (node.yaml) and both nodes' roles now.
type PairView struct {
	Node hanode.Node
	// Role is this node's role and PeerRole the peer's (ha.Role values),
	// "unknown" when the controller's status is stale or the peer is not
	// heard.
	Role, PeerRole string
	// Report is the pair as the manifest reports it to EasyIMS (pair).
	Report *PairReport
}

// BuildCoreManifest describes the core to EasyIMS. It is pure: the same
// input gives the same manifest.
func BuildCoreManifest(in ManifestInput) CoreManifest {
	s := in.Site.Clone()
	core.Normalize(&s)
	v := core.IMSViewOf(s)
	ims := s.IMS
	has4G, has5G := core.Has4G(s.CoreType), core.Has5G(s.CoreType)
	m := CoreManifest{
		SchemaVer: SchemaVersion, Kind: "easyopen5gs.core", InstanceID: in.InstanceID, Revision: in.Revision,
		GeneratedAt: in.Now.UTC().Format(time.RFC3339),
		Product:     CoreProduct{Name: "EasyOpen5GS", Version: in.Version, LinkAPI: slices.Clone(APIVersions), CoreBuild: in.Build},
		UIURL:       in.UIURL, Deployed: in.Deployed, CoreType: s.CoreType, Mode: s.Network.Mode,
		PLMN:       PLMN{MCC: s.Identity.MCC, MNC: s.Identity.MNC},
		Domains:    CoreDomains{EPC: core.ZoneEPC(s), FiveGC: core.Zone5GC(s), IMS: core.ZoneIMS(s)},
		DNS:        CoreDNS{Servers: []string{}, Zones: core.Zones(s), Delegations: []Delegation{}},
		HSS:        CoreHSS{AAAPeers: []core.AAAPeer{}},
		DNNs:       []CoreDNN{},
		BGP:        CoreBGP{PeeringAddresses: []string{}, Announced: []string{}, Neighbors: []CoreBGPPeer{}, Nodes: []CoreBGPNode{}},
		Egress:     []string{},
		Metrics:    []MetricsURL{},
		Pending:    in.Pending,
		Time:       in.Time,
		Dashboards: []Dashboard{},
		Warnings:   []ManifestNote{},
		APINodes:   apiNodes(in.APINodes),
	}
	m.NTP.Servers = []string{}
	if a := core.NTPServiceAddress(s); a != "" {
		m.NTP.Servers = append(m.NTP.Servers, a)
	}
	if m.Time.Sources == nil {
		m.Time.Sources = []string{}
	}
	if in.UIURL != "" {
		m.Dashboards = append(m.Dashboards, Dashboard{Title: "Monitoring (Grafana)", URL: strings.TrimSuffix(in.UIURL, "/") + "/grafana/"})
	}
	facing := core.OwnAddresses(s) || core.IMSFacingAddress(s) != ""
	// A plan in force that predates network.l3.dns_address gets one from
	// Normalize above, but no deployment has put it on the dummy interface
	// (or into OSPF) yet: publish it only once it is in the applied plan.
	dnsPending := in.Deployed && v.DNSAddress != "" && v.DNSAddress == core.DNSServiceAddress(s) &&
		!core.DNSAddressStored(in.Site)
	if dnsPending {
		m.Warnings = append(m.Warnings, ManifestNote{Code: "link.dns_pending",
			Message: fmt.Sprintf("BIND's address %s goes live with the next deployment of the core plan; until then the core's DNS answers this host only", v.DNSAddress)})
	} else if servers := core.EasyDNSServers(s); len(servers) > 0 {
		// After the handover EasyIMS forwards the epc/5gc zones to the
		// EasyDNS servers (the core's BIND is a forward-only cache).
		m.DNS.Servers = append(m.DNS.Servers, servers...)
	} else if v.DNSAddress != "" {
		m.DNS.Servers = append(m.DNS.Servers, v.DNSAddress)
	} else if ims.Enabled {
		m.Warnings = append(m.Warnings, ManifestNote{Code: "link.dns_local_only",
			Message: "The core's DNS answers this host only: keep the core's epc/5gc names on EasyIMS with this manifest's addresses"})
	}
	m.DNS.Mode = core.DNSMode(s)
	if in.EasyDNS != nil {
		e := *in.EasyDNS
		e.Servers, e.Names = orEmpty(e.Servers), orEmpty(e.Names)
		m.DNS.EasyDNS = &e
	}
	if in.EasyDNS == nil || !in.EasyDNS.IMSZones {
		// Once EasyDNS serves the IMS zones nothing is delegated to EasyIMS.
		m.DNS.Delegations = append(m.DNS.Delegations, imsDelegations(s)...)
	}

	// Rx: the PCRF.
	m.Rx = CoreRx{Available: has4G, Transport: "tcp"}
	if has4G {
		m.Rx.PCRFIdentity, m.Rx.Realm, m.Rx.Address, m.Rx.Port, m.Rx.Reachable =
			v.PCRFIdentity, v.Realm, v.PCRFAddress, v.PCRFPort, v.PCRFReachable
		if core.RxPeer(s) {
			m.Rx.PeerConfigured = ims.PCSCFIdentity
		}
	}
	// N5: the SCP and the PCF.
	if has5G {
		port := core.RolePort("sbi")
		m.N5 = CoreN5{Available: v.SCPReachable,
			SCP: SBIPeer{Name: v.SCPName, Address: v.SCPAddress, Port: port, Scheme: "http"},
			PCF: SBIPeer{Name: v.PCFName, Address: v.PCFAddress, Port: port, Scheme: "http"},
			NRF: SBIPeer{Name: core.NameOf(s, "nrf", "sbi")}, QoSReferences: []string{}}
		if ims.Enabled && ims.N5 {
			m.N5.QoSReferences = append(m.N5.QoSReferences, "qosVoNR")
		}
		if a := core.IMSFacingAddress(s); a != "" {
			// In L2 the PCF stays on loopback; its notifications leave from
			// the host (the IMS-facing address or the routed source).
			m.N5.PCF.Address = a
		}
	} else {
		m.N5 = CoreN5{QoSReferences: []string{}}
	}
	if !has5G && !has4G {
		m.N5.QoSReferences = []string{}
	}

	// HSS.
	if has4G && ims.Enabled {
		m.HSS.SMSOverIMS = ims.SMSOverIMS
		m.HSS.AAAPeers = append(m.HSS.AAAPeers, core.AAAPeersOf(s)...)
	}

	// DNNs.
	minMTU := 0
	for i, d := range s.DNNs {
		if i == 0 || d.MTU < minMTU {
			minMTU = d.MTU
		}
	}
	exempt := core.NATExempt(s)
	if exempt == nil {
		exempt = []string{}
	}
	announced := core.AnnouncedPools(s)
	for _, d := range s.DNNs {
		cd := CoreDNN{Name: d.Name, IPv4Pool: d.Subnet, NAT: d.NAT, NATExempt: []string{}, Purpose: d.Purpose,
			PCSCF: []string{}, UEDNS: slices.Clone(d.DNS), MTU: minMTU}
		if cd.UEDNS == nil {
			cd.UEDNS = []string{}
		}
		if d.NAT {
			cd.NATExempt = slices.Clone(exempt)
		}
		if p, err := netip.ParsePrefix(d.Subnet); err == nil {
			cd.Announced = slices.Contains(announced, p.Masked().String())
		}
		if ims.Enabled && strings.EqualFold(d.Name, ims.DNN) {
			cd.PCSCF = slices.Clone(ims.PCSCF)
			cd.DefaultQoS = &DefaultQoS{QCI: 5, ARPPriority: 1}
		} else if len(d.PCSCF) > 0 {
			cd.PCSCF = slices.Clone(d.PCSCF)
		}
		if cd.PCSCF == nil {
			cd.PCSCF = []string{}
		}
		m.DNNs = append(m.DNNs, cd)
	}

	// BGP.
	if b := core.EffectiveBGP(s); b != nil {
		m.BGP.LocalASN = b.ASN
		m.BGP.Announced = append(m.BGP.Announced, announced...)
		for _, n := range b.Neighbors {
			isLink := ims.Enabled && ims.BGP != nil && n.Address == ims.BGP.Address
			m.BGP.Neighbors = append(m.BGP.Neighbors, CoreBGPPeer{Address: n.Address, RemoteASN: n.RemoteASN,
				State: in.BGPStates[n.Address], Link: isLink})
			if isLink {
				m.BGP.BFD = n.BFD
				if pa := PeerAddress(s, in.Host, n); pa != "" {
					m.BGP.Nodes = bgpNodes(pa, b.ASN, in.Pair)
					for _, nd := range m.BGP.Nodes {
						m.BGP.PeeringAddresses = append(m.BGP.PeeringAddresses, nd.Address)
					}
					m.BGP.RouterID = pa
				}
			}
		}
	}
	if l3 := s.Network.L3; s.Network.Mode == core.ModeL3 && l3 != nil {
		if p, err := netip.ParsePrefix(l3.TransitAddress); err == nil && m.BGP.RouterID == "" {
			m.BGP.RouterID = p.Addr().String()
		}
	}

	// UE routing: the pools and their next hop, the UPF's address (in the
	// older L2 plan the NFs are host-local: the IMS-facing address).
	m.UERouting = CoreUERouting{NextHop: publicAddr(core.NFAddress(s, "upf", "gtpu")), Pools: []string{}, NextHopFloating: in.Pair != nil}
	if m.UERouting.NextHop == "" {
		m.UERouting.NextHop = core.IMSFacingAddress(s)
	}
	if m.UERouting.NextHop == "" {
		m.UERouting.NextHopFloating = false
	}
	for _, d := range m.DNNs {
		if p, err := netip.ParsePrefix(d.IPv4Pool); err == nil {
			m.UERouting.Pools = append(m.UERouting.Pools, p.Masked().String())
		}
		if d.Announced && len(m.BGP.Neighbors) > 0 {
			m.UERouting.AnnouncesBGP = true
		}
	}

	// Egress: where the core's traffic to EasyIMS comes from.
	egress := func(a string) {
		if ip, err := netip.ParseAddr(a); err == nil && !ip.IsLoopback() && !slices.Contains(m.Egress, a) {
			m.Egress = append(m.Egress, a)
		}
	}
	for _, a := range m.BGP.PeeringAddresses {
		egress(a)
	}
	egress(m.Rx.Address)
	egress(m.N5.SCP.Address)
	egress(m.N5.PCF.Address)
	for _, a := range m.DNS.Servers {
		egress(a)
	}
	if s.Network.Mode == core.ModeL2 && in.Host.MgmtAddress != "" {
		a := in.Host.MgmtAddress
		if p, err := netip.ParsePrefix(a); err == nil {
			a = p.Addr().String()
		}
		egress(a)
	}

	// Capabilities.
	var aaaIDs []string
	for _, a := range m.HSS.AAAPeers {
		aaaIDs = append(aaaIDs, a.Identity)
	}
	if aaaIDs == nil {
		aaaIDs = []string{}
	}
	m.Caps = Capabilities{Rx: has4G, N5: has5G && v.SCPReachable, IMSVoPS4G: has4G, IMSVoPS5G: has5G, S2b: has4G,
		SWxPeers: aaaIDs, S6bPeers: slices.Clone(aaaIDs), QoSProfiles: has5G, SMSOverIMS: has4G, RestartMobility: true, UELookup: true,
		IMSFacing: facing}
	if has4G {
		m.S2b = CoreS2b{SMFGTPCAddress: publicAddr(core.NFAddress(s, "smf", "gtpc")), UPFGTPUAddress: publicAddr(core.NFAddress(s, "upf", "gtpu"))}
	}

	// Metrics EasyIMS may scrape.
	for _, nf := range core.IMSMetricsNFs() {
		if !slices.Contains(core.EnabledNFs(s.CoreType), nf) || !core.IMSMetricsShared(s, nf) {
			continue
		}
		if a := core.NFAddress(s, nf, "metrics"); a != "" {
			m.Metrics = append(m.Metrics, MetricsURL{NF: nf, URL: fmt.Sprintf("http://%s:%d/metrics", a, core.RolePort("metrics"))})
		}
	}
	if ims.Enabled && s.Network.Mode == core.ModeL2 && core.PerNFL2(s) == nil && (ims.ShareMetrics || in.MetricsWanted) {
		m.Warnings = append(m.Warnings, ManifestNote{Code: "link.metrics_unavailable",
			Message: "In L2 mode the NF metrics listen on host-local addresses: they are not shared (use L3 mode)"})
	} else if ims.Enabled && in.MetricsWanted && !ims.ShareMetrics {
		m.Warnings = append(m.Warnings, ManifestNote{Code: "link.metrics_refused",
			Message: "The core's administrator doesn't share the NF metrics"})
	}
	if ims.Enabled && s.Network.Mode == core.ModeL2 && core.PerNFL2(s) == nil && core.IMSFacingAddress(s) == "" {
		m.Warnings = append(m.Warnings, ManifestNote{Code: "link.ims_facing_missing",
			Message: "L2 mode without an IMS-facing address: EasyIMS can't reach the PCRF, SCP or DNS"})
	}
	if in.Pair != nil {
		m.Pair = pairReportOf(in.Pair.Report, m.BGP.Nodes)
	}
	return m
}

// pairReportOf is the manifest's copy of the pair report, each node's BGP
// address the one its BGP speaker uses (bgp.nodes): nil without a report.
func pairReportOf(r *PairReport, speakers []CoreBGPNode) *PairReport {
	if r == nil {
		return nil
	}
	out := *r
	out.Nodes = slices.Clone(r.Nodes)
	out.Service = slices.Clone(r.Service)
	for i, n := range out.Nodes {
		for _, sp := range speakers {
			if sp.Node == n.ID {
				out.Nodes[i].BGPAddress = sp.Address
			}
		}
	}
	return &out
}

// bgpNodes are the core's BGP speakers toward EasyIMS: the single node, or
// both nodes of an HA pair. pa is the plan's peering address (the update
// source as planned, on whichever node that was); each node uses its own
// version of it (hanode.Node.Own, peerOf). An address that is the same on
// both nodes (a floating update source) is one speaker, on the active node.
// Node a comes first, so the order does not change with the roles.
func bgpNodes(pa string, asn uint32, p *PairView) []CoreBGPNode {
	if p == nil {
		return []CoreBGPNode{{Address: pa, ASN: asn, Role: "single"}}
	}
	a, err := netip.ParseAddr(pa)
	if err != nil {
		return []CoreBGPNode{{Address: pa, ASN: asn, Role: "unknown"}}
	}
	own := p.Node.Own(a)
	peer := peerOf(p.Node, own)
	if peer == own {
		return []CoreBGPNode{{Address: own.String(), ASN: asn, Role: "floating"}}
	}
	role := func(r string) string {
		if r == "" {
			return "unknown"
		}
		return r
	}
	out := []CoreBGPNode{
		{Node: string(p.Node.ID), Hostname: p.Node.Hostname, Address: own.String(), ASN: asn, Role: role(p.Role)},
		{Node: string(p.Node.Peer.ID), Hostname: p.Node.Peer.Hostname, Address: peer.String(), ASN: asn, Role: role(p.PeerRole)},
	}
	slices.SortFunc(out, func(x, y CoreBGPNode) int { return strings.Compare(x.Node, y.Node) })
	return out
}

// imsDelegations are the NS delegations of the IMS zones to EasyIMS's DNS
// (a normalized site; none without the IMS settings or EasyIMS's DNS).
func imsDelegations(s core.Site) []Delegation {
	out := []Delegation{}
	if !s.IMS.Enabled || s.IMS.DNS == "" {
		return out
	}
	for _, parent := range core.ParentZones(s) {
		z := "ims." + parent
		out = append(out, Delegation{Zone: z, Parent: parent, Method: "ns", NS: []NSGlue{{Name: "ns." + z, Address: s.IMS.DNS}}})
	}
	return out
}

// publicAddr is a, or "" for a loopback address.
func publicAddr(a string) string {
	if ip, err := netip.ParseAddr(a); err == nil && !ip.IsLoopback() {
		return a
	}
	return ""
}

// PeerAddress is the address of this host a BGP neighbor talks to: the
// update source, else the host's address on the neighbor's subnet.
func PeerAddress(s core.Site, h core.HostFacts, n core.BGPNeighbor) string {
	if n.UpdateSource != "" {
		return n.UpdateSource
	}
	a, err := netip.ParseAddr(n.Address)
	if err != nil {
		return ""
	}
	var cands []string
	for _, hi := range h.Interfaces {
		cands = append(cands, hi.Addresses...)
	}
	if l3 := s.Network.L3; s.Network.Mode == core.ModeL3 && l3 != nil {
		cands = append(cands, l3.TransitAddress)
	}
	for _, c := range cands {
		if p, err := netip.ParsePrefix(c); err == nil && p.Bits() < 32 && p.Masked().Contains(a) {
			return p.Addr().String()
		}
	}
	return ""
}

// ContentHash hashes a manifest's content: generated_at, revision,
// pending, time, BGP session states, the pair nodes' roles (BGP and API
// nodes), the pair report and the cluster are not content.
func ContentHash(m CoreManifest) string {
	m.GeneratedAt, m.Revision, m.Pending, m.Time = "", 0, Pending{}, TimeStatus{}
	nb := make([]CoreBGPPeer, len(m.BGP.Neighbors))
	for i, n := range m.BGP.Neighbors {
		n.State = ""
		nb[i] = n
	}
	m.BGP.Neighbors = nb
	nodes := make([]CoreBGPNode, len(m.BGP.Nodes))
	for i, n := range m.BGP.Nodes {
		n.Role = ""
		nodes[i] = n
	}
	m.BGP.Nodes = nodes
	api := make([]CoreAPINode, len(m.APINodes))
	for i, n := range m.APINodes {
		n.Role = ""
		api[i] = n
	}
	m.APINodes = api
	m.Pair, m.Cluster = nil, nil
	b, _ := json.Marshal(m)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// peerOf is the peer's counterpart of a: node n's management, transit and
// loopback addresses become the peer's; any other address (a floating one,
// held by whichever node is active) is returned as it is. With Own it gives
// both nodes' versions of an address of the replicated data: n.Own(a) is
// this node's, peerOf(n, n.Own(a)) the peer's.
func peerOf(n hanode.Node, a netip.Addr) netip.Addr {
	switch a {
	case n.Management:
		return n.Peer.Management
	case n.Transit:
		return n.Peer.Transit
	case n.Loopback:
		return n.Peer.Loopback
	}
	return a
}

// apiNodes are the pair's API nodes, node a first.
func apiNodes(in []CoreAPINode) []CoreAPINode {
	out := slices.Clone(in)
	if out == nil {
		out = []CoreAPINode{}
	}
	slices.SortStableFunc(out, func(x, y CoreAPINode) int { return strings.Compare(x.Node, y.Node) })
	return out
}
