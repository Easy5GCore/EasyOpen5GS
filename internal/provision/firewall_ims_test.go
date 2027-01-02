package provision

import (
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

// L2 with an IMS-facing address: the PCRF's Diameter, the SCP's SBI and
// BIND's DNS on it are open to EasyIMS (core peers) only.
func TestBindingsIMSFacing(t *testing.T) {
	h := core.HostFacts{
		Interfaces: []core.HostIf{
			{Name: "lo", Kind: "loopback", Addresses: []string{"127.0.0.1/8"}, Up: true},
			{Name: "ens18", Kind: "ethernet", Addresses: []string{"198.51.100.20/24"}, Up: true},
		},
		DefaultInterface: "ens18", MgmtAddress: "198.51.100.20",
	}
	s := core.Defaults(h)
	s.Network.Mode = core.ModeL2
	s.Network.L2.N3.Address = "198.51.100.22/24"
	s.Network.L2.IMSFacing = &core.Binding{Interface: "ens18", Address: "198.51.100.21/24"}
	ims := core.IMSDefaults(s)
	ims.PCSCF = []string{"192.0.2.70"}
	ims.PCSCFAddress, ims.DNS, ims.N5 = "192.0.2.74", "192.0.2.72", true
	ims.BGP.Address = "198.51.100.10"
	core.ApplyIMS(&s, ims)
	core.Resolve(&s, h)
	core.Normalize(&s)
	want := map[string]bool{"tcp/3868": false, "sctp/3868": false, "tcp/7777": false, "udp/53": false, "tcp/53": false}
	for _, b := range Bindings(s) {
		if b.Address != "198.51.100.21" {
			continue
		}
		k := b.Proto + "/" + b.Ports
		if _, ok := want[k]; ok {
			if b.From != network.FromCore {
				t.Errorf("%s on the IMS-facing address is from %s", k, b.From)
			}
			want[k] = true
		} else if b.From != network.FromLocal {
			t.Errorf("%s on the IMS-facing address is open (%s)", k, b.From)
		}
	}
	for k, ok := range want {
		if !ok {
			t.Errorf("no binding %s on the IMS-facing address", k)
		}
	}
}

// L3: BIND answers EasyIMS on its own /32 (the next free address of the
// block after the 16 NFs'), open to EasyIMS (core peers) only, and only
// while the IMS settings are on; the /32 is on the dummy either way.
func TestBindingsL3DNS(t *testing.T) {
	h := labHost()
	s := siteL3(h)
	core.Normalize(&s)
	if got := s.Network.L3.DNSAddress; got != "10.10.50.113" {
		t.Fatalf("dns_address %q, want 10.10.50.113", got)
	}
	dns := func(s core.Site) map[string]string {
		out := map[string]string{}
		for _, b := range Bindings(s) {
			if b.Address == "10.10.50.113" {
				out[b.Proto+"/"+b.Ports] = b.From
			}
		}
		return out
	}
	if got := dns(s); len(got) != 0 {
		t.Errorf("IMS off: bindings on BIND's /32 %v", got)
	}
	ims := core.IMSDefaults(s)
	ims.PCSCF = []string{"192.0.2.70"}
	ims.PCSCFAddress, ims.DNS = "192.0.2.74", "192.0.2.72"
	ims.BGP.Address = "203.0.113.210"
	core.ApplyIMS(&s, ims)
	core.Resolve(&s, h)
	core.Normalize(&s)
	got := dns(s)
	if len(got) != 2 || got["udp/53"] != network.FromCore || got["tcp/53"] != network.FromCore {
		t.Errorf("IMS on: bindings on BIND's /32 %v", got)
	}
	if v := core.IMSViewOf(s); v.DNSAddress != "10.10.50.113" {
		t.Errorf("IMS view dns_address %q", v.DNSAddress)
	}
}

// DNS clients: BIND's DNS opens to everyone on its /32 (its own ACL
// restricts the sources); without clients it stays open to EasyIMS only.
func TestBindingsDNSClients(t *testing.T) {
	h := labHost()
	s := siteL3(h)
	core.Normalize(&s)
	count := func() (open, other int) {
		for _, b := range Bindings(s) {
			if b.Ports == "53" && b.Address == s.Network.L3.DNSAddress {
				if b.From == network.FromAny && b.UsedBy == "BIND DNS (DNS clients)" {
					open++
				} else {
					other++
				}
			}
		}
		return
	}
	if open, _ := count(); open != 0 {
		t.Fatalf("DNS open to everyone without clients (%d)", open)
	}
	s.DNS.Clients = []string{"198.51.100.0/24"}
	if open, _ := count(); open != 2 {
		t.Errorf("udp and tcp 53 open to everyone: %d bindings, want 2", open)
	}
	// An automatic client (a DNN handing out BIND's address) opens it too.
	s.DNS.Clients = nil
	s.DNNs[0].DNS = []string{s.Network.L3.DNSAddress}
	if open, _ := count(); open != 2 {
		t.Errorf("automatic client: %d bindings, want 2", open)
	}
}

// In easydns mode BIND is stopped: port 53 closes on every address.
func TestBindingsEasyDNSMode(t *testing.T) {
	h := labHost()
	s := siteL3(h)
	s.DNS.Clients = []string{"198.51.100.0/24"}
	s = core.WithEasyDNS(s, []string{"192.0.2.30", "192.0.2.31"}, "192.0.2.40")
	core.Normalize(&s)
	for _, b := range Bindings(s) {
		if b.Ports == "53" {
			t.Errorf("53 still open: %+v", b)
		}
	}
}
