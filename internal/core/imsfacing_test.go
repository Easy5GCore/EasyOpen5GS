package core

import "testing"

// The L2 IMS-facing address: validated like the RAN bindings, warned about
// when missing, reported to EasyIMS (IMSViewOf).
func TestIMSFacingAddress(t *testing.T) {
	s, h := siteL2EasyIMS()
	if x := IMSFacingAddress(s); x != "198.51.100.21" {
		t.Fatalf("IMSFacingAddress = %q", x)
	}
	v := IMSViewOf(s)
	if v.PCRFAddress != "198.51.100.21" || !v.PCRFReachable || v.SCPAddress != "198.51.100.21" || !v.SCPReachable || v.DNSAddress != "198.51.100.21" {
		t.Errorf("view: %+v", v)
	}
	for _, p := range Validate(s, h) {
		if p.Field == "network.l2.ims_facing" {
			t.Errorf("unexpected problem: %+v", p)
		}
	}

	// Without it: one warning, nothing reachable.
	u := s.Clone()
	u.Network.L2.IMSFacing = nil
	if IMSFacingAddress(u) != "" {
		t.Error("IMSFacingAddress without one")
	}
	v = IMSViewOf(u)
	if v.PCRFReachable || v.SCPReachable || v.DNSAddress != "" {
		t.Errorf("view without: %+v", v)
	}
	warned := false
	for _, p := range Validate(u, h) {
		if p.Field == "network.l2.ims_facing" && p.Severity == SeverityWarning {
			warned = true
		}
	}
	if !warned {
		t.Error("no ims_facing warning")
	}

	// IMS off: kept, but unused (not on the host, not rendered).
	off := s.Clone()
	off.IMS.Enabled = false
	Normalize(&off)
	if off.Network.L2.IMSFacing == nil || IMSFacingAddress(off) != "" {
		t.Error("IMS off: kept but unused")
	}
	for _, b := range Network(off).ExtraAddresses {
		if b.Address == "198.51.100.21/24" {
			t.Error("IMS off: the IMS-facing address is still added to the host")
		}
	}

	// Bad values are errors on the binding's fields.
	for _, c := range []struct{ iface, addr, field string }{
		{"ens18", "127.0.0.5/8", "network.l2.ims_facing.address"},
		{"ens18", "198.51.100.21", "network.l2.ims_facing.address"},
		{"nope0", "198.51.100.21/24", "network.l2.ims_facing.interface"},
		{"ens19", "198.51.100.20/24", "network.l2.ims_facing.address"}, // the management address, on another NIC
	} {
		b := s.Clone()
		b.Network.L2.IMSFacing = &Binding{Interface: c.iface, Address: c.addr}
		found := false
		for _, p := range Validate(b, h) {
			if p.Field == c.field && p.Severity == SeverityError {
				found = true
			}
		}
		if !found {
			t.Errorf("%s %s: no error on %s", c.iface, c.addr, c.field)
		}
	}
	// Sharing the management address (same interface and prefix) is fine.
	m := s.Clone()
	m.Network.L2.IMSFacing = &Binding{Interface: "ens18", Address: "198.51.100.20/24"}
	if ps := Validate(m, h); HasErrors(ps) {
		t.Errorf("management address as IMS-facing: %+v", ps)
	}
}
