package speedtest

import (
	"net/http"
	"sync"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/speedlog"
)

// The phases of a test as the server sees them. The page's own timing log is
// a claim of the client (and a page that does not send it leaves the phases
// empty); the requests are not: the download phase is the span of the
// download requests, the upload phase of the upload posts and the ping phase
// of the ping requests, per client address, from the first request's start to
// the last one's end.

type phase int

const (
	phaseDown phase = iota
	phaseUp
	phasePing
	numPhases
)

const (
	timingTTL = 10 * time.Minute // a client's windows are dropped after this long unused
	timingMax = 4096             // clients tracked at once
)

type window struct{ first, last time.Time }

type clientTiming struct {
	w    [numPhases]window
	seen time.Time
	who  *speedlog.Whois // the client's access when its test began (nil: not looked up)
}

// timings holds the request windows per client address.
type timings struct {
	mu  sync.Mutex
	now func() time.Time
	m   map[string]*clientTiming
}

func (t *timings) clock() time.Time {
	if t.now != nil {
		return t.now()
	}
	return time.Now()
}

// restart forgets the client's windows (a new test begins).
func (t *timings) restart(ip string) {
	t.mu.Lock()
	delete(t.m, ip)
	t.mu.Unlock()
}

// entry returns the client's record, creating it (nil: the table is full).
// The caller holds t.mu.
func (t *timings) entry(ip string, now time.Time) *clientTiming {
	if t.m == nil {
		t.m = map[string]*clientTiming{}
	}
	c := t.m[ip]
	if c == nil {
		if len(t.m) >= timingMax {
			for k, v := range t.m { // drop expired entries; the map stays bounded
				if now.Sub(v.seen) > timingTTL {
					delete(t.m, k)
				}
			}
			if len(t.m) >= timingMax {
				return nil
			}
		}
		c = &clientTiming{}
		t.m[ip] = c
	}
	c.seen = now
	return c
}

// setStart keeps what the lookup at the test's start said about the client.
func (t *timings) setStart(ip string, w speedlog.Whois) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if c := t.entry(ip, t.clock()); c != nil {
		c.who = &w
	}
}

// start returns what was looked up at the client's test start (nil: nothing).
func (t *timings) start(ip string) *speedlog.Whois {
	t.mu.Lock()
	defer t.mu.Unlock()
	if c := t.m[ip]; c != nil && c.who != nil && t.clock().Sub(c.seen) <= timingTTL {
		w := *c.who
		return &w
	}
	return nil
}

// record notes one request of a phase that started at start and ends now.
func (t *timings) record(ip string, p phase, start time.Time) {
	end := t.clock()
	t.mu.Lock()
	defer t.mu.Unlock()
	c := t.entry(ip, end)
	if c == nil {
		return
	}
	w := &c.w[p]
	if w.first.IsZero() || start.Before(w.first) {
		w.first = start
	}
	if end.After(w.last) {
		w.last = end
	}
}

// take returns and forgets the client's phase durations in milliseconds
// (nil: the phase was not seen).
func (t *timings) take(ip string) (down, up, ping *int, startRAT string) {
	t.mu.Lock()
	c := t.m[ip]
	delete(t.m, ip)
	t.mu.Unlock()
	if c == nil || t.clock().Sub(c.seen) > timingTTL {
		return
	}
	if c.who != nil {
		startRAT = c.who.RAT
	}
	ms := func(w window) *int {
		if w.first.IsZero() {
			return nil
		}
		n := int(w.last.Sub(w.first) / time.Millisecond)
		return &n
	}
	return ms(c.w[phaseDown]), ms(c.w[phaseUp]), ms(c.w[phasePing]), startRAT
}

// requestPhase says which phase a request of the "empty" endpoint belongs to:
// the page uploads with POST and pings with GET.
func requestPhase(r *http.Request) phase {
	if r.Method == http.MethodPost || r.ContentLength > 0 {
		return phaseUp
	}
	return phasePing
}
