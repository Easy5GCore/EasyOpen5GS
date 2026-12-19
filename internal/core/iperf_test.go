package core

import (
	"slices"
	"strings"
	"testing"
)

func iperfSite(c IPerf) Site {
	s, _ := siteL3EasyIMSFull()
	s.IPerf = c
	return s
}

func TestIPerfIsOffByDefaultAndRendersNothing(t *testing.T) {
	s := iperfSite(IPerf{})
	if got := IPerfAddresses(s); got != nil {
		t.Errorf("off: %v", got)
	}
	files, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Path == IPerfUnitPath {
			t.Error("the unit is rendered while the server is off")
		}
	}
	_, dis := Units(s)
	if !slices.Contains(dis, IPerfUnit) {
		t.Errorf("off: the unit is not disabled: %v", dis)
	}
}

func TestIPerfAddressesPortsAndUnit(t *testing.T) {
	s := iperfSite(IPerf{Enabled: true})
	addrs := IPerfAddresses(s)
	if len(addrs) != 1 {
		t.Fatalf("default: %v", addrs)
	}
	n := s.Clone()
	Normalize(&n)
	for _, d := range n.DNNs {
		if d.Purpose != "" && d.Gateway == addrs[0] {
			t.Errorf("the default is the %s network", d.Purpose)
		}
	}
	if got := IPerfListen(s); len(got) != 4 || got[0] != addrs[0]+":5201" || got[3] != addrs[0]+":5204" {
		t.Errorf("listen %v", got)
	}
	if IPerfPorts(s) != "5201-5204" {
		t.Errorf("ports %q", IPerfPorts(s))
	}
	two := iperfSite(IPerf{Enabled: true, DNNs: []string{"INTERNET", "ims", "internet"}, BasePort: 6000, Instances: 2, BitrateLimit: 100})
	if got := IPerfAddresses(two); len(got) != 2 {
		t.Errorf("two networks: %v", got)
	}
	if IPerfPorts(two) != "6000-6001" || IPerfPorts(iperfSite(IPerf{Enabled: true, Instances: 1})) != "5201" {
		t.Errorf("ports %q", IPerfPorts(two))
	}
	if eps := IPerfEndpoints(two); len(eps) != 2 || len(eps[0].Ports) != 2 || eps[0].Ports[1] != 6001 {
		t.Errorf("endpoints %+v", eps)
	}
	if len(IPerfEndpoints(iperfSite(IPerf{}))) != 0 {
		t.Error("endpoints while off")
	}
	files, err := Render(two)
	if err != nil {
		t.Fatal(err)
	}
	var unit string
	for _, f := range files {
		if f.Path == IPerfUnitPath {
			unit = f.Content
			if !slices.Equal(f.Units, []string{IPerfUnit}) {
				t.Errorf("a change restarts %v", f.Units)
			}
		}
	}
	for _, want := range []string{"easyopen5gs-agent iperf3 -base-port 6000 -instances 2 -rcv-timeout 0 -idle-timeout 0 -bitrate-limit 100 -max-duration 0 ", "DynamicUser=yes", "CapabilityBoundingSet=\n"} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit lacks %q:\n%s", want, unit)
		}
	}
	en, _ := Units(two)
	if !slices.Contains(en, IPerfUnit) {
		t.Errorf("enable %v", en)
	}
}

func TestIPerfValidate(t *testing.T) {
	has := func(c IPerf, field, sev string) bool {
		s := iperfSite(c)
		Normalize(&s)
		_, h := siteL3EasyIMSFull()
		for _, p := range Validate(s, h) {
			if p.Field == field && p.Severity == sev {
				return true
			}
		}
		return false
	}
	if has(IPerf{Enabled: true}, "iperf.base_port", SeverityError) {
		t.Error("the defaults are refused")
	}
	for name, c := range map[string]struct {
		c     IPerf
		field string
	}{
		"low port":   {IPerf{BasePort: 80}, "iperf.base_port"},
		"high port":  {IPerf{BasePort: 65535, Instances: 4}, "iperf.base_port"},
		"instances":  {IPerf{Instances: 33}, "iperf.instances"},
		"negative":   {IPerf{Instances: -1}, "iperf.instances"},
		"timeout":    {IPerf{ReceiveTimeout: 4000}, "iperf.receive_timeout"},
		"idle":       {IPerf{IdleTimeout: -1}, "iperf.idle_timeout"},
		"bitrate":    {IPerf{BitrateLimit: 200000}, "iperf.bitrate_limit"},
		"duration":   {IPerf{MaxDuration: 100000}, "iperf.max_duration"},
		"unknown":    {IPerf{DNNs: []string{"nope"}}, "iperf.dnns[0]"},
		"speed port": {IPerf{Enabled: true, BasePort: 8080, Instances: 2}, "iperf.base_port"},
	} {
		if name == "speed port" {
			s := iperfSite(c.c)
			s.SpeedTest = SpeedTest{Port: 8081}
			Normalize(&s)
			_, h := siteL3EasyIMSFull()
			found := false
			for _, p := range Validate(s, h) {
				found = found || (p.Field == c.field && p.Severity == SeverityError)
			}
			if !found {
				t.Errorf("%s: not refused", name)
			}
			continue
		}
		if !has(c.c, c.field, SeverityError) {
			t.Errorf("%s: not refused", name)
		}
	}
	if !has(IPerf{Enabled: true, DNNs: []string{"ims"}}, "iperf.dnns", SeverityWarning) {
		t.Error("no warning for an IMS network")
	}
}
