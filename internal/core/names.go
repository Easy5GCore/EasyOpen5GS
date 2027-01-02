package core

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// DNS: the appliance's own BIND (bind9, the distribution's named.service)
// is authoritative for the core's 3GPP zones (TS 23.003 §19.4.2.1 and
// §28.3.2): 5gc.mnc<MNC>.mcc<MCC>.3gppnetwork.org (the 5GC NFs, NRF and SCP
// included) and, with the EPC, epc.mnc<MNC>.mcc<MCC>.3gppnetwork.org (the
// EPC nodes and the Diameter realm). systemd-resolved routes those zones,
// and the IMS domain when it is forwarded to EasyIMS, to BIND on
// 127.0.0.1; every other name keeps the host's own DNS. Every service the
// Open5GS and freeDiameter files reference is named from these zones.

// Paths of the DNS files.
const (
	BindOptionsPath = "/etc/bind/named.conf.options"
	BindLocalPath   = "/etc/bind/named.conf.local"
	BindZoneDir     = "/etc/bind/zones"
	ResolvedDropIn  = "/etc/systemd/resolved.conf.d/easyopen5gs-dns.conf"
	// DNSUnit is BIND's unit (bind9.service is an alias of it).
	DNSUnit = "named.service"
	// DNSReadyUnit gates the NFs' start on BIND answering.
	DNSReadyUnit = "easyopen5gs-dns-ready.service"
	DNSReadyPath = "/etc/systemd/system/" + DNSReadyUnit
	// DNSReadyMarker marks the readiness unit the core renders itself.
	DNSReadyMarker = "Managed by EasyOpen5GS (the Open5GS package build has no gate of its own)"
	// DNSReadyNames lists the names the readiness gate waits for.
	DNSReadyNames = "/etc/easyopen5gs/dns-ready.names"
	// ResolvedUnit is the host resolver; its drop-in routes the zones.
	ResolvedUnit = "systemd-resolved.service"
	// DNSComponent is the configuration-engine component of the BIND files.
	DNSComponent = "dns"
	// dnsListen is where BIND answers: this host only.
	dnsListen = "127.0.0.1"
	// dnsTTL is the zones' TTL (seconds).
	dnsTTL = 300
	// DefaultPCSCFPort is EasyIMS's P-CSCF Diameter (Rx) port.
	DefaultPCSCFPort = 3871
)

// nfDropIn is the systemd drop-in that starts an NF after BIND.
func nfDropIn(nf string) string {
	return "/etc/systemd/system/" + Unit(nf) + ".d/10-easyopen5gs-dns.conf"
}

// mnc3 is the MNC as TS 23.003 writes it in domain names: 3 digits, a
// 2-digit MNC getting a leading zero.
func mnc3(mnc string) string {
	if len(mnc) == 2 {
		return "0" + mnc
	}
	return mnc
}

// plmnDomain is mnc<MNC>.mcc<MCC>.3gppnetwork.org.
func plmnDomain(s Site) string {
	return fmt.Sprintf("mnc%s.mcc%s.3gppnetwork.org", mnc3(s.Identity.MNC), s.Identity.MCC)
}

// Zone5GC is the 5GC domain (TS 23.003 §28.2): 5gc.mnc<MNC>.mcc<MCC>.3gppnetwork.org.
func Zone5GC(s Site) string { return "5gc." + plmnDomain(s) }

// ZoneEPC is the EPC domain and Diameter realm (TS 23.003 §19.4.2.1):
// epc.mnc<MNC>.mcc<MCC>.3gppnetwork.org.
func ZoneEPC(s Site) string { return "epc." + plmnDomain(s) }

// ZoneIMS is the IMS home domain (TS 23.003 §13.2), EasyIMS's.
func ZoneIMS(s Site) string { return "ims." + plmnDomain(s) }

// epcNF reports the NFs named in the EPC zone; the others (SMF and UPF
// included) are named in the 5GC zone, which every core type has.
func epcNF(nf string) bool {
	switch nf {
	case "mme", "sgwc", "sgwu", "hss", "pcrf":
		return true
	}
	return false
}

// nfZone is the zone of an NF's own name.
func nfZone(s Site, nf string) string {
	if epcNF(nf) {
		return ZoneEPC(s)
	}
	return Zone5GC(s)
}

