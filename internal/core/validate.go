package core

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	reMCC     = regexp.MustCompile(`^[0-9]{3}$`)
	reMNC     = regexp.MustCompile(`^[0-9]{2,3}$`)
	reSD      = regexp.MustCompile(`^[0-9a-f]{6}$`)
	reDNN     = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*$`)
	rePrint   = regexp.MustCompile(`^[\x20-\x7e]+$`)
	reAuthKey = regexp.MustCompile(`^[\x21-\x7e]{1,16}$`)
	reFQDN    = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$`)
)

// problems collects findings.
type problems []Problem

func (p *problems) err(field, format string, a ...any) {
	*p = append(*p, Problem{Field: field, Message: fmt.Sprintf(format, a...), Severity: SeverityError})
}

func (p *problems) warn(field, format string, a ...any) {
	*p = append(*p, Problem{Field: field, Message: fmt.Sprintf(format, a...), Severity: SeverityWarning})
}

// hostAddr is one IPv4 address on a host interface.
type hostAddr struct {
	iface string
	p     netip.Prefix
}

// ownedIf reports interfaces EasyOpen5GS itself creates; their addresses
// are its own and never count as collisions.
func ownedIf(name string) bool { return IsCoreDummy(name) || name == TunInterface }

// onlyHostRoutes: a hand-built dummy interface holding /32s only. The core
// takes it over on deploy when every address is one of its own (addCore
// refuses it when not), so its /32s never count as collisions.
func onlyHostRoutes(hi HostIf) bool {
	if hi.Kind != "dummy" {
		return false
	}
	for _, a := range hi.Addresses {
		if p, ok := parseV4Prefix(a); ok && p.Bits() != 32 {
			return false
		}
	}
	return true
}

// expectedInBlock reports host interfaces whose addresses sit inside the
// service block on purpose: the HA pair link (ha0) and the BGP loopback.
// The IP planner already skips them when it proposes service addresses.
func expectedInBlock(name string) bool {
	return name == "ha0" || name == "dummy-bgp" || name == "dummy-loopback"
}

func hostAddrs(h HostFacts) []hostAddr {
	var out []hostAddr
	for _, hi := range h.Interfaces {
		if ownedIf(hi.Name) || onlyHostRoutes(hi) {
			continue
		}
		for _, a := range hi.Addresses {
			if p, ok := parseV4Prefix(a); ok {
				out = append(out, hostAddr{hi.Name, p})
			}
		}
	}
	return out
}

func hostIf(h HostFacts, name string) (HostIf, bool) {
	for _, hi := range h.Interfaces {
		if hi.Name == name {
			return hi, true
		}
	}
	return HostIf{}, false
}

// badHost reports why a cannot be a unicast host address, "" if it can.
func badHost(a netip.Addr) string {
	switch {
	case a.IsUnspecified():
		return "is unspecified"
	case a.IsLoopback():
		return "is a loopback address"
	case a.IsMulticast():
		return "is a multicast address"
	case a.IsLinkLocalUnicast():
		return "is a link-local address"
	case a == netip.AddrFrom4([4]byte{255, 255, 255, 255}):
		return "is the broadcast address"
	}
	return ""
}

func isIMSLike(name string) bool { return strings.HasPrefix(strings.ToLower(name), "ims") }

// Validate checks a site against itself and the host. It works on a
// resolved copy, so it accepts what the wizard posts as-is. Host checks
// are skipped when h lists no interfaces.
func Validate(s Site, h HostFacts) []Problem {
	s = s.Clone()
	Resolve(&s, h)
	p := problems{} // never nil: the API returns [] for a clean site
	switch s.CoreType {
	case Core4G, Core5G, CoreBoth:
	default:
		p.err("core_type", "Core type must be 4g, 5g or both.")
		return p
	}
	validateIdentity(&p, s)
	validateDNNs(&p, s, h)
	switch s.Network.Mode {
	case ModeL2:
		validateL2(&p, s, h)
	case ModeL3:
		validateL3(&p, s, h)
	default:
		p.err("network.mode", "Networking mode must be l2 or l3.")
	}
	validateNAT(&p, s, h)
	validateBGP(&p, s, h)
	validateIMS(&p, s)
	validateTWAG(&p, s)
	validateUPF(&p, s, h)
	validateSGWU(&p, s, h)
	validateDNS(&p, s)
	validateDNSMode(&p, s)
	validateSpeedTest(&p, s)
	validateIPerf(&p, s)
	return p
}

// validateUPF checks the UPF data plane (EasyCore-gOpen5GS upf.performance limits).
func validateUPF(p *problems, s Site, h HostFacts) {
	u := s.UPF
	switch u.Backend {
	case UPFSocket, UPFNative:
	default:
		p.err("upf.backend", "The UPF backend must be socket or native.")
		return
	}
	validateGTPUBuffers(p, "upf", u.ReceiveBuffer, u.TransmitBuffer)
	if !u.Native() {
		return
	}
	if u.Workers < 0 || u.Workers > 32 {
		p.err("upf.workers", "Workers must be 1 to 32 (0: chosen from the CPU list, else by the UPF).")
	}
	seen := map[int]bool{}
	for _, c := range u.CPUAffinity {
		if c < 0 || c > 1023 {
			p.err("upf.cpu_affinity", "CPU %d is not a CPU number (0-1023).", c)
		} else if h.CPUs > 0 && c >= h.CPUs {
			p.err("upf.cpu_affinity", "CPU %d does not exist: this host has %d CPUs (0-%d).", c, h.CPUs, h.CPUs-1)
		} else if seen[c] {
			p.err("upf.cpu_affinity", "CPU %d is listed twice: each worker needs its own CPU.", c)
		}
		seen[c] = true
	}
	if len(u.CPUAffinity) > 32 {
		p.err("upf.cpu_affinity", "At most 32 CPUs (one per worker).")
	}
	if u.Workers > 0 && len(u.CPUAffinity) > 0 && len(u.CPUAffinity) != u.Workers {
		p.err("upf.cpu_affinity", "List one CPU per worker: %d workers, %d CPUs.", u.Workers, len(u.CPUAffinity))
	}
	switch u.N6Steering {
	case N6Fixed, N6Kernel:
	default:
		p.err("upf.n6_steering", "N6 steering must be fixed or kernel.")
	}
	if u.N6Steering == N6Kernel {
		p.warn("upf.n6_steering", "Kernel steering is for diagnostics: Linux may move a flow between queues and reorder its packets.")
	}
	for _, b := range []struct {
		field string
		v     int
	}{{"upf.receive_batch", u.ReceiveBatch}, {"upf.transmit_batch", u.TransmitBatch}} {
		if b.v < 0 || b.v > 32 {
			p.err(b.field, "A batch is 1 to 32 packets (0: 16).")
		}
	}
	if h.CPUs > 0 && len(u.CPUAffinity) >= h.CPUs {
		p.warn("upf.cpu_affinity", "Every CPU of this host is pinned to a UPF worker: the other functions share them with the busy workers. Leave some CPUs out.")
	}
}

