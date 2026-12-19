package iperflog

import (
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/speedlog"
)

// The fixtures in testdata are real iperf3 3.20 --json-stream output of the
// server (Ubuntu 26.04), captured with a client at 198.51.100.7 against a
// server at 192.0.2.1.

func parseFile(t *testing.T, name string) (ups []Update) {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	p := &Parser{Instance: 1, ServerAddr: "192.0.2.1", ServerPort: 5201}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		ups = append(ups, p.Line(sc.Bytes())...)
	}
	return ups
}

func report(t *testing.T, name string) Report {
	t.Helper()
	for _, u := range parseFile(t, name) {
		if u.Kind == UpdateEnd {
			return *u.Report
		}
	}
	t.Fatalf("%s: no end", name)
	return Report{}
}

func TestParseTCPUpload(t *testing.T) {
	r := report(t, "tcp_upload.jsonl")
	if r.ClientIP != "198.51.100.7" || r.ServerAddr != "192.0.2.1" || r.ServerPort != 5201 || r.Instance != 1 {
		t.Errorf("endpoints %+v", r.Test)
	}
	if r.Protocol != "tcp" || r.Direction != DirUpload || r.Streams != 1 || r.DurationS != 3 || r.BlockSize != 131072 || r.IPerfVersion != "iperf 3.20" {
		t.Errorf("test %+v", r.Test)
	}
	if r.Status != StatusOK || r.Reason != "" {
		t.Errorf("status %q %q", r.Status, r.Reason)
	}
	if r.UpBps == nil || *r.UpBps < 9e9 || *r.UpBytes != 3417047040 || r.DownBps != nil {
		t.Errorf("rates up=%v down=%v", r.UpBps, r.DownBps)
	}
	if r.Congestion != "cubic" || r.CPUServerPct == nil || *r.CPUServerPct < 70 || r.CPUClientPct != nil {
		t.Errorf("cc %q cpu %v/%v", r.Congestion, r.CPUServerPct, r.CPUClientPct)
	}
	if len(r.Intervals) != 4 || r.Intervals[0].UpBps == nil || r.Intervals[0].DownBps != nil || r.Intervals[2].End < 3 {
		t.Errorf("intervals %+v", r.Intervals)
	}
	if !r.Time.Equal(time.UnixMilli(1797652113632)) {
		t.Errorf("time %v", r.Time)
	}
	if lines := strings.Count(r.Raw, "\n") + 1; lines != 6 || !strings.HasPrefix(r.Raw, `{"event":"start"`) {
		t.Errorf("raw has %d lines", lines)
	}
}

func TestParseTCPDownloadHasRTTAndRetransmits(t *testing.T) {
	r := report(t, "tcp_download.jsonl")
	if r.Direction != DirDownload || r.DownBps == nil || r.UpBps != nil || *r.DownBytes != 4154458112 {
		t.Fatalf("%+v", r.Test)
	}
	if r.Retransmits == nil || *r.Retransmits != 0 {
		t.Errorf("retransmits %v", r.Retransmits)
	}
	if r.RTTMeanUs == nil || *r.RTTMeanUs != 89 || *r.RTTMinUs != 85 || *r.RTTMaxUs != 101 || *r.CwndMaxBytes != 2422871 {
		t.Errorf("rtt %v %v %v cwnd %v", r.RTTMeanUs, r.RTTMinUs, r.RTTMaxUs, r.CwndMaxBytes)
	}
	if iv := r.Intervals[0]; iv.DownBps == nil || iv.RTTUs == nil || iv.CwndBytes == nil || iv.Retransmits == nil {
		t.Errorf("interval %+v", iv)
	}
}

func TestParseBidirectional(t *testing.T) {
	r := report(t, "tcp_bidir.jsonl")
	if r.Direction != DirBidir || r.Streams != 2 || r.UpBps == nil || r.DownBps == nil {
		t.Fatalf("%+v", r.Test)
	}
	if *r.UpBytes != 9544663040 || *r.DownBytes != 9407299584 {
		t.Errorf("bytes %d %d", *r.UpBytes, *r.DownBytes)
	}
	if iv := r.Intervals[0]; iv.UpBps == nil || iv.DownBps == nil || iv.RTTUs == nil {
		t.Errorf("interval %+v", iv)
	}
}

