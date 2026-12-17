package nfstatus

// The Overview's 24-hour figures. Open5GS exports counters (registration
// requests, PDU session creations, GTP packets and bytes) and gauges (UEs,
// sessions, base stations) on each NF's metrics listener; the MME exports
// no attach counters, so its attaches are counted from its journal. Every
// minute the recorder scrapes them, stores each counter's increase over
// the minute (a counter that went down restarted with its NF and counts
// from zero) and each gauge's value in overview_samples, and keeps the
// last 24 hours in memory. The API reloads the window from the table when
// it starts, so the figures survive a restart. Prometheus, when the
// observability stack runs, has the full history; these figures don't
// depend on it.

import (
	"context"
	"database/sql"
	"log/slog"
	"math"
	"regexp"
	"sort"
	"sync"
	"time"

	"github.com/paulmataruso/easyopen5gs/internal/agentapi"
	"github.com/paulmataruso/easyopen5gs/internal/core"
)

// Sampling.
const (
	// HistoryWindow is how far back the Overview's figures reach.
	HistoryWindow = 24 * time.Hour
	// HistoryStep is the sampling period.
	HistoryStep = time.Minute
)

// OverviewPoint is one sample: Unix seconds and a value.
type OverviewPoint struct {
	T int64   `json:"t"`
	V float64 `json:"v"`
}

// counter is a series that stores the increase of the sum of metrics of
// an NF over each step.
type counter struct {
	series  string
	nf      string
	metrics []string
}

// counters are the Open5GS 2.8 counters the Overview sums over the window
// (src/{amf,smf,upf}/metrics.c).
var counters = []counter{
	{"sa_reg_req", "amf", []string{"fivegs_amffunction_rm_reginitreq"}},
	{"sa_reg_ok", "amf", []string{"fivegs_amffunction_rm_reginitsucc"}},
	{"sa_reg_fail", "amf", []string{"fivegs_amffunction_rm_reginitfail"}},
	{"sa_mob_req", "amf", []string{"fivegs_amffunction_rm_regmobreq"}},
	{"sa_auth_req", "amf", []string{"fivegs_amffunction_amf_authreq"}},
	{"sa_auth_fail", "amf", []string{"fivegs_amffunction_amf_authfail"}},
	{"sa_auth_rej", "amf", []string{"fivegs_amffunction_amf_authreject"}},
	{"sa_paging_req", "amf", []string{"fivegs_amffunction_mm_paging5greq"}},
	{"sa_paging_ok", "amf", []string{"fivegs_amffunction_mm_paging5gsucc"}},
	{"pdu_req", "smf", []string{"fivegs_smffunction_sm_pdusessioncreationreq"}},
	{"pdu_ok", "smf", []string{"fivegs_smffunction_sm_pdusessioncreationsucc"}},
	{"pdu_fail", "smf", []string{"fivegs_smffunction_sm_pdusessioncreationfail"}},
	{"epc_sess_req", "smf", []string{"s5c_rx_createsession"}},
	{"n4_fail", "smf", []string{"fivegs_smffunction_sm_n4sessionestabfail"}},
	{"gtp_parse_fail", "smf", []string{"s5c_rx_parse_failed", "gn_rx_parse_failed"}},
	{"up_ul_pkts", "upf", []string{"fivegs_ep_n3_gtp_indatapktn3upf"}},
	{"up_dl_pkts", "upf", []string{"fivegs_ep_n3_gtp_outdatapktn3upf"}},
	{"up_ul_bytes", "upf", []string{"fivegs_ep_n3_gtp_indatavolumeqosleveln3upf"}},
	{"up_dl_bytes", "upf", []string{"fivegs_ep_n3_gtp_outdatavolumeqosleveln3upf"}},
}

// gauges are sampled as values, for the trends.
var gauges = []struct {
	series string
	read   func(CoreRAN) int
}{
	{"ues_4g", func(r CoreRAN) int { return r.UEs4G }},
	{"ues_5g", func(r CoreRAN) int {
		if r.Registered5G >= 0 {
			return r.Registered5G
		}
		return r.UEs5G
	}},
	{"sessions", func(r CoreRAN) int { return r.Sessions }},
	{"enbs", func(r CoreRAN) int { return r.ENBs }},
	{"gnbs", func(r CoreRAN) int { return r.GNBs }},
}

// MME journal lines (src/mme/emm-sm.c, mme-sm.c, mme-s6a-handler.c) and
// the series each counts into.
var mmeLines = []struct {
	series string
	re     *regexp.Regexp
}{
	{"epc_attach_req", regexp.MustCompile(`\] Attach request`)},
	{"epc_attach_ok", regexp.MustCompile(`\] Attach complete`)},
	{"epc_attach_rej", regexp.MustCompile(`\] Attach reject`)},
	{"epc_auth_fail", regexp.MustCompile(`Authentication failure|Authentication Information failed`)},
	{"epc_tau_req", regexp.MustCompile(`\] Tracking area update request`)},
}

