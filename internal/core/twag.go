package core

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// Trusted WLAN (Hotspot 2.0): the TWAG reaches the PGW over S2a (TS 23.402
// clause 16, TS 29.274). The core fork's SMF accepts S2a Create Session
// Requests next to the ePDG's S2b on the same GTP-C address (2123) and the
// UPF takes the TWAG's GTP-U on the same address (2152) as for S2b, so the
// TWAG needs no address of its own on the core: this file holds what the
// plan adds for it, kept apart from the IMS sub-document (an S2a access is
// not an EasyIMS matter, and EasyIMS owns site.ims while it is linked).
//
//   - twag.nodes are the TWAG nodes' own addresses (the node loopbacks):
//     each sends S2a GTP-C and GTP-U from its own address. The firewall's
//     "twag" set holds them.
//   - twag.s2a are the SMF's S2a peer options (smf.s2a, the same four keys as
//     smf.s2b, off by default).
//   - The Wi-Fi data network (APN/DNN "wifi", WifiDNN) is the TWAG's own UE
//     pool: NATed like internet unless set otherwise, never in OSPF and not
//     announced over BGP.

// WifiDNNName is the data network (APN) trusted Wi-Fi sessions use;
// DNNPurposeWifi marks it in the plan.
const (
	WifiDNNName    = "wifi"
	DNNPurposeWifi = "wifi"
)

// TWAG is Site.TWAG: the trusted WLAN access gateway's side of the plan.
type TWAG struct {
	Enabled bool `json:"enabled" doc:"Serve trusted Wi-Fi (Hotspot 2.0) through TWAG nodes over S2a: the firewall lets the nodes' addresses reach the SMF's GTP-C and the UPF's GTP-U, and the Wi-Fi data network is checked. Off: nothing below applies; S2a sessions the SMF would accept are still unreachable because the firewall does not open the ports"`
	// Nodes are the TWAG nodes' S2a source addresses.
	Nodes []string `json:"nodes,omitempty" required:"false" nullable:"true" maxItems:"8" doc:"The TWAG nodes' own IPv4 addresses (one per node, the node loopbacks): each sends S2a GTP-C and GTP-U from its own address. The firewall's TWAG set holds them. They reach the SMF and UPF on the same addresses the ePDG uses for S2b" example:"[\"192.0.2.61\",\"192.0.2.62\"]"`
	// S2a are the SMF's S2a peer options (all off: no s2a key in smf.yaml).
	S2a *TWAGS2a `json:"s2a,omitempty" required:"false" doc:"Advanced. The SMF's S2a peer handling for the TWAG nodes, all off by default. Omitted or all off: smf.yaml has no s2a section and the SMF behaves as before"`
}

// TWAGS2a is TWAG.S2a: smf.s2a of the core build (guide "S2a (Trusted WLAN,
// TWAN)"), the same four keys as smf.s2b applied to S2a sessions only.
type TWAGS2a struct {
	ReplaceCrossPeer   bool `json:"replace_cross_peer" doc:"Release the old session of a phone that attaches through another TWAG node only after the new session's Gx CCR-I succeeded. Off: the old context is dropped at once"`
	PeerRestartCleanup bool `json:"peer_restart_cleanup" doc:"Release a TWAG's sessions locally when its GTP-C Restart Counter changes (TS 23.007 17.1A.1). Needs the GTP-C restart counter, which is on"`
	PathFailureHold    int  `json:"path_failure_hold" minimum:"0" maximum:"3600" doc:"Seconds an unreachable TWAG may stay silent before its sessions are released locally; the SMF sends GTP-C Echo Requests to every TWAG with sessions. 0: no Echo Requests"`
	EchoInterval       int  `json:"echo_interval" minimum:"0" maximum:"3600" doc:"Seconds between Echo Requests while path_failure_hold is on; 0 = the default, 60. Below 60 the SMF logs a warning (TS 23.007 20.1)"`
}

// On reports whether any S2a option is enabled (echo_interval alone is not).
func (o *TWAGS2a) On() bool {
	return o != nil && (o.ReplaceCrossPeer || o.PeerRestartCleanup || o.PathFailureHold > 0)
}

