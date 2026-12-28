package core

import (
	"net/netip"
	"slices"
	"strings"
)

// L2 with an address per network function (network.l2.per_nf): the L3
// addressing (one address per NF, BIND's own) as plain host addresses of one
// subnet on one interface. Everything that depends on "every function has a
// reachable address of its own" holds for it as for L3.

// PerNFL2 is the L2 per-NF plan of s, nil in L3 and in the older L2 plan.
func PerNFL2(s Site) *L2PerNF {
	if s.Network.Mode != ModeL2 || s.Network.L2 == nil {
		return nil
	}
	return s.Network.L2.PerNF
}

// OwnAddresses reports whether every NF has an address of its own that other
// hosts can reach: L3, or L2 with per-NF addresses.
func OwnAddresses(s Site) bool {
	return (s.Network.Mode == ModeL3 && s.Network.L3 != nil) || PerNFL2(s) != nil
}

// nfAddressPlan is the plan's address per NF and BIND's own address ("" for
// the older L2 plan, where the NFs are host-local).
func nfAddressPlan(s Site) (map[string]string, string) {
	switch {
	case s.Network.Mode == ModeL3 && s.Network.L3 != nil:
		return s.Network.L3.NFAddresses, s.Network.L3.DNSAddress
	case PerNFL2(s) != nil:
		return PerNFL2(s).NFAddresses, PerNFL2(s).DNSAddress
	}
	return nil, ""
}

// perNFExtra are the addresses the host gets in the per-NF plan: every NF's
// and BIND's, each with the subnet's prefix length, on the plan's interface.
func perNFExtra(s Site) []Binding {
	pn := PerNFL2(s)
	if pn == nil {
		return nil
	}
	p, ok := parseV4Prefix(pn.Subnet)
	if !ok {
		return nil
	}
	var out []Binding
	add := func(a string) {
		if ip, ok := parseV4(a); ok {
			b := Binding{Interface: pn.Interface, Address: netip.PrefixFrom(ip, p.Bits()).String()}
			if !slices.Contains(out, b) {
				out = append(out, b)
			}
		}
	}
	for _, nf := range EnabledNFs(s.CoreType) {
		add(pn.NFAddresses[nf])
	}
	add(pn.DNSAddress)
	add(pn.NTPAddress)
	return out
}

// ntpAddressPlan is the plan's NTP service address as set ("" when none).
func ntpAddressPlan(s Site) string {
	switch {
	case s.Network.Mode == ModeL3 && s.Network.L3 != nil:
		return strings.TrimSpace(s.Network.L3.NTPAddress)
	case PerNFL2(s) != nil:
		return strings.TrimSpace(PerNFL2(s).NTPAddress)
	}
	return ""
}

// EPDGOn reports whether the plan has an ePDG: the EasyIMS settings are on
// and name its address or an AAA server.
func EPDGOn(s Site) bool {
	return imsOn(s) && (s.IMS.EPDG != "" || len(s.IMS.EPDGNodes) > 0 || len(AAAPeersOf(s)) > 0)
}

// EPDGSources are the addresses the ePDG sends S2b GTP-C and GTP-U from:
// ims.epdg and ims.epdg_nodes, deduplicated, in that order.
func EPDGSources(s Site) []string {
	if !EPDGOn(s) {
		return nil
	}
	var out []string
	for _, v := range append([]string{s.IMS.EPDG}, s.IMS.EPDGNodes...) {
		if a, ok := parseV4(v); ok && !slices.Contains(out, a.String()) {
			out = append(out, a.String())
		}
	}
	return out
}

// EPDGSWuAddresses are the addresses the ePDG name answers with: ims.epdg
// then ims.epdg_swu, deduplicated. Empty while the EasyIMS settings are
// off or no address is set.
func EPDGSWuAddresses(s Site) []string {
	if !imsOn(s) {
		return nil
	}
	var out []string
	for _, v := range append([]string{s.IMS.EPDG}, s.IMS.EPDGSWu...) {
		if a, ok := parseV4(v); ok && !slices.Contains(out, a.String()) {
			out = append(out, a.String())
		}
	}
	return out
}

