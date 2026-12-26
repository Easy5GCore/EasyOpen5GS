// Package live keeps status topics fresh on the WebSocket hub.
//
// A topic is named "status:<name>" and has one producer (the same function
// a REST handler uses) and a period. Each topic gets one shared poller that
// runs only while at least one WebSocket client is subscribed, so the cost
// does not grow with the number of browsers. The poller publishes
// {topic, type:"update", data} only when the JSON changed; a new subscriber
// gets the current value at once. Event sources (the HA role watcher, the
// jobs runner, deploy, service restarts) call Changed(topic) to make the
// producer run now, so event-driven status shows in about a second.
//
// The package is the same shape in EasyOpen5GS, EasyIMS and EasyDNS.
package live

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"sync"
	"time"
)

// DefaultPeriod is the poll period of a topic registered with period 0.
const DefaultPeriod = 2 * time.Second

// MaxBackoff caps the wait after a failing producer.
const MaxBackoff = 10 * time.Second

// Producer returns a topic's current value (anything json.Marshal accepts).
type Producer func(ctx context.Context) (any, error)

// Publisher sends one event to the subscribers of a topic. typ is "update"
// (data is the value) or "error" (data is {"message": ...}).
type Publisher interface {
	Publish(topic, typ string, data any)
}

// Clock is the time source (a fake in tests).
type Clock interface {
	After(d time.Duration) <-chan time.Time
}

type realClock struct{}

func (realClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

type topic struct {
	name   string
	period time.Duration
	prod   Producer

	run    sync.Mutex // serialises runs of the producer
	mu     sync.Mutex // guards the fields below
	subs   int
	cancel context.CancelFunc
	last   [32]byte
	data   json.RawMessage
	have   bool
	errMsg string
}

// Manager owns the topics and their pollers.
type Manager struct {
	pub   Publisher
	clock Clock

	mu     sync.Mutex
	topics map[string]*topic
}

// New returns a manager that publishes on pub. A nil clock is real time.
func New(pub Publisher, clock Clock) *Manager {
	if clock == nil {
		clock = realClock{}
	}
	return &Manager{pub: pub, clock: clock, topics: map[string]*topic{}}
}

// Register adds a topic. A period of 0 means DefaultPeriod.
func (m *Manager) Register(name string, period time.Duration, produce Producer) {
	if period <= 0 {
		period = DefaultPeriod
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.topics[name] = &topic{name: name, period: period, prod: produce}
}

// Handles reports whether name is a registered topic.
func (m *Manager) Handles(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.topics[name]
	return ok
}

// Topics lists the registered topic names.
func (m *Manager) Topics() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.topics))
	for n := range m.topics {
		out = append(out, n)
	}
	return out
}

// Open adds a subscriber to a topic and returns the function that removes
// it. The first subscriber starts the poller; the last one stops it.
func (m *Manager) Open(name string) (stop func()) {
	m.mu.Lock()
	t := m.topics[name]
	m.mu.Unlock()
	if t == nil {
		return func() {}
	}
	t.mu.Lock()
	t.subs++
	if t.subs == 1 {
		ctx, cancel := context.WithCancel(context.Background())
		t.cancel = cancel
		t.have, t.errMsg = false, ""
		go m.poll(ctx, t)
	}
	t.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.subs--
			if t.subs <= 0 {
				t.subs = 0
				if t.cancel != nil {
					t.cancel()
					t.cancel = nil
				}
				t.have = false
			}
		})
	}
}

// Current returns the topic's last published value, if any.
func (m *Manager) Current(name string) (any, bool) {
	m.mu.Lock()
	t := m.topics[name]
	m.mu.Unlock()
	if t == nil {
		return nil, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.have {
		return nil, false
	}
	return t.data, true
}

// Subscribers returns how many subscribers a topic has (tests, diagnostics).
func (m *Manager) Subscribers(name string) int {
	m.mu.Lock()
	t := m.topics[name]
	m.mu.Unlock()
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.subs
}

// Changed runs the topic's producer now and publishes the value if it
// changed. With nobody subscribed it does nothing (the next subscriber's
// poller reads fresh).
func (m *Manager) Changed(name string) {
	m.mu.Lock()
	t := m.topics[name]
	m.mu.Unlock()
	if t == nil {
		return
	}
	t.mu.Lock()
	active := t.subs > 0 && t.cancel != nil
	t.mu.Unlock()
	if !active {
		return
	}
	m.run(context.Background(), t)
}

// run calls the producer once and publishes the result when it differs
// from the last one. It reports whether the producer failed.
func (m *Manager) run(ctx context.Context, t *topic) (failed bool) {
	t.run.Lock()
	defer t.run.Unlock()
	t.mu.Lock()
	n := t.subs
	t.mu.Unlock()
	if n == 0 {
		return false
	}
	v, err := t.prod(ctx)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.subs == 0 {
		return false
	}
	if err != nil {
		if err.Error() != t.errMsg {
			t.errMsg = err.Error()
			m.pub.Publish(t.name, "error", map[string]string{"message": err.Error()})
		}
		return true
	}
	t.errMsg = ""
	b, err := json.Marshal(v)
	if err != nil {
		return true
	}
	sum := sha256.Sum256(b)
	if t.have && sum == t.last && bytes.Equal(t.data, b) {
		return false
	}
	t.last, t.data, t.have = sum, b, true
	m.pub.Publish(t.name, "update", json.RawMessage(b))
	return false
}

func (m *Manager) poll(ctx context.Context, t *topic) {
	fails := 0
	for {
		failed := m.run(ctx, t)
		wait := t.period
		if failed {
			fails++
			for i := 0; i < fails && wait < MaxBackoff; i++ {
				wait *= 2
			}
			if wait > MaxBackoff {
				wait = MaxBackoff
			}
		} else {
			fails = 0
		}
		select {
		case <-ctx.Done():
			return
		case <-m.clock.After(wait):
		}
	}
}

var (
	defMu sync.RWMutex
	def   *Manager
)

// SetDefault installs the manager that the package-level Changed uses.
func SetDefault(m *Manager) {
	defMu.Lock()
	def = m
	defMu.Unlock()
}

// Changed tells the default manager that a topic's source changed. It is
// safe to call before SetDefault and from any goroutine; it never blocks the
// caller on the producer.
func Changed(topic string) {
	defMu.RLock()
	m := def
	defMu.RUnlock()
	if m != nil {
		go m.Changed(topic)
	}
}
