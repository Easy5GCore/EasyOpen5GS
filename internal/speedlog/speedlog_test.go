package speedlog

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/appconfig"
	"github.com/Easy5GCore/EasyOpen5GS/internal/db"
)

// fakeSessions is the session source in tests only: address -> UE.
type fakeSessions struct {
	ues  map[netip.Addr]UE
	fail bool
}

func (f fakeSessions) Resolve(_ context.Context, ip netip.Addr) (*UE, error) {
	if f.fail {
		return nil, errors.New("core status unavailable")
	}
	if u, ok := f.ues[ip]; ok {
		return &u, nil
	}
	return nil, nil
}

type fakeSnap struct{ u UserPlane }

func (f fakeSnap) UserPlane(context.Context) UserPlane { return f.u }

var t0 = time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

const goodLog = "1000: IP: 192.0.2.5, took 20ms\n2000: dlTest: 95.1, took 15012ms\n3000: ping: 31.2 jitter: 4.1, took 1500ms\n4000: ulTest: 20.5, took 15100ms\n"

func rep(ip string) Report {
	return Report{ClientIP: ip, ServerAddr: "198.51.100.1:80", UserAgent: "Mozilla/5.0 (Android 16)", Down: "95.10", Up: "20.50", Ping: "31.20", Jitter: "4.10", Log: goodLog}
}

func nativeSetup() UserPlane {
	return UserPlane{UPF: Plane{Backend: "native", Workers: 4, CPUAffinity: []int{4, 5, 6, 7}, ReceiveBatch: 16, TransmitBatch: 16},
		SGWU: Plane{Backend: "socket"}, CoreVersion: "2.7.6-test"}
}

func newSvc(st Store) (*Service, *time.Time) {
	now := t0
	ue := UE{IMSI: "001010000000001", MSISDN: []string{"15555550101"}, DeviceName: "Pixel 9", DNN: "internet", RAT: "5g", SessionID: 1,
		CellID: 4660, TAC: 7, PLMN: "00101", RadioName: "gnb-1",
		RadioID: 123456, RadioAddr: "198.51.100.7", RadioGTP: "198.51.100.8", Connected: true, SST: 1, SD: "000001", QoS: 9, AMBRUL: 1e9, AMBRDL: 2e9}
	return &Service{Store: st,
		Resolver: fakeSessions{ues: map[netip.Addr]UE{netip.MustParseAddr("192.0.2.5"): ue}},
		Snap:     fakeSnap{nativeSetup()},
		Pools: func(context.Context) []netip.Prefix {
			return []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("2001:db8::/32")}
		},
		Now: func() time.Time { return now }}, &now
}

func stores(t *testing.T) map[string]Store {
	out := map[string]Store{"mem": &MemStore{}}
	if spec := os.Getenv("EASYOPEN5GS_TEST_DB"); spec != "" {
		cred, rest, _ := strings.Cut(spec, "@")
		user, pass, _ := strings.Cut(cred, ":")
		addr, name, _ := strings.Cut(rest, "/")
		ctx := context.Background()
		d, err := db.Open(ctx, appconfig.Database{User: user, Password: pass, Address: addr, Name: name})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		if err := db.Migrate(ctx, d); err != nil {
			t.Fatal(err)
		}
		for _, q := range []string{"DELETE FROM speedtest_results", "DELETE FROM app_settings WHERE name = 'speedtest.results'"} {
			if _, err := d.ExecContext(ctx, q); err != nil {
				t.Fatal(err)
			}
		}
		out["sql"] = SQLStore{DB: d}
	}
	return out
}

func each(t *testing.T, fn func(t *testing.T, st Store)) {
	for name, st := range stores(t) {
		t.Run(name, func(t *testing.T) { fn(t, st) })
	}
}

