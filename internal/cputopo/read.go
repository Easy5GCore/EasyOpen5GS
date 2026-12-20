package cputopo

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Reader reads the topology from /sys and /proc below Root. Production uses
// Root "/"; tests point it at a fake tree.
type Reader struct{ Root string }

func (r Reader) path(p string) string { return filepath.Join(r.Root, p) }

func (r Reader) readString(p string) (string, error) {
	b, err := os.ReadFile(r.path(p))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func (r Reader) readInt(p string) (int, error) {
	s, err := r.readString(p)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(s)
}

// ParseCPUList parses the kernel cpulist format ("0-3,8,10-11"). The result
// is ascending without duplicates and never nil.
func ParseCPUList(s string) ([]int, error) {
	s = strings.TrimSpace(s)
	out := []int{}
	if s == "" {
		return out, nil
	}
	seen := map[int]bool{}
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		lo, hi := part, part
		if i := strings.IndexByte(part, '-'); i >= 0 {
			lo, hi = strings.TrimSpace(part[:i]), strings.TrimSpace(part[i+1:])
		}
		a, err1 := strconv.Atoi(lo)
		b, err2 := strconv.Atoi(hi)
		if err1 != nil || err2 != nil || a < 0 || b < a || b-a > 1<<20 {
			return []int{}, &parseError{s}
		}
		for n := a; n <= b; n++ {
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	sort.Ints(out)
	return out, nil
}

type parseError struct{ s string }

func (e *parseError) Error() string { return "invalid CPU list " + strconv.Quote(e.s) }

// FormatCPUList renders CPU numbers in the kernel cpulist format
// ("0-3,8,10-11"); the input need not be sorted.
func FormatCPUList(cpus []int) string {
	c := append([]int(nil), cpus...)
	sort.Ints(c)
	var u []int
	for i, v := range c {
		if i == 0 || v != c[i-1] {
			u = append(u, v)
		}
	}
	var sb strings.Builder
	for i := 0; i < len(u); {
		j := i
		for j+1 < len(u) && u[j+1] == u[j]+1 {
			j++
		}
		if sb.Len() > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(strconv.Itoa(u[i]))
		if j > i {
			sb.WriteByte('-')
			sb.WriteString(strconv.Itoa(u[j]))
		}
		i = j + 1
	}
	return sb.String()
}

func contains(s []int, v int) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// Read collects the whole Snapshot. s may be nil (a throwaway Sampler is
// then used, which costs one 250 ms sleep).
func Read(ctx context.Context, r Reader, s *Sampler, nfs map[string]string) Snapshot {
	var snap Snapshot
	var p []string
	snap.Topology, p = r.Topology()
	snap.Problems = append(snap.Problems, p...)
	snap.Virt = r.Virt()
	snap.NICs, p = r.NICs()
	snap.Problems = append(snap.Problems, p...)
	snap.Threads, p = r.Threads(nfs)
	snap.Problems = append(snap.Problems, p...)
	if s == nil {
		s = &Sampler{}
	}
	u, err := s.Sample(ctx, r)
	if err != nil {
		snap.Problems = append(snap.Problems, "CPU utilisation: "+err.Error())
	}
	snap.Usage = u
	if snap.NICs == nil {
		snap.NICs = []NIC{}
	}
	if snap.Threads == nil {
		snap.Threads = []Thread{}
	}
	if snap.Usage == nil {
		snap.Usage = []CPUUsage{}
	}
	if snap.Problems == nil {
		snap.Problems = []string{}
	}
	return snap
}
