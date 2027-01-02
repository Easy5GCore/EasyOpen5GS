package core

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// cidrIP returns the address part of a CIDR (or a bare IPv4), "" if invalid.
func cidrIP(s string) string {
	if p, err := netip.ParsePrefix(strings.TrimSpace(s)); err == nil {
		return p.Addr().String()
	}
	if a, err := netip.ParseAddr(strings.TrimSpace(s)); err == nil {
		return a.String()
	}
	return ""
}

// parseV4Prefix parses an IPv4 CIDR, keeping host bits.
func parseV4Prefix(s string) (netip.Prefix, bool) {
	p, err := netip.ParsePrefix(strings.TrimSpace(s))
	if err != nil || !p.Addr().Is4() {
		return netip.Prefix{}, false
	}
	return p, true
}

// parseV4 parses a bare IPv4 address.
func parseV4(s string) (netip.Addr, bool) {
	a, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil || !a.Is4() {
		return netip.Addr{}, false
	}
	return a, true
}

// firstHost is the first usable address of a prefix (the network address
// itself for /31 and /32).
func firstHost(p netip.Prefix) netip.Addr {
	p = p.Masked()
	if p.Bits() >= 31 {
		return p.Addr()
	}
	return p.Addr().Next()
}

// lastAddr is the broadcast address of an IPv4 prefix.
func lastAddr(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().As4()
	v := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	v |= (1 << (32 - p.Bits())) - 1
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
}

// usable reports whether a is a host address of p (not the network or
// broadcast address, except in /31 and /32).
func usable(p netip.Prefix, a netip.Addr) bool {
	if !p.Contains(a) {
		return false
	}
	if p.Bits() >= 31 {
		return true
	}
	return a != p.Masked().Addr() && a != lastAddr(p)
}

// nfRank orders NF names canonically; unknown names sort last.
func nfRank(nf string) int {
	if n, ok := nfByName(nf); ok {
		return n.order
	}
	return len(nfTable) + 1
}

// Allocate assigns one IPv4 address per NF from block, in canonical NF
// order, starting at the block's first host (the network and broadcast
// addresses are skipped). Valid addresses in keep are user overrides: they
// are kept as they are (even outside the block; validation warns) and never
// handed to another NF. NFs not in nfs are dropped. The result depends only
// on the inputs.
func Allocate(block string, nfs []string, keep map[string]string) (map[string]string, error) {
	return AllocateFrom(block, "", nfs, keep)
}

