package speedlog

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// The speed-test service posts to the API over a Unix socket: the whole path
// (socket, handler, validation, storage) with a real listener.
func TestIngestOverTheSocket(t *testing.T) {
	st := &MemStore{}
	svc, now := newSvc(st)
	sock := filepath.Join(t.TempDir(), "s.sock")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ServeIngest(ctx, sock, svc) }()
	t.Cleanup(func() { cancel(); <-done })
	var id uint64
	var err error
	for i := 0; i < 100; i++ { // the listener starts asynchronously
		if id, err = Post(ctx, sock, rep("192.0.2.5")); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil || id != 1 {
		t.Fatalf("post: %d %v", id, err)
	}
	if r, err := st.Get(ctx, id); err != nil || r.UE.IMSI != "001010000000001" {
		t.Fatalf("stored %+v %v", r, err)
	}
	// Each rejection reaches the client as its own error.
	r := rep("203.0.113.4")
	if _, err := Post(ctx, sock, r); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("outside: %v", err)
	}
	r = rep("192.0.2.5")
	r.Down, r.Up, r.Ping = "", "", ""
	if _, err := Post(ctx, sock, r); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty: %v", err)
	}
	r = rep("192.0.2.5")
	r.Log += "9: manually aborted\n"
	if id, err := Post(ctx, sock, r); err != nil || id != 0 {
		t.Errorf("aborted: %d %v", id, err)
	}
	for i := 0; i <= perIPBurst; i++ {
		_, err = Post(ctx, sock, rep("192.0.2.9"))
	}
	if !errors.Is(err, ErrRateLimited) {
		t.Errorf("rate: %v", err)
	}
	*now = now.Add(time.Hour)
	if _, total, _ := st.List(ctx, Filter{}, 0, 0); total != 1+perIPBurst {
		t.Errorf("stored %d", total)
	}
}
