package nfstatus

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/paulmataruso/easyopen5gs/internal/agentapi"
	"github.com/paulmataruso/easyopen5gs/internal/core"
)

// logAgent is a fakeAgent that also reads the journal.
type logAgent struct {
	fakeAgent
	mu      sync.Mutex
	queries []agentapi.LogQuery
	lines   []string
	cursor  string
	fail    error
}

func (l *logAgent) Logs(_ context.Context, q agentapi.LogQuery, fn func(agentapi.LogEntry) error) (*agentapi.LogEnd, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.queries = append(l.queries, q)
	if l.fail != nil {
		return nil, l.fail
	}
	for _, m := range l.lines {
		if err := fn(agentapi.LogEntry{Message: m}); err != nil {
			return nil, err
		}
	}
	l.lines = nil
	return &agentapi.LogEnd{Cursor: l.cursor, Done: true}, nil
}

type memStore struct {
	mu    sync.Mutex
	saved map[string][]OverviewPoint
}

func (m *memStore) Save(_ context.Context, t time.Time, s map[string]float64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.saved == nil {
		m.saved = map[string][]OverviewPoint{}
	}
	for k, v := range s {
		m.saved[k] = append(m.saved[k], OverviewPoint{T: t.Unix(), V: v})
	}
	return nil
}

func (m *memStore) Load(context.Context, time.Time) (map[string][]OverviewPoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.saved, nil
}

func TestIncrease(t *testing.T) {
	for _, c := range []struct{ prev, cur, want float64 }{{10, 15, 5}, {10, 10, 0}, {10, 3, 3}, {0, 0, 0}} {
		if got := increase(c.prev, c.cur); got != c.want {
			t.Errorf("increase(%v, %v) = %v, want %v", c.prev, c.cur, got, c.want)
		}
	}
}

func TestSampleCountersAndJournal(t *testing.T) {
	site := l3Site(t, core.CoreBoth)
	ag := &logAgent{cursor: "c1"}
	s := New(ag, nil, fakeSites{site})
	step := 0
	s.scrape = func(_ context.Context, url string) ([]byte, error) {
		switch {
		case strings.Contains(url, "127.0.9.1:"): // mme
			return []byte("enb 2\nenb_ue 7\nmme_session 7\n"), nil
		case strings.Contains(url, "127.0.9.8:"): // amf
			return []byte(fmt.Sprintf("gnb 1\nran_ue 3\nfivegs_amffunction_rm_registeredsubnbr{snssai=\"1\"} 3\n"+
				"fivegs_amffunction_rm_reginitreq %d\nfivegs_amffunction_rm_reginitsucc %d\n"+
				"fivegs_amffunction_rm_reginitfail{cause=\"7\"} %d\n", []int{10, 14, 2}[step], []int{9, 12, 2}[step], []int{1, 2, 0}[step])), nil
		case strings.Contains(url, "127.0.9.5:"): // upf
			return []byte(fmt.Sprintf("fivegs_ep_n3_gtp_indatavolumeqosleveln3upf{qfi=\"9\"} %d\n", []int{1000, 61000, 500}[step])), nil
		}
		return nil, errors.New("refused")
	}
	st := &memStore{}
	t0 := time.Now().Add(-3 * time.Minute)
	s.sampleOnce(context.Background(), st, t0, nil) // baseline: no counter samples, journal position only
	if len(st.saved["sa_reg_req"]) != 0 || len(st.saved["epc_attach_req"]) != 0 {
		t.Fatalf("baseline recorded increases: %v", st.saved)
	}
	if len(st.saved["ues_4g"]) != 1 || st.saved["ues_4g"][0].V != 7 || st.saved["ues_5g"][0].V != 3 {
		t.Fatalf("gauges = %v", st.saved)
	}
	step = 1
	ag.lines = []string{"[001010000000001] Attach request", "[001010000000001] Attach complete",
		"[001010000000002] Attach request", "[001010000000002] Attach reject [OGS_NAS_EMM_CAUSE:15]", "Authentication failure(MAC failure)"}
	s.sampleOnce(context.Background(), st, t0.Add(time.Minute), nil)
	step = 2 // the AMF and UPF restarted: their counters went down
	s.sampleOnce(context.Background(), st, t0.Add(2*time.Minute), nil)

	if q := ag.queries; len(q) != 3 || q[0].After != "" || q[0].Since.IsZero() || q[1].After != "c1" ||
		len(q[0].Units) != 1 || q[0].Units[0] != "open5gs-mmed.service" {
		t.Errorf("journal queries = %+v", q)
	}
	ov := s.Overview(context.Background())
	if ov.SA.RegRequests != 4+2 || ov.SA.RegSuccess != 3+2 || ov.SA.RegFailures != 1+0 {
		t.Errorf("5G = %+v", ov.SA)
	}
	if ov.EPC.AttachRequests != 2 || ov.EPC.AttachComplete != 1 || ov.EPC.AttachRejects != 1 || ov.EPC.AuthFailures != 1 ||
		!ov.EPC.LogsAvailable {
		t.Errorf("4G = %+v", ov.EPC)
	}
	if ov.UserPlane.ULBytes != 60000+500 {
		t.Errorf("user plane = %+v", ov.UserPlane)
	}
	if ov.CoveredSeconds < 170 || ov.WindowSeconds != 86400 {
		t.Errorf("covered %d of %d", ov.CoveredSeconds, ov.WindowSeconds)
	}
	kinds := map[string]string{}
	for _, tr := range ov.Trends {
		kinds[tr.Series] = tr.Kind
		if len(tr.Points) == 0 {
			t.Errorf("empty trend %s", tr.Series)
		}
	}
	for k, want := range map[string]string{"ues_4g": "level", "ues_5g": "level", "reg": "count", "attach": "count", "errors": "count", "ul_bps": "rate"} {
		if kinds[k] != want {
			t.Errorf("trend %s = %q, want %q (all %v)", k, kinds[k], want, kinds)
		}
	}

	// A restarted API reloads the window from the store.
	s2 := New(ag, nil, fakeSites{site})
	s2.scrape = func(context.Context, string) ([]byte, error) { return nil, errors.New("down") }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s2.Record(ctx, st, nil)
	if ov2 := s2.Overview(context.Background()); ov2.SA.RegRequests != 6 || ov2.EPC.AttachRequests != 2 {
		t.Errorf("reloaded 5G = %+v 4G = %+v", ov2.SA, ov2.EPC)
	}
}

