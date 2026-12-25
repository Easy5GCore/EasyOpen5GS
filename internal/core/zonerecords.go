package core

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// The zones BIND serves as data: one record list per zone, the single
// source of the zone files (renderZone writes it) and of the DNS manifest a
// central DNS server (EasyDNS) reads through the link (GET /link/dns).

// SOA timers of every zone (seconds). The serial is 1 as rendered;
// WithSerial gives the deployed file its own.
const (
	soaRefresh = 3600
	soaRetry   = 900
	soaExpire  = 604800
	soaMinimum = 300
)

// Zone purposes.
const (
	ZoneCore5GC       = "core-5gc"
	ZoneCoreEPC       = "core-epc"
	ZonePLMNParent    = "plmn-parent"
	ZonePLMNPubParent = "plmn-pub-parent"
	ZoneLocal         = "local"
)

// ZoneSOA is a zone's start of authority.
type ZoneSOA struct {
	MName, RName                            string // absolute, trailing dot
	Refresh, Retry, Expire, Minimum, Serial int
}

// ZoneRR is one resource record of a zone.
type ZoneRR struct {
	// Owner and Data as the zone file writes them: "@" or relative to the
	// zone, NS targets relative too.
	Owner, Type, Data string
	// Name (FQDN, trailing dot) and RData (presentation form, names
	// absolute) as a resolver sees them.
	Name, RData string
	// Rule is the stable ID of what made the record (nf.address,
	// nf.ran-binding, nf.metrics, mme.gummei, amf.guami, epc.apn,
	// epc.gw-alias, ims.delegation, epdg.name, local.record, zone.ns,
	// zone.child); Reason says it in words with the plan field.
	Rule, Reason string
	// TTL is the record's own TTL (0: the zone's).
	TTL int
}

// Zone is one zone BIND serves for a plan.
type Zone struct {
	Name    string // no trailing dot
	Purpose string // core-5gc, core-epc, plmn-parent, plmn-pub-parent, local
	TTL     int
	SOA     ZoneSOA
	Records []ZoneRR
}

// DNSZones are the zones BIND serves for a site, in the order the BIND
// files list them, each with every record its zone file holds.
func DNSZones(s Site) []Zone {
	s = s.Clone()
	Normalize(&s)
	recs := names(s, newAddrMap(s))
	var out []Zone
	for _, z := range append(slices.Clone(zones(s)), ownZones(s)...) {
		out = append(out, Zone{Name: z, Purpose: zonePurpose(s, z), TTL: dnsTTL,
			SOA: ZoneSOA{MName: "ns." + z + ".", RName: "hostmaster." + z + ".", Refresh: soaRefresh, Retry: soaRetry,
				Expire: soaExpire, Minimum: soaMinimum, Serial: 1},
			Records: zoneRRs(s, z, recs)})
	}
	return out
}

func zonePurpose(s Site, zone string) string {
	switch {
	case zone == Zone5GC(s):
		return ZoneCore5GC
	case zone == ZoneEPC(s):
		return ZoneCoreEPC
	case !slices.Contains(zones(s), zone):
		return ZoneLocal
	case zone == PubDomain(s):
		return ZonePLMNPubParent
	}
	return ZonePLMNParent
}

// BindListen are the addresses BIND listens on besides the loopback, as
// renderBindOptions writes them: the IMS-facing (or EasyIMS-reachable)
// address, else the DNS address while it has DNS clients.
func BindListen(s Site) []string {
	s = s.Clone()
	Normalize(&s)
	if x := IMSDNSAddress(s); x != "" {
		return []string{x}
	}
	if len(DNSClients(s)) > 0 {
		return []string{DNSAddress(s)}
	}
	return []string{}
}

// BindRecursion says whether BIND recurses (for this host and the DNS
// clients, or for this host only to follow the IMS delegation), as
// renderBindOptions writes it, and for which networks beyond this host.
func BindRecursion(s Site) (bool, []string) {
	s = s.Clone()
	Normalize(&s)
	clients := DNSClients(s)
	if clients == nil {
		clients = []string{}
	}
	return len(clients) > 0 || imsForwarder(s) != "", clients
}

// zoneRRs are a zone's records in zone-file order: its name server and
// glue, the ims delegation and the child zones of a PLMN parent, then the
// names it holds.
func zoneRRs(s Site, zone string, recs []NameRecord) []ZoneRR {
	abs := func(rel string) string {
		if rel == "@" {
			return zone + "."
		}
		return rel + "." + zone + "."
	}
	var out []ZoneRR
	add := func(owner, typ, data, rule, reason string) {
		rd := data
		if typ == "NS" {
			rd = abs(data)
		}
		out = append(out, ZoneRR{Owner: owner, Type: typ, Data: data, Name: abs(owner), RData: rd, Rule: rule, Reason: reason})
	}
	add("@", "NS", "ns", "zone.ns", "The zone's name server: this core's BIND")
	add("ns", "A", dnsListen, "zone.ns", "Glue of the zone's name server: this core's BIND on its loopback")
	if isParentZone(s, zone) {
		add("ims", "NS", "ns.ims", "ims.delegation", "The ims subdomain is EasyIMS's, delegated to its DNS (ims.dns)")
		add("ns.ims", "A", imsForwarder(s), "ims.delegation", "Glue of EasyIMS's DNS server (ims.dns)")
		for _, c := range zones(s) {
			if c != zone && strings.HasSuffix(c, "."+zone) && !isParentZone(s, c) {
				add(strings.TrimSuffix(c, "."+zone), "NS", "ns", "zone.child", "The core zone "+c+", served by the same BIND")
			}
		}
	}
	for _, r := range recs {
		if r.Zone != zone {
			continue
		}
		owner := strings.TrimSuffix(r.Name, "."+zone)
		if r.Name == zone {
			owner = "@"
		}
		rule, reason := nameRule(s, r)
		if r.Overridden {
			rule, reason = "local.override", "Override (dns.records) of: "+reason
		}
		add(owner, "A", r.Address, rule, reason)
	}
	for _, r := range typedRecords(s) {
		if localZone(s, r.Name) != zone {
			continue
		}
		owner := strings.TrimSuffix(r.Name, "."+zone)
		if r.Name == zone {
			owner = "@"
		}
		out = append(out, ZoneRR{Owner: owner, Type: r.Type, Data: r.Data, Name: abs(owner), RData: r.Data, Rule: "local.record",
			Reason: "Local record (dns.records)", TTL: r.TTL})
	}
	return out
}