// ranLabel names a RAN-facing listener: the interface it serves, as the
// first label of the NF's name (s1mme.mme.epc..., n3.upf.5gc...).
func ranLabel(s Site, nf, role string) string {
	switch nf + "/" + role {
	case "mme/s1ap":
		return "s1mme"
	case "sgwu/gtpu":
		return "s1u"
	case "amf/ngap":
		return "n2"
	case "upf/gtpu":
		if has5G(s.CoreType) {
			return "n3"
		}
	}
	return ""
}

// NameOf is the DNS name the rendered files use for an NF's role: the NF's
// own name (<nf>.<zone>), "metrics.<nf>.<zone>" for its metrics server, and
// "<interface>.<nf>.<zone>" for a RAN-facing listener (S1-MME, S1-U, N2, N3).
func NameOf(s Site, nf, role string) string {
	z := nf + "." + nfZone(s, nf)
	if role == "metrics" {
		return "metrics." + z
	}
	if l := ranLabel(s, nf, role); l != "" {
		return l + "." + z
	}
	return z
}

// DiameterNFs are the NFs with a freeDiameter configuration (and TLS
// certificate); TLSDir holds their certificates and the core CA.
var DiameterNFs = []string{"mme", "hss", "smf", "pcrf"}

// TLSDir holds the Diameter NFs' certificates and the core CA.
const TLSDir = "/etc/open5gs/tls"

// DiameterIdentity is an NF's Diameter identity: <nf>.epc.mnc<MNC>.mcc<MCC>.3gppnetwork.org.
func DiameterIdentity(s Site, nf string) string { return nf + "." + ZoneEPC(s) }

// NameRecord is one DNS name the core plan defines.
type NameRecord struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	Zone    string `json:"zone"`
	// NF is the network function the name points to; Role is "" for its
	// own name, else the listener role (metrics, s1ap, gtpu, ngap) or
	// "alias" (TS 23.003 node and pool names, APN names).
	NF   string `json:"nf"`
	Role string `json:"role,omitempty"`
	// Overridden: a local record (dns.records, override) gives the name
	// this address instead of the plan's.
	Overridden bool `json:"overridden,omitempty"`
}

// Names lists every name the BIND zones hold, zone by zone, in canonical
// NF order.
func Names(s Site) []NameRecord {
	s = s.Clone()
	Normalize(&s)
	return names(s, newAddrMap(s))
}

// names are the core's own names, then the local records (the ePDG, the
// plan's DNS records).
func names(s Site, m addrMap) []NameRecord {
	out := coreNames(s, m)
	if ov := overrides(s); len(ov) > 0 {
		for i := range out {
			if a, ok := ov[out[i].Name]; ok {
				out[i].Address, out[i].Overridden = a, true
			}
		}
	}
	for _, r := range localNames(s) {
		// The ePDG name may hold several A records (one per SWu address).
		if !slices.ContainsFunc(out, func(o NameRecord) bool { return o.Name == r.Name && (r.NF != "epdg" || o.Address == r.Address) }) {
			out = append(out, r)
		}
	}
	return out
}

