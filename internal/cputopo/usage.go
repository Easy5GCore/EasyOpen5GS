package cputopo

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Times is one CPU's cumulative jiffies: Busy of Total.
type Times struct{ Busy, Total uint64 }

// CPUTimes parses the per-CPU lines of /proc/stat.
func (r Reader) CPUTimes() (map[int]Times, error) {
	s, err := r.readString("/proc/stat")
	if err != nil {
		return nil, err
	}
	out := map[int]Times{}
	for _, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 || !strings.HasPrefix(f[0], "cpu") {
			continue
		}
		id, err := strconv.Atoi(f[0][3:])
		if err != nil {
			continue // the aggregate "cpu" line
		}
		var v [8]uint64 // user nice system idle iowait irq softirq steal
		for i := 0; i < 8 && i+1 < len(f); i++ {
			v[i], _ = strconv.ParseUint(f[i+1], 10, 64)
		}
		var total uint64
		for _, x := range v {
			total += x
		}
		out[id] = Times{Busy: total - v[3] - v[4], Total: total}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no per-CPU lines in /proc/stat")
	}
	return out, nil
}

const (
	sampleGap    = 250 * time.Millisecond
	sampleStale  = 30 * time.Second
	sampleMinAge = 500 * time.Millisecond
)

// Sampler computes per-CPU utilisation between two readings of /proc/stat,
// keeping the previous reading so repeated polls need not sleep.
type Sampler struct {
	mu     sync.Mutex
	prev   map[int]Times
	prevAt time.Time
	last   []CPUUsage
}

func compute(a, b map[int]Times) []CPUUsage {
	out := []CPUUsage{}
	for cpu, tb := range b {
		ta, ok := a[cpu]
		if !ok {
			continue
		}
		var pct float64
		if tb.Total > ta.Total {
			dTotal := tb.Total - ta.Total
			var dBusy uint64
			if tb.Busy > ta.Busy {
				dBusy = tb.Busy - ta.Busy
			}
			pct = 100 * float64(dBusy) / float64(dTotal)
		}
		pct = math.Round(math.Min(100, math.Max(0, pct))*10) / 10
		out = append(out, CPUUsage{CPU: cpu, Busy: pct})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CPU < out[j].CPU })
	return out
}

// Usage returns per-CPU utilisation with an injectable clock and sleep.
func (s *Sampler) Usage(ctx context.Context, r Reader, now func() time.Time, sleep func(context.Context, time.Duration) error) ([]CPUUsage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := now()
	if s.prev == nil || t.Sub(s.prevAt) > sampleStale {
		a, err := r.CPUTimes()
		if err != nil {
			return []CPUUsage{}, err
		}
		if err := sleep(ctx, sampleGap); err != nil {
			return []CPUUsage{}, err
		}
		b, err := r.CPUTimes()
		if err != nil {
			return []CPUUsage{}, err
		}
		s.prev, s.prevAt, s.last = b, now(), compute(a, b)
		return append([]CPUUsage{}, s.last...), nil
	}
	if t.Sub(s.prevAt) < sampleMinAge && s.last != nil {
		return append([]CPUUsage{}, s.last...), nil
	}
	b, err := r.CPUTimes()
	if err != nil {
		return []CPUUsage{}, err
	}
	s.last = compute(s.prev, b)
	s.prev, s.prevAt = b, t
	return append([]CPUUsage{}, s.last...), nil
}

// Sample is Usage with the real clock and a context-aware sleep.
func (s *Sampler) Sample(ctx context.Context, r Reader) ([]CPUUsage, error) {
	return s.Usage(ctx, r, time.Now, func(ctx context.Context, d time.Duration) error {
		tm := time.NewTimer(d)
		defer tm.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tm.C:
			return nil
		}
	})
}
