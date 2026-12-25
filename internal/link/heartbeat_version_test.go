package link

import (
	"context"
	"strings"
	"testing"
)

func TestHeartbeatFollowsPeerVersion(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	r.pair(t, "198.51.100.30", nil)
	l := r.link(t)
	l.Peer.Version = "1.0.0"
	if err := r.store.SaveLink(ctx, l); err != nil {
		t.Fatal(err)
	}
	beat := func(status map[string]any) string {
		t.Helper()
		if _, err := r.svc.Heartbeat(ctx, r.link(t), HeartbeatRequest{SentAt: r.now, Status: status}); err != nil {
			t.Fatal(err)
		}
		return r.link(t).Peer.Version
	}
	for _, c := range []struct {
		name   string
		status map[string]any
		want   string
	}{
		{"updates", map[string]any{"version": "1.2.3"}, "1.2.3"},
		{"missing keeps", map[string]any{"mode": "x"}, "1.2.3"},
		{"nil status keeps", nil, "1.2.3"},
		{"empty keeps", map[string]any{"version": ""}, "1.2.3"},
		{"blank keeps", map[string]any{"version": "  "}, "1.2.3"},
		{"non-string ignored", map[string]any{"version": 7.0}, "1.2.3"},
		{"trimmed", map[string]any{"version": " 1.2.4\n"}, "1.2.4"},
		{"capped", map[string]any{"version": strings.Repeat("a", 200)}, strings.Repeat("a", 64)},
	} {
		if got := beat(c.status); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}
