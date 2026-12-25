package core

import (
	"fmt"
	"slices"
	"strings"
)

// The DNS mode: who answers the core's names. local is this core's BIND
// (the default); easydns is the EasyDNS servers this core owns, after the
// DNS page's handover. In easydns mode BIND is stopped and disabled (kept
// installed, its files still rendered so a rollback finds them), it leaves
// the HA managed set, the core's DNS /32 leaves the host (EasyDNS adopts
// it), port 53 closes, the resolver asks the EasyDNS servers, and the
// core's DNS address in the data networks' DNS servers stays on L3 (EasyDNS
// answers it as a floating address) and becomes EasyDNS's floating recursive
// address on L2.

const (
	DNSModeLocal   = "local"
	DNSModeEasyDNS = "easydns"
)

// SMFDNSSlots is how many IPv4 DNS servers Open5GS's SMF hands to UEs
// (MAX_NUM_OF_DNS in src/smf/context.h): the first two of its one list,
// the rest ignored.
const SMFDNSSlots = 2

// EasyDNSMode reports whether the EasyDNS servers answer the core's names.
func EasyDNSMode(s Site) bool {
	return strings.EqualFold(strings.TrimSpace(s.DNS.Mode), DNSModeEasyDNS)
}

// DNSMode is the plan's DNS mode: local or easydns.
func DNSMode(s Site) string {
	if EasyDNSMode(s) {
		return DNSModeEasyDNS
	}
	return DNSModeLocal
}

// EasyDNSServers are the EasyDNS name servers in easydns mode (ns1, then
// ns2): their valid IPv4 addresses, at most two. nil in local mode.
func EasyDNSServers(s Site) []string {
	if !EasyDNSMode(s) {
		return nil
	}
	var out []string
	for _, a := range s.DNS.Servers {
		if ip, ok := parseV4(a); ok && !slices.Contains(out, ip.String()) && len(out) < 2 {
			out = append(out, ip.String())
		}
	}
	return out
}