// mmeMatch preselects the lines in the agent (RE2, on the message).
const mmeMatch = `Attach (request|complete|reject)|Authentication failure|Authentication Information failed|Tracking area update request`

// LogReader reads the journal (the agent client).
type LogReader interface {
	Logs(ctx context.Context, q agentapi.LogQuery, fn func(agentapi.LogEntry) error) (*agentapi.LogEnd, error)
}

// history holds the window's samples.
type history struct {
	mu      sync.Mutex
	series  map[string][]OverviewPoint
	since   int64              // first sample time, 0 = none
	raw     map[string]float64 // last raw counter values, by series
	rawT    time.Time          // when raw was read
	prevRaw map[string]float64 // the read before raw (for rates)
	prevT   time.Time
	logPos  logPos // MME journal position
	logsOK  bool   // the last journal read worked
}

func newHistory() *history {
	return &history{series: map[string][]OverviewPoint{}, raw: map[string]float64{}}
}

// add appends a sample and drops those older than the window.
func (h *history) add(series string, t time.Time, v float64) {
	cut := t.Add(-HistoryWindow).Unix()
	l := append(h.series[series], OverviewPoint{T: t.Unix(), V: v})
	i := 0
	for i < len(l) && l[i].T < cut {
		i++
	}
	h.series[series] = l[i:]
	if h.since == 0 || t.Unix() < h.since {
		h.since = t.Unix()
	}
}

// sum adds a series' samples since cut; ok is false when it has none.
func (h *history) sum(series string, cut int64) (float64, bool) {
	var s float64
	ok := false
	for _, p := range h.series[series] {
		if p.T >= cut {
			s += p.V
			ok = true
		}
	}
	return s, ok
}

// increase is a counter's growth from prev to cur; a counter that went
// down was reset (its NF restarted) and counts from zero.
func increase(prev, cur float64) float64 {
	if cur < prev {
		return cur
	}
	return cur - prev
}

// HistoryStore persists the samples (overview_samples).
type HistoryStore interface {
	Save(ctx context.Context, t time.Time, samples map[string]float64) error
	Load(ctx context.Context, since time.Time) (map[string][]OverviewPoint, error)
}

// sqlHistory is the HistoryStore on the management database.
type sqlHistory struct{ db *sql.DB }

// NewSQLHistory stores samples in overview_samples.
func NewSQLHistory(db *sql.DB) HistoryStore { return sqlHistory{db: db} }

