package core

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Core DNS: what BIND answers for phones and other networks beyond the
// core's own 3GPP zones. Clients may ask it (and have it recurse) on the
// DNS address; local records (the ePDG name, a carrier's Wi-Fi calling
// name) are answered from zones of their own when no core zone holds them.

// reDNSName is a host name with at least one dot, labels of a-z, 0-9 and
// hyphens (63 characters at most, none starting or ending with a hyphen).
var reDNSName = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// ValidDNSName reports whether n is a usable record name (lower case, no
// trailing dot).
func ValidDNSName(n string) bool { return len(n) <= 253 && reDNSName.MatchString(n) }

// EPDGName is the ePDG's FQDN (TS 23.003 §19.4.2.9):
// epdg.epc.mnc<MNC>.mcc<MCC>.pub.3gppnetwork.org.
func EPDGName(s Site) string { return "epdg." + ZoneEPCPub(s) }

// ZoneEPCPub is epc.mnc<MNC>.mcc<MCC>.pub.3gppnetwork.org.
func ZoneEPCPub(s Site) string { return "epc." + PubDomain(s) }

// DNSAddress is the address BIND answers phones and EasyIMS on: BIND's /32
// in L3, the IMS-facing address in L2 while the EasyIMS settings are on.
// "" when BIND answers this host only.
func DNSAddress(s Site) string {
	if a := DNSServiceAddress(s); a != "" {
		return a
	}
	return IMSDNSAddress(s)
}

// DNSClients are the networks BIND answers and recurses for: the plan's
// DNS clients, then the UE pool of every DNN that hands out BIND's address
// as a DNS server. Masked prefixes or addresses, without duplicates; nil
// without a DNS address or any client.
func DNSClients(s Site) []string {
	x := DNSAddress(s)
	if x == "" {
		return nil
	}
	var out []string
	add := func(c string) {
		if p, ok := parseV4Prefix(c); ok {
			c = p.Masked().String()
		} else if a, ok := parseV4(c); ok {
			c = a.String()
		} else {
			return
		}
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	for _, c := range s.DNS.Clients {
		add(c)
	}
	for _, d := range s.DNNs {
		if slices.Contains(d.DNS, x) {
			add(d.Subnet)
		}
	}
	// The external ePDG resolves the core's names (the PGW for S2b) through
	// BIND, like any DNS client; skipped when a listed network already holds
	// it, so the ACL (and BIND) is unchanged for sites that list its subnet.
	for _, a := range EPDGSources(s) {
		if !clientsCover(out, a) {
			add(a)
		}
	}
	return out
}

// clientsCover reports whether one of the masked clients holds address a.
func clientsCover(clients []string, a string) bool {
	ip, ok := parseV4(a)
	if !ok {
		return false
	}
	for _, c := range clients {
		if p, ok := parseV4Prefix(c); ok && p.Contains(ip) {
			return true
		}
	}
	return false
}

// AutoDNSClients are the UE pools added to the DNS clients because their
// DNN hands out BIND's address.
func AutoDNSClients(s Site) []string {
	x := DNSAddress(s)
	if x == "" {
		return nil
	}
	var out []string
	for _, d := range s.DNNs {
		if p, ok := parseV4Prefix(d.Subnet); ok && slices.Contains(d.DNS, x) {
			out = append(out, p.Masked().String())
		}
	}
	return out
}

// localRecords are the usable local A records in order: the ePDG's name
// while the EasyIMS settings are on, then the plan's records.
func localRecords(s Site) []DNSRecord {
	var out []DNSRecord
	add := func(r DNSRecord) {
		if RecordType(r) != "A" || r.Override {
			return
		}
		a, ok := parseV4(r.Address)
		if !ok || !ValidDNSName(r.Name) || slices.ContainsFunc(out, func(o DNSRecord) bool { return o.Name == r.Name }) {
			return
		}
		out = append(out, DNSRecord{Name: r.Name, Address: a.String()})
	}
	if imsOn(s) && s.IMS.EPDG != "" {
		// One A record per SWu address: several records share the name (one
		// RRset). Without ims.epdg_swu this is the single record it always was.
		for _, a := range EPDGSWuAddresses(s) {
			out = append(out, DNSRecord{Name: EPDGName(s), Address: a})
		}
	}
	for _, r := range s.DNS.Records {
		add(r)
	}
	return out
}

// localZone is the zone holding a local record: the most specific core
// zone that contains the name, else a zone of its own: the shortest name of
// a local record above it (or its own), so the records under one name
// share a zone.
func localZone(s Site, name string) string {
	zone := ""
	for _, z := range zones(s) {
		if (name == z || strings.HasSuffix(name, "."+z)) && len(z) > len(zone) {
			zone = z
		}
	}
	if zone != "" {
		return zone
	}
	zone = name
	for _, r := range s.DNS.Records {
		if strings.HasSuffix(name, "."+r.Name) && len(r.Name) < len(zone) && (ValidDNSName(r.Name) || ValidOwnerName(r.Name)) {
			zone = r.Name
		}
	}
	return zone
}

// ownZones are the small zones of the local records no core zone holds.
func ownZones(s Site) []string {
	var out []string
	for _, r := range localRecords(s) {
		if z := localZone(s, r.Name); z == r.Name && !slices.Contains(out, z) {
			out = append(out, z)
		}
	}
	for _, r := range typedRecords(s) {
		if z := localZone(s, r.Name); z == r.Name && !slices.Contains(out, z) && !slices.Contains(zones(s), z) {
			out = append(out, z)
		}
	}
	return out
}

// localNames are the local records as NameRecords (NF "dns").
func localNames(s Site) []NameRecord {
	var out []NameRecord
	for _, r := range localRecords(s) {
		nf, role := "dns", "record"
		if r.Name == EPDGName(s) {
			nf, role = "epdg", "alias"
		}
		out = append(out, NameRecord{Name: r.Name, Address: r.Address, Zone: localZone(s, r.Name), NF: nf, Role: role})
	}
	return out
}

// validateDNS checks the DNS clients and records.
func validateDNS(p *problems, s Site) {
	for k, c := range s.DNS.Clients {
		f := fmt.Sprintf("dns.clients[%d]", k)
		if pf, ok := parseV4Prefix(c); ok {
			if pf.Bits() == 0 {
				p.warn(f, "0.0.0.0/0 lets every address ask BIND and recurse through it: an open resolver. Name the networks instead.")
			}
		} else if a, ok := parseV4(c); !ok || badHost(a) != "" {
			p.err(f, "DNS client %q is not an IPv4 network (CIDR) or a usable IPv4 address.", c)
		}
	}
	if len(s.DNS.Clients) > 0 && DNSAddress(s) == "" {
		p.err("dns.clients", "BIND has no address to answer on: give the core an IMS-facing address (network.l2.ims_facing) with the EasyIMS settings on, or use L3 mode.")
	}
	own := map[string]string{}
	for _, r := range coreNames(s, newAddrMap(s)) {
		if own[r.Name] == "" {
			own[r.Name] = r.Address
		}
	}
	zoneNames := map[string]bool{}
	for _, z := range zones(s) {
		zoneNames[z] = true
	}
	validateRecords(p, s, own, zoneNames)
}
