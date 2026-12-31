package core

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/goccy/go-yaml"
)

// The performance block of sgwu.yaml and upf.yaml (EasyCore-gOpen5GS): the SGW-U and
// UPF data-plane backend, read back from a file so the file page can apply the
// core plan's rules to a hand edit and the plan can follow the file.

// Performance is the performance: block of an NF's file.
type Performance struct {
	Backend        string
	Workers        int
	CPUAffinity    []int
	N6Steering     string // upf only
	ReceiveBatch   int
	TransmitBatch  int
	ReceiveBuffer  int // GTP-U socket buffer in bytes; 0: the kernel default
	TransmitBuffer int
}

// Native reports whether the block selects the native backend.
func (p Performance) Native() bool { return p.Backend == UPFNative }

type perfDoc struct {
	Backend        string `yaml:"backend"`
	Workers        int    `yaml:"workers"`
	CPUAffinity    []int  `yaml:"cpu_affinity"`
	N6Steering     string `yaml:"n6_steering"`
	ReceiveBatch   int    `yaml:"receive_batch"`
	TransmitBatch  int    `yaml:"transmit_batch"`
	ReceiveBuffer  int    `yaml:"receive_buffer"`
	TransmitBuffer int    `yaml:"transmit_buffer"`
}

// ParsePerformance reads the performance block of the "sgwu" or "upf" file
// content. A missing block is the socket backend. The content may hold
// secret placeholders: they are plain strings to this parser.
func ParsePerformance(nf, content string) (Performance, error) {
	var doc map[string]struct {
		Performance *perfDoc `yaml:"performance"`
	}
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return Performance{}, fmt.Errorf("%s: %w", nf, err)
	}
	pd := doc[nf].Performance
	if pd == nil {
		return Performance{Backend: UPFSocket, N6Steering: N6Fixed}, nil
	}
	p := Performance{Backend: pd.Backend, Workers: pd.Workers, CPUAffinity: pd.CPUAffinity, N6Steering: pd.N6Steering,
		ReceiveBatch: pd.ReceiveBatch, TransmitBatch: pd.TransmitBatch, ReceiveBuffer: pd.ReceiveBuffer, TransmitBuffer: pd.TransmitBuffer}
	if p.Backend == "" {
		p.Backend = UPFSocket
	}
	if p.N6Steering == "" {
		p.N6Steering = N6Fixed
	}
	return p, nil
}

// ApplyPerformance sets the plan's UPF or SGW-U performance fields to the
// file's. With the socket backend only the backend and the GTP-U buffers
// change (the buffers apply to both backends): the other fields are kept in
// the plan for a later switch back.
func ApplyPerformance(s *Site, nf string, p Performance) {
	switch nf {
	case "upf":
		s.UPF.Backend = p.Backend
		s.UPF.ReceiveBuffer, s.UPF.TransmitBuffer = p.ReceiveBuffer, p.TransmitBuffer
		if p.Native() {
			s.UPF.Workers, s.UPF.CPUAffinity, s.UPF.N6Steering = p.Workers, slices.Clone(p.CPUAffinity), p.N6Steering
			s.UPF.ReceiveBatch, s.UPF.TransmitBatch = p.ReceiveBatch, p.TransmitBatch
		}
	case "sgwu":
		s.SGWU.Backend = p.Backend
		s.SGWU.ReceiveBuffer, s.SGWU.TransmitBuffer = p.ReceiveBuffer, p.TransmitBuffer
		if p.Native() {
			s.SGWU.Workers, s.SGWU.CPUAffinity = p.Workers, slices.Clone(p.CPUAffinity)
			s.SGWU.ReceiveBatch, s.SGWU.TransmitBatch = p.ReceiveBatch, p.TransmitBatch
		}
	}
}

// PerformanceProblems runs the core plan's rules (validateUPF / validateSGWU)
// on a file's performance block: site is the plan, whose other function and
// core type the rules use, with the file's block in place of its own.
func PerformanceProblems(site Site, nf string, p Performance, h HostFacts) []Problem {
	s := site.Clone()
	ApplyPerformance(&s, nf, p)
	var pr problems
	switch nf {
	case "upf":
		validateUPF(&pr, s, h)
	case "sgwu":
		validateSGWU(&pr, s, h)
	}
	return append([]Problem{}, pr...)
}

var reIgnoredKey = regexp.MustCompile(`^(\s+)(workers|cpu_affinity):`)

