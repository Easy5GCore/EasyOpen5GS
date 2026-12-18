package core

import (
	"strings"
	"testing"
)

func problemFields(ps []Problem, sev string) []string {
	var out []string
	for _, p := range ps {
		if p.Severity == sev {
			out = append(out, p.Field)
		}
	}
	return out
}

func TestValidateDNS(t *testing.T) {
	for _, c := range []struct {
		name  string
		dns   CoreDNS
		epdg  string
		err   string // field of the first error; "" none
		warn  string
		edit  func(*Site)
		clean bool
	}{
		{name: "clean", dns: CoreDNS{Clients: []string{"198.51.100.0/24", "192.0.2.9"}, Records: []DNSRecord{{Name: "wo.example.net", Address: "192.0.2.60"}}}, epdg: "192.0.2.50"},
		{name: "bad client", dns: CoreDNS{Clients: []string{"198.51.100.0/24", "nope"}}, err: "dns.clients[1]"},
		{name: "open resolver", dns: CoreDNS{Clients: []string{"0.0.0.0/0"}}, warn: "dns.clients[0]"},
		{name: "no dot", dns: CoreDNS{Records: []DNSRecord{{Name: "portal", Address: "192.0.2.60"}}}, err: "dns.records[0].name"},
		{name: "bad label", dns: CoreDNS{Records: []DNSRecord{{Name: "a_b.example.net", Address: "192.0.2.60"}}}, err: "dns.records[0].name"},
		{name: "long label", dns: CoreDNS{Records: []DNSRecord{{Name: strings.Repeat("a", 64) + ".example.net", Address: "192.0.2.60"}}}, err: "dns.records[0].name"},
		{name: "bad address", dns: CoreDNS{Records: []DNSRecord{{Name: "a.example.net", Address: "127.0.0.1"}}}, err: "dns.records[0].address"},
		{name: "duplicate", dns: CoreDNS{Records: []DNSRecord{{Name: "a.example.net", Address: "192.0.2.60"}, {Name: "A.example.net.", Address: "192.0.2.61"}}}, err: "dns.records[1].name"},
		{name: "core name", dns: CoreDNS{Records: []DNSRecord{{Name: "nrf.5gc.mnc001.mcc001.3gppnetwork.org", Address: "192.0.2.60"}}}, err: "dns.records[0].name"},
		{name: "same as epdg", dns: CoreDNS{Records: []DNSRecord{{Name: "epdg.epc.mnc001.mcc001.pub.3gppnetwork.org", Address: "192.0.2.60"}}}, epdg: "192.0.2.50", err: "dns.records[0].name"},
		{name: "bad epdg", epdg: "224.0.0.1", err: "ims.epdg"},
		{name: "l2 without address", dns: CoreDNS{Clients: []string{"198.51.100.0/24"}}, err: "dns.clients", edit: func(s *Site) {
			s.IMS.Enabled = false
			s.Network.Mode = ModeL2
			s.Network.L2 = nil
		}},
	} {
		s, h := siteL3EasyIMSFull()
		s.DNS, s.IMS.EPDG = c.dns, c.epdg
		if c.edit != nil {
			s, h = siteL2Both()
			s.DNS = c.dns
		}
		ps := Validate(s, h)
		var got string
		for _, f := range problemFields(ps, SeverityError) {
			if strings.HasPrefix(f, "dns.") || f == "ims.epdg" {
				got = f
				break
			}
		}
		if got != c.err {
			t.Errorf("%s: error field %q, want %q (%v)", c.name, got, c.err, ps)
		}
		if c.warn != "" && !strings.Contains(strings.Join(problemFields(ps, SeverityWarning), " "), c.warn) {
			t.Errorf("%s: no warning on %s", c.name, c.warn)
		}
	}
}

func TestDNSClientsAuto(t *testing.T) {
	s, _ := siteL3DNSClients()
	Normalize(&s)
	got := strings.Join(DNSClients(s), " ")
	if got != "198.51.100.128/25 203.0.113.64/26 10.60.0.0/24 192.0.2.50" { // the ePDG joins as a client
		t.Errorf("clients %q", got)
	}
	if a := AutoDNSClients(s); len(a) != 1 || a[0] != "10.60.0.0/24" {
		t.Errorf("auto clients %v", a)
	}
	// An ePDG inside a listed client network adds nothing: the ACL, and so
	// BIND, stays as it was.
	s.DNS.Clients = append(s.DNS.Clients, "192.0.2.0/24")
	if got := strings.Join(DNSClients(s), " "); got != "198.51.100.128/25 203.0.113.64/26 192.0.2.0/24 10.60.0.0/24" {
		t.Errorf("covered ePDG: clients %q", got)
	}
}

// Without DNS clients or an ePDG the BIND files do not change.
func TestNoDNSClientsNoChange(t *testing.T) {
	s, h := siteL3EasyIMSFull()
	base := renderBindOptions(s)
	if strings.Contains(base, "clients") {
		t.Fatal("clients ACL rendered without clients")
	}
	s.DNS = CoreDNS{}
	Resolve(&s, h)
	if renderBindOptions(s) != base || len(ownZones(s)) != 0 {
		t.Error("an empty DNS section changed the BIND files")
	}
}

// Clients with the EasyIMS settings off: BIND still listens on its /32.
func TestBindClientsWithoutIMS(t *testing.T) {
	s, h := siteL3Both()
	s.DNS.Clients = []string{"198.51.100.0/24"}
	Resolve(&s, h)
	Normalize(&s)
	o := renderBindOptions(s)
	for _, w := range []string{"listen-on port 53 { 127.0.0.1; " + DNSServiceAddress(s) + "; };", "allow-query { localhost; clients; };", "allow-recursion { localhost; clients; };", `acl "clients" { 198.51.100.0/24; };`} {
		if !strings.Contains(o, w) {
			t.Errorf("missing %q in\n%s", w, o)
		}
	}
	if strings.Contains(o, "easyims") {
		t.Error("easyims ACL without IMS")
	}
}
