package core

import (
	"reflect"
	"strings"
	"testing"
)

// The S2a block of smf.yaml: off by default and while the TWAG is off, the
// same four keys as s2b while it is on; the s2b block does not change.
func TestTWAGS2aRender(t *testing.T) {
	s, _ := siteL3TWAG()
	got := renderedSMF(t, s)
	for _, want := range []string{
		"  s2b:\n    replace_cross_peer: true\n    peer_restart_cleanup: false\n    path_failure_hold: 90\n    echo_interval: 60\n",
		"  s2a:\n    replace_cross_peer: true\n    peer_restart_cleanup: true\n    path_failure_hold: 120\n    echo_interval: 60\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("smf.yaml lacks\n%s\nin\n%s", want, got)
		}
	}

	// S2a off: no s2a key, and the s2b output is byte for byte what it was.
	off := s.Clone()
	off.TWAG.Enabled = false
	noS2a := renderedSMF(t, off)
	if strings.Contains(noS2a, "s2a") {
		t.Error("s2a rendered while the TWAG is off")
	}
	plain := s.Clone()
	plain.TWAG = TWAG{}
	if renderedSMF(t, plain) != noS2a {
		t.Error("the TWAG settings change smf.yaml while it is off")
	}
	if !strings.Contains(noS2a, "  s2b:\n    replace_cross_peer: true\n") {
		t.Error("s2b lost")
	}
	// the s2b part is identical with S2a on and off
	cut := func(x string) string { return x[strings.Index(x, "  s2b:"):strings.Index(x, "  s2a:")] }
	if on := cut(got); !strings.HasPrefix(noS2a[strings.Index(noS2a, "  s2b:"):], on) {
		t.Errorf("s2b block changed:\n%s", on)
	}

	// enabled with all options off, or echo_interval alone: no s2a key
	for _, o := range []*TWAGS2a{nil, {}, {EchoInterval: 30}} {
		x := s.Clone()
		x.TWAG.S2a = o
		Normalize(&x)
		if renderedSMF(t, x) != noS2a {
			t.Errorf("%+v changed smf.yaml", o)
		}
	}
	// replace only: no echo_interval; S2a does not need the IMS settings
	x := s.Clone()
	x.IMS.Enabled = false
	x.TWAG.S2a = &TWAGS2a{ReplaceCrossPeer: true}
	r := renderedSMF(t, x)
	if !strings.Contains(r, "  s2a:\n    replace_cross_peer: true\n    peer_restart_cleanup: false\n    path_failure_hold: 0\n") || strings.Contains(r, "echo_interval") {
		t.Errorf("replace only:\n%s", r)
	}
	if strings.Contains(r, "s2b:") {
		t.Error("s2b rendered with the IMS settings off")
	}
}

func TestTWAGSources(t *testing.T) {
	s, _ := siteL3TWAG()
	if got := TWAGSources(s); !reflect.DeepEqual(got, []string{"192.0.2.61", "192.0.2.62"}) {
		t.Fatalf("sources %v", got)
	}
	s.TWAG.Nodes = []string{" 192.0.2.62 ", "192.0.2.61", "192.0.2.62"}
	Normalize(&s)
	if got := TWAGSources(s); !reflect.DeepEqual(got, []string{"192.0.2.62", "192.0.2.61"}) {
		t.Fatalf("deduplicated %v", got)
	}
	s.TWAG.Enabled = false
	if TWAGSources(s) != nil || TWAGOpens(s, "smf", "gtpc") {
		t.Error("an off TWAG opens something")
	}
	s.TWAG.Enabled = true
	for nf, role := range map[string]string{"smf": "gtpc", "upf": "gtpu"} {
		if !TWAGOpens(s, nf, role) {
			t.Errorf("%s %s not open to the TWAG", nf, role)
		}
	}
	for _, c := range [][2]string{{"smf", "diameter"}, {"hss", "diameter"}, {"smf", "pfcp"}, {"mme", "s1ap"}} {
		if TWAGOpens(s, c[0], c[1]) {
			t.Errorf("%s %s opened to the TWAG", c[0], c[1])
		}
	}
	// the TWAG reaches the SMF and UPF on the addresses the ePDG uses
	need := TWAGNeeds(s)
	epdg := EPDGNeeds(s)
	if len(need) != 2 || need[0].Port != 2123 || need[1].Port != 2152 {
		t.Fatalf("needs %+v", need)
	}
	if need[0].Address != epdg[0].Address || need[1].Address != epdg[1].Address || need[0].Address == "" {
		t.Errorf("TWAG %s/%s, ePDG %s/%s", need[0].Address, need[1].Address, epdg[0].Address, epdg[1].Address)
	}
}

