package core

import (
	"fmt"
	"slices"
	"strconv"
)

// nfInfo is one Open5GS network function.
type nfInfo struct {
	name     string
	order    int    // canonical position, 1-based; also the metrics octet
	loopback string // Open5GS package default address
	metrics  bool   // the NF renders a metrics block (the package default has one; the SGW-U's is the fork's optional relay-counter server)
	in4g     bool
	in5g     bool
}

// nfTable is the canonical NF order (it drives allocation, file order and
// the metrics addresses). SEPP is never enabled.
var nfTable = []nfInfo{
	{"mme", 1, "127.0.0.2", true, true, false},
	{"sgwc", 2, "127.0.0.3", true, true, false},
	{"sgwu", 3, "127.0.0.6", true, true, false},
	{"smf", 4, "127.0.0.4", true, true, true},
	{"upf", 5, "127.0.0.7", true, true, true},
	{"hss", 6, "127.0.0.8", true, true, false},
	{"pcrf", 7, "127.0.0.9", true, true, false},
	{"amf", 8, "127.0.0.5", true, false, true},
	{"nrf", 9, "127.0.0.10", true, true, true},
	{"scp", 10, "127.0.0.200", true, true, true},
	{"ausf", 11, "127.0.0.11", true, false, true},
	{"udm", 12, "127.0.0.12", true, false, true},
	{"udr", 13, "127.0.0.20", true, false, true},
	{"pcf", 14, "127.0.0.13", true, false, true},
	{"nssf", 15, "127.0.0.14", true, false, true},
	{"bsf", 16, "127.0.0.15", true, false, true},
}

// LegacyDummyInterface is the single dummy that held every /32 before each
// function got its own (dummy-<nf>); kept for migration and UI filtering.
const LegacyDummyInterface = "eo5gs0"

// DummyPrefix starts every per-function dummy interface name in L3 mode
// (dummy-mme, ..., dummy-dns).
const DummyPrefix = "dummy-"

// DummyDNS names the dummy interface holding BIND's /32 (the "nf" argument
// of DummyName for it).
const DummyDNS = "dns"

// DummyNTP names the dummy interface holding the NTP service /32.
const DummyNTP = "ntp"

// DummyName is the dummy interface that holds the /32 of an NF (or of BIND
// for DummyDNS) in L3 mode.
func DummyName(nf string) string { return DummyPrefix + nf }

// IsCoreDummy reports whether name is a dummy interface the core creates:
// dummy-<nf> for a known NF, dummy-dns, or the legacy single dummy.
func IsCoreDummy(name string) bool {
	if name == LegacyDummyInterface {
		return true
	}
	if name == DummyName(DummyDNS) || name == DummyName(DummyNTP) {
		return true
	}
	for _, n := range nfTable {
		if name == DummyName(n.name) {
			return true
		}
	}
	return false
}

// TunInterface is the UE-facing TUN device the UPF uses.
const TunInterface = "ogstun"

// NATUnit loads the UE NAT nftables file.
const NATUnit = "easyopen5gs-nat.service"

// Well-known ports.
var rolePorts = map[string]int{
	"sbi":      7777,
	"gtpc":     2123,
	"gtpu":     2152,
	"pfcp":     8805,
	"s1ap":     36412,
	"ngap":     38412,
	"diameter": 3868,
	// freeDiameter also listens on its TLS port (SecPort) on the ListenOn
	// address, TCP and SCTP; SecPort = 0 does not turn it off (lab-checked).
	"diameter-tls": 5868,
	"metrics":      9090,
}

func nfByName(name string) (nfInfo, bool) {
	for _, n := range nfTable {
		if n.name == name {
			return n, true
		}
	}
	return nfInfo{}, false
}

// AllNFs lists every NF EasyOpen5GS can run, in canonical order.
func AllNFs() []string {
	out := make([]string, len(nfTable))
	for i, n := range nfTable {
		out[i] = n.name
	}
	return out
}

// EnabledNFs lists the NFs a core type runs, in canonical order. 4G keeps
// NRF and SCP because the SMF (PGW-C) still registers over SBI.
func EnabledNFs(coreType string) []string {
	var out []string
	for _, n := range nfTable {
		switch coreType {
		case Core4G:
			if n.in4g {
				out = append(out, n.name)
			}
		case Core5G:
			if n.in5g {
				out = append(out, n.name)
			}
		case CoreBoth:
			out = append(out, n.name)
		}
	}
	return out
}

func has4G(coreType string) bool { return coreType == Core4G || coreType == CoreBoth }
func has5G(coreType string) bool { return coreType == Core5G || coreType == CoreBoth }

// Unit is the systemd unit of an NF.
func Unit(nf string) string { return "open5gs-" + nf + "d.service" }

