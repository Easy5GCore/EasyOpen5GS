package audit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSpool(t *testing.T) {
	path := SpoolPath(t.TempDir())
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, e := range []Entry{
		{Actor: Actor{Type: "user", ID: 3, Name: "admin", IP: "192.0.2.50"}, Action: "ha.leave.auth_failed", Result: ResultDenied, Details: map[string]any{"password": "hunter2"}},
		{Actor: Actor{Type: "user", ID: 3, Name: "admin", IP: "192.0.2.50"}, Action: "ha.leave", Details: map[string]any{"force": true}},
	} {
		if err := AppendSpool(path, at, e); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "hunter2") {
		t.Fatal("a secret reached the spool")
	}
	// The table cannot be written: everything stays for the next start.
	if n, err := ImportSpool(context.Background(), path, func(context.Context, Entry) error { return errors.New("read-only") }); err == nil || n != 0 {
		t.Fatalf("failed import: %d %v", n, err)
	}
	var got []Entry
	n, err := ImportSpool(context.Background(), path, func(_ context.Context, e Entry) error { got = append(got, e); return nil })
	if err != nil || n != 2 || len(got) != 2 {
		t.Fatalf("import: %d %v %+v", n, err, got)
	}
	if got[0].Action != "ha.leave.auth_failed" || got[0].Result != ResultDenied || got[1].Details["at"] != "2026-01-02T03:04:05Z" || got[1].Details["spooled"] != true || got[1].Actor.Name != "admin" {
		t.Errorf("entries %+v", got)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Error("the spool stayed after the import")
	}
	if n, err := ImportSpool(context.Background(), filepath.Join(t.TempDir(), "none"), nil); n != 0 || err != nil {
		t.Errorf("no spool: %d %v", n, err)
	}
}
