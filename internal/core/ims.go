package core

import (
	"encoding/json"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// Next to EasyIMS: the IMS sub-document (Site.IMS) and what it adds to the
// rest of the plan while it is on. It never changes the saved site's other
// parts; the effective values are derived where they are used.

// DefaultIMSDNN is the IMS data network's usual name; XCAPDNN the one
// phones open for Ut (supplementary services over XCAP).
const (
	DefaultIMSDNN = "ims"
	XCAPDNN       = "xcap"
	// IMSMTU is the IMS DNN's MTU (voice over a tunnel in a tunnel).
	IMSMTU = 1380
	// DNN purposes (DNN.Purpose).
	DNNPurposeIMS = "ims"
	DNNPurposeUt  = "ut"
)

// DNNPurposes maps each DNN of s to its purpose ("" for data, "ims", "ut"):
// what subscriber sessions on it default to.
func DNNPurposes(s Site) map[string]string {
	s = s.Clone()
	Normalize(&s)
	out := map[string]string{}
	for _, d := range s.DNNs {
		out[d.Name] = d.Purpose
	}
	return out
}

// imsOn reports whether the IMS sub-document applies.
func imsOn(s Site) bool { return s.IMS.Enabled }

// pcscfOf is the P-CSCF list a DNN hands to UEs: the IMS sub-document's
// for the IMS DNN while it is on, else the DNN's own.
func pcscfOf(s Site, d DNN) []string {
	if imsOn(s) && strings.EqualFold(d.Name, s.IMS.DNN) {
		return s.IMS.PCSCF
	}
	return d.PCSCF
}

// rxPeer reports whether the PCRF peers with the P-CSCF on Rx.
func rxPeer(s Site) bool {
	return imsOn(s) && s.IMS.PCSCFIdentity != "" && (s.IMS.PCSCFAddress != "" || s.IMS.DNS != "") && has4G(s.CoreType)
}

// IMSPeers are EasyIMS's addresses the core's firewall lets in (Rx and
// N5): the P-CSCF addresses and its Rx address, while the IMS sub-document
// is on.
func IMSPeers(s Site) []string {
	if !imsOn(s) {
		return nil
	}
	var out []string
	cands := append(slices.Clone(s.IMS.PCSCF), s.IMS.PCSCFAddress)
	if aaaPeer(s) {
		for _, a := range s.IMS.AAAPeers {
			cands = append(cands, a.Address)
		}
	}
	if s.IMS.ShareMetrics && s.IMS.BGP != nil {
		cands = append(cands, s.IMS.BGP.Address)
	}
	// EasyIMS's DNS asks this core's BIND for the epc/5gc zones.
	cands = append(cands, s.IMS.DNS)
	cands = append(cands, s.IMS.Sources...)
	for _, a := range cands {
		if _, ok := parseV4(a); ok && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// IMSOpens reports whether EasyIMS's peers reach an NF's role: the PCRF's
// Diameter (Rx), with N5 the SCP's and PCF's SBI, with an AAA server the
// HSS's and SMF's Diameter (VoWiFi), and the metrics EasyIMS reads.
func IMSOpens(s Site, nf, role string) bool {
	if !imsOn(s) {
		return false
	}
	switch {
	case nf == "pcrf" && role == "diameter":
		return rxPeer(s)
	case (nf == "scp" || nf == "pcf") && role == "sbi":
		return s.IMS.N5 && has5G(s.CoreType)
	case (nf == "hss" || nf == "smf") && role == "diameter":
		return aaaPeer(s)
	case role == "metrics":
		return imsMetrics(s, nf)
	}
	return false
}

// imsForwarder is EasyIMS's DNS when BIND forwards the IMS domain to it.
func imsForwarder(s Site) string {
	if imsOn(s) {
		return s.IMS.DNS
	}
	return ""
}

// bgpPeer is one BGP neighbor with the plan field it comes from.
type bgpPeer struct {
	field string
	n     BGPNeighbor
}

// bgpPeers are the effective BGP neighbors: the site's, then EasyIMS's
// (the IMS sub-document's, while it is on and not already listed).
func bgpPeers(s Site) []bgpPeer {
	var out []bgpPeer
	if s.BGP != nil {
		for i, n := range s.BGP.Neighbors {
			out = append(out, bgpPeer{field: "bgp.neighbors[" + strconv.Itoa(i) + "]", n: n})
		}
	}
	for i, n := range s.DNS.BGP {
		if !slices.ContainsFunc(out, func(p bgpPeer) bool { return p.n.Address == n.Address }) {
			if n.Description == "" {
				n.Description = "EasyDNS"
			}
			out = append(out, bgpPeer{field: "dns.bgp[" + strconv.Itoa(i) + "]", n: n})
		}
	}
	if imsOn(s) && s.IMS.BGP != nil {
		n := *s.IMS.BGP
		if !slices.ContainsFunc(out, func(p bgpPeer) bool { return p.n.Address == n.Address }) {
			if n.Description == "" {
				n.Description = "EasyIMS"
			}
			out = append(out, bgpPeer{field: "ims.bgp", n: n})
		}
	}
	return out
}

// EffectiveBGP is the BGP speaker a site runs: site.bgp with EasyIMS added
// as a neighbor, or, when site.bgp is off and EasyIMS is a neighbor, a
// speaker with the default local AS. nil: no BGP.
func EffectiveBGP(s Site) *BGP {
	peers := bgpPeers(s)
	if s.BGP == nil && len(peers) == 0 {
		return nil
	}
	b := &BGP{ASN: DefaultCoreASN}
	if s.BGP != nil {
		b.ASN = s.BGP.ASN
	}
	for _, p := range peers {
		b.Neighbors = append(b.Neighbors, p.n)
	}
	return b
}

// IMSDefaults is the IMS sub-document a site starts from when EasyIMS is
// added: on, the ims DNN, EasyIMS's P-CSCF identity and Rx port, and
// EasyIMS as a BGP neighbor (AS 65010, BFD) whose address is still to be
// given. Addresses are never guessed.
func IMSDefaults(s Site) IMS {
	s = s.Clone()
	Normalize(&s)
	return IMS{
		Enabled: true, DNN: DefaultIMSDNN, PCSCF: []string{}, N5: has5G(s.CoreType), XCAP: true, ShareMetrics: true, Networks: []string{},
		Sources: []string{}, AAAPeers: []AAAPeer{},
		PCSCFIdentity: "pcscf." + ZoneIMS(s), PCSCFPort: DefaultPCSCFPort,
		BGP: &BGPNeighbor{RemoteASN: DefaultEasyIMSASN, BFD: true, Description: "EasyIMS"},
	}
}

// imsPoolCandidates are the UE pools offered to a new IMS DNN, in order.
var imsPoolCandidates = func() []netip.Prefix {
	var out []netip.Prefix
	for i := 46; i < 64; i++ {
		out = append(out, netip.PrefixFrom(netip.AddrFrom4([4]byte{10, byte(i), 0, 0}), 16))
	}
	return out
}()

// IMSDNN is a DNN added for the IMS when the site lacks it: the first free
// pool from 10.46.0.0/16 on, announced over BGP (the IMS reaches its UEs by
// their own addresses). The ims DNN is not NATed, has MTU 1380 and
// EasyIMS's DNS (else the first DNN's); the xcap DNN (Ut, to EasyIMS's
// XCAP server) is not NATed either, with the first DNN's MTU.
func IMSDNN(s Site, name string) DNN {
	if name == "" {
		name = DefaultIMSDNN
	}
	d := DNN{Name: name, DNS: slices.Clone(DefaultDNS), MTU: IMSMTU, NAT: false, Announce: true}
	if len(s.DNNs) > 0 {
		d.DNS = slices.Clone(s.DNNs[0].DNS)
	}
	if s.IMS.DNS != "" {
		d.DNS = []string{s.IMS.DNS}
	}
	if strings.EqualFold(name, XCAPDNN) {
		// Ut only reaches EasyIMS's XCAP server: routed, not NATed.
		d.MTU = DefaultMTU
		if len(s.DNNs) > 0 {
			d.MTU = s.DNNs[0].MTU
		}
	}
	for _, c := range imsPoolCandidates {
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

// ApplyIMS sets the site's IMS sub-document. When it is on and names a DNN
// the site lacks, that DNN is added (IMSDNN). It reports whether it added
// one.
//
// Turning it on makes the IMS (and xcap) DNNs routed: not NATed, announced.
// Linking EasyIMS (turning it on with a BGP neighbor) announces every
// DNN's pool to it, NAT or not: NAT applies only toward the internet, never
// toward EasyIMS (natExempt).
func ApplyIMS(s *Site, ims IMS) bool {
	turningOn := !s.IMS.Enabled && ims.Enabled
	linking := turningOn && ims.BGP != nil
	if ims.EPDG == "" {
		ims.EPDG = s.IMS.EPDG // EasyIMS does not send the ePDG address: keep the operator's
	}
	s.IMS = ims
	Normalize(s)
	if !s.IMS.Enabled {
		return false
	}
	added := false
	want := []string{s.IMS.DNN}
	if s.IMS.XCAP {
		want = append(want, XCAPDNN)
	}
	for _, name := range want {
		if !slices.ContainsFunc(s.DNNs, func(d DNN) bool { return strings.EqualFold(d.Name, name) }) {
			s.DNNs = append(s.DNNs, IMSDNN(*s, name))
			added = true
		}
	}
	for i := range s.DNNs {
		d := &s.DNNs[i]
		// The Wi-Fi pool is never announced: EasyIMS does not need to reach
		// trusted Wi-Fi phones (VoWiFi goes through the ePDG).
		if linking && d.Purpose != DNNPurposeWifi {
			d.Announce = true
		}
		// EasyIMS reaches the ims and xcap UEs by their own addresses.
		if turningOn && slices.ContainsFunc(want, func(n string) bool { return strings.EqualFold(n, d.Name) }) {
			d.NAT, d.Announce = false, true
		}
	}
	Normalize(s)
	return added
}

// natExempt are the destinations UE traffic reaches without NAT: EasyIMS's
// addresses and prefixes, while the IMS sub-document is on.
func natExempt(s Site) []string {
	if !imsOn(s) {
		return nil
	}
	var out []string
	add := func(x string) {
		if p, ok := parseV4Prefix(x); ok {
			x = p.String()
		} else if a, ok := parseV4(x); ok {
			x = a.String() + "/32"
		} else {
			return
		}
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	for _, a := range IMSPeers(s) {
		add(a)
	}
	add(s.IMS.DNS)
	if s.IMS.BGP != nil {
		add(s.IMS.BGP.Address)
	}
	for _, n := range s.IMS.Networks {
		add(n)
	}
	return out
}

// imsMetricsNFs are the NFs whose metrics EasyIMS reads (packet core status).
var imsMetricsNFs = []string{"mme", "amf", "smf", "upf", "pcf"}

// imsMetrics reports whether nf's metrics listen on its service address
// for EasyIMS (L3 only: in L2 the NF addresses are host-local).
func imsMetrics(s Site, nf string) bool {
	return imsOn(s) && s.IMS.ShareMetrics && OwnAddresses(s) && slices.Contains(imsMetricsNFs, nf)
}

// aaaPeer reports whether the HSS and SMF peer with the ePDG's AAA server.
func aaaPeer(s Site) bool {
	return imsOn(s) && len(AAAPeersOf(s)) > 0 && has4G(s.CoreType)
}

// AAAPeersOf are the usable AAA peers (identity and address given), with
// the default port filled in.
func AAAPeersOf(s Site) []AAAPeer {
	var out []AAAPeer
	for _, a := range s.IMS.AAAPeers {
		if a.Identity == "" || a.Address == "" {
			continue
		}
		if a.Port == 0 {
			a.Port = rolePorts["diameter"]
		}
		out = append(out, a)
	}
	return out
}

// UnmarshalJSON reads the IMS sub-document, including plans stored before
// the field names settled (metrics, smsc, aaa_identity/aaa_address).
func (i *IMS) UnmarshalJSON(b []byte) error {
	type plain IMS
	var v struct {
		plain
		Metrics     *bool   `json:"metrics"`
		SMSC        *string `json:"smsc"`
		AAAIdentity string  `json:"aaa_identity"`
		AAAAddress  string  `json:"aaa_address"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*i = IMS(v.plain)
	if v.Metrics != nil && !i.ShareMetrics {
		i.ShareMetrics = *v.Metrics
	}
	if v.SMSC != nil && i.SMSOverIMS == "" {
		i.SMSOverIMS = *v.SMSC
	}
	if len(i.AAAPeers) == 0 && (v.AAAIdentity != "" || v.AAAAddress != "") {
		i.AAAPeers = []AAAPeer{{Identity: v.AAAIdentity, Address: v.AAAAddress}}
	}
	return nil
}

// IMSView is what EasyIMS needs to know to configure its side: the
// core's names (TS 23.003), its Rx and N5 entry points and its BGP speaker.
// Host-dependent parts (the address EasyIMS peers with) are filled by the
// caller.
type IMSView struct {
	// Realm is the core's Diameter realm (the PCRF's Destination-Realm).
	Realm string `json:"realm"`
	// PCRFIdentity and PCRFAddress are the Rx peer EasyIMS's P-CSCF
	// connects to ("" when the core has no PCRF). The address is the
	// PCRF's Diameter listener: in L2 mode it is host-local, and the PCRF
	// connects out to the P-CSCF instead.
	PCRFIdentity string `json:"pcrf_identity"`
	PCRFAddress  string `json:"pcrf_address"`
	PCRFPort     int    `json:"pcrf_port"`
	// PCRFReachable is false when the PCRF listens on a loopback (L2).
	PCRFReachable bool `json:"pcrf_reachable"`
	// Domain5GC, SCP and PCF: the N5 path (EasyIMS's P-CSCF to the PCF via
	// the SCP), "" without 5G.
	Domain5GC  string `json:"domain_5gc"`
	SCPName    string `json:"scp_name"`
	SCPAddress string `json:"scp_address"`
	PCFName    string `json:"pcf_name"`
	PCFAddress string `json:"pcf_address"`
	// SCPReachable is false when the SCP listens only on a loopback (L2
	// without an IMS-facing address).
	SCPReachable bool `json:"scp_reachable"`
	// DNSAddress is where EasyIMS asks this core's BIND for the epc/5gc
	// zones: the IMS-facing address in L2, BIND's own /32 in L3
	// (IMSDNSAddress); "" when BIND answers this host only.
	DNSAddress string `json:"dns_address"`
	// LocalASN is the core's BGP AS (0: BGP off); Announced are the UE
	// pools it announces.
	LocalASN  uint32   `json:"local_asn"`
	Announced []string `json:"announced"`
	// IMSDomain is the IMS home domain BIND forwards to EasyIMS.
	IMSDomain string `json:"ims_domain"`
	// EPDGNeeds is what the external ePDG and its AAA must reach (S2b GTP-C
	// and GTP-U, SWx and S6b Diameter, DNS), with the address, port and who
	// the firewall lets in; "reachable" is false for a host-local listener
	// (the older L2 plan). Empty without an ePDG.
	EPDGNeeds []EPDGNeed `json:"epdg_needs" required:"false" doc:"What the ePDG and its AAA servers must reach (S2b GTP-C and GTP-U, SWx and S6b Diameter, DNS): the address, port, who the firewall lets in, and whether it is reachable from another host (not in the older L2 plan). Empty without an ePDG"`
}

// IMSFacingAddress is the L2 IMS-facing address (network.l2.ims_facing,
// without its prefix) while the EasyIMS settings are on: the PCRF's
// Diameter, the SCP's SBI and BIND also listen there. "" otherwise (L3, no
// such address, or IMS off).
func IMSFacingAddress(s Site) string {
	if !imsOn(s) || s.Network.Mode != ModeL2 || s.Network.L2 == nil || s.Network.L2.IMSFacing == nil || s.Network.L2.PerNF != nil {
		return ""
	}
	if p, ok := parseV4Prefix(s.Network.L2.IMSFacing.Address); ok {
		return p.Addr().String()
	}
	return ""
}

// DNSServiceAddress is BIND's L3 /32 (network.l3.dns_address, set by
// Normalize): on the dummy interface and advertised into OSPF whether or
// not the IMS settings are on. "" in L2 or without a valid address.
func DNSServiceAddress(s Site) string {
	if !OwnAddresses(s) {
		return ""
	}
	if _, d := nfAddressPlan(s); d != "" {
		if a, ok := parseV4(d); ok {
			return a.String()
		}
	}
	return ""
}

// NTPServiceAddress is the NTP service address (network.l3.ntp_address, or
// network.l2.per_nf.ntp_address): chrony serves the time there to the
// RAN's base stations; in L3 it is a /32 on dummy-ntp advertised into OSPF,
// in L2 an address on the per-NF interface. "" when the plan has none (or
// in the older L2 plan, which has no addresses of its own).
func NTPServiceAddress(s Site) string {
	if !OwnAddresses(s) {
		return ""
	}
	if a, ok := parseV4(ntpAddressPlan(s)); ok {
		return a.String()
	}
	return ""
}

// IMSDNSAddress is where EasyIMS asks this core's BIND for the epc/5gc
// zones while the IMS settings are on: the IMS-facing address in L2, BIND's
// own /32 in L3. BIND listens there with the "easyims" ACL and the
// firewall opens DNS on it to EasyIMS's addresses. "" otherwise (BIND
// answers this host only).
func IMSDNSAddress(s Site) string {
	if !imsOn(s) {
		return ""
	}
	if x := IMSFacingAddress(s); x != "" {
		return x
	}
	return DNSServiceAddress(s)
}

// IMSViewOf describes a site to EasyIMS.
func IMSViewOf(s Site) IMSView {
	s = s.Clone()
	Normalize(&s)
	m := newAddrMap(s)
	v := IMSView{Realm: ZoneEPC(s), IMSDomain: ZoneIMS(s), Announced: []string{}, EPDGNeeds: []EPDGNeed{}}
	if n := EPDGNeeds(s); n != nil {
		v.EPDGNeeds = n
	}
	nfs := EnabledNFs(s.CoreType)
	if slices.Contains(nfs, "pcrf") {
		v.PCRFIdentity = DiameterIdentity(s, "pcrf")
		v.PCRFAddress, _ = m.addr("pcrf", "diameter")
		v.PCRFPort = rolePorts["diameter"]
		if a, err := netip.ParseAddr(v.PCRFAddress); err == nil {
			v.PCRFReachable = !a.IsLoopback()
		}
	}
	if has5G(s.CoreType) {
		v.Domain5GC = Zone5GC(s)
		v.SCPName = NameOf(s, "scp", "sbi")
		v.SCPAddress, _ = m.addr("scp", "sbi")
		v.PCFName = NameOf(s, "pcf", "sbi")
		v.PCFAddress, _ = m.addr("pcf", "sbi")
		if a, err := netip.ParseAddr(v.SCPAddress); err == nil {
			v.SCPReachable = !a.IsLoopback()
		}
	}
	// L2: EasyIMS reaches the PCRF, the SCP and BIND on the IMS-facing
	// address (they also listen there).
	if x := IMSFacingAddress(s); x != "" {
		if v.PCRFIdentity != "" {
			v.PCRFAddress, v.PCRFReachable = x, true
		}
		if v.SCPName != "" {
			v.SCPAddress, v.SCPReachable = x, true
		}
	}
	// L2 or L3: BIND answers EasyIMS there.
	v.DNSAddress = IMSDNSAddress(s)
	if b := EffectiveBGP(s); b != nil {
		v.LocalASN = b.ASN
	}
	if bi := bgpIntent(s); bi != nil {
		v.Announced = bi.Announce
	}
	return v
}
