package api

import (
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/ha"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hajoin"
)

func TestHAPagePermissions(t *testing.T) {
	var calls []string
	var au []audit.Entry
	c := haFixture(t, ha.RoleActive, &calls)

	// ha.read reads, never writes.
	viewer := haAPI(t, c, &au, auth.PermHARead)
	for _, p := range []string{"/ha/settings", "/ha/pairing", "/ha/archives", "/ha/operation"} {
		if r := viewer.Get(p); r.Code == http.StatusForbidden || r.Code == http.StatusUnauthorized {
			t.Errorf("viewer GET %s: %d", p, r.Code)
		}
	}
	writes := []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, "/ha/reseed", nil},
		{http.MethodPost, "/ha/force", map[string]any{"action": "release", "confirm": "release node a"}},
		{http.MethodPost, "/ha/dissolve", map[string]any{"dry_run": true}},
		{http.MethodPut, "/ha/settings/upstream", map[string]any{"upstream_rid": "198.51.100.1"}},
		{http.MethodPut, "/ha/settings/transit-bfd", map[string]any{"enabled": true}},
		{http.MethodPost, "/ha/pairing/offer", nil},
		{http.MethodDelete, "/ha/pairing/offer", nil},
		{http.MethodGet, "/ha/pairing/peer-certificate?address=198.51.100.11", nil},
		{http.MethodPost, "/ha/pairing/session", map[string]any{"mode": "pair", "peer_address": "198.51.100.11", "fingerprint": "AB", "code": "x"}},
		{http.MethodPost, "/ha/pairing/session/confirm", nil},
		{http.MethodPost, "/ha/pairing/session/retry", nil},
		{http.MethodDelete, "/ha/pairing/session", nil},
	}
	for _, w := range writes {
		args := []any{}
		if w.body != nil {
			args = append(args, w.body)
		}
		if r := viewer.Do(w.method, w.path, args...); r.Code != http.StatusForbidden {
			t.Errorf("viewer %s %s: %d", w.method, w.path, r.Code)
		}
	}
	none := haAPI(t, c, &au)
	for _, p := range []string{"/ha/settings", "/ha/pairing", "/ha/events", "/ha/archives"} {
		if r := none.Get(p); r.Code != http.StatusForbidden {
			t.Errorf("no permission GET %s: %d", p, r.Code)
		}
	}
	if len(au) != 0 {
		t.Fatalf("refused requests were audited: %+v", au)
	}
	if len(calls) != 0 {
		t.Fatalf("refused requests reached the controller: %v", calls)
	}
}

func TestHAPageConfirmations(t *testing.T) {
	var calls []string
	var au []audit.Entry
	c := haFixture(t, ha.RoleActive, &calls)
	admin := haAPI(t, c, &au, auth.PermHARead, auth.PermHAWrite)
	for _, body := range []map[string]any{
		{"action": "release", "confirm": "release"},
		{"action": "release", "confirm": "release node b"},
		{"action": "release", "confirm": "release node a", "override_routing": true},
		{"action": "promote", "confirm": "promote node a"},
	} {
		if r := admin.Post("/ha/force", body); r.Code != http.StatusUnprocessableEntity {
			t.Errorf("force %v: %d", body, r.Code)
		}
	}
	// The right confirmation passes the check (the agent is absent here).
	if r := admin.Post("/ha/force", map[string]any{"action": "release", "confirm": "Release node a"}); r.Code != http.StatusServiceUnavailable {
		t.Errorf("force with the confirmation: %d %s", r.Code, r.Body)
	}
	if r := admin.Post("/ha/dissolve", map[string]any{"dry_run": false}); r.Code != http.StatusUnprocessableEntity {
		t.Errorf("dissolve without the confirmation: %d", r.Code)
	}
	if r := admin.Post("/ha/dissolve", map[string]any{"dry_run": false, "confirm": "dissolve the pair"}); r.Code != http.StatusServiceUnavailable {
		t.Errorf("dissolve with the confirmation: %d", r.Code)
	}
	if len(au) != 0 {
		t.Fatalf("refused requests were audited: %+v", au)
	}
}

