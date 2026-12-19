package core

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/goccy/go-yaml"
)

// The performance block of sgwu.yaml and upf.yaml (Globex5GS): the SGW-U and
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
