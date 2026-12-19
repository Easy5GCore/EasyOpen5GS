package iperflog

import (
	"context"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/speedlog"
)

// Limits of the live view.
const (
	liveHistory   = 300
	liveStale     = 15 * time.Second // a running test not reported for this long is gone
	instanceStale = 45 * time.Second // an instance not reported for this long is unknown
	retainEvery   = 20               // prune after this many inserts
	resolveBudget = 6 * time.Second
)

// Live is the live view: the tests running now and the server instances.
type Live struct {
	Running   []Running       `json:"running" doc:"Tests running now, newest first"`
	Instances []InstanceState `json:"instances" doc:"Every server instance the iperf3 service reported lately: its address and port, and whether it is waiting for a test or serving one. Empty while the service is off or not reporting"`
	Now       time.Time       `json:"now"`
}

type seenInstance struct {
	st   InstanceState
	seen time.Time
}

// Tracker holds the live state the supervisor reports: it lives in the API's
// memory only (a test in progress is not stored until it ends).
type Tracker struct {
	mu        sync.Mutex
	running   map[string]*Running
	instances map[string]seenInstance
	updates   map[string]int
}

func key(addr string, port int) string { return addr + ":" + strconv.Itoa(port) }

// RunKey is the live key of a core-initiated test (the server instances' keys
// are "address:port").
func RunKey(id string) string { return "run:" + id }

func liveKey(r Running) string {
	if r.RunID != "" {
		return RunKey(r.RunID)
	}
	return key(r.ServerAddr, r.ServerPort)
}

// Apply folds a live message in; resolve is called (without the lock) to
// find the UE of a client address when a test starts or while it is unknown.
func (t *Tracker) Apply(ctx context.Context, r Running, now time.Time, resolve func(context.Context, netip.Addr) *speedlog.UE) {
	k := liveKey(r)
	t.mu.Lock()
	if t.running == nil {
		t.running, t.updates = map[string]*Running{}, map[string]int{}
	}
	cur := t.running[k]
	fresh := cur == nil || cur.ClientPort != r.ClientPort || !cur.StartedAt.Equal(r.StartedAt) || cur.ClientIP != r.ClientIP
	if fresh {
		c := r
		c.History = []Interval{}
		c.Last = nil
		cur = &c
		t.running[k] = cur
		t.updates[k] = 0
	}
	if r.Last != nil {
		cur.Last = r.Last
		cur.History = append(cur.History, *r.Last)
		if len(cur.History) > liveHistory {
			cur.History = cur.History[len(cur.History)-liveHistory:]
		}
	}
	cur.ElapsedS = r.ElapsedS
	cur.Updated = now
	t.updates[k]++
	need := resolve != nil && !cur.UE.Known && (fresh || t.updates[k]%5 == 0)
	ip := cur.ClientIP
	t.mu.Unlock()
	if !need {
		return
	}
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return
	}
	rc, cancel := context.WithTimeout(ctx, resolveBudget)
	ue := resolve(rc, a.Unmap())
	cancel()
	if ue == nil {
		return
	}
	t.mu.Lock()
	if c := t.running[k]; c != nil && c.ClientIP == ip {
		c.UE = *ue
		if c.RATStart == "" {
			c.RATStart = ue.RAT
		}
	}
	t.mu.Unlock()
}

// StartRAT is the access the running test's UE had when it was first found
// ("" when unknown).
func (t *Tracker) StartRAT(addr string, port int, clientIP string) string {
	return t.startRAT(key(addr, port), clientIP)
}

func (t *Tracker) startRAT(k, clientIP string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if c := t.running[k]; c != nil && c.ClientIP == clientIP {
		return c.RATStart
	}
	return ""
}

// Finish drops a test from the running list.
func (t *Tracker) Finish(addr string, port int) { t.finish(key(addr, port)) }

func (t *Tracker) finish(k string) {
	t.mu.Lock()
	delete(t.running, k)
	t.mu.Unlock()
}

// SetInstance records an instance's state.
func (t *Tracker) SetInstance(st InstanceState, now time.Time) {
	t.mu.Lock()
	if t.instances == nil {
		t.instances = map[string]seenInstance{}
	}
	t.instances[key(st.ServerAddr, st.ServerPort)] = seenInstance{st: st, seen: now}
	if st.State == "stopped" {
		delete(t.instances, key(st.ServerAddr, st.ServerPort))
		delete(t.running, key(st.ServerAddr, st.ServerPort))
	}
	t.mu.Unlock()
}