func coreNames(s Site, m addrMap) []NameRecord {
	var out []NameRecord
	add := func(name, nf, role string, addr string) {
		if addr == "" {
			return
		}
		zone := "" // the most specific zone holding the name
		for _, z := range zones(s) {
			if (name == z || strings.HasSuffix(name, "."+z)) && len(z) > len(zone) {
				zone = z
			}
		}
		if zone == "" || slices.ContainsFunc(out, func(r NameRecord) bool { return r.Name == name }) {
			return
		}
		out = append(out, NameRecord{Name: name, Address: addr, Zone: zone, NF: nf, Role: role})
	}
	nfs := EnabledNFs(s.CoreType)
	for _, nf := range nfs {
		a, _ := m.addr(nf, "sbi") // every role but metrics and the RAN ones share it
		add(NameOf(s, nf, ""), nf, "", a)
		for _, sp := range nfListeners[nf] {
			if !sp.when(s.CoreType) {
				continue
			}
			if n := NameOf(s, nf, sp.role); n != NameOf(s, nf, "") {
				ra, _ := m.addr(nf, sp.role)
				add(n, nf, sp.role, ra)
			}
		}
	}
	if has4G(s.CoreType) {
		epc := ZoneEPC(s)
		id := s.Identity
		if a, err := m.addr("mme", "gtpc"); err == nil {
			// TS 23.003 §19.4.2.4 (MME node) and §19.4.2.5 (MME pool).
			add(fmt.Sprintf("mmec%02x.mmegi%04x.mme.%s", id.MMECode, id.MMEGID, epc), "mme", "alias", a)
			add(fmt.Sprintf("mmegi%04x.mme.%s", id.MMEGID, epc), "mme", "alias", a)
		}
		// The SMF and UPF are the PGW-C and PGW-U of the EPC: the SMF's EPC
		// name is its Diameter identity (Gx), and APN names (TS 23.003
		// §19.4.2.2) point at the PGW.
		smf, _ := m.addr("smf", "gtpc")
		add("smf."+epc, "smf", "alias", smf)
		add("pgw."+epc, "smf", "alias", smf)
		upf, _ := m.addr("upf", "pfcp")
		add("upf."+epc, "upf", "alias", upf)
		for _, d := range s.DNNs {
			if reDNN.MatchString(d.Name) {
				add(strings.ToLower(d.Name)+".apn."+epc, "smf", "alias", smf)
			}
		}
	}
	if has5G(s.CoreType) {
		// TS 23.003 §28.3.2.5 (AMF name) and §28.3.2.7 (AMF set).
		id := s.Identity
		if a, err := m.addr("amf", "sbi"); err == nil {
			z := Zone5GC(s)
			add(fmt.Sprintf("pt%02x.set%03x.region%02x.amfi.%s", id.AMFPointer, id.AMFSet, id.AMFRegion, z), "amf", "alias", a)
			add(fmt.Sprintf("set%03x.region%02x.amfset.%s", id.AMFSet, id.AMFRegion, z), "amf", "alias", a)
		}
	}
	return out
}

// zones are the zones BIND is authoritative for: the 5GC zone always (NRF
// and SCP run in every core type), the EPC zone with the EPC.
// Zones are the zones BIND serves for a site.
func Zones(s Site) []string {
	s = s.Clone()
	Normalize(&s)
	return zones(s)
}

func zones(s Site) []string {
	z := []string{Zone5GC(s)}
	if has4G(s.CoreType) {
		z = append(z, ZoneEPC(s))
	}
	return append(z, parentZones(s)...)
}

// PubDomain is the PLMN's public domain (TS 23.003 §13.4: the ims and
// XCAP names phones resolve).
func PubDomain(s Site) string {
	return strings.Replace(plmnDomain(s), ".3gppnetwork.org", ".pub.3gppnetwork.org", 1)
}

// parentZones are the PLMN domains BIND serves when EasyIMS's DNS is known:
// they delegate the ims subdomain (private and public, the latter for XCAP)
// to it with NS records, the way the lab core did it.
func parentZones(s Site) []string {
	if imsForwarder(s) == "" {
		return nil
	}
	return []string{plmnDomain(s), PubDomain(s)}
}

func isParentZone(s Site, z string) bool { return slices.Contains(parentZones(s), z) }

// routedZones are the domains the host resolver sends to BIND.
func routedZones(s Site) []string { return zones(s) }

func zonePath(zone string) string { return BindZoneDir + "/db." + zone }

// IsZoneFile reports whether path is a zone file BIND loads from EasyOpen5GS.
func IsZoneFile(path string) bool { return strings.HasPrefix(path, BindZoneDir+"/") }

// serialMarker ends the SOA serial line; WithSerial finds it there.
const serialMarker = "; serial"

