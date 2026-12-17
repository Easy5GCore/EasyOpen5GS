package link

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"github.com/paulmataruso/easyopen5gs/internal/core"
)

// FieldError is one validation finding on the IMS manifest: Location is a
// JSON path into it (body.pcscf.ipv4[0]).
type FieldError struct {
	Location string `json:"location" example:"body.pcscf.ipv4[0]"`
	Message  string `json:"message"`
	Value    any    `json:"value,omitempty"`
}

// Warning is a non-blocking finding (the manifest asks for something v1
// doesn't do, or the core filled something in).
type Warning struct {
	Code     string `json:"code" example:"link.qos_profile_unsupported"`
	Location string `json:"location,omitempty"`
	Message  string `json:"message"`
}

var (
	reDNN  = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]{0,61}[a-z0-9])?$`)
	reFQDN = regexp.MustCompile(`^(?i)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	reRef  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
)

// standard5QIs are the 5QIs the PCF knows (TS 23.501 table 5.7.4-1).
var standard5QIs = []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 65, 66, 67, 69, 70, 79, 80, 82, 83, 84, 85}

// usableV4 reports whether a is a unicast IPv4 host address.
func usableV4(a string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(strings.TrimSpace(a))
	if err != nil || !ip.Is4() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() ||
		ip == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return netip.Addr{}, false
	}
	return ip, true
}