// validateSGWU checks the SGW-U data plane (EasyCore-gOpen5GS sgwu.performance
// limits). The SGW-U only runs with 4G, so a 5G-only core ignores it.
func validateSGWU(p *problems, s Site, h HostFacts) {
	g := s.SGWU
	switch g.Backend {
	case UPFSocket, UPFNative:
	default:
		p.err("sgwu.backend", "The SGW-U backend must be socket or native.")
		return
	}
	if !has4G(s.CoreType) {
		return
	}
	validateGTPUBuffers(p, "sgwu", g.ReceiveBuffer, g.TransmitBuffer)
	if !g.Native() {
		return
	}
	if g.Workers < 0 || g.Workers > 32 {
		p.err("sgwu.workers", "Workers must be 1 to 32 (0: chosen from the CPU list, else by the SGW-U).")
	}
	seen := map[int]bool{}
	for _, c := range g.CPUAffinity {
		if c < 0 || c > 1023 {
			p.err("sgwu.cpu_affinity", "CPU %d is not a CPU number (0-1023).", c)
		} else if h.CPUs > 0 && c >= h.CPUs {
			p.err("sgwu.cpu_affinity", "CPU %d does not exist: this host has %d CPUs (0-%d).", c, h.CPUs, h.CPUs-1)
		} else if seen[c] {
			p.err("sgwu.cpu_affinity", "CPU %d is listed twice: each worker needs its own CPU.", c)
		}
		seen[c] = true
	}
	if len(g.CPUAffinity) > 32 {
		p.err("sgwu.cpu_affinity", "At most 32 CPUs (one per worker).")
	}
	if g.Workers > 0 && len(g.CPUAffinity) > 0 && len(g.CPUAffinity) != g.Workers {
		p.err("sgwu.cpu_affinity", "List one CPU per worker: %d workers, %d CPUs.", g.Workers, len(g.CPUAffinity))
	}
	for _, b := range []struct {
		field string
		v     int
	}{{"sgwu.receive_batch", g.ReceiveBatch}, {"sgwu.transmit_batch", g.TransmitBatch}} {
		if b.v < 0 || b.v > 32 {
			p.err(b.field, "A batch is 1 to 32 packets (0: 16).")
		}
	}
	// A pinned relay worker and a pinned UPF worker on one CPU compete for
	// it at full load: LTE traffic crosses both.
	pinned := map[int]bool{}
	if s.UPF.Native() && slices.Contains(EnabledNFs(s.CoreType), "upf") {
		for _, c := range s.UPF.CPUAffinity {
			pinned[c] = true
		}
	}
	for _, c := range g.CPUAffinity {
		if pinned[c] {
			p.warn("sgwu.cpu_affinity", "CPU %d also runs a UPF worker: 4G traffic crosses both, so give them different CPUs.", c)
			break
		}
	}
	for _, c := range g.CPUAffinity {
		pinned[c] = true
	}
	if h.CPUs > 0 && len(g.CPUAffinity) > 0 && len(pinned) >= h.CPUs {
		p.warn("sgwu.cpu_affinity", "Every CPU of this host is pinned to an SGW-U or UPF worker: the other functions share them with the busy workers. Leave some CPUs out.")
	}
}

func validateIdentity(p *problems, s Site) {
	id := s.Identity
	if !reMCC.MatchString(id.MCC) {
		p.err("identity.mcc", "MCC must be exactly 3 digits.")
	}
	if !reMNC.MatchString(id.MNC) {
		p.err("identity.mnc", "MNC must be 2 or 3 digits (leading zeros count).")
	}
	maxTAC := 16777215 // 24-bit 5GS TAC
	if has4G(s.CoreType) {
		maxTAC = 65535 // 16-bit EPS TAC
	}
	if len(id.TACs) == 0 {
		p.err("identity.tacs", "Add at least one tracking area code.")
	}
	seenTAC := map[int]bool{}
	for i, t := range id.TACs {
		f := fmt.Sprintf("identity.tacs[%d]", i)
		if t < 1 || t > maxTAC {
			p.err(f, "TAC %d is out of range: use 1 to %d.", t, maxTAC)
		}
		if seenTAC[t] {
			p.err(f, "TAC %d is listed twice.", t)
		}
		seenTAC[t] = true
	}
	for f, v := range map[string]string{"identity.network_full": id.NetworkFull, "identity.network_short": id.NetworkShort} {
		if !rePrint.MatchString(v) || len(v) > 64 {
			p.err(f, "Network name must be 1 to 64 printable ASCII characters.")
		}
	}
	if has4G(s.CoreType) {
		if id.MMEGID < 0 || id.MMEGID > 65535 {
			p.err("identity.mme_gid", "MME group ID must be 0 to 65535.")
		}
		if id.MMECode < 0 || id.MMECode > 255 {
			p.err("identity.mme_code", "MME code must be 0 to 255.")
		}
		// EMM cause #18 sends a voice-centric phone without IMS voice off
		// LTE to look for 2G or 3G (TS 24.301 5.5.1.3.4.3).
		if id.EPSOnlyCombinedAttach && !imsVoiceOffered(s) {
			p.warn("identity.eps_only_combined_attach", "No IMS voice on this core: the EasyIMS settings are off and no data network gives phones IMS server addresses. Told the CS domain is not available, a voice-centric phone without IMS voice turns LTE off and looks for 2G or 3G. Turn this on once phones get IMS voice.")
		}
	}
	if has5G(s.CoreType) {
		if id.AMFRegion < 0 || id.AMFRegion > 255 {
			p.err("identity.amf_region", "AMF region ID must be 0 to 255.")
		}
		if id.AMFSet < 0 || id.AMFSet > 1023 {
			p.err("identity.amf_set", "AMF set ID must be 0 to 1023.")
		}
		if id.AMFPointer < 0 || id.AMFPointer > 63 {
			p.err("identity.amf_pointer", "AMF pointer must be 0 to 63.")
		}
		if len(id.Slices) == 0 {
			p.err("identity.slices", "5G needs at least one slice (SST 1 is the usual choice).")
		}
	}
	seen := map[Slice]bool{}
	for i, sl := range id.Slices {
		f := fmt.Sprintf("identity.slices[%d]", i)
		if sl.SST < 1 || sl.SST > 255 {
			p.err(f+".sst", "SST must be 1 to 255.")
		}
		if sl.SD != "" && !reSD.MatchString(sl.SD) {
			p.err(f+".sd", "SD must be empty or 6 hex digits, e.g. 000001.")
		}
		if seen[sl] {
			p.err(f, "This slice is listed twice.")
		}
		seen[sl] = true
	}
	validateExtraPLMNs(p, s, maxTAC)
}

