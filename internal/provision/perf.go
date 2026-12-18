package provision

import (
	"context"
	"reflect"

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
	st, changed := followPerformance(st, nf, perf)
	if !changed {
		return
	}
	if err := p.save(ctx, st); err != nil {
		p.log.Warn("core: follow the "+nf+" file in the plan", "err", err)
		return
	}
	p.log.Info("core: the plan follows the "+nf+" performance block of its file", "backend", perf.Backend)
}

// followPerformance sets the plan's (draft and in force) performance fields
// of nf to the file's block; changed says whether anything differed.
func followPerformance(st stored, nf string, perf core.Performance) (stored, bool) {
	before := st
	before.Site = st.Site.Clone()
	core.ApplyPerformance(&st.Site, nf, perf)
	if st.Applied != nil {
		a := st.Applied.Clone()
		core.ApplyPerformance(&a, nf, perf)
		st.Applied = &a
	}
	return st, !reflect.DeepEqual(before.Site, st.Site) || !reflect.DeepEqual(before.Applied, st.Applied)
}

// CPUSuggestion is a worker count and CPU list for a native SGW-U or UPF.
type CPUSuggestion struct {
	CPUs        int   `json:"cpus" doc:"This host's CPU count (0: unknown)"`
	Reserved    int   `json:"reserved" doc:"The first CPUs kept free for the control plane and the rest of the host"`
	Workers     int   `json:"workers" doc:"Suggested workers (0: no CPU is free)"`
	CPUAffinity []int `json:"cpu_affinity" doc:"Suggested CPU list, one per worker, avoiding the reserved CPUs and the avoid list"`
}

// SuggestCPUs works out a CPU list for a native data plane on this host,
// leaving out avoid (the other function's pinned CPUs).
func (p *Provisioner) SuggestCPUs(ctx context.Context, avoid []int) (*CPUSuggestion, error) {
	h, err := p.HostFacts(ctx)
	if err != nil {
		return nil, err
	}
	s := &CPUSuggestion{CPUs: h.CPUs, CPUAffinity: []int{}}
	if h.CPUs <= 0 {
		return s, nil
	}
	s.Reserved = core.ReservedCPUs(h.CPUs)
	w, c := core.SuggestCPUs(h.CPUs, avoid)
	s.Workers = w
	if c != nil {
		s.CPUAffinity = c
	}
	return s, nil
}