// RemoveIgnoredPerformance drops the workers and cpu_affinity lines (and the
// list items under a block-style cpu_affinity) from the file's performance
// block: the socket backend ignores them.
func RemoveIgnoredPerformance(content string) string {
	lines := strings.SplitAfter(content, "\n")
	var out []string
	skipIndent := -1
	for _, l := range lines {
		if skipIndent >= 0 {
			t := strings.TrimLeft(l, " ")
			if strings.HasPrefix(t, "- ") || strings.TrimSpace(t) == "-" {
				if len(l)-len(t) >= skipIndent {
					continue
				}
			}
			skipIndent = -1
		}
		if m := reIgnoredKey.FindStringSubmatch(l); m != nil {
			skipIndent = len(m[1])
			continue
		}
		out = append(out, l)
	}
	return strings.Join(out, "")
}

// HasIgnoredPerformance reports whether the content has workers or
// cpu_affinity lines RemoveIgnoredPerformance would drop.
func HasIgnoredPerformance(content string) bool {
	return RemoveIgnoredPerformance(content) != content
}

// ReservedCPUs is how many of the first CPUs stay free for the control
// plane and the rest of the host: CPU 0-1 on small hosts, about a quarter
// on large ones.
func ReservedCPUs(total int) int {
	if total < 16 {
		return 2
	}
	return total / 4
}

// SuggestCPUs proposes a worker count and CPU list for a native data plane
// on a host with total CPUs, skipping the first CPUs kept for the control
// plane and the CPUs avoid lists (the other function's pinned workers).
// Up to four workers; the first free run of that many neighbouring CPUs,
// else the lowest free ones. It returns nothing when no CPU is free.
func SuggestCPUs(total int, avoid []int) (workers int, cpus []int) {
	res := ReservedCPUs(total)
	taken := map[int]bool{}
	for _, c := range avoid {
		taken[c] = true
	}
	var free []int
	for c := res; c < total; c++ {
		if !taken[c] {
			free = append(free, c)
		}
	}
	if len(free) == 0 {
		return 0, nil
	}
	want := min(4, len(free))
	// Runs of neighbouring free CPUs.
	var runs [][]int
	for _, c := range free {
		if n := len(runs); n > 0 && runs[n-1][len(runs[n-1])-1] == c-1 {
			runs[n-1] = append(runs[n-1], c)
		} else {
			runs = append(runs, []int{c})
		}
	}
	for _, r := range runs {
		if len(r) >= want {
			return want, slices.Clone(r[:want])
		}
	}
	cpus = slices.Clone(free[:want])
	sort.Ints(cpus)
	return want, cpus
}

// TopoCore is one physical core for the topology-aware suggestion: its
// online logical CPUs (SMT threads) and its NUMA node.
type TopoCore struct {
	Node int
	CPUs []int
}

// byFirstCPU returns the cores with at least one CPU, each with its CPUs
// sorted, ordered by their lowest CPU number.
func byFirstCPU(cores []TopoCore) []TopoCore {
	out := make([]TopoCore, 0, len(cores))
	for _, c := range cores {
		if len(c.CPUs) == 0 {
			continue
		}
		cpus := slices.Clone(c.CPUs)
		slices.Sort(cpus)
		out = append(out, TopoCore{Node: c.Node, CPUs: cpus})
	}
	slices.SortFunc(out, func(a, b TopoCore) int { return a.CPUs[0] - b.CPUs[0] })
	return out
}

// reservedCores is how many of the cores (ordered by their lowest CPU) the
// control plane keeps: enough whole cores to hold ReservedCPUs of the
// host's logical CPUs, so CPU 0's core and its SMT siblings are always kept.
func reservedCores(cores []TopoCore) int {
	total := 0
	for _, c := range cores {
		total += len(c.CPUs)
	}
	want, n, got := ReservedCPUs(total), 0, 0
	for _, c := range cores {
		if got >= want {
			break
		}
		got += len(c.CPUs)
		n++
	}
	return n
}

// ReservedOnTopology is the CPUs kept free for the control plane and the
// rest of the host: every thread of the first physical cores (counted from
// CPU 0's) that hold ReservedCPUs of the host's logical CPUs. On a host
// without SMT it is the same as the first ReservedCPUs CPUs.
func ReservedOnTopology(cores []TopoCore) []int {
	cs := byFirstCPU(cores)
	var out []int
	for _, c := range cs[:reservedCores(cs)] {
		out = append(out, c.CPUs...)
	}
	slices.Sort(out)
	return out
}