func validateDNNs(p *problems, s Site, h HostFacts) {
	if len(s.DNNs) == 0 {
		p.err("dnns", "Add the internet DNN.")
		return
	}
	names := map[string]int{}
	var pools []netip.Prefix
	hasInternet := false
	first := s.DNNs[0]
	// The SMF has one MTU for every DNN: render uses the smallest valid one
	// (renderData), so the warning names that one.
	minMTU := -1
	for i, d := range s.DNNs {
		if d.MTU >= 576 && d.MTU <= 9000 && (minMTU < 0 || d.MTU < s.DNNs[minMTU].MTU) {
			minMTU = i
		}
	}
	for i, d := range s.DNNs {
		f := fmt.Sprintf("dnns[%d]", i)
		key := strings.ToLower(d.Name)
		if key == DefaultDNN {
			hasInternet = true
		}
		switch {
		case !reDNN.MatchString(d.Name) || len(d.Name) > 62:
			p.err(f+".name", "DNN name must be letters, digits, '-' and '.', e.g. internet or ims.")
		case names[key] > 0:
			p.err(f+".name", "DNN %q is defined twice.", d.Name)
		}
		names[key]++

		sub, ok := parseV4Prefix(d.Subnet)
		switch {
		case !ok:
			p.err(f+".subnet", "UE pool must be an IPv4 CIDR such as 10.45.0.0/16.")
		case sub.Bits() < 8 || sub.Bits() > 30:
			p.err(f+".subnet", "UE pool prefix must be /8 to /30.")
		case badHost(sub.Addr()) != "":
			p.err(f+".subnet", "UE pool %s %s.", sub, badHost(sub.Addr()))
		default:
			for j, q := range pools {
				if q.IsValid() && q.Overlaps(sub) {
					p.err(f+".subnet", "UE pool %s overlaps the pool of DNN %q.", sub, s.DNNs[j].Name)
				}
			}
			for _, ha := range hostAddrs(h) {
				if ha.p.Overlaps(sub) {
					p.err(f+".subnet", "UE pool %s overlaps %s on host interface %s.", sub, ha.p.Masked(), ha.iface)
				}
			}
			if gw, ok := parseV4(d.Gateway); !ok || !usable(sub, gw) {
				p.err(f+".gateway", "Gateway must be a host address inside %s, e.g. %s.", sub, firstHost(sub))
			}
		}
		if ok {
			pools = append(pools, sub)
		} else {
			pools = append(pools, netip.Prefix{})
		}

		if len(d.DNS) == 0 {
			p.err(f+".dns", "Add at least one DNS server.")
		}
		for k, a := range d.DNS {
			if ip, ok := parseV4(a); !ok || badHost(ip) != "" {
				p.err(fmt.Sprintf("%s.dns[%d]", f, k), "DNS server %q is not a usable IPv4 address.", a)
			}
		}
		if d.MTU < 576 || d.MTU > 9000 {
			p.err(f+".mtu", "MTU must be 576 to 9000.")
		} else if minMTU >= 0 && d.MTU > s.DNNs[minMTU].MTU {
			p.warn(f+".mtu", "Open5GS uses one MTU for every DNN, the smallest: %d (from %q) applies to %q instead of %d.", s.DNNs[minMTU].MTU, s.DNNs[minMTU].Name, d.Name, d.MTU)
		}
		if i > 0 && strings.Join(d.DNS, ",") != strings.Join(first.DNS, ",") {
			p.warn(f+".dns", "Open5GS hands the same DNS servers to every DNN: all DNNs' servers are combined.")
		}
		for k, a := range d.PCSCF {
			if ip, ok := parseV4(a); !ok || badHost(ip) != "" {
				p.err(fmt.Sprintf("%s.pcscf[%d]", f, k), "P-CSCF %q is not a usable IPv4 address.", a)
			}
		}
		if s.IMS.Enabled && strings.EqualFold(d.Name, s.IMS.DNN) && d.NAT {
			p.warn(f+".nat", "EasyIMS reaches the IMS DNN's UEs by their own addresses: turn NAT off for it.")
		}
		if s.IMS.Enabled && strings.EqualFold(d.Name, s.IMS.DNN) && len(d.PCSCF) > 0 {
			p.warn(f+".pcscf", "The EasyIMS settings set this DNN's P-CSCFs; its own list is not used while they are on.")
		}
		if len(d.PCSCF) > 0 && !isIMSLike(d.Name) {
			p.warn(f+".pcscf", "P-CSCF addresses only matter on the IMS DNN; phones on %q will ignore them.", d.Name)
		}
	}
	if !hasInternet {
		p.err("dnns", "The internet DNN is required.")
	}
}

func validateNAT(p *problems, s Site, h HostFacts) {
	nat := false
	for _, d := range s.DNNs {
		nat = nat || d.NAT
	}
	if !nat {
		return
	}
	n := s.Network.NATInterface
	switch {
	case n == "":
		p.err("network.nat_interface", "Pick the interface UE traffic is NATed out of (no default route was found).")
	case ownedIf(n) || n == "lo":
		p.err("network.nat_interface", "%s cannot be the NAT egress interface.", n)
	case len(h.Interfaces) > 0:
		if _, ok := hostIf(h, n); !ok {
			p.err("network.nat_interface", "Interface %s does not exist on this host.", n)
		}
	}
}

