package api

// GET /network/addresses: every IP address in use in the cluster and every
// routing link between its hosts, for the Network page's IP Information tab.
//
// The answer is assembled from data the product already holds, and says
// where each row comes from (Source):
//
//	Live           this node's own interfaces (the network state)
//	Pair Identity  node.yaml: the four addresses of each node (the peer's too)
//	Core Plan      the core plan in force (service /32s, UE pools, listeners)
//	Routing        FRR's view on this node
//	Heartbeat      what this node's HA controller hears from its peer
//
// The peer's interface names and live addresses are not known here (its API
// is not reachable while it is standby), so its rows come from the pair's
// identity and the shared plan; the Notes field says so.

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyCore-HA/ha"
	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

// Row sources.
const (
	srcLive      = "Live"
	srcIdentity  = "Pair Identity"
	srcPlan      = "Core Plan"
	srcRouting   = "Routing"
	srcHeartbeat = "Heartbeat"
	srcLink      = "EasyIMS Link"
)

// IPInfoRow is one address.
type IPInfoRow struct {
	Address   string `json:"address" doc:"The address, with its prefix when known (a service /32), or with its port for a metrics endpoint"`
	Interface string `json:"interface,omitempty" required:"false" doc:"The interface that carries it; empty when it is not known (the peer's management interface)"`
	NF        string `json:"nf,omitempty" required:"false" doc:"The network function it belongs to (AMF, UPF...), when it belongs to one"`
	Purpose   string `json:"purpose" doc:"What the address is for, in plain words"`
	Source    string `json:"source" enum:"Live,Pair Identity,Core Plan,Routing,Heartbeat,EasyIMS Link" doc:"Where this node got the row"`
	State     string `json:"state,omitempty" required:"false" doc:"A short state chip: Held Now, Not Held, Announced..."`
}

// IPInfoSection is a run of rows under one heading (a host's network, one NF).
type IPInfoSection struct {
	Title string      `json:"title"`
	Note  string      `json:"note,omitempty" required:"false"`
	Rows  []IPInfoRow `json:"rows"`
}

// IPInfoGroup is a host, the floating service addresses, or the linked EasyIMS.
type IPInfoGroup struct {
	Kind     string          `json:"kind" enum:"host,floating,ims"`
	Title    string          `json:"title" doc:"Node A, Node B, This Node, Service Addresses (Floating), Linked EasyIMS"`
	Node     string          `json:"node,omitempty" required:"false" enum:",a,b" doc:"Host groups of a pair: which node"`
	Hostname string          `json:"hostname,omitempty" required:"false"`
	Role     string          `json:"role,omitempty" required:"false" enum:",active,standby,single,unknown" doc:"Host groups: the node's role"`
	Local    bool            `json:"local,omitempty" required:"false" doc:"The node that answered this request"`
	Note     string          `json:"note,omitempty" required:"false"`
	Sections []IPInfoSection `json:"sections"`
}

// IPInfoLink is one routing link or session between two hosts.
type IPInfoLink struct {
	Kind        string `json:"kind" enum:"pair,heartbeat,ospf,bgp,bfd"`
	Protocol    string `json:"protocol" doc:"OSPF, BGP, WireGuard, Heartbeat, BFD"`
	FromHost    string `json:"from_host"`
	FromAddress string `json:"from_address"`
	ToHost      string `json:"to_host"`
	ToAddress   string `json:"to_address"`
	Detail      string `json:"detail" doc:"Area, role, AS numbers, ports"`
	State       string `json:"state"`
	Tone        string `json:"tone" enum:"ok,warn,bad,idle"`
	Purpose     string `json:"purpose"`
	Announces   string `json:"announces,omitempty" required:"false" doc:"What crosses the link (prefixes)"`
	Source      string `json:"source" enum:"Live,Pair Identity,Core Plan,Routing,Heartbeat,EasyIMS Link"`
}

// IPInfoBody is GET /network/addresses.
type IPInfoBody struct {
	Paired    bool          `json:"paired"`
	LocalNode string        `json:"local_node,omitempty" required:"false" enum:",a,b"`
	At        time.Time     `json:"at"`
	Groups    []IPInfoGroup `json:"groups"`
	Links     []IPInfoLink  `json:"links"`
	Notes     []string      `json:"notes" doc:"What is this node's live view and what comes from the pair's identity"`
}

// ipInfoInput is everything the assembler reads; the handler fills it.
type ipInfoInput struct {
	Now     time.Time
	Site    *core.Site // the plan in force; nil before the first deployment
	Links   []agentapi.NetLink
	Pools   []network.CorePool
	Model   network.Model
	Routing *network.RoutingStatus // nil when FRR could not be read
	Node    *agentapi.HANode       // nil on a single node
	HA      *ha.Status             // nil when no status is available
	IMS     *HAIMSBody             // nil when not linked
}