// normalizeTWAG trims the TWAG section; an all-off s2a and an empty node
// list are dropped, so a plan without Wi-Fi renders and compares unchanged.
func normalizeTWAG(t *TWAG) {
	t.Nodes = trimAll(t.Nodes)
	if len(t.Nodes) == 0 {
		t.Nodes = nil
	}
	if t.S2a != nil && *t.S2a == (TWAGS2a{}) {
		t.S2a = nil
	}
}

// TWAGOn reports whether the plan serves trusted Wi-Fi.
func TWAGOn(s Site) bool { return s.TWAG.Enabled }

// TWAGSources are the addresses the TWAG nodes send S2a GTP-C and GTP-U
// from (twag.nodes, deduplicated). Empty while the section is off.
func TWAGSources(s Site) []string {
	if !TWAGOn(s) {
		return nil
	}
	var out []string
	for _, v := range s.TWAG.Nodes {
		if a, ok := parseV4(v); ok && !slices.Contains(out, a.String()) {
			out = append(out, a.String())
		}
	}
	return out
}

// TWAGOpens reports whether the firewall lets the TWAG nodes reach a
// listener: the SMF's GTP-C and the UPF's GTP-U (S2a), nothing else.
func TWAGOpens(s Site, nf, role string) bool {
	return TWAGOn(s) && (nf == "smf" && role == "gtpc" || nf == "upf" && role == "gtpu")
}

// TWAGNeed is one thing the TWAG nodes must reach.
type TWAGNeed struct {
	Interface string `json:"interface" doc:"The interface: S2a (GTP-C) or S2a-U (GTP-U)"`
	NF        string `json:"nf" doc:"The core function that listens"`
	Proto     string `json:"proto" doc:"udp"`
	Port      int    `json:"port" doc:"The UDP port: 2123 (GTP-C) or 2152 (GTP-U)"`
	Address   string `json:"address" doc:"Where it listens; empty when it is host-local (the older L2 plan: it cannot be reached)"`
	Reachable bool   `json:"reachable" doc:"The address is reachable from another host"`
}

// TWAGNeeds lists what the TWAG nodes must reach: the SMF's GTP-C and the
// UPF's GTP-U, the same addresses the ePDG uses for S2b. Empty while the
// section is off.
func TWAGNeeds(s Site) []TWAGNeed {
	s = s.Clone()
	Normalize(&s)
	if !TWAGOn(s) {
		return nil
	}
	m := newAddrMap(s)
	var out []TWAGNeed
	for _, n := range []struct{ iface, nf, role string }{{"S2a (GTP-C)", "smf", "gtpc"}, {"S2a-U (GTP-U)", "upf", "gtpu"}} {
		a, _ := m.addr(n.nf, n.role)
		ip, err := netip.ParseAddr(a)
		ok := err == nil && !ip.IsLoopback()
		if !ok {
			a = ""
		}
		out = append(out, TWAGNeed{Interface: n.iface, NF: n.nf, Proto: "udp", Port: rolePorts[n.role], Address: a, Reachable: ok})
	}
	return out
}

// WifiDNNOf returns the plan's Wi-Fi data network (by purpose, else by the
// name "wifi") and whether the site has one.
func WifiDNNOf(s Site) (DNN, bool) {
	for _, d := range s.DNNs {
		if d.Purpose == DNNPurposeWifi {
			return d, true
		}
	}
	for _, d := range s.DNNs {
		if strings.EqualFold(d.Name, WifiDNNName) {
			return d, true
		}
	}
	return DNN{}, false
}

// wifiPoolCandidates are the /24 pools proposed for a new Wi-Fi DNN, in
// order: 10.64.0.0/24, 10.64.1.0/24, ...
var wifiPoolCandidates = func() []netip.Prefix {
	var out []netip.Prefix
	for i := 0; i < 256; i++ {
		out = append(out, netip.PrefixFrom(netip.AddrFrom4([4]byte{10, 64, byte(i), 0}), 24))
	}
	return out
}()

