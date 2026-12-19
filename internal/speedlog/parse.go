package speedlog

import (
	"math"
	"strconv"
	"strings"
)

const (
	maxMbps   = 1_000_000 // far above any radio; guards against garbage
	maxMillis = 3_600_000
	maxLog    = 16 << 10 // bytes of the page's timing log kept
)

// parseMetric reads one of the page's numbers ("" or "-": not measured).
func parseMetric(s string, limit float64) (*float64, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == "-" {
		return nil, nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > limit {
		return nil, ErrInvalid
	}
	return &v, nil
}

// phases reads the page's timing log (telemetry level "full"): each finished
// phase logs a line such as "1700000000000: dlTest: 94.20, took 15012ms".
// It returns how long each phase took (nil: the phase did not run) and
// whether the test was aborted.
func phases(log string) (dl, ul, ping *int, aborted bool) {
	for _, line := range strings.Split(log, "\n") {
		line = strings.TrimSpace(line)
		if strings.Contains(line, "manually aborted") {
			aborted = true
		}
		i := strings.Index(line, ", took ")
		if i < 0 || !strings.HasSuffix(line, "ms") {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSuffix(line[i+len(", took "):], "ms"))
		if err != nil || n < 0 || n > maxMillis {
			continue
		}
		switch {
		case strings.Contains(line, ": dlTest:"):
			dl = &n
		case strings.Contains(line, ": ulTest:"):
			ul = &n
		case strings.Contains(line, ": ping:"):
			ping = &n
		}
	}
	return
}

// truncate cuts s to n bytes on a rune boundary.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}

// clean drops control characters (a header or form value is shown in a UI).
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}