// nfTitles and nfRoles describe the functions.
var nfRoles = map[string]string{
	"mme":  "Mobility Management Entity (4G): S1-MME to eNBs, S6a to the HSS",
	"sgwc": "Serving Gateway control plane (4G): S11 from the MME, Sxa to the SGW-U",
	"sgwu": "Serving Gateway user plane (4G): S1-U from eNBs",
	"smf":  "Session Management Function and PGW-C: session control for 4G and 5G",
	"upf":  "User Plane Function and PGW-U: carries the UE traffic, owns the UE pools",
	"hss":  "Home Subscriber Server (4G): subscriber data over Diameter S6a",
	"pcrf": "Policy and Charging Rules Function (4G): Diameter Gx and Rx",
	"amf":  "Access and Mobility Management Function (5G): NGAP from gNBs",
	"nrf":  "Network Repository Function: the functions register and find each other here",
	"scp":  "Service Communication Proxy: routes the SBI calls between functions",
	"ausf": "Authentication Server Function (5G)",
	"udm":  "Unified Data Management (5G)",
	"udr":  "Unified Data Repository (5G): the subscriber database front end",
	"pcf":  "Policy Control Function (5G)",
	"nssf": "Network Slice Selection Function (5G)",
	"bsf":  "Binding Support Function (5G): finds the PCF of a session",
}

// nfLabel is an NF's display name (AMF, SGW-C).
func nfLabel(nf string) string {
	switch nf {
	case "sgwc":
		return "SGW-C"
	case "sgwu":
		return "SGW-U"
	}
	return strings.ToUpper(nf)
}

// roleText describes one listener role, with its protocols and port.
func roleText(role string, protos []string, port int, ran string) string {
	p := strings.ToUpper(strings.Join(protos, "/"))
	switch role {
	case "sbi":
		return fmt.Sprintf("SBI (HTTP/2) over %s %d", p, port)
	case "gtpc":
		return fmt.Sprintf("GTP-C (S11, S5/S8 control) over %s %d", p, port)
	case "gtpu":
		switch ran {
		case "N3":
			return fmt.Sprintf("GTP-U (N3) user plane from gNBs over %s %d", p, port)
		case "S1-U":
			return fmt.Sprintf("GTP-U (S1-U) user plane from eNBs over %s %d", p, port)
		}
		return fmt.Sprintf("GTP-U (S5-U, N9) user plane over %s %d", p, port)
	case "pfcp":
		return fmt.Sprintf("PFCP (N4, Sxa, Sxb) over %s %d", p, port)
	case "s1ap":
		return fmt.Sprintf("S1AP (S1-MME) from eNBs over %s %d", p, port)
	case "ngap":
		return fmt.Sprintf("NGAP (N2) from gNBs over %s %d", p, port)
	case "diameter":
		return fmt.Sprintf("Diameter over %s %d", p, port)
	case "diameter-tls":
		return fmt.Sprintf("Diameter with TLS over %s %d", p, port)
	case "metrics":
		return fmt.Sprintf("Prometheus metrics over %s %d", p, port)
	}
	return fmt.Sprintf("%s over %s %d", role, p, port)
}

// withPrefix adds /32 to a bare IPv4 address.
func withPrefix(a string) string {
	if a == "" || strings.Contains(a, "/") {
		return a
	}
	if ip, err := netip.ParseAddr(a); err == nil && ip.Is4() {
		return a + "/32"
	}
	return a
}

// cidrOn is the live "address/prefix" of ip on a link, or ip alone.
func cidrOn(links []agentapi.NetLink, ip string) (cidr, iface string) {
	for _, l := range links {
		for _, a := range l.Addresses {
			if p, err := netip.ParsePrefix(a.CIDR); err == nil && p.Addr().String() == ip {
				return a.CIDR, l.Name
			}
		}
	}
	return ip, ""
}

// nodeLetter is "Node A" for "a".
func nodeLetter(id string) string { return "Node " + strings.ToUpper(id) }

