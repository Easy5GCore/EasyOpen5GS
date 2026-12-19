package hanet

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/ha"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hanode"
)

// A clock the test moves.
type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func TestHealthWindowSpansCalls(t *testing.T) {
	h, n := newHost(t)
	c := &clock{time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	n.now = c.now
	win := 60 * time.Second
	check := func(want bool, failing int, detail string) {
		t.Helper()
		got, err := n.Health(t.Context(), ha.RoleActive, win)
		if err != nil {
			t.Fatal(err)
		}
		if got.OK != want || len(got.Failing) != failing || (detail != "" && !strings.Contains(got.Detail, detail)) {
			t.Fatalf("at %s: %+v, want ok=%v failing=%d %q", c.t.Format("15:04:05"), got, want, failing, detail)
		}
	}
	check(true, 0, "")
	// A unit restarting forever never reaches "failed": it is "activating".
	h.state["open5gs-mmed.service"] = "activating"
	check(false, 0, "open5gs-mmed.service")
	c.t = c.t.Add(30 * time.Second)
	check(false, 0, "")
	c.t = c.t.Add(30 * time.Second) // exactly the window: not yet longer than it
	check(false, 0, "")
	c.t = c.t.Add(time.Second)
	check(false, 1, "")
	// It comes back: the clock starts again the next time it is down.
	h.state["open5gs-mmed.service"] = "active"
	check(true, 0, "")
	h.state["open5gs-mmed.service"] = "inactive"
	c.t = c.t.Add(time.Hour)
	check(false, 0, "")
	c.t = c.t.Add(61 * time.Second)
	got, _ := n.Health(t.Context(), ha.RoleActive, win)
	if len(got.Failing) != 1 || got.Failing[0] != "open5gs-mmed.service" {
		t.Fatalf("%+v", got)
	}
}

func TestHealthOnAStandbyChecksReadinessAndForgets(t *testing.T) {
	h, n := newHost(t)
	c := &clock{time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	n.now = c.now
	h.state["open5gs-amfd.service"] = "inactive"
	n.Health(t.Context(), ha.RoleActive, time.Minute)
	got, err := n.Health(t.Context(), ha.RoleStandby, time.Minute)
	if err != nil || !got.OK || len(got.Failing) != 0 {
		t.Fatalf("stopped units are what a standby has: %+v %v", got, err)
	}
	if len(n.since) != 0 {
		t.Fatal("the failure clock must not run through a standby period")
	}
	h.state["open5gs-amfd.service"] = "missing"
	got, _ = n.Health(t.Context(), ha.RoleStandby, time.Minute)
	if got.OK || !strings.Contains(got.Detail, "open5gs-amfd.service") {
		t.Fatalf("a unit that is not installed cannot be started on promotion: %+v", got)
	}
}

func TestHealthWithoutManagedUnits(t *testing.T) {
	h, n := newHost(t)
	if err := os.RemoveAll(h.paths.TargetWants); err != nil {
		t.Fatal(err)
	}
	for _, r := range []ha.Role{ha.RoleActive, ha.RoleStandby} {
		got, err := n.Health(t.Context(), r, time.Minute)
		if err != nil || got.OK {
			t.Fatalf("a node with nothing linked to the target is not healthy: %+v %v", got, err)
		}
	}
}

func TestUnitFiles(t *testing.T) {
	enable := []string{"open5gs-nrfd.service", "open5gs-upfd.service", core.NATUnit, core.DNSUnit, core.SpeedTestUnit, core.IPerfUnit}
	files := UnitFiles(enable)
	got := map[string]string{}
	for _, f := range files {
		got[f.Path] = f.Content
		if len(f.Units) != 0 {
			t.Errorf("%s restarts %v: a drop-in changes nothing until the next start", f.Path, f.Units)
		}
	}
	if len(files) != 6 { // the target and five managed units
		t.Fatalf("%d files: %v", len(files), got)
	}
	if _, ok := got["/etc/systemd/system/"+core.NATUnit+".d/"+DropInName]; ok {
		t.Error("the NAT loader runs on both nodes")
	}
	if !strings.Contains(got[TargetPath], "ConditionPathExists="+hanode.ActiveMarker) {
		t.Errorf("target:\n%s", got[TargetPath])
	}
	want := "# Managed by EasyOpen5GS. Edits here are overwritten: use the web UI.\n[Unit]\nPartOf=easyopen5gs-ha-active.target\nConditionPathExists=/run/easyopen5gs/ha/active\n"
	if c := got["/etc/systemd/system/open5gs-nrfd.service.d/20-easyopen5gs-ha.conf"]; c != want {
		t.Errorf("unit drop-in:\n%s", c)
	}
	for _, u := range []string{core.SpeedTestUnit, core.IPerfUnit} {
		if c := got["/etc/systemd/system/"+u+".d/20-easyopen5gs-ha.conf"]; !strings.HasSuffix(c, "After=open5gs-upfd.service\n") {
			t.Errorf("%s is not ordered after the UPF:\n%s", u, c)
		}
	}
	if c := got["/etc/systemd/system/"+core.DNSUnit+".d/20-easyopen5gs-ha.conf"]; strings.Contains(c, "After=") {
		t.Errorf("BIND carries an ordering:\n%s", c)
	}
}

func TestIsManaged(t *testing.T) {
	root := t.TempDir()
	if IsManaged(root, "open5gs-amfd.service") {
		t.Fatal("managed without a drop-in")
	}
	p := root + DropInPath("open5gs-amfd.service")
	if err := os.MkdirAll(p[:strings.LastIndex(p, "/")], 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(DropIn("open5gs-amfd.service")), 0o644); err != nil {
		t.Fatal(err)
	}
	if !IsManaged(root, "open5gs-amfd.service") {
		t.Fatal("not managed with the drop-in")
	}
}
