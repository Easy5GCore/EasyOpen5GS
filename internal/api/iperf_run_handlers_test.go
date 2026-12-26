package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/iperflog"
	"github.com/Easy5GCore/EasyOpen5GS/internal/iperfrun"
	"github.com/Easy5GCore/EasyOpen5GS/internal/speedlog"
)

type runUEs struct{}

func (runUEs) Resolve(_ context.Context, ip netip.Addr) (*speedlog.UE, error) {
	if ip.String() != "192.0.2.5" {
		return nil, nil
	}
	return &speedlog.UE{IMSI: "001010000000001", DNN: "internet", RAT: "5g"}, nil
}

func runAPI(t *testing.T, audits *[]audit.Entry, perms ...auth.Permission) (humatest.TestAPI, *iperfrun.Manager) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "iperf3")
	script := "#!/bin/sh\ncat <<'EOF'\n" +
		`{"event":"start","data":{"version":"iperf 3.20","timestamp":{"timemillisecs":1766000000000},"test_start":{"protocol":"TCP","num_streams":1,"blksize":131072,"duration":1,"reverse":0,"target_bitrate":0}}}` + "\n" +
		`{"event":"end","data":{"sum_sent":{"seconds":1,"bytes":1000000,"bits_per_second":8000000},"sum_received":{"seconds":1,"bytes":1000000,"bits_per_second":8000000}}}` + "\nEOF\nsleep 1\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	svc := &iperflog.Service{Store: &iperflog.MemStore{}, Resolver: runUEs{},
		Pools: func(context.Context) []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")} }}
	m := iperfrun.New(iperfrun.Config{Bin: bin, Sink: svc, Env: []string{"PATH=/usr/bin:/bin"},
		Gateway: func(context.Context, netip.Addr) (string, string, bool) { return "192.0.2.1", "internet", true }})
	_, api := humatest.New(t)
	p := &auth.Principal{UserID: 1, Username: "support", Permissions: map[auth.Permission]bool{}}
	for _, x := range perms {
		p.Permissions[x] = true
	}
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) { next(huma.WithValue(ctx, principalKey, p)) })
	s := &Server{api: api, d: Deps{Log: slog.New(slog.DiscardHandler), IPerfLog: svc, IPerfRun: m},
		onAudit: func(e audit.Entry) { *audits = append(*audits, e) }}
	s.registerIPerf()
	return api, m
}

func TestIPerfRunNeedsItsOwnPermission(t *testing.T) {
	var au []audit.Entry
	// iperf.write is not enough: running sends traffic through the user plane.
	api, _ := runAPI(t, &au, auth.PermIPerfRead, auth.PermIPerfWrite)
	body := map[string]any{"ip": "192.0.2.5", "protocol": "tcp", "direction": "download", "duration_s": 1}
	if r := api.Post("/iperf/run", body); r.Code != http.StatusForbidden {
		t.Errorf("without iperf.run: %d", r.Code)
	}
	if r := api.Post("/iperf/run/0123456789ab/stop"); r.Code != http.StatusForbidden {
		t.Errorf("stop without iperf.run: %d", r.Code)
	}
	if len(au) != 0 {
		t.Errorf("audited a refused request: %+v", au)
	}
	for _, role := range auth.BuiltinRoles {
		has := false
		for _, p := range role.Permissions {
			has = has || p == auth.PermIPerfRun
		}
		if want := role.Name == "admin" || role.Name == "operator" || role.Name == auth.RoleManager; has != want {
			t.Errorf("role %s has iperf.run = %v, want %v", role.Name, has, want)
		}
	}
}

func TestIPerfRunStartValidatesAuditsAndRefuses(t *testing.T) {
	var au []audit.Entry
	api, m := runAPI(t, &au, auth.PermIPerfRead, auth.PermIPerfRun)
	post := func(b map[string]any) int { return api.Post("/iperf/run", b).Code }
	base := func() map[string]any {
		return map[string]any{"ip": "192.0.2.5", "protocol": "tcp", "direction": "download", "duration_s": 1}
	}
	b := base()
	b["protocol"] = "udp"
	if c := post(b); c != http.StatusUnprocessableEntity { // UDP needs a rate
		t.Errorf("udp without rate: %d", c)
	}
	b = base()
	b["ip"] = "192.0.2.6; reboot"
	if c := post(b); c != http.StatusUnprocessableEntity {
		t.Errorf("bad ip: %d", c)
	}
	b = base()
	b["ip"] = "203.0.113.5" // not in a pool
	if c := post(b); c != http.StatusUnprocessableEntity {
		t.Errorf("non-UE target: %d", c)
	}
	b = base()
	b["ip"] = "192.0.2.77" // in the pool, no session
	if c := post(b); c != http.StatusUnprocessableEntity {
		t.Errorf("no session: %d", c)
	}
	b = base()
	b["rate_mbit"] = 20000
	if c := post(b); c != http.StatusUnprocessableEntity {
		t.Errorf("rate over the limit: %d", c)
	}
	r := api.Post("/iperf/run", base())
	if r.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", r.Code, r.Body)
	}
	if c := post(base()); c != http.StatusConflict {
		t.Errorf("second run to one UE: %d", c)
	}
	ok := 0
	for _, e := range au {
		if e.Action == "iperf.run" && e.Result != audit.ResultFailure {
			ok++
		}
	}
	if ok != 1 || len(au) < 6 {
		t.Errorf("audit: %d ok of %d: %+v", ok, len(au), au)
	}
	if c := api.Post("/iperf/run/ffffffffffff/stop").Code; c != http.StatusNotFound {
		t.Errorf("stop unknown: %d", c)
	}
	done := make(chan struct{})
	go func() { m.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("run did not end")
	}
	if rr := api.Get("/iperf?initiated_by=core"); rr.Code != http.StatusOK {
		t.Errorf("filter: %d", rr.Code)
	}
}