func TestHAPeerEndpointsArePublic(t *testing.T) {
	var calls []string
	c := haFixture(t, ha.RoleActive, &calls)
	_, api := humatest.New(t)
	var au []audit.Entry
	s := &Server{api: api, d: Deps{Log: slog.New(slog.DiscardHandler), HA: c}, onAudit: func(e audit.Entry) { au = append(au, e) }}
	s.registerHA()
	// No principal: the peer endpoints answer (503 without an agent), the
	// rest need a sign-in.
	if r := api.Get("/ha/pairing/progress"); r.Code != http.StatusServiceUnavailable {
		t.Errorf("progress: %d", r.Code)
	}
	// The protocol's own messages pass the API's validation (503: no
	// agent here, not 422).
	fp := strings.TrimSuffix(strings.Repeat("AB:", 32), ":")
	snd, err := hajoin.NewSender("easyopen5gs", hajoin.NewCode(), fp)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	h := snd.Hello(hajoin.NodeInfo{Product: "easyopen5gs", Version: "dev", Hostname: "core-a", Management: "192.0.2.10"}, now)
	m, err := snd.Bundle("c2VydmVy", []byte("bundle"), now)
	if err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]any{"/ha/pairing/peer/hello": h, "/ha/pairing/peer/bundle": m, "/ha/pairing/peer/retry": snd.Retry(now)} {
		if r := api.Post(path, body); r.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: %d %s", path, r.Code, r.Body)
		}
	}
	if r := api.Get("/ha/settings"); r.Code != http.StatusUnauthorized {
		t.Errorf("settings: %d", r.Code)
	}
}

func TestHAPeerRateLimit(t *testing.T) {
	peerLimiter.Lock()
	clear(peerLimiter.m)
	peerLimiter.Unlock()
	n := 0
	for range 50 {
		if peerAllowed("203.0.113.9") {
			n++
		}
	}
	if n < 10 || n > 11 {
		t.Fatalf("allowed %d of 50 at once, want the burst of 10", n)
	}
	if !peerAllowed("203.0.113.10") {
		t.Fatal("another source is limited too")
	}
}

func TestHAEventFromLog(t *testing.T) {
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		line  string
		kind  string
		level string
		title string
	}{
		{`time=2026-12-20T10:00:00Z level=INFO msg=role from=standby to=promoting reason="peer lost: no heartbeat on either path"`, "role", "warning", "standby → promoting"},
		{`time=2026-12-20T10:00:00Z level=INFO msg=role from=promoting to=active reason=promoted`, "role", "info", "promoting → active"},
		{`time=2026-12-20T10:00:00Z level=WARN msg=alert key=pair_degraded level=critical text="no standby can take over"`, "alert", "critical", "no standby can take over"},
		{`{"time":"2026-12-20T10:00:00Z","level":"WARN","msg":"alert","key":"maintenance_long","level":"warning","text":"maintenance for 2h"}`, "alert", "warning", "maintenance for 2h"},
		{`time=2026-12-20T10:00:00Z level=INFO msg="alert cleared" key=pair_degraded`, "alert_cleared", "info", "cleared: pair_degraded"},
		{`{"time":"2026-12-20T10:00:00Z","level":"INFO","msg":"role","from":"active","to":"fault","reason":"unit failed"}`, "role", "critical", "active → fault"},
	}
	for _, c := range cases {
		ev, ok := eventFromLog(at, c.line)
		if !ok || ev.Kind != c.kind || ev.Level != c.level || ev.Title != c.title {
			t.Errorf("%s:\n got %+v %v", c.line, ev, ok)
		}
	}
	if _, ok := eventFromLog(at, `time=x level=INFO msg="heartbeat sent"`); ok {
		t.Error("a non-event line became an event")
	}
	if ev, _ := eventFromLog(at, cases[0].line); ev.Detail != "peer lost: no heartbeat on either path" {
		t.Errorf("reason: %q", ev.Detail)
	}
}

func TestHATimersHaveReasons(t *testing.T) {
	for _, tm := range haTimers() {
		if tm.Seconds <= 0 || tm.Label == "" || tm.Meaning == "" || tm.Why == "" {
			t.Errorf("timer %s is not fully explained: %+v", tm.Key, tm)
		}
	}
}