func renderZone(s Site, zone string, recs []NameRecord) string {
	var b strings.Builder
	rr := func(owner string, ttl int, typ, data string) {
		if ttl > 0 {
			owner = fmt.Sprintf("%s %d", owner, ttl)
		}
		fmt.Fprintf(&b, "%-40s IN %-5s %s\n", owner, typ, data)
	}
	what := "5G core (TS 23.003 §28.3.2)"
	switch {
	case zone == ZoneEPC(s):
		what = "EPC and Diameter realm (TS 23.003 §19.4.2)"
	case !slices.Contains(zones(s), zone):
		what = "local record (the core plan's DNS records)"
	case zone == PubDomain(s):
		what = "PLMN's public domain; its ims subdomain (XCAP) is EasyIMS's, delegated to its DNS"
	case isParentZone(s, zone):
		what = "PLMN's domain; its ims subdomain is EasyIMS's, delegated to its DNS"
	}
	fmt.Fprintf(&b, "; Zone %s: the %s.\n", zone, what)
	b.WriteString("; Managed by EasyOpen5GS: rendered from the core plan. Your edits are kept:\n")
	b.WriteString("; the next core deployment merges them into its new rendering.\n")
	fmt.Fprintf(&b, "$ORIGIN %s.\n$TTL %d\n", zone, dnsTTL)
	fmt.Fprintf(&b, "@ IN SOA ns.%s. hostmaster.%s. (\n", zone, zone)
	fmt.Fprintf(&b, "\t1 %s\n\t%d ; refresh\n\t%d ; retry\n\t%d ; expire\n\t%d ) ; negative TTL\n\n", serialMarker,
		soaRefresh, soaRetry, soaExpire, soaMinimum)
	// The records come from zoneRRs (zonerecords.go), which the DNS
	// manifest reads too.
	for i, r := range zoneRRs(s, zone, recs) {
		rr(r.Owner, r.TTL, r.Type, r.Data)
		if i == 1 {
			// A blank line after the name server and its glue.
			b.WriteString("\n")
		}
	}
	return b.String()
}

// SetSerial gives zone the SOA serial of from (another version of the same
// zone); zone is returned as is when from has none.
func SetSerial(zone, from string) string {
	m := serialRe.FindStringSubmatch(from)
	if m == nil {
		return zone
	}
	return serialRe.ReplaceAllString(zone, "${1}"+m[2]+"${3}")
}

var serialRe = regexp.MustCompile(`(?m)^(\s*)(\d+)(\s*` + regexp.QuoteMeta(serialMarker) + `)$`)

// WithSerial gives a rendered zone its SOA serial: the live file's when
// nothing else changed, else a newer one (YYYYMMDDnn, always increasing),
// so BIND reloads it.
func WithSerial(rendered, live string, now time.Time) string {
	set := func(n uint64) string {
		return serialRe.ReplaceAllString(rendered, "${1}"+strconv.FormatUint(n, 10)+"${3}")
	}
	base, _ := strconv.ParseUint(now.UTC().Format("20060102")+"01", 10, 64)
	m := serialRe.FindStringSubmatch(live)
	if m == nil {
		return set(base)
	}
	old, err := strconv.ParseUint(m[2], 10, 32)
	if err != nil {
		return set(base)
	}
	if set(old) == live {
		return live
	}
	if old+1 > base {
		base = old + 1
	}
	if base > 4294967295 {
		base = 1 // RFC 1982 wrap
	}
	return set(base)
}

// bindIMSClients are the EasyIMS addresses BIND answers on the IMS-facing
// address: EasyIMS's peers (IMSPeers) and its DNS server, which forwards
// the core's epc/5gc zones here.
func bindIMSClients(s Site) []string {
	out := IMSPeers(s)
	if a, ok := parseV4(s.IMS.DNS); ok && imsOn(s) && !slices.Contains(out, a.String()) {
		out = append(out, a.String())
	}
	return out
}