// AllocateFrom is Allocate starting at start (an address of block) instead of
// the block's first host; an empty or invalid start means the first host.
func AllocateFrom(block, start string, nfs []string, keep map[string]string) (map[string]string, error) {
	p, ok := parseV4Prefix(block)
	if !ok {
		return nil, fmt.Errorf("service block %q is not an IPv4 CIDR", block)
	}
	p = p.Masked()
	order := slices.Clone(nfs)
	slices.SortStableFunc(order, func(a, b string) int {
		if d := nfRank(a) - nfRank(b); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	order = slices.Compact(order)

	out := map[string]string{}
	used := map[netip.Addr]bool{}
	for _, nf := range order {
		if a, ok := parseV4(keep[nf]); ok {
			out[nf] = a.String()
			used[a] = true
		}
	}
	next := firstHost(p)
	if a, ok := parseV4(start); ok && p.Contains(a) {
		next = a
	}
	for _, nf := range order {
		if _, ok := out[nf]; ok {
			continue
		}
		for next.IsValid() && p.Contains(next) && (used[next] || !usable(p, next)) {
			next = next.Next()
		}
		if !next.IsValid() || !p.Contains(next) {
			return nil, fmt.Errorf("service block %s is too small for %d NFs", p, len(order))
		}
		out[nf] = next.String()
		used[next] = true
	}
	return out, nil
}

// DNSAllocate is BIND's L3 service address: cur when it is a usable host
// of block that no NF holds (a user's choice, or the one allocated
// before); else the first free usable host of block after the NFs'
// addresses (the 17th host of a block with 16 NFs). A value that is not
// an address is kept, so validation reports it. "" when the block is
// invalid or has no free address left.
func DNSAllocate(block string, nfAddrs map[string]string, cur string) string {
	return DNSAllocateFrom(block, "", nfAddrs, cur)
}

// NTPAllocate is the NTP service address of a plan: cur when it is a
// usable host of block nobody else holds, else the first free usable host
// of block after the NFs' and BIND's addresses (from start, when start is
// an address of block; else after the highest of them, so a plan whose
// functions start at .30 gets the next address, never .1). "" when none
// is left.
func NTPAllocate(block, start string, nfAddrs map[string]string, dns, cur string) string {
	taken := map[string]string{}
	for k, v := range nfAddrs {
		taken[k] = v
	}
	if dns != "" {
		taken["\x00dns"] = dns
	}
	if _, ok := parseV4(start); !ok {
		start = ""
		if p, ok := parseV4Prefix(block); ok {
			var hi netip.Addr
			for _, v := range taken {
				if a, ok := parseV4(v); ok && p.Masked().Contains(a) && (!hi.IsValid() || a.Compare(hi) > 0) {
					hi = a
				}
			}
			if hi.IsValid() {
				start = hi.Next().String()
			}
		}
	}
	if a := DNSAllocateFrom(block, start, taken, cur); a != "" || start == "" {
		return a
	}
	// Nothing free after them: any free host of the block.
	return DNSAllocateFrom(block, "", taken, cur)
}

// DNSAllocateFrom is DNSAllocate searching from start (an address of block).
func DNSAllocateFrom(block, start string, nfAddrs map[string]string, cur string) string {
	cur = strings.TrimSpace(cur)
	p, ok := parseV4Prefix(block)
	if !ok {
		return cur
	}
	p = p.Masked()
	used := map[netip.Addr]bool{}
	for _, v := range nfAddrs {
		if a, ok := parseV4(v); ok {
			used[a] = true
		}
	}
	if cur != "" {
		a, ok := parseV4(cur)
		if !ok {
			return cur
		}
		if usable(p, a) && !used[a] {
			return a.String()
		}
	}
	first := firstHost(p)
	if a, ok := parseV4(start); ok && p.Contains(a) {
		first = a
	}
	for a := first; a.IsValid() && p.Contains(a); a = a.Next() {
		if usable(p, a) && !used[a] {
			return a.String()
		}
	}
	return ""
}

// Network returns the host network intent of a site.
func Network(s Site) NetIntent {
	s = s.Clone()
	Normalize(&s)
	var n NetIntent
	switch s.Network.Mode {
	case ModeL3:
		l3 := s.Network.L3
		if l3 == nil {
			return n
		}
		var all []string
		for _, nf := range EnabledNFs(s.CoreType) {
			if a, ok := parseV4(l3.NFAddresses[nf]); ok {
				p := a.String() + "/32"
				all = append(all, p)
				n.Dummies = append(n.Dummies, DummyIntent{Name: DummyName(nf), NF: nf, Addresses: []string{p}})
			}
		}
		// BIND's /32 (EasyIMS asks it for the epc/5gc zones), whether or
		// not the IMS settings are on, so turning them on never changes the
		// routed addresses. In easydns mode BIND is stopped and EasyDNS
		// announces the /32 instead (the handover adopts it).
		if a := DNSServiceAddress(s); a != "" && !EasyDNSMode(s) && !slices.Contains(all, a+"/32") {
			all = append(all, a+"/32")
			n.Dummies = append(n.Dummies, DummyIntent{Name: DummyName(DummyDNS), NF: DummyDNS, Addresses: []string{a + "/32"}})
		}
		// The NTP service /32: chrony answers the RAN's base stations there.
		if a := NTPServiceAddress(s); a != "" && !slices.Contains(all, a+"/32") {
			all = append(all, a+"/32")
			n.Dummies = append(n.Dummies, DummyIntent{Name: DummyName(DummyNTP), NF: DummyNTP, Addresses: []string{a + "/32"}})
		}
		// Only the service /32s (NFs, BIND and NTP) go into OSPF; UE pools
		// never do.
		n.Advertise = slices.Clone(all)
		n.Transit = &TransitIntent{
			Interface: l3.TransitInterface, Address: l3.TransitAddress, RouterID: cidrIP(l3.TransitAddress),
			Area: l3.Area, Priority: l3.OSPFPriority, Hello: l3.Hello, Dead: l3.Dead,
			MTUIgnore: l3.MTUIgnore, Auth: l3.Auth, AuthKey: l3.AuthKey,
		}
		if a, ok := parseV4(l3.NFAddresses[l3.SourceNF]); ok && l3.SourceNF != "none" {
			n.Transit.SourceAddress = a.String()
		}
	case ModeL2:
		if perNFExtra(s) != nil || PerNFL2(s) != nil {
			// An address per function: plain host addresses, no routing.
			n.ExtraAddresses = perNFExtra(s)
			break
		}
		for _, b := range l2Bindings(s) {
			if b.b == nil || b.b.Address == "" || !b.need {
				continue
			}
			nb := Binding{Interface: b.b.Interface, Address: b.b.Address}
			if !slices.Contains(n.ExtraAddresses, nb) {
				n.ExtraAddresses = append(n.ExtraAddresses, nb)
			}
		}
	}
	n.BGP = bgpIntent(s)
	return n
}

// bgpIntent is the BGP speaker of a normalized site (EffectiveBGP): its
// neighbors and the UE pools of the DNNs marked Announce. nil when BGP is
// off.
func bgpIntent(s Site) *BGPIntent {
	eb := EffectiveBGP(s)
	if eb == nil {
		return nil
	}
	b := &BGPIntent{ASN: eb.ASN, Neighbors: eb.Neighbors, Announce: []string{}}
	for _, d := range s.DNNs {
		if p, ok := parseV4Prefix(d.Subnet); ok && d.Announce {
			if pfx := p.Masked().String(); !slices.Contains(b.Announce, pfx) {
				b.Announce = append(b.Announce, pfx)
			}
		}
	}
	// With EasyDNS as a neighbor, the pools whose phones ask the core's
	// DNS (EasyDNS after the handover) are announced too: EasyDNS answers
	// them by their own addresses.
	if len(s.DNS.BGP) > 0 {
		for _, pfx := range EasyDNSPools(s) {
			if !slices.Contains(b.Announce, pfx) {
				b.Announce = append(b.Announce, pfx)
			}
		}
	}
	return b
}

// AnnouncedPools are the UE pools a site announces over BGP (none when BGP
// is off).
func AnnouncedPools(s Site) []string {
	s = s.Clone()
	Normalize(&s)
	if b := bgpIntent(s); b != nil {
		return b.Announce
	}
	return nil
}

// Pending returns the extra addresses the host does not have yet (same
// interface, same address and prefix).
func (n NetIntent) Pending(h HostFacts) []Binding {
	var out []Binding
	for _, b := range n.ExtraAddresses {
		want, ok := parseV4Prefix(b.Address)
		have := false
		for _, hi := range h.Interfaces {
			if hi.Name != b.Interface {
				continue
			}
			for _, a := range hi.Addresses {
				if p, okp := parseV4Prefix(a); ok && okp && p == want {
					have = true
				}
			}
		}
		if !have {
			out = append(out, b)
		}
	}
	return out
}

// namedBinding is an L2 binding with its field name.
type namedBinding struct {
	field, label string
	b            *Binding
	need         bool // the core type uses it
}

// l2Bindings lists the L2 bindings in a fixed order: the four RAN-facing
// ones, then the IMS-facing address.
func l2Bindings(s Site) []namedBinding {
	l2 := s.Network.L2
	if l2 == nil {
		l2 = &L2{}
	}
	g4, g5 := has4G(s.CoreType), has5G(s.CoreType)
	return []namedBinding{
		{"s1mme", "S1-MME", l2.S1MME, g4},
		{"s1u", "S1-U", l2.S1U, g4},
		{"n2", "N2", l2.N2, g5},
		{"n3", "N3", l2.N3, g5},
		// The IMS-facing address (EasyIMS's way in), while IMS is on.
		{"ims_facing", "IMS-facing", l2.IMSFacing, imsOn(s) && l2.IMSFacing != nil},
	}
}
