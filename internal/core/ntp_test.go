package core

import (
	"strings"
	"testing"
)

func TestNTPAllocate(t *testing.T) {
	nfs := map[string]string{"mme": "192.0.2.97", "amf": "192.0.2.98"}
	if got := NTPAllocate("192.0.2.96/29", "", nfs, "192.0.2.99", ""); got != "192.0.2.100" {
		t.Errorf("after the NFs and BIND: %q", got)
	}
	if got := NTPAllocate("192.0.2.96/29", "", nfs, "192.0.2.99", "192.0.2.102"); got != "192.0.2.102" {
		t.Errorf("a free address of the block is kept: %q", got)
	}
	if got := NTPAllocate("192.0.2.96/29", "", nfs, "192.0.2.99", "192.0.2.99"); got != "192.0.2.100" {
		t.Errorf("BIND's address is not the NTP's: %q", got)
	}
	if got := NTPAllocate("198.51.100.0/24", "198.51.100.30", map[string]string{"mme": "198.51.100.30"}, "198.51.100.31", ""); got != "198.51.100.32" {
		t.Errorf("from the planner's start, never .1: %q", got)
	}
	if got := NTPAllocate("192.0.2.96/30", "", map[string]string{"mme": "192.0.2.97"}, "192.0.2.98", ""); got != "" {
		t.Errorf("a full block: %q", got)
	}
	// A plan whose functions were placed from .30 (an existing core): the
	// next address after them, not the block's first.
	placed := map[string]string{"mme": "198.51.100.30", "amf": "198.51.100.31", "upf": "198.51.100.48"}
	if got := NTPAllocate("198.51.100.0/24", "", placed, "198.51.100.39", ""); got != "198.51.100.49" {
		t.Errorf("after the highest: %q", got)
	}
	// Nothing after them: the first free host of the block.
	if got := NTPAllocate("192.0.2.96/29", "", map[string]string{"x": "192.0.2.102"}, "192.0.2.101", ""); got != "192.0.2.97" {
		t.Errorf("wrap: %q", got)
	}
}

// A saved plan keeps no NTP address until one is set: an upgrade never
// takes an address of the block (BIND's is filled in, as before).
func TestNormalizeLeavesNTPUnset(t *testing.T) {
	s, _ := siteL3EasyIMSFull()
	s.Network.L3.NTPAddress = ""
	Normalize(&s)
	if s.Network.L3.NTPAddress != "" || NTPServiceAddress(s) != "" {
		t.Errorf("NTP address allocated: %q", s.Network.L3.NTPAddress)
	}
	for _, d := range Network(s).Dummies {
		if d.Name == "dummy-ntp" {
			t.Error("dummy-ntp without an NTP address")
		}
	}
	f := ntpFile(s)
	if strings.Contains(f.Content, "\nallow") || f.Path != NTPChronyFile || f.Units[0] != NTPUnit {
		t.Errorf("no address, yet: %+v", f)
	}
	s.Network.L3.NTPAddress = " 192.0.2.120 "
	Normalize(&s)
	if NTPServiceAddress(s) != "192.0.2.120" || !strings.Contains(ntpFile(s).Content, "at 192.0.2.120 (UDP 123") || !strings.HasSuffix(ntpFile(s).Content, "\nallow\n") {
		t.Errorf("with an address: %q\n%s", NTPServiceAddress(s), ntpFile(s).Content)
	}
	if !IsCoreDummy("dummy-ntp") {
		t.Error("dummy-ntp is the core's")
	}
}

func TestValidateNTPAddress(t *testing.T) {
	base, _ := siteL3EasyIMSFull()
	l3 := base.Network.L3
	pool, _ := parseV4Prefix(base.DNNs[0].Subnet)
	transit, _ := parseV4Prefix(l3.TransitAddress)
	for _, c := range []struct {
		ntp, sev string
	}{
		{"", ""},
		{"192.0.2.120", ""},
		{l3.NFAddresses["mme"], SeverityError}, // the MME's
		{l3.DNSAddress, SeverityError},         // BIND's
		{"198.51.100.77", SeverityWarning},     // outside the block
		{pool.Addr().Next().String(), SeverityError},
		{transit.Masked().Addr().Next().Next().String(), SeverityError},
		{"ntp.example", SeverityError},
	} {
		s, h := siteL3EasyIMSFull()
		s.Network.L3.NTPAddress = c.ntp
		got := ""
		for _, p := range Validate(s, h) {
			if p.Field == "network.l3.ntp_address" && (got == "" || p.Severity == SeverityError) {
				got = p.Severity
			}
		}
		if got != c.sev {
			t.Errorf("%q: severity %q, want %q", c.ntp, got, c.sev)
		}
	}
	s, h := siteL2PerNF(CoreBoth)()
	s.Network.L2.PerNF.NTPAddress = s.Network.L2.PerNF.DNSAddress
	bad := false
	for _, p := range Validate(s, h) {
		bad = bad || (p.Field == "network.l2.per_nf.ntp_address" && p.Severity == SeverityError)
	}
	if !bad {
		t.Error("L2 per-NF: NTP on BIND's address accepted")
	}
}