func renderBindOptions(s Site) string {
	var b strings.Builder
	b.WriteString(`// BIND options. Managed by EasyOpen5GS: rendered from the core plan. Your
// edits are kept: the next core deployment merges them into its new rendering.
//
`)
	if servers := EasyDNSServers(s); len(servers) > 0 {
		fmt.Fprintf(&b, `// DNS mode easydns: the EasyDNS servers this core owns are the only
// authoritative servers of the core's zones. BIND is a forward-only cache
// for this host alone (127.0.0.1 and ::1): systemd-resolved sends it the
// core's 3GPP zones (%s), and it asks
// the EasyDNS name servers (ns1, ns2) for them. It holds no zone and answers
// nobody else.
options {
	directory "/var/cache/bind";
	listen-on port 53 { 127.0.0.1; };
	listen-on-v6 port 53 { ::1; };
	allow-query { localhost; };
	allow-transfer { none; };
	// Recursion for this host only, answered from the EasyDNS servers.
	recursion yes;
	allow-recursion { localhost; };
	forward only;
	forwarders { %s; };
	// 3gppnetwork.org names are private to the operator: there is no public
	// trust chain to validate them against.
	dnssec-validation no;
	version none;
	minimal-responses yes;
};
`, ResolvedDropIn, strings.Join(servers, "; "))
		return b.String()
	}
	clients := DNSClients(s)
	dnsAddr := DNSAddress(s)
	if x := IMSDNSAddress(s); x != "" {
		peers := bindIMSClients(s)
		acl := "none; "
		if len(peers) > 0 {
			acl = strings.Join(peers, "; ") + "; "
		}
		where := "the core's IMS-facing address\n// " + x + " (network.l2.ims_facing), so EasyIMS can forward the core's epc and 5gc\n// zones here and resolve the PCRF and SCP names."
		what := "the IMS-facing address"
		if PerNFL2(s) != nil {
			where = "BIND's own address\n// " + x + " (network.l2.per_nf.dns_address, a host address like the NFs'), so EasyIMS can forward the core's epc and 5gc zones\n// here and resolve the PCRF and SCP names."
			what = "BIND's own address"
		} else if OwnAddresses(s) {
			where = "BIND's own service address\n// " + x + " (network.l3.dns_address: a /32 on " + DummyName(DummyDNS) + ", advertised into OSPF\n// like the NF /32s), so EasyIMS can forward the core's epc and 5gc zones\n// here and resolve the PCRF and SCP names."
			what = "BIND's service address"
		}
		fmt.Fprintf(&b, `// BIND answers this host (127.0.0.1 and ::1): systemd-resolved sends it the
// core's 3GPP zones (%s), and every Open5GS and
// freeDiameter file names its peers from them. Other names keep the host's
// own DNS servers. It also answers EasyIMS on %s
//
// acl "easyims": EasyIMS's addresses (its P-CSCF, Rx, DNS and the other
// sources it declared). Only they, and this host, may ask; the firewall
// opens UDP and TCP 53 on %s to the same addresses.
acl "easyims" { %s};

options {
	directory "/var/cache/bind";
	// listen-on: the loopback for this host, and %s for
	// EasyIMS (port 53, UDP and TCP).
	listen-on port 53 { 127.0.0.1; %s; };
	listen-on-v6 port 53 { ::1; };
	// allow-query: this host and EasyIMS. EasyIMS gets authoritative answers
	// for the core's own zones only (no recursion for it, below).
	allow-query { localhost; easyims; };
	// allow-transfer none: nobody copies the zones (EasyIMS forwards).
	allow-transfer { none; };
`, ResolvedDropIn, where, x, acl, what, x)
		if len(clients) > 0 {
			t := b.String()
			t = strings.Replace(t, "allow-query { localhost; easyims; };", "allow-query { localhost; easyims; clients; };", 1)
			t = strings.Replace(t, "\noptions {", "\n"+clientsACL(x, clients)+"\noptions {", 1)
			b.Reset()
			b.WriteString(t)
		}
	} else if len(clients) > 0 {
		fmt.Fprintf(&b, `// BIND answers this host (127.0.0.1 and ::1): systemd-resolved sends it the
// core's 3GPP zones (%s), and every Open5GS and
// freeDiameter file names its peers from them. It also answers its DNS
// clients on %s.
`, ResolvedDropIn, dnsAddr)
		b.WriteString(clientsACL(dnsAddr, clients))
		fmt.Fprintf(&b, `
options {
	directory "/var/cache/bind";
	listen-on port 53 { 127.0.0.1; %s; };
	listen-on-v6 port 53 { ::1; };
	// allow-query: this host and the DNS clients.
	allow-query { localhost; clients; };
	allow-transfer { none; };
`, dnsAddr)
	} else {
		b.WriteString(`// BIND answers this host only (127.0.0.1 and ::1): systemd-resolved sends it
// the core's 3GPP zones (` + ResolvedDropIn + `), and
// every Open5GS and freeDiameter file names its peers from them. Other names
// keep the host's own DNS servers.
options {
	directory "/var/cache/bind";
	listen-on port 53 { 127.0.0.1; };
	listen-on-v6 port 53 { ::1; };
	allow-query { localhost; };
	allow-transfer { none; };
`)
	}
	if len(clients) > 0 {
		b.WriteString(`	// Recursion is on for this host and the DNS clients: they resolve any
	// name through BIND (and the IMS domain follows its delegation to
	// EasyIMS's DNS, named.conf.local). EasyIMS gets no recursion.
	recursion yes;
	allow-recursion { localhost; clients; };
`)
	} else if imsForwarder(s) != "" {
		b.WriteString(`	// Recursion is on for this host only, to follow the delegation of the
	// IMS domain to EasyIMS's DNS (named.conf.local).
	recursion yes;
	allow-recursion { localhost; };
`)
	} else {
		b.WriteString(`	// Authoritative only: BIND serves its own zones and resolves nothing else.
	recursion no;
`)
	}
	b.WriteString(`	// 3gppnetwork.org names are private to the operator: there is no public
	// trust chain to validate them against.
	dnssec-validation no;
	version none;
	minimal-responses yes;
};

// BIND's statistics for the Prometheus BIND exporter (this host only).
statistics-channels {
	inet 127.0.0.1 port 8053 allow { 127.0.0.1; };
};
`)
	return b.String()
}

