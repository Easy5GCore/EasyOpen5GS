package provision

import (
	"context"
	"fmt"
	"reflect"
	"slices"

	"github.com/Easy5GCore/EasyOpen5GS/internal/configengine"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

// The core plan and the files of the SGW-U and UPF agree on the data plane:
// a file page's review applies the plan's rules to the performance block
// (FileNotes), and a change of the block through the file page or by hand
// updates the plan's sgwu/upf fields (FileChanged), so the Core page shows
// what runs and the next deployment doesn't fight it.

// perfNF is "sgwu" or "upf" for the component's main file, else "".
func perfNF(component, path string) string {
	switch {
	case component == "sgwu" && path == configengine.Open5GSConfDir+"/sgwu.yaml":
		return "sgwu"
	case component == "upf" && path == configengine.Open5GSConfDir+"/upf.yaml":
		return "upf"
	}
	return ""
}

// FileNotes implements configengine.FileObserver: the plan's UPF / SGW-U
// rules on the performance block of the content under review.
func (p *Provisioner) FileNotes(ctx context.Context, component, path, content string) []configengine.FileNote {
	nf := perfNF(component, path)
	if nf == "" {
		return nil
	}
	perf, err := core.ParsePerformance(nf, content)
	if err != nil {
		return nil // the native validator reports a file that doesn't parse
	}
	st, _, err := p.load(ctx)
	if err != nil {
		return nil
	}
	h, err := p.HostFacts(ctx)
	if err != nil {
		return nil
	}
	return perfNotes(st.Site, h, nf, path, content, perf)
}

// perfNotes are the findings about the performance block of content (parsed
// as perf) against the plan site on host h.
func perfNotes(site core.Site, h core.HostFacts, nf, path, content string, perf core.Performance) []configengine.FileNote {
	var notes []configengine.FileNote
	for _, pr := range core.PerformanceProblems(site, nf, perf, h) {
		notes = append(notes, configengine.FileNote{Path: path, Field: pr.Field, Severity: pr.Severity, Message: pr.Message})
	}
	if !perf.Native() && core.HasIgnoredPerformance(content) {
		name := map[string]string{"sgwu": "SGW-U", "upf": "UPF"}[nf]
		notes = append(notes, configengine.FileNote{Path: path, Field: nf + ".backend", Severity: "warning",
			Message:    "With the socket backend the " + name + " runs one thread: workers and cpu_affinity are ignored.",
			FixLabel:   "Remove workers and cpu_affinity",
			FixContent: core.RemoveIgnoredPerformance(content)})
	}
	return notes
}

// FileChanged implements configengine.FileObserver: the plan's sgwu/upf
// performance fields (draft and in force) follow the file's block. Nothing
// else of the plan is touched.
func (p *Provisioner) FileChanged(ctx context.Context, component, path, content string) {
	p.nfFileChanged(path)
	nf := perfNF(component, path)
	if nf == "" {
		return
	}
	perf, err := core.ParsePerformance(nf, content)
	if err != nil {
		return
	}
	st, ok, err := p.load(ctx)
	if err != nil || !ok {
		return // no core plan saved yet: nothing to follow
	}
	st, _, changed := followPerformance(st, nf, perf)
	if !changed {
		return
	}
	if err := p.save(ctx, st); err != nil {
		p.log.Warn("core: follow the "+nf+" file in the plan", "err", err)
		return
	}
	p.log.Info("core: the plan follows the "+nf+" performance block of its file", "backend", perf.Backend)
}

// followPerformance makes the plan follow the file's performance block.
//
// Only a block that differs from the plan in force is a change to follow:
// a file touched elsewhere (a comment, another key) leaves the plan, and so
// the saved draft, alone. When it does differ, the plan in force takes the
// block, and so does the draft, field by field: a draft value equal to the
// one in force follows silently, but a draft value the operator changed
// since the last deployment is replaced too (the file changed after the
// draft was saved), and each such field is returned as a note naming the old
// and the new value, for the review to show. Without a plan in force the
// draft alone follows. changed says whether the plan was touched.
func followPerformance(st stored, nf string, perf core.Performance) (stored, []FollowNote, bool) {
	if st.Applied != nil {
		inForce := st.Applied.Clone()
		core.ApplyPerformance(&inForce, nf, perf)
		if reflect.DeepEqual(inForce, *st.Applied) {
			return st, nil, false // the file says what is in force already
		}
	}
	before := st
	before.Site = st.Site.Clone()
	var notes []FollowNote
	draft := st.Site.Clone()
	core.ApplyPerformance(&draft, nf, perf)
	if st.Applied != nil {
		was, now, old := perfFields(nf, st.Applied), perfFields(nf, &draft), perfFields(nf, &st.Site)
		for i := range now {
			if old[i].value != was[i].value && old[i].value != now[i].value {
				notes = append(notes, FollowNote{Field: now[i].field, Message: fmt.Sprintf(
					"Your draft sets %s to %s, but %s was edited by hand afterwards and the plan followed it: the draft now has %s.",
					now[i].field, old[i].value, "/etc/open5gs/"+nf+".yaml", now[i].value)})
			}
		}
		a := st.Applied.Clone()
		core.ApplyPerformance(&a, nf, perf)
		st.Applied = &a
	}
	st.Site = draft
	st.FollowNotes = append(slices.Clone(st.FollowNotes), notes...)
	return st, notes, !reflect.DeepEqual(before, st)
}

type perfField struct{ field, value string }

// perfFields lists nf's data-plane fields of s, in a fixed order.
func perfFields(nf string, s *core.Site) []perfField {
	var f []perfField
	add := func(name string, v any) { f = append(f, perfField{nf + "." + name, fmt.Sprint(v)}) }
	switch nf {
	case "upf":
		u := s.UPF
		add("backend", u.Backend)
		add("workers", u.Workers)
		add("cpu_affinity", u.CPUAffinity)
		add("n6_steering", u.N6Steering)
		add("receive_batch", u.ReceiveBatch)
		add("transmit_batch", u.TransmitBatch)
		add("receive_buffer", u.ReceiveBuffer)
		add("transmit_buffer", u.TransmitBuffer)
	case "sgwu":
		u := s.SGWU
		add("backend", u.Backend)
		add("workers", u.Workers)
		add("cpu_affinity", u.CPUAffinity)
		add("receive_batch", u.ReceiveBatch)
		add("transmit_batch", u.TransmitBatch)
		add("receive_buffer", u.ReceiveBuffer)
		add("transmit_buffer", u.TransmitBuffer)
	}
	return f
}

// CPUSuggestion is a worker count and CPU list for a native SGW-U or UPF.
type CPUSuggestion struct {
	CPUs        int   `json:"cpus" doc:"This host's CPU count (0: unknown)"`
	Reserved    int   `json:"reserved" doc:"How many CPUs are kept free for the control plane and the rest of the host (reserved_cpus lists them)"`
	Workers     int   `json:"workers" doc:"Suggested workers (0: no CPU is free)"`
	CPUAffinity []int `json:"cpu_affinity" doc:"Suggested CPU list, one per worker, avoiding the reserved CPUs and the avoid list"`
	// The topology-aware parts.
	ReservedCPUs []int     `json:"reserved_cpus" doc:"The CPUs kept free for the control plane and the rest of the host: every thread of the first physical cores, counted from CPU 0's (without SMT: CPU 0 to reserved-1)"`
	Topology     bool      `json:"topology" doc:"The suggestion used this host's physical cores and NUMA nodes (one worker per physical core, the NIC's node first); false: CPU numbers only"`
	NUMANode     int       `json:"numa_node" doc:"The NUMA node preferred for nf, its NIC's; -1: no preference (one node, or the NIC's node is unknown)"`
	Layout       CPULayout `json:"layout" doc:"Both functions placed together from scratch (the UPF first, then the SGW-U on other cores), ignoring avoid: what Use suggested layout applies"`
}

// CPULayout is a suggestion for both data-plane functions.
type CPULayout struct {
	UPF  FnCPUs `json:"upf"`
	SGWU FnCPUs `json:"sgwu" doc:"Workers 0 and no CPUs when the draft has no 4G"`
}

// FnCPUs is one function's part of a CPULayout.
type FnCPUs struct {
	Workers     int   `json:"workers"`
	CPUAffinity []int `json:"cpu_affinity"`
	NUMANode    int   `json:"numa_node" doc:"Its NIC's NUMA node, preferred (-1: none)"`
}

// CPUSuggestRequest is what GET /core/cpu-suggestion asks.
type CPUSuggestRequest struct {
	Avoid []int  // the other function's pinned CPUs
	NF    string // "upf" (default) or "sgwu": whose NIC's NUMA node comes first
	// Workers is the worker count wanted for nf (0: up to four); UPFWorkers
	// and SGWUWorkers the same for the layout.
	Workers, UPFWorkers, SGWUWorkers int
}

// SuggestCPUs works out a CPU list for a native data plane on this host,
// leaving out req.Avoid (the other function's pinned CPUs). With f (this
// host's cores, NUMA nodes and NICs) it places one worker per physical core
// on the NIC's node first and leaves out the CPUs the control plane is
// pinned to; without, it uses the CPU count only.
func (p *Provisioner) SuggestCPUs(ctx context.Context, req CPUSuggestRequest, f *CPUFacts) (*CPUSuggestion, error) {
	h, err := p.HostFacts(ctx)
	if err != nil {
		return nil, err
	}
	with4G := true
	if st, ok, err := p.load(ctx); err == nil && ok {
		with4G = core.Has4G(st.Site.CoreType)
	}
	return suggestCPUs(h.CPUs, req, f, with4G), nil
}

// suggestCPUs is SuggestCPUs on a host with cpus CPUs.
func suggestCPUs(cpus int, req CPUSuggestRequest, f *CPUFacts, with4G bool) *CPUSuggestion {
	s := &CPUSuggestion{CPUs: cpus, CPUAffinity: []int{}, ReservedCPUs: []int{}, NUMANode: -1,
		Layout: CPULayout{UPF: FnCPUs{CPUAffinity: []int{}, NUMANode: -1}, SGWU: FnCPUs{CPUAffinity: []int{}, NUMANode: -1}}}
	if f != nil && len(f.Cores) == 0 {
		f = nil
	}
	if cpus <= 0 && f == nil {
		return s
	}
	s.ReservedCPUs = ReservedFor(f, cpus)
	s.Reserved = len(s.ReservedCPUs)
	fill := func(dst *[]int, src []int) {
		if src != nil {
			*dst = src
		}
	}
	if f == nil {
		w, c := core.SuggestCPUs(cpus, req.Avoid)
		s.Workers = w
		fill(&s.CPUAffinity, c)
		uw, uc := core.SuggestCPUs(cpus, nil)
		s.Layout.UPF.Workers = uw
		fill(&s.Layout.UPF.CPUAffinity, uc)
		if with4G {
			sw, sc := core.SuggestCPUs(cpus, uc)
			s.Layout.SGWU.Workers = sw
			fill(&s.Layout.SGWU.CPUAffinity, sc)
		}
		return s
	}
	s.Topology = true
	s.NUMANode = f.UPFNode
	if req.NF == "sgwu" {
		s.NUMANode = f.SGWUNode
	}
	w, c := core.SuggestOnTopology(f.Cores, s.NUMANode, req.Workers, append(slices.Clone(req.Avoid), f.ControlPinned...))
	s.Workers = w
	fill(&s.CPUAffinity, c)
	uw, uc, sw, sc := core.SuggestLayout(f.Cores,
		core.LayoutWant{On: true, Node: f.UPFNode, Workers: req.UPFWorkers},
		core.LayoutWant{On: with4G, Node: f.SGWUNode, Workers: req.SGWUWorkers}, f.ControlPinned)
	s.Layout.UPF = FnCPUs{Workers: uw, CPUAffinity: []int{}, NUMANode: f.UPFNode}
	fill(&s.Layout.UPF.CPUAffinity, uc)
	s.Layout.SGWU = FnCPUs{Workers: sw, CPUAffinity: []int{}, NUMANode: f.SGWUNode}
	fill(&s.Layout.SGWU.CPUAffinity, sc)
	return s
}
