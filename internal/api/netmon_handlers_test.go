package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/netmon"
)

func netmonAPI(t *testing.T, audits *[]audit.Entry, perms ...auth.Permission) (humatest.TestAPI, *netmon.Manager) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "iperf3")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := netmon.New(netmon.Config{IPerfBin: bin, PingBin: filepath.Join(dir, "no-ping"),
		Gateway: func(context.Context, netip.Addr) (string, string, bool) { return "192.0.2.1", "internet", true }})
	_, api := humatest.New(t)
	p := &auth.Principal{UserID: 1, Username: "support", Permissions: map[auth.Permission]bool{}}
	for _, x := range perms {
		p.Permissions[x] = true
	}
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) { next(huma.WithValue(ctx, principalKey, p)) })
	s := &Server{api: api, d: Deps{Log: slog.New(slog.DiscardHandler), NetMon: m},
		onAudit: func(e audit.Entry) { *audits = append(*audits, e) }}
	s.registerNetMon()
	return api, m
}

func TestNetMonViewReportsAvailability(t *testing.T) {
	var au []audit.Entry
	api, _ := netmonAPI(t, &au, auth.PermNetMonRead)
	r := api.Get("/netmon")
	if r.Code != http.StatusOK {
		t.Fatalf("get: %d %s", r.Code, r.Body)
	}
	if !strings.Contains(r.Body.String(), `"available":true`) {
		t.Errorf("available should reflect the stub iperf3: %s", r.Body)
	}
	if !strings.Contains(r.Body.String(), `"duration_s"`) {
		t.Errorf("defaults should carry the safety cap: %s", r.Body)
	}
}

func TestNetMonViewNeedsPermission(t *testing.T) {
	var au []audit.Entry
	api, _ := netmonAPI(t, &au) // no perms
	if r := api.Get("/netmon"); r.Code != http.StatusForbidden {
		t.Errorf("without netmon.read: %d", r.Code)
	}
	// netmon's RBAC mirrors iperf's: a role has netmon.run exactly when it has
	// iperf.run, and netmon.read exactly when it has iperf.read.
	has := func(perms []auth.Permission, p auth.Permission) bool {
		for _, x := range perms {
			if x == p {
				return true
			}
		}
		return false
	}
	for _, role := range auth.BuiltinRoles {
		if has(role.Permissions, auth.PermNetMonRun) != has(role.Permissions, auth.PermIPerfRun) {
			t.Errorf("role %s: netmon.run=%v but iperf.run=%v (they must match)", role.Name, has(role.Permissions, auth.PermNetMonRun), has(role.Permissions, auth.PermIPerfRun))
		}
		if has(role.Permissions, auth.PermNetMonRead) != has(role.Permissions, auth.PermIPerfRead) {
			t.Errorf("role %s: netmon.read=%v but iperf.read=%v (they must match)", role.Name, has(role.Permissions, auth.PermNetMonRead), has(role.Permissions, auth.PermIPerfRead))
		}
	}
}

func TestNetMonStartRejectsBadIP(t *testing.T) {
	var au []audit.Entry
	api, _ := netmonAPI(t, &au, auth.PermNetMonRead, auth.PermNetMonRun)
	r := api.Post("/netmon/start", map[string]any{"ip": "192.0.2.6; reboot", "direction": "download"})
	if r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad ip: %d %s", r.Code, r.Body)
	}
	// A target that is not in any pool is refused too (no live session).
	r = api.Post("/netmon/start", map[string]any{"ip": "203.0.113.9", "direction": "download"})
	if r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("non-UE target: %d %s", r.Code, r.Body)
	}
	fails := 0
	for _, e := range au {
		if e.Action == "netmon.start" && e.Result == audit.ResultFailure {
			fails++
		}
	}
	if fails != 2 {
		t.Errorf("expected 2 audited failures, got %d: %+v", fails, au)
	}
}
