package api

import (
	"bytes"
	"log/slog"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Easy5GCore/EasyCore-HA/ha"
)

// install.sh waits for the API before it lifts the pair's maintenance mode.
// On a standby the API runs StandbyHandler, which answers 503 on
// /api/v1/setup/status: an upgrade of the standby then failed with "the web
// UI did not come up" and left the pair in maintenance (throwaway pair, the
// first upgrade of node b). On a node of a pair the installer must wait for a
// path the standby serves with 200.
func TestInstallWaitsForAPathTheStandbyServes(t *testing.T) {
	b, err := os.ReadFile("../../packaging/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^\[ -f "\$HA_NODE" \] && ready_path=(\S+)$`).FindSubmatch(b)
	if m == nil {
		t.Fatal("install.sh: no ready_path for a node of a pair")
	}
	if !regexp.MustCompile(`(?m)^\s*if curl .*"https://\$listen\$ready_path"`).Match(b) {
		t.Fatal("install.sh: the readiness loop does not use ready_path")
	}
	var calls []string
	h := (&Server{d: Deps{Log: slog.New(slog.DiscardHandler), HA: haFixture(t, ha.RoleStandby, &calls)}}).StandbyHandler()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", string(m[1]), nil))
	if w.Code != 200 {
		t.Fatalf("the standby answers %d on install.sh's readiness path %s", w.Code, m[1])
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/setup/status", nil))
	if w.Code == 200 {
		t.Fatal("the standby now serves /api/v1/setup/status: the HA readiness path is no longer needed")
	}
}

// An upgrade leaves the pair in maintenance mode when the operator had put
// it there. On the lab pair the installer turned maintenance on for the
// upgrade and off at the end, although the operator had turned it on
// before: the pair came out of the upgrade with automatic failover back on.
func TestInstallKeepsTheOperatorsMaintenance(t *testing.T) {
	b, err := os.ReadFile("../../packaging/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	fn := regexp.MustCompile(`(?ms)^ha_in_maintenance\(\) \{\n.*?\n\}\n`).Find(b)
	if fn == nil {
		t.Fatal("install.sh: no ha_in_maintenance()")
	}
	for _, tc := range []struct {
		status string
		want   bool
	}{
		{`{"node":"a","role":"active","maintenance":true}`, true},
		{"{\n  \"role\": \"active\",\n  \"maintenance\": true\n}", true},
		{`{"node":"a","role":"active","maintenance":false}`, false},
		{"", false}, // no answer
	} {
		// curl answers the status (and fails without one, as curl -f does).
		script := "LOG=/dev/null; HA_SOCK=/nonexistent\ncurl() { [ -n \"$STATUS\" ] && printf '%s' \"$STATUS\"; }\n" + string(fn) + "ha_in_maintenance\n"
		cmd := exec.Command("bash", "-c", script)
		cmd.Env = append(os.Environ(), "STATUS="+tc.status)
		if got := cmd.Run() == nil; got != tc.want {
			t.Errorf("status %q: in maintenance %t, want %t", tc.status, got, tc.want)
		}
	}
	// Maintenance goes on, and is lifted at the end (HA_MAINT=1), only when
	// the pair was not in maintenance already.
	// A marker file (written when the installer sets the mode, removed when it
	// lifts it) lets a rerun after an unfinished upgrade lift its own mode;
	// without a marker the operator's mode stays on.
	for _, re := range []string{
		`(?m)^\tif ha_in_maintenance; then\n\t\tif \[ -f "\$HA_MARK" \]; then\n\t\t\tstep .*\n\t\t\tHA_MAINT=1\n\t\telse\n\t\t\tstep .*\n\t\tfi\n\telse\n`,
		`(?m)^\t\trm -f "\$HA_MARK"\n\t\tstep .*\n\t\tha_maintenance true .*\n\t\tHA_MAINT=1\n\t\tmkdir -p .*\n\t\techo .*>"\$HA_MARK"\n\tfi\nfi\n`,
		`HA_MAINT=0; rm -f "\$HA_MARK"`,
	} {
		if !regexp.MustCompile(re).Match(b) {
			t.Errorf("install.sh: maintenance/marker logic does not match %s", re)
		}
	}
}

// The installer's closing text on a node of an HA pair never prints the
// first-administrator token (a standby's is stale: the pair's users replicate
// from the active node) nor the "run Core > Setup" hint; a single node does.
func TestInstallEndOnAPairNodeHidesTheToken(t *testing.T) {
	b, err := os.ReadFile("../../packaging/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(b, []byte("\ntoken=/var/lib/easyopen5gs/setup-token\n"))
	if i < 0 {
		t.Fatal("install.sh: no setup-token block")
	}
	tail := string(b[i:])
	dir := t.TempDir()
	tok := filepath.Join(dir, "setup-token")
	node := filepath.Join(dir, "node.yaml")
	if err := os.WriteFile(tok, []byte("SECRET-TOKEN-VALUE\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(haNode string) string {
		script := "LOG=/dev/null\n" + strings.ReplaceAll(tail, "/var/lib/easyopen5gs/setup-token", tok)
		cmd := exec.Command("bash", "-c", script)
		cmd.Env = append(os.Environ(), "HA_NODE="+haNode)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return string(out)
	}
	single := run(node) // no node.yaml
	if !strings.Contains(single, "SECRET-TOKEN-VALUE") || !strings.Contains(single, "Core > Setup") {
		t.Errorf("single node lost its token or hint:\n%s", single)
	}
	if err := os.WriteFile(node, []byte("id: b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pair := run(node)
	if strings.Contains(pair, "SECRET-TOKEN-VALUE") || strings.Contains(pair, "Core > Setup") || !strings.Contains(pair, "HA pair") {
		t.Errorf("pair node output:\n%s", pair)
	}
}