// SuggestOnTopology proposes a worker count and CPU list for a native data
// plane on a host with these physical cores: one worker per physical core
// (its lowest thread), never on the cores kept for the control plane
// (ReservedOnTopology) nor on a core that holds a CPU of avoid (the other
// function's workers, CPUs the control plane is pinned to). Cores on node
// (the NUMA node of the function's NIC; -1: no preference) come first, then
// the other nodes by id. want is the worker count (0: up to four); fewer
// when fewer cores are free. Like SuggestCPUs it takes the first run of
// neighbouring free cores when there is one, else the first free ones. It
// returns nothing when no core is free.
func SuggestOnTopology(cores []TopoCore, node, want int, avoid []int) (workers int, cpus []int) {
	cs := byFirstCPU(cores)
	cs = cs[reservedCores(cs):]
	slices.SortStableFunc(cs, func(a, b TopoCore) int {
		ra, rb := a.Node != node, b.Node != node
		switch {
		case ra != rb && !ra:
			return -1
		case ra != rb:
			return 1
		}
		return a.Node - b.Node
	})
	taken := make([]bool, len(cs))
	free := 0
	for i, c := range cs {
		taken[i] = slices.ContainsFunc(c.CPUs, func(x int) bool { return slices.Contains(avoid, x) })
		if !taken[i] {
			free++
		}
	}
	if free == 0 {
		return 0, nil
	}
	if want <= 0 {
		want = 4
	}
	want = min(want, free, 32)
	// The first run of want neighbouring free cores (neighbours in the
	// order above, so the run never jumps over the other function).
	for i := 0; i+want <= len(cs); i++ {
		if !slices.Contains(taken[i:i+want], true) {
			for _, c := range cs[i : i+want] {
				cpus = append(cpus, c.CPUs[0])
			}
			return want, cpus
		}
	}
	for i, c := range cs {
		if !taken[i] && len(cpus) < want {
			cpus = append(cpus, c.CPUs[0])
		}
	}
	return want, cpus
}

// LayoutWant is one function's part of SuggestLayout.
type LayoutWant struct {
	On      bool // the function runs (the SGW-U only with 4G)
	Node    int  // NUMA node of its NIC; -1: none
	Workers int  // 0: up to four
}

// SuggestLayout proposes both functions' workers together: the UPF first,
// then the SGW-U on other cores. avoid is left out for both (CPUs the
// control plane is pinned to).
func SuggestLayout(cores []TopoCore, upf, sgwu LayoutWant, avoid []int) (upfWorkers int, upfCPUs []int, sgwuWorkers int, sgwuCPUs []int) {
	if upf.On {
		upfWorkers, upfCPUs = SuggestOnTopology(cores, upf.Node, upf.Workers, avoid)
	}
	if sgwu.On {
		sgwuWorkers, sgwuCPUs = SuggestOnTopology(cores, sgwu.Node, sgwu.Workers, append(slices.Clone(avoid), upfCPUs...))
	}
	return
}

// perfSpan finds the performance: block of the "sgwu" or "upf" file as line
// indexes [from, to): the key line and the more deeply indented lines below
// it. found is false without a block.
func perfSpan(lines []string) (from, to int, found bool) {
	indent := func(l string) int { return len(l) - len(strings.TrimLeft(l, " ")) }
	for i, l := range lines {
		if strings.TrimSpace(l) != "performance:" {
			continue
		}
		in := indent(l)
		end := i + 1
		for j := i + 1; j < len(lines); j++ {
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			if indent(lines[j]) <= in {
				break
			}
			end = j + 1
		}
		return i, end, true
	}
	return 0, 0, false
}

// WithPerformanceBlockOf returns content with its performance: block
// replaced by the one of from (removed when from has none; added under the
// "nf:" key when content has none). Nothing else changes.
func WithPerformanceBlockOf(content, from, nf string) string {
	cl := strings.SplitAfter(content, "\n")
	fl := strings.SplitAfter(from, "\n")
	cf, ct, cok := perfSpan(cl)
	ff, ft, fok := perfSpan(fl)
	switch {
	case cok && fok:
		return strings.Join(cl[:cf], "") + strings.Join(fl[ff:ft], "") + strings.Join(cl[ct:], "")
	case cok:
		return strings.Join(cl[:cf], "") + strings.Join(cl[ct:], "")
	case fok:
		for i, l := range cl {
			if strings.TrimRight(l, "\r\n") == nf+":" {
				return strings.Join(cl[:i+1], "") + strings.Join(fl[ff:ft], "") + strings.Join(cl[i+1:], "")
			}
		}
	}
	return content
}
