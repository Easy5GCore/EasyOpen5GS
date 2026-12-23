package core

import (
	"strings"
	"testing"
)

// Typed records go into the zone that holds their name (or one of their
// own), with their data made absolute; an override answers a core name
// with another address; bad records are refused.
func TestTypedRecordsAndOverrides(t *testing.T) {
	s, h := siteL3DNSClients()
	z5 := Zone5GC(s)
	nrf := "nrf." + z5
	s.DNS.Records = append(s.DNS.Records,
		DNSRecord{Name: "_sip._udp.voice.example.net", Type: "SRV", Data: "0 0 5060 sip.voice.example.net", TTL: 120},
		DNSRecord{Name: "voice.example.net", Type: "NAPTR", Data: `10 50 "s" "SIP+D2U" "" _sip._udp.voice.example.net`},
		DNSRecord{Name: "voice.example.net", Type: "TXT", Data: "carrier voice"},
		DNSRecord{Name: "v6.example.net", Type: "AAAA", Address: "2001:db8::5"},
		DNSRecord{Name: "alias." + z5, Type: "CNAME", Data: nrf},
		DNSRecord{Name: nrf, Address: "192.0.2.99", Override: true},
	)
	Normalize(&s)
	for _, p := range Validate(s, h) {
		if p.Severity == "error" {
			t.Errorf("%s: %s", p.Field, p.Message)
		}
	}
	got := map[string]ZoneRR{}
	zoneOf := map[string]string{}
	for _, z := range DNSZones(s) {
		for _, r := range z.Records {
			got[r.Name+" "+r.Type] = r
			zoneOf[r.Name+" "+r.Type] = z.Name
		}
	}
	if r := got["_sip._udp.voice.example.net. SRV"]; r.RData != "0 0 5060 sip.voice.example.net." || r.TTL != 120 || r.Rule != "local.record" {
		t.Errorf("SRV %+v", r)
	}
	if r := got["voice.example.net. NAPTR"]; r.RData != `10 50 "s" "SIP+D2U" "" _sip._udp.voice.example.net.` {
		t.Errorf("NAPTR %+v", r)
	}
	if r := got["voice.example.net. TXT"]; r.RData != `"carrier voice"` {
		t.Errorf("TXT %+v", r)
	}
	if r := got["alias."+z5+". CNAME"]; r.RData != nrf+"." || zoneOf["alias."+z5+". CNAME"] != z5 {
		t.Errorf("CNAME %+v in %s", r, zoneOf["alias."+z5+". CNAME"])
	}
	if r := got[nrf+". A"]; r.RData != "192.0.2.99" || r.Rule != "local.override" || !strings.Contains(r.Reason, "NRF") {
		t.Errorf("override %+v", r)
	}
	if got["v6.example.net. AAAA"].RData != "2001:db8::5" {
		t.Error("AAAA")
	}
	// The zone files hold them too (the core's BIND in mode local).
	files := strings.Builder{}
	rendered, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range rendered {
		if IsZoneFile(f.Path) {
			files.WriteString(f.Content)
		}
	}
	for _, want := range []string{"_sip._udp 120 ", "NAPTR", "AAAA  2001:db8::5", "CNAME " + nrf + "."} {
		if !strings.Contains(files.String(), want) {
			t.Errorf("zone files lack %q", want)
		}
	}

	bad := s.Clone()
	bad.DNS.Records = []DNSRecord{
		{Name: nrf, Address: "192.0.2.99"},                            // a core name without override
		{Name: "x.example.net", Address: "192.0.2.5", Override: true}, // nothing to override
		{Name: "s.example.net", Type: "SRV", Data: "0 0 sip.example.net"},
		{Name: nrf, Type: "CNAME", Data: "x.example.net"},
		{Name: "t.example.net", Type: "AAAA", Address: "192.0.2.1"},
		{Name: "m.example.net", Type: "MX", Data: "mail.example.net"},
	}
	errs := map[string]bool{}
	for _, p := range Validate(bad, h) {
		if p.Severity == "error" && strings.HasPrefix(p.Field, "dns.records") {
			errs[p.Field[:len("dns.records[0]")]] = true
		}
	}
	if len(errs) != 6 {
		t.Errorf("errors on %v, want all six records", errs)
	}
}