func validateL2(p *problems, s Site, h HostFacts) {
	if s.Network.L2 == nil {
		p.err("network.l2", "Pick the S1-MME, S1-U, N2 and N3 addresses.")
		return
	}
	if s.Network.L2.PerNF != nil {
		validatePerNF(p, s, h)
		return
	}
	type seenAt struct {
		label, iface string
		p            netip.Prefix
	}
	seen := map[netip.Addr]seenAt{}
	var s1u netip.Addr
	for _, nb := range l2Bindings(s) {
		if !nb.need {
			continue
		}
		f := "network.l2." + nb.field
		if nb.b == nil || nb.b.Interface == "" {
			p.err(f+".interface", "Pick the interface for %s.", nb.label)
			continue
		}
		if ownedIf(nb.b.Interface) {
			p.err(f+".interface", "%s is managed by EasyOpen5GS and cannot carry %s.", nb.b.Interface, nb.label)
			continue
		}
		_, exists := hostIf(h, nb.b.Interface)
		if len(h.Interfaces) > 0 && !exists {
			p.err(f+".interface", "Interface %s does not exist on this host.", nb.b.Interface)
		}
		if nb.b.Address == "" {
			if nb.field == "n3" && has4G(s.CoreType) {
				p.err(f+".address", "N3 needs its own address: S1-U already uses UDP 2152 on its IP. Add a second address on %s.", nb.b.Interface)
			} else {
				p.err(f+".address", "Pick or add an address for %s.", nb.label)
			}
			continue
		}
		pf, ok := parseV4Prefix(nb.b.Address)
		if !ok {
			p.err(f+".address", "%s address must be IPv4 with a prefix, e.g. 192.0.2.26/24.", nb.label)
			continue
		}
		ip := pf.Addr()
		if why := badHost(ip); why != "" {
			p.err(f+".address", "%s %s.", ip, why)
			continue
		}
		if pf.Bits() < 8 {
			p.err(f+".address", "Prefix /%d is too short.", pf.Bits())
		}
		for _, ha := range hostAddrs(h) {
			if ha.p.Addr() != ip {
				continue
			}
			if ha.iface != nb.b.Interface {
				p.err(f+".address", "%s is already on interface %s.", ip, ha.iface)
			} else if ha.p.Bits() != pf.Bits() {
				p.err(f+".address", "%s is on %s as %s; use that prefix.", ip, ha.iface, ha.p)
			}
		}
		if prev, dup := seen[ip]; dup && (prev.iface != nb.b.Interface || prev.p.Bits() != pf.Bits()) {
			p.err(f+".address", "%s is also used by %s as %s on %s; use the same interface and prefix.", ip, prev.label, prev.p, prev.iface)
		}
		seen[ip] = seenAt{nb.label, nb.b.Interface, pf}
		if nb.field == "s1u" {
			s1u = ip
		}
		if nb.field == "n3" && s1u.IsValid() && ip == s1u {
			p.err(f+".address", "S1-U and N3 cannot share %s: SGW-U and UPF both bind GTP-U UDP 2152. Add a second address.", ip)
		}
		for i, d := range s.DNNs {
			if sub, ok := parseV4Prefix(d.Subnet); ok && sub.Overlaps(pf) {
				p.err(f+".address", "%s overlaps the UE pool of DNN %q.", pf, s.DNNs[i].Name)
			}
		}
	}
}

// validatePerNF checks the L2 plan with an address per network function.
func validatePerNF(p *problems, s Site, h HostFacts) {
	pn := s.Network.L2.PerNF
	const f = "network.l2.per_nf."
	switch {
	case pn.Interface == "":
		p.err(f+"interface", "Pick the interface that carries the functions' addresses.")
	case ownedIf(pn.Interface):
		p.err(f+"interface", "%s is managed by EasyOpen5GS and cannot carry the functions' addresses.", pn.Interface)
	case len(h.Interfaces) > 0:
		if _, ok := hostIf(h, pn.Interface); !ok {
			p.err(f+"interface", "Interface %s does not exist on this host.", pn.Interface)
		}
	}
	sub, subOK := parseV4Prefix(pn.Subnet)
	switch {
	case !subOK:
		p.err(f+"subnet", "The subnet must be an IPv4 CIDR such as 10.10.51.0/24.")
	case sub.Bits() < 8 || sub.Bits() > 29:
		p.err(f+"subnet", "The subnet prefix must be /8 to /29 so it holds the functions' addresses and the router.")
		subOK = false
	default:
		for _, ha := range hostAddrs(h) {
			if ha.iface != pn.Interface && ha.p.Overlaps(sub) {
				p.err(f+"subnet", "%s overlaps %s on interface %s.", sub.Masked(), ha.p.Masked(), ha.iface)
			}
		}
		for i, d := range s.DNNs {
			if pool, ok := parseV4Prefix(d.Subnet); ok && pool.Overlaps(sub) {
				p.err(f+"subnet", "%s overlaps the UE pool of DNN %q.", sub.Masked(), s.DNNs[i].Name)
			}
		}
	}
	nfs := EnabledNFs(s.CoreType)
	start, startOK := parseV4(pn.Start)
	switch {
	case pn.Start == "":
		p.err(f+"start", "Give the first address for the functions: the planner never assumes .1 (the router usually has it).")
	case !startOK:
		p.err(f+"start", "%q is not an IPv4 address.", pn.Start)
	case subOK && !sub.Contains(start):
		p.err(f+"start", "%s is outside the subnet %s.", start, sub.Masked())
	case subOK:
		if _, err := AllocateFrom(pn.Subnet, pn.Start, nfs, nil); err != nil {
			p.err(f+"start", "From %s the subnet %s has room for fewer than the %d functions this core runs (plus BIND).", start, sub.Masked(), len(nfs))
		}
	}
	owner := map[netip.Addr]string{}
	check := func(ff, who string, v string) {
		a, ok := parseV4(v)
		switch {
		case !ok && v == "":
			p.err(ff, "%s has no address.", who)
			return
		case !ok:
			p.err(ff, "%q is not an IPv4 address.", v)
			return
		}
		if why := badHost(a); why != "" {
			p.err(ff, "%s %s.", a, why)
			return
		}
		if prev, dup := owner[a]; dup {
			p.err(ff, "%s is already assigned to %s; every function needs its own address.", a, prev)
		}
		owner[a] = who
		if subOK && !usable(sub, a) {
			p.err(ff, "%s is not a host address of %s.", a, sub.Masked())
		}
		for _, ha := range hostAddrs(h) {
			if ha.p.Addr() == a && ha.iface != pn.Interface {
				p.err(ff, "%s is already on host interface %s.", a, ha.iface)
			} else if ha.p.Addr() == a && subOK && ha.p.Bits() != sub.Bits() {
				p.err(ff, "%s is on %s as %s; use the subnet's prefix /%d.", a, ha.iface, ha.p, sub.Bits())
			}
		}
		if ip := cidrIP(h.MgmtAddress); ip == a.String() && ip != "" {
			p.warn(ff, "%s is the management address of this host.", a)
		}
		for i, d := range s.DNNs {
			if pool, ok := parseV4Prefix(d.Subnet); ok && pool.Contains(a) {
				p.err(ff, "%s is inside the UE pool of DNN %q.", a, s.DNNs[i].Name)
			}
		}
	}
	for _, nf := range nfs {
		check(f+"nf_addresses."+nf, strings.ToUpper(nf), pn.NFAddresses[nf])
	}
	switch v := pn.DNSAddress; {
	case v == "" && subOK:
		p.warn(f+"dns_address", "The subnet %s has no free address left for BIND: EasyIMS and the ePDG can't ask this core's DNS. Use a larger subnet or an earlier start.", sub.Masked())
	case v != "":
		check(f+"dns_address", "BIND", v)
	}
	if v := pn.NTPAddress; v != "" {
		check(f+"ntp_address", "the NTP service", v)
	}
	// S1-U (SGW-U) and N3 (UPF) both bind UDP 2152: each is its function's
	// own address, so they differ (a hand edit making them equal is caught
	// above as a duplicate).
}