func TestTWAGValidate(t *testing.T) {
	base, h := siteL3TWAG()
	field := func(s Site, f string, sev string) bool {
		for _, p := range Validate(s, h) {
			if p.Field == f && p.Severity == sev {
				return true
			}
		}
		return false
	}
	if ps := Validate(base, h); HasErrors(ps) {
		t.Fatalf("fixture: %+v", ps)
	}
	for _, c := range []struct {
		name string
		mut  func(*Site)
		f    string
		sev  string
	}{
		{"bad node", func(s *Site) { s.TWAG.Nodes = []string{"x"} }, "twag.nodes[0]", "error"},
		{"loopback node", func(s *Site) { s.TWAG.Nodes = []string{"127.0.0.1"} }, "twag.nodes[0]", "error"},
		{"twice", func(s *Site) { s.TWAG.Nodes = []string{"192.0.2.61", "192.0.2.61"} }, "twag.nodes[1]", "error"},
		{"an ePDG address", func(s *Site) { s.TWAG.Nodes = []string{"192.0.2.51"} }, "twag.nodes[0]", "error"},
		{"no nodes", func(s *Site) { s.TWAG.Nodes = nil }, "twag.nodes", "warning"},
		{"no wifi DNN", func(s *Site) { s.DNNs = s.DNNs[:len(s.DNNs)-1] }, "dnns", "error"},
		{"wifi announced", func(s *Site) { s.DNNs[len(s.DNNs)-1].Announce = true }, "dnns", "warning"},
		{"tiny pool", func(s *Site) { s.DNNs[len(s.DNNs)-1].Subnet = "10.64.0.0/30" }, "dnns", "error"},
		{"hold range", func(s *Site) { s.TWAG.S2a.PathFailureHold = 4000 }, "twag.s2a.path_failure_hold", "error"},
		{"echo low", func(s *Site) { s.TWAG.S2a.EchoInterval = 30 }, "twag.s2a.echo_interval", "warning"},
	} {
		s := base.Clone()
		c.mut(&s)
		if !field(s, c.f, c.sev) {
			t.Errorf("%s: no %s on %s in %+v", c.name, c.sev, c.f, Validate(s, h))
		}
	}
	// off: the Wi-Fi data network is not required
	off := base.Clone()
	off.TWAG.Enabled = false
	off.DNNs = off.DNNs[:len(off.DNNs)-1]
	if field(off, "dnns", "error") {
		t.Error("an off TWAG demands the wifi DNN")
	}
}

// The Wi-Fi pool: its own /24 from 10.64.0.0, the gateway (the TWAG's
// virtual gateway) is .1, NAT like internet, never announced, never BGP
// even when EasyIMS is linked.
func TestWifiDNN(t *testing.T) {
	s, _ := siteL3EasyIMSFull()
	d := WifiDNN(s)
	if d.Name != "wifi" || d.Subnet != "10.64.0.0/24" || d.Gateway != "10.64.0.1" || !d.NAT || d.Announce || d.Purpose != DNNPurposeWifi {
		t.Fatalf("%+v", d)
	}
	if d.MTU != s.DNNs[0].MTU || strings.Join(d.DNS, ",") != strings.Join(s.DNNs[0].DNS, ",") {
		t.Errorf("not like internet: %+v", d)
	}
	s.DNNs = append(s.DNNs, DNN{Name: "other", Subnet: "10.64.0.0/22", NAT: true})
	if d := WifiDNN(s); d.Subnet != "10.64.4.0/24" {
		t.Errorf("skips taken pools: %s", d.Subnet)
	}
	// linking EasyIMS announces every pool but the Wi-Fi one
	s, _ = siteL3EasyIMSFull()
	s.DNNs = append(s.DNNs, WifiDNN(s))
	s.IMS.Enabled = false
	ims := s.IMS
	ims.Enabled = true
	ApplyIMS(&s, ims)
	for _, x := range s.DNNs {
		if x.Name == "wifi" && x.Announce {
			t.Error("the wifi pool is announced")
		}
	}
	// a DNN called wifi is the Wi-Fi one without saying so
	s2 := Site{DNNs: []DNN{{Name: "WiFi", Subnet: "10.64.0.0/24"}}}
	Normalize(&s2)
	if s2.DNNs[0].Purpose != DNNPurposeWifi {
		t.Errorf("purpose %q", s2.DNNs[0].Purpose)
	}
}

// Every field of the TWAG section documents itself (the API's Explain text).
func TestTWAGDocCoverage(t *testing.T) {
	var walk func(rt reflect.Type, path string)
	walk = func(rt reflect.Type, path string) {
		for rt.Kind() == reflect.Pointer {
			rt = rt.Elem()
		}
		for i := 0; i < rt.NumField(); i++ {
			f := rt.Field(i)
			if f.Tag.Get("doc") == "" {
				t.Errorf("%s.%s has no doc tag", path, f.Name)
			}
			if ft := f.Type; ft.Kind() == reflect.Pointer && ft.Elem().Kind() == reflect.Struct {
				walk(ft, path+"."+f.Name)
			}
		}
	}
	walk(reflect.TypeOf(TWAG{}), "TWAG")
	walk(reflect.TypeOf(TWAGNeed{}), "TWAGNeed")
}