// coreDNSAddresses are the addresses that mean "this core's DNS" in a data
// network's DNS servers: BIND's address and its L3 /32.
func coreDNSAddresses(s Site) []string {
	var out []string
	for _, a := range []string{DNSAddress(s), DNSServiceAddress(s)} {
		if a != "" && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// EasyDNSRecursive is EasyDNS's floating recursive service address in
// easydns mode (dns.recursive): what the phones' DNS becomes on an L2 core.
// "" in local mode, or when the plan carries none or an invalid one.
func EasyDNSRecursive(s Site) string {
	if !EasyDNSMode(s) {
		return ""
	}
	if ip, ok := parseV4(strings.TrimSpace(s.DNS.Recursive)); ok {
		return ip.String()
	}
	return ""
}

// DNNDNS are the DNS servers a data network hands to UEs as the SMF gets
// them. The phones' DNS address does not change with the DNS mode on an L3
// core: its DNS /32 stays in the list and EasyDNS takes it over as a
// floating address, so the SMF's file is the same in both modes. On an L2
// core, which has no /32 to move, the core's DNS address becomes EasyDNS's
// floating recursive address (dns.recursive), in its place, once. Never
// ns1 or ns2: those are per-node addresses.
func DNNDNS(s Site, dn DNN) []string {
	rec := EasyDNSRecursive(s)
	if rec == "" || DNSServiceAddress(s) != "" {
		return slices.Clone(dn.DNS)
	}
	own := coreDNSAddresses(s)
	var out []string
	add := func(a string) {
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	for _, a := range dn.DNS {
		if ip, ok := parseV4(a); ok && slices.Contains(own, ip.String()) {
			add(rec)
			continue
		}
		add(a)
	}
	return out
}

// SMFDNS is the SMF's one DNS list: every data network's servers (as
// DNNDNS gives them), first seen first.
func SMFDNS(s Site) []string {
	var out []string
	for _, dn := range s.DNNs {
		for _, a := range DNNDNS(s, dn) {
			if !slices.Contains(out, a) {
				out = append(out, a)
			}
		}
	}
	return out
}

// SMFDNSDropped are the IPv4 servers of the SMF's list past its two slots:
// Open5GS ignores them.
func SMFDNSDropped(s Site) []string {
	var v4, out []string
	for _, a := range SMFDNS(s) {
		if _, ok := parseV4(a); ok {
			v4 = append(v4, a)
		}
	}
	if len(v4) > SMFDNSSlots {
		out = v4[SMFDNSSlots:]
	}
	return out
}

// WithEasyDNS is s in easydns mode with the given name servers (BIND's
// forwarders) and EasyDNS's floating recursive address (the phones' DNS on
// an L2 core); local, with neither, when servers is empty.
func WithEasyDNS(s Site, servers []string, recursive string) Site {
	c := s.Clone()
	if len(servers) == 0 {
		c.DNS.Mode, c.DNS.Servers, c.DNS.Recursive = "", nil, ""
		return c
	}
	c.DNS.Mode, c.DNS.Servers, c.DNS.Recursive = DNSModeEasyDNS, slices.Clone(servers), strings.TrimSpace(recursive)
	return c
}

// validateDNSMode checks the mode and its servers, and warns when the
// SMF's two DNS slots drop servers.
func validateDNSMode(p *problems, s Site) {
	switch strings.ToLower(strings.TrimSpace(s.DNS.Mode)) {
	case "", DNSModeLocal:
	case DNSModeEasyDNS:
		if len(s.DNS.Servers) == 0 {
			p.err("dns.servers", "easydns mode needs the EasyDNS name servers (ns1, and ns2 on a pair).")
		}
		if len(s.DNS.Servers) > 2 {
			p.err("dns.servers", "At most two EasyDNS name servers: ns1 and ns2.")
		}
		for i, a := range s.DNS.Servers {
			if ip, ok := parseV4(a); !ok || badHost(ip) != "" {
				p.err(fmt.Sprintf("dns.servers[%d]", i), "EasyDNS name server %q is not a usable IPv4 address.", a)
			}
		}
		if DNSServiceAddress(s) == "" {
			if ip, ok := parseV4(strings.TrimSpace(s.DNS.Recursive)); !ok || badHost(ip) != "" {
				p.err("dns.recursive", "easydns mode on an L2 core needs EasyDNS's floating recursive address: the phones' DNS (there is no DNS /32 to move).")
			}
		}
	default:
		p.err("dns.mode", "DNS mode %q: local or easydns.", s.DNS.Mode)
	}
	if d := SMFDNSDropped(s); len(d) > 0 {
		p.warn("dnns", "Open5GS's SMF hands UEs the first %d IPv4 DNS servers of all data networks combined (%s): %s %s dropped.",
			SMFDNSSlots, strings.Join(SMFDNS(s), ", "), strings.Join(d, ", "), map[bool]string{true: "is", false: "are"}[len(d) == 1])
	}
}

// EasyDNSPools are the UE pools (masked IPv4 CIDRs) of the data networks
// whose phones get the core's DNS address, or the EasyDNS servers in its
// place: after the handover they ask EasyDNS, which must route its answers
// back to them (the core announces them over BGP to the EasyDNS nodes).
func EasyDNSPools(s Site) []string {
	core := coreDNSAddresses(s)
	ed := EasyDNSServers(s)
	if r := EasyDNSRecursive(s); r != "" {
		ed = append(ed, r)
	}
	var out []string
	for _, d := range s.DNNs {
		p, ok := parseV4Prefix(d.Subnet)
		if !ok {
			continue
		}
		asks := false
		for _, a := range d.DNS {
			if slices.Contains(core, a) || slices.Contains(ed, a) {
				asks = true
			}
		}
		if pfx := p.Masked().String(); asks && !slices.Contains(out, pfx) {
			out = append(out, pfx)
		}
	}
	return out
}

// DNSPeers are the EasyDNS nodes as the plan's BGP neighbors (addresses).
func DNSPeers(s Site) []string {
	var out []string
	for _, n := range s.DNS.BGP {
		out = append(out, n.Address)
	}
	return out
}
