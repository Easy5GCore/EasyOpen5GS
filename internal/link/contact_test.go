package link

import (
	"context"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyCore-HA/hanode"
)

// A link call records when EasyIMS called and which node answered; the
// write is throttled, but a change of answering node (a switchover) is
// recorded at once.
func TestLinkContactRecordsNode(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	m := testManifest(t)
	r.pair(t, "192.0.2.10", &m)
	l := r.link(t)
	if l.LastContactAt != nil {
		t.Fatalf("contact before any call: %v", l.LastContactAt)
	}
	node := hanode.A
	r.svc.d.Pair = func(context.Context) *PairView { return &PairView{Node: pairNode(node)} }

	if _, err := r.svc.LinkFor(ctx, l.PrincipalID); err != nil {
		t.Fatal(err)
	}
	got := r.link(t)
	if got.LastContactAt == nil || !got.LastContactAt.Equal(r.now) || got.LastContactNode != "a" {
		t.Fatalf("after the first call: %v %q", got.LastContactAt, got.LastContactNode)
	}
	// Within the throttle window and the same node: no new write.
	first := r.now
	r.now = r.now.Add(10 * time.Second)
	if _, err := r.svc.LinkFor(ctx, l.PrincipalID); err != nil {
		t.Fatal(err)
	}
	if got := r.link(t); !got.LastContactAt.Equal(first) {
		t.Errorf("a call 10 s later rewrote the contact: %v", got.LastContactAt)
	}
	// After the window: updated.
	r.now = r.now.Add(touchEvery)
	if _, err := r.svc.LinkFor(ctx, l.PrincipalID); err != nil {
		t.Fatal(err)
	}
	if got := r.link(t); !got.LastContactAt.Equal(r.now) {
		t.Errorf("a call after the window did not update: %v", got.LastContactAt)
	}
	// Another node answers (switchover): recorded at once.
	node = hanode.B
	r.now = r.now.Add(time.Second)
	if _, err := r.svc.LinkFor(ctx, l.PrincipalID); err != nil {
		t.Fatal(err)
	}
	if got := r.link(t); got.LastContactNode != "b" || !got.LastContactAt.Equal(r.now) {
		t.Errorf("after the switchover: %q %v", got.LastContactNode, got.LastContactAt)
	}
	// The calling address is recorded, and a new one at once.
	from := "192.0.2.30"
	r.svc.d.ClientIP = func(context.Context) string { return from }
	r.now = r.now.Add(time.Second)
	if _, err := r.svc.LinkFor(ctx, l.PrincipalID); err != nil {
		t.Fatal(err)
	}
	if got := r.link(t); got.LastContactFrom != "192.0.2.30" || !got.LastContactAt.Equal(r.now) {
		t.Errorf("calling address: %q %v", got.LastContactFrom, got.LastContactAt)
	}
	from = "192.0.2.31"
	r.now = r.now.Add(time.Second)
	if _, err := r.svc.LinkFor(ctx, l.PrincipalID); err != nil {
		t.Fatal(err)
	}
	if got := r.link(t); got.LastContactFrom != "192.0.2.31" {
		t.Errorf("a new calling address was not recorded at once: %q", got.LastContactFrom)
	}
	// An unknown address keeps the last one.
	from = ""
	r.now = r.now.Add(touchEvery)
	if _, err := r.svc.LinkFor(ctx, l.PrincipalID); err != nil {
		t.Fatal(err)
	}
	if got := r.link(t); got.LastContactFrom != "192.0.2.31" {
		t.Errorf("an unknown address cleared the last one: %q", got.LastContactFrom)
	}
	r.svc.d.ClientIP = nil
	// A single node records the time with no node.
	r.svc.d.Pair = nil
	r.now = r.now.Add(time.Minute)
	if _, err := r.svc.LinkFor(ctx, l.PrincipalID); err != nil {
		t.Fatal(err)
	}
	if got := r.link(t); got.LastContactNode != "" {
		t.Errorf("single node recorded node %q", got.LastContactNode)
	}
}