// clientsACL is the "clients" ACL: the networks that may ask BIND on x and
// have it resolve any name. The firewall opens DNS on x to everyone (phones'
// Wi-Fi networks are not known to it); this ACL restricts the sources.
func clientsACL(x string, clients []string) string {
	return fmt.Sprintf(`//
// acl "clients": the networks that may ask BIND on %s and have it resolve
// any name: the plan's DNS clients (dns.clients) and the UE pool of every DNN
// that hands out %s. The firewall opens UDP and TCP 53 on %s to every
// address; this ACL is what restricts the sources.
acl "clients" { %s; };
`, x, x, x, strings.Join(clients, "; "))
}

func renderBindLocal(s Site) string {
	var b strings.Builder
	if EasyDNSMode(s) {
		b.WriteString("// Managed by EasyOpen5GS: rendered from the core plan (DNS mode easydns).\n")
		b.WriteString("// No zones: the EasyDNS servers this core owns serve them all (the DNS page's\n")
		b.WriteString("// Records tab), and BIND forwards this host's lookups to them.\n")
		return b.String()
	}
	b.WriteString("// Zones served by EasyOpen5GS. Managed by EasyOpen5GS: rendered from the core\n")
	b.WriteString("// plan. Your edits are kept: the next core deployment merges them into its new\n// rendering.\n")
	for _, z := range zones(s) {
		if isParentZone(s, z) {
			// No forwarders: names under the ims delegation are asked of
			// EasyIMS's DNS itself.
			fmt.Fprintf(&b, "// %s delegates its ims subdomain to EasyIMS's DNS.\n", z)
			fmt.Fprintf(&b, "zone \"%s\" {\n\ttype primary;\n\tfile \"%s\";\n\tallow-update { none; };\n\tforwarders { };\n};\n", z, zonePath(z))
			continue
		}
		fmt.Fprintf(&b, "zone \"%s\" {\n\ttype primary;\n\tfile \"%s\";\n\tallow-update { none; };\n};\n", z, zonePath(z))
	}
	for _, z := range ownZones(s) {
		fmt.Fprintf(&b, "// %s: a local record of the core plan.\n", z)
		fmt.Fprintf(&b, "zone \"%s\" {\n\ttype primary;\n\tfile \"%s\";\n\tallow-update { none; };\n};\n", z, zonePath(z))
	}
	return b.String()
}

