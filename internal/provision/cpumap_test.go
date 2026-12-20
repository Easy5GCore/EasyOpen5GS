package provision

import (
	"slices"
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/cputopo"
)

func TestDataPlaneIfs(t *testing.T) {
	h := core.HostFacts{DefaultInterface: "ens18"}
	l3 := core.Site{CoreType: core.CoreBoth, Network: core.Networking{Mode: core.ModeL3, L3: &core.L3{TransitInterface: "ens19"}}}
	if got := dataPlaneIfs(l3, h); got != (DataPlaneIfs{S1U: "ens19", N3: "ens19", N6: "ens18"}) {
		t.Errorf("l3: %+v", got)
	}
	l2 := core.Site{CoreType: core.Core4G, Network: core.Networking{Mode: core.ModeL2, NATInterface: "ens20",
		L2: &core.L2{S1U: &core.Binding{Interface: "ens19.253"}, N3: &core.Binding{Interface: "ens21"}}}}
	if got := dataPlaneIfs(l2, h); got != (DataPlaneIfs{S1U: "ens19.253", N6: "ens20"}) {
		t.Errorf("l2 4g: %+v", got)
	}
	l2.CoreType = core.Core5G
	if got := dataPlaneIfs(l2, h); got != (DataPlaneIfs{N3: "ens21", N6: "ens20"}) {
		t.Errorf("l2 5g: %+v", got)
	}
	per := core.Site{CoreType: core.CoreBoth, Network: core.Networking{Mode: core.ModeL2, L2: &core.L2{PerNF: &core.L2PerNF{Interface: "ens19"}}}}
	if got := dataPlaneIfs(per, h); got != (DataPlaneIfs{S1U: "ens19", N3: "ens19", N6: "ens18"}) {
		t.Errorf("per-nf: %+v", got)
	}
}

// twoNodeSnap is a Xeon pair (node 0 even CPUs, node 1 odd, siblings n and
// n+20) with the RAN NIC on node 1, the N6 NIC on node 0 and an AMF pinned
// to CPUs 0-1.
func twoNodeSnap() cputopo.Snapshot {
	var snap cputopo.Snapshot
	for s := range 2 {
		sn := cputopo.SocketNode{Node: s}
		for c := s; c < 20; c += 2 {
			sn.Cores = append(sn.Cores, cputopo.Core{CoreID: c / 2, CPUs: []int{c, c + 20}})
		}
		snap.Topology.Sockets = append(snap.Topology.Sockets, cputopo.Socket{ID: s, Nodes: []cputopo.SocketNode{sn}})
		snap.Topology.Nodes = append(snap.Topology.Nodes, cputopo.Node{ID: s})
	}
	for c := range 40 {
		snap.Topology.Online = append(snap.Topology.Online, c)
	}
	snap.NICs = []cputopo.NIC{{Name: "ens1f0", Node: 1}, {Name: "ens1f0.253", Via: "ens1f0", Node: 1}, {Name: "eno1", Node: 0}}
	snap.Threads = []cputopo.Thread{
		{Role: cputopo.RoleControl, NF: "amf", Allowed: []int{0, 1}},
		{Role: cputopo.RoleControl, NF: "smf", Allowed: snap.Topology.Online},
		{Role: cputopo.RoleUPFWorker, NF: "upf", Allowed: []int{7}},
	}
	return snap
}

func TestCPUFactsFrom(t *testing.T) {
	snap := twoNodeSnap()
	ifs := DataPlaneIfs{S1U: "ens1f0.253", N3: "ens1f0.253", N6: "eno1"}
	f := CPUFactsFrom(snap, ifs)
	if len(f.Cores) != 20 || f.UPFNode != 1 || f.SGWUNode != 1 || !slices.Equal(f.ControlPinned, []int{0, 1}) {
		t.Errorf("facts: %d cores, upf node %d, sgwu node %d, pinned %v", len(f.Cores), f.UPFNode, f.SGWUNode, f.ControlPinned)
	}
	// 4G only: the UPF follows its N6 NIC.
	f = CPUFactsFrom(snap, DataPlaneIfs{S1U: "ens1f0", N6: "eno1"})
	if f.UPFNode != 0 || f.SGWUNode != 1 {
		t.Errorf("4g: upf node %d, sgwu node %d", f.UPFNode, f.SGWUNode)
	}
	AnnotateNICs(snap.NICs, ifs)
	if !slices.Equal(snap.NICs[1].Roles, []string{"s1u", "n3"}) || !slices.Equal(snap.NICs[2].Roles, []string{"n6"}) || len(snap.NICs[0].Roles) != 0 {
		t.Errorf("roles: %+v", snap.NICs)
	}
}

func TestSuggestCPUsOnTopology(t *testing.T) {
	f := CPUFactsFrom(twoNodeSnap(), DataPlaneIfs{S1U: "ens1f0", N3: "ens1f0", N6: "eno1"})
	s := suggestCPUs(40, CPUSuggestRequest{NF: "sgwu", Avoid: []int{5, 7}}, &f, true)
	// Kept: the cores of CPUs 0-4 (and 20-24); node 1 first; the UPF's
	// cores 5 and 7 avoided.
	if !s.Topology || s.NUMANode != 1 || s.Workers != 4 || !slices.Equal(s.CPUAffinity, []int{9, 11, 13, 15}) || s.Reserved != 10 {
		t.Errorf("sgwu: %+v", s)
	}
	if !slices.Equal(s.Layout.UPF.CPUAffinity, []int{5, 7, 9, 11}) || !slices.Equal(s.Layout.SGWU.CPUAffinity, []int{13, 15, 17, 19}) {
		t.Errorf("layout: %+v", s.Layout)
	}
	// 5G only: no SGW-U in the layout.
	s = suggestCPUs(40, CPUSuggestRequest{UPFWorkers: 2}, &f, false)
	if s.Layout.SGWU.Workers != 0 || len(s.Layout.SGWU.CPUAffinity) != 0 || !slices.Equal(s.Layout.UPF.CPUAffinity, []int{5, 7}) {
		t.Errorf("5g layout: %+v", s.Layout)
	}
}

func TestSuggestCPUsWithoutTopology(t *testing.T) {
	s := suggestCPUs(12, CPUSuggestRequest{Avoid: []int{4, 5, 6, 7}}, nil, true)
	if s.Topology || s.Workers != 4 || !slices.Equal(s.CPUAffinity, []int{8, 9, 10, 11}) || !slices.Equal(s.ReservedCPUs, []int{0, 1}) {
		t.Errorf("flat: %+v", s)
	}
	if !slices.Equal(s.Layout.UPF.CPUAffinity, []int{2, 3, 4, 5}) || !slices.Equal(s.Layout.SGWU.CPUAffinity, []int{6, 7, 8, 9}) {
		t.Errorf("flat layout: %+v", s.Layout)
	}
	if s := suggestCPUs(0, CPUSuggestRequest{}, nil, true); s.Workers != 0 || s.CPUAffinity == nil || s.ReservedCPUs == nil {
		t.Errorf("unknown host: %+v", s)
	}
	if s := suggestCPUs(1, CPUSuggestRequest{}, nil, true); s.Workers != 0 || !slices.Equal(s.ReservedCPUs, []int{0}) {
		t.Errorf("one CPU: %+v", s)
	}
}
