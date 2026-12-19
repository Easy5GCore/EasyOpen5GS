package iperflog

import (
	"math"
	"sort"
	"strings"
)

// Stat describes one measure over several tests.
type Stat struct {
	Count  int     `json:"count" doc:"Tests that have the measure"`
	Median float64 `json:"median"`
	P10    float64 `json:"p10" doc:"10th percentile: nine tests in ten did at least this well"`
	P90    float64 `json:"p90" doc:"90th percentile"`
	Best   float64 `json:"best" doc:"The highest value"`
}

// Cell is the throughput of one direction and protocol, over the finished
// tests of a group. Mbit/s is the direction's rate; for bidir tests it is the
// phone-to-core and core-to-phone rates added up.
type Cell struct {
	Direction   string   `json:"direction" enum:"upload,download,bidir"`
	Protocol    string   `json:"protocol" enum:"tcp,udp"`
	Tests       int      `json:"tests"`
	Mbps        Stat     `json:"mbps" doc:"Throughput in Mbit/s"`
	LossPercent *float64 `json:"median_loss_percent" nullable:"true" doc:"Median UDP loss of the tests that report it (upload and bidirectional); null when none does"`
	Retransmits *float64 `json:"median_retransmits" nullable:"true" doc:"Median TCP retransmits of the tests that report them (download and bidirectional); null when none does"`
	RTTMs       *float64 `json:"median_rtt_ms" nullable:"true" doc:"Median of the tests' mean TCP round-trip time, in ms; null when none reports it"`
}

// Group is the summary of the tests sharing one UE or one setup.
type Group struct {
	Key       string `json:"key" doc:"The UE's IMSI, the setup key, or empty for tests whose UE is unknown"`
	Label     string `json:"label" doc:"IMSI with the MSISDN and device name for a UE; the setup line for a setup"`
	Tests     int    `json:"tests" doc:"All tests of the group, finished or not"`
	Failed    int    `json:"failed" doc:"Tests that aborted or failed; they are left out of the cells"`
	Cells     []Cell `json:"cells" doc:"One per direction and protocol seen, in a fixed order"`
	FirstSeen string `json:"first" doc:"RFC 3339 time of the oldest test"`
	LastSeen  string `json:"last" doc:"RFC 3339 time of the newest test"`
}

// Summary is the per-UE and per-setup view of a set of results.
type Summary struct {
	Total       Group   `json:"total"`
	ByUE        []Group `json:"by_ue"`
	BySetup     []Group `json:"by_setup"`
	ByInitiator []Group `json:"by_initiator" doc:"Two groups at most: tests the phone started (key phone) and tests the core started with Run test (key core)"`
	ByRAT       []Group `json:"by_rat" doc:"One group per access label: 4G LTE, 5G NR, Wi-Fi, or a change such as 4G → 5G; tests whose UE was not found are 'Unknown RAT'"`
}

// RATLabel names the access of a test: "4G LTE", "5G NR", "Wi-Fi", or
// "4G → 5G" when it changed during the test; "Unknown RAT" when not known.
func RATLabel(start, end string) string {
	w := func(r string) string {
		switch r {
		case "4g":
			return "4G LTE"
		case "5g":
			return "5G NR"
		case "wifi":
			return "Wi-Fi"
		}
		return ""
	}
	a, b := w(start), w(end)
	switch {
	case a == "" && b == "":
		return "Unknown RAT"
	case a == "" || a == b:
		return b
	case b == "":
		return a
	}
	short := func(r string) string { return strings.Fields(r)[0] }
	return short(a) + " → " + short(b)
}

