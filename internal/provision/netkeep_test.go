package provision

import (
	"strings"
	"testing"
)

func TestNetKeep(t *testing.T) {
	routed := []Risk{{ID: "r1", Message: "192.0.2.39 on dummy-dns becomes routed: hosts beyond the neighbors can reach it."},
		{ID: "r2", Message: "192.0.2.71 has its own import policy (none)."}}
	// A handover-owned change with only routed-address/BGP warnings is kept without waiting.
	if auto, why, err := netKeep(routed, true); err != nil || !auto || why == "" {
		t.Fatalf("auto=%v why=%q err=%v", auto, why, err)
	}
	// Touching the management interface, or taking over from netplan, is refused.
	for _, id := range []string{"mgmt-interface", "takeover"} {
		_, _, err := netKeep(append([]Risk{{ID: id, Message: "lock-out " + id}}, routed...), true)
		if err == nil || !strings.Contains(err.Error(), "lock-out "+id) {
			t.Fatalf("%s: %v", id, err)
		}
	}
	// An ordinary deploy still waits for Keep.
	if auto, _, err := netKeep(routed, false); err != nil || auto {
		t.Fatalf("ordinary deploy: auto=%v err=%v", auto, err)
	}
	// No risks: kept at once, nothing to explain.
	if auto, why, err := netKeep(nil, false); err != nil || !auto || why != "" {
		t.Fatalf("no risks: %v %q %v", auto, why, err)
	}
}