// Snapshot is the live view at now.
func (t *Tracker) Snapshot(now time.Time) Live {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := Live{Running: []Running{}, Instances: []InstanceState{}, Now: now}
	for k, r := range t.running {
		if now.Sub(r.Updated) > liveStale {
			delete(t.running, k)
			continue
		}
		c := *r
		c.History = append([]Interval{}, r.History...)
		if c.UE.MSISDN == nil {
			c.UE.MSISDN = []string{}
		}
		out.Running = append(out.Running, c)
	}
	sort.Slice(out.Running, func(i, j int) bool {
		if !out.Running[i].StartedAt.Equal(out.Running[j].StartedAt) {
			return out.Running[i].StartedAt.After(out.Running[j].StartedAt)
		}
		return out.Running[i].ServerPort < out.Running[j].ServerPort
	})
	for k, s := range t.instances {
		if now.Sub(s.seen) > instanceStale {
			delete(t.instances, k)
			continue
		}
		out.Instances = append(out.Instances, s.st)
	}
	sort.Slice(out.Instances, func(i, j int) bool {
		a, b := out.Instances[i], out.Instances[j]
		if a.ServerAddr != b.ServerAddr {
			return a.ServerAddr < b.ServerAddr
		}
		return a.ServerPort < b.ServerPort
	})
	return out
}

// Service ingests and serves results.
type Service struct {
	Store    Store
	Resolver speedlog.Resolver
	Snap     speedlog.Snapshotter
	Pools    speedlog.Pools
	Now      func() time.Time
	// Live is the live state (a zero Tracker works).
	Live Tracker

	mu      sync.Mutex
	inserts int
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func clean(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\n' {
			return -1
		}
		return r
	}, s)
	if len(s) > n {
		s = s[:n]
	}
	return s
}

