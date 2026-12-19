package speedlog

import (
	"sort"
)

// Stat is the median, minimum and maximum of one measure.
type Stat struct {
	Count  int     `json:"count" doc:"Results that have the measure"`
	Median float64 `json:"median"`
	Min    float64 `json:"min"`
	Max    float64 `json:"max"`
}

// Group is the summary of the results sharing one UE or one setup.
type Group struct {
	Key       string `json:"key" doc:"The UE's IMSI, the setup key, or empty for results whose UE is unknown"`
	RAT       string `json:"rat" doc:"For a per-UE group: the access of its tests (4g, 5g, wifi, or 4g>5g for tests that changed access; empty when unknown). One IMSI has one group per access. Empty for other groups"`
	Label     string `json:"label" doc:"IMSI with the MSISDN and device name for a UE; the setup line for a setup"`
	Tests     int    `json:"tests"`
	Mixed     int    `json:"mixed_tests" doc:"Tests whose access changed while they ran (such as 4G to 5G)"`
	Down      Stat   `json:"down_mbps"`
	Up        Stat   `json:"up_mbps"`
	Ping      Stat   `json:"ping_ms"`
	FirstSeen string `json:"first" doc:"RFC 3339 time of the oldest result"`
	LastSeen  string `json:"last" doc:"RFC 3339 time of the newest result"`
}

// Summary is the per-UE and per-setup view of a set of results.
type Summary struct {
	Total   Group   `json:"total"`
	ByUE    []Group `json:"by_ue"`
	BySetup []Group `json:"by_setup"`
	ByRAT   []Group `json:"by_rat" doc:"One group per access (4G, 5G, Wi-Fi), per access change (such as 4G to 5G, flagged mixed) and one for tests whose access is unknown"`
}

func stat(v []float64) Stat {
	if len(v) == 0 {
		return Stat{}
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	m := s[len(s)/2]
	if len(s)%2 == 0 {
		m = (s[len(s)/2-1] + s[len(s)/2]) / 2
	}
	return Stat{Count: len(s), Median: m, Min: s[0], Max: s[len(s)-1]}
}

type acc struct {
	g            Group
	dl, ul, ping []float64
	first, last  int64
}

func (a *acc) add(r Result) {
	a.g.Tests++
	if r.Mixed() {
		a.g.Mixed++
	}
	if r.DownMbps != nil {
		a.dl = append(a.dl, *r.DownMbps)
	}
	if r.UpMbps != nil {
		a.ul = append(a.ul, *r.UpMbps)
	}
	if r.PingMs != nil {
		a.ping = append(a.ping, *r.PingMs)
	}
	t := r.Time.UnixMilli()
	if a.g.Tests == 1 || t < a.first {
		a.first = t
		a.g.FirstSeen = r.Time.UTC().Format("2006-01-02T15:04:05.000Z07:00")
	}
	if a.g.Tests == 1 || t > a.last {
		a.last = t
		a.g.LastSeen = r.Time.UTC().Format("2006-01-02T15:04:05.000Z07:00")
	}
}

func (a *acc) done() Group {
	a.g.Down, a.g.Up, a.g.Ping = stat(a.dl), stat(a.ul), stat(a.ping)
	return a.g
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

// ratKey and ratGroupLabel name a result's access group: the access it ran on,
// or "4g>5g" for one that changed during the test.
func ratKey(r Result) string {
	switch {
	case r.Mixed():
		return r.RATStart + ">" + r.UE.RAT
	case r.UE.RAT != "":
		return r.UE.RAT
	}
	return r.RATStart // the end lookup failed: the start still says
}

func ratGroupLabel(r Result) string {
	switch {
	case r.Mixed():
		return RATShort(r.RATStart) + " → " + RATShort(r.UE.RAT) + " (mixed)"
	case ratKey(r) == "":
		return "Unknown access"
	}
	return RATLabel(ratKey(r))
}

// RATShort is "4G", "5G" or "Wi-Fi" for an access.
func RATShort(rat string) string {
	switch rat {
	case "4g":
		return "4G"
	case "5g":
		return "5G"
	case "wifi":
		return "Wi-Fi"
	}
	return "unknown"
}

// Summarize groups results by UE and by user-plane setup.
func Summarize(rs []Result) Summary {
	total := &acc{}
	ues, setups, rats := map[string]*acc{}, map[string]*acc{}, map[string]*acc{}
	var ueOrder, setupOrder, ratOrder []string
	for _, r := range rs {
		total.add(r)
		uk := ""
		if r.UE.Known {
			uk = r.UE.IMSI
		}
		// One group per UE and access, so a phone's 4G and 5G results sit side by side.
		gk := uk + "|" + ratKey(r)
		a := ues[gk]
		if a == nil {
			lbl := ueLabel(r)
			if ratKey(r) != "" {
				lbl += " · " + ratGroupLabel(r)
			}
			a = &acc{g: Group{Key: uk, RAT: ratKey(r), Label: lbl}}
			ues[gk] = a
			ueOrder = append(ueOrder, gk)
		}
		a.add(r)
		sk := r.UserPlane.Key
		b := setups[sk]
		if b == nil {
			b = &acc{g: Group{Key: sk, Label: sk}}
			if sk == "" {
				b.g.Label = "Unknown setup"
			}
			setups[sk] = b
			setupOrder = append(setupOrder, sk)
		}
		b.add(r)
		rk := ratKey(r)
		c := rats[rk]
		if c == nil {
			c = &acc{g: Group{Key: rk, Label: ratGroupLabel(r)}}
			rats[rk] = c
			ratOrder = append(ratOrder, rk)
		}
		c.add(r)
	}
	out := Summary{Total: total.done(), ByUE: []Group{}, BySetup: []Group{}, ByRAT: []Group{}}
	out.Total.Label = "All results"
	for _, k := range ueOrder {
		out.ByUE = append(out.ByUE, ues[k].done())
	}
	for _, k := range setupOrder {
		out.BySetup = append(out.BySetup, setups[k].done())
	}
	for _, k := range ratOrder {
		out.ByRAT = append(out.ByRAT, rats[k].done())
	}
	sort.SliceStable(out.ByRAT, func(i, j int) bool { return out.ByRAT[i].Tests > out.ByRAT[j].Tests })
	sort.SliceStable(out.ByUE, func(i, j int) bool { return out.ByUE[i].Tests > out.ByUE[j].Tests })
	sort.SliceStable(out.BySetup, func(i, j int) bool { return out.BySetup[i].LastSeen > out.BySetup[j].LastSeen })
	return out
}