func renderResolvedDropIn(s Site) string {
	var doms []string
	for _, z := range routedZones(s) {
		doms = append(doms, "~"+z)
	}
	if EasyDNSMode(s) {
		return fmt.Sprintf(`# Managed by EasyOpen5GS: rendered from the core plan (DNS mode easydns).
# Lookups of the core's 3GPP zones go to the local BIND, a forward-only
# cache that asks the EasyDNS servers this core owns; every other name uses
# this host's DNS servers as before.
[Resolve]
DNS=%s
Domains=%s
`, dnsListen, strings.Join(doms, " "))
	}
	return fmt.Sprintf(`# Managed by EasyOpen5GS: rendered from the core plan.
# Lookups of the core's 3GPP zones go to the local BIND; every other name
# uses this host's DNS servers as before.
[Resolve]
DNS=%s
Domains=%s
`, dnsListen, strings.Join(doms, " "))
}

func renderNFDropIn(nf string) string {
	return fmt.Sprintf(`# Managed by EasyOpen5GS. The %s resolves its own and its peers' 3GPP
# names (TS 23.003) through the local BIND when it starts, and stops if one
# doesn't resolve: start it once BIND answers (%s).
[Unit]
Wants=%s %s
After=%s %s %s
`, strings.ToUpper(nf), DNSReadyUnit, DNSUnit, DNSReadyUnit, DNSUnit, ResolvedUnit, DNSReadyUnit)
}

// renderDNSReady is the boot gate: a oneshot that waits until the host
// resolver answers a core name through BIND (named's start-up is not its
// readiness: zones load after it). The NFs want it, not require it: if
// BIND never answers they start anyway and restart until it does.
func renderDNSReady() string {
	return fmt.Sprintf(`# `+DNSReadyMarker+`.
# Waits until the core's names (%s) resolve through BIND before the NFs start.
[Unit]
Description=EasyOpen5GS: wait until BIND answers the core's names
Wants=%s
After=%s %s
Before=open5gs-nrfd.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/bin/sh -c 'for n in $$(cat %s); do i=0; until getent ahostsv4 "$$n" >/dev/null; do i=$$((i+1)); if [ $$i -ge 120 ]; then echo "$$n does not resolve" >&2; exit 1; fi; sleep 0.5; done; done'
TimeoutStartSec=90

[Install]
WantedBy=multi-user.target
`, DNSReadyNames, DNSUnit, DNSUnit, ResolvedUnit, DNSReadyNames)
}

// renderReadyNames lists the names the NFs resolve when they start: each
// NF's own and its listeners' (one per line).
func renderReadyNames(s Site) string {
	var b strings.Builder
	seen := map[string]bool{}
	for _, nf := range EnabledNFs(s.CoreType) {
		for _, sp := range nfListeners[nf] {
			if !sp.when(s.CoreType) {
				continue
			}
			if n := NameOf(s, nf, sp.role); !seen[n] {
				seen[n] = true
				b.WriteString(n + "\n")
			}
		}
	}
	return b.String()
}

// dnsFiles renders the BIND configuration, its zones, the resolver
// routing and the NFs' start-order drop-ins.
func dnsFiles(s Site, m addrMap) []File {
	recs := names(s, m)
	bindUnits := []string{DNSUnit}
	files := []File{
		{Path: BindOptionsPath, Content: renderBindOptions(s), Mode: 0o644, Units: bindUnits},
		{Path: BindLocalPath, Content: renderBindLocal(s), Mode: 0o644, Units: bindUnits},
	}
	// In easydns mode BIND holds no zone: EasyDNS is the only
	// authoritative server of the core's zones.
	for _, z := range append(slices.Clone(zones(s)), ownZones(s)...) {
		if EasyDNSMode(s) {
			break
		}
		files = append(files, File{Path: zonePath(z), Content: renderZone(s, z, recs), Mode: 0o644, Units: bindUnits})
	}
	files = append(files, File{Path: ResolvedDropIn, Content: renderResolvedDropIn(s), Mode: 0o644, Units: []string{ResolvedUnit}})
	files = append(files, File{Path: DNSReadyNames, Content: renderReadyNames(s), Mode: 0o644, Units: []string{DNSReadyUnit}})
	if !Build.PackagedReadiness {
		files = append(files, File{Path: DNSReadyPath, Content: renderDNSReady(), Mode: 0o644, Units: []string{DNSReadyUnit}})
	}
	for _, nf := range EnabledNFs(s.CoreType) {
		files = append(files, File{Path: nfDropIn(nf), Content: renderNFDropIn(nf), Mode: 0o644, Units: []string{Unit(nf)}})
	}
	return files
}