// Units returns the units to enable (BIND, the core type's NFs and the
// NAT loader, in restart order) and to disable (every other Open5GS unit,
// SEPP included).
func Units(s Site) (enable []string, disable []string) {
	s = s.Clone()
	Normalize(&s)
	on := map[string]bool{}
	for _, nf := range EnabledNFs(s.CoreType) {
		on[nf] = true
		enable = append(enable, Unit(nf))
	}
	enable = append(enable, NATUnit, DNSUnit)
	for _, nf := range append(AllNFs(), "sepp") {
		if !on[nf] {
			disable = append(disable, Unit(nf))
		}
	}
	// The speed test is on unless an administrator turned it off: running while it is on, stopped (when it
	// ever ran) while it is off.
	if s.SpeedTest.On() {
		enable = append(enable, SpeedTestUnit)
	} else {
		disable = append(disable, SpeedTestUnit)
	}
	// The iperf3 server is off until an administrator turns it on.
	if s.IPerf.Enabled {
		enable = append(enable, IPerfUnit)
	} else {
		disable = append(disable, IPerfUnit)
	}
	return RestartOrder(enable), disable
}

// restartRank is the restart order: host plumbing first (ogstun must exist
// before the UPF, and the NFs resolve their peers' names through BIND when
// they start), then NRF/SCP, the 5GC control plane, the Diameter servers,
// the user plane, and the RAN-facing MME/AMF last.
var restartRank = []string{
	"systemd-sysctl.service", "systemd-networkd.service", NATUnit, ResolvedUnit, DNSUnit,
	Unit("nrf"), Unit("scp"),
	Unit("ausf"), Unit("udm"), Unit("udr"), Unit("pcf"), Unit("nssf"), Unit("bsf"),
	Unit("hss"), Unit("pcrf"), Unit("upf"), Unit("sgwu"), Unit("smf"), Unit("sgwc"),
	Unit("amf"), Unit("mme"),
}

