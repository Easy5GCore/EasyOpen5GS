package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/iperflog"
	"github.com/Easy5GCore/EasyOpen5GS/internal/provision"
	"github.com/Easy5GCore/EasyOpen5GS/internal/speedlog"
)

func iperfAPI(t *testing.T, svc *iperflog.Service, audits *[]audit.Entry, perms ...auth.Permission) humatest.TestAPI {
	t.Helper()
	_, api := humatest.New(t)
	p := &auth.Principal{UserID: 1, Username: "support", Permissions: map[auth.Permission]bool{}}
	for _, x := range perms {
		p.Permissions[x] = true
	}
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) { next(huma.WithValue(ctx, principalKey, p)) })
	s := &Server{api: api, d: Deps{Log: slog.New(slog.DiscardHandler), IPerfLog: svc},
		onAudit: func(e audit.Entry) { *audits = append(*audits, e) }}
	s.registerIPerf()
	return api
}

func seedIPerf(t *testing.T) *iperflog.Service {
	st := &iperflog.MemStore{}
	t0 := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	for i, r := range []iperflog.Result{
		{Test: iperflog.Test{ClientIP: "192.0.2.5", Protocol: "tcp", Direction: "upload", Status: "ok", UpBps: f64(100e6), Intervals: []iperflog.Interval{{End: 1, Seconds: 1, UpBps: f64(100e6)}}},
			RATStart: "5g", RATEnd: "5g", UE: speedlog.UE{Known: true, IMSI: "001010000000001", MSISDN: []string{"15555550101"}, DNN: "internet", RAT: "5g"}, UserPlane: speedlog.UserPlane{Key: "A"}},
		{Test: iperflog.Test{ClientIP: "192.0.2.6", Protocol: "udp", Direction: "download", Status: "aborted", Reason: "client left", DownBps: f64(40e6)},
			RATStart: "4g", RATEnd: "5g", UE: speedlog.UE{Known: true, IMSI: "001010000000002", MSISDN: []string{"15555550102"}, DNN: "internet", RAT: "5g"}, UserPlane: speedlog.UserPlane{Key: "B"}},
		{Test: iperflog.Test{ClientIP: "192.0.2.99", Protocol: "tcp", Direction: "bidir", Status: "ok", UpBps: f64(10e6), DownBps: f64(20e6)}, UE: speedlog.UE{MSISDN: []string{}}},
	} {
		r.Time = t0.Add(time.Duration(i) * time.Hour)
		if _, err := st.Insert(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
	return &iperflog.Service{Store: st}
}

func TestIPerfListFiltersGetAndSummary(t *testing.T) {
	var au []audit.Entry
	api := iperfAPI(t, seedIPerf(t), &au, auth.PermIPerfRead)
	count := func(q string) int {
		t.Helper()
		r := api.Get("/iperf" + q)
		if r.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", q, r.Code, r.Body)
		}
		var out IPerfList
		if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Total
	}
	for q, want := range map[string]int{"": 3, "?protocol=udp": 1, "?direction=bidir": 1, "?status=aborted": 1, "?rat=4g": 1, "?rat=5g": 2, "?rat=unknown": 1,
		"?imsi=0010100": 2, "?msisdn=0102": 1, "?setup=A": 1, "?limit=1": 3} {
		if got := count(q); got != want {
			t.Errorf("%q: %d, want %d", q, got, want)
		}
	}
	if r := api.Get("/iperf?protocol=sctp"); r.Code != http.StatusUnprocessableEntity {
		t.Errorf("bad protocol: %d", r.Code)
	}
	if r := api.Get("/iperf?from=yesterday"); r.Code != http.StatusUnprocessableEntity {
		t.Errorf("bad time: %d", r.Code)
	}
	r := api.Get("/iperf/1")
	var one iperflog.Result
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &one) != nil || one.RATStart != "5g" || len(one.Intervals) != 1 {
		t.Errorf("get: %d %s", r.Code, r.Body)
	}
	if r := api.Get("/iperf/99"); r.Code != http.StatusNotFound {
		t.Errorf("missing: %d", r.Code)
	}
	r = api.Get("/iperf/summary")
	var sum IPerfSummaryView
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &sum) != nil || sum.Total.Tests != 3 || sum.Total.Failed != 1 || len(sum.ByRAT) != 3 || len(sum.ByUE) != 3 {
		t.Errorf("summary: %d %s", r.Code, r.Body)
	}
	r = api.Get("/iperf/export?rat=4g")
	rows := strings.Split(strings.TrimSpace(r.Body.String()), "\n")
	if r.Code != 200 || len(rows) != 2 || !strings.Contains(rows[0], "rat_start") || !strings.Contains(rows[1], "4G → 5G") || !strings.Contains(r.Header().Get("Content-Disposition"), ".csv") {
		t.Errorf("export: %d %q", r.Code, r.Body)
	}
}