func (s sqlHistory) Save(ctx context.Context, t time.Time, samples map[string]float64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for k, v := range samples {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO overview_samples (series, t, v) VALUES (?, ?, ?) ON DUPLICATE KEY UPDATE v = VALUES(v)`,
			k, t.Unix(), v); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM overview_samples WHERE t < ?`, t.Add(-HistoryWindow).Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s sqlHistory) Load(ctx context.Context, since time.Time) (map[string][]OverviewPoint, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT series, t, v FROM overview_samples WHERE t >= ? ORDER BY t`, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]OverviewPoint{}
	for rows.Next() {
		var k string
		var p OverviewPoint
		if err := rows.Scan(&k, &p.T, &p.V); err != nil {
			return nil, err
		}
		out[k] = append(out[k], p)
	}
	return out, rows.Err()
}

// Record samples the figures every minute until ctx ends. store may be
// nil (the samples then live in memory only).
func (s *Service) Record(ctx context.Context, store HistoryStore, log *slog.Logger) {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	h := s.historyOf()
	if as, ok := store.(AckStore); ok && s.ackStore() == nil {
		s.SetAckStore(as)
	}
	if store != nil {
		if got, err := store.Load(ctx, time.Now().Add(-HistoryWindow)); err != nil {
			log.Debug("overview: load samples", "err", err)
		} else {
			h.mu.Lock()
			for k, pts := range got {
				for _, p := range pts {
					h.add(k, time.Unix(p.T, 0), p.V)
				}
			}
			h.mu.Unlock()
		}
	}
	s.sampleOnce(ctx, store, time.Now(), log) // the baseline
	t := time.NewTicker(HistoryStep)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			s.sampleOnce(ctx, store, now, log)
		}
	}
}

// historyOf returns the service's history, creating it.
func (s *Service) historyOf() *history {
	s.hmu.Lock()
	defer s.hmu.Unlock()
	if s.hist == nil {
		s.hist = newHistory()
	}
	return s.hist
}

// sampleOnce reads the metrics and the MME journal and records a sample.
func (s *Service) sampleOnce(ctx context.Context, store HistoryStore, now time.Time, log *slog.Logger) {
	h := s.historyOf()
	sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	st, metrics := s.status(sctx)
	if !st.Deployed {
		return
	}
	samples := map[string]float64{}

	h.mu.Lock()
	first := h.rawT.IsZero()
	raw := map[string]float64{}
	for _, c := range counters {
		m, ok := metrics[c.nf]
		if !ok {
			continue
		}
		var v float64
		found := false
		for _, name := range c.metrics {
			if x, ok := m[name]; ok && !math.IsNaN(x) && !math.IsInf(x, 0) {
				v += x
				found = true
			}
		}
		if !found {
			// Labelled counters appear once something was counted: an
			// NF that answers without them has counted nothing yet.
			v = 0
		}
		raw[c.series] = v
		if prev, ok := h.raw[c.series]; ok && !first {
			samples[c.series] = increase(prev, v)
		}
	}
	h.prevRaw, h.prevT = h.raw, h.rawT
	h.raw, h.rawT = raw, now
	for _, g := range gauges {
		if v := g.read(st.RAN); v >= 0 {
			samples[g.series] = float64(v)
		}
	}
	pos := h.logPos
	h.mu.Unlock()

	// The MME's attaches, from its journal.
	if lr, ok := s.agent.(LogReader); ok && hasNF(st, "mme") {
		counts, next, err := countMME(sctx, lr, pos, now)
		h.mu.Lock()
		h.logsOK = err == nil
		h.logPos = next
		h.mu.Unlock()
		if err != nil {
			log.Debug("overview: mme journal", "err", err)
		} else if !pos.zero() { // the first read only finds the position
			for k, v := range counts {
				samples[k] = v
			}
		}
	}

	h.mu.Lock()
	for k, v := range samples {
		h.add(k, now, v)
	}
	h.mu.Unlock()
	if store != nil && len(samples) > 0 {
		if err := store.Save(ctx, now, samples); err != nil {
			log.Debug("overview: save samples", "err", err)
		}
	}
}

func hasNF(st *CoreStatus, nf string) bool {
	for _, n := range st.NFs {
		if n.NF == nf {
			return true
		}
	}
	return false
}

// logPos is where the next journal read starts: after a cursor, or from
// a time when no entry has been seen yet.
type logPos struct {
	cursor string
	since  time.Time
}

func (p logPos) zero() bool { return p.cursor == "" && p.since.IsZero() }

// countMME counts the MME's attach lines from pos (from a step ago when
// it has none) and returns the counts and the next position.
func countMME(ctx context.Context, lr LogReader, pos logPos, now time.Time) (map[string]float64, logPos, error) {
	q := agentapi.LogQuery{Units: []string{core.Unit("mme")}, MaxPriority: 7, Match: []string{mmeMatch},
		Limit: 20000, ScanLimit: 200000, TimeLimit: 5 * time.Second}
	switch {
	case pos.cursor != "":
		q.After = pos.cursor
	case !pos.since.IsZero():
		q.Since = pos.since
	default:
		q.Since = now.Add(-HistoryStep)
	}
	counts := map[string]float64{}
	for _, l := range mmeLines {
		counts[l.series] = 0
	}
	end, err := lr.Logs(ctx, q, func(e agentapi.LogEntry) error {
		for _, l := range mmeLines {
			if l.re.MatchString(e.Message) {
				counts[l.series]++
				break
			}
		}
		return nil
	})
	if err != nil {
		return nil, pos, err
	}
	if end != nil && end.Error != "" && pos.cursor != "" {
		// The journal no longer has the cursor (rotated): go on from now.
		return counts, logPos{since: now}, nil
	}
	if end != nil && end.Cursor != "" {
		return counts, logPos{cursor: end.Cursor}, nil
	}
	if pos.cursor != "" {
		return counts, pos, nil // nothing new after the cursor
	}
	return counts, logPos{since: now}, nil
}

// trend sums (counts) or averages (levels) a series into buckets of step
// seconds from cut to now.
func (h *history) trend(series string, cut, now int64, step int64, level bool) []OverviewPoint {
	n := (now - cut + step - 1) / step
	if n <= 0 {
		return []OverviewPoint{}
	}
	sums := make([]float64, n)
	cnt := make([]int, n)
	for _, p := range h.series[series] {
		if p.T < cut || p.T > now {
			continue
		}
		i := (p.T - cut) / step
		if i >= n {
			i = n - 1
		}
		sums[i] += p.V
		cnt[i]++
	}
	out := []OverviewPoint{}
	for i := range sums {
		if cnt[i] == 0 {
			continue
		}
		v := sums[i]
		if level {
			v /= float64(cnt[i])
		}
		out = append(out, OverviewPoint{T: cut + int64(i)*step + step, V: math.Round(v*100) / 100})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].T < out[j].T })
	return out
}
