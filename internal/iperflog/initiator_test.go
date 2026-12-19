package iperflog

import (
	"context"
	"strings"
	"testing"
	"time"
)

// A phone's test is phone-initiated; a core run is stored with core, who
// started it and its live key; the filter and summary tell them apart.
func TestInitiatedByIsStoredFilteredAndSummarised(t *testing.T) {
	rat := "5g"
	svc, st := newSvc(&rat)
	ctx := context.Background()
	if _, err := svc.Handle(ctx, Message{Kind: "end", Report: ptr(report(t, "tcp_download.jsonl"))}); err != nil {
		t.Fatal(err)
	}
	// The core's client: reverse flag means the phone sends.
	p := &Parser{Client: true, PeerIP: "198.51.100.7", PeerPort: 5201, ServerAddr: "198.51.100.1", RunID: "abc"}
	lines := []string{
		`{"event":"start","data":{"version":"iperf 3.20","timestamp":{"timemillisecs":1766000000000},"test_start":{"protocol":"TCP","num_streams":1,"blksize":131072,"duration":2,"reverse":1,"target_bitrate":5000000}}}`,
		`{"event":"interval","data":{"streams":[],"sum":{"end":1,"seconds":1,"bytes":625000,"bits_per_second":5000000,"sender":false}}}`,
		`{"event":"end","data":{"sum_sent":{"seconds":2,"bytes":1250000,"bits_per_second":5000000,"retransmits":3},"sum_received":{"seconds":2,"bytes":1250000,"bits_per_second":4990000}}}`,
	}
	var rep *Report
	for _, l := range lines {
		for _, u := range p.Line([]byte(l)) {
			if u.Kind == UpdateStart && (u.Running.RunID != "abc" || u.Running.InitiatedBy != InitiatedCore || u.Running.TargetBps != 5000000) {
				t.Errorf("running %+v", u.Running)
			}
			if u.Kind == UpdateEnd {
				rep = u.Report
			}
		}
	}
	if rep == nil || rep.Direction != DirUpload || rep.UpBps == nil || *rep.UpBps != 4.99e6 || rep.DownBps != nil || rep.ClientIP != "198.51.100.7" || rep.ServerAddr != "198.51.100.1" {
		t.Fatalf("report %+v", rep)
	}
	rep.StartedBy = "alice"
	if err := svc.ApplyLive(ctx, Running{RunID: "abc", ClientIP: "198.51.100.7", ServerAddr: "198.51.100.1", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if got := svc.Live.Snapshot(time.Now()); len(got.Running) != 1 || got.Running[0].RunID != "abc" {
		t.Fatalf("live %+v", got.Running)
	}
	res, err := svc.IngestRun(ctx, "abc", *rep)
	if err != nil {
		t.Fatal(err)
	}
	if res.InitiatedBy != InitiatedCore || res.StartedBy != "alice" || res.RATStart != "5g" {
		t.Errorf("result %+v", res)
	}
	if got := svc.Live.Snapshot(time.Now()); len(got.Running) != 0 {
		t.Errorf("run still live: %+v", got.Running)
	}
	if err := svc.ApplyLive(ctx, Running{ClientIP: "203.0.113.9"}); err != ErrNotAllowed {
		t.Error("a non-pool address was accepted")
	}
	for f, want := range map[string]int{"": 2, InitiatedPhone: 1, InitiatedCore: 1} {
		_, n, _ := st.List(ctx, Filter{Initiator: f}, 0, 10)
		if n != want {
			t.Errorf("filter %q: %d, want %d", f, n, want)
		}
	}
	all, _, _ := st.List(ctx, Filter{}, 0, 10)
	sum := Summarize(all)
	if len(sum.ByInitiator) != 2 || sum.ByInitiator[0].Key != InitiatedPhone || sum.ByInitiator[1].Label != "Core-initiated" {
		t.Errorf("by initiator %+v", sum.ByInitiator)
	}
	var b strings.Builder
	if err := WriteCSV(&b, all); err != nil || !strings.Contains(b.String(), "initiated_by,started_by") || !strings.Contains(b.String(), "core,alice") {
		t.Errorf("csv %v\n%s", err, b.String())
	}
}
