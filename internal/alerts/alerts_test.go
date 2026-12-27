package alerts

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)

func find(as []Alert, rule, key string) *Alert {
	for i := range as {
		if as[i].Rule == rule && as[i].Key == key {
			return &as[i]
		}
	}
	return nil
}

func TestServices(t *testing.T) {
	in := Input{Now: t0, Units: []Unit{
		{Name: "a.service", LoadState: "loaded", ActiveState: "active", UnitFileState: "enabled"},
		{Name: "b.service", LoadState: "loaded", ActiveState: "inactive", UnitFileState: "enabled"},
		{Name: "c.service", LoadState: "loaded", ActiveState: "inactive", UnitFileState: "disabled"},
		{Name: "d.service", LoadState: "loaded", ActiveState: "failed", UnitFileState: "disabled"},
		{Name: "e.service", LoadState: "not-found", ActiveState: "inactive"},
	}}
	got := Evaluate(in)
	if len(got) != 2 || find(got, RuleServiceDown, "b.service") == nil || find(got, RuleServiceDown, "d.service") == nil {
		t.Fatalf("got %+v", got)
	}
	in.Standby = true
	got = Evaluate(in)
	if len(got) != 1 || got[0].Key != "d.service" {
		t.Fatalf("standby: only failed units count, got %+v", got)
	}
}

func TestDisk(t *testing.T) {
	cases := []struct {
		free uint64
		sev  string
	}{{50, ""}, {15, SevWarning}, {5, SevCritical}, {0, SevCritical}}
	for _, c := range cases {
		got := Evaluate(Input{Now: t0, Disks: []Disk{{Mount: "/", Total: 100, Free: c.free}}})
		if c.sev == "" && len(got) != 0 || c.sev != "" && (len(got) != 1 || got[0].Severity != c.sev) {
			t.Errorf("free %d: %+v", c.free, got)
		}
	}
	if len(Evaluate(Input{Now: t0, Disks: []Disk{{Mount: "/x"}}})) != 0 {
		t.Error("a file system of size 0 is skipped")
	}
}

func TestCert(t *testing.T) {
	cases := []struct {
		after time.Time
		sev   string
	}{
		{t0.AddDate(0, 0, 90), ""}, {t0.AddDate(0, 0, 20), SevWarning}, {t0.AddDate(0, 0, 3), SevCritical},
		{t0.Add(-time.Hour), SevCritical}, {time.Time{}, ""},
	}
	for _, c := range cases {
		got := Evaluate(Input{Now: t0, CertNotAfter: c.after})
		if c.sev == "" && len(got) != 0 || c.sev != "" && (len(got) != 1 || got[0].Severity != c.sev) {
			t.Errorf("%v: %+v", c.after, got)
		}
	}
}

func TestHA(t *testing.T) {
	if got := Evaluate(Input{Now: t0, HA: &HA{HealthOK: true}}); len(got) != 0 {
		t.Fatalf("healthy pair: %+v", got)
	}
	got := Evaluate(Input{Now: t0, HA: &HA{PeerLost: true, Isolated: true, HealthText: "x", Failing: []string{"mariadb"},
		Alerts: []HAAlert{{Key: "k", Level: "critical", Text: "t", Since: t0.Add(-time.Hour)}}}})
	for _, k := range []string{"peer-lost", "isolated", "health", "ctl-k"} {
		if find(got, RuleHAState, k) == nil {
			t.Errorf("missing %s in %+v", k, got)
		}
	}
	if a := find(got, RuleHAState, "ctl-k"); a.Since.IsZero() || a.Severity != SevCritical {
		t.Errorf("controller alert: %+v", a)
	}
}

func TestOSRestart(t *testing.T) {
	got := Evaluate(Input{Now: t0, RebootRequired: true, RestartServices: []string{"a", "b", "c", "d", "e", "f", "g"}})
	if len(got) != 2 || got[0].Severity != SevInfo {
		t.Fatalf("%+v", got)
	}
}

func TestTracker(t *testing.T) {
	var tr Tracker
	c1 := cond(RuleDiskLow, "/", SevWarning, "a", "")
	c2 := cond(RuleServiceDown, "x", SevCritical, "b", "")
	out := tr.Apply([]Alert{c1, c2, c2}, t0)
	if len(out) != 2 || out[0].Rule != RuleServiceDown || !out[0].Since.Equal(t0) || !out[0].Firing {
		t.Fatalf("%+v", out)
	}
	out = tr.Apply([]Alert{c1}, t0.Add(time.Minute))
	if len(out) != 1 || !out[0].Since.Equal(t0) {
		t.Fatalf("since must stay: %+v", out)
	}
	tr.Apply(nil, t0.Add(2*time.Minute))
	out = tr.Apply([]Alert{c1}, t0.Add(3*time.Minute))
	if !out[0].Since.Equal(t0.Add(3 * time.Minute)) {
		t.Fatalf("cleared condition restarts: %+v", out)
	}
}