// floatingSections are the service addresses by NF, the DNS and NTP
// services and the UE pools: what moves with the active node.
func floatingSections(in ipInfoInput) []IPInfoSection {
	if in.Site == nil {
		return nil
	}
	s := in.Site.Clone()
	core.Normalize(&s)
	var out []IPInfoSection
	byNF := map[string][]core.ListenerBinding{}
	for _, l := range core.Listeners(s) {
		byNF[l.NF] = append(byNF[l.NF], l)
	}
	for _, nf := range core.EnabledNFs(s.CoreType) {
		sec := IPInfoSection{Title: nfLabel(nf), Note: nfRoles[nf]}
		type group struct {
			addr  string
			roles []string
			order []string
			ports map[string][]string
			port  map[string]int
			ran   map[string]string
		}
		groups := map[string]*group{}
		var addrs []string
		for _, l := range byNF[nf] {
			if strings.HasPrefix(l.Address, "127.0.9.") {
				continue // the metrics loopbacks are per host
			}
			g := groups[l.Address]
			if g == nil {
				g = &group{addr: l.Address, ports: map[string][]string{}, port: map[string]int{}, ran: map[string]string{}}
				groups[l.Address] = g
				addrs = append(addrs, l.Address)
			}
			if !slices.Contains(g.order, l.Role) {
				g.order = append(g.order, l.Role)
				g.port[l.Role] = l.Port
				g.ran[l.Role] = l.RAN
			}
			if !slices.Contains(g.ports[l.Role], l.Proto) {
				g.ports[l.Role] = append(g.ports[l.Role], l.Proto)
			}
		}
		for _, a := range addrs {
			g := groups[a]
			var parts []string
			for _, r := range g.order {
				parts = append(parts, roleText(r, g.ports[r], g.port[r], g.ran[r]))
			}
			row := IPInfoRow{Address: withPrefix(a), NF: nfLabel(nf), Purpose: nfLabel(nf) + ": " + strings.Join(parts, "; "), Source: srcPlan}
			if ip, err := netip.ParseAddr(a); err == nil && !ip.IsLoopback() && s.Network.Mode == "l3" {
				row.Interface = core.DummyName(nf)
			}
			sec.Rows = append(sec.Rows, row)
		}
		if len(sec.Rows) > 0 {
			out = append(out, sec)
		}
	}
	var svc IPInfoSection
	svc.Title = "Supporting Services"
	if a := core.DNSServiceAddress(s); a != "" {
		svc.Rows = append(svc.Rows, IPInfoRow{Address: withPrefix(a), Interface: core.DummyName(core.DummyDNS), NF: "DNS", Source: srcPlan,
			Purpose: "DNS (BIND): resolves the core's function names for the NFs; with EasyIMS linked it also serves the epc and 5gc zones, UDP and TCP 53"})
	}
	if a := core.NTPServiceAddress(s); a != "" {
		svc.Rows = append(svc.Rows, IPInfoRow{Address: withPrefix(a), Interface: core.DummyName(core.DummyNTP), NF: "NTP", Source: srcPlan,
			Purpose: "NTP server for BBUs: chrony serves the time to the RAN's base stations, UDP 123"})
	}
	if len(svc.Rows) > 0 {
		out = append(out, svc)
	}
	if len(in.Pools) > 0 || len(s.DNNs) > 0 {
		pools := IPInfoSection{Title: "UE Pools", Note: "Served by the UPF; each pool's gateway sits on the UPF's tunnel interface of the active node"}
		announce := map[string]bool{}
		for _, p := range core.AnnouncedPools(s) {
			announce[p] = true
		}
		purposeOf := core.DNNPurposes(s)
		if len(in.Pools) > 0 {
			for _, p := range in.Pools {
				pools.Rows = append(pools.Rows, poolRow(p.DNN, p.Subnet, p.Gateway, p.Interface, p.NAT, p.Announced, purposeOf[p.DNN]))
			}
		} else {
			for _, d := range s.DNNs {
				pools.Rows = append(pools.Rows, poolRow(d.Name, d.Subnet, d.Gateway, core.TunInterface, d.NAT, announce[d.Subnet], purposeOf[d.Name]))
			}
		}
		out = append(out, pools)
	}
	return out
}

func poolRow(dnn, subnet, gateway, iface string, nat, announced bool, purpose string) IPInfoRow {
	what := "UE pool for the DNN " + dnn
	switch purpose {
	case "ims":
		what += " (IMS signalling)"
	case "ut":
		what += " (XCAP, Ut)"
	}
	nats := "traffic leaves without NAT"
	if nat {
		nats = "traffic leaves with source NAT"
	}
	r := IPInfoRow{Address: subnet, Interface: iface, NF: "UPF", Source: srcPlan,
		Purpose: fmt.Sprintf("UPF: %s; gateway %s; %s", what, gateway, nats)}
	if announced {
		r.State = "Announced"
		r.Purpose += "; announced over BGP to EasyIMS from the active node"
	}
	return r
}