// nfTitle is an NF's name as people write it.
func nfTitle(nf string) string {
	switch nf {
	case "sgwc":
		return "SGW-C"
	case "sgwu":
		return "SGW-U"
	}
	return strings.ToUpper(nf)
}

// nfAddrField names the plan field an NF's address comes from.
func nfAddrField(s Site, nf string) string {
	switch {
	case s.Network.Mode == ModeL3 && s.Network.L3 != nil:
		return "network.l3.nf_addresses." + nf
	case PerNFL2(s) != nil:
		return "network.l2.per_nf.nf_addresses." + nf
	}
	return "host-local in L2 mode"
}

// ranField names the plan field of a RAN-facing listener's address.
func ranField(s Site, nf, role string) string {
	if l2 := s.Network.L2; s.Network.Mode == ModeL2 && l2 != nil && PerNFL2(s) == nil {
		key := map[string]string{"mme/s1ap": "s1mme", "sgwu/gtpu": "s1u", "amf/ngap": "n2", "upf/gtpu": "n3"}[nf+"/"+role]
		b := map[string]*Binding{"s1mme": l2.S1MME, "s1u": l2.S1U, "n2": l2.N2, "n3": l2.N3}[key]
		if b != nil && cidrIP(b.Address) != "" {
			return "network.l2." + key
		}
	}
	return nfAddrField(s, nf)
}

// nameRule is the rule and reason of a name the plan defines.
func nameRule(s Site, r NameRecord) (string, string) {
	t := nfTitle(r.NF)
	switch r.Role {
	case "":
		return "nf.address", fmt.Sprintf("%s address (%s)", t, nfAddrField(s, r.NF))
	case "metrics":
		if ip, err := netip.ParseAddr(r.Address); err == nil && ip.IsLoopback() {
			return "nf.metrics", fmt.Sprintf("%s metrics address (host-local)", t)
		}
		return "nf.metrics", fmt.Sprintf("%s metrics address (%s; shared with EasyIMS: ims.share_metrics)", t, nfAddrField(s, r.NF))
	case "record":
		return "local.record", "Local record (dns.records)"
	case "alias":
		switch {
		case r.NF == "epdg":
			return "epdg.name", "ePDG name, TS 23.003 §19.4.2.9 (ims.epdg)"
		case r.NF == "mme" && strings.HasPrefix(r.Name, "mmec"):
			return "mme.gummei", "MME node name, TS 23.003 §19.4.2.4 (identity.mme_code, identity.mme_gid; " + nfAddrField(s, "mme") + ")"
		case r.NF == "mme":
			return "mme.gummei", "MME pool name, TS 23.003 §19.4.2.5 (identity.mme_gid; " + nfAddrField(s, "mme") + ")"
		case r.NF == "amf" && strings.HasPrefix(r.Name, "pt"):
			return "amf.guami", "AMF name, TS 23.003 §28.3.2.5 (identity.amf_region, identity.amf_set, identity.amf_pointer; " + nfAddrField(s, "amf") + ")"
		case r.NF == "amf":
			return "amf.guami", "AMF set name, TS 23.003 §28.3.2.7 (identity.amf_region, identity.amf_set; " + nfAddrField(s, "amf") + ")"
		case strings.Contains(r.Name, ".apn."):
			return "epc.apn", fmt.Sprintf("APN %s (dnns[].name), TS 23.003 §19.4.2.2: the PGW-C, the SMF (%s)", strings.SplitN(r.Name, ".apn.", 2)[0], nfAddrField(s, "smf"))
		case strings.HasPrefix(r.Name, "pgw."):
			return "epc.gw-alias", "PGW-C name: the SMF (" + nfAddrField(s, "smf") + ")"
		case r.NF == "smf":
			return "epc.gw-alias", "SMF's EPC name, its Diameter identity on Gx (" + nfAddrField(s, "smf") + ")"
		case r.NF == "upf":
			return "epc.gw-alias", "UPF's EPC name, the PGW-U (" + nfAddrField(s, "upf") + ")"
		}
		return "epc.gw-alias", fmt.Sprintf("%s's EPC name (%s)", t, nfAddrField(s, r.NF))
	}
	if l := ranLabel(s, r.NF, r.Role); l != "" {
		iface := map[string]string{"s1mme": "S1-MME", "s1u": "S1-U", "n2": "N2", "n3": "N3"}[l]
		return "nf.ran-binding", fmt.Sprintf("%s %s address (%s)", t, iface, ranField(s, r.NF, r.Role))
	}
	return "nf.address", fmt.Sprintf("%s %s address (%s)", t, r.Role, nfAddrField(s, r.NF))
}
