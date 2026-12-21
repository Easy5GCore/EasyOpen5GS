package provision

import (
	"context"
	"slices"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/cputopo"
)

// The System page's CPU & NUMA view and the topology-aware CPU suggestion:
// which host interfaces the user plane uses (from the core plan) and what
// the suggestion knows about this host's cores, NUMA nodes and NICs.

// DataPlaneIfs names the host interfaces the user plane uses.
type DataPlaneIfs struct {
	S1U  string `json:"s1u" doc:"Where the eNodeBs' user plane (S1-U, to the SGW-U) arrives; empty without 4G"`
	N3   string `json:"n3" doc:"Where the gNodeBs' user plane (N3, to the UPF) arrives; empty without 5G"`
	N6   string `json:"n6" doc:"The data networks' egress: the UE NAT interface, else the default route's"`
	Plan string `json:"plan" enum:"applied,draft,none" doc:"The plan they come from: the plan in force, the draft before the first deployment, or none saved yet"`
}

// dataPlaneIfs reads the user plane's interfaces from a plan: the RAN side
// is L3's transit interface, L2's per-function interface, or L2's S1-U and
// N3 bindings; N6 is the NAT interface, else the default route's.
func dataPlaneIfs(s core.Site, h core.HostFacts) DataPlaneIfs {
	var s1u, n3 string
	switch {
	case s.Network.Mode == core.ModeL3 && s.Network.L3 != nil:
		s1u, n3 = s.Network.L3.TransitInterface, s.Network.L3.TransitInterface
	case s.Network.Mode == core.ModeL2 && s.Network.L2 != nil && s.Network.L2.PerNF != nil:
		s1u, n3 = s.Network.L2.PerNF.Interface, s.Network.L2.PerNF.Interface
	case s.Network.Mode == core.ModeL2 && s.Network.L2 != nil:
		if b := s.Network.L2.S1U; b != nil {
			s1u = b.Interface
		}
		if b := s.Network.L2.N3; b != nil {
			n3 = b.Interface
		}
	}
	out := DataPlaneIfs{N6: s.Network.NATInterface}
	if out.N6 == "" {
		out.N6 = h.DefaultInterface
	}
	if core.Has4G(s.CoreType) {
		out.S1U = s1u
	}
	if core.Has5G(s.CoreType) {
		out.N3 = n3
	}
	return out
}

// DataPlaneInterfaces names the interfaces of the plan in force (the draft
// before the first deployment).
func (p *Provisioner) DataPlaneInterfaces(ctx context.Context) (DataPlaneIfs, error) {
	st, ok, err := p.load(ctx)
	if err != nil {
		return DataPlaneIfs{}, err
	}
	if !ok {
		return DataPlaneIfs{Plan: "none"}, nil
	}
	h, _ := p.HostFacts(ctx) // without the agent N6 may stay empty
	site, plan := st.Site, "draft"
	if st.Applied != nil && st.Deployed {
		site, plan = *st.Applied, "applied"
	}
	out := dataPlaneIfs(site, h)
	out.Plan = plan
	return out, nil
}

// CPUFacts is what the topology-aware suggestion knows about this host.
type CPUFacts struct {
	Cores []core.TopoCore
	// UPFNode and SGWUNode are the NUMA nodes of the functions' NICs (-1:
	// unknown, or one node only).
	UPFNode, SGWUNode int
	// ControlPinned is the CPUs the control-plane functions and MongoDB are
	// restricted to, when any is (empty: they may run anywhere).
	ControlPinned []int
}

// AnnotateNICs sets each NIC's roles (s1u, n3, n6) from the plan's interfaces.
func AnnotateNICs(nics []cputopo.NIC, ifs DataPlaneIfs) {
	for i := range nics {
		roles := []string{}
		for _, r := range []struct{ role, name string }{{"s1u", ifs.S1U}, {"n3", ifs.N3}, {"n6", ifs.N6}} {
			if r.name != "" && nics[i].Name == r.name {
				roles = append(roles, r.role)
			}
		}
		nics[i].Roles = roles
	}
}

// CPUFactsFrom works out the suggestion's facts from a CPU snapshot and the
// plan's interfaces.
func CPUFactsFrom(snap cputopo.Snapshot, ifs DataPlaneIfs) CPUFacts {
	f := CPUFacts{UPFNode: -1, SGWUNode: -1, ControlPinned: ControlPinned(snap)}
	for _, s := range snap.Topology.Sockets {
		for _, n := range s.Nodes {
			for _, c := range n.Cores {
				f.Cores = append(f.Cores, core.TopoCore{Node: n.Node, CPUs: slices.Clone(c.CPUs)})
			}
		}
	}
	if len(snap.Topology.Nodes) < 2 {
		return f // one node: no preference
	}
	node := func(name string) int {
		for _, n := range snap.NICs {
			if name != "" && n.Name == name {
				return n.Node
			}
		}
		return -1
	}
	// The UPF meets the gNodeBs on N3; with 4G only, its traffic comes
	// from the SGW-U on this host and leaves on N6.
	if f.UPFNode = node(ifs.N3); f.UPFNode < 0 {
		f.UPFNode = node(ifs.N6)
	}
	f.SGWUNode = node(ifs.S1U)
	return f
}

// ControlPinned is the CPUs the control-plane functions and MongoDB are
// restricted to, when any of them is: their allowed CPUs when those are
// fewer than the online CPUs. Empty when they may run on any CPU.
func ControlPinned(snap cputopo.Snapshot) []int {
	online := len(snap.Topology.Online)
	set := map[int]bool{}
	for _, t := range snap.Threads {
		if t.Role != cputopo.RoleControl && t.Role != cputopo.RoleDatabase {
			continue
		}
		if len(t.Allowed) == 0 || len(t.Allowed) >= online {
			continue
		}
		for _, c := range t.Allowed {
			set[c] = true
		}
	}
	out := []int{}
	for c := range set {
		out = append(out, c)
	}
	slices.Sort(out)
	return out
}

// ReservedFor is the CPUs kept free for the control plane on this host:
// whole physical cores when the topology is known, else the first CPUs.
func ReservedFor(f *CPUFacts, cpus int) []int {
	if f != nil && len(f.Cores) > 0 {
		return core.ReservedOnTopology(f.Cores)
	}
	out := []int{}
	for c := range min(core.ReservedCPUs(cpus), cpus) {
		out = append(out, c)
	}
	return out
}
