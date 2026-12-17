package nfstatus

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/paulmataruso/easyopen5gs/internal/agentapi"
)

type crashAgent struct {
	fakeAgent
	items []agentapi.Crash
	calls int
}

func (c *crashAgent) Crashes(context.Context, int) ([]agentapi.Crash, error) {
	c.calls++
	return c.items, nil
}

type memAcks struct{ m map[string]NFCrashAck }

func (m *memAcks) CrashAcks(context.Context) (map[string]NFCrashAck, error) {
	out := map[string]NFCrashAck{}
	for k, v := range m.m {
		out[k] = v
	}
	return out, nil
}

func (m *memAcks) SaveCrashAcks(_ context.Context, a map[string]NFCrashAck) error {
	m.m = a
	return nil
}

func TestHealthCrashesAndAck(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	ag := &crashAgent{items: []agentapi.Crash{
		{Unit: "open5gs-amfd.service", At: t0, Signal: "SIGSEGV"},
		{Unit: "open5gs-amfd.service", At: t0.Add(time.Hour), Signal: "SIGABRT"},
		{Unit: "open5gs-smfd.service", At: t0, Signal: "SIGSEGV"},
		{Unit: "other.service", At: t0},
	}}
	s := New(ag, nil, nil)
	acks := &memAcks{m: map[string]NFCrashAck{}}
	s.SetAckStore(acks)
	h := s.Health(context.Background())
	amf := h.Crashes["amf"]
	if !h.CrashesKnown || amf.Total != 2 || amf.Acknowledged != 0 || len(amf.Units) != 1 || !amf.Latest.Equal(t0.Add(time.Hour)) ||
		amf.Items[0].Signal != "SIGABRT" {
		t.Fatalf("amf crashes = %+v", amf)
	}
	if h.Crashes["mme"].Total != 0 || h.Crashes["mme"].Items == nil {
		t.Errorf("mme crashes = %+v", h.Crashes["mme"])
	}
	through := t0.Add(30 * time.Minute)
	ch, err := s.AcknowledgeCrashes(context.Background(), NFCrashAckInput{Units: []string{"open5gs-amfd.service"}, Through: &through, Note: " looked "}, "admin", 1)
	if err != nil || len(ch) != 1 || ch[0].Note != "looked" || !ch[0].Through.Equal(through) {
		t.Fatalf("ack = %+v, %v", ch, err)
	}
	h = s.Health(context.Background())
	amf = h.Crashes["amf"]
	if amf.Total != 2 || amf.Acknowledged != 1 || len(amf.Units) != 1 || len(amf.Acks) != 1 || !amf.Items[1].Acknowledged || amf.Items[0].Acknowledged {
		t.Errorf("after ack = %+v", amf)
	}
	if ag.calls != 2 {
		t.Errorf("crash list read %d times, want 2 (cached, refreshed after the ack)", ag.calls)
	}
	// An older acknowledgement doesn't replace a later one.
	old := t0
	if ch, err := s.AcknowledgeCrashes(context.Background(), NFCrashAckInput{Units: []string{"open5gs-amfd.service"}, Through: &old}, "bob", 2); err != nil || len(ch) != 0 {
		t.Errorf("older ack changed %+v, %v", ch, err)
	}
	for _, in := range []NFCrashAckInput{{Units: []string{"sshd.service"}}, {}} {
		if _, err := s.AcknowledgeCrashes(context.Background(), in, "admin", 1); !errors.Is(err, ErrCrashAckInvalid) {
			t.Errorf("%+v: err = %v", in, err)
		}
	}
	if _, err := s.AcknowledgeCrashes(context.Background(), NFCrashAckInput{Units: []string{"open5gs-amfd.service"}}, "", 0); !errors.Is(err, ErrCrashAckInvalid) {
		t.Errorf("anonymous ack: err = %v", err)
	}
}
