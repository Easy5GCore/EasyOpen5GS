package provision

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

func mergeOne(t *testing.T, path, base, live, rendered string) (editOutcome, string) {
	t.Helper()
	p := &Provisioner{engine: baseEngine{bases: map[string]string{path: base}}, fileBases: memBases{path: base}}
	f := core.File{Path: path, Content: rendered}
	o, err := p.mergeEdits(context.Background(), &f, live, true, false, time.Now(), "")
	if err != nil {
		t.Fatal(err)
	}
	return o, f.Content
}

// The same setting added by hand (one-line comment, blank line) and by a
// newer rendering (wrapped comment) is not a conflict.
func TestMergeSameSettingOtherComments(t *testing.T) {
	const path = "/etc/sysctl.d/90-easyopen5gs.conf"
	base := "net.core.rmem_max = 4194304\n"
	live := base + "\n# SCTP probe interval\nnet.sctp.plpmtud_probe_interval = 5000\n"
	rendered := base + "# SCTP finds the path MTU itself (RFC 8899 PLPMTUD): the RAN path can be\n# smaller than the jumbo transit\nnet.sctp.plpmtud_probe_interval = 5000\n"
	o, c := mergeOne(t, path, base, live, rendered)
	if o.status != EditsMerged || c != rendered || len(o.notes) != 1 {
		t.Errorf("%q %q %v", o.status, c, o.notes)
	}
	// A different value is still a conflict.
	live2 := base + "net.sctp.plpmtud_probe_interval = 7000\n"
	if o, _ := mergeOne(t, path, base, live2, rendered); o.status != EditsConflict {
		t.Errorf("different value: %q", o.status)
	}
}

// A trailing comment on receive_buffer next to a changed cpu_affinity, and
// a comment-only edit that touches the changed line itself.
func TestMergeCommentOnlyEditNextToChange(t *testing.T) {
	const path = "/etc/open5gs/sgwu.yaml"
	file := func(cpus, recv string) string {
		return "sgwu:\n  performance:\n    backend: native\n    workers: 4\n    cpu_affinity: " + cpus + "\n    receive_buffer: " + recv + "\n  pfcp:\n    server: []\n"
	}
	base := file("[8, 9, 10, 11]", "4194304")
	live := strings.Replace(base, "4194304", "4194304 # tuned", 1)
	rendered := file("[12, 13, 14, 15]", "4194304")
	o, c := mergeOne(t, path, base, live, rendered)
	if o.status != EditsMerged || c != file("[12, 13, 14, 15]", "4194304 # tuned") {
		t.Errorf("trailing: %q %q", o.status, c)
	}
	// A comment line above the changed line, and a comment edited on it.
	live = strings.Replace(base, "    cpu_affinity:", "    # pinned\n    cpu_affinity:", 1)
	o, c = mergeOne(t, path, base, live, rendered)
	if o.status != EditsMerged || !strings.Contains(c, "[12, 13, 14, 15]") || strings.Contains(c, "[8, 9") {
		t.Errorf("own line: %q %q", o.status, c)
	}
	// The comment sits on a line the plan changed: dropped, with a note.
	live = strings.Replace(base, "[8, 9, 10, 11]", "[8, 9, 10, 11] # mine", 1)
	o, c = mergeOne(t, path, base, live, rendered)
	if o.status != EditsMerged || !strings.Contains(c, "[12, 13, 14, 15]") {
		t.Fatalf("changed line: %q %q", o.status, c)
	}
	// A real value edit of the same line is still a conflict.
	live = strings.Replace(base, "[8, 9, 10, 11]", "[1, 2, 3, 4]", 1)
	if o, _ := mergeOne(t, path, base, live, rendered); o.status != EditsConflict {
		t.Errorf("real conflict: %q", o.status)
	}
}