// metricsSection is a host's NF metrics endpoints (the same plan on each
// host: every host binds its own).
func metricsSection(in ipInfoInput) IPInfoSection {
	sec := IPInfoSection{Title: "NF Metrics", Note: "One Prometheus scrape endpoint per function, bound on the host itself"}
	if in.Site == nil {
		return sec
	}
	s := in.Site.Clone()
	core.Normalize(&s)
	for _, l := range core.Listeners(s) {
		if l.Role != "metrics" {
			continue
		}
		row := IPInfoRow{Address: fmt.Sprintf("%s:%d", l.Address, l.Port), NF: nfLabel(l.NF), Source: srcPlan, Interface: "lo",
			Purpose: "Prometheus scrape endpoint for the " + nfLabel(l.NF)}
		if !strings.HasPrefix(l.Address, "127.0.9.") {
			row.Purpose += ", on its service address so EasyIMS can read it"
			row.Interface = core.DummyName(l.NF)
		}
		sec.Rows = append(sec.Rows, row)
	}
	return sec
}

// hostNetwork builds one node's own addresses.
func hostNetwork(in ipInfoInput, id string, self bool) IPInfoSection {
	n := in.Node
	ident := n.Peer
	if self {
		ident = n.Self
	}
	sec := IPInfoSection{Title: "Host Addresses"}
	if !self {
		sec.Note = "Taken from the pair's identity: this node's interfaces cannot be read from here"
	}
	src := srcIdentity
	if self {
		src = srcLive
	}
	add := func(addr, iface, purpose string) {
		if addr == "" {
			return
		}
		a, found := addr, ""
		if self {
			a, found = cidrOn(in.Links, addr)
			if iface == "" {
				iface = found
			}
		}
		sec.Rows = append(sec.Rows, IPInfoRow{Address: a, Interface: iface, Purpose: purpose, Source: src})
	}
	mgmtIface := ""
	if self {
		_, mgmtIface = cidrOn(in.Links, ident.Management)
	}
	if !self {
		mgmtIface = "Not Reported"
	}
	add(ident.Management, mgmtIface, "Management: this node's own web UI and API, and the second heartbeat path of the pair")
	transit := n.TransitInterface
	add(ident.Transit, transit, "L3 Transit: OSPF adjacency to the upstream router; also this node's OSPF router ID, and the path the pair link's WireGuard packets take")
	add(withPrefix(ident.Loopback), "dummy-bgp", "BGP loopback (the node's /32): source of its eBGP session to EasyIMS; announced into OSPF")
	add(withPrefix(ident.Link), "ha0", "Pair link (WireGuard ha0): heartbeats, database replication and file sync between the nodes; never announced")
	if self {
		covered := map[string]bool{"lo": true, "dummy-bgp": true, "ha0": true, mgmtIface: true, transit: true}
		for _, l := range in.Links {
			if covered[l.Name] || core.IsCoreDummy(l.Name) || l.Name == core.TunInterface {
				continue
			}
			for _, a := range l.Addresses {
				if p, err := netip.ParsePrefix(a.CIDR); err == nil && !p.Addr().IsLinkLocalUnicast() {
					sec.Rows = append(sec.Rows, IPInfoRow{Address: a.CIDR, Interface: l.Name, Source: srcLive,
						Purpose: "Other address on " + l.Name + ": " + modelDescription(in.Model, l.Name)})
				}
			}
		}
		for _, l := range in.Links {
			if l.Name != core.TunInterface {
				continue
			}
			for _, a := range l.Addresses {
				if p, err := netip.ParsePrefix(a.CIDR); err == nil && !p.Addr().IsLinkLocalUnicast() {
					sec.Rows = append(sec.Rows, IPInfoRow{Address: a.CIDR, Interface: l.Name, NF: "UPF", Source: srcLive,
						Purpose: "UPF: gateway of a UE pool on the tunnel interface"})
				}
			}
		}
	}
	return sec
}

func modelDescription(m network.Model, name string) string {
	for _, i := range m.Interfaces {
		if i.Name == name && i.Description != "" {
			return i.Description
		}
	}
	return "configured on this host"
}

// roleOf is a node's role from the HA status.
func roleOf(st *ha.Status, id, self string) string {
	if st == nil {
		return "unknown"
	}
	if id == self {
		return string(st.Role)
	}
	return string(st.Peer.Role)
}

