package provision

import (
	"strings"
	"testing"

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
	got, changed := followPerformance(st, "sgwu", perf)
	if !changed || got.Site.SGWU.Workers != 4 || len(got.Site.SGWU.CPUAffinity) != 4 || got.Applied.SGWU.CPUAffinity[0] != 8 || got.Site.Identity.MCC != "001" {
		t.Errorf("native: %+v", got.Site.SGWU)
	}
	if got.Site.UPF.Backend != core.UPFSocket || got.Applied.Identity.MCC != "" {
		t.Error("the follow touched more than the SGW-U performance fields")
	}
	if _, changed := followPerformance(got, "sgwu", perf); changed {
		t.Error("following the same block twice changed the plan")
	}
	// Socket: the backend changes, the pinned CPUs stay in the plan.
	perf, _ = core.ParsePerformance("sgwu", sgwuContent("socket"))
	got, changed = followPerformance(got, "sgwu", perf)
	if !changed || got.Site.SGWU.Backend != core.UPFSocket || got.Site.SGWU.Workers != 4 || got.Applied.SGWU.Backend != core.UPFSocket {
		t.Errorf("socket: %+v", got.Site.SGWU)
	}
}
