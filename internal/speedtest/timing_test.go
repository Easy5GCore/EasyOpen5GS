package speedtest

import (
	"testing"
	"time"
)

func TestTimingsSpanOfRequests(t *testing.T) {
	now := time.Unix(1_766_000_000, 0)
	tm := &timings{now: func() time.Time { return now }}
	ip := "192.0.2.5"
	tm.restart(ip)
	at := func(sec float64) time.Time {
		return time.Unix(1_766_000_000, 0).Add(time.Duration(sec * float64(time.Second)))
	}
	// Two overlapping download streams, an upload, no ping.
	now = at(15)
	tm.record(ip, phaseDown, at(0))
	now = at(15.5)
	tm.record(ip, phaseDown, at(0.3))
	now = at(31)
	tm.record(ip, phaseUp, at(16))
	d, u, p, _ := tm.take(ip)
	if d == nil || *d != 15500 || u == nil || *u != 15000 || p != nil {
		t.Errorf("%v %v %v", d, u, p)
	}
	// Taken once: a second report finds nothing.
	if d, u, p, _ = tm.take(ip); d != nil || u != nil || p != nil {
		t.Errorf("%v %v %v", d, u, p)
	}
	// A stale entry is not used.
	now = at(40)
	tm.record(ip, phasePing, at(39))
	now = at(40).Add(2 * timingTTL)
	if d, u, p, _ = tm.take(ip); d != nil || u != nil || p != nil {
		t.Errorf("stale %v %v %v", d, u, p)
	}
}
