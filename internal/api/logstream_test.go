package api

import (
	"context"
	"testing"

	"github.com/paulmataruso/easyopen5gs/internal/ws"
)

// Event topics such as config:<component> are published, not streamed: the
// starter starts nothing and reports no error (no "stream start failed"
// warning per component page). An unknown log unit is still refused.
func TestLogStreamStarterEventTopics(t *testing.T) {
	start := LogStreamStarter(nil, func(string) bool { return false }, nil)
	emit := func(ws.Event) {}
	for _, topic := range []string{"config:amf", "jobs"} {
		stop, err := start(context.Background(), topic, emit)
		if err != nil || stop != nil {
			t.Fatalf("%s: stop=%v err=%v, want nothing started and no error", topic, stop != nil, err)
		}
	}
	if _, err := start(context.Background(), "logs:sshd.service", emit); err == nil {
		t.Fatal("logs: topic for a unit that is not allowed: want an error")
	}
}
