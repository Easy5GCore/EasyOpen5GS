package speedtest

import (
	"net/http"
	"sync"
	"time"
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

// record notes one request of a phase that started at start and ends now.
func (t *timings) record(ip string, p phase, start time.Time) {
	end := t.clock()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = map[string]*clientTiming{}
	}
	c := t.m[ip]
	if c == nil {
		if len(t.m) >= timingMax {
			for k, v := range t.m { // drop expired entries; the map stays bounded
				if end.Sub(v.seen) > timingTTL {
					delete(t.m, k)
				}
			}
			if len(t.m) >= timingMax {
				return
			}
		}
		c = &clientTiming{}
		t.m[ip] = c
	}
	c.seen = end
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
func (t *timings) take(ip string) (down, up, ping *int) {
	t.mu.Lock()
	c := t.m[ip]
	delete(t.m, ip)
	t.mu.Unlock()
	if c == nil || t.clock().Sub(c.seen) > timingTTL {
		return
	}
	ms := func(w window) *int {
		if w.first.IsZero() {
			return nil
		}
		n := int(w.last.Sub(w.first) / time.Millisecond)
		return &n
	}
	return ms(c.w[phaseDown]), ms(c.w[phaseUp]), ms(c.w[phasePing])
}

// requestPhase says which phase a request of the "empty" endpoint belongs to:
// the page uploads with POST and pings with GET.
func requestPhase(r *http.Request) phase {
	if r.Method == http.MethodPost || r.ContentLength > 0 {
		return phaseUp
	}
	return phasePing
}