func validateL3(p *problems, s Site, h HostFacts) {
	l3 := s.Network.L3
	if l3 == nil {
		p.err("network.l3", "Fill in the transit interface, address and service block.")
		return
	}
	const f = "network.l3."
	mgmtIP := cidrIP(h.MgmtAddress)
	switch {
	case l3.TransitInterface == "":
		p.err(f+"transit_interface", "Pick the transit interface that faces the OSPF router.")
	case ownedIf(l3.TransitInterface):
		p.err(f+"transit_interface", "%s is managed by EasyOpen5GS and cannot be the transit interface.", l3.TransitInterface)
	case len(h.Interfaces) > 0:
		hi, ok := hostIf(h, l3.TransitInterface)
		if !ok {
			p.err(f+"transit_interface", "Interface %s does not exist on this host.", l3.TransitInterface)
			break
		}
		onMgmt := hi.Name == h.DefaultInterface
		for _, a := range hi.Addresses {
			onMgmt = onMgmt || (mgmtIP != "" && cidrIP(a) == mgmtIP)
		}
		if onMgmt {
			p.warn(f+"transit_interface", "%s is the management/default-route interface; a dedicated transit interface is safer.", hi.Name)
		}
	}

	transit, transitOK := parseV4Prefix(l3.TransitAddress)
	switch {
	case !transitOK:
		p.err(f+"transit_address", "Transit address must be IPv4 with a prefix, e.g. 203.0.113.225/24.")
	case badHost(transit.Addr()) != "":
		p.err(f+"transit_address", "%s %s.", transit.Addr(), badHost(transit.Addr()))
		transitOK = false
	case transit.Bits() < 8 || transit.Bits() > 31:
		p.err(f+"transit_address", "Transit prefix must be /8 to /31 so the OSPF neighbour shares the subnet.")
		transitOK = false
	default:
		for _, ha := range hostAddrs(h) {
			if ha.iface == l3.TransitInterface {
				continue
			}
			if ha.p.Addr() == transit.Addr() {
				p.err(f+"transit_address", "%s is already on interface %s.", transit.Addr(), ha.iface)
			} else if ha.p.Overlaps(transit) {
				p.err(f+"transit_address", "%s overlaps %s on interface %s.", transit.Masked(), ha.p.Masked(), ha.iface)
			}
		}
		for i, d := range s.DNNs {
			if sub, ok := parseV4Prefix(d.Subnet); ok && sub.Overlaps(transit) {
				p.err(f+"transit_address", "%s overlaps the UE pool of DNN %q.", transit.Masked(), s.DNNs[i].Name)
			}
		}
	}

	if !validArea(l3.Area) {
		p.err(f+"area", "OSPF area must be dotted (0.0.0.0) or a number.")
	}
	if l3.OSPFPriority < 0 || l3.OSPFPriority > 255 {
		p.err(f+"ospf_priority", "OSPF priority must be 0 to 255.")
	}
	if l3.Hello < 1 || l3.Hello > 65535 {
		p.err(f+"hello", "Hello interval must be 1 to 65535 seconds.")
	}
	if l3.Dead <= l3.Hello || l3.Dead > 65535 {
		p.err(f+"dead", "Dead interval must be longer than the hello interval (usually 4x).")
	}
	switch l3.Auth {
	case AuthNone:
	case AuthMD5:
		if !reAuthKey.MatchString(l3.AuthKey) {
			p.err(f+"auth_key", "MD5 key must be 1 to 16 printable characters without spaces.")
		}
	default:
		p.err(f+"auth", "OSPF authentication must be none or md5.")
	}

	nfs := EnabledNFs(s.CoreType)
	if l3.SourceNF != "none" && !slices.Contains(nfs, l3.SourceNF) {
		p.err(f+"source_nf", "The source of this host's routed traffic must be one of this core's NFs (or none).")
	}
	block, blockOK := parseV4Prefix(l3.Block)
	switch {
	case !blockOK:
		p.err(f+"block", "Service block must be an IPv4 CIDR such as 198.51.100.96/27.")
	default:
		if _, err := Allocate(l3.Block, nfs, nil); err != nil {
			p.err(f+"block", "Service block %s has room for fewer than the %d NFs this core runs.", block.Masked(), len(nfs))
		}
		if transitOK && block.Overlaps(transit) {
			p.err(f+"block", "Service block overlaps the transit subnet %s.", transit.Masked())
		}
		for _, ha := range hostAddrs(h) {
			if ha.iface != l3.TransitInterface && !expectedInBlock(ha.iface) && ha.p.Overlaps(block) {
				p.warn(f+"block", "Service block overlaps %s on interface %s.", ha.p.Masked(), ha.iface)
			}
		}
	}

	owner := map[netip.Addr]string{}
	for _, nf := range nfs {
		ff := f + "nf_addresses." + nf
		v := l3.NFAddresses[nf]
		a, ok := parseV4(v)
		if !ok {
			if v == "" {
				p.err(ff, "%s has no address.", strings.ToUpper(nf))
			} else {
				p.err(ff, "%q is not an IPv4 address.", v)
			}
			continue
		}
		if why := badHost(a); why != "" {
			p.err(ff, "%s %s.", a, why)
			continue
		}
		if prev, dup := owner[a]; dup {
			p.err(ff, "%s is already assigned to %s; every NF needs its own /32.", a, strings.ToUpper(prev))
		}
		owner[a] = nf
		if blockOK && !block.Contains(a) {
			p.warn(ff, "%s is outside the service block %s.", a, block.Masked())
		}
		if transitOK && transit.Contains(a) {
			p.err(ff, "%s is inside the transit subnet %s.", a, transit.Masked())
		}
		for _, ha := range hostAddrs(h) {
			if ha.p.Addr() == a {
				p.err(ff, "%s is already on host interface %s.", a, ha.iface)
			}
		}
		for i, d := range s.DNNs {
			if sub, ok := parseV4Prefix(d.Subnet); ok && sub.Contains(a) {
				p.err(ff, "%s is inside the UE pool of DNN %q.", a, s.DNNs[i].Name)
			}
		}
	}

	// BIND's own /32 (Normalize allocates it after the NFs').
	ff := f + "dns_address"
	v := strings.TrimSpace(l3.DNSAddress)
	a, ok := parseV4(v)
	switch {
	case v == "" && blockOK:
		p.warn(ff, "The service block %s has no free address left for BIND's own /32: EasyIMS can't ask this core's DNS (it keeps the core's names itself). Use a larger block.", block.Masked())
	case v == "":
	case !ok:
		p.err(ff, "%q is not an IPv4 address.", v)
	case badHost(a) != "":
		p.err(ff, "%s %s.", a, badHost(a))
	default:
		if nf, dup := owner[a]; dup {
			p.err(ff, "%s is already assigned to %s; BIND needs its own /32.", a, strings.ToUpper(nf))
		}
		if blockOK && !block.Contains(a) {
			p.warn(ff, "%s is outside the service block %s.", a, block.Masked())
		}
		if transitOK && transit.Contains(a) {
			p.err(ff, "%s is inside the transit subnet %s.", a, transit.Masked())
		}
		for _, ha := range hostAddrs(h) {
			if ha.p.Addr() == a {
				p.err(ff, "%s is already on host interface %s.", a, ha.iface)
			}
		}
		for i, d := range s.DNNs {
			if sub, ok := parseV4Prefix(d.Subnet); ok && sub.Contains(a) {
				p.err(ff, "%s is inside the UE pool of DNN %q.", a, s.DNNs[i].Name)
			}
		}
	}

	// The NTP service /32 (optional; the planner proposes one).
	nf := f + "ntp_address"
	nv := strings.TrimSpace(l3.NTPAddress)
	na, nok := parseV4(nv)
	switch {
	case nv == "":
	case !nok:
		p.err(nf, "%q is not an IPv4 address.", nv)
	case badHost(na) != "":
		p.err(nf, "%s %s.", na, badHost(na))
	default:
		if who, dup := owner[na]; dup {
			p.err(nf, "%s is already assigned to %s; the NTP service needs its own /32.", na, strings.ToUpper(who))
		}
		if ok && na == a {
			p.err(nf, "%s is BIND's /32; the NTP service needs its own.", na)
		}
		if blockOK && !block.Contains(na) {
			p.warn(nf, "%s is outside the service block %s.", na, block.Masked())
		}
		if transitOK && transit.Contains(na) {
			p.err(nf, "%s is inside the transit subnet %s.", na, transit.Masked())
		}
		for _, ha := range hostAddrs(h) {
			if ha.p.Addr() == na {
				p.err(nf, "%s is already on host interface %s.", na, ha.iface)
			}
		}
		for i, d := range s.DNNs {
			if sub, ok := parseV4Prefix(d.Subnet); ok && sub.Contains(na) {
				p.err(nf, "%s is inside the UE pool of DNN %q.", na, s.DNNs[i].Name)
			}
		}
	}
}

