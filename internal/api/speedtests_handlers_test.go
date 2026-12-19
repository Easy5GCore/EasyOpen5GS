package api

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/nfstatus"
	"github.com/Easy5GCore/EasyOpen5GS/internal/speedlog"
)

func f64(v float64) *float64 { return &v }

func speedAPI(t *testing.T, st speedlog.Store, audits *[]audit.Entry, perms ...auth.Permission) humatest.TestAPI {
	t.Helper()
	_, api := humatest.New(t)
	p := &auth.Principal{UserID: 1, Username: "support", Permissions: map[auth.Permission]bool{}}
	for _, x := range perms {
		p.Permissions[x] = true
	}
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) { next(huma.WithValue(ctx, principalKey, p)) })
	s := &Server{api: api, d: Deps{Log: slog.New(slog.DiscardHandler), SpeedLog: &speedlog.Service{Store: st}},
		onAudit: func(e audit.Entry) { *audits = append(*audits, e) }}
	s.registerSpeedTests()
	return api
}

func seedResults(t *testing.T) *speedlog.MemStore {
	st := &speedlog.MemStore{}
	t0 := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	for i, r := range []speedlog.Result{
		{ClientIP: "192.0.2.5", DownMbps: f64(100), UpMbps: f64(20), PingMs: f64(30),
			UE:        speedlog.UE{Known: true, IMSI: "001010000000001", MSISDN: []string{"15555550101"}, DNN: "internet", RAT: "5g"},
			UserPlane: speedlog.UserPlane{Key: "UPF socket, SGW-U socket"}},
		{ClientIP: "192.0.2.6", DownMbps: f64(300), UpMbps: f64(40), PingMs: f64(20),
			UE:        speedlog.UE{Known: true, IMSI: "001010000000002", MSISDN: []string{"15555550102"}, DNN: "internet", RAT: "4g"},
			UserPlane: speedlog.UserPlane{Key: "UPF native w4 b16/16, SGW-U socket"}},
		{ClientIP: "192.0.2.5", DownMbps: f64(500), UpMbps: f64(60), PingMs: f64(10),
			UE:        speedlog.UE{Known: true, IMSI: "001010000000001", MSISDN: []string{"15555550101"}, DNN: "internet", RAT: "5g"},
			UserPlane: speedlog.UserPlane{Key: "UPF native w4 b16/16, SGW-U socket"}},
		{ClientIP: "192.0.2.99", DownMbps: f64(70), UE: speedlog.UE{MSISDN: []string{}}},
	} {
		r.Time = t0.Add(time.Duration(i) * time.Hour)
		if _, err := st.Insert(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

func TestSpeedTestsListFiltersAndSummary(t *testing.T) {
	var au []audit.Entry
	api := speedAPI(t, seedResults(t), &au, auth.PermSpeedTestsRead)
	count := func(q string) int {
		t.Helper()
		r := api.Get("/speedtests" + q)
		if r.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", q, r.Code, r.Body)
		}
		var out SpeedTestList
		if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out.Total != len(out.Items) && !strings.Contains(q, "limit") {
			t.Errorf("%s: total %d items %d", q, out.Total, len(out.Items))
		}
		return out.Total
	}
	for q, want := range map[string]int{
		"": 4, "?imsi=00101000000000": 3, "?imsi=001010000000002": 1, "?msisdn=0101": 2, "?rat=5g": 2, "?rat=unknown": 1, "?dnn=internet": 3,
		"?client_ip=192.0.2.5": 2, "?from=2026-12-18T11:00:00Z": 3, "?to=2026-12-18T11:00:00Z": 2, "?rat=5g&setup=UPF%20native%20w4%20b16%2F16%2C%20SGW-U%20socket": 1,
		"?limit=2": 4,
	} {
		if got := count(q); got != want {
			t.Errorf("%q: %d, want %d", q, got, want)
		}
	}
	if r := api.Get("/speedtests?from=yesterday"); r.Code != http.StatusUnprocessableEntity {
		t.Errorf("bad time: %d", r.Code)
	}
	if r := api.Get("/speedtests?imsi=abc"); r.Code != http.StatusUnprocessableEntity {
		t.Errorf("bad imsi: %d", r.Code)
	}
	if r := api.Get("/speedtests?rat=6g"); r.Code != http.StatusUnprocessableEntity {
		t.Errorf("bad rat: %d", r.Code)
	}

	r := api.Get("/speedtests/summary?rat=5g")
	var sum SpeedTestSummaryView
	if err := json.Unmarshal(r.Body.Bytes(), &sum); err != nil || r.Code != 200 {
		t.Fatalf("%d %s %v", r.Code, r.Body, err)
	}
	if sum.Total.Tests != 2 || sum.Total.Down.Median != 300 || sum.Total.Down.Min != 100 || sum.Total.Down.Max != 500 || len(sum.ByUE) != 1 ||
		len(sum.BySetup) != 2 || sum.Considered != 2 || sum.Truncated {
		t.Errorf("summary %+v", sum)
	}
}

func TestSpeedTestsExportDeleteSettings(t *testing.T) {
	st := seedResults(t)
	var au []audit.Entry
	// A viewer reads and exports; it cannot delete or change settings.
	v := speedAPI(t, st, &au, auth.PermSpeedTestsRead)
	r := v.Get("/speedtests/export?rat=5g")
	if r.Code != 200 || !strings.HasPrefix(r.Header().Get("Content-Type"), "text/csv") || !strings.Contains(r.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("export: %d %v", r.Code, r.Header())
	}
	rows, err := csv.NewReader(strings.NewReader(r.Body.String())).ReadAll()
	if err != nil || len(rows) != 3 || rows[0][0] != "time_utc" || rows[1][3] != "001010000000001" {
		t.Errorf("csv %v %v", rows, err)
	}
	if got := v.Get("/speedtests/1"); got.Code != 200 {
		t.Errorf("get: %d", got.Code)
	}
	if got := v.Get("/speedtests/999"); got.Code != http.StatusNotFound {
		t.Errorf("get missing: %d", got.Code)
	}
	if got := v.Delete("/speedtests/1"); got.Code != http.StatusForbidden {
		t.Errorf("viewer delete: %d", got.Code)
	}
	if got := v.Put("/speedtests/settings", map[string]any{"max_results": 5, "max_age_days": 7}); got.Code != http.StatusForbidden {
		t.Errorf("viewer settings: %d", got.Code)
	}
	// Nobody without the permission sees anything.
	n := speedAPI(t, st, &au, auth.PermSubscribersRead)
	for _, p := range []string{"/speedtests", "/speedtests/summary", "/speedtests/export", "/speedtests/1", "/speedtests/settings"} {
		if got := n.Get(p); got.Code != http.StatusForbidden {
			t.Errorf("%s without permission: %d", p, got.Code)
		}
	}

	w := speedAPI(t, st, &au, auth.PermSpeedTestsRead, auth.PermSpeedTestsWrite)
	if got := w.Delete("/speedtests/1"); got.Code != http.StatusNoContent {
		t.Errorf("delete: %d %s", got.Code, got.Body)
	}
	if got := w.Delete("/speedtests/1"); got.Code != http.StatusNotFound {
		t.Errorf("delete again: %d", got.Code)
	}
	got := w.Post("/speedtests/delete", map[string]any{"ids": []int{2, 3, 77}})
	if got.Code != 200 || !strings.Contains(got.Body.String(), `"deleted":2`) {
		t.Errorf("bulk delete: %d %s", got.Code, got.Body)
	}
	if _, total, _ := st.List(context.Background(), speedlog.Filter{}, 0, 0); total != 1 {
		t.Errorf("left %d", total)
	}
	if len(au) != 2 || au[0].Action != "speedtest.delete" {
		t.Errorf("audit %+v", au)
	}

	// Settings: defaults, change, applied at once.
	var s speedlog.Settings
	_ = json.Unmarshal(w.Get("/speedtests/settings").Body.Bytes(), &s)
	if s.MaxResults != 10000 || s.MaxAgeDays != 90 {
		t.Errorf("defaults %+v", s)
	}
	if got := w.Put("/speedtests/settings", map[string]any{"max_results": 5, "max_age_days": 7}); got.Code != 200 {
		t.Fatalf("put: %d %s", got.Code, got.Body)
	}
	_ = json.Unmarshal(w.Get("/speedtests/settings").Body.Bytes(), &s)
	if s.MaxResults != 5 || s.MaxAgeDays != 7 {
		t.Errorf("saved %+v", s)
	}
	if got := w.Put("/speedtests/settings", map[string]any{"max_results": -1, "max_age_days": 7}); got.Code != http.StatusUnprocessableEntity {
		t.Errorf("negative: %d", got.Code)
	}
	if last := au[len(au)-1]; last.Action != "speedtest.settings" {
		t.Errorf("audit %+v", last)
	}
}

func TestSpeedTestsUnconfigured(t *testing.T) {
	_, api := humatest.New(t)
	p := &auth.Principal{Permissions: map[auth.Permission]bool{auth.PermSpeedTestsRead: true}}
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) { next(huma.WithValue(ctx, principalKey, p)) })
	(&Server{api: api, d: Deps{Log: slog.New(slog.DiscardHandler)}}).registerSpeedTests()
	if r := api.Get("/speedtests"); r.Code != http.StatusServiceUnavailable {
		t.Errorf("%d", r.Code)
	}
}