func TestParseUDP(t *testing.T) {
	up := report(t, "udp_upload.jsonl")
	if up.Protocol != "udp" || up.TargetBps != 20000000 || up.UpBps == nil || *up.UpBps < 19e6 {
		t.Fatalf("%+v", up.Test)
	}
	if up.JitterMs == nil || up.LostPackets == nil || *up.LostPackets != 0 || up.Packets == nil || *up.Packets != 229 || up.LostPercent == nil || up.OutOfOrder == nil {
		t.Errorf("udp stats %v %v %v %v %v", up.JitterMs, up.LostPackets, up.Packets, up.LostPercent, up.OutOfOrder)
	}
	if up.Intervals[0].JitterMs == nil {
		t.Errorf("interval jitter missing")
	}
	down := report(t, "udp_download.jsonl")
	if down.Direction != DirDownload || down.DownBps == nil || down.UpBps != nil || down.LostPercent != nil {
		t.Errorf("download %+v", down.Test)
	}
}

func TestParseAbortedKeepsWhatWasMeasured(t *testing.T) {
	r := report(t, "tcp_aborted.jsonl")
	if r.Status != StatusAborted || !strings.Contains(r.Reason, "unexpectedly closed") {
		t.Fatalf("status %q reason %q", r.Status, r.Reason)
	}
	if r.UpBps == nil || *r.UpBps < 1e9 || len(r.Intervals) != 1 || r.ElapsedS < 1 {
		t.Errorf("partial %v %d %v", r.UpBps, len(r.Intervals), r.ElapsedS)
	}
}

func TestParseRefusedRequestIsNotATest(t *testing.T) {
	var kinds []UpdateKind
	var msg string
	for _, u := range parseFile(t, "refused_duration.jsonl") {
		kinds = append(kinds, u.Kind)
		msg += u.Message
	}
	if len(kinds) != 1 || kinds[0] != UpdateError || !strings.Contains(msg, "exceeds the server's maximum") {
		t.Errorf("%v %q", kinds, msg)
	}
}

func TestParserLiveUpdatesAndClose(t *testing.T) {
	ups := parseFile(t, "tcp_upload.jsonl")
	var start, ivs int
	for _, u := range ups {
		switch u.Kind {
		case UpdateStart:
			start++
			if u.Running.ClientIP != "198.51.100.7" || u.Running.Direction != DirUpload || u.Running.Last != nil {
				t.Errorf("start %+v", u.Running)
			}
		case UpdateInterval:
			ivs++
			if u.Running.Last == nil || u.Running.ElapsedS <= 0 {
				t.Errorf("interval %+v", u.Running)
			}
		}
	}
	if start != 1 || ivs != 4 {
		t.Errorf("start %d intervals %d", start, ivs)
	}
	// A process that dies mid-test ends it as aborted.
	p := &Parser{Instance: 1, ServerAddr: "192.0.2.1", ServerPort: 5201}
	b, _ := os.ReadFile("testdata/tcp_upload.jsonl")
	lines := bytes.Split(b, []byte("\n"))
	for _, l := range lines[:2] {
		p.Line(l)
	}
	if !p.Active() {
		t.Fatal("not active")
	}
	end := p.Close("")
	if len(end) != 1 || end[0].Report.Status != StatusAborted || p.Active() {
		t.Errorf("close %+v", end)
	}
	// Garbage and a stray end are ignored.
	if len(p.Line([]byte("iperf3: error"))) != 0 || len(p.Line([]byte(`{"event":"end","data":{}}`))) != 0 {
		t.Error("noise produced updates")
	}
}

func TestThinKeepsTheCap(t *testing.T) {
	var ivs []Interval
	for i := 0; i < 10000; i++ {
		ivs = append(ivs, Interval{End: float64(i)})
	}
	out, thinned := thin(ivs)
	if !thinned || len(out) != MaxIntervals || out[0].End != 0 {
		t.Errorf("%v %d", thinned, len(out))
	}
}