func validArea(a string) bool {
	if _, ok := parseV4(a); ok {
		return true
	}
	_, err := strconv.ParseUint(a, 10, 32)
	return err == nil
}

// validASN reports whether a is a usable AS number (not 0, not AS_TRANS).
func validASN(a uint32) bool { return a != 0 && a != 23456 }

// planAddrs are the IPv4 addresses this host will have once the site is
// deployed: the host's own (EasyOpen5GS's interfaces included) plus the
// plan's L2 bindings, L3 transit and NF /32s.
func planAddrs(s Site, h HostFacts) []netip.Prefix {
	var out []netip.Prefix
	for _, hi := range h.Interfaces {
		for _, a := range hi.Addresses {
			if p, ok := parseV4Prefix(a); ok {
				out = append(out, p)
			}
		}
	}
	switch s.Network.Mode {
	case ModeL2:
		for _, b := range perNFExtra(s) {
			if p, ok := parseV4Prefix(b.Address); ok {
				out = append(out, p)
			}
		}
		for _, nb := range l2Bindings(s) {
			if PerNFL2(s) == nil && nb.need && nb.b != nil {
				if p, ok := parseV4Prefix(nb.b.Address); ok {
					out = append(out, p)
				}
			}
		}
	case ModeL3:
		if l3 := s.Network.L3; l3 != nil {
			if p, ok := parseV4Prefix(l3.TransitAddress); ok {
				out = append(out, p)
			}
			for _, nf := range EnabledNFs(s.CoreType) {
				if a, ok := parseV4(l3.NFAddresses[nf]); ok {
					out = append(out, netip.PrefixFrom(a, 32))
				}
			}
			if a := DNSServiceAddress(s); a != "" {
				out = append(out, netip.MustParsePrefix(a+"/32"))
			}
			if a := NTPServiceAddress(s); a != "" {
				out = append(out, netip.MustParsePrefix(a+"/32"))
			}
		}
	}
	return out
}