// percentile of sorted s (linear interpolation).
func percentile(s []float64, p float64) float64 {
	if len(s) == 1 {
		return s[0]
	}
	pos := p * float64(len(s)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	return s[lo] + (s[hi]-s[lo])*(pos-float64(lo))
}

func stat(v []float64) Stat {
	if len(v) == 0 {
		return Stat{}
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	return Stat{Count: len(s), Median: percentile(s, 0.5), P10: percentile(s, 0.1), P90: percentile(s, 0.9), Best: s[len(s)-1]}
}

func median(v []float64) *float64 {
	if len(v) == 0 {
		return nil
	}
	m := stat(v).Median
	return &m
}

type cellAcc struct {
	mbps, loss, retr, rtt []float64
}

type acc struct {
	g           Group
	cells       map[[2]string]*cellAcc
	first, last int64
}

// Mbps is the headline throughput of a finished test in Mbit/s: the phone's
// sending rate for upload, the server's for download, both added for bidir.
func (r Result) Mbps() (float64, bool) {
	var v float64
	ok := false
	if r.Direction != DirDownload && r.UpBps != nil {
		v, ok = v+*r.UpBps, true
	}
	if r.Direction != DirUpload && r.DownBps != nil {
		v, ok = v+*r.DownBps, true
	}
	return v / 1e6, ok
}

func (a *acc) add(r Result) {
	a.g.Tests++
	t := r.Time.UnixMilli()
	const layout = "2006-01-02T15:04:05.000Z07:00"
	if a.g.Tests == 1 || t < a.first {
		a.first, a.g.FirstSeen = t, r.Time.UTC().Format(layout)
	}
	if a.g.Tests == 1 || t > a.last {
		a.last, a.g.LastSeen = t, r.Time.UTC().Format(layout)
	}
	if r.Status != StatusOK {
		a.g.Failed++
		return
	}
	k := [2]string{r.Direction, r.Protocol}
	c := a.cells[k]
	if c == nil {
		c = &cellAcc{}
		a.cells[k] = c
	}
	if v, ok := r.Mbps(); ok {
		c.mbps = append(c.mbps, v)
	}
	if r.LostPercent != nil && r.Direction != DirDownload {
		c.loss = append(c.loss, *r.LostPercent)
	}
	if r.Retransmits != nil && r.Direction != DirUpload {
		c.retr = append(c.retr, float64(*r.Retransmits))
	}
	if r.RTTMeanUs != nil {
		c.rtt = append(c.rtt, float64(*r.RTTMeanUs)/1000)
	}
}

var dirOrder = map[string]int{DirUpload: 0, DirDownload: 1, DirBidir: 2}

func (a *acc) done() Group {
	g := a.g
	g.Cells = []Cell{}
	for k, c := range a.cells {
		g.Cells = append(g.Cells, Cell{Direction: k[0], Protocol: k[1], Tests: len(c.mbps), Mbps: stat(c.mbps),
			LossPercent: median(c.loss), Retransmits: median(c.retr), RTTMs: median(c.rtt)})
	}
	sort.Slice(g.Cells, func(i, j int) bool {
		a, b := g.Cells[i], g.Cells[j]
		if a.Protocol != b.Protocol {
			return a.Protocol < b.Protocol
		}
		return dirOrder[a.Direction] < dirOrder[b.Direction]
	})
	return g
}

func newAcc(key, label string) *acc {
	return &acc{g: Group{Key: key, Label: label}, cells: map[[2]string]*cellAcc{}}
}

func ueLabel(r Result) string {
	if !r.UE.Known {
		return "Unknown UE"
	}
	l := r.UE.IMSI
	if len(r.UE.MSISDN) > 0 {
		l += " · " + r.UE.MSISDN[0]
	}
	if r.UE.DeviceName != "" {
		l += " · " + r.UE.DeviceName
	}
	return l
}

// Summarize groups results by UE and by user-plane setup.
func Summarize(rs []Result) Summary {
	total := newAcc("", "All results")
	ues, setups, rats, inits := map[string]*acc{}, map[string]*acc{}, map[string]*acc{}, map[string]*acc{}
	var ueOrder, setupOrder, ratOrder []string
	for _, r := range rs {
		total.add(r)
		uk := ""
		if r.UE.Known {
			uk = r.UE.IMSI
		}
		a := ues[uk]
		if a == nil {
			a = newAcc(uk, ueLabel(r))
			ues[uk] = a
			ueOrder = append(ueOrder, uk)
		}
		a.add(r)
		ik := r.initiator()
		ia := inits[ik]
		if ia == nil {
			ia = newAcc(ik, map[string]string{InitiatedPhone: "Phone-initiated", InitiatedCore: "Core-initiated"}[ik])
			inits[ik] = ia
		}
		ia.add(r)
		rk := RATLabel(r.RATStart, r.RATEnd)
		c := rats[rk]
		if c == nil {
			c = newAcc(rk, rk)
			rats[rk] = c
			ratOrder = append(ratOrder, rk)
		}
		c.add(r)
		sk := r.UserPlane.Key
		b := setups[sk]
		if b == nil {
			label := sk
			if sk == "" {
				label = "Unknown setup"
			}
			b = newAcc(sk, label)
			setups[sk] = b
			setupOrder = append(setupOrder, sk)
		}
		b.add(r)
	}
	out := Summary{Total: total.done(), ByUE: []Group{}, BySetup: []Group{}, ByRAT: []Group{}, ByInitiator: []Group{}}
	for _, k := range []string{InitiatedPhone, InitiatedCore} {
		if a := inits[k]; a != nil {
			out.ByInitiator = append(out.ByInitiator, a.done())
		}
	}
	for _, k := range ueOrder {
		out.ByUE = append(out.ByUE, ues[k].done())
	}
	for _, k := range setupOrder {
		out.BySetup = append(out.BySetup, setups[k].done())
	}
	for _, k := range ratOrder {
		out.ByRAT = append(out.ByRAT, rats[k].done())
	}
	sort.SliceStable(out.ByRAT, func(i, j int) bool { return out.ByRAT[i].Key < out.ByRAT[j].Key })
	sort.SliceStable(out.ByUE, func(i, j int) bool { return out.ByUE[i].Tests > out.ByUE[j].Tests })
	sort.SliceStable(out.BySetup, func(i, j int) bool { return out.BySetup[i].LastSeen > out.BySetup[j].LastSeen })
	return out
}
