package ws

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type fakeStatus struct {
	mu    sync.Mutex
	open  int
	close int
	cur   any
}

func (f *fakeStatus) Handles(t string) bool { return strings.HasPrefix(t, "status:") }
func (f *fakeStatus) Open(string) func() {
	f.mu.Lock()
	f.open++
	f.mu.Unlock()
	return func() { f.mu.Lock(); f.close++; f.mu.Unlock() }
}
func (f *fakeStatus) Current(string) (any, bool) { return f.cur, f.cur != nil }

func TestStatusTopicsSnapshotAndDenied(t *testing.T) {
	h := NewHub(slog.Default())
	src := &fakeStatus{cur: map[string]int{"v": 1}}
	h.SetStatusSource(src)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.Serve(w, r, func(topic string) bool { return topic != "status:secret" })
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	send := func(op, topic string) {
		b, _ := json.Marshal(map[string]any{"op": op, "topics": []string{topic}})
		if err := c.Write(ctx, websocket.MessageText, b); err != nil {
			t.Fatal(err)
		}
	}
	read := func() Event {
		_, b, err := c.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var e Event
		_ = json.Unmarshal(b, &e)
		return e
	}
	send("subscribe", "status:secret")
	if e := read(); e.Type != "denied" || e.Topic != "status:secret" {
		t.Fatalf("want denied, got %+v", e)
	}
	send("subscribe", "status:ha")
	if e := read(); e.Type != "subscribed" {
		t.Fatalf("got %+v", e)
	}
	if e := read(); e.Type != "update" || e.Topic != "status:ha" {
		t.Fatalf("new subscriber must get the current value at once: %+v", e)
	}
	h.Publish(Event{Topic: "status:ha", Type: "update", Data: map[string]int{"v": 2}})
	if e := read(); e.Type != "update" {
		t.Fatalf("got %+v", e)
	}
	send("unsubscribe", "status:ha")
	for i := 0; i < 200; i++ {
		src.mu.Lock()
		n, cl := src.open, src.close
		src.mu.Unlock()
		if n == 1 && cl == 1 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the source must be opened once and closed when the last client leaves")
}
