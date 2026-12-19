package speedlog

import (
	"context"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// Resolver finds the UE session that holds a client address now.
type Resolver interface {
	// Resolve returns the UE, or (nil, nil) when no session holds ip. An
	// error means the lookup itself failed; the result is stored with the UE
	// unknown either way.
	Resolve(ctx context.Context, ip netip.Addr) (*UE, error)
}

// Snapshotter reads the user-plane setup in force.
type Snapshotter interface {
	UserPlane(ctx context.Context) UserPlane
}

// Pools lists the UE pools (and the other local networks the speed-test
// server serves) a result may come from.
type Pools func(ctx context.Context) []netip.Prefix

// Limits of the ingest path.
const (
	perIPBurst    = 3
	perIPEvery    = 10 * time.Second // one more result per address every 10 s
	globalPerMin  = 120
	resolveBudget = 6 * time.Second
	retainEvery   = 20 // prune after this many inserts

	whoisBurst        = 6
	whoisEvery        = 5 * time.Second // one more lookup per address every 5 s
	whoisGlobalPerMin = 600
	whoisBudget       = 3 * time.Second
)

// Service ingests and serves results.
type Service struct {
	Store    Store
	Resolver Resolver
	Snap     Snapshotter
	Pools    Pools
	Now      func() time.Time

	mu      sync.Mutex
	buckets map[netip.Addr]*bucket
	window  []time.Time
	inserts int

	whoisBuckets map[netip.Addr]*bucket
	whoisWindow  []time.Time
}

type bucket struct {
	tokens float64
	at     time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// allow applies the per-address and global limits.
func (s *Service) allow(ip netip.Addr) bool {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.buckets == nil {
		s.buckets = map[netip.Addr]*bucket{}
	}
	cut := now.Add(-time.Minute)
	for len(s.window) > 0 && s.window[0].Before(cut) {
		s.window = s.window[1:]
	}
	if len(s.window) >= globalPerMin {
		return false
	}
	b := s.buckets[ip]
	if b == nil {
		if len(s.buckets) > 4096 { // forget the idle ones
			for k, v := range s.buckets {
				if now.Sub(v.at) > time.Hour {
					delete(s.buckets, k)
				}
			}
		}
		b = &bucket{tokens: perIPBurst, at: now}
		s.buckets[ip] = b
	}
	b.tokens = min(perIPBurst, b.tokens+now.Sub(b.at).Seconds()/perIPEvery.Seconds())
	b.at = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	s.window = append(s.window, now)
	return true
}

// Whois answers what the speed-test page may show about its own client
// address (the access and the cell). The address must be in a UE pool, and
// lookups are rate-limited per address and overall; a failed lookup returns
// an error (the page then shows just the address).
func (s *Service) Whois(ctx context.Context, ipText string) (Whois, error) {
	ip, err := netip.ParseAddr(strings.TrimSpace(ipText))
	if err != nil || ip.Zone() != "" {
		return Whois{}, ErrInvalid
	}
	ip = ip.Unmap()
	allowed := false
	if s.Pools != nil {
		for _, p := range s.Pools(ctx) {
			if p.Contains(ip) {
				allowed = true
				break
			}
		}
	}
	if !allowed {
		return Whois{}, ErrNotAllowed
	}
	if !s.allowWhois(ip) {
		return Whois{}, ErrRateLimited
	}
	if s.Resolver == nil {
		return Whois{}, nil
	}
	rc, cancel := context.WithTimeout(ctx, whoisBudget)
	defer cancel()
	ue, err := s.Resolver.Resolve(rc, ip)
	if err != nil {
		return Whois{}, err
	}
	if ue == nil {
		return Whois{}, nil
	}
	rat := validRAT(ue.RAT)
	return Whois{Known: true, RAT: rat, Label: RATLabel(rat), CellID: ue.CellID, RadioName: truncate(clean(ue.RadioName), 128),
		RadioID: ue.RadioID, RadioAddr: truncate(clean(ue.RadioAddr), 64), RadioGTP: truncate(clean(ue.RadioGTP), 64),
		TAC: ue.TAC, PLMN: truncate(clean(ue.PLMN), 8), DNN: truncate(clean(ue.DNN), 64), SST: ue.SST,
		SD: truncate(clean(ue.SD), 8), QoS: ue.QoS, AMBRUL: ue.AMBRUL, AMBRDL: ue.AMBRDL, Connected: ue.Connected}, nil
}

// allowWhois applies the lookup limits: a burst per address that refills
// quickly (a test asks twice), and a global ceiling.
func (s *Service) allowWhois(ip netip.Addr) bool {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.whoisBuckets == nil {
		s.whoisBuckets = map[netip.Addr]*bucket{}
	}
	cut := now.Add(-time.Minute)
	for len(s.whoisWindow) > 0 && s.whoisWindow[0].Before(cut) {
		s.whoisWindow = s.whoisWindow[1:]
	}
	if len(s.whoisWindow) >= whoisGlobalPerMin {
		return false
	}
	b := s.whoisBuckets[ip]
	if b == nil {
		if len(s.whoisBuckets) > 4096 {
			for k, v := range s.whoisBuckets {
				if now.Sub(v.at) > time.Hour {
					delete(s.whoisBuckets, k)
				}
			}
		}
		b = &bucket{tokens: whoisBurst, at: now}
		s.whoisBuckets[ip] = b
	}
	b.tokens = min(whoisBurst, b.tokens+now.Sub(b.at).Seconds()/whoisEvery.Seconds())
	b.at = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	s.whoisWindow = append(s.whoisWindow, now)
	return true
}

// Ingest validates, correlates and stores one finished test.
func (s *Service) Ingest(ctx context.Context, rep Report) (*Result, error) {
	ip, err := netip.ParseAddr(strings.TrimSpace(rep.ClientIP))
	if err != nil || ip.Zone() != "" {
		return nil, ErrInvalid
	}
	ip = ip.Unmap()
	// Only the UE pools (and the networks the server serves) may report.
	allowed := false
	if s.Pools != nil {
		for _, p := range s.Pools(ctx) {
			if p.Contains(ip) {
				allowed = true
				break
			}
		}
	}
	if !allowed {
		return nil, ErrNotAllowed
	}
	if !s.allow(ip) {
		return nil, ErrRateLimited
	}
	if len(rep.Log) > 64<<10 || len(rep.Down) > 32 || len(rep.Up) > 32 || len(rep.Ping) > 32 || len(rep.Jitter) > 32 {
		return nil, ErrInvalid
	}
	r := Result{Time: s.now().UTC().Truncate(time.Millisecond), ClientIP: ip.String(),
		ServerAddr: truncate(clean(rep.ServerAddr), 64), UserAgent: truncate(clean(rep.UserAgent), 512)}
	if r.DownMbps, err = parseMetric(rep.Down, maxMbps); err != nil {
		return nil, err
	}
	if r.UpMbps, err = parseMetric(rep.Up, maxMbps); err != nil {
		return nil, err
	}
	if r.PingMs, err = parseMetric(rep.Ping, maxMillis); err != nil {
		return nil, err
	}
	if r.JitterMs, err = parseMetric(rep.Jitter, maxMillis); err != nil {
		return nil, err
	}
	if r.DownMbps == nil && r.UpMbps == nil && r.PingMs == nil {
		return nil, ErrInvalid
	}
	var aborted bool
	r.DownPhase, r.UpPhase, r.PingPhase, aborted = phases(rep.Log)
	if aborted {
		return nil, ErrAborted
	}
	// The server's own timing of the requests wins over the page's log.
	for _, c := range []struct{ server, page **int }{{&rep.DownPhaseMs, &r.DownPhase}, {&rep.UpPhaseMs, &r.UpPhase}, {&rep.PingPhaseMs, &r.PingPhase}} {
		if v := *c.server; v != nil && *v >= 0 && *v <= maxMillis {
			n := *v
			*c.page = &n
		}
	}
	for _, p := range []*int{r.DownPhase, r.UpPhase, r.PingPhase} {
		if p != nil {
			r.DurationMs += *p
		}
	}
	r.RawLog = truncate(strings.TrimSpace(strings.ReplaceAll(rep.Log, "\x00", "")), maxLog)

	// The UE that holds the address now: the address may belong to another
	// UE later, so it is copied into the record.
	r.RATStart = validRAT(rep.RATStart)
	r.UE = UE{MSISDN: []string{}}
	if s.Resolver != nil {
		rc, cancel := context.WithTimeout(ctx, resolveBudget)
		ue, err := s.Resolver.Resolve(rc, ip)
		cancel()
		if err == nil && ue != nil {
			r.UE = *ue
			r.UE.Known = true
			if r.UE.MSISDN == nil {
				r.UE.MSISDN = []string{}
			}
		}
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
	r.RawLog = ""
	s.mu.Lock()
	s.inserts++
	due := s.inserts%retainEvery == 0
	s.mu.Unlock()
	if due {
		_, _ = s.Retain(ctx)
	}
	return &r, nil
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