// ipInfoAssemble builds the answer.
func ipInfoAssemble(in ipInfoInput) IPInfoBody {
	out := IPInfoBody{At: in.Now.UTC(), Groups: []IPInfoGroup{}, Links: []IPInfoLink{}, Notes: []string{}}
	paired := in.Node != nil && in.Node.Paired
	out.Paired = paired
	holder := ""
	if paired {
		self := in.Node.Self.ID
		out.LocalNode = self
		for _, id := range []string{"a", "b"} {
			ident := in.Node.Self
			isSelf := id == self
			if !isSelf {
				ident = in.Node.Peer
			}
			g := IPInfoGroup{Kind: "host", Title: nodeLetter(id), Node: id, Hostname: ident.Hostname, Local: isSelf, Role: roleOf(in.HA, id, self)}
			if g.Role == "" {
				g.Role = "unknown"
			}
			if g.Role == "active" {
				holder = id
			}
			g.Sections = []IPInfoSection{hostNetwork(in, id, isSelf), metricsSection(in)}
			out.Groups = append(out.Groups, g)
		}
		slices.SortStableFunc(out.Groups, func(x, y IPInfoGroup) int { return strings.Compare(x.Node, y.Node) })
	} else {
		g := IPInfoGroup{Kind: "host", Title: "This Node", Local: true, Role: "single"}
		if in.Node != nil {
			g.Hostname = in.Node.Hostname
		}
		g.Sections = []IPInfoSection{singleHost(in), metricsSection(in)}
		out.Groups = append(out.Groups, g)
	}
	if fl := floatingSections(in); len(fl) > 0 {
		g := IPInfoGroup{Kind: "floating", Title: "Service Addresses", Sections: fl}
		if paired {
			g.Title = "Service Addresses (Floating)"
			if holder != "" {
				g.Note = nodeLetter(holder) + " holds these addresses now. They move to the other node when it takes over."
			} else {
				g.Note = "These addresses move to whichever node is active. No node reports the active role right now."
			}
			for si := range g.Sections {
				for ri := range g.Sections[si].Rows {
					r := &g.Sections[si].Rows[ri]
					if holder != "" && r.State == "" && g.Sections[si].Title != "UE Pools" {
						r.State = "Held by " + nodeLetter(holder)
					}
				}
			}
		}
		out.Groups = append(out.Groups, g)
	}
	if g, ok := imsGroup(in); ok {
		out.Groups = append(out.Groups, g)
	}
	out.Links = ipInfoLinks(in, paired)
	if paired {
		out.Notes = append(out.Notes,
			fmt.Sprintf("Live View: %s's own interfaces are read from this node; the other node's addresses come from the pair's identity (node.yaml) and the shared core plan.", nodeLetter(in.Node.Self.ID)),
			"Metrics endpoints are the same on both hosts: each node binds its own.")
	}
	return out
}

// singleHost is a single node's addresses: every live address with what the
// model says it is for.
func singleHost(in ipInfoInput) IPInfoSection {
	sec := IPInfoSection{Title: "Host Addresses"}
	transit := map[string]bool{}
	if in.Model.Routing != nil {
		for _, t := range in.Model.Routing.Transits {
			transit[t.Interface] = true
		}
	}
	for _, l := range in.Links {
		if l.Name == "lo" || core.IsCoreDummy(l.Name) || l.Name == core.TunInterface {
			continue
		}
		for _, a := range l.Addresses {
			p, err := netip.ParsePrefix(a.CIDR)
			if err != nil || p.Addr().IsLinkLocalUnicast() {
				continue
			}
			purpose := modelDescription(in.Model, l.Name)
			switch {
			case transit[l.Name]:
				purpose = "L3 Transit: OSPF adjacency to the upstream router"
			case l.Name == "dummy-bgp":
				purpose = "BGP loopback: source of the eBGP session to EasyIMS"
			case purpose == "configured on this host":
				purpose = "Address on " + l.Name
			}
			sec.Rows = append(sec.Rows, IPInfoRow{Address: a.CIDR, Interface: l.Name, Source: srcLive, Purpose: purpose})
		}
	}
	for _, l := range in.Links {
		if l.Name != core.TunInterface {
			continue
		}
		for _, a := range l.Addresses {
			if p, err := netip.ParsePrefix(a.CIDR); err == nil && !p.Addr().IsLinkLocalUnicast() {
				sec.Rows = append(sec.Rows, IPInfoRow{Address: a.CIDR, Interface: l.Name, NF: "UPF", Source: srcLive,
					Purpose: "UPF: gateway of a UE pool on the tunnel interface"})
			}
		}
	}
	return sec
}

