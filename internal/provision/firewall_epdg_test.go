package provision

import (
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

func perNFSite(ct string) core.Site {
	h := core.HostFacts{
		Interfaces: []core.HostIf{
			{Name: "lo", Kind: "loopback", Addresses: []string{"127.0.0.1/8"}, Up: true},
			{Name: "ens18", Kind: "ethernet", Addresses: []string{"198.51.100.20/24"}, Up: true},
		},
		DefaultInterface: "ens18", MgmtAddress: "198.51.100.20",
	}
	s := core.Defaults(h)
	s.Network.Mode = core.ModeL2
	s.CoreType = ct
	s.Network.L2 = &core.L2{PerNF: &core.L2PerNF{Interface: "ens18", Subnet: "198.51.100.0/24", Start: "198.51.100.30"}}
	ims := core.IMSDefaults(s)
	ims.PCSCF = []string{"192.0.2.70"}
	ims.PCSCFAddress, ims.DNS, ims.N5 = "192.0.2.74", "192.0.2.72", true
	ims.BGP.Address = "198.51.100.10"
	ims.EPDG = "192.0.2.50"
	ims.AAAPeers = []core.AAAPeer{{Identity: "aaa.epc.mnc001.mcc001.3gppnetwork.org", Address: "192.0.2.80"}}
	core.ApplyIMS(&s, ims)
	core.Resolve(&s, h)
	core.Normalize(&s)
	return s
}

// L2 with an address per function: S2b GTP-C and GTP-U are open to the
// ePDG's address, SWx and S6b Diameter to its AAA servers, nobody else; the
// RAN-facing listeners stay open to any source.
func TestBindingsPerNFEPDG(t *testing.T) {
	s := perNFSite(core.Core4G)
	pn := s.Network.L2.PerNF.NFAddresses
	find := func(addr, proto, port string) string {
		for _, b := range Bindings(s) {
			if b.Address == addr && b.Proto == proto && b.Ports == port {
				return b.From
			}
		}
		return "(none)"
	}
	for _, c := range []struct{ addr, proto, port, from string }{
		{pn["smf"], "udp", "2123", network.FromEPDG},
		{pn["upf"], "udp", "2152", network.FromEPDG},
		{pn["hss"], "tcp", "3868", network.FromAAA},
		{pn["hss"], "sctp", "3868", network.FromAAA},
		{pn["smf"], "tcp", "3868", network.FromAAA},
		{pn["pcrf"], "tcp", "3868", network.FromCore}, // Rx: EasyIMS
		{pn["mme"], "sctp", "36412", network.FromAny}, // S1-MME: the eNodeBs
		{pn["sgwu"], "udp", "2152", network.FromAny},  // S1-U
	} {
		if got := find(c.addr, c.proto, c.port); got != c.from {
			t.Errorf("%s %s/%s from %q, want %q", c.addr, c.proto, c.port, got, c.from)
		}
	}
	// BIND on its own address is open to EasyIMS (and the ePDG as a DNS client).
	if got := find(s.Network.L2.PerNF.DNSAddress, "udp", "53"); got != network.FromCore && got != network.FromAny {
		t.Errorf("BIND from %q", got)
	}
	// 5G: the UPF's GTP-U is N3, open to any source (the ePDG included).
	s5 := perNFSite(core.CoreBoth)
	for _, b := range Bindings(s5) {
		if b.Address == s5.Network.L2.PerNF.NFAddresses["upf"] && b.Proto == "udp" && b.Ports == "2152" && b.From != network.FromAny {
			t.Errorf("5G N3 from %q", b.From)
		}
	}
	if e, a := core.EPDGSources(s), core.AAASources(s); len(e) != 1 || e[0] != "192.0.2.50" || len(a) != 1 || a[0] != "192.0.2.80" {
		t.Errorf("sources: %v %v", e, a)
	}
}

// The firewall's ePDG set holds every ePDG node address next to ims.epdg.
func TestFirewallEPDGNodes(t *testing.T) {
	s := perNFSite(core.Core4G)
	s.IMS.EPDGNodes = []string{"192.0.2.51", "192.0.2.52"}
	got := core.EPDGSources(s)
	if len(got) != 3 || got[0] != "192.0.2.50" || got[1] != "192.0.2.51" || got[2] != "192.0.2.52" {
		t.Errorf("sources: %v", got)
	}
}

// The TWAG nodes (trusted Wi-Fi, S2a) reach the SMF's GTP-C and the UPF's
// GTP-U from their own set, next to the ePDG's; nothing else opens to them.
func TestBindingsTWAG(t *testing.T) {
	s := perNFSite(core.Core4G)
	pn := s.Network.L2.PerNF.NFAddresses
	froms := func(addr, proto, port string) []string {
		var out []string
		for _, b := range Bindings(s) {
			if b.Address == addr && b.Proto == proto && b.Ports == port {
				out = append(out, b.From)
			}
		}
		return out
	}
	if got := froms(pn["smf"], "udp", "2123"); len(got) != 1 || got[0] != network.FromEPDG {
		t.Fatalf("TWAG off: %v", got)
	}
	s.TWAG = core.TWAG{Enabled: true, Nodes: []string{"192.0.2.61", "192.0.2.62"}}
	core.Normalize(&s)
	for _, c := range []struct{ addr, proto, port string }{{pn["smf"], "udp", "2123"}, {pn["upf"], "udp", "2152"}} {
		got := froms(c.addr, c.proto, c.port)
		if len(got) != 2 || got[0] != network.FromEPDG || got[1] != network.FromTWAG {
			t.Errorf("%s %s/%s from %v, want the ePDG and the TWAG", c.addr, c.proto, c.port, got)
		}
	}
	if got := froms(pn["smf"], "tcp", "3868"); len(got) != 1 || got[0] != network.FromAAA {
		t.Errorf("S6b from %v", got)
	}
	for _, b := range Bindings(s) {
		if b.From == network.FromTWAG && !(b.Proto == "udp" && (b.Ports == "2123" || b.Ports == "2152")) {
			t.Errorf("TWAG opened %+v", b)
		}
	}
	// without an ePDG the TWAG's binding stands alone
	s.IMS.EPDG, s.IMS.AAAPeers = "", nil
	core.Normalize(&s)
	if got := froms(pn["smf"], "udp", "2123"); len(got) != 1 || got[0] != network.FromTWAG {
		t.Errorf("TWAG alone: %v", got)
	}
	if got := core.TWAGSources(s); len(got) != 2 {
		t.Errorf("sources %v", got)
	}
}