func TestCaptureStoresResultWithCorrelationAndSetup(t *testing.T) {
	each(t, func(t *testing.T, st Store) {
		ctx := context.Background()
		svc, _ := newSvc(st)
		r, err := svc.Ingest(ctx, rep("192.0.2.5"))
		if err != nil {
			t.Fatal(err)
		}
		got, err := st.Get(ctx, r.ID)
		if err != nil {
			t.Fatal(err)
		}
		if *got.DownMbps != 95.1 || *got.UpMbps != 20.5 || *got.PingMs != 31.2 || *got.JitterMs != 4.1 {
			t.Errorf("metrics %+v", got)
		}
		if got.ClientIP != "192.0.2.5" || got.UserAgent != "Mozilla/5.0 (Android 16)" || got.ServerAddr != "198.51.100.1:80" || !got.Time.Equal(t0) {
			t.Errorf("fields %+v", got)
		}
		if got.DurationMs != 15012+1500+15100 || *got.DownPhase != 15012 || *got.UpPhase != 15100 || *got.PingPhase != 1500 {
			t.Errorf("phases %+v", got)
		}
		if !strings.Contains(got.RawLog, "dlTest") {
			t.Errorf("raw log %q", got.RawLog)
		}
		u := got.UE
		if !u.Known || u.IMSI != "001010000000001" || u.MSISDN[0] != "15555550101" || u.DNN != "internet" || u.RAT != "5g" ||
			u.CellID != 4660 || u.TAC != 7 || u.DeviceName != "Pixel 9" || u.RadioName != "gnb-1" {
			t.Errorf("ue %+v", u)
		}
		up := got.UserPlane
		if up.UPF.Backend != "native" || up.UPF.Workers != 4 || len(up.UPF.CPUAffinity) != 4 || up.SGWU.Backend != "socket" ||
			up.CoreVersion != "2.7.6-test" || up.Key != "UPF native w4 b16/16, SGW-U socket, core 2.7.6-test" {
			t.Errorf("setup %+v", up)
		}
		// The list view leaves the raw log out.
		rs, total, err := st.List(ctx, Filter{}, 0, 10)
		if err != nil || total != 1 || rs[0].RawLog != "" || rs[0].UE.IMSI != "001010000000001" {
			t.Errorf("list %+v %d %v", rs, total, err)
		}
	})
}

func TestCorrelationIsASnapshotAndFailureStoresUnknown(t *testing.T) {
	each(t, func(t *testing.T, st Store) {
		ctx := context.Background()
		svc, now := newSvc(st)
		first, _ := svc.Ingest(ctx, rep("192.0.2.5"))
		// The address is reused by another UE later: the old record keeps its UE.
		svc.Resolver = fakeSessions{ues: map[netip.Addr]UE{netip.MustParseAddr("192.0.2.5"): {IMSI: "001010000000002", DNN: "internet", RAT: "4g"}}}
		*now = now.Add(time.Minute)
		second, _ := svc.Ingest(ctx, rep("192.0.2.5"))
		a, _ := st.Get(ctx, first.ID)
		b, _ := st.Get(ctx, second.ID)
		if a.UE.IMSI != "001010000000001" || b.UE.IMSI != "001010000000002" || b.UE.RAT != "4g" {
			t.Errorf("snapshot: %q %q", a.UE.IMSI, b.UE.IMSI)
		}
		// No session holds the address: stored, UE unknown.
		*now = now.Add(time.Minute)
		third, err := svc.Ingest(ctx, rep("192.0.2.77"))
		if err != nil {
			t.Fatal(err)
		}
		c, _ := st.Get(ctx, third.ID)
		if c.UE.Known || c.UE.IMSI != "" || c.UE.MSISDN == nil || c.UserPlane.Key == "" || *c.DownMbps != 95.1 {
			t.Errorf("unknown ue %+v", c)
		}
		// The session source failing is not a reason to lose the result.
		svc.Resolver = fakeSessions{fail: true}
		*now = now.Add(time.Minute)
		fourth, err := svc.Ingest(ctx, rep("192.0.2.5"))
		if err != nil || fourth.UE.Known {
			t.Fatalf("%+v %v", fourth, err)
		}
	})
}

