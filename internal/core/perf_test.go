package core

import (
	"slices"
	"strings"
	"testing"
)

func TestParsePerformance(t *testing.T) {
	p, err := ParsePerformance("sgwu", "sgwu:\n  performance:\n    backend: native\n    workers: 4\n    cpu_affinity: [8, 9, 10, 11]\n    receive_batch: 8\n  pfcp:\n    server: []\n")
	if err != nil || !p.Native() || p.Workers != 4 || !slices.Equal(p.CPUAffinity, []int{8, 9, 10, 11}) || p.ReceiveBatch != 8 {
		t.Fatalf("%+v %v", p, err)
	}
	// Block-style list; the other NF's key is not read.
	p, _ = ParsePerformance("upf", "upf:\n  performance:\n    backend: native\n    cpu_affinity:\n      - 4\n      - 5\n    n6_steering: kernel\nsgwu:\n  performance:\n    backend: socket\n")
	if !slices.Equal(p.CPUAffinity, []int{4, 5}) || p.N6Steering != N6Kernel {
		t.Errorf("%+v", p)
	}
	// No block: socket, fixed steering.
	if p, _ = ParsePerformance("upf", "upf:\n  pfcp: {}\n"); p.Backend != UPFSocket || p.N6Steering != N6Fixed {
		t.Errorf("%+v", p)
	}
	if _, err := ParsePerformance("upf", "upf: [\n"); err == nil {
		t.Error("broken YAML accepted")
	}
}

func TestApplyPerformanceKeepsPlanFieldsOnSocket(t *testing.T) {
	var s Site
	s.SGWU = SGWU{Backend: UPFNative, Workers: 2, CPUAffinity: []int{2, 3}}
	ApplyPerformance(&s, "sgwu", Performance{Backend: UPFSocket, Workers: 9})
	if s.SGWU.Backend != UPFSocket || s.SGWU.Workers != 2 || !slices.Equal(s.SGWU.CPUAffinity, []int{2, 3}) {
		t.Errorf("socket: %+v", s.SGWU)
	}
	ApplyPerformance(&s, "sgwu", Performance{Backend: UPFNative, Workers: 4, CPUAffinity: []int{8, 9, 10, 11}})
	if !s.SGWU.Native() || s.SGWU.Workers != 4 || len(s.SGWU.CPUAffinity) != 4 {
		t.Errorf("native: %+v", s.SGWU)
	}
	ApplyPerformance(&s, "upf", Performance{Backend: UPFNative, N6Steering: N6Kernel, CPUAffinity: []int{4}})
	if s.UPF.N6Steering != N6Kernel || s.SGWU.Workers != 4 {
		t.Errorf("upf: %+v", s.UPF)
	}
}

func TestPerformanceProblemsUsesThePlanRules(t *testing.T) {
	var s Site
	s.CoreType = "4g"
	s.UPF = UPF{Backend: UPFNative, N6Steering: N6Fixed, Workers: 4, CPUAffinity: []int{4, 5, 6, 7}}
	h := HostFacts{CPUs: 12}
	ps := PerformanceProblems(s, "sgwu", Performance{Backend: UPFNative, Workers: 2, CPUAffinity: []int{7, 20}}, h)
	var msgs []string
	for _, p := range ps {
		msgs = append(msgs, p.Severity+" "+p.Field+": "+p.Message)
	}
	all := strings.Join(msgs, "\n")
	if !strings.Contains(all, "CPU 20 does not exist") || !strings.Contains(all, "also runs a UPF worker") {
		t.Errorf("problems:\n%s", all)
	}
	if len(PerformanceProblems(s, "sgwu", Performance{Backend: UPFNative, Workers: 4, CPUAffinity: []int{8, 9, 10, 11}}, h)) != 0 {
		t.Error("a valid block has problems")
	}
}

func TestRemoveIgnoredPerformance(t *testing.T) {
	in := "sgwu:\n  performance:\n    backend: socket\n    workers: 4\n    cpu_affinity:\n      - 8\n      - 9\n    receive_batch: 8\n  pfcp:\n    server: []\n"
	want := "sgwu:\n  performance:\n    backend: socket\n    receive_batch: 8\n  pfcp:\n    server: []\n"
	if got := RemoveIgnoredPerformance(in); got != want {
		t.Errorf("got %q", got)
	}
	inline := "sgwu:\n  performance:\n    backend: socket\n    workers: 4\n    cpu_affinity: [8, 9]\n  pfcp: {}\n"
	if got := RemoveIgnoredPerformance(inline); strings.Contains(got, "workers") || strings.Contains(got, "cpu_affinity") || !strings.Contains(got, "pfcp") {
		t.Errorf("inline: %q", got)
	}
	if HasIgnoredPerformance(want) {
		t.Error("nothing left to remove")
	}
}

func TestSuggestCPUs(t *testing.T) {
	cases := []struct {
		total int
		avoid []int
		w     int
		cpus  []int
	}{
		{12, []int{4, 5, 6, 7}, 4, []int{8, 9, 10, 11}}, // the SGW-U next to a UPF on 4-7
		{12, nil, 4, []int{2, 3, 4, 5}},                 // first free run past CPU 0-1
		{8, []int{2, 3, 4, 5}, 2, []int{6, 7}},
		{4, []int{2}, 1, []int{3}},
		{2, nil, 0, nil},                                  // nothing left after the control plane
		{32, nil, 4, []int{8, 9, 10, 11}},                 // a quarter kept on a large host
		{12, []int{3, 5, 7, 9, 11}, 4, []int{2, 4, 6, 8}}, // no run: the lowest free ones
	}
	for _, c := range cases {
		w, cpus := SuggestCPUs(c.total, c.avoid)
		if w != c.w || !slices.Equal(cpus, c.cpus) {
			t.Errorf("%d CPUs avoiding %v: %d %v, want %d %v", c.total, c.avoid, w, cpus, c.w, c.cpus)
		}
	}
}