// imsGroup is the linked EasyIMS: what the core knows of it.
func imsGroup(in ipInfoInput) (IPInfoGroup, bool) {
	if in.IMS == nil || !in.IMS.Linked || in.IMS.Link == nil {
		return IPInfoGroup{}, false
	}
	l := in.IMS.Link
	g := IPInfoGroup{Kind: "ims", Title: "Linked EasyIMS", Hostname: l.Name,
		Note: "What the core knows of the paired EasyIMS: it holds no interface here, these are the other end of the core's sessions"}
	sec := IPInfoSection{Title: "EasyIMS Addresses"}
	if l.BGPAddress != "" {
		src := map[string]string{"link": "the IMS manifest of the link", "heartbeat": "an address EasyIMS reported", "plan": "the only BGP neighbor of the core plan"}[l.BGPSource]
		p := fmt.Sprintf("EasyIMS BGP address (its loopback, AS %d): the neighbor both nodes peer with, to announce the UE pools", l.BGPAS)
		if src != "" {
			p += "; taken from " + src
		}
		sec.Rows = append(sec.Rows, IPInfoRow{Address: withPrefix(l.BGPAddress), Purpose: p, Source: srcLink})
	} else if len(l.BGPCandidates) > 0 {
		sec.Rows = append(sec.Rows, IPInfoRow{Address: strings.Join(l.BGPCandidates, ", "), Source: srcLink,
			Purpose: "Candidates for EasyIMS's BGP address: several BGP neighbors of the core plan could be it"})
	}
	if l.LastContactFrom != "" {
		p := "Address EasyIMS calls the link API from (heartbeats, manifest, subscribers)"
		if l.LastContactNode != "" {
			p += "; the last call reached " + nodeLetter(l.LastContactNode)
		}
		sec.Rows = append(sec.Rows, IPInfoRow{Address: l.LastContactFrom, Purpose: p, Source: srcLink})
	}
	g.Sections = []IPInfoSection{sec}
	return g, len(sec.Rows) > 0
}

// ospfTone maps an OSPF neighbor state.
func ospfTone(state, role string) string {
	switch {
	case state == "Full":
		return "ok"
	case state == "2-Way" && (role == "DROther" || role == ""):
		return "ok"
	case state == "Down":
		return "bad"
	}
	return "warn"
}

func bgpTone(state string) string {
	switch state {
	case "Established":
		return "ok"
	case "Idle":
		return "bad"
	}
	return "warn"
}

// hbState is a heartbeat path's state from the time it was last heard.
func hbState(in ipInfoInput, seen time.Time) (string, string) {
	if in.HA == nil {
		return "Unknown", "idle"
	}
	if seen.IsZero() {
		return "Never Heard", "bad"
	}
	if in.HA.Peer.Lost || in.Now.Sub(seen) > 3*time.Second {
		return "Silent", "bad"
	}
	return "Up", "ok"
}