// ---- the service: correlation, RAT at start and end, validation

type fakeUEs struct{ rat *string }

func (f fakeUEs) Resolve(_ context.Context, ip netip.Addr) (*speedlog.UE, error) {
	if ip.String() != "198.51.100.7" {
		return nil, nil
	}
	return &speedlog.UE{IMSI: "001010000000001", MSISDN: []string{"15555550101"}, DeviceName: "Test phone", DNN: "internet", RAT: *f.rat, SessionID: 3}, nil
}

type fakeSnap struct{}

func (fakeSnap) UserPlane(context.Context) speedlog.UserPlane {
	return speedlog.UserPlane{UPF: speedlog.Plane{Backend: "native", Workers: 4}, SGWU: speedlog.Plane{Backend: "socket"}, CoreVersion: "2.7.5"}
}

func newSvc(rat *string) (*Service, *MemStore) {
	st := &MemStore{}
	return &Service{Store: st, Resolver: fakeUEs{rat}, Snap: fakeSnap{},
		Pools: func(context.Context) []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("198.51.100.0/24")} }}, st
}

func TestIngestCorrelatesUEAndSnapshotsSetup(t *testing.T) {
	rat := "5g"
	svc, st := newSvc(&rat)
	ctx := context.Background()
	id, err := svc.Handle(ctx, Message{Kind: "end", Report: ptr(report(t, "tcp_download.jsonl"))})
	if err != nil || id != 1 {
		t.Fatalf("%d %v", id, err)
	}
	r, _ := st.Get(ctx, id)
	if !r.UE.Known || r.UE.IMSI != "001010000000001" || r.UE.DeviceName != "Test phone" || r.UE.DNN != "internet" || r.ClientIP != "198.51.100.7" {
		t.Errorf("ue %+v", r.UE)
	}
	if r.UserPlane.CoreVersion != "2.7.5" || !strings.Contains(r.UserPlane.Key, "UPF native w4") || !strings.Contains(r.UserPlane.Key, "core 2.7.5") {
		t.Errorf("setup %q", r.UserPlane.Key)
	}
	if r.RATStart != "5g" || r.RATEnd != "5g" || r.Raw == "" {
		t.Errorf("rat %q %q raw %d", r.RATStart, r.RATEnd, len(r.Raw))
	}
	if list, _, _ := st.List(ctx, Filter{}, 0, 10); list[0].Raw != "" {
		t.Error("the list carries the raw JSON")
	}
}

func TestRATIsRecordedAtStartAndEnd(t *testing.T) {
	rat := "4g"
	svc, st := newSvc(&rat)
	ctx := context.Background()
	rep := report(t, "tcp_upload.jsonl")
	// The test starts on 4G: the live view resolves the UE then.
	run := Running{ServerAddr: rep.ServerAddr, ServerPort: rep.ServerPort, ClientIP: rep.ClientIP, ClientPort: rep.ClientPort, Protocol: "tcp",
		Direction: DirUpload, StartedAt: rep.Time}
	if _, err := svc.Handle(ctx, Message{Kind: "live", Running: &run}); err != nil {
		t.Fatal(err)
	}
	live := svc.Live.Snapshot(time.Now())
	if len(live.Running) != 1 || live.Running[0].UE.IMSI != "001010000000001" || live.Running[0].RATStart != "4g" {
		t.Fatalf("live %+v", live.Running)
	}
	rat = "5g" // the phone moved
	id, err := svc.Handle(ctx, Message{Kind: "end", Report: &rep})
	if err != nil {
		t.Fatal(err)
	}
	r, _ := st.Get(ctx, id)
	if r.RATStart != "4g" || r.RATEnd != "5g" {
		t.Errorf("rat %q -> %q", r.RATStart, r.RATEnd)
	}
	if got := RATLabel(r.RATStart, r.RATEnd); got != "4G → 5G" {
		t.Errorf("label %q", got)
	}
	// A move matches the filter by either RAT.
	for _, want := range []string{"4g", "5g"} {
		if l, _, _ := st.List(ctx, Filter{RAT: want}, 0, 10); len(l) != 1 {
			t.Errorf("filter rat=%s: %d", want, len(l))
		}
	}
	if l, _, _ := st.List(ctx, Filter{RAT: "wifi"}, 0, 10); len(l) != 0 {
		t.Error("wifi matched")
	}
	if len(svc.Live.Snapshot(time.Now()).Running) != 0 {
		t.Error("a finished test is still live")
	}
}