func TestOverviewWithoutHistory(t *testing.T) {
	s := New(nil, nil, nil)
	ov := s.Overview(context.Background())
	if ov.SA.RegRequests != -1 || ov.EPC.AttachRequests != -1 || ov.UserPlane.ULBytesPerSec != -1 || ov.CoveredSeconds != 0 {
		t.Errorf("overview = %+v", ov)
	}
}

func TestCountMMEPositions(t *testing.T) {
	now := time.Now()
	ag := &logAgent{}
	_, pos, err := countMME(context.Background(), ag, logPos{}, now)
	if err != nil || pos.cursor != "" || !pos.since.Equal(now) {
		t.Fatalf("no entries: pos = %+v err = %v", pos, err)
	}
	ag.cursor = "c9"
	ag.lines = []string{"[1] Tracking area update request", "unrelated"}
	c, pos, err := countMME(context.Background(), ag, pos, now.Add(time.Minute))
	if err != nil || pos.cursor != "c9" || c["epc_tau_req"] != 1 || c["epc_attach_req"] != 0 {
		t.Fatalf("counts = %v pos = %+v err = %v", c, pos, err)
	}
	if q := ag.queries[1]; !q.Since.Equal(now) || q.After != "" {
		t.Errorf("second query = %+v", q)
	}
	ag.fail = errors.New("agent down")
	if _, p2, err := countMME(context.Background(), ag, pos, now); err == nil || p2 != pos {
		t.Errorf("failure kept pos = %+v, err = %v", p2, err)
	}
}

func TestTrendBuckets(t *testing.T) {
	h := newHistory()
	base := time.Unix(1_800_000_000, 0)
	for i := 0; i < 30; i++ {
		h.add("x", base.Add(time.Duration(i)*time.Minute), 2)
	}
	cut, now := base.Unix(), base.Add(30*time.Minute).Unix()
	if got := h.trend("x", cut, now, 900, false); len(got) != 2 || got[0].V != 30 || got[1].V != 30 {
		t.Errorf("count buckets = %v", got)
	}
	if got := h.trend("x", cut, now, 900, true); len(got) != 2 || got[0].V != 2 {
		t.Errorf("level buckets = %v", got)
	}
}
