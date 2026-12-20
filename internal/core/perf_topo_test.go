package core

import (
	"slices"
	"testing"
)

// flatCores is a host without SMT on one node: one core per CPU.
func flatCores(n int) []TopoCore {
	var cs []TopoCore
	for c := range n {
		cs = append(cs, TopoCore{Node: 0, CPUs: []int{c}})
	}
	return cs
}

// xeonCores is two E5-2670 v2 style sockets: 10 cores x 2 threads each,
// node 0 holds the even CPUs and node 1 the odd ones, siblings n and n+20.
func xeonCores() []TopoCore {
	var cs []TopoCore
	for c := range 20 {
		cs = append(cs, TopoCore{Node: c % 2, CPUs: []int{c, c + 20}})
	}
	return cs
}

// amdCores is two sockets x 4 NUMA nodes x 8 cores x 2 threads: node k
// holds CPUs 8k..8k+7 and their siblings +64.
func amdCores() []TopoCore {
	var cs []TopoCore
	for c := range 64 {
		cs = append(cs, TopoCore{Node: c / 8, CPUs: []int{c, c + 64}})
	}
	return cs
}

func TestSuggestOnTopologyMatchesSuggestCPUsWithoutSMT(t *testing.T) {
	for total := 1; total <= 40; total++ {
		for _, avoid := range [][]int{nil, {4, 5, 6, 7}, {2, 3, 4, 5}, {2}, {3, 5, 7, 9, 11}, {8, 9, 10, 11}} {
			w1, c1 := SuggestCPUs(total, avoid)
			w2, c2 := SuggestOnTopology(flatCores(total), 0, 0, avoid)
			if w1 != w2 || !slices.Equal(c1, c2) {
				t.Errorf("%d CPUs avoiding %v: topology %d %v, flat %d %v", total, avoid, w2, c2, w1, c1)
			}
			if got, want := ReservedOnTopology(flatCores(total)), min(ReservedCPUs(total), total); len(got) != want || (want > 0 && got[0] != 0) {
				t.Errorf("%d CPUs: reserved %v", total, got)
			}
		}
	}
}

func TestSuggestOnTopology(t *testing.T) {
	cases := []struct {
		name  string
		cores []TopoCore
		node  int
		want  int
		avoid []int
		w     int
		cpus  []int
	}{
		// 40 threads: 10 kept, i.e. the 5 cores of CPUs 0-4 with siblings 20-24.
		{"xeon, NIC on node 0", xeonCores(), 0, 0, nil, 4, []int{6, 8, 10, 12}},
		{"xeon, NIC on node 1", xeonCores(), 1, 0, nil, 4, []int{5, 7, 9, 11}},
		{"xeon, no NIC node", xeonCores(), -1, 0, nil, 4, []int{6, 8, 10, 12}},
		{"xeon, node 0, UPF there", xeonCores(), 0, 0, []int{6, 8, 10, 12}, 4, []int{14, 16, 18, 5}},
		{"xeon, a sibling counts as the core", xeonCores(), 0, 2, []int{26}, 2, []int{8, 10}},
		{"xeon, eight workers", xeonCores(), 1, 8, nil, 8, []int{5, 7, 9, 11, 13, 15, 17, 19}},
		// 128 threads: 32 kept, the 16 cores of nodes 0 and 1 (CPUs 0-15, 64-79).
		{"amd, NIC on node 5", amdCores(), 5, 0, nil, 4, []int{40, 41, 42, 43}},
		{"amd, no preference", amdCores(), -1, 0, nil, 4, []int{16, 17, 18, 19}},
		{"amd, NIC on a kept node", amdCores(), 0, 0, nil, 4, []int{16, 17, 18, 19}},
		{"one CPU", flatCores(1), 0, 0, nil, 0, nil},
		{"two cores of two threads", []TopoCore{{0, []int{0, 2}}, {0, []int{1, 3}}}, 0, 0, nil, 1, []int{1}},
		{"every core taken", xeonCores(), 0, 0, []int{5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19}, 0, nil},
	}
	for _, c := range cases {
		w, cpus := SuggestOnTopology(c.cores, c.node, c.want, c.avoid)
		if w != c.w || !slices.Equal(cpus, c.cpus) {
			t.Errorf("%s: %d %v, want %d %v", c.name, w, cpus, c.w, c.cpus)
		}
	}
}

func TestReservedOnTopology(t *testing.T) {
	if got := ReservedOnTopology(xeonCores()); !slices.Equal(got, []int{0, 1, 2, 3, 4, 20, 21, 22, 23, 24}) {
		t.Errorf("xeon: %v", got)
	}
	if got := ReservedOnTopology(amdCores()); len(got) != 32 || got[15] != 15 || got[16] != 64 {
		t.Errorf("amd: %v", got)
	}
	if got := ReservedOnTopology(nil); len(got) != 0 {
		t.Errorf("none: %v", got)
	}
}

func TestSuggestLayout(t *testing.T) {
	uw, uc, sw, sc := SuggestLayout(flatCores(12), LayoutWant{On: true, Node: -1}, LayoutWant{On: true, Node: -1}, nil)
	if uw != 4 || !slices.Equal(uc, []int{2, 3, 4, 5}) || sw != 4 || !slices.Equal(sc, []int{6, 7, 8, 9}) {
		t.Errorf("12 CPUs: %d %v / %d %v", uw, uc, sw, sc)
	}
	// 5G only: no SGW-U.
	_, _, sw, sc = SuggestLayout(flatCores(12), LayoutWant{On: true, Node: -1}, LayoutWant{}, nil)
	if sw != 0 || sc != nil {
		t.Errorf("5G: %d %v", sw, sc)
	}
	// Both NICs on node 1 of the Xeon pair: the UPF gets node 1's first
	// free cores, the SGW-U the next ones, and both leave the control
	// plane's pinned CPUs alone.
	uw, uc, sw, sc = SuggestLayout(xeonCores(), LayoutWant{On: true, Node: 1, Workers: 2}, LayoutWant{On: true, Node: 1, Workers: 2}, []int{5})
	if uw != 2 || !slices.Equal(uc, []int{7, 9}) || sw != 2 || !slices.Equal(sc, []int{11, 13}) {
		t.Errorf("xeon: %d %v / %d %v", uw, uc, sw, sc)
	}
}