func TestValidation(t *testing.T) {
	svc, now := newSvc(&MemStore{})
	ctx := context.Background()
	bad := func(name string, mut func(*Report), want error) {
		t.Helper()
		*now = now.Add(time.Hour) // keep the rate limit out of the way
		r := rep("192.0.2.5")
		mut(&r)
		if _, err := svc.Ingest(ctx, r); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
	}
	bad("address", func(r *Report) { r.ClientIP = "not-an-ip" }, ErrInvalid)
	bad("zone", func(r *Report) { r.ClientIP = "fe80::1%eth0" }, ErrInvalid)
	bad("text speed", func(r *Report) { r.Down = "fast" }, ErrInvalid)
	bad("negative", func(r *Report) { r.Up = "-3" }, ErrInvalid)
	bad("nan", func(r *Report) { r.Ping = "NaN" }, ErrInvalid)
	bad("huge", func(r *Report) { r.Down = "1e12" }, ErrInvalid)
	bad("long value", func(r *Report) { r.Jitter = strings.Repeat("1", 40) }, ErrInvalid)
	bad("big log", func(r *Report) { r.Log = strings.Repeat("x", 70<<10) }, ErrInvalid)
	bad("nothing measured", func(r *Report) { r.Down, r.Up, r.Ping, r.Jitter = "", "", "", "" }, ErrInvalid)
	bad("aborted", func(r *Report) { r.Log += "5000: manually aborted\n" }, ErrAborted)
	bad("outside the pools", func(r *Report) { r.ClientIP = "203.0.113.9" }, ErrNotAllowed)
	bad("management network", func(r *Report) { r.ClientIP = "198.51.100.20" }, ErrNotAllowed)

	// A phase that did not run is stored as not measured; text is cleaned.
	*now = now.Add(time.Hour)
	r := rep("2001:db8::5")
	r.Up, r.UserAgent = "", "Evil\x00UA\r\n"+strings.Repeat("é", 400)
	res, err := svc.Ingest(ctx, r)
	if err != nil || res.UpMbps != nil || res.ClientIP != "2001:db8::5" || strings.ContainsAny(res.UserAgent, "\x00\r\n") || len(res.UserAgent) > 512 {
		t.Errorf("%+v %v", res, err)
	}
	// IPv4-mapped addresses are matched as IPv4.
	*now = now.Add(time.Hour)
	if res, err := svc.Ingest(ctx, rep("::ffff:192.0.2.5")); err != nil || res.ClientIP != "192.0.2.5" || !res.UE.Known {
		t.Errorf("mapped: %+v %v", res, err)
	}
	// No pools known (no deployed plan): nothing is accepted.
	svc.Pools = nil
	if _, err := svc.Ingest(ctx, rep("192.0.2.5")); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("no pools: %v", err)
	}
}

func TestRateLimit(t *testing.T) {
	svc, now := newSvc(&MemStore{})
	ctx := context.Background()
	for i := 0; i < perIPBurst; i++ {
		if _, err := svc.Ingest(ctx, rep("192.0.2.5")); err != nil {
			t.Fatalf("burst %d: %v", i, err)
		}
	}
	if _, err := svc.Ingest(ctx, rep("192.0.2.5")); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("over burst: %v", err)
	}
	// Another phone is not held back by the first.
	if _, err := svc.Ingest(ctx, rep("192.0.2.6")); err != nil {
		t.Fatalf("other address: %v", err)
	}
	// Tokens come back over time.
	*now = now.Add(perIPEvery + time.Second)
	if _, err := svc.Ingest(ctx, rep("192.0.2.5")); err != nil {
		t.Fatalf("after refill: %v", err)
	}
	// Rejected results are not rate-limit hits and a global cap stops floods
	// from many addresses.
	svc2, _ := newSvc(&MemStore{})
	svc2.Pools = func(context.Context) []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("203.0.113.0/24")} }
	ok, limited := 0, 0
	for i := 0; i < globalPerMin+30; i++ {
		_, err := svc2.Ingest(ctx, rep(netip.AddrFrom4([4]byte{203, 0, 113, byte(i + 1)}).String()))
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrRateLimited):
			limited++
		}
	}
	if ok != globalPerMin || limited != 30 {
		t.Errorf("global cap: ok %d limited %d", ok, limited)
	}
}

func TestPhases(t *testing.T) {
	dl, ul, ping, ab := phases(goodLog)
	if *dl != 15012 || *ul != 15100 || *ping != 1500 || ab {
		t.Errorf("%v %v %v %v", dl, ul, ping, ab)
	}
	dl, ul, ping, ab = phases("1: ping test failed, took 100ms\n2: manually aborted\n3: dlTest: 1, took notms\n")
	if dl != nil || ul != nil || ping != nil || !ab {
		t.Errorf("%v %v %v %v", dl, ul, ping, ab)
	}
}

