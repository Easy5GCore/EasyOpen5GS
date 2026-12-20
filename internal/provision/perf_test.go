package provision

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

const sgwuFile = "sgwu:\n  performance:\n    backend: %s\n    workers: 4\n    cpu_affinity: [8, 9, 10, 11]\n  pfcp:\n    server: []\n"

func sgwuContent(backend string) string { return strings.Replace(sgwuFile, "%s", backend, 1) }

func TestPerfNF(t *testing.T) {
	if perfNF("sgwu", "/etc/open5gs/sgwu.yaml") != "sgwu" || perfNF("upf", "/etc/open5gs/upf.yaml") != "upf" {
		t.Error("sgwu/upf files not recognised")
	}
	if perfNF("amf", "/etc/open5gs/amf.yaml") != "" || perfNF("sgwu", "/etc/open5gs/other.yaml") != "" {
		t.Error("another file taken for a data plane file")
	}
}

// The file page's review applies the plan's rules: errors and warnings are the
// core plan's, and a socket backend with workers/cpu_affinity gets a fix.
func TestPerfNotes(t *testing.T) {
	var site core.Site
	site.CoreType = "4g"
	site.UPF = core.UPF{Backend: core.UPFNative, N6Steering: core.N6Fixed, Workers: 4, CPUAffinity: []int{4, 5, 6, 7}}
	h := core.HostFacts{CPUs: 12}
	notes := func(content string) []string {
		perf, err := core.ParsePerformance("sgwu", content)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, n := range perfNotes(site, h, "sgwu", "/etc/open5gs/sgwu.yaml", content, perf) {
			out = append(out, n.Severity+": "+n.Message)
		}
		return out
	}
	if n := notes(sgwuContent("native")); len(n) != 0 {
		t.Errorf("a valid block: %v", n)
	}
	bad := strings.Replace(sgwuContent("native"), "[8, 9, 10, 11]", "[7, 20]", 1)
	got := strings.Join(notes(bad), "\n")
	if !strings.Contains(got, "error: CPU 20 does not exist") || !strings.Contains(got, "warning: CPU 7 also runs a UPF worker") {
		t.Errorf("notes:\n%s", got)
	}
	perf, _ := core.ParsePerformance("sgwu", sgwuContent("socket"))
	ns := perfNotes(site, h, "sgwu", "/etc/open5gs/sgwu.yaml", sgwuContent("socket"), perf)
	if len(ns) != 1 || ns[0].Severity != "warning" || ns[0].FixLabel == "" || strings.Contains(ns[0].FixContent, "workers") || !strings.Contains(ns[0].FixContent, "backend: socket") {
		t.Errorf("socket note: %+v", ns)
	}
}

// A change of the performance block updates the plan's draft and in-force
// fields, nothing else.
func TestFollowPerformance(t *testing.T) {
	var draft, applied core.Site
	draft.CoreType, draft.UPF = "4g", core.UPF{Backend: core.UPFSocket}
	draft.SGWU = core.SGWU{Backend: core.UPFNative, Workers: 2, CPUAffinity: []int{2, 3}}
	applied = draft.Clone()
	draft.Identity.MCC = "001" // a draft edit the follow must keep
	st := stored{Site: draft, Applied: &applied, Deployed: true}

	perf, _ := core.ParsePerformance("sgwu", sgwuContent("native"))
	got, _, changed := followPerformance(st, "sgwu", perf)
	if !changed || got.Site.SGWU.Workers != 4 || len(got.Site.SGWU.CPUAffinity) != 4 || got.Applied.SGWU.CPUAffinity[0] != 8 || got.Site.Identity.MCC != "001" {
		t.Errorf("native: %+v", got.Site.SGWU)
	}
	if got.Site.UPF.Backend != core.UPFSocket || got.Applied.Identity.MCC != "" {
		t.Error("the follow touched more than the SGW-U performance fields")
	}
	if _, _, changed := followPerformance(got, "sgwu", perf); changed {
		t.Error("following the same block twice changed the plan")
	}
	// Socket: the backend changes, the pinned CPUs stay in the plan.
	perf, _ = core.ParsePerformance("sgwu", sgwuContent("socket"))
	got, _, changed = followPerformance(got, "sgwu", perf)
	if !changed || got.Site.SGWU.Backend != core.UPFSocket || got.Site.SGWU.Workers != 4 || got.Applied.SGWU.Backend != core.UPFSocket {
		t.Errorf("socket: %+v", got.Site.SGWU)
	}
}

// A file touched without changing its performance values (a comment) leaves
// the draft alone, also where the draft differs from what is in force.
func TestFollowPerformanceCommentOnly(t *testing.T) {
	var applied core.Site
	applied.CoreType = "4g"
	applied.SGWU = core.SGWU{Backend: core.UPFNative, Workers: 4, CPUAffinity: []int{8, 9, 10, 11}}
	draft := applied.Clone()
	draft.SGWU.CPUAffinity = []int{12, 13, 14, 15} // saved after the last deploy
	st := stored{Site: draft, Applied: &applied, Deployed: true}
	live := strings.Replace(sgwuContent("native"), "[8, 9, 10, 11]", "[8, 9, 10, 11] # mine", 1)
	perf, err := core.ParsePerformance("sgwu", live)
	if err != nil {
		t.Fatal(err)
	}
	got, notes, changed := followPerformance(st, "sgwu", perf)
	if changed || len(notes) != 0 || got.Site.SGWU.CPUAffinity[0] != 12 {
		t.Errorf("a comment rebased the draft: %v %v %+v", changed, notes, got.Site.SGWU)
	}
}

