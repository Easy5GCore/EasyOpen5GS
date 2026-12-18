package core

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func speedSite(t *testing.T, st SpeedTest) Site {
	t.Helper()
	s, _ := siteL3EasyIMSFull()
	s.SpeedTest = st
	return s
}

func TestSpeedTestAddresses(t *testing.T) {
	s, _ := siteL3EasyIMSFull()
	for _, d := range s.DNNs {
		t.Logf("dnn %s %s gw %s purpose %q", d.Name, d.Subnet, d.Gateway, d.Purpose)
	}
	if got := SpeedTestAddresses(speedSite(t, SpeedTest{Disabled: true})); got != nil {
		t.Errorf("off: %v", got)
	}
	def := SpeedTestAddresses(speedSite(t, SpeedTest{}))
	if len(def) != 1 {
		t.Fatalf("default: %v", def)
	}
	// The default is the first plain data network, never the IMS or XCAP one.
	n := s.Clone()
	Normalize(&n)
	var want string
	for _, d := range n.DNNs {
		if d.Purpose == "" {
			want = d.Gateway
			break
		}
	}
	if def[0] != want {
		t.Errorf("default address %s, want the internet DNN's gateway %s", def[0], want)
	}
	two := SpeedTestAddresses(speedSite(t, SpeedTest{DNNs: []string{"INTERNET", "ims", "internet"}}))
	if len(two) != 2 || two[0] != want {
		t.Errorf("named (case-insensitive, deduplicated): %v", two)
	}
	if got := SpeedTestListen(speedSite(t, SpeedTest{})); len(got) != 1 || !strings.HasSuffix(got[0], ":80") {
		t.Errorf("default port: %v", got)
	}
	if got := SpeedTestListen(speedSite(t, SpeedTest{Port: 8080})); !strings.HasSuffix(got[0], ":8080") {
		t.Errorf("port: %v", got)
	}
}

func TestSpeedTestValidate(t *testing.T) {
	_, h := siteL3EasyIMSFull()
	has := func(st SpeedTest, field, sev string) bool {
		for _, p := range Validate(speedSite(t, st), h) {
			if p.Field == field && p.Severity == sev {
				return true
			}
		}
		return false
	}
	if has(SpeedTest{}, "speedtest.port", SeverityError) {
		t.Error("the defaults must be valid")
	}
	if !has(SpeedTest{Port: 70000}, "speedtest.port", SeverityError) {
		t.Error("port 70000 accepted")
	}
	if !has(SpeedTest{Port: -1}, "speedtest.port", SeverityError) {
		t.Error("port -1 accepted")
	}
	if !has(SpeedTest{DNNs: []string{"nope"}}, "speedtest.dnns[0]", SeverityError) {
		t.Error("an unknown data network accepted")
	}
	if !has(SpeedTest{DNNs: []string{"ims"}}, "speedtest.dnns", SeverityWarning) {
		t.Error("no warning for the IMS data network")
	}
	if has(SpeedTest{Disabled: true, DNNs: []string{"ims"}}, "speedtest.dnns", SeverityWarning) {
		t.Error("an off speed test must not warn about its networks")
	}
}

func TestSpeedTestRender(t *testing.T) {
	_, h := siteL3EasyIMSFull()
	off := speedSite(t, SpeedTest{Disabled: true})
	files, err := Render(off)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Path == SpeedTestUnitPath {
			t.Error("the unit is rendered while the speed test is off")
		}
	}
	en, dis := Units(off)
	if slices.Contains(en, SpeedTestUnit) || !slices.Contains(dis, SpeedTestUnit) {
		t.Errorf("off: enable %v disable %v", en, dis)
	}
	on := speedSite(t, SpeedTest{DNNs: []string{"internet", "ims"}, Port: 8080})
	if HasErrors(Validate(on, h)) {
		t.Fatalf("%v", Validate(on, h))
	}
	files, err = Render(on)
	if err != nil {
		t.Fatal(err)
	}
	var unit string
	for _, f := range files {
		if f.Path == SpeedTestUnitPath {
			unit = f.Content
			if len(f.Units) != 1 || f.Units[0] != SpeedTestUnit {
				t.Errorf("unit's units: %v", f.Units)
			}
		}
	}
	if !strings.Contains(unit, "speedtest 10.") || !strings.Contains(unit, ":8080") || strings.Count(unit, ":8080") != 2 {
		t.Errorf("unit does not list both listeners:\n%s", unit)
	}
	for _, want := range []string{"CAP_NET_BIND_SERVICE", "DynamicUser=yes", "NoNewPrivileges=yes"} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit lacks %s", want)
		}
	}
	en, dis = Units(on)
	if !slices.Contains(en, SpeedTestUnit) || slices.Contains(dis, SpeedTestUnit) {
		t.Errorf("on: enable %v disable %v", en, dis)
	}
}

// An absent speedtest field means on (new plans, plans saved before the
// feature); only an explicit "disabled" turns it off.
func TestSpeedTestOnByDefault(t *testing.T) {
	var s Site
	if err := json.Unmarshal([]byte(`{"core_type":"both"}`), &s); err != nil {
		t.Fatal(err)
	}
	if !s.SpeedTest.On() {
		t.Error("a plan without the field must have the speed test on")
	}
	if err := json.Unmarshal([]byte(`{"speedtest":{"disabled":true}}`), &s); err != nil || s.SpeedTest.On() {
		t.Errorf("disabled:true must turn it off (err %v)", err)
	}
	d, _ := siteL3EasyIMSFull()
	if got := SpeedTestListen(d); len(got) != 1 || !strings.HasSuffix(got[0], ":80") {
		t.Errorf("a plan with no speedtest settings listens on %v, want the internet gateway on 80", got)
	}
	if n, _ := Units(d); !slices.Contains(n, SpeedTestUnit) {
		t.Error("the unit is not enabled by default")
	}
}
