package core

import (
	"slices"
	"strings"
	"testing"
)

func hasProblem(ps []Problem, field, sev string) bool {
	for _, p := range ps {
		if p.Field == field && p.Severity == sev {
			return true
		}
	}
	return false
}

// L2 with an address per function: the L3 allocator from the given start,
// never .1, every function and BIND on the interface as a host address with
// the subnet's prefix, no routing.
func TestL2PerNF(t *testing.T) {
	s, h := siteL2PerNF(CoreBoth)()
	if ps := Validate(s, h); HasErrors(ps) {
		t.Fatalf("errors: %+v", ps)
	}
	pn := s.Network.L2.PerNF
	if pn.NFAddresses["mme"] != "198.51.100.30" || pn.NFAddresses["nrf"] == "" {
		t.Errorf("addresses: %v", pn.NFAddresses)
	}
	if pn.DNSAddress != "198.51.100.46" { // the 17th after .30: 16 functions, then BIND
		t.Errorf("dns %q", pn.DNSAddress)
	}
	seen := map[string]bool{}
	for nf, a := range pn.NFAddresses {
		if seen[a] || strings.HasSuffix(a, ".1") {
			t.Errorf("%s: %s duplicate or .1", nf, a)
		}
		seen[a] = true
	}
	// S1-U (SGW-U) and N3 (UPF) both bind UDP 2152: different addresses.
	if pn.NFAddresses["sgwu"] == pn.NFAddresses["upf"] {
		t.Error("SGW-U and UPF share an address")
	}
	n := Network(s)
	// The functions', BIND's and the NTP service's addresses.
	if len(n.ExtraAddresses) != 18 || n.Transit != nil || len(n.Advertise) != 0 || len(n.Dummies) != 0 {
		t.Errorf("network: %d extra, transit %v, advertise %v, dummies %v", len(n.ExtraAddresses), n.Transit, n.Advertise, n.Dummies)
	}
	for _, b := range n.ExtraAddresses {
		if b.Interface != "ens18" || !strings.HasSuffix(b.Address, "/24") {
			t.Errorf("extra address %+v", b)
		}
	}
	// Every listener is on its function's own address (none on loopback but
	// the metrics nobody reads), the RAN ones included.
	for _, l := range Listeners(s) {
		if l.Role == "metrics" {
			continue
		}
		if l.Address != pn.NFAddresses[l.NF] {
			t.Errorf("%s/%s on %s, want %s", l.NF, l.Role, l.Address, pn.NFAddresses[l.NF])
		}
	}
	// BIND on its own address: EasyIMS can ask it; no IMS-facing address needed.
	v := IMSViewOf(s)
	if v.DNSAddress != pn.DNSAddress || !v.PCRFReachable || !v.SCPReachable || v.PCRFAddress != pn.NFAddresses["pcrf"] {
		t.Errorf("view: %+v", v)
	}
	if hasProblem(Validate(s, h), "network.l2.ims_facing", SeverityWarning) {
		t.Error("ims_facing warned in the per-NF plan")
	}
	// The ePDG reaches everything it needs.
	needs := v.EPDGNeeds
	if len(needs) != 7 { // S2b-C, S2b-U, SWx and S6b over tcp and sctp, DNS
		t.Fatalf("needs: %+v", needs)
	}
	for _, nd := range needs {
		if !nd.Reachable || nd.Address == "" {
			t.Errorf("not reachable: %+v", nd)
		}
	}
	if needs[0].Address != pn.NFAddresses["smf"] || needs[1].Address != pn.NFAddresses["upf"] {
		t.Errorf("needs: %+v", needs[:2])
	}
	// The ePDG is a BIND client.
	if !slices.Contains(DNSClients(s), "192.0.2.50") {
		t.Errorf("DNS clients: %v", DNSClients(s))
	}
}