// A draft value the operator changed is replaced when the file's values
// changed, with a note naming the field, the old and the new value; a draft
// value that was still the one in force follows without one.
func TestFollowPerformanceOverridesDraftWithNote(t *testing.T) {
	var applied core.Site
	applied.CoreType = "4g"
	applied.SGWU = core.SGWU{Backend: core.UPFNative, Workers: 2, CPUAffinity: []int{2, 3}}
	draft := applied.Clone()
	draft.SGWU.CPUAffinity = []int{12, 13} // operator's change
	st := stored{Site: draft, Applied: &applied, Deployed: true}
	perf, _ := core.ParsePerformance("sgwu", sgwuContent("native")) // workers 4, [8..11]
	got, notes, changed := followPerformance(st, "sgwu", perf)
	if !changed || got.Site.SGWU.CPUAffinity[0] != 8 || got.Applied.SGWU.CPUAffinity[0] != 8 || len(got.FollowNotes) != 1 || len(notes) != 1 {
		t.Fatalf("follow: %v %+v %+v", changed, got.Site.SGWU, notes)
	}
	m := notes[0]
	if m.Field != "sgwu.cpu_affinity" || !strings.Contains(m.Message, "[12 13]") || !strings.Contains(m.Message, "[8 9 10 11]") {
		t.Errorf("note: %+v", m)
	}
	// Saving the draft again clears the notes (SaveDraft); the stored
	// notes are what Preview turns into warnings.
}

// The plan adopted a hand edit of the file (applied = live), but the stored
// base still holds the older rendering: the next plan change of those lines
// merges cleanly, a hand edit the plan didn't adopt is still kept, and a
// real edit of another line still conflicts.
func TestMergeEditsFollowedBase(t *testing.T) {
	const path = "/etc/open5gs/sgwu.yaml"
	file := func(cpus, extra string) string {
		return "sgwu:\n  performance:\n    backend: native\n    workers: 4\n    cpu_affinity: " + cpus + "\n    receive_buffer: 4194304" + extra + "\n  pfcp:\n    server: []\n"
	}
	base := file("[2, 3, 4, 5]", "")
	live := file("[8, 9, 10, 11]", " # tuned") // followed edit + a comment
	adopted := file("[8, 9, 10, 11]", "")      // the plan in force renders
	rendered := file("[12, 13, 14, 15]", "")   // the new plan
	p := &Provisioner{engine: baseEngine{bases: map[string]string{path: base}}}
	run := func(live, adopted string) (editOutcome, string) {
		f := core.File{Path: path, Content: rendered}
		o, err := p.mergeEdits(context.Background(), &f, live, true, false, time.Now(), adopted)
		if err != nil {
			t.Fatal(err)
		}
		return o, f.Content
	}
	if o, _ := run(live, ""); o.status != EditsConflict {
		t.Fatalf("without the adopted rendering the old false conflict is expected, got %q", o.status)
	}
	o, c := run(live, adopted)
	if o.status != EditsMerged || c != file("[12, 13, 14, 15]", " # tuned") {
		t.Errorf("followed edit: %q\n%s", o.status, c)
	}
	// A hand edit of a line outside the plan's fields conflicts or is kept
	// as before: here the pfcp line differs.
	edited := strings.Replace(live, "server: []", "server: [{address: 192.0.2.5}]", 1)
	if o, c := run(edited, adopted); o.status != EditsMerged || !strings.Contains(c, "192.0.2.5") {
		t.Errorf("real edit: %q\n%s", o.status, c)
	}
	// A live block the plan did not adopt (the follow didn't happen) is a
	// real edit of those lines: the conflict stays.
	notAdopted := file("[6, 7, 8, 9]", "")
	if o, _ := run(live, notAdopted); o.status != EditsConflict {
		t.Errorf("unadopted edit: %q", o.status)
	}
}

func TestWithPerformanceBlockOf(t *testing.T) {
	a := "sgwu:\n  performance:\n    workers: 1\n  pfcp:\n    x: 1\n"
	b := "sgwu:\n  performance:\n    workers: 2\n    backend: native\n\n  pfcp:\n    x: 9\n"
	if got := core.WithPerformanceBlockOf(a, b, "sgwu"); got != "sgwu:\n  performance:\n    workers: 2\n    backend: native\n  pfcp:\n    x: 1\n" {
		t.Errorf("replace: %q", got)
	}
	none := "sgwu:\n  pfcp:\n    x: 1\n"
	if got := core.WithPerformanceBlockOf(none, b, "sgwu"); !strings.Contains(got, "workers: 2") || !strings.Contains(got, "x: 1") {
		t.Errorf("add: %q", got)
	}
	if got := core.WithPerformanceBlockOf(a, none, "sgwu"); got != none {
		t.Errorf("remove: %q", got)
	}
}