func seed(t *testing.T, st Store) {
	ctx := context.Background()
	svc, now := newSvc(st)
	svc.Pools = func(context.Context) []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")} }
	svc.Resolver = fakeSessions{ues: map[netip.Addr]UE{
		netip.MustParseAddr("192.0.2.5"): {IMSI: "001010000000001", MSISDN: []string{"15555550101"}, DNN: "internet", RAT: "5g", DeviceName: "Pixel 9"},
		netip.MustParseAddr("192.0.2.6"): {IMSI: "001010000000002", MSISDN: []string{"15555550102", "15555550202"}, DNN: "internet", RAT: "4g"},
		netip.MustParseAddr("192.0.2.7"): {IMSI: "001010000000003", DNN: "ims", RAT: "wifi"},
	}}
	add := func(ip, dl string, setup UserPlane) {
		t.Helper()
		svc.Snap = fakeSnap{setup}
		*now = now.Add(time.Hour)
		r := rep(ip)
		r.Down = dl
		if _, err := svc.Ingest(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	sock := nativeSetup()
	sock.UPF = Plane{Backend: "socket"}
	add("192.0.2.5", "100", sock)
	add("192.0.2.5", "300", sock)
	add("192.0.2.6", "50", sock)
	add("192.0.2.5", "400", nativeSetup())
	add("192.0.2.7", "10", nativeSetup())
	add("192.0.2.99", "70", nativeSetup())
}

func TestListFilters(t *testing.T) {
	each(t, func(t *testing.T, st Store) {
		seed(t, st)
		ctx := context.Background()
		cases := []struct {
			name string
			f    Filter
			want int
		}{
			{"all", Filter{}, 6},
			{"imsi prefix", Filter{IMSI: "0010100000000"}, 5},
			{"imsi exact", Filter{IMSI: "001010000000002"}, 1},
			{"msisdn", Filter{MSISDN: "5555550101"}, 3},
			{"msisdn second number", Filter{MSISDN: "5555550202"}, 1},
			{"rat 5g", Filter{RAT: "5g"}, 3},
			{"rat 4g", Filter{RAT: "4g"}, 1},
			{"rat wifi", Filter{RAT: "wifi"}, 1},
			{"rat unknown", Filter{RAT: "unknown"}, 1},
			{"dnn", Filter{DNN: "ims"}, 1},
			{"client ip", Filter{ClientIP: "192.0.2.5"}, 3},
			{"setup", Filter{Setup: "UPF native w4 b16/16, SGW-U socket, core 2.7.6-test"}, 3},
			{"from", Filter{From: t0.Add(4 * time.Hour)}, 3},
			{"to", Filter{To: t0.Add(2 * time.Hour)}, 2},
			{"range", Filter{From: t0.Add(2 * time.Hour), To: t0.Add(3 * time.Hour)}, 2},
			{"combined", Filter{RAT: "5g", Setup: "UPF native w4 b16/16, SGW-U socket, core 2.7.6-test"}, 1},
			{"nothing", Filter{IMSI: "999"}, 0},
		}
		for _, c := range cases {
			rs, total, err := st.List(ctx, c.f, 0, 100)
			if err != nil || total != c.want || len(rs) != c.want {
				t.Errorf("%s: got %d/%d, want %d (%v)", c.name, len(rs), total, c.want, err)
			}
		}
		// Newest first, paged, total counts all matches.
		rs, total, _ := st.List(ctx, Filter{}, 1, 2)
		if total != 6 || len(rs) != 2 || !rs[0].Time.After(rs[1].Time) || !rs[0].Time.Before(t0.Add(6*time.Hour)) {
			t.Errorf("page %+v %d", rs, total)
		}
		if _, err := st.Get(ctx, 99999); !errors.Is(err, ErrNotFound) {
			t.Errorf("get missing: %v", err)
		}
	})
}

func TestSummary(t *testing.T) {
	each(t, func(t *testing.T, st Store) {
		seed(t, st)
		rs, _, _ := st.List(context.Background(), Filter{}, 0, 0)
		s := Summarize(rs)
		if s.Total.Tests != 6 || s.Total.Down.Min != 10 || s.Total.Down.Max != 400 || s.Total.Down.Median != 85 {
			t.Errorf("total %+v", s.Total)
		}
		var pixel, unknown *Group
		for i := range s.ByUE {
			switch s.ByUE[i].Key {
			case "001010000000001":
				pixel = &s.ByUE[i]
			case "":
				unknown = &s.ByUE[i]
			}
		}
		if pixel == nil || pixel.Tests != 3 || pixel.Down.Median != 300 || pixel.Down.Min != 100 || pixel.Down.Max != 400 ||
			pixel.Up.Median != 20.5 || !strings.Contains(pixel.Label, "Pixel 9") || s.ByUE[0].Key != "001010000000001" {
			t.Errorf("by ue %+v", pixel)
		}
		if unknown == nil || unknown.Tests != 1 || unknown.Label != "Unknown UE" {
			t.Errorf("unknown %+v", unknown)
		}
		if len(s.BySetup) != 2 {
			t.Fatalf("by setup %+v", s.BySetup)
		}
		for _, g := range s.BySetup {
			switch {
			case strings.HasPrefix(g.Key, "UPF socket"):
				if g.Tests != 3 || g.Down.Median != 100 || g.Down.Min != 50 || g.Down.Max != 300 {
					t.Errorf("socket %+v", g)
				}
			case strings.HasPrefix(g.Key, "UPF native"):
				if g.Tests != 3 || g.Down.Median != 70 || g.Down.Max != 400 {
					t.Errorf("native %+v", g)
				}
			default:
				t.Errorf("setup %q", g.Key)
			}
		}
		if e := Summarize(nil); e.Total.Tests != 0 || e.ByUE == nil || e.BySetup == nil {
			t.Errorf("empty %+v", e)
		}
	})
}

func TestRetentionAndDelete(t *testing.T) {
	each(t, func(t *testing.T, st Store) {
		ctx := context.Background()
		seed(t, st) // six results, one per hour from t0+1h
		svc, now := newSvc(st)
		*now = t0.Add(7 * time.Hour)

		set, _ := st.Settings(ctx)
		if set != DefaultSettings() || set.MaxResults != 10000 || set.MaxAgeDays != 90 {
			t.Errorf("default %+v", set)
		}
		// By count: the newest three stay.
		_ = st.SetSettings(ctx, Settings{MaxResults: 3})
		if n, err := svc.Retain(ctx); err != nil || n != 3 {
			t.Fatalf("count prune %d %v", n, err)
		}
		rs, total, _ := st.List(ctx, Filter{}, 0, 0)
		if total != 3 || !rs[2].Time.Equal(t0.Add(4*time.Hour)) {
			t.Errorf("after count %d %v", total, rs[len(rs)-1].Time)
		}
		// By age: the two older than 90 days go.
		*now = t0.AddDate(0, 0, 90).Add(5*time.Hour + 30*time.Minute)
		_ = st.SetSettings(ctx, Settings{MaxAgeDays: 90})
		if n, err := svc.Retain(ctx); err != nil || n != 2 {
			t.Fatalf("age prune %d %v", n, err)
		}
		if _, total, _ := st.List(ctx, Filter{}, 0, 0); total != 1 {
			t.Errorf("after age %d", total)
		}
		// Zero turns a limit off.
		_ = st.SetSettings(ctx, Settings{})
		if n, _ := svc.Retain(ctx); n != 0 {
			t.Errorf("no limits pruned %d", n)
		}
		got, _ := st.Settings(ctx)
		if got != (Settings{}) {
			t.Errorf("settings %+v", got)
		}
		// Delete by ID: only existing ones count.
		rs, _, _ = st.List(ctx, Filter{}, 0, 0)
		if n, err := st.Delete(ctx, []uint64{rs[0].ID, 424242}); err != nil || n != 1 {
			t.Errorf("delete %d %v", n, err)
		}
		if _, total, _ := st.List(ctx, Filter{}, 0, 0); total != 0 {
			t.Errorf("after delete %d", total)
		}
	})
}

func TestIngestPrunesByCount(t *testing.T) {
	st := &MemStore{}
	_ = st.SetSettings(context.Background(), Settings{MaxResults: 5})
	svc, now := newSvc(st)
	for i := 0; i < retainEvery; i++ {
		*now = now.Add(time.Minute)
		if _, err := svc.Ingest(context.Background(), rep("192.0.2.5")); err != nil {
			t.Fatal(err)
		}
		// keep the per-address limit from interfering
		svc.buckets = nil
	}
	if _, total, _ := st.List(context.Background(), Filter{}, 0, 0); total != 5 {
		t.Errorf("kept %d", total)
	}
}

func TestCSV(t *testing.T) {
	st := &MemStore{}
	seed(t, st)
	rs, _, _ := st.List(context.Background(), Filter{}, 0, 0)
	rs[0].UserAgent = "=HYPERLINK(\"http://x\")"
	rs[1].UE.DeviceName = "@evil"
	var buf bytes.Buffer
	if err := WriteCSV(&buf, rs); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&buf).ReadAll()
	if err != nil || len(rows) != 7 {
		t.Fatalf("%d rows %v", len(rows), err)
	}
	for _, r := range rows {
		if len(r) != len(CSVHeader) {
			t.Fatalf("columns %d", len(r))
		}
	}
	col := map[string]int{}
	for i, h := range rows[0] {
		col[h] = i
	}
	if rows[1][col["user_agent"]] != "'=HYPERLINK(\"http://x\")" || rows[2][col["device"]] != "'@evil" {
		t.Errorf("formula guard: %q %q", rows[1][col["user_agent"]], rows[2][col["device"]])
	}
	r := rows[len(rows)-1] // the oldest: 192.0.2.5, socket setup
	if r[col["imsi"]] != "001010000000001" || r[col["down_mbps"]] != "100" || r[col["rat_end"]] != "5g" || r[col["rat_start"]] != "" || r[col["rat_changed"]] != "no" || r[col["upf_backend"]] != "socket" ||
		r[col["time_utc"]] != t0.Add(time.Hour).Format(time.RFC3339Nano) || r[col["ue_known"]] != "yes" {
		t.Errorf("row %v", r)
	}
}

// A log as the vendored worker writes it with telemetry_level "full" (one
// "<epoch ms>: <phase>: <status>, took <n>ms" line per phase, CRLF-tolerant).
const workerLog = "1766000000000: IP: 192.0.2.5 - private IPv4 access, took 41ms\n" +
	"1766000001500: dlTest: 312.45, took 15021ms\n" +
	"1766000017000: ulTest: 48.10, took 15034ms\r\n" +
	"1766000033000: ping: 24.30 jitter: 3.10, took 1204ms\n"

func TestPhasesWorkerLog(t *testing.T) {
	dl, ul, ping, ab := phases(workerLog)
	if dl == nil || ul == nil || ping == nil || *dl != 15021 || *ul != 15034 || *ping != 1204 || ab {
		t.Errorf("%v %v %v %v", dl, ul, ping, ab)
	}
}

func TestServerTimingWinsOverLog(t *testing.T) {
	svc, _ := newSvc(&MemStore{})
	d, u, p := 15100, 15200, 1300
	// No log at all: the server's timing fills the phases.
	r, err := svc.Ingest(context.Background(), Report{ClientIP: "192.0.2.9", Down: "10", Up: "5", Ping: "20",
		DownPhaseMs: &d, UpPhaseMs: &u, PingPhaseMs: &p})
	if err != nil {
		t.Fatal(err)
	}
	if *r.DownPhase != 15100 || *r.UpPhase != 15200 || *r.PingPhase != 1300 || r.DurationMs != 31600 {
		t.Errorf("%+v", r)
	}
	// Both present: the server wins; a phase only the log has is kept.
	r, err = svc.Ingest(context.Background(), Report{ClientIP: "192.0.2.10", Down: "10", Up: "5", Ping: "20", Log: workerLog, DownPhaseMs: &d})
	if err != nil {
		t.Fatal(err)
	}
	if *r.DownPhase != 15100 || *r.UpPhase != 15034 || *r.PingPhase != 1204 {
		t.Errorf("%+v", r)
	}
}

func TestKeyBuffers(t *testing.T) {
	u := UserPlane{UPF: Plane{Backend: "native", Workers: 4, ReceiveBatch: 16, TransmitBatch: 16}, SGWU: Plane{Backend: "socket", ReceiveBuffer: 4 << 20}, CoreVersion: "2.7.6-test"}
	u.MakeKey()
	if u.Key != "UPF native w4 b16/16, SGW-U socket rbuf 4M, core 2.7.6-test" {
		t.Errorf("key %q", u.Key)
	}
	u.SGWU.ReceiveBuffer = 0
	u.MakeKey()
	if u.Key != "UPF native w4 b16/16, SGW-U socket, core 2.7.6-test" {
		t.Errorf("no buffer: key %q", u.Key)
	}
}
