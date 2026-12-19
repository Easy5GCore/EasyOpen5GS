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
	Label     string `json:"label" doc:"IMSI with the MSISDN and device name for a UE; the setup line for a setup"`
	Tests     int    `json:"tests"`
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

// Summarize groups results by UE and by user-plane setup.
func Summarize(rs []Result) Summary {
	total := &acc{}
	ues, setups := map[string]*acc{}, map[string]*acc{}
	var ueOrder, setupOrder []string
	for _, r := range rs {
		total.add(r)
		uk := ""
		if r.UE.Known {
			uk = r.UE.IMSI
		}
		a := ues[uk]
		if a == nil {
			a = &acc{g: Group{Key: uk, Label: ueLabel(r)}}
			ues[uk] = a
			ueOrder = append(ueOrder, uk)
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
	}
	out := Summary{Total: total.done(), ByUE: []Group{}, BySetup: []Group{}}
	out.Total.Label = "All results"
	for _, k := range ueOrder {
		out.ByUE = append(out.ByUE, ues[k].done())
	}
	for _, k := range setupOrder {
		out.BySetup = append(out.BySetup, setups[k].done())
	}
	sort.SliceStable(out.ByUE, func(i, j int) bool { return out.ByUE[i].Tests > out.ByUE[j].Tests })
	sort.SliceStable(out.BySetup, func(i, j int) bool { return out.BySetup[i].LastSeen > out.BySetup[j].LastSeen })
	return out
}