// The start address is asked for, never assumed, and the plan is validated.
func TestL2PerNFValidation(t *testing.T) {
	s, h := siteL2PerNF(CoreBoth)()
	mut := func(f func(*L2PerNF)) Site {
		c := s.Clone()
		f(c.Network.L2.PerNF)
		return c
	}
	cases := []struct {
		name  string
		site  Site
		field string
	}{
		{"no start", mut(func(p *L2PerNF) { p.Start = ""; p.NFAddresses = nil; p.DNSAddress = "" }), "network.l2.per_nf.start"},
		{"start outside", mut(func(p *L2PerNF) { p.Start = "203.0.113.30" }), "network.l2.per_nf.start"},
		{"too little room", mut(func(p *L2PerNF) { p.Start = "198.51.100.245"; p.NFAddresses = nil; p.DNSAddress = "" }), "network.l2.per_nf.start"},
		{"bad subnet", mut(func(p *L2PerNF) { p.Subnet = "nonsense" }), "network.l2.per_nf.subnet"},
		{"no interface", mut(func(p *L2PerNF) { p.Interface = "" }), "network.l2.per_nf.interface"},
		{"missing interface", mut(func(p *L2PerNF) { p.Interface = "nope0" }), "network.l2.per_nf.interface"},
		{"duplicate", mut(func(p *L2PerNF) { p.NFAddresses["upf"] = p.NFAddresses["sgwu"] }), "network.l2.per_nf.nf_addresses.upf"},
		{"host address elsewhere", mut(func(p *L2PerNF) { p.Interface = "ens19" }), "network.l2.per_nf.subnet"},
		{"pool address", mut(func(p *L2PerNF) { p.NFAddresses["nrf"] = "10.60.0.5" }), "network.l2.per_nf.nf_addresses.nrf"},
		{"network address", mut(func(p *L2PerNF) { p.NFAddresses["nrf"] = "198.51.100.0" }), "network.l2.per_nf.nf_addresses.nrf"},
	}
	for _, c := range cases {
		if !hasProblem(Validate(c.site, h), c.field, SeverityError) {
			t.Errorf("%s: no error on %s: %+v", c.name, c.field, Validate(c.site, h))
		}
	}
	// Nothing is allocated without a start.
	n := mut(func(p *L2PerNF) { p.Start = ""; p.NFAddresses = nil; p.DNSAddress = "" })
	Normalize(&n)
	if len(n.Network.L2.PerNF.NFAddresses) != 0 {
		t.Errorf("allocated without a start: %v", n.Network.L2.PerNF.NFAddresses)
	}
	// A different start moves everything.
	m := mut(func(p *L2PerNF) { p.Start = "198.51.100.100"; p.NFAddresses = nil; p.DNSAddress = "" })
	Normalize(&m)
	if m.Network.L2.PerNF.NFAddresses["mme"] != "198.51.100.100" {
		t.Errorf("start ignored: %v", m.Network.L2.PerNF.NFAddresses)
	}
}

// An older L2 plan (no per_nf) renders as before: host-local functions, the
// bindings on the host, and an ePDG gets a warning (it cannot reach them).
func TestL2LegacyWithEPDG(t *testing.T) {
	s, h := siteL2EasyIMS()
	ims := s.IMS
	ims.EPDG = "192.0.2.50"
	ims.AAAPeers = []AAAPeer{{Identity: "aaa.epc.mnc001.mcc001.3gppnetwork.org", Address: "192.0.2.80"}}
	ApplyIMS(&s, ims)
	ps := Validate(s, h)
	if HasErrors(ps) || !hasProblem(ps, "network.l2.per_nf", SeverityWarning) {
		t.Errorf("problems: %+v", ps)
	}
	for _, nd := range IMSViewOf(s).EPDGNeeds {
		if nd.Interface != "DNS" && nd.NF != "upf" && nd.Reachable { // the UPF is on N3 in 5G
			t.Errorf("host-local listener reported reachable: %+v", nd)
		}
	}
	if PerNFL2(s) != nil || OwnAddresses(s) {
		t.Error("legacy plan reports per-NF addresses")
	}
}

// L3 keeps working with the shared helpers: the ePDG's needs are reachable.
func TestEPDGNeedsL3(t *testing.T) {
	s, _ := siteL3EasyIMSFull()
	ims := s.IMS
	ims.EPDG = "192.0.2.50"
	ApplyIMS(&s, ims)
	for _, nd := range EPDGNeeds(s) {
		if !nd.Reachable {
			t.Errorf("L3: %+v", nd)
		}
	}
}

func TestEPDGOpens(t *testing.T) {
	s, _ := siteL2PerNF(CoreBoth)()
	for _, c := range []struct{ nf, role, want string }{
		{"smf", "gtpc", "epdg"}, {"upf", "gtpu", "epdg"}, {"hss", "diameter", "aaa"}, {"smf", "diameter", "aaa"}, {"pcrf", "diameter", ""}, {"hss", "diameter-tls", ""},
	} {
		if g := EPDGOpens(s, c.nf, c.role); g != c.want {
			t.Errorf("EPDGOpens(%s, %s) = %q, want %q", c.nf, c.role, g, c.want)
		}
	}
	if !slices.Equal(EPDGSources(s), []string{"192.0.2.50"}) || !slices.Equal(AAASources(s), []string{"192.0.2.80"}) {
		t.Errorf("sources: %v %v", EPDGSources(s), AAASources(s))
	}
}
