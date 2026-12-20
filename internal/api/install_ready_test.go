package api

import (
	"log/slog"
	"net/http/httptest"
	"os"
	"regexp"
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/ha"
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