// Correlation uses the app's session lookup: the fake session source stands
// in for the core's info API here only.
func TestSpeedUEResolver(t *testing.T) {
	ip := netip.MustParseAddr("192.0.2.5")
	r := speedUEs{
		lookup: func(_ context.Context, a netip.Addr) (*nfstatus.UELookup, error) {
			switch a {
			case ip:
				return &nfstatus.UELookup{IMSI: "001010000000001", MSISDN: []string{"111"}, RAT: "4g", DNN: "internet", SessionID: 5, CellID: 99, TAC: 3,
					PLMN: "00101", RadioName: "enb-1", PEI: "353000000000001"}, nil
			case netip.MustParseAddr("192.0.2.6"):
				return nil, nfstatus.ErrNoUE
			}
			return nil, errors.New("core status down")
		},
		msisdn:     func(context.Context, string) []string { return []string{"15555550101"} },
		deviceName: func(context.Context, string) string { return "Pixel 9" },
	}
	ue, err := r.Resolve(context.Background(), ip)
	if err != nil || ue.IMSI != "001010000000001" || ue.MSISDN[0] != "15555550101" || ue.DeviceName != "Pixel 9" || ue.RAT != "4g" ||
		ue.CellID != 99 || ue.TAC != 3 || ue.DNN != "internet" || ue.RadioName != "enb-1" {
		t.Errorf("%+v %v", ue, err)
	}
	if ue, err := r.Resolve(context.Background(), netip.MustParseAddr("192.0.2.6")); ue != nil || err != nil {
		t.Errorf("no session: %+v %v", ue, err)
	}
	if _, err := r.Resolve(context.Background(), netip.MustParseAddr("192.0.2.7")); err == nil {
		t.Error("a failed lookup must be an error")
	}
	// Without the subscriber document the session's numbers stay.
	r.msisdn, r.deviceName = nil, nil
	if ue, _ := r.Resolve(context.Background(), ip); ue.MSISDN[0] != "111" || ue.DeviceName != "" {
		t.Errorf("%+v", ue)
	}
}