// AAASources are the ePDG's AAA servers' addresses (SWx and S6b Diameter).
func AAASources(s Site) []string {
	if !aaaPeer(s) {
		return nil
	}
	var out []string
	for _, a := range AAAPeersOf(s) {
		if ip, ok := parseV4(a.Address); ok && !slices.Contains(out, ip.String()) {
			out = append(out, ip.String())
		}
	}
	return out
}

// EPDGOpens classifies a listener by who the firewall lets reach it for the
// ePDG (VoWiFi): "epdg" (the ePDG's address) for the SMF's GTP-C and the
// UPF's GTP-U (S2b), "aaa" (its AAA servers) for the HSS's and SMF's
// Diameter (SWx, S6b), "" for every other socket.
func EPDGOpens(s Site, nf, role string) string {
	if !EPDGOn(s) {
		return ""
	}
	switch {
	case nf == "smf" && role == "gtpc", nf == "upf" && role == "gtpu":
		return "epdg"
	case (nf == "hss" || nf == "smf") && role == "diameter" && aaaPeer(s):
		return "aaa"
	}
	return ""
}

// EPDGNeed is one thing the external ePDG (or its AAA) must reach.
type EPDGNeed struct {
	Interface string `json:"interface" doc:"The VoWiFi interface: S2b (GTP-C), S2b-U (GTP-U), SWx or S6b (Diameter), DNS"`
	NF        string `json:"nf" doc:"The core function that listens"`
	Proto     string `json:"proto" doc:"udp, tcp or sctp"`
	Port      int    `json:"port"`
	Address   string `json:"address" doc:"Where it listens; empty when it is host-local (the older L2 plan: it cannot be reached)"`
	From      string `json:"from" doc:"Who the firewall lets reach it: the ePDG, its AAA servers, or any"`
	Reachable bool   `json:"reachable" doc:"The address is reachable from another host"`
}

// EPDGNeeds lists what the ePDG and its AAA must reach: the SMF's GTP-C and
// the UPF's GTP-U (S2b), the HSS's Diameter (SWx), the SMF's Diameter (S6b)
// and BIND (DNS). Empty without an ePDG.
func EPDGNeeds(s Site) []EPDGNeed {
	s = s.Clone()
	Normalize(&s)
	if !EPDGOn(s) {
		return nil
	}
	m := newAddrMap(s)
	reach := func(nf, role string) (string, bool) {
		a, _ := m.addr(nf, role)
		ip, err := netip.ParseAddr(a)
		return a, err == nil && !ip.IsLoopback()
	}
	var out []EPDGNeed
	add := func(iface, nf, role, proto, from string) {
		a, ok := reach(nf, role)
		if !ok {
			a = ""
		}
		out = append(out, EPDGNeed{Interface: iface, NF: nf, Proto: proto, Port: rolePorts[role], Address: a, From: from, Reachable: ok})
	}
	add("S2b (GTP-C)", "smf", "gtpc", "udp", "the ePDG")
	ufrom := "the ePDG"
	if has5G(s.CoreType) {
		ufrom = "any (N3)"
	}
	add("S2b-U (GTP-U)", "upf", "gtpu", "udp", ufrom)
	if aaaPeer(s) {
		for _, proto := range []string{"tcp", "sctp"} {
			add("SWx (Diameter)", "hss", "diameter", proto, "the ePDG's AAA servers")
			add("S6b (Diameter)", "smf", "diameter", proto, "the ePDG's AAA servers")
		}
	}
	if x := DNSAddress(s); x != "" {
		out = append(out, EPDGNeed{Interface: "DNS", NF: "bind", Proto: "udp", Port: 53, Address: x, From: "the ePDG (a DNS client)", Reachable: true})
	}
	return out
}

// DNSAddressStored reports whether the plan as saved (before Normalize
// allocates one) already names BIND's own address.
func DNSAddressStored(s Site) bool {
	_, d := nfAddressPlan(s)
	return strings.TrimSpace(d) != ""
}