func TestIngestRejectsOutsideThePoolsAndBadReports(t *testing.T) {
	rat := "5g"
	svc, st := newSvc(&rat)
	ctx := context.Background()
	rep := report(t, "tcp_upload.jsonl")
	out := rep
	out.ClientIP = "203.0.113.9"
	if _, err := svc.Ingest(ctx, out); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("outside the pools: %v", err)
	}
	bad := rep
	bad.Protocol = "sctp"
	if _, err := svc.Ingest(ctx, bad); !errors.Is(err, ErrInvalid) {
		t.Errorf("protocol: %v", err)
	}
	big := rep
	big.Raw = strings.Repeat("x", MaxRaw+1)
	if _, err := svc.Ingest(ctx, big); !errors.Is(err, ErrInvalid) {
		t.Errorf("raw size: %v", err)
	}
	// An unknown UE is stored as such.
	unk := rep
	unk.ClientIP = "198.51.100.99"
	r, err := svc.Ingest(ctx, unk)
	if err != nil || r.UE.Known {
		t.Errorf("unknown UE: %v %+v", err, r)
	}
	if l, _, _ := st.List(ctx, Filter{RAT: "unknown"}, 0, 10); len(l) != 1 {
		t.Errorf("unknown filter: %d", len(l))
	}
}

func TestFilterRetentionAndSummary(t *testing.T) {
	rat := "5g"
	svc, st := newSvc(&rat)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	mk := func(i int, proto, dir, status, rs, re string, up, down float64) {
		u, d := up*1e6, down*1e6
		r := Result{Test: Test{Time: t0.Add(time.Duration(i) * time.Hour), ClientIP: "198.51.100.7", Protocol: proto, Direction: dir, Status: status}, RATStart: rs, RATEnd: re,
			UE: speedlog.UE{Known: true, IMSI: "001010000000001", MSISDN: []string{"15555550101"}}, UserPlane: speedlog.UserPlane{Key: "UPF socket"}}
		if up > 0 {
			r.UpBps = &u
		}
		if down > 0 {
			r.DownBps = &d
		}
		_, _ = st.Insert(ctx, r)
	}
	mk(0, "tcp", DirUpload, StatusOK, "4g", "4g", 20, 0)
	mk(1, "tcp", DirUpload, StatusOK, "4g", "4g", 30, 0)
	mk(2, "tcp", DirUpload, StatusOK, "5g", "5g", 100, 0)
	mk(3, "tcp", DirDownload, StatusOK, "4g", "5g", 0, 60)
	mk(4, "udp", DirUpload, StatusFailed, "5g", "5g", 0, 0)
	if l, n, _ := st.List(ctx, Filter{Protocol: "udp"}, 0, 10); n != 1 || l[0].Status != StatusFailed {
		t.Errorf("udp filter %d", n)
	}
	if _, n, _ := st.List(ctx, Filter{Direction: DirDownload, Status: StatusOK}, 0, 10); n != 1 {
		t.Errorf("direction filter %d", n)
	}
	if _, n, _ := st.List(ctx, Filter{From: t0.Add(2 * time.Hour)}, 0, 10); n != 3 {
		t.Errorf("from filter %d", n)
	}
	rs, _, _ := st.List(ctx, Filter{}, 0, 0)
	s := Summarize(rs)
	if s.Total.Tests != 5 || s.Total.Failed != 1 {
		t.Errorf("total %+v", s.Total)
	}
	by := map[string]Group{}
	for _, g := range s.ByRAT {
		by[g.Label] = g
	}
	if len(by) != 3 || by["4G LTE"].Tests != 2 || by["5G NR"].Tests != 2 || by["4G → 5G"].Tests != 1 {
		t.Fatalf("by rat %+v", by)
	}
	c := by["4G LTE"].Cells[0]
	if c.Direction != DirUpload || c.Protocol != "tcp" || c.Mbps.Count != 2 || c.Mbps.Median != 25 || c.Mbps.Best != 30 || c.Mbps.P10 != 21 || c.Mbps.P90 != 29 {
		t.Errorf("cell %+v", c)
	}
	if by["4G → 5G"].Cells[0].Direction != DirDownload || by["4G → 5G"].Cells[0].Mbps.Median != 60 {
		t.Errorf("moved %+v", by["4G → 5G"].Cells)
	}
	// Retention: oldest go first.
	if err := st.SetSettings(ctx, Settings{MaxResults: 2}); err != nil {
		t.Fatal(err)
	}
	if n, _ := svc.Retain(ctx); n != 3 {
		t.Errorf("retain deleted %d", n)
	}
	if _, n, _ := st.List(ctx, Filter{}, 0, 0); n != 2 {
		t.Errorf("left %d", n)
	}
}