// Validate checks an IMS manifest against the core's plan (§4.2 of the
// link design). errs block; warns are kept with the plan.
func Validate(m IMSManifest, s core.Site) (errs []FieldError, warns []Warning) {
	add := func(loc, msg string, v any) {
		errs = append(errs, FieldError{Location: "body." + loc, Message: msg, Value: v})
	}
	warn := func(code, loc, msg string) {
		warns = append(warns, Warning{Code: code, Location: "body." + loc, Message: msg})
	}
	var reserved []netip.Prefix // the core's UE pools: no EasyIMS address may be inside one
	for _, d := range s.DNNs {
		if p, err := netip.ParsePrefix(d.Subnet); err == nil {
			reserved = append(reserved, p.Masked())
		}
	}
	if l3 := s.Network.L3; s.Network.Mode == core.ModeL3 && l3 != nil {
		if p, err := netip.ParsePrefix(l3.Block); err == nil {
			reserved = append(reserved, p.Masked())
		}
	}
	addr := func(loc, a string) {
		ip, ok := usableV4(a)
		if !ok {
			add(loc, fmt.Sprintf("%q is not a unicast IPv4 host address", a), a)
			return
		}
		for _, p := range reserved {
			if p.Contains(ip) {
				add(loc, fmt.Sprintf("%s is inside the core's %s (a UE pool or the service block)", a, p), a)
				return
			}
		}
	}
	if m.SchemaVer != SchemaVersion {
		add("schema", fmt.Sprintf("schema %d is not supported (this core speaks %d)", m.SchemaVer, SchemaVersion), m.SchemaVer)
	}
	if m.InstanceID == "" {
		add("instance_id", "the instance ID is required", nil)
	}
	if !reFQDN.MatchString(m.IMSDomain) {
		add("ims_domain", "the IMS domain must be a host name", m.IMSDomain)
	} else if want := core.ZoneIMS(s); !strings.EqualFold(m.IMSDomain, want) {
		warn("link.ims_domain_override", "ims_domain", fmt.Sprintf("v1 delegates %s; an overridden IMS domain (%s) is not delegated", want, m.IMSDomain))
	}
	if n := len(m.PCSCF.IPv4); n < 1 || n > 4 {
		add("pcscf.ipv4", "give 1 to 4 P-CSCF addresses", nil)
	}
	for i, a := range m.PCSCF.IPv4 {
		addr(fmt.Sprintf("pcscf.ipv4[%d]", i), a)
	}
	if len(m.PCSCF.IPv6) > 0 {
		warn("link.ipv6_unsupported", "pcscf.ipv6", "IPv6 P-CSCF addresses are not handed out in v1")
	}
	id := strings.ToLower(strings.TrimSuffix(m.PCSCF.Identity, "."))
	if m.Rx.Enabled || id != "" {
		if !reFQDN.MatchString(id) {
			add("pcscf.identity", "the P-CSCF's Diameter identity must be a host name", m.PCSCF.Identity)
		} else if !strings.HasSuffix(id, "."+strings.ToLower(m.IMSDomain)) && id != strings.ToLower(m.IMSDomain) {
			add("pcscf.identity", "the P-CSCF's identity must be under the IMS domain", m.PCSCF.Identity)
		}
	}
	if m.Rx.Enabled {
		addr("rx.address", m.Rx.Address)
		if m.Rx.Port < 1 || m.Rx.Port > 65535 {
			add("rx.port", "port 1-65535", m.Rx.Port)
		}
	}
	if m.N5.Enabled {
		addr("n5.notify_address", m.N5.NotifyAddress)
		if m.N5.NotifyPort != 0 && (m.N5.NotifyPort < 1 || m.N5.NotifyPort > 65535) {
			add("n5.notify_port", "port 1-65535", m.N5.NotifyPort)
		}
	}
	if len(m.DNS.Servers) == 0 {
		add("dns.servers", "give EasyIMS's DNS (the IMS zones are delegated to it)", nil)
	}
	for i, a := range m.DNS.Servers {
		addr(fmt.Sprintf("dns.servers[%d]", i), a)
	}
	if len(m.DNS.Servers) > 1 {
		warn("link.dns_first_only", "dns.servers", "v1 delegates the IMS zones to the first DNS server only")
	}
	if m.DNS.UEResolver != "" {
		addr("dns.ue_resolver", m.DNS.UEResolver)
	}
	if m.DNS.Delegation == "forward" {
		warn("link.dns_forward_unsupported", "dns.delegation", "v1 delegates the IMS zones by NS records; forward is not supported yet")
	}
	refs := map[string]bool{}
	for i, q := range m.N5QoSProfiles {
		loc := fmt.Sprintf("n5_qos_profiles[%d]", i)
		if !reRef.MatchString(q.Reference) || refs[q.Reference] {
			add(loc+".reference", "a unique reference of 1-64 letters, digits, '.', '_' or '-'", q.Reference)
		}
		refs[q.Reference] = true
		if !slices.Contains(standard5QIs, q.QoSIndex) {
			add(loc+".qos_index", "a standardized 5QI the PCF knows (1-9, 65-67, 69-70, 79-80, 82-85)", q.QoSIndex)
		}
		if q.Reference != "qosVoNR" || q.QoSIndex != 1 {
			warn("link.qos_profile_unsupported", loc, "v1 renders only qosVoNR (5QI 1) while N5 is on")
		}
	}
	if m.SMSC != nil && m.SMSC.Enabled {
		u := m.SMSC.SIPURI
		if !strings.HasPrefix(u, "sip:") && !strings.HasPrefix(u, "sips:") || strings.ContainsAny(u, " \"\n\r\t") || len(u) > 255 {
			add("smsc.sip_uri", "a sip: or sips: URI", u)
		} else {
			host := strings.SplitN(strings.SplitN(strings.TrimPrefix(strings.TrimPrefix(u, "sips:"), "sip:"), ";", 2)[0], ":", 2)[0]
			if at := strings.LastIndexByte(host, '@'); at >= 0 {
				host = host[at+1:]
			}
			if !strings.HasSuffix(strings.ToLower(host), "."+strings.ToLower(m.IMSDomain)) && !slices.Contains(m.Sources, host) {
				add("smsc.sip_uri", "the SMSC's host must be under the IMS domain or one of the sources", u)
			}
		}
	}
	if e := m.EPDG; e != nil {
		if len(e.AAA) > 4 {
			add("epdg.aaa", "at most 4 AAA servers", nil)
		}
		for i, a := range e.AAA {
			loc := fmt.Sprintf("epdg.aaa[%d]", i)
			if !reFQDN.MatchString(a.Identity) {
				add(loc+".identity", "the AAA server's Diameter identity must be a host name", a.Identity)
			}
			addr(loc+".address", a.Address)
			if a.Port < 0 || a.Port > 65535 {
				add(loc+".port", "port 1-65535 (0: 3868)", a.Port)
			}
		}
		if e.SWuAddress != "" {
			warn("link.epdg_name_unsupported", "epdg.swu_address", "v1 doesn't publish the ePDG's name; EasyIMS's DNS must serve it")
		}
		for i, a := range e.S2bSources {
			addr(fmt.Sprintf("epdg.s2b_sources[%d]", i), a)
		}
	}
	if m.BGP.ASN == 0 || m.BGP.ASN == 23456 {
		add("bgp.asn", "EasyIMS's AS number is required", m.BGP.ASN)
	} else if b := core.EffectiveBGP(s); b != nil && b.ASN == m.BGP.ASN {
		add("bgp.asn", "EasyIMS's AS must differ from the core's (no iBGP in v1)", m.BGP.ASN)
	} else if s.BGP == nil && m.BGP.ASN == core.DefaultCoreASN {
		add("bgp.asn", "EasyIMS's AS must differ from the core's (no iBGP in v1)", m.BGP.ASN)
	}
	addr("bgp.address", m.BGP.Address)
	if m.BGP.Multihop != 0 && (m.BGP.Multihop < 2 || m.BGP.Multihop > 255) {
		add("bgp.multihop", "0 (connected) or 2-255", m.BGP.Multihop)
	}
	if m.BGP.Multihop != 0 && m.BGP.UpdateSource == "" {
		add("bgp.update_source", "a multihop session needs the core's update source", nil)
	}
	purposes := map[string]bool{}
	for i, d := range m.DNNsRequested {
		loc := fmt.Sprintf("dnns_requested[%d]", i)
		if !reDNN.MatchString(d.Name) {
			add(loc+".name", "a DNN name: lower-case letters, digits, '.' and '-'", d.Name)
		}
		if d.Purpose != "ims" && d.Purpose != "ut" {
			add(loc+".purpose", "ims or ut", d.Purpose)
		} else if purposes[d.Purpose] {
			add(loc+".purpose", "at most one DNN per purpose", d.Purpose)
		}
		purposes[d.Purpose] = true
		if d.MTU != 0 && (d.MTU < 1280 || d.MTU > 1500) {
			add(loc+".mtu", "MTU 1280-1500", d.MTU)
		}
		if d.Purpose == "ut" && !strings.EqualFold(d.Name, core.XCAPDNN) {
			warn("link.ut_dnn_name", loc+".name", "v1 names the Ut DNN xcap")
		}
		if d.IPv6 {
			warn("link.ipv6_unsupported", loc+".ipv6", "IPv6 pools are not created in v1")
		}
		for _, q := range d.VoiceQCI {
			if q < 1 || q > 255 {
				add(loc+".voice_qci", "QCIs 1-255", q)
			}
		}
	}
	if !purposes["ims"] {
		add("dnns_requested", "request the ims DNN (purpose ims)", nil)
	}
	if len(m.Networks) > 8 {
		add("networks", "at most 8 prefixes", nil)
	}
	for i, n := range m.Networks {
		p, err := netip.ParsePrefix(n)
		if err != nil || !p.Addr().Is4() {
			add(fmt.Sprintf("networks[%d]", i), "an IPv4 prefix", n)
			continue
		}
		for _, r := range reserved {
			if r.Overlaps(p) {
				add(fmt.Sprintf("networks[%d]", i), fmt.Sprintf("overlaps the core's %s", r), n)
			}
		}
	}
	if m.ReceivePools != "" && m.ReceivePools != "all" && m.ReceivePools != "ims_only" {
		add("receive_pools", "all or ims_only", m.ReceivePools)
	}
	for i, a := range m.Sources {
		addr(fmt.Sprintf("sources[%d]", i), a)
	}
	if m.ReceivePools == "ims_only" {
		for _, d := range s.DNNs {
			if d.NAT && !d.Announce {
				warn("link.ims_only_nat", "receive_pools", fmt.Sprintf("UEs on the NATed %s DNN reach EasyIMS without NAT but their pool isn't announced: EasyIMS can't answer them (use receive_pools=all)", d.Name))
				break
			}
		}
	}
	if miss := missingSources(m); len(miss) > 0 {
		warn("link.sources_filled", "sources", "added to EasyIMS's sources: "+strings.Join(miss, ", "))
	}
	return errs, warns
}