func TestSpeedPlaneSnapshot(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "open5gs-version"), []byte("2.7.6-test\nbuilt 2026-12-01\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"/etc/open5gs/upf.yaml":  "upf:\n  performance:\n    backend: native\n    workers: 4\n    cpu_affinity: [8, 9, 10, 11]\n    n6_steering: fixed\n    receive_batch: 16\n    transmit_batch: 16\n",
		"/etc/open5gs/sgwu.yaml": "sgwu:\n  performance:\n    backend: socket\n    workers: 4\n    cpu_affinity: [8, 9]\n",
	}
	read := func(_ context.Context, p string) (string, bool) { c, ok := files[p]; return c, ok }
	u := speedPlane{readFile: read, stateDir: dir}.UserPlane(context.Background())
	if u.UPF.Backend != "native" || u.UPF.Workers != 4 || len(u.UPF.CPUAffinity) != 4 || u.UPF.ReceiveBatch != 16 || u.UPF.TransmitBatch != 16 ||
		u.CoreVersion != "2.7.6-test" {
		t.Errorf("upf %+v", u)
	}
	// The socket backend reports no native-only fields, whatever the file's leftovers or the plan say.
	if !reflect.DeepEqual(u.SGWU, speedlog.Plane{Backend: "socket", CPUAffinity: nil}) {
		t.Errorf("sgwu %+v", u.SGWU)
	}
	u.MakeKey()
	if u.Key != "UPF native w4 b16/16, SGW-U socket, core 2.7.6-test" {
		t.Errorf("key %q", u.Key)
	}

	// A missing performance block is socket; a UPF socket keeps the batches its file sets.
	files["/etc/open5gs/sgwu.yaml"] = "sgwu:\n  pfcp:\n    server:\n      - address: 192.0.2.1\n"
	files["/etc/open5gs/upf.yaml"] = "upf:\n  performance: {backend: socket, receive_batch: 32, transmit_batch: 8}\n"
	u = speedPlane{readFile: read, stateDir: t.TempDir()}.UserPlane(context.Background())
	if !reflect.DeepEqual(u.SGWU, speedlog.Plane{Backend: "socket", CPUAffinity: nil}) || !reflect.DeepEqual(u.UPF, speedlog.Plane{Backend: "socket", ReceiveBatch: 32, TransmitBatch: 8}) ||
		u.CoreVersion != "" {
		t.Errorf("%+v", u)
	}

	// Both native.
	files["/etc/open5gs/sgwu.yaml"] = "sgwu:\n  performance: {backend: native, workers: 4, receive_batch: 16, transmit_batch: 16}\n"
	files["/etc/open5gs/upf.yaml"] = files["/etc/open5gs/sgwu.yaml"][:0] + "upf:\n  performance: {backend: native, workers: 4, receive_batch: 16, transmit_batch: 16}\n"
	u = speedPlane{readFile: read, stateDir: t.TempDir()}.UserPlane(context.Background())
	u.MakeKey()
	if u.Key != "UPF native w4 b16/16, SGW-U native w4 b16/16" {
		t.Errorf("key %q", u.Key)
	}

	// GTP-U socket buffers: reported only when set, on either backend, and part of the key.
	files["/etc/open5gs/sgwu.yaml"] = "sgwu:\n  performance: {backend: socket, receive_buffer: 4194304}\n"
	files["/etc/open5gs/upf.yaml"] = "upf:\n  performance: {backend: native, workers: 4, receive_batch: 16, transmit_batch: 16, receive_buffer: 524288, transmit_buffer: 1500000}\n"
	u = speedPlane{readFile: read, stateDir: t.TempDir()}.UserPlane(context.Background())
	u.MakeKey()
	if !reflect.DeepEqual(u.SGWU, speedlog.Plane{Backend: "socket", ReceiveBuffer: 4194304}) || u.UPF.ReceiveBuffer != 524288 || u.UPF.TransmitBuffer != 1500000 {
		t.Errorf("buffers %+v", u)
	}
	if u.Key != "UPF native w4 b16/16 rbuf 512K tbuf 1500000, SGW-U socket rbuf 4M" {
		t.Errorf("key %q", u.Key)
	}

	// Unreadable files are reported as unknown, never guessed.
	u = speedPlane{readFile: func(context.Context, string) (string, bool) { return "", false }, stateDir: t.TempDir()}.UserPlane(context.Background())
	u.MakeKey()
	if u.Key != "UPF unknown, SGW-U unknown" {
		t.Errorf("key %q", u.Key)
	}
}

func TestSpeedTestPermissionsOfBuiltinRoles(t *testing.T) {
	has := func(role string, p auth.Permission) bool {
		for _, r := range auth.BuiltinRoles {
			if r.Name == role {
				for _, x := range r.Permissions {
					if x == p {
						return true
					}
				}
			}
		}
		return false
	}
	if !has("admin", auth.PermSpeedTestsWrite) || !has("operator", auth.PermSpeedTestsWrite) || !has("viewer", auth.PermSpeedTestsRead) ||
		has("viewer", auth.PermSpeedTestsWrite) || !has("automation-readonly", auth.PermSpeedTestsRead) || has("provisioning", auth.PermSpeedTestsRead) {
		t.Error("role permissions")
	}
}