func validateBGP(p *problems, s Site, h HostFacts) {
	b := EffectiveBGP(s)
	announced := 0
	for i, d := range s.DNNs {
		if !d.Announce {
			continue
		}
		announced++
		if b == nil {
			p.warn(fmt.Sprintf("dnns[%d].announce", i), "DNN %q is marked for BGP, but BGP is off: its UE pool is not announced.", d.Name)
		}
		if d.NAT && !imsOn(s) {
			p.warn(fmt.Sprintf("dnns[%d].announce", i), "DNN %q is NATed and announced: traffic to the BGP neighbors leaves NATed unless their prefixes are EasyIMS networks (IMS settings).", d.Name)
		}
	}
	if b == nil {
		return
	}
	const f = "bgp"
	if s.BGP != nil && !validASN(s.BGP.ASN) {
		p.err(f+".asn", "The local AS must be 1 to 4294967295 and not 23456.")
	}
	peers := bgpPeers(s)
	if len(peers) == 0 {
		p.err(f+".neighbors", "Add a BGP neighbor (EasyIMS), or turn BGP off.")
	}
	if announced == 0 {
		p.warn(f, "BGP is on but no DNN is announced: mark the DNNs whose UE pools EasyIMS must reach.")
	}
	own := planAddrs(s, h)
	seen := map[netip.Addr]bool{}
	for _, peer := range peers {
		n, ff := peer.n, peer.field
		a, ok := parseV4(n.Address)
		switch {
		case !ok:
			p.err(ff+".address", "Neighbor %q is not an IPv4 address.", n.Address)
			continue
		case badHost(a) != "":
			p.err(ff+".address", "%s %s.", a, badHost(a))
			continue
		case seen[a]:
			p.err(ff+".address", "Neighbor %s is listed twice.", a)
		}
		seen[a] = true
		connected := false
		for _, q := range own {
			if q.Addr() == a {
				p.err(ff+".address", "%s is one of this host's own addresses.", a)
			}
			if q.Bits() < 32 && q.Masked().Contains(a) {
				connected = true
			}
		}
		for j, d := range s.DNNs {
			if sub, ok := parseV4Prefix(d.Subnet); ok && sub.Contains(a) {
				p.err(ff+".address", "%s is inside the UE pool of DNN %q.", a, s.DNNs[j].Name)
			}
		}
		if !validASN(n.RemoteASN) {
			p.err(ff+".remote_asn", "The neighbor's AS must be 1 to 4294967295 and not 23456.")
		} else if validASN(b.ASN) && n.RemoteASN == b.ASN {
			p.warn(ff+".remote_asn", "Same AS as this core: an iBGP session. EasyIMS is normally a different AS (eBGP).")
		}
		switch {
		case n.Multihop == 0:
			if !connected && len(h.Interfaces) > 0 {
				p.err(ff+".multihop", "%s is not on a subnet of this host: set multihop and an update source.", a)
			}
		case n.Multihop < 2 || n.Multihop > 255:
			p.err(ff+".multihop", "Multihop must be 0 (connected) or 2 to 255 hops.")
		case n.UpdateSource == "":
			p.err(ff+".update_source", "A multihop neighbor needs an update source (a local address).")
		}
		if n.UpdateSource != "" {
			us, ok := parseV4(n.UpdateSource)
			if !ok {
				p.err(ff+".update_source", "Update source %q is not an IPv4 address.", n.UpdateSource)
			} else if len(h.Interfaces) > 0 && !slices.ContainsFunc(own, func(q netip.Prefix) bool { return q.Addr() == us }) {
				// Only with host facts: an update source on an interface the
				// admin added (a BGP loopback) is not in the plan, and Render
				// validates without them.
				p.err(ff+".update_source", "%s is not an address of this host (nor one the core plan adds).", us)
			}
		}
		if len(n.Password) > 80 || strings.ContainsAny(n.Password, " \t\r\n\x00") {
			p.err(ff+".password", "The TCP-MD5 password is at most 80 characters, without spaces or line breaks.")
		}
		if len(n.Description) > 80 || (n.Description != "" && !rePrint.MatchString(n.Description)) {
			p.err(ff+".description", "The description is at most 80 printable characters.")
		}
	}
}

func validateIMS(p *problems, s Site) {
	ims := s.IMS
	if !ims.Enabled {
		return
	}
	const f = "ims."
	if !slices.ContainsFunc(s.DNNs, func(d DNN) bool { return strings.EqualFold(d.Name, ims.DNN) }) {
		p.err(f+"dnn", "The IMS data network %q is not one of the DNNs: add it (saving the EasyIMS settings adds it).", ims.DNN)
	}
	if len(ims.PCSCF) == 0 {
		p.warn(f+"pcscf", "No P-CSCF address: phones on the %s DNN are not told where the IMS is.", ims.DNN)
	}
	for k, a := range ims.PCSCF {
		if ip, ok := parseV4(a); !ok || badHost(ip) != "" {
			p.err(fmt.Sprintf("%spcscf[%d]", f, k), "P-CSCF %q is not a usable IPv4 address.", a)
		}
	}
	if ims.PCSCFIdentity != "" {
		if !reFQDN.MatchString(ims.PCSCFIdentity) || len(ims.PCSCFIdentity) > 253 {
			p.err(f+"pcscf_identity", "The P-CSCF identity must be a host name, e.g. pcscf.%s.", ZoneIMS(s))
		}
		if !has4G(s.CoreType) {
			p.warn(f+"pcscf_identity", "Rx is a 4G interface (the PCRF): a 5G-only core has no PCRF, so the P-CSCF peer is not configured.")
		}
		if ims.PCSCFAddress == "" && ims.DNS == "" {
			p.warn(f+"pcscf_address", "Rx stays off until the P-CSCF's Rx address, or EasyIMS's DNS (to resolve its identity), is given.")
		}
	} else if ims.PCSCFAddress != "" {
		p.err(f+"pcscf_identity", "Give the P-CSCF's Diameter identity (EasyIMS: pcscf.%s).", ZoneIMS(s))
	}
	if ims.N5 && !has5G(s.CoreType) {
		p.warn(f+"n5", "N5 is the 5G policy interface (PCF): a 4G-only core has no PCF.")
	}
	// L2: the PCRF, the SCP and BIND listen on host-local addresses; the
	// IMS-facing address is EasyIMS's way in.
	if s.Network.Mode == ModeL2 && PerNFL2(s) == nil && (s.Network.L2 == nil || s.Network.L2.IMSFacing == nil) {
		p.warn("network.l2.ims_facing", "EasyIMS can't reach the PCRF, SCP or DNS: give the core an IMS-facing address (network.l2.ims_facing).")
	}
	if ims.PCSCFAddress != "" {
		if a, ok := parseV4(ims.PCSCFAddress); !ok || badHost(a) != "" {
			p.err(f+"pcscf_address", "The P-CSCF's Rx address %q is not a usable IPv4 address.", ims.PCSCFAddress)
		}
	}
	if ims.PCSCFPort < 1 || ims.PCSCFPort > 65535 {
		p.err(f+"pcscf_port", "The P-CSCF's Diameter port must be 1 to 65535.")
	}
	if ims.DNS != "" {
		if a, ok := parseV4(ims.DNS); !ok || badHost(a) != "" {
			p.err(f+"dns", "EasyIMS's DNS %q is not a usable IPv4 address.", ims.DNS)
		}
	} else {
		p.warn(f+"dns", "Without EasyIMS's DNS, the ims domain is not delegated: phones and the PCRF cannot resolve IMS names through this core.")
	}
	if ims.XCAP && !slices.ContainsFunc(s.DNNs, func(d DNN) bool { return strings.EqualFold(d.Name, XCAPDNN) }) {
		p.err(f+"xcap", "The xcap DNN is missing: add it (saving the EasyIMS settings adds it), or turn xcap off.")
	}
	if ims.SMSOverIMS != "" && !strings.HasPrefix(ims.SMSOverIMS, "sip:") && !strings.HasPrefix(ims.SMSOverIMS, "sips:") {
		p.err(f+"sms_over_ims", "SMS over IMS needs the SMSC's SIP URI (sip:smsc.ims.mnc001.mcc001.3gppnetwork.org:7090;transport=tcp).")
	}
	if ims.SMSOverIMS != "" && !has4G(s.CoreType) {
		p.warn(f+"sms_over_ims", "SMS over IMS is set by the HSS: a 5G-only core has none.")
	}
	if ims.EPDG != "" {
		if a, ok := parseV4(ims.EPDG); !ok || badHost(a) != "" {
			p.err(f+"epdg", "The ePDG address %q is not a usable IPv4 address.", ims.EPDG)
		}
	}
	validateEPDGAddresses(p, s)
	if o := ims.EPDGS2b; o != nil {
		for _, c := range []struct {
			k string
			v int
		}{{"path_failure_hold", o.PathFailureHold}, {"echo_interval", o.EchoInterval}} {
			if c.v < 0 || c.v > 3600 {
				p.err(f+"epdg_s2b."+c.k, "Whole seconds from 0 to 3600.")
			}
		}
		if o.EchoInterval > 0 && o.EchoInterval < 60 {
			p.warn(f+"epdg_s2b.echo_interval", "Below 60 seconds the SMF logs a warning (TS 23.007 20.1 asks for at least 60).")
		}
		if o.PathFailureHold > 0 && !has4G(s.CoreType) {
			p.warn(f+"epdg_s2b", "S2b is a 4G interface: a 5G-only core has no ePDG sessions.")
		}
	}
	if len(ims.AAAPeers) > 4 {
		p.err(f+"aaa_peers", "At most 4 AAA servers.")
	}
	for k, a := range ims.AAAPeers {
		ff := fmt.Sprintf("%saaa_peers[%d]", f, k)
		if !reFQDN.MatchString(a.Identity) {
			p.err(ff+".identity", "Give the AAA server's Diameter identity (a host name such as aaa.epc.mnc001.mcc001.3gppnetwork.org).")
		}
		if ip, ok := parseV4(a.Address); !ok || badHost(ip) != "" {
			p.err(ff+".address", "The AAA server's address %q is not a usable IPv4 address.", a.Address)
		}
		if a.Port < 0 || a.Port > 65535 {
			p.err(ff+".port", "The AAA server's Diameter port must be 1 to 65535 (0: 3868).")
		}
		if !has4G(s.CoreType) {
			p.warn(ff+".identity", "VoWiFi peers with the HSS and SMF over Diameter: a 5G-only core has no HSS.")
		}
	}
	if EPDGOn(s) && s.Network.Mode == ModeL2 && PerNFL2(s) == nil {
		p.warn("network.l2.per_nf", "The ePDG (ims.epdg / ims.aaa_peers) cannot reach the SMF (S2b), the UPF (S2b-U) or the HSS (SWx/S6b): in this L2 plan they listen on host-local addresses. Give every function its own address (network.l2.per_nf), or use L3 mode.")
	}
	if ims.ShareMetrics && s.Network.Mode == ModeL2 && PerNFL2(s) == nil {
		p.warn(f+"share_metrics", "In L2 mode the NFs' metrics listen on host-local addresses: EasyIMS cannot read them. Use L3 mode.")
	}
	for k, a := range ims.Sources {
		if ip, ok := parseV4(a); !ok || badHost(ip) != "" {
			p.err(fmt.Sprintf("%ssources[%d]", f, k), "EasyIMS source %q is not a usable IPv4 address.", a)
		}
	}
	for k, n := range ims.Networks {
		if _, ok := parseV4Prefix(n); !ok {
			if _, ok := parseV4(n); !ok {
				p.err(fmt.Sprintf("%snetworks[%d]", f, k), "EasyIMS network %q is not an IPv4 prefix or address.", n)
			}
		}
	}
}