// inPools reports whether ip is in a UE pool.
func (s *Service) inPools(ctx context.Context, ip netip.Addr) bool {
	if s.Pools == nil {
		return false
	}
	for _, p := range s.Pools(ctx) {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

func (s *Service) resolve(ctx context.Context, ip netip.Addr) *speedlog.UE {
	if s.Resolver == nil {
		return nil
	}
	ue, err := s.Resolver.Resolve(ctx, ip)
	if err != nil || ue == nil {
		return nil
	}
	c := *ue
	c.Known = true
	if c.MSISDN == nil {
		c.MSISDN = []string{}
	}
	return &c
}

// Handle applies one message of the supervisor. For an end message it
// returns the stored result's ID.
func (s *Service) Handle(ctx context.Context, m Message) (uint64, error) {
	switch m.Kind {
	case "live":
		r := m.Running
		if r == nil || r.ClientIP == "" || r.ServerAddr == "" {
			return 0, ErrInvalid
		}
		ip, err := netip.ParseAddr(r.ClientIP)
		if err != nil || !s.inPools(ctx, ip.Unmap()) {
			return 0, ErrNotAllowed
		}
		c := *r
		c.ClientIP = ip.Unmap().String()
		c.UE = speedlog.UE{MSISDN: []string{}}
		s.Live.Apply(ctx, c, s.now().UTC(), s.resolve)
		return 0, nil
	case "instance":
		in := m.Instance
		if in == nil || in.ServerAddr == "" || in.ServerPort <= 0 || in.ServerPort > 65535 {
			return 0, ErrInvalid
		}
		switch in.State {
		case "listening", "busy", "waiting", "stopped":
		default:
			return 0, ErrInvalid
		}
		c := *in
		c.Message = clean(c.Message, 200)
		s.Live.SetInstance(c, s.now().UTC())
		return 0, nil
	case "end":
		if m.Report == nil {
			return 0, ErrInvalid
		}
		res, err := s.Ingest(ctx, *m.Report)
		if err != nil {
			return 0, err
		}
		return res.ID, nil
	}
	return 0, ErrInvalid
}

// Ingest validates, correlates and stores one finished test.
func (s *Service) Ingest(ctx context.Context, rep Report) (*Result, error) {
	rep.InitiatedBy, rep.StartedBy = InitiatedPhone, ""
	return s.ingest(ctx, rep, key(rep.ServerAddr, rep.ServerPort))
}

// IngestRun stores a finished core-initiated test (Run test); runID is the
// run's live key's ID. The report's UE is looked up as for a phone's test.
func (s *Service) IngestRun(ctx context.Context, runID string, rep Report) (*Result, error) {
	rep.InitiatedBy = InitiatedCore
	rep.StartedBy = clean(rep.StartedBy, 64)
	return s.ingest(ctx, rep, RunKey(runID))
}

// ApplyLive folds the live state of a core-initiated test into the live view
// (the UE is looked up as for a phone's test; the address must be in a pool).
func (s *Service) ApplyLive(ctx context.Context, r Running) error {
	ip, err := netip.ParseAddr(r.ClientIP)
	if err != nil || !s.inPools(ctx, ip.Unmap()) {
		return ErrNotAllowed
	}
	r.ClientIP = ip.Unmap().String()
	r.UE = speedlog.UE{MSISDN: []string{}}
	s.Live.Apply(ctx, r, s.now().UTC(), s.resolve)
	return nil
}

// DropLive removes a core-initiated test from the live view.
func (s *Service) DropLive(runID string) { s.Live.finish(RunKey(runID)) }

// Resolve finds the UE that holds ip now (nil: none).
func (s *Service) Resolve(ctx context.Context, ip netip.Addr) *speedlog.UE {
	return s.resolveBudgeted(ctx, ip.Unmap())
}

// InPools reports whether ip is inside a UE pool of the plan in force.
func (s *Service) InPools(ctx context.Context, ip netip.Addr) bool { return s.inPools(ctx, ip.Unmap()) }

func (s *Service) ingest(ctx context.Context, rep Report, liveK string) (*Result, error) {
	ip, err := netip.ParseAddr(strings.TrimSpace(rep.ClientIP))
	if err != nil || ip.Zone() != "" {
		return nil, ErrInvalid
	}
	ip = ip.Unmap()
	if !s.inPools(ctx, ip) {
		return nil, ErrNotAllowed
	}
	t := rep.Test
	switch {
	case t.Protocol != "tcp" && t.Protocol != "udp":
		return nil, ErrInvalid
	case t.Direction != DirUpload && t.Direction != DirDownload && t.Direction != DirBidir:
		return nil, ErrInvalid
	case t.Status != StatusOK && t.Status != StatusAborted && t.Status != StatusFailed:
		return nil, ErrInvalid
	case len(t.Intervals) > MaxIntervals, len(rep.Raw) > MaxRaw, t.ServerPort < 0 || t.ServerPort > 65535, t.ClientPort < 0 || t.ClientPort > 65535:
		return nil, ErrInvalid
	}
	now := s.now().UTC()
	if t.Time.IsZero() || t.Time.After(now.Add(time.Hour)) {
		t.Time = now
	}
	t.Time = t.Time.UTC().Truncate(time.Millisecond)
	t.ClientIP = ip.String()
	t.ServerAddr = clean(t.ServerAddr, 64)
	t.Reason, t.Congestion, t.IPerfVersion = clean(t.Reason, 255), clean(t.Congestion, 32), clean(t.IPerfVersion, 64)
	if t.Intervals == nil {
		t.Intervals = []Interval{}
	}
	r := Result{Test: t, Raw: strings.ReplaceAll(rep.Raw, "\x00", "")}
	r.UE = speedlog.UE{MSISDN: []string{}}
	// The UE that holds the address now (it may belong to another UE later,
	// so it is copied into the record).
	if ue := s.resolveBudgeted(ctx, ip); ue != nil {
		r.UE = *ue
	}
	r.RATEnd = r.UE.RAT
	r.RATStart = s.Live.startRAT(liveK, t.ClientIP)
	if r.RATStart == "" {
		r.RATStart = r.RATEnd
	}
	if r.RATEnd == "" {
		r.RATEnd = r.RATStart
	}
	if s.Snap != nil {
		r.UserPlane = s.Snap.UserPlane(ctx)
	}
	r.UserPlane.MakeKey()

	id, err := s.Store.Insert(ctx, r)
	if err != nil {
		return nil, err
	}
	r.ID = id
	r.Raw = ""
	s.Live.finish(liveK)
	s.mu.Lock()
	s.inserts++
	due := s.inserts%retainEvery == 0
	s.mu.Unlock()
	if due {
		_, _ = s.Retain(ctx)
	}
	return &r, nil
}

func (s *Service) resolveBudgeted(ctx context.Context, ip netip.Addr) *speedlog.UE {
	rc, cancel := context.WithTimeout(ctx, resolveBudget)
	defer cancel()
	return s.resolve(rc, ip)
}

// Retain deletes the results beyond the retention limits and returns how
// many went.
func (s *Service) Retain(ctx context.Context) (int, error) {
	set, err := s.Store.Settings(ctx)
	if err != nil {
		return 0, err
	}
	var cutoff time.Time
	if set.MaxAgeDays > 0 {
		cutoff = s.now().UTC().AddDate(0, 0, -set.MaxAgeDays)
	}
	return s.Store.Prune(ctx, cutoff, set.MaxResults)
}

// RunRetention applies the retention limits every hour until ctx ends.
func (s *Service) RunRetention(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		_, _ = s.Retain(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
