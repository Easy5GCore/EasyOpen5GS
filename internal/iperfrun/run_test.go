package iperfrun

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/iperflog"
	"github.com/Easy5GCore/EasyOpen5GS/internal/speedlog"
)

func TestValidateAndArgs(t *testing.T) {
	l := RunLimits{MaxDurationS: 60, MaxRateMbit: 100}
	ok := RunRequest{IP: "192.0.2.5", Protocol: "udp", Direction: "download", RateMbit: 2, Duration: 20}
	s, err := Validate(ok, l)
	if err != nil {
		t.Fatal(err)
	}
	s.Gateway = "192.0.2.1"
	want := []string{"-c", "192.0.2.5", "-p", "5201", "-B", "192.0.2.1", "-4", "--json-stream", "--forceflush", "-i", "1", "-t", "20", "--connect-timeout", "5000", "-u", "-b", "2M"}
	if got := s.Args(); !slices.Equal(got, want) {
		t.Errorf("args %v\nwant %v", got, want)
	}
	r := ok
	r.Protocol, r.Direction, r.RateMbit, r.Streams, r.Length, r.Port = "tcp", "upload", 0.5, 4, 1200, 5300
	s, err = Validate(r, l)
	if err != nil {
		t.Fatal(err)
	}
	s.Gateway = "192.0.2.1"
	a := strings.Join(s.Args(), " ")
	for _, w := range []string{"-p 5300", "-b 500K", "-R", "-P 4", "-l 1200"} {
		if !strings.Contains(a, w) {
			t.Errorf("%q missing in %s", w, a)
		}
	}
	if strings.Contains(a, " -u") {
		t.Errorf("tcp has -u: %s", a)
	}
	bad := map[string]RunRequest{
		"ip":       {IP: "192.0.2.5; rm -rf /", Protocol: "tcp", Direction: "download"},
		"ip6":      {IP: "2001:db8::1", Protocol: "tcp", Direction: "download"},
		"proto":    {IP: "192.0.2.5", Protocol: "sctp", Direction: "download"},
		"dir":      {IP: "192.0.2.5", Protocol: "tcp", Direction: "both"},
		"udp rate": {IP: "192.0.2.5", Protocol: "udp", Direction: "download"},
		"rate":     {IP: "192.0.2.5", Protocol: "tcp", Direction: "download", RateMbit: 101},
		"neg rate": {IP: "192.0.2.5", Protocol: "tcp", Direction: "download", RateMbit: -1},
		"dur":      {IP: "192.0.2.5", Protocol: "tcp", Direction: "download", Duration: 61},
		"streams":  {IP: "192.0.2.5", Protocol: "tcp", Direction: "download", Streams: 33},
		"length":   {IP: "192.0.2.5", Protocol: "udp", Direction: "download", RateMbit: 1, Length: 70000},
		"port":     {IP: "192.0.2.5", Protocol: "tcp", Direction: "download", Port: 70000},
	}
	for n, r := range bad {
		if _, err := Validate(r, l); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", n, err)
		}
	}
}

// fakeSink is the result service stand-in: pool 192.0.2.0/24, one live UE.
type fakeSink struct {
	mu     sync.Mutex
	live   []iperflog.Running
	stored []iperflog.Report
	pool   netip.Prefix
	ue     netip.Addr
}

func (f *fakeSink) ApplyLive(_ context.Context, r iperflog.Running) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.live = append(f.live, r)
	return nil
}
func (f *fakeSink) DropLive(string) {}
func (f *fakeSink) IngestRun(_ context.Context, _ string, rep iperflog.Report) (*iperflog.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stored = append(f.stored, rep)
	return &iperflog.Result{ID: uint64(len(f.stored)), Test: rep.Test}, nil
}
func (f *fakeSink) Resolve(_ context.Context, ip netip.Addr) *speedlog.UE {
	if ip == f.ue {
		return &speedlog.UE{Known: true, IMSI: "001010000000001", DNN: "internet", RAT: "5g", MSISDN: []string{}}
	}
	return nil
}
func (f *fakeSink) InPools(_ context.Context, ip netip.Addr) bool { return f.pool.Contains(ip) }

const fakeStart = `{"event":"start","data":{"version":"iperf 3.20","timestamp":{"timemillisecs":1766000000000},"test_start":{"protocol":"UDP","num_streams":1,"blksize":1460,"duration":2,"reverse":REV,"target_bitrate":2000000}}}`
const fakeIv = `{"event":"interval","data":{"streams":[],"sum":{"start":0,"end":1,"seconds":1,"bytes":250000,"bits_per_second":2000000,"sender":SENDER}}}`
const fakeEnd = `{"event":"end","data":{"sum_sent":{"seconds":2,"bytes":500000,"bits_per_second":2000000,"packets":400},"sum_received":{"seconds":2,"bytes":497500,"bits_per_second":1990000,"jitter_ms":0.4,"lost_packets":2,"packets":400,"lost_percent":0.5},"cpu_utilization_percent":{"host_total":1.5,"remote_total":2.5}}}`

