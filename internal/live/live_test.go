package live

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu      sync.Mutex
	waiters []chan time.Time
	waits   []time.Duration
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	c.waiters = append(c.waiters, ch)
	c.waits = append(c.waits, d)
	return ch
}

// tick releases every waiting poller once.
func (c *fakeClock) tick() {
	c.mu.Lock()
	w := c.waiters
	c.waiters = nil
	c.mu.Unlock()
	for _, ch := range w {
		ch <- time.Now()
	}
}

func (c *fakeClock) allWaits() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration(nil), c.waits...)
}

func (h *fakeHub) first() ev {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.evs[0]
}

func (c *fakeClock) waiting() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.waiters)
}

type ev struct {
	topic, typ string
	data       any
}

type fakeHub struct {
	mu  sync.Mutex
	evs []ev
}

func (h *fakeHub) Publish(topic, typ string, data any) {
	h.mu.Lock()
	h.evs = append(h.evs, ev{topic, typ, data})
	h.mu.Unlock()
}

func (h *fakeHub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.evs)
}

func eventually(t *testing.T, f func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if f() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not reached")
}

func TestPollerPublishesOnlyOnChange(t *testing.T) {
	hub, clk := &fakeHub{}, &fakeClock{}
	m := New(hub, clk)
	var mu sync.Mutex
	val, calls := 1, 0
	m.Register("status:x", 0, func(context.Context) (any, error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		return map[string]int{"v": val}, nil
	})
	stop := m.Open("status:x")
	defer stop()
	eventually(t, func() bool { return hub.count() == 1 && clk.waiting() == 1 })
	clk.tick() // same value: nothing published
	eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return calls == 2 && clk.waiting() == 1 })
	if hub.count() != 1 {
		t.Fatalf("unchanged value published: %d events", hub.count())
	}
	mu.Lock()
	val = 2
	mu.Unlock()
	clk.tick()
	eventually(t, func() bool { return hub.count() == 2 })
	if d, ok := m.Current("status:x"); !ok || string(d.(json.RawMessage)) != `{"v":2}` {
		t.Fatalf("current %v %v", d, ok)
	}
	if clk.allWaits()[0] != DefaultPeriod {
		t.Fatalf("default period %v", clk.waits[0])
	}
}

func TestOnePollerPerTopicAndStopsWithoutSubscribers(t *testing.T) {
	hub, clk := &fakeHub{}, &fakeClock{}
	m := New(hub, clk)
	var mu sync.Mutex
	calls := 0
	m.Register("status:x", time.Second, func(context.Context) (any, error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		return calls, nil
	})
	s1 := m.Open("status:x")
	s2 := m.Open("status:x")
	s3 := m.Open("status:x")
	eventually(t, func() bool { return clk.waiting() == 1 })
	if m.Subscribers("status:x") != 3 {
		t.Fatal("subscribers")
	}
	clk.tick()
	eventually(t, func() bool { return clk.waiting() == 1 })
	mu.Lock()
	if calls != 2 {
		t.Fatalf("three subscribers, one poller expected 2 calls, got %d", calls)
	}
	mu.Unlock()
	s1()
	s2()
	s2() // idempotent
	if m.Subscribers("status:x") != 1 {
		t.Fatal("refcount")
	}
	s3()
	clk.tick()
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if calls != 2 || clk.waiting() != 0 {
		t.Fatalf("poller kept running: calls=%d waiting=%d", calls, clk.waiting())
	}
	if _, ok := m.Current("status:x"); ok {
		t.Fatal("value kept with no subscribers")
	}
}

func TestChangedPublishesAtOnce(t *testing.T) {
	hub, clk := &fakeHub{}, &fakeClock{}
	m := New(hub, clk)
	var mu sync.Mutex
	val := "a"
	m.Register("status:x", time.Hour, func(context.Context) (any, error) {
		mu.Lock()
		defer mu.Unlock()
		return val, nil
	})
	m.Changed("status:x") // nobody subscribed: no producer run, no event
	if hub.count() != 0 {
		t.Fatal("published with no subscribers")
	}
	stop := m.Open("status:x")
	defer stop()
	eventually(t, func() bool { return hub.count() == 1 })
	mu.Lock()
	val = "b"
	mu.Unlock()
	m.Changed("status:x")
	if hub.count() != 2 {
		t.Fatalf("Changed did not publish synchronously: %d", hub.count())
	}
	m.Changed("status:x") // unchanged
	if hub.count() != 2 {
		t.Fatal("unchanged Changed published")
	}
	m.Changed("status:nope") // unknown: no panic
}

func TestErrorOnceAndBackoff(t *testing.T) {
	hub, clk := &fakeHub{}, &fakeClock{}
	m := New(hub, clk)
	m.Register("status:x", time.Second, func(context.Context) (any, error) { return nil, errors.New("boom") })
	stop := m.Open("status:x")
	defer stop()
	for i := 0; i < 6; i++ {
		eventually(t, func() bool { return clk.waiting() == 1 })
		clk.tick()
		time.Sleep(10 * time.Millisecond)
	}
	if hub.count() != 1 || hub.first().typ != "error" {
		t.Fatalf("error published %d times", hub.count())
	}
	waits := clk.allWaits()
	for _, w := range waits {
		if w > MaxBackoff {
			t.Fatalf("backoff %v above cap", w)
		}
	}
	if waits[len(waits)-1] != MaxBackoff {
		t.Fatalf("backoff did not reach cap: %v", waits)
	}
}
