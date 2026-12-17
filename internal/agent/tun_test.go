package agent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTunMultiQueue(t *testing.T) {
	dir := t.TempDir()
	old := sysClassNet
	sysClassNet = dir
	t.Cleanup(func() { sysClassNet = old })
	write := func(name, flags string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if flags != "" {
			if err := os.WriteFile(filepath.Join(dir, name, "tun_flags"), []byte(flags), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	write("single", "0x1801\n") // IFF_TUN | IFF_PERSIST | IFF_NO_PI
	write("multi", "0x1901\n")  // ... | IFF_MULTI_QUEUE
	write("dummy0", "")         // a device that is not a TUN
	write("bad", "zz\n")
	for _, c := range []struct {
		name          string
		exists, multi bool
		err           bool
	}{
		{"single", true, false, false},
		{"multi", true, true, false},
		{"missing", false, false, false},
		{"dummy0", true, false, true},
		{"bad", true, false, true},
	} {
		exists, multi, err := tunMultiQueue(c.name)
		if exists != c.exists || multi != c.multi || (err != nil) != c.err {
			t.Errorf("%s: exists=%v multi=%v err=%v; want %v %v err=%v", c.name, exists, multi, err, c.exists, c.multi, c.err)
		}
	}
}