func TestIPerfPermissionsDeleteAndSettings(t *testing.T) {
	var au []audit.Entry
	svc := seedIPerf(t)
	ro := iperfAPI(t, svc, &au, auth.PermIPerfRead)
	for name, code := range map[string]int{
		"delete":   ro.Delete("/iperf/1").Code,
		"settings": ro.Put("/iperf/settings", map[string]any{"max_results": 5, "max_age_days": 5}).Code,
		"bulk":     ro.Post("/iperf/delete", map[string]any{"ids": []int{1}}).Code,
	} {
		if code != http.StatusForbidden {
			t.Errorf("%s without iperf.write: %d", name, code)
		}
	}
	none := iperfAPI(t, svc, &au)
	if r := none.Get("/iperf"); r.Code != http.StatusForbidden {
		t.Errorf("list without iperf.read: %d", r.Code)
	}
	if r := none.Get("/iperf/live"); r.Code != http.StatusForbidden {
		t.Errorf("live without iperf.read: %d", r.Code)
	}
	rw := iperfAPI(t, svc, &au, auth.PermIPerfRead, auth.PermIPerfWrite)
	if r := rw.Delete("/iperf/1"); r.Code != http.StatusNoContent {
		t.Errorf("delete: %d %s", r.Code, r.Body)
	}
	if r := rw.Delete("/iperf/1"); r.Code != http.StatusNotFound {
		t.Errorf("delete twice: %d", r.Code)
	}
	r := rw.Post("/iperf/delete", map[string]any{"ids": []int{2, 3, 9}})
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"deleted":2`) {
		t.Errorf("bulk delete: %d %s", r.Code, r.Body)
	}
	if r := rw.Put("/iperf/settings", map[string]any{"max_results": 7, "max_age_days": 30}); r.Code != 200 {
		t.Errorf("settings: %d %s", r.Code, r.Body)
	}
	if r := rw.Get("/iperf/settings"); !strings.Contains(r.Body.String(), `"max_results":7`) {
		t.Errorf("settings read: %s", r.Body)
	}
	if len(au) < 3 || au[0].Action != "iperf.delete" {
		t.Errorf("audit %+v", au)
	}
}

func TestIPerfLiveAndNotConfigured(t *testing.T) {
	var au []audit.Entry
	svc := seedIPerf(t)
	svc.Pools = func(context.Context) []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("198.51.100.0/24")} }
	run := iperflog.Running{ServerAddr: "192.0.2.1", ServerPort: 5201, ClientIP: "198.51.100.7", ClientPort: 4000, Protocol: "tcp", Direction: "upload",
		StartedAt: time.Now().UTC(), Last: &iperflog.Interval{End: 1, Seconds: 1, UpBps: f64(42e6)}}
	if _, err := svc.Handle(context.Background(), iperflog.Message{Kind: "live", Running: &run}); err != nil {
		t.Fatal(err)
	}
	api := iperfAPI(t, svc, &au, auth.PermIPerfRead)
	r := api.Get("/iperf/live")
	var live iperflog.Live
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &live) != nil || len(live.Running) != 1 || live.Running[0].Last == nil || *live.Running[0].Last.UpBps != 42e6 || len(live.Running[0].History) != 1 {
		t.Errorf("live: %d %s", r.Code, r.Body)
	}
	off := iperfAPI(t, nil, &au, auth.PermIPerfRead)
	if r := off.Get("/iperf"); r.Code != http.StatusServiceUnavailable {
		t.Errorf("not configured: %d", r.Code)
	}
}

func TestIPerfServerView(t *testing.T) {
	site := core.Site{DNNs: []core.DNN{{Name: "internet", Subnet: "10.45.0.0/16", Gateway: "10.45.0.1"}}}
	// Before the first deployment: only the draft says anything.
	v := iperfPlanView(&provision.State{Site: core.Site{IPerf: core.IPerf{Enabled: true}}})
	if v.Enabled || !v.DraftEnabled || !v.Differs || len(v.Endpoints) != 0 {
		t.Errorf("undeployed %+v", v)
	}
	applied := site.Clone()
	applied.IPerf = core.IPerf{Enabled: true, Instances: 2}
	draft := applied.Clone()
	st := &provision.State{Site: draft, Applied: &applied, Deployed: true}
	v = iperfPlanView(st)
	if !v.Enabled || v.Differs || v.Instances != 2 || v.BasePort != 5201 || len(v.Endpoints) != 1 || v.Endpoints[0].Address != "10.45.0.1" || len(v.Endpoints[0].Ports) != 2 {
		t.Errorf("deployed %+v", v)
	}
	st.Site.IPerf.Instances = 3
	if v = iperfPlanView(st); !v.Differs || v.Instances != 2 {
		t.Errorf("draft differs %+v", v)
	}
	st.Site.IPerf = core.IPerf{}
	if v = iperfPlanView(st); v.DraftEnabled || !v.Differs || !v.Enabled {
		t.Errorf("draft off %+v", v)
	}
}
