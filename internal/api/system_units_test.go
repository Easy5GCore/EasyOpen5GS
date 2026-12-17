package api

import "testing"

// FRR and its exporter are on the Services page (Platform) although no
// settings component owns them, and FRR is never reloaded from it.
func TestExtraUnits(t *testing.T) {
	for _, u := range []string{"frr.service", "prometheus-frr-exporter.service", "easyopen5gs-api.service", "easyopen5gs-agent.service"} {
		if _, ok := extraUnits[u]; !ok {
			t.Errorf("%s is not a managed unit", u)
		}
	}
	if g := extraUnits["frr.service"][2]; g != "host" {
		t.Errorf("frr.service group = %q, want host (the Platform group)", g)
	}
	for _, c := range []struct {
		unit, action string
		refused      bool
	}{
		{"frr.service", "reload", true},
		{"frr.service", "restart", false},
		{"easyopen5gs-api.service", "stop", true},
		{"easyopen5gs-agent.service", "disable", true},
		{"easyopen5gs-api.service", "restart", false},
		{"named.service", "reload", false},
	} {
		if got := unitActionRefused(c.unit, c.action) != ""; got != c.refused {
			t.Errorf("unitActionRefused(%s, %s) refused = %v, want %v", c.unit, c.action, got, c.refused)
		}
	}
}
