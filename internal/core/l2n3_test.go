package core

import "testing"

func TestFillN3(t *testing.T) {
	oneNIC := HostFacts{DefaultInterface: "ens18", MgmtAddress: "192.0.2.10/24", Interfaces: []HostIf{
		{Name: "lo", Kind: "loopback", Addresses: []string{"127.0.0.1/8"}},
		{Name: "ens18", Kind: "ethernet", Addresses: []string{"192.0.2.10/24", "fe80::1/64"}},
	}}
	twoAddr := HostFacts{DefaultInterface: "ens18", MgmtAddress: "192.0.2.10/24", Interfaces: []HostIf{
		{Name: "lo", Kind: "loopback", Addresses: []string{"127.0.0.1/8"}},
		{Name: "ens18", Kind: "ethernet", Addresses: []string{"192.0.2.10/24", "192.0.2.11/24"}},
		{Name: "eo5g0", Kind: "dummy", Addresses: []string{"198.51.100.1/32"}},
	}}
	threeAddr := HostFacts{DefaultInterface: "ens18", MgmtAddress: "192.0.2.10/24", Interfaces: []HostIf{
		{Name: "ens18", Kind: "ethernet", Addresses: []string{"192.0.2.10/24", "192.0.2.11/24"}},
		{Name: "ens19", Kind: "ethernet", Addresses: []string{"198.51.100.5/24"}},
	}}
	mgmt := func() *Binding { return &Binding{Interface: "ens18", Address: "192.0.2.10/24"} }
	l2 := func(ct string, n3 *Binding) Site {
		s := Site{CoreType: ct, Network: Networking{Mode: ModeL2, L2: &L2{S1MME: mgmt(), S1U: mgmt(), N2: mgmt(), N3: n3}}}
		if ct == Core5G {
			s.Network.L2.S1MME, s.Network.L2.S1U = nil, nil
		}
		return s
	}
	cases := []struct {
		name string
		s    Site
		h    HostFacts
		want string // N3 address after; "" = left empty
		did  bool
	}{
		{"both, one NIC one address: no candidate (S1-U has it)", l2(CoreBoth, nil), oneNIC, "", false},
		{"both, a second address: it", l2(CoreBoth, &Binding{}), twoAddr, "192.0.2.11/24", true},
		{"both, two candidates: left to the client", l2(CoreBoth, nil), threeAddr, "", false},
		{"both, the interface narrows it", l2(CoreBoth, &Binding{Interface: "ens19"}), threeAddr, "198.51.100.5/24", true},
		{"5g only: the management address", l2(Core5G, nil), oneNIC, "192.0.2.10/24", true},
		{"given: kept", l2(CoreBoth, &Binding{Interface: "ens18", Address: "192.0.2.99/24"}), twoAddr, "192.0.2.99/24", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			did := FillN3(&c.s, c.h)
			got := ""
			if n3 := c.s.Network.L2.N3; n3 != nil {
				got = n3.Address
			}
			if did != c.did || got != c.want {
				t.Errorf("FillN3 = %v, N3 %q; want %v, %q", did, got, c.did, c.want)
			}
		})
	}
	// L3 and 4G-only plans are left alone.
	s := l2(Core4G, nil)
	if FillN3(&s, twoAddr) || s.Network.L2.N3 != nil {
		t.Error("4G-only plan got an N3")
	}
	s = l2(CoreBoth, nil)
	s.Network.Mode = ModeL3
	if FillN3(&s, twoAddr) {
		t.Error("L3 plan got an N3")
	}
	// Defaults fill it on a host with a second address.
	if d := defaultsL2(twoAddr); d.Network.L2.N3 == nil || d.Network.L2.N3.Address != "192.0.2.11/24" {
		t.Errorf("Defaults N3 = %+v", d.Network.L2.N3)
	}
}