// ipInfoLinks builds the routing links table.
func ipInfoLinks(in ipInfoInput, paired bool) []IPInfoLink {
	out := []IPInfoLink{}
	self, peer := "", ""
	var selfID, peerID string
	var selfI, peerI agentapi.HAIdentity
	if paired {
		selfID, peerID = in.Node.Self.ID, in.Node.Peer.ID
		selfI, peerI = in.Node.Self, in.Node.Peer
		self, peer = nodeLetter(selfID), nodeLetter(peerID)
	} else {
		self = "This Node"
	}
	if paired {
		a, b := selfI, peerI
		an, bn := self, peer
		if selfID != "a" {
			a, b, an, bn = peerI, selfI, peer, self
		}
		seenLink, seenMgmt := time.Time{}, time.Time{}
		if in.HA != nil {
			seenLink, seenMgmt = in.HA.Peer.SeenLink, in.HA.Peer.SeenMgmt
		}
		st, tone := hbState(in, seenLink)
		out = append(out, IPInfoLink{Kind: "pair", Protocol: "WireGuard", FromHost: an, FromAddress: withPrefix(a.Link), ToHost: bn, ToAddress: withPrefix(b.Link),
			Detail: "Interface: ha0; UDP 51844 over the transit network; heartbeats on UDP 7843 inside it", State: st, Tone: tone,
			Purpose: "Pair link: the encrypted tunnel between the nodes. Carries heartbeats, MariaDB and MongoDB replication and the standby's file sync. Never announced.",
			Source:  srcHeartbeat})
		st, tone = hbState(in, seenMgmt)
		out = append(out, IPInfoLink{Kind: "heartbeat", Protocol: "Heartbeat", FromHost: an, FromAddress: a.Management, ToHost: bn, ToAddress: b.Management,
			Detail: "UDP 7843 between the management addresses", State: st, Tone: tone,
			Purpose: "Management heartbeat: a second path that does not share the transit network, so a transit failure is told from a dead peer.",
			Source:  srcHeartbeat})
	}
	// OSPF.
	if in.Routing != nil && in.Routing.OSPF != nil {
		area := map[string]network.OSPFInterface{}
		for _, i := range in.Routing.OSPF.Interfaces {
			if !i.Passive {
				area[i.Name] = i
			}
		}
		localTransit := ""
		if paired {
			localTransit = selfI.Transit
		}
		for _, n := range in.Routing.OSPF.Neighbors {
			if n.IPv6 {
				continue
			}
			li := area[n.Interface]
			to, why := "Other Router", "Another router on the transit network: a full adjacency forms only with the DR and the BDR."
			switch {
			case paired && n.Address == peerI.Transit:
				to = peer
				why = "The other node of the pair on the transit network. Two nodes that are neither DR nor BDR stay 2-Way with each other: that is normal."
			case in.HA != nil && n.RouterID == in.HA.Routing.Upstream, in.Node != nil && n.RouterID == in.Node.UpstreamRID:
				to = "Upstream Router"
				why = "The upstream router: learns the service /32s and the BGP loopback from this node, and gives it the routes to EasyIMS and the RAN."
			}
			addr := localTransit
			if addr == "" {
				addr, _ = routerAddr(in, n.Interface)
			}
			out = append(out, IPInfoLink{Kind: "ospf", Protocol: "OSPF", FromHost: self, FromAddress: addr, ToHost: to, ToAddress: n.Address,
				Detail: fmt.Sprintf("Area: %s; Interface: %s; Neighbor Role: %s; This Node: %s; Router ID: %s", orDash(li.Area), n.Interface, orDash(n.Role), orDash(li.State), n.RouterID),
				State:  n.State, Tone: ospfTone(n.State, n.Role), Purpose: why, Source: srcRouting})
		}
	}
	if paired && in.HA != nil {
		// The peer's own adjacency to the upstream router, from its heartbeats.
		up := in.HA.Peer.Upstream
		if up == "" {
			up = in.Node.UpstreamRID
		}
		st, tone := "Attached", "ok"
		if !in.HA.Peer.Attached {
			st, tone = "Not Attached", "bad"
		}
		if in.HA.Peer.Lost {
			st, tone = "Peer Silent", "idle"
		}
		out = append(out, IPInfoLink{Kind: "ospf", Protocol: "OSPF", FromHost: peer, FromAddress: peerI.Transit, ToHost: "Upstream Router", ToAddress: "Router ID: " + orDash(up),
			Detail: "Reported by the peer's heartbeats: attached means its OSPF database walk reaches the upstream router", State: st, Tone: tone,
			Purpose: "The other node's adjacency to the upstream router, as the peer reports it. Its own neighbor list is read on that node.", Source: srcHeartbeat})
	}
	// BGP.
	imsAddr := ""
	if in.IMS != nil && in.IMS.Link != nil {
		imsAddr = in.IMS.Link.BGPAddress
	}
	asn := uint32(0)
	if in.Routing != nil && in.Routing.BGP != nil {
		asn = in.Routing.BGP.ASN
	}
	announce := "UE pools only: tells EasyIMS where the phones' addresses are, so IMS reaches them without NAT. Only the active node announces them."
	if paired && in.IMS != nil && in.IMS.Linked && imsAddr != "" {
		for _, nv := range in.IMS.Nodes {
			ident := selfI
			name := self
			if nv.Node != selfID {
				ident, name = peerI, peer
			}
			l := IPInfoLink{Kind: "bgp", Protocol: "BGP", FromHost: name, FromAddress: withPrefix(ident.Loopback), ToHost: "EasyIMS", ToAddress: withPrefix(imsAddr),
				Purpose: announce, Source: srcRouting}
			bgpDetail(&l, in, asn, imsAddr)
			if nv.Session != nil {
				l.State, l.Tone = nv.Session.State, bgpTone(nv.Session.State)
				l.Announces = fmt.Sprintf("Sent: %d; Received: %d", nv.Session.Sent, nv.Session.Received)
			} else {
				l.State, l.Tone = "No Session", "idle"
				if nv.Detail != "" {
					l.Detail += "; " + nv.Detail
				}
			}
			if nv.Node != selfID {
				l.Source = srcHeartbeat
			}
			out = append(out, l)
		}
	}
	if in.Routing != nil && in.Routing.BGP != nil {
		for _, n := range in.Routing.BGP.Neighbors {
			if paired && n.Address == imsAddr {
				continue // already listed with both nodes
			}
			from := ""
			if paired {
				from = withPrefix(selfI.Loopback)
			}
			l := IPInfoLink{Kind: "bgp", Protocol: "BGP", FromHost: self, FromAddress: from, ToHost: orDefault(n.Description, "BGP Neighbor"), ToAddress: n.Address,
				State: n.State, Tone: bgpTone(n.State), Announces: fmt.Sprintf("Sent: %d; Received: %d", n.Sent, n.Accepted), Source: srcRouting,
				Purpose: "Another BGP neighbor of this node's routing plan."}
			if n.Address == imsAddr && imsAddr != "" || strings.Contains(strings.ToLower(n.Description), "easyims") {
				l.ToHost, l.Purpose = "EasyIMS", announce
			}
			bgpDetail(&l, in, in.Routing.BGP.ASN, n.Address)
			l.Detail = strings.Replace(l.Detail, "AS: 0", fmt.Sprintf("AS: %d to %d", in.Routing.BGP.ASN, n.RemoteAS), 1)
			out = append(out, l)
		}
	}
	// BFD.
	if in.Routing != nil {
		for _, b := range in.Routing.BFD {
			tone := "warn"
			switch b.Status {
			case "up":
				tone = "ok"
			case "down":
				tone = "bad"
			}
			out = append(out, IPInfoLink{Kind: "bfd", Protocol: "BFD", FromHost: self, FromAddress: b.Local, ToHost: "BFD Peer", ToAddress: b.Peer,
				Detail: fmt.Sprintf("%s; Timers: %d ms transmit, %d ms receive, multiplier %d", bfdScope(b), b.TxMs, b.RxMs, b.Multiplier),
				State:  strings.ToUpper(b.Status[:min(1, len(b.Status))]) + b.Status[min(1, len(b.Status)):], Tone: tone,
				Purpose: "Fast failure detection for a routing session: tears the session down within a fraction of a second when the path dies.", Source: srcRouting})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return kindRank(out[i].Kind) < kindRank(out[j].Kind) })
	return out
}

