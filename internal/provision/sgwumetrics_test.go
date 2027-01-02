package provision

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/configengine"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

const sgwuMetricsBlock = "  metrics:\n    server:\n      - address: 127.0.9.3\n        port: 9090\n"

// An upgrade to a version that renders the SGW-U's metrics block changes
// nothing on its own (a deployment is always an operator action); at the
// next deployment the block is merged into the live file with the hand
// edits kept (an edit on the very last line of the file, right where the
// block is appended, is a conflict the operator resolves in the preview).
func TestUpgradeAddsSGWUMetricsKeepingHandEdits(t *testing.T) {
	old := sgwuRendered
	next := sgwuRendered + sgwuMetricsBlock
	live := strings.Replace(old, "    path: /var/log/open5gs/sgwu.log\n", "    path: /var/log/open5gs/sgwu.log\n    level: debug\n", 1)
	p := &Provisioner{engine: baseEngine{bases: map[string]string{sgwuPath: old}}}
	f := core.File{Path: sgwuPath, Content: next}
	o, err := p.mergeEdits(context.Background(), &f, live, true, false, time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC), "")
	if err != nil {
		t.Fatal(err)
	}
	if o.status != EditsMerged {
		t.Fatalf("status %q, notes %v, conflicts %v", o.status, o.notes, o.conflicts)
	}
	if !strings.Contains(f.Content, "level: debug\n") || !strings.HasSuffix(f.Content, sgwuMetricsBlock) {
		t.Errorf("merged file:\n%s", f.Content)
	}
	if o.rendered != next {
		t.Errorf("recorded rendering:\n%s", o.rendered)
	}
}

// The standby of a high-availability pair renders the same file: it carries
// the active node's file (its hand edits too) and, after an upgrade of the
// standby first, the new metrics block lands on its own rendering.
func TestStandbyGetsSGWUMetricsBlock(t *testing.T) {
	next := sgwuRendered + sgwuMetricsBlock
	edit := func(s string) string {
		return strings.Replace(s, "    path: /var/log/open5gs/sgwu.log\n", "    path: /var/log/open5gs/sgwu.log\n    level: debug\n", 1)
	}
	edited := edit(sgwuRendered)
	// The active node is not upgraded yet: its record has no metrics block.
	h := history{sgwuPath: {Base: sgwuRendered, BaseID: 10, HasBase: true, Live: edited, LiveID: 12, HasLive: true}}
	p := &Provisioner{pair: dbPairSource{history: h.read}}
	got, _ := render(t, p, newStandby(nil), sgwuPath, next, sgwuRendered, true)
	if !strings.Contains(got, "level: debug\n") || !strings.Contains(got, sgwuMetricsBlock) {
		t.Errorf("standby file:\n%s", got)
	}
	// Both upgraded and deployed: the active node's file has the block.
	h[sgwuPath] = configengine.FileRecord{Base: next, BaseID: 20, HasBase: true, Live: edit(next), LiveID: 21, HasLive: true}
	got, _ = render(t, p, newStandby(nil), sgwuPath, next, next, true)
	if !strings.Contains(got, "level: debug\n") || strings.Count(got, "metrics:") != 1 {
		t.Errorf("standby file after both upgraded:\n%s", got)
	}
}