// validateGTPUBuffers checks the GTP-U socket buffer sizes of the UPF or
// SGW-U (nf is "upf" or "sgwu"); they apply to both backends.
func validateGTPUBuffers(p *problems, nf string, rx, tx int) {
	for _, b := range []struct {
		field string
		v     int
	}{{nf + ".receive_buffer", rx}, {nf + ".transmit_buffer", tx}} {
		if b.v < 0 || b.v > MaxGTPUBuffer {
			p.err(b.field, "A GTP-U buffer is 0 to %d bytes (0: the kernel default).", MaxGTPUBuffer)
		}
	}
}

// imsVoiceOffered reports whether phones can get IMS voice from this core:
// the EasyIMS settings are on, or a data network hands out a P-CSCF.
func imsVoiceOffered(s Site) bool {
	if imsOn(s) {
		return true
	}
	for _, d := range s.DNNs {
		if len(d.PCSCF) > 0 {
			return true
		}
	}
	return false
}

// validateEPDGAddresses checks ims.epdg_nodes and ims.epdg_swu: usable IPv4
// addresses, no duplicates, none equal to ims.epdg or to an address the plan
// already uses (the P-CSCF, EasyIMS's DNS, an AAA server or a core
// function's listener), and no address in both lists.
func validateEPDGAddresses(p *problems, s Site) {
	ims := s.IMS
	if len(ims.EPDGNodes) == 0 && len(ims.EPDGSWu) == 0 {
		return
	}
	const f = "ims."
	used := map[string]string{}
	claim := func(v, who string) {
		if a, ok := parseV4(v); ok {
			if _, dup := used[a.String()]; !dup {
				used[a.String()] = who
			}
		}
	}
	claim(ims.PCSCFAddress, "the P-CSCF's Rx address")
	for _, a := range ims.PCSCF {
		claim(a, "a P-CSCF address")
	}
	claim(ims.DNS, "EasyIMS's DNS")
	for _, a := range ims.AAAPeers {
		claim(a.Address, "an AAA server")
	}
	for _, l := range Listeners(s) {
		claim(l.Address, "the "+strings.ToUpper(l.NF))
	}
	own := map[string]string{}
	if a, ok := parseV4(ims.EPDG); ok {
		own[a.String()] = "ims.epdg"
	}
	check := func(field string, list []string) {
		seen := map[string]bool{}
		for k, v := range list {
			ff := fmt.Sprintf("%s%s[%d]", f, field, k)
			a, ok := parseV4(v)
			switch {
			case !ok:
				p.err(ff, "%q is not an IPv4 address.", v)
				continue
			case badHost(a) != "":
				p.err(ff, "%s %s.", a, badHost(a))
				continue
			}
			key := a.String()
			switch {
			case seen[key]:
				p.err(ff, "%s is listed twice.", key)
			case own[key] != "":
				p.err(ff, "%s is already %s; give each address once.", key, own[key])
			case used[key] != "":
				p.err(ff, "%s is already used by %s.", key, used[key])
			}
			seen[key] = true
		}
		for _, v := range list {
			if a, ok := parseV4(v); ok {
				if _, taken := own[a.String()]; !taken {
					own[a.String()] = "ims." + field
				}
			}
		}
	}
	check("epdg_nodes", ims.EPDGNodes)
	check("epdg_swu", ims.EPDGSWu)
	if len(ims.EPDGSWu) > 0 && ims.EPDG == "" {
		p.warn(f+"epdg_swu", "The ePDG name is published only while the ePDG address (ims.epdg) is set: these addresses are not answered yet.")
	}
}