func bfdScope(b network.BFDPeer) string {
	if b.Multihop {
		return "Multihop"
	}
	return "Interface: " + orDash(b.Interface)
}

func kindRank(k string) int {
	return map[string]int{"pair": 0, "heartbeat": 1, "ospf": 2, "bgp": 3, "bfd": 4}[k]
}

// bgpDetail fills a BGP row's detail from the model's neighbor.
func bgpDetail(l *IPInfoLink, in ipInfoInput, asn uint32, addr string) {
	remote := uint32(0)
	extra := ""
	if in.Model.Routing != nil && in.Model.Routing.BGP != nil {
		if asn == 0 {
			asn = in.Model.Routing.BGP.ASN
		}
		for _, n := range in.Model.Routing.BGP.Neighbors {
			if n.Address == addr {
				remote = n.RemoteASN
				if n.Multihop > 0 {
					extra += fmt.Sprintf("; Multihop: %d", n.Multihop)
				}
				if n.BFD {
					extra += "; BFD: On"
				}
			}
		}
	}
	if remote == 0 && in.IMS != nil && in.IMS.Link != nil {
		remote = in.IMS.Link.BGPAS
	}
	l.Detail = fmt.Sprintf("AS: %d to %d%s", asn, remote, extra)
}

func routerAddr(in ipInfoInput, iface string) (string, bool) {
	for _, l := range in.Links {
		if l.Name != iface {
			continue
		}
		for _, a := range l.Addresses {
			if p, err := netip.ParsePrefix(a.CIDR); err == nil && p.Addr().Is4() {
				return p.Addr().String(), true
			}
		}
	}
	return "", false
}

func orDash(s string) string {
	if s == "" {
		return "None"
	}
	return s
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// registerIPInfo registers GET /network/addresses.
func (s *Server) registerIPInfo() {
	huma.Register(s.api, huma.Operation{OperationID: "getNetworkAddresses", Method: http.MethodGet, Path: "/network/addresses", Tags: []string{"network"},
		Summary: "Every IP address in use in the cluster and every routing link between its hosts",
		Description: "The IP Information tab: the addresses by host (management, transit, BGP loopback, pair link, NF metrics), the floating service addresses by function with the UE pools, " +
			"and the linked EasyIMS, each with what it is for; then the OSPF adjacencies, BGP sessions, the pair link and the management heartbeat. " +
			"The answering node's addresses are live; the other node's come from the pair's identity. Needs network.read."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body IPInfoBody }, error) {
			if _, err := require(ctx, auth.PermNetworkRead); err != nil {
				return nil, err
			}
			in := ipInfoInput{Now: time.Now()}
			if s.d.Network != nil {
				st, err := s.d.Network.State(ctx)
				if err != nil {
					return nil, netErr(err)
				}
				in.Links, in.Pools, in.Model = st.Links, st.CorePools, st.Model
				if rs, err := s.d.Network.CachedRoutingStatus(ctx, 1500*time.Millisecond); err == nil {
					in.Routing = rs
				}
			}
			if s.d.Core != nil {
				if p, err := s.d.Core.Plans(ctx); err == nil && p != nil {
					in.Site = p.Applied
				}
			}
			if s.d.Agent != nil {
				if n, err := s.d.Agent.HANode(ctx); err == nil {
					in.Node = n
				}
			}
			if s.d.HA.Paired() {
				if st, _, err := s.d.HA.Status(ctx); err == nil {
					in.HA = &st
				}
			}
			if s.d.Link != nil {
				b := s.imsBody(ctx)
				in.IMS = &b
			}
			return &struct{ Body IPInfoBody }{Body: ipInfoAssemble(in)}, nil
		})
}