// fakeBin writes a script that records its arguments and prints a client
// stream (rev: 1 for -R, with the phone sending).
func fakeBin(t *testing.T, body string) (bin, argsFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args")
	bin = filepath.Join(dir, "iperf3")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"$@\" > "+argsFile+"\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return
}

func newMgr(t *testing.T, bin string, sink *fakeSink) *Manager {
	return New(Config{Bin: bin, Sink: sink, Env: []string{"PATH=/usr/bin:/bin"},
		Gateway: func(_ context.Context, ip netip.Addr) (string, string, bool) {
			if sink.pool.Contains(ip) {
				return "192.0.2.1", "internet", true
			}
			return "", "", false
		}})
}

func wait(t *testing.T, m *Manager) {
	t.Helper()
	done := make(chan struct{})
	go func() { m.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("run did not finish")
	}
}

func TestRunDownloadStoresCoreResult(t *testing.T) {
	script := "cat <<'EOF'\n" + strings.ReplaceAll(fakeStart, "REV", "0") + "\n" + strings.ReplaceAll(fakeIv, "SENDER", "true") + "\n" + fakeEnd + "\nEOF\n"
	bin, argsFile := fakeBin(t, script)
	sink := &fakeSink{pool: netip.MustParsePrefix("192.0.2.0/24"), ue: netip.MustParseAddr("192.0.2.5")}
	m := newMgr(t, bin, sink)
	run, err := m.Start(context.Background(), RunRequest{IP: "192.0.2.5", Protocol: "udp", Direction: "download", RateMbit: 2, Duration: 2}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(run.Command, "-b 2M") || run.UE.IMSI == "" {
		t.Errorf("run %+v", run)
	}
	wait(t, m)
	args, _ := os.ReadFile(argsFile)
	if !strings.Contains(string(args), "-c 192.0.2.5 -p 5201 -B 192.0.2.1") {
		t.Errorf("args %q", args)
	}
	if len(sink.stored) != 1 {
		t.Fatalf("stored %d", len(sink.stored))
	}
	r := sink.stored[0]
	if r.InitiatedBy != iperflog.InitiatedCore || r.StartedBy != "alice" || r.Direction != "download" || r.ClientIP != "192.0.2.5" ||
		r.ServerAddr != "192.0.2.1" || r.TargetBps != 2_000_000 || r.Status != "ok" {
		t.Errorf("report %+v", r.Test)
	}
	if r.DownBps == nil || *r.DownBps != 2e6 || r.LostPercent == nil || *r.LostPercent != 0.5 || len(r.Intervals) != 1 || r.Intervals[0].DownBps == nil {
		t.Errorf("numbers %+v", r.Test)
	}
	got, _ := m.Get(run.ID)
	if got.State != StateDone || got.ResultID != 1 {
		t.Errorf("state %+v", got)
	}
	if len(sink.live) == 0 || sink.live[0].RunID != run.ID {
		t.Errorf("live %+v", sink.live)
	}
}

func TestRunUploadIsReverse(t *testing.T) {
	script := "cat <<'EOF'\n" + strings.ReplaceAll(fakeStart, "REV", "1") + "\n" + strings.ReplaceAll(fakeIv, "SENDER", "false") + "\n" + fakeEnd + "\nEOF\n"
	bin, argsFile := fakeBin(t, script)
	sink := &fakeSink{pool: netip.MustParsePrefix("192.0.2.0/24"), ue: netip.MustParseAddr("192.0.2.5")}
	m := newMgr(t, bin, sink)
	if _, err := m.Start(context.Background(), RunRequest{IP: "192.0.2.5", Protocol: "udp", Direction: "upload", RateMbit: 2, Duration: 2}, "bob"); err != nil {
		t.Fatal(err)
	}
	wait(t, m)
	args, _ := os.ReadFile(argsFile)
	if !strings.Contains(string(args), " -R") {
		t.Errorf("no -R: %q", args)
	}
	r := sink.stored[0]
	if r.Direction != "upload" || r.UpBps == nil || *r.UpBps != 1.99e6 || r.DownBps != nil || r.Intervals[0].UpBps == nil {
		t.Errorf("upload report %+v", r.Test)
	}
}

func TestRunRefusals(t *testing.T) {
	bin, _ := fakeBin(t, "sleep 5\n")
	sink := &fakeSink{pool: netip.MustParsePrefix("192.0.2.0/24"), ue: netip.MustParseAddr("192.0.2.5")}
	m := newMgr(t, bin, sink)
	ctx := context.Background()
	req := RunRequest{IP: "192.0.2.5", Protocol: "tcp", Direction: "download", Duration: 5}
	// outside every pool
	if _, err := m.Start(ctx, RunRequest{IP: "198.51.100.5", Protocol: "tcp", Direction: "download"}, "a"); !errors.Is(err, ErrNoSession) {
		t.Errorf("outside pool: %v", err)
	}
	// in a pool, but no session holds it
	if _, err := m.Start(ctx, RunRequest{IP: "192.0.2.77", Protocol: "tcp", Direction: "download"}, "a"); !errors.Is(err, ErrNoSession) {
		t.Errorf("no session: %v", err)
	}
	// loopback / management addresses are never pool addresses
	if _, err := m.Start(ctx, RunRequest{IP: "127.0.0.1", Protocol: "tcp", Direction: "download"}, "a"); !errors.Is(err, ErrNoSession) {
		t.Errorf("loopback: %v", err)
	}
	run, err := m.Start(ctx, req, "a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start(ctx, req, "b"); !errors.Is(err, ErrBusy) {
		t.Errorf("second run to one UE: %v", err)
	}
	if !m.Busy("192.0.2.5") {
		t.Error("not busy")
	}
	if _, err := m.Stop(run.ID, "a"); err != nil {
		t.Fatal(err)
	}
	wait(t, m)
	if _, err := m.Stop("nope", "a"); !errors.Is(err, ErrNotFound) {
		t.Errorf("stop unknown: %v", err)
	}
	got, _ := m.Get(run.ID)
	if got.State != StateDone || !got.Stopped || got.Status != "aborted" || !strings.Contains(got.Reason, "stopped by a") {
		t.Errorf("stopped run %+v", got)
	}
}

func TestRunConcurrencyCap(t *testing.T) {
	bin, _ := fakeBin(t, "sleep 5\n")
	sink := &fakeSink{pool: netip.MustParsePrefix("192.0.2.0/24"), ue: netip.MustParseAddr("192.0.2.5")}
	m := newMgr(t, bin, sink)
	m.c.Limits = func(context.Context) RunLimits { return RunLimits{MaxConcurrent: 1} }
	m.c.Sink = capSink{sink}
	ctx := context.Background()
	if _, err := m.Start(ctx, RunRequest{IP: "192.0.2.5", Protocol: "tcp", Direction: "download", Duration: 5}, "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start(ctx, RunRequest{IP: "192.0.2.6", Protocol: "tcp", Direction: "download", Duration: 5}, "a"); !errors.Is(err, ErrTooMany) {
		t.Errorf("cap: %v", err)
	}
	m.StopAll()
	wait(t, m)
}

// capSink knows two UEs.
type capSink struct{ *fakeSink }

func (c capSink) Resolve(_ context.Context, ip netip.Addr) *speedlog.UE {
	return &speedlog.UE{Known: true, IMSI: "00101000000000" + ip.String()[len(ip.String())-1:], DNN: "internet", MSISDN: []string{}}
}

func TestRunConnectFailureIsStoredFailed(t *testing.T) {
	bin, _ := fakeBin(t, "echo '{\"event\":\"error\",\"data\":\"error - unable to connect to server: Connection refused\"}'\nexit 1\n")
	sink := &fakeSink{pool: netip.MustParsePrefix("192.0.2.0/24"), ue: netip.MustParseAddr("192.0.2.5")}
	m := newMgr(t, bin, sink)
	if _, err := m.Start(context.Background(), RunRequest{IP: "192.0.2.5", Protocol: "tcp", Direction: "download"}, "a"); err != nil {
		t.Fatal(err)
	}
	wait(t, m)
	r := sink.stored[0]
	if r.Status != "failed" || r.Reason != "unable to connect to server: Connection refused" || r.InitiatedBy != "core" {
		t.Errorf("failed report %+v", r.Test)
	}
}

func TestRunNoBinary(t *testing.T) {
	sink := &fakeSink{pool: netip.MustParsePrefix("192.0.2.0/24"), ue: netip.MustParseAddr("192.0.2.5")}
	m := newMgr(t, "/nonexistent/iperf3", sink)
	if _, err := m.Start(context.Background(), RunRequest{IP: "192.0.2.5", Protocol: "tcp", Direction: "download"}, "a"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("%v", err)
	}
}