// manifestAddresses are every EasyIMS address the manifest names.
func manifestAddresses(m IMSManifest) []string {
	var out []string
	add := func(a string) {
		if _, ok := usableV4(a); ok && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	for _, a := range m.Sources {
		add(a)
	}
	for _, a := range m.PCSCF.IPv4 {
		add(a)
	}
	if m.Rx.Enabled {
		add(m.Rx.Address)
	}
	if m.N5.Enabled {
		add(m.N5.NotifyAddress)
	}
	for _, a := range m.DNS.Servers {
		add(a)
	}
	add(m.DNS.UEResolver)
	add(m.BGP.Address)
	if m.EPDG != nil {
		for _, a := range m.EPDG.AAA {
			add(a.Address)
		}
		for _, a := range m.EPDG.S2bSources {
			add(a)
		}
	}
	return out
}

func missingSources(m IMSManifest) []string {
	var out []string
	for _, a := range manifestAddresses(m) {
		if !slices.Contains(m.Sources, a) {
			out = append(out, a)
		}
	}
	return out
}

// requested returns the requested DNN with a purpose (nil: none).
func requested(m IMSManifest, purpose string) *DNNRequest {
	for i := range m.DNNsRequested {
		if m.DNNsRequested[i].Purpose == purpose {
			return &m.DNNsRequested[i]
		}
	}
	return nil
}

// Policy is what the core's administrator lets the link do.
type Policy struct {
	// AutoApply is the highest impact EasyIMS may apply without a person
	// acknowledging it: none, hitless or brief (disruptive never).
	AutoApply string `json:"auto_apply" enum:"none,hitless,brief" example:"brief" doc:"The highest impact EasyIMS may apply without acknowledge_impact (its sync loop): none, hitless or brief. Disruptive changes always need acknowledge_impact=disruptive"`
	// RequireCoreApproval holds every link change for the core's
	// administrator.
	RequireCoreApproval bool `json:"require_core_approval" doc:"Hold every link change as pending_approval until the core's administrator approves it"`
	// ShareMetrics lets the link turn on metrics sharing (metrics.wanted).
	ShareMetrics bool `json:"share_metrics" doc:"Honour EasyIMS's metrics.wanted (share the NF metrics); off: metrics are never shared"`
}

// DefaultPolicy is a new link's policy.
var DefaultPolicy = Policy{AutoApply: ImpactBrief, ShareMetrics: true}

// TargetSite is the link plan's site: the plan in force (base) with the
// IMS sub-document the manifest asks for (core.ApplyIMS adds the DNNs).
// Only site.ims and the DNNs it names change.
func TargetSite(base core.Site, m IMSManifest, pol Policy) core.Site {
	s := base.Clone()
	ims := s.IMS
	ims.Enabled = true
	ims.ManagedBy = ""
	imsReq := requested(m, "ims")
	ims.DNN = core.DefaultIMSDNN
	if imsReq != nil && imsReq.Name != "" {
		ims.DNN = imsReq.Name
	}
	ims.PCSCF = slices.Clone(m.PCSCF.IPv4)
	ims.PCSCFIdentity, ims.PCSCFAddress = "", ""
	if m.Rx.Enabled {
		ims.PCSCFIdentity = strings.ToLower(strings.TrimSuffix(m.PCSCF.Identity, "."))
		ims.PCSCFAddress = m.Rx.Address
		ims.PCSCFPort = m.Rx.Port
	}
	if ims.PCSCFPort == 0 {
		ims.PCSCFPort = core.DefaultPCSCFPort
	}
	ims.N5 = m.N5.Enabled
	ims.XCAP = requested(m, "ut") != nil
	ims.SMSOverIMS = ""
	if m.SMSC != nil && m.SMSC.Enabled {
		ims.SMSOverIMS = m.SMSC.SIPURI
	}
	ims.AAAPeers = []core.AAAPeer{}
	if m.EPDG != nil {
		for _, a := range m.EPDG.AAA {
			ims.AAAPeers = append(ims.AAAPeers, core.AAAPeer{Identity: strings.ToLower(a.Identity), Address: a.Address, Port: a.Port})
		}
	}
	ims.ShareMetrics = m.Metrics.Wanted && pol.ShareMetrics
	ims.Networks = slices.Clone(m.Networks)
	if ims.Networks == nil {
		ims.Networks = []string{}
	}
	ims.DNS = ""
	if len(m.DNS.Servers) > 0 {
		ims.DNS = m.DNS.Servers[0]
	}
	ims.Sources = manifestAddresses(m)
	nb := &core.BGPNeighbor{Address: m.BGP.Address, RemoteASN: m.BGP.ASN, BFD: m.BGP.BFD, Multihop: m.BGP.Multihop,
		UpdateSource: m.BGP.UpdateSource, Description: "EasyIMS (link)"}
	if old := s.IMS.BGP; old != nil && old.Address == nb.Address {
		nb.PasswordSet = old.PasswordSet
	}
	ims.BGP = nb
	core.ApplyIMS(&s, ims)

	ueDNS := m.DNS.UEResolver
	if ueDNS == "" {
		ueDNS = ims.DNS
	}
	for i := range s.DNNs {
		d := &s.DNNs[i]
		isIMS := strings.EqualFold(d.Name, ims.DNN)
		isUt := ims.XCAP && strings.EqualFold(d.Name, core.XCAPDNN)
		switch {
		case isIMS:
			d.Purpose, d.NAT, d.Announce = core.DNNPurposeIMS, false, true
			d.MTU = core.IMSMTU
			if imsReq != nil && imsReq.MTU != 0 {
				d.MTU = imsReq.MTU
			}
			d.PCSCF = nil
		case isUt:
			d.Purpose, d.Announce = core.DNNPurposeUt, true
			if r := requested(m, "ut"); r != nil && r.MTU != 0 {
				d.MTU = r.MTU
			}
		}
		if (isIMS || isUt) && ueDNS != "" {
			d.DNS = []string{ueDNS}
		}
		// receive_pools=all: every pool is announced to EasyIMS; ims_only:
		// the other pools keep what the core's administrator chose.
		if m.ReceivePools != "ims_only" {
			d.Announce = true
		} else if !isIMS && !isUt {
			d.Announce = false
			for _, b := range base.DNNs {
				if strings.EqualFold(b.Name, d.Name) {
					d.Announce = b.Announce
				}
			}
		}
	}
	core.Normalize(&s)
	return s
}

// IMSDefaultQoS is the ims session's default QoS (QCI/5QI 5, ARP 1)
// unless the manifest asks for another.
func IMSDefaultQoS(m *IMSManifest) DefaultQoS {
	q := DefaultQoS{QCI: 5, ARPPriority: 1}
	if m != nil {
		if r := requested(*m, "ims"); r != nil && r.DefaultQoS != nil && r.DefaultQoS.QCI != 0 {
			q = *r.DefaultQoS
		}
	}
	return q
}

// VoiceQCI are the PCC templates ims-access adds to the ims session.
func VoiceQCI(m *IMSManifest) []int {
	if m != nil {
		if r := requested(*m, "ims"); r != nil && len(r.VoiceQCI) > 0 {
			return slices.Clone(r.VoiceQCI)
		}
	}
	return []int{1}
}
