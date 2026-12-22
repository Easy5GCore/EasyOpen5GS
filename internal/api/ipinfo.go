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
	Kind        string `json:"kind" enum:"pair,heartbeat,ospf,bgp"`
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
	// Peer is the other node's own live report; PeerErr says why there is
	// none (the pair's identity is then all there is to show of it).
	Peer    *HANodeReport
	PeerErr string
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

// hostNetwork builds one node's own addresses: live from its interfaces when
// links are known (this node's, or the peer's own report), else from the
// pair's identity.
func hostNetwork(in ipInfoInput, ident agentapi.HAIdentity, links []agentapi.NetLink, live bool, transit, note string) IPInfoSection {
	sec := IPInfoSection{Title: "Host Addresses", Note: note}
	src := srcIdentity
	if live {
		src = srcLive
	}
	add := func(addr, iface, purpose string) {
		if addr == "" {
			return
		}
		a := addr
		if live {
			var found string
			a, found = cidrOn(links, addr)
			if iface == "" {
				iface = found
			}
		}
		sec.Rows = append(sec.Rows, IPInfoRow{Address: a, Interface: iface, Purpose: purpose, Source: src})
	}
	mgmtIface := ""
	if live {
		_, mgmtIface = cidrOn(links, ident.Management)
	} else {
		mgmtIface = "Not Reported"
	}
	add(ident.Management, mgmtIface, "Management: this node's own web UI and API, and the second heartbeat path of the pair")
	add(ident.Transit, transit, "L3 Transit: OSPF adjacency to the upstream router; also this node's OSPF router ID, and the path the pair link's WireGuard packets take")
	add(withPrefix(ident.Loopback), "dummy-bgp", "BGP loopback (the node's /32): source of its eBGP session to EasyIMS; announced into OSPF")
	add(withPrefix(ident.Link), "ha0", "Pair link (WireGuard ha0): heartbeats, database replication and file sync between the nodes; never announced")
	if live {
		covered := map[string]bool{"lo": true, "dummy-bgp": true, "ha0": true, mgmtIface: true, transit: true}
		for _, l := range links {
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
		for _, l := range links {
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
			links, live, transit, note := in.Links, true, in.Node.TransitInterface, ""
			if !isSelf {
				switch {
				case in.Peer != nil:
					links = in.Peer.Links
					if in.Peer.Host != nil && in.Peer.Host.TransitInterface != "" {
						transit = in.Peer.Host.TransitInterface
					}
					note = "Read live from " + nodeLetter(id) + "'s own report"
				default:
					links, live = nil, false
					note = nodeLetter(id) + " Not Reachable: " + orDefault(in.PeerErr, "no answer") + "; Showing the Pair Identity"
					g.Note = note
				}
			}
			g.Sections = []IPInfoSection{hostNetwork(in, ident, links, live, transit, note), metricsSection(in)}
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
	out.Groups = append(out.Groups, imsGroups(in)...)
	out.Links = ipInfoLinks(in, paired)
	if paired {
		if in.Peer != nil {
			out.Notes = append(out.Notes, "Both nodes are read live: each node reports its own interfaces and routing.")
		} else {
			out.Notes = append(out.Notes, nodeLetter(in.Node.Peer.ID)+" Not Reachable: "+orDefault(in.PeerErr, "no answer")+"; Showing the Pair Identity for it.")
		}
		out.Notes = append(out.Notes, "Metrics endpoints are the same on both hosts: each node binds its own.")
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

// imsGroups is the linked EasyIMS: one group, or one per EasyIMS node when
// EasyIMS is itself a pair.
func imsGroups(in ipInfoInput) []IPInfoGroup {
	if in.IMS != nil && in.IMS.Link != nil && in.IMS.Link.Pair != nil {
		return imsPairGroups(in.IMS.Link)
	}
	if g, ok := imsGroup(in); ok {
		return []IPInfoGroup{g}
	}
	return nil
}

// imsRoleEnum maps an EasyIMS node's role onto the group's role words.
func imsRoleEnum(r string) string {
	if r == "active" || r == "standby" {
		return r
	}
	return "unknown"
}

// imsPairGroups are the two EasyIMS nodes of a linked EasyIMS pair, as the
// EasyIMS node calling the link reported them in its heartbeat.
func imsPairGroups(l *HAIMSLink) []IPInfoGroup {
	var out []IPInfoGroup
	for _, n := range l.Pair.Nodes {
		name := "EasyIMS " + strings.ToUpper(n.ID)
		g := IPInfoGroup{Kind: "ims", Title: name, Hostname: n.Hostname, Role: imsRoleEnum(n.Role),
			Note: "Reported by EasyIMS in its heartbeat: it holds no interface here, these are the other end of the core's sessions"}
		sec := IPInfoSection{Title: name + " Addresses"}
		if n.BGPAddress != "" {
			p := name + "'s own BGP loopback"
			if l.BGPAS != 0 {
				p += fmt.Sprintf(" (AS %d)", l.BGPAS)
			}
			p += ": both core nodes peer with it, so it holds the UE pool routes whichever EasyIMS node is active"
			sec.Rows = append(sec.Rows, IPInfoRow{Address: withPrefix(n.BGPAddress), Purpose: p, Source: srcLink})
		}
		if n.Management != "" {
			p := name + "'s management address"
			if l.Pair.Node == n.ID {
				p += ": it calls the core's link API from here (heartbeats, manifest, subscribers)"
			} else {
				p += ": it calls the core's link API from here once it is the active EasyIMS node"
			}
			sec.Rows = append(sec.Rows, IPInfoRow{Address: n.Management, Purpose: p, Source: srcLink})
		}
		g.Sections = []IPInfoSection{sec}
		out = append(out, g)
	}
	return out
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

// ipNode is one node as the links table sees it.
type ipNode struct {
	ID      string
	Name    string
	Ident   agentapi.HAIdentity
	Links   []agentapi.NetLink
	Routing *network.RoutingStatus
	Role    string
	Live    bool
	Transit string
}

func (n ipNode) iface(ip string) string {
	if !n.Live {
		return ""
	}
	_, i := cidrOn(n.Links, ip)
	return i
}

func (n ipNode) addr(ip string) string {
	if !n.Live {
		return ip
	}
	c, _ := cidrOn(n.Links, ip)
	return c
}

// announcedPools lists the UE pool prefixes announced over BGP.
func announcedPools(in ipInfoInput) []string {
	var out []string
	for _, p := range in.Pools {
		if p.Announced {
			out = append(out, p.Subnet)
		}
	}
	if len(out) == 0 && in.Site != nil {
		out = core.AnnouncedPools(*in.Site)
	}
	return out
}

// floatingCount counts the service /32s that move with the active node.
func floatingCount(in ipInfoInput) int {
	if in.HA != nil && len(in.HA.Routing.Floating) > 0 {
		return len(in.HA.Routing.Floating)
	}
	n := 0
	for _, l := range in.Links {
		if core.IsCoreDummy(l.Name) {
			n++
		}
	}
	return n
}

func pluralS(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// ipInfoLinks builds the links between the cluster's hosts: the pair link,
// the management heartbeat, each node's OSPF adjacency to the upstream router
// and its BGP session to EasyIMS. Other routers on the LAN are never listed.
func ipInfoLinks(in ipInfoInput, paired bool) []IPInfoLink {
	out := []IPInfoLink{}
	var nodes []ipNode
	upstream := ""
	if in.HA != nil {
		upstream = in.HA.Routing.Upstream
	}
	if in.Node != nil && in.Node.UpstreamRID != "" {
		upstream = in.Node.UpstreamRID
	}
	if paired {
		self := in.Node.Self.ID
		me := ipNode{ID: self, Name: nodeLetter(self), Ident: in.Node.Self, Links: in.Links, Routing: in.Routing, Role: roleOf(in.HA, self, self), Live: true, Transit: in.Node.TransitInterface}
		pe := ipNode{ID: in.Node.Peer.ID, Name: nodeLetter(in.Node.Peer.ID), Ident: in.Node.Peer, Role: roleOf(in.HA, in.Node.Peer.ID, self), Transit: in.Node.TransitInterface}
		if in.Peer != nil {
			pe.Links, pe.Routing, pe.Live = in.Peer.Links, in.Peer.Routing, true
			if in.Peer.Host != nil && in.Peer.Host.TransitInterface != "" {
				pe.Transit = in.Peer.Host.TransitInterface
			}
		}
		nodes = []ipNode{me, pe}
		slices.SortStableFunc(nodes, func(x, y ipNode) int { return strings.Compare(x.ID, y.ID) })
		a, b := nodes[0], nodes[1]
		seenLink, seenMgmt := time.Time{}, time.Time{}
		if in.HA != nil {
			seenLink, seenMgmt = in.HA.Peer.SeenLink, in.HA.Peer.SeenMgmt
		}
		st, tone := hbState(in, seenLink)
		out = append(out, IPInfoLink{Kind: "pair", Protocol: "WireGuard", FromHost: a.Name, FromAddress: a.addr(withPrefix(a.Ident.Link)), ToHost: b.Name, ToAddress: b.addr(withPrefix(b.Ident.Link)),
			Detail: "Pair Link on ha0 at both ends; WireGuard on UDP 51844 over the transit " + orDefault(a.Transit, "network") + "; heartbeats on UDP 7843 inside it", State: st, Tone: tone,
			Purpose: "Heartbeat path 1, MariaDB and MongoDB replication, and file sync to the standby; encrypted over the transit.", Source: srcHeartbeat})
		st, tone = hbState(in, seenMgmt)
		out = append(out, IPInfoLink{Kind: "heartbeat", Protocol: "Heartbeat", FromHost: a.Name, FromAddress: a.addr(a.Ident.Management), ToHost: b.Name, ToAddress: b.addr(b.Ident.Management),
			Detail: fmt.Sprintf("Management interfaces (%s and %s); UDP 7843", orDefault(a.iface(a.Ident.Management), "Management"), orDefault(b.iface(b.Ident.Management), "Management")), State: st, Tone: tone,
			Purpose: "Heartbeat path 2: it does not share the transit, so a transit failure is told apart from a dead peer.", Source: srcHeartbeat})
	} else {
		name := "This Node"
		nodes = []ipNode{{Name: name, Links: in.Links, Routing: in.Routing, Role: "single", Live: true}}
		if in.Node != nil {
			nodes[0].Transit = in.Node.TransitInterface
		}
	}
	svc := floatingCount(in)
	pools := announcedPools(in)
	poolText := strings.Join(pools, ", ")
	if poolText == "" {
		poolText = "no UE pools"
	}
	imsAddr := ""
	// imsNode names the EasyIMS node a BGP address belongs to, with its role, when EasyIMS is a pair.
	imsNode := map[string]HAIMSPairNode{}
	if in.IMS != nil && in.IMS.Link != nil {
		imsAddr = in.IMS.Link.BGPAddress
		if p := in.IMS.Link.Pair; p != nil {
			for _, pn := range p.Nodes {
				if pn.BGPAddress != "" {
					imsNode[pn.BGPAddress] = pn
				}
			}
		}
	}
	imsPurpose := func(coreRole string, pn *HAIMSPairNode) (to, purpose string) {
		to = "EasyIMS"
		who := "EasyIMS"
		if pn != nil {
			to = "EasyIMS " + strings.ToUpper(pn.ID)
			who = to
			if pn.Role == "active" || pn.Role == "standby" {
				who += " (" + pn.Role + ")"
			}
		}
		switch {
		case coreRole == "standby":
			purpose = "Standby: session kept up, advertising nothing until failover; then the UE pools (" + poolText + ")."
		case pn != nil && pn.Role == "standby":
			purpose = "Advertises the UE pools (" + poolText + ") to " + who + " so it already holds them when it takes over the IMS."
		default:
			purpose = "Advertises the UE pools (" + poolText + ") so " + who + " reaches the phones without NAT."
		}
		return to, purpose
	}
	peerAddrs := map[string]bool{}
	for _, n := range nodes {
		peerAddrs[n.Ident.Transit] = true
	}
	for _, n := range nodes {
		loop := n.Ident.Loopback
		from := n.addr(n.Ident.Transit)
		bgpFrom := n.addr(withPrefix(loop))
		if !paired {
			from, bgpFrom = "", ""
		}
		// OSPF to the upstream router.
		var ups []network.OSPFNeighbor
		var ifaces []network.OSPFInterface
		if n.Routing != nil && n.Routing.OSPF != nil {
			ifaces = n.Routing.OSPF.Interfaces
			for _, o := range n.Routing.OSPF.Neighbors {
				if o.IPv6 || peerAddrs[o.Address] && paired {
					continue
				}
				if (upstream != "" && o.RouterID == upstream) || (upstream == "" && o.State == "Full") {
					ups = append(ups, o)
				}
			}
		}
		purpose := ""
		switch n.Role {
		case "active":
			purpose = fmt.Sprintf("Active: advertises its %s, its node /32 and BGP loopback (%s), and learns the routes to EasyIMS and the RAN.", pluralS(svc, "service /32", "service /32s"), withPrefix(loop))
		case "standby":
			purpose = fmt.Sprintf("Standby: advertises only its node /32 and BGP loopback (%s); takes over the %s on failover.", withPrefix(loop), pluralS(svc, "service /32", "service /32s"))
		default:
			purpose = "Advertises this host's service /32s and learns the routes to EasyIMS and the RAN."
		}
		area := func(iface string) string {
			for _, i := range ifaces {
				if i.Name == iface {
					return i.Area
				}
			}
			return ""
		}
		for _, o := range ups {
			out = append(out, IPInfoLink{Kind: "ospf", Protocol: "OSPF", FromHost: n.Name, FromAddress: orDefault(from, n.addrOn(o.Interface)), ToHost: "Upstream Router", ToAddress: o.Address,
				Detail: fmt.Sprintf("Interface: %s; Area: %s; Neighbor Role: %s", o.Interface, orDash(area(o.Interface)), orDash(o.Role)),
				State:  o.State, Tone: ospfTone(o.State, o.Role), Purpose: purpose, Source: srcRouting})
		}
		if len(ups) == 0 {
			l := IPInfoLink{Kind: "ospf", Protocol: "OSPF", FromHost: n.Name, FromAddress: from, ToHost: "Upstream Router", ToAddress: orDefault("Router ID: "+upstream, "Not Known"),
				Detail: "Interface: " + orDash(n.Transit), State: "No Adjacency", Tone: "bad", Purpose: purpose, Source: srcRouting}
			if !n.Live && in.HA != nil {
				l.Source, l.Detail = srcHeartbeat, "Not Reachable: reported by its heartbeats only"
				l.State, l.Tone = "Attached", "ok"
				if !in.HA.Peer.Attached {
					l.State, l.Tone = "Not Attached", "bad"
				}
			} else if n.Routing == nil || n.Routing.OSPF == nil {
				l.State, l.Tone = "Not Running", "bad"
			}
			out = append(out, l)
		}
		// BGP to EasyIMS and any other configured BGP peer.
		if n.Routing != nil && n.Routing.BGP != nil {
			for _, b := range n.Routing.BGP.Neighbors {
				to := orDefault(b.Description, "BGP Neighbor")
				pn, inPair := imsNode[b.Address]
				isIMS := inPair || (imsAddr != "" && b.Address == imsAddr) || strings.Contains(strings.ToLower(b.Description), "easyims")
				l := IPInfoLink{Kind: "bgp", Protocol: "BGP", FromHost: n.Name, FromAddress: bgpFrom, ToHost: to, ToAddress: withPrefix(b.Address),
					State: b.State, Tone: bgpTone(b.State), Source: srcRouting,
					Announces: pluralS(b.Sent, "prefix", "prefixes") + " sent, " + pluralS(b.Received, "prefix", "prefixes") + " received"}
				if isIMS {
					var pp *HAIMSPairNode
					if inPair {
						pp = &pn
					}
					l.ToHost, l.Purpose = imsPurpose(n.Role, pp)
				} else {
					l.Purpose = "Configured BGP neighbor of this node's routing plan."
				}
				asn := uint32(0)
				if in.Routing != nil && in.Routing.BGP != nil {
					asn = in.Routing.BGP.ASN
				}
				l.Detail = bgpDetail(in, asn, b, n.Routing.BFD)
				out = append(out, l)
			}
		} else if !n.Live && in.IMS != nil {
			for _, nv := range in.IMS.Nodes {
				if nv.Node != n.ID {
					continue
				}
				type sess struct {
					addr string
					pn   *HAIMSPairNode
					s    *HAIMSSession
				}
				var ss []sess
				if len(nv.Peers) > 0 {
					for _, p := range nv.Peers {
						pn := imsNode[p.Address]
						ss = append(ss, sess{p.Address, &pn, p.Session})
					}
				} else {
					ss = append(ss, sess{imsAddr, nil, nv.Session})
				}
				for _, x := range ss {
					if x.s == nil {
						continue
					}
					to, purpose := imsPurpose(n.Role, x.pn)
					out = append(out, IPInfoLink{Kind: "bgp", Protocol: "BGP", FromHost: n.Name, FromAddress: bgpFrom, ToHost: to, ToAddress: withPrefix(x.addr),
						Detail: "Not Reachable: reported through the HA report", State: x.s.State, Tone: bgpTone(x.s.State), Purpose: purpose,
						Announces: pluralS(x.s.Sent, "prefix", "prefixes") + " sent", Source: srcHeartbeat})
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return kindRank(out[i].Kind) < kindRank(out[j].Kind) })
	return out
}

// addrOn is the node's IPv4 address on an interface.
func (n ipNode) addrOn(iface string) string {
	for _, l := range n.Links {
		if l.Name != iface {
			continue
		}
		for _, a := range l.Addresses {
			if p, err := netip.ParsePrefix(a.CIDR); err == nil && p.Addr().Is4() {
				return a.CIDR
			}
		}
	}
	return ""
}

func kindRank(k string) int {
	return map[string]int{"pair": 0, "heartbeat": 1, "ospf": 2, "bgp": 3}[k]
}

// bgpDetail is a session's AS numbers, multihop, and its BFD state.
func bgpDetail(in ipInfoInput, asn uint32, n network.BGPNeighbor, bfd []network.BFDPeer) string {
	if asn == 0 && in.Model.Routing != nil && in.Model.Routing.BGP != nil {
		asn = in.Model.Routing.BGP.ASN
	}
	extra := ""
	if in.Model.Routing != nil && in.Model.Routing.BGP != nil {
		for _, m := range in.Model.Routing.BGP.Neighbors {
			if m.Address == n.Address && m.Multihop > 0 {
				extra += fmt.Sprintf("; Multihop: %d", m.Multihop)
			}
		}
	}
	for _, b := range bfd {
		if b.Peer == n.Address {
			extra += "; BFD: " + strings.ToUpper(b.Status[:1]) + b.Status[1:]
		}
	}
	if extra == "" && n.BFD != "" {
		extra = "; BFD: " + n.BFD
	}
	return fmt.Sprintf("AS: %d to %d%s", asn, n.RemoteAS, extra)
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
			"Both nodes are read live (the other node through its signed node report); only when it cannot be reached are its addresses shown from the pair's identity. Needs network.read."},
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
			if in.Node != nil && in.Node.Paired && s.d.Endpoints != nil {
				if r, err := s.d.Endpoints.PeerNodeReport(ctx); err != nil {
					in.PeerErr = err.Error()
				} else if r.Error != "" && len(r.Links) == 0 {
					in.PeerErr = r.Error
				} else {
					in.Peer = &r
				}
			}
			if s.d.Link != nil {
				b := s.imsBody(ctx)
				in.IMS = &b
			}
			return &struct{ Body IPInfoBody }{Body: ipInfoAssemble(in)}, nil
		})
}