// WifiDNN is a DNN to add for trusted Wi-Fi: the first free /24 from
// 10.64.0.0/24 on. The pool's first host (.1) is the DNN's gateway: the
// TWAG's virtual gateway on the access points' VLAN, which the SMF never
// hands out (the first UE gets .2). NATed like the first DNN (internet),
// never announced over BGP and never in OSPF; DNS and MTU from the first
// DNN.
func WifiDNN(s Site) DNN {
	d := DNN{Name: WifiDNNName, DNS: slices.Clone(DefaultDNS), MTU: DefaultMTU, NAT: true, Announce: false, Purpose: DNNPurposeWifi}
	if len(s.DNNs) > 0 {
		d.DNS = slices.Clone(s.DNNs[0].DNS)
		d.MTU = s.DNNs[0].MTU
		d.NAT = s.DNNs[0].NAT
	}
	for _, c := range wifiPoolCandidates {
		free := true
		for _, x := range s.DNNs {
			if p, ok := parseV4Prefix(x.Subnet); ok && p.Overlaps(c) {
				free = false
			}
		}
		if free {
			d.Subnet, d.Gateway = c.String(), firstHost(c).String()
			break
		}
	}
	return d
}

// validateTWAG checks the TWAG section: usable node addresses, no
// duplicates or reuse of an address the plan already uses, the Wi-Fi data
// network while the section is on, and the S2a options.
func validateTWAG(p *problems, s Site) {
	t := s.TWAG
	if o := t.S2a; o != nil {
		for _, c := range []struct {
			k string
			v int
		}{{"path_failure_hold", o.PathFailureHold}, {"echo_interval", o.EchoInterval}} {
			if c.v < 0 || c.v > 3600 {
				p.err("twag.s2a."+c.k, "Whole seconds from 0 to 3600.")
			}
		}
		if o.EchoInterval > 0 && o.EchoInterval < 60 {
			p.warn("twag.s2a.echo_interval", "Below 60 seconds the SMF logs a warning (TS 23.007 20.1 asks for at least 60).")
		}
		if o.On() && !has4G(s.CoreType) {
			p.warn("twag.s2a", "S2a is a 4G (EPC) interface: a 5G-only core has no PGW for the TWAG.")
		}
	}
	if !t.Enabled {
		return
	}
	if !has4G(s.CoreType) {
		p.warn("twag.enabled", "The TWAG reaches the PGW over S2a, an EPC interface: a 5G-only core has no S2a sessions.")
	}
	if len(t.Nodes) == 0 {
		p.warn("twag.nodes", "No TWAG node address is set: the firewall opens GTP-C and GTP-U to nobody, so no TWAG can attach. Add the nodes' loopbacks.")
	}
	used := map[string]string{}
	claim := func(v, who string) {
		if a, ok := parseV4(v); ok {
			if _, dup := used[a.String()]; !dup {
				used[a.String()] = who
			}
		}
	}
	for _, a := range EPDGSources(s) {
		claim(a, "an ePDG address")
	}
	for _, a := range AAAPeersOf(s) {
		claim(a.Address, "an AAA server")
	}
	for _, l := range Listeners(s) {
		claim(l.Address, "the "+strings.ToUpper(l.NF))
	}
	seen := map[string]bool{}
	for k, v := range t.Nodes {
		ff := fmt.Sprintf("twag.nodes[%d]", k)
		a, ok := parseV4(v)
		switch {
		case !ok:
			p.err(ff, "%q is not an IPv4 address.", v)
			continue
		case badHost(a) != "":
			p.err(ff, "%s %s.", a, badHost(a))
			continue
		case seen[a.String()]:
			p.err(ff, "%s is listed twice.", a)
		case used[a.String()] != "":
			p.err(ff, "%s is already used by %s.", a, used[a.String()])
		}
		seen[a.String()] = true
	}
	d, ok := WifiDNNOf(s)
	switch {
	case !ok:
		p.err("dnns", "The Wi-Fi data network %q is missing: add it (the TWAG page proposes a pool), or turn the TWAG off.", WifiDNNName)
	default:
		if d.Announce {
			p.warn("dnns", "The Wi-Fi data network %q is marked for BGP: Wi-Fi phones do not need to be reached from EasyIMS (VoWiFi runs through the ePDG). Turn Announce off.", d.Name)
		}
		if pre, ok := parseV4Prefix(d.Subnet); ok && pre.Bits() > 29 {
			p.err("dnns", "The Wi-Fi pool %s is too small: the gateway (.1) takes one address and the first phone gets .2.", d.Subnet)
		}
	}
}