// RestartOrder sorts units into restart order and drops duplicates. Units
// it does not know keep their relative order at the end.
func RestartOrder(units []string) []string {
	rank := func(u string) int {
		if i := slices.Index(restartRank, u); i >= 0 {
			return i
		}
		return len(restartRank)
	}
	var out []string
	for _, u := range units {
		if !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	slices.SortStableFunc(out, func(a, b string) int { return rank(a) - rank(b) })
	return out
}

// metricsAddr is where an NF's metrics server binds: 127.0.9.<order>.
func metricsAddr(nf string) string {
	n, _ := nfByName(nf)
	return "127.0.9." + strconv.Itoa(n.order)
}

// listenerSpec is one socket of an NF; ran is set for RAN-facing ones.
type listenerSpec struct {
	role, proto string
	ran         string
	when        func(coreType string) bool
}

func always(string) bool { return true }

// nfListeners lists what each NF binds, as the rendered files configure
// it. Diameter (freeDiameter ListenOn) listens on TCP and SCTP 3868, and on
// the TLS port 5868 (TCP and SCTP) as well.
var nfListeners = map[string][]listenerSpec{
	"mme": {
		{"s1ap", "sctp", "S1-MME", always},
		{"gtpc", "udp", "", always},
		{"diameter", "tcp", "", always},
		{"diameter", "sctp", "", always},
		{"diameter-tls", "tcp", "", always},
		{"diameter-tls", "sctp", "", always},
		{"metrics", "tcp", "", always},
	},
	"sgwc": {{"gtpc", "udp", "", always}, {"pfcp", "udp", "", always}, {"metrics", "tcp", "", always}},
	"sgwu": {{"pfcp", "udp", "", always}, {"gtpu", "udp", "S1-U", always}, {"metrics", "tcp", "", always}},
	"smf": {
		{"sbi", "tcp", "", always},
		{"pfcp", "udp", "", always},
		{"gtpc", "udp", "", always},
		{"gtpu", "udp", "", always},
		{"diameter", "tcp", "", has4G},
		{"diameter", "sctp", "", has4G},
		{"diameter-tls", "tcp", "", has4G},
		{"diameter-tls", "sctp", "", has4G},
		{"metrics", "tcp", "", always},
	},
	"upf": {
		{"pfcp", "udp", "", always},
		// N3 when 5G runs; in 4G-only it is just S5-U from the SGW-U.
		{"gtpu", "udp", "N3", has5G},
		{"gtpu", "udp", "", func(c string) bool { return !has5G(c) }},
		{"metrics", "tcp", "", always},
	},
	"hss":  diameterListeners,
	"pcrf": diameterListeners,
	"amf":  {{"sbi", "tcp", "", always}, {"ngap", "sctp", "N2", always}, {"metrics", "tcp", "", always}},
	"nrf":  {{"sbi", "tcp", "", always}, {"metrics", "tcp", "", always}},
	"scp":  {{"sbi", "tcp", "", always}, {"metrics", "tcp", "", always}},
	"ausf": {{"sbi", "tcp", "", always}, {"metrics", "tcp", "", always}},
	"udm":  {{"sbi", "tcp", "", always}, {"metrics", "tcp", "", always}},
	"udr":  {{"sbi", "tcp", "", always}, {"metrics", "tcp", "", always}},
	"pcf":  {{"sbi", "tcp", "", always}, {"metrics", "tcp", "", always}},
	"nssf": {{"sbi", "tcp", "", always}, {"metrics", "tcp", "", always}},
	"bsf":  {{"sbi", "tcp", "", always}, {"metrics", "tcp", "", always}},
}

// diameterListeners are the HSS's and PCRF's sockets.
var diameterListeners = []listenerSpec{
	{"diameter", "tcp", "", always}, {"diameter", "sctp", "", always},
	{"diameter-tls", "tcp", "", always}, {"diameter-tls", "sctp", "", always},
	{"metrics", "tcp", "", always},
}

// addrMap is the single source of every address in the rendered files.
type addrMap struct {
	base    map[string]string // nf -> address of all its listeners
	ran     map[string]string // "nf/role" -> RAN-facing override (L2)
	metrics map[string]bool   // NFs whose metrics listen on base (EasyIMS reads them)
}

// newAddrMap builds the map for a normalized site.
func newAddrMap(s Site) addrMap {
	m := addrMap{base: map[string]string{}, ran: map[string]string{}, metrics: map[string]bool{}}
	for _, nf := range imsMetricsNFs {
		m.metrics[nf] = imsMetrics(s, nf)
	}
	if nfs, _ := nfAddressPlan(s); nfs != nil || OwnAddresses(s) {
		for nf, a := range nfs {
			m.base[nf] = a
		}
		return m
	}
	for _, n := range nfTable {
		m.base[n.name] = n.loopback
	}
	if l2 := s.Network.L2; l2 != nil {
		set := func(key string, b *Binding) {
			if b != nil {
				if ip := cidrIP(b.Address); ip != "" {
					m.ran[key] = ip
				}
			}
		}
		if has4G(s.CoreType) {
			set("mme/s1ap", l2.S1MME)
			set("sgwu/gtpu", l2.S1U)
		}
		if has5G(s.CoreType) {
			set("amf/ngap", l2.N2)
			set("upf/gtpu", l2.N3)
		}
	}
	return m
}

// addr is where nf's role listens (and where its peers reach it).
func (m addrMap) addr(nf, role string) (string, error) {
	if _, ok := nfByName(nf); !ok {
		return "", fmt.Errorf("unknown NF %q", nf)
	}
	if _, ok := rolePorts[role]; !ok {
		return "", fmt.Errorf("unknown role %q", role)
	}
	if role == "metrics" && (!m.metrics[nf] || m.base[nf] == "") {
		return metricsAddr(nf), nil
	}
	if a, ok := m.ran[nf+"/"+role]; ok {
		return a, nil
	}
	if a := m.base[nf]; a != "" {
		return a, nil
	}
	return "", fmt.Errorf("no address for %s", nf)
}

// Listeners lists every socket the enabled NFs bind, in canonical NF order.
func Listeners(s Site) []ListenerBinding {
	s = s.Clone()
	Normalize(&s)
	m := newAddrMap(s)
	var out []ListenerBinding
	for _, nf := range EnabledNFs(s.CoreType) {
		for _, sp := range nfListeners[nf] {
			if !sp.when(s.CoreType) {
				continue
			}
			a, _ := m.addr(nf, sp.role)
			out = append(out, ListenerBinding{
				NF: nf, Role: sp.role, Proto: sp.proto, Port: rolePorts[sp.role],
				Address: a, Name: NameOf(s, nf, sp.role), External: sp.ran != "", RAN: sp.ran,
			})
		}
		// L2: the PCRF and the SCP also listen on the IMS-facing address
		// (unnamed: nothing on this host connects to it).
		if x := IMSFacingAddress(s); x != "" {
			for _, sp := range imsFacingListeners[nf] {
				if sp.when(s.CoreType) {
					out = append(out, ListenerBinding{NF: nf, Role: sp.role, Proto: sp.proto, Port: rolePorts[sp.role], Address: x})
				}
			}
		}
	}
	return out
}

// imsFacingListeners are the extra sockets on the L2 IMS-facing address:
// the PCRF's second ListenOn (Diameter and, as freeDiameter always opens
// it, its TLS port) and the SCP's second SBI server (N5, 5G only).
var imsFacingListeners = map[string][]listenerSpec{
	"pcrf": {
		{"diameter", "tcp", "", always}, {"diameter", "sctp", "", always},
		{"diameter-tls", "tcp", "", always}, {"diameter-tls", "sctp", "", always},
	},
	"scp": {{"sbi", "tcp", "", has5G}},
}