func TestCSVHasTheRATColumns(t *testing.T) {
	up := 50e6
	var b bytes.Buffer
	err := WriteCSV(&b, []Result{{ID: 1, Test: Test{Time: time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC), ClientIP: "198.51.100.7", Protocol: "tcp",
		Direction: DirUpload, Status: StatusOK, UpBps: &up, Reason: "=cmd"}, RATStart: "4g", RATEnd: "5g", UE: speedlog.UE{Known: true, IMSI: "001010000000001", MSISDN: []string{"1", "2"}}}})
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := csv.NewReader(&b).ReadAll()
	if len(rows) != 2 || len(rows[0]) != len(rows[1]) || len(rows[0]) != len(CSVHeader) {
		t.Fatalf("shape %d", len(rows))
	}
	h := map[string]string{}
	for i, k := range rows[0] {
		h[k] = rows[1][i]
	}
	if h["rat_start"] != "4g" || h["rat_end"] != "5g" || h["rat_change"] != "4G → 5G" || h["up_mbps"] != "50" || h["msisdn"] != "1;2" || h["reason"] != "'=cmd" {
		t.Errorf("row %v", h)
	}
}

func TestIngestOverTheSocket(t *testing.T) {
	rat := "5g"
	svc, st := newSvc(&rat)
	sock := filepath.Join(t.TempDir(), "i.sock")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ServeIngest(ctx, sock, svc) }()
	t.Cleanup(func() { cancel(); <-done })
	rep := report(t, "tcp_upload.jsonl")
	var id uint64
	var err error
	for i := 0; i < 100; i++ {
		if id, err = Post(ctx, sock, Message{Kind: "end", Report: &rep}); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil || id != 1 {
		t.Fatalf("post %d %v", id, err)
	}
	if _, n, _ := st.List(ctx, Filter{}, 0, 0); n != 1 {
		t.Errorf("stored %d", n)
	}
	rep.ClientIP = "203.0.113.1"
	if _, err := Post(ctx, sock, Message{Kind: "end", Report: &rep}); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("outside the pools: %v", err)
	}
	if _, err := Post(ctx, sock, Message{Kind: "nope"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad kind: %v", err)
	}
	in := InstanceState{ServerAddr: "192.0.2.1", ServerPort: 5201, State: "listening", Since: time.Now()}
	if _, err := Post(ctx, sock, Message{Kind: "instance", Instance: &in}); err != nil {
		t.Fatal(err)
	}
	if l := svc.Live.Snapshot(time.Now()); len(l.Instances) != 1 || l.Instances[0].State != "listening" {
		t.Errorf("instances %+v", l.Instances)
	}
}

func ptr[T any](v T) *T { return &v }
