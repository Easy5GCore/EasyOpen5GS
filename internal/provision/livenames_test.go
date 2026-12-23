package provision

import (
	"context"
	"testing"
	"time"
)

// A change of an NF file drops the cached names and wakes the DNS
// manifest; other files do neither.
func TestNFFileChangedWakesDNS(t *testing.T) {
	woke := 0
	p := &Provisioner{onSave: func() { woke++ }}
	p.live.at = time.Now()
	p.FileChanged(context.Background(), "chrony", "/etc/chrony/chrony.conf", "")
	if woke != 0 || p.live.at.IsZero() {
		t.Fatal("a non-NF file woke the DNS manifest")
	}
	p.FileChanged(context.Background(), "amf", "/etc/open5gs/amf.yaml", "amf: {}\n")
	if woke != 1 || !p.live.at.IsZero() {
		t.Fatalf("woke %d, cache at %v", woke, p.live.at)
	}
}
