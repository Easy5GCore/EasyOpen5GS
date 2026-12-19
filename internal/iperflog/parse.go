package iperflog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

// iperf3 3.20's --json-stream: one JSON object per line, {"event": ..., "data": ...}.
// A server test is: start, interval*, optionally error, end. A test that never
// connected (a refused request, a duration over the limit) is an error and an
// empty end with no start.

type event struct {
	Event string          `json:"event"`
	Data  json.RawMessage `json:"data"`
}

// flag is a 0/1 integer or a boolean (iperf3 versions differ).
type flag bool

func (f *flag) UnmarshalJSON(b []byte) error {
	switch string(bytes.TrimSpace(b)) {
	case "true", "1":
		*f = true
	default:
		*f = false
	}
	return nil
}

type startData struct {
	Connected []struct {
		LocalHost  string `json:"local_host"`
		LocalPort  int    `json:"local_port"`
		RemoteHost string `json:"remote_host"`
		RemotePort int    `json:"remote_port"`
	} `json:"connected"`
	Version   string `json:"version"`
	Timestamp struct {
		Millis int64 `json:"timemillisecs"`
		Secs   int64 `json:"timesecs"`
	} `json:"timestamp"`
	Accepted struct {
		Host string `json:"host"`
		Port int    `json:"port"`
	} `json:"accepted_connection"`
	TestStart struct {
		Protocol  string  `json:"protocol"`
		Streams   int     `json:"num_streams"`
		BlockSize int     `json:"blksize"`
		Omit      int     `json:"omit"`
		Duration  float64 `json:"duration"`
		Reverse   flag    `json:"reverse"`
		Bidir     flag    `json:"bidir"`
		Target    uint64  `json:"target_bitrate"`
	} `json:"test_start"`
}

type ivStream struct {
	Socket      int      `json:"socket"`
	End         float64  `json:"end"`
	Seconds     float64  `json:"seconds"`
	Bytes       uint64   `json:"bytes"`
	Bps         float64  `json:"bits_per_second"`
	Retransmits *int     `json:"retransmits"`
	Cwnd        *int     `json:"snd_cwnd"`
	RTT         *int     `json:"rtt"`
	JitterMs    *float64 `json:"jitter_ms"`
	LostPackets *int64   `json:"lost_packets"`
	LostPercent *float64 `json:"lost_percent"`
	Omitted     bool     `json:"omitted"`
	Sender      bool     `json:"sender"`
}

type ivData struct {
	Streams []ivStream `json:"streams"`
	Sum     *ivStream  `json:"sum"`
	Reverse *ivStream  `json:"sum_bidir_reverse"`
}

type endSum struct {
	End         float64  `json:"end"`
	Seconds     float64  `json:"seconds"`
	Bytes       uint64   `json:"bytes"`
	Bps         float64  `json:"bits_per_second"`
	Retransmits *int     `json:"retransmits"`
	JitterMs    *float64 `json:"jitter_ms"`
	LostPackets *int64   `json:"lost_packets"`
	Packets     *int64   `json:"packets"`
	LostPercent *float64 `json:"lost_percent"`
}

type endStream struct {
	Sender *struct {
		Sender  bool `json:"sender"`
		MaxCwnd *int `json:"max_snd_cwnd"`
		MaxRTT  *int `json:"max_rtt"`
		MinRTT  *int `json:"min_rtt"`
		MeanRTT *int `json:"mean_rtt"`
		Retrans *int `json:"retransmits"`
	} `json:"sender"`
	UDP *struct {
		Sender     bool  `json:"sender"`
		OutOfOrder int64 `json:"out_of_order"`
	} `json:"udp"`
}

type endData struct {
	Streams     []endStream `json:"streams"`
	SumSent     *endSum     `json:"sum_sent"`
	SumReceived *endSum     `json:"sum_received"`
	SentRev     *endSum     `json:"sum_sent_bidir_reverse"`
	CPU         *struct {
		HostTotal   float64 `json:"host_total"`
		RemoteTotal float64 `json:"remote_total"`
		RemoteUser  float64 `json:"remote_user"`
		RemoteSys   float64 `json:"remote_system"`
	} `json:"cpu_utilization_percent"`
	SenderCC   string `json:"sender_tcp_congestion"`
	ReceiverCC string `json:"receiver_tcp_congestion"`
}

// UpdateKind says what a parsed line meant.
type UpdateKind int

const (
	// UpdateNone: the line changed nothing worth reporting.
	UpdateNone UpdateKind = iota
	// UpdateStart: a test began (Running is set, without intervals).
	UpdateStart
	// UpdateInterval: a test reported an interval (Running is set).
	UpdateInterval
	// UpdateEnd: a test finished, aborted or failed (Report is set).
	UpdateEnd
	// UpdateError: iperf3 reported an error outside any test (Message).
	UpdateError
)

// Update is the outcome of one line.
type Update struct {
	Kind    UpdateKind
	Running *Running
	Report  *Report
	Message string
}

// Parser turns one iperf3 server's --json-stream lines into updates. It is
// for one instance (one process); a test is one run of start..end. It is not
// safe for concurrent use.
type Parser struct {
	// Instance, ServerAddr and ServerPort name the server the stream comes from.
	Instance   int
	ServerAddr string
	ServerPort int
	// Now is the clock (nil: time.Now).
	Now func() time.Time
	// Client reads the stream of the core's own iperf3 client (Run test)
	// instead of a server's: the phone is the iperf3 server at PeerIP:PeerPort,
	// the client bound ServerAddr (the core's gateway address), and iperf3's
	// reverse flag means the phone sends (upload). RunID names the run.
	Client   bool
	PeerIP   string
	PeerPort int
	RunID    string

	cur *session
}

type session struct {
	client bool
	t      Test
	run    Running
	raw    []string
	rawLen int
	errMsg string
	lastIv float64
	// the intervals, unthinned
	ivs []Interval
	// totals from the intervals, for a test that ended without a report
	upBytes, downBytes uint64
}

func (p *Parser) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// Active reports whether a test is in progress.
func (p *Parser) Active() bool { return p.cur != nil }

// Line feeds one line of the stream. A non-JSON line is ignored (iperf3 may
// print plain text on startup failures).
func (p *Parser) Line(line []byte) []Update {
	line = bytes.TrimSpace(line)
	if len(line) == 0 || line[0] != '{' {
		return nil
	}
	var ev event
	if err := json.Unmarshal(line, &ev); err != nil || ev.Event == "" {
		return nil
	}
	switch ev.Event {
	case "start":
		var out []Update
		if p.cur != nil { // the previous test never ended
			out = append(out, p.finish(nil, StatusAborted, "the test ended without iperf3's final report"))
		}
		var d startData
		if err := json.Unmarshal(ev.Data, &d); err != nil {
			return out
		}
		p.begin(d, line)
		out = append(out, Update{Kind: UpdateStart, Running: p.running()})
		return out
	case "interval":
		if p.cur == nil {
			return nil
		}
		var d ivData
		if err := json.Unmarshal(ev.Data, &d); err != nil {
			return nil
		}
		p.addRaw(line, false)
		iv := p.interval(d)
		if iv == nil {
			return nil
		}
		return []Update{{Kind: UpdateInterval, Running: p.running()}}
	case "error":
		var msg string
		if json.Unmarshal(ev.Data, &msg) != nil {
			msg = string(ev.Data)
		}
		msg = strings.TrimSpace(msg)
		if p.cur == nil {
			return []Update{{Kind: UpdateError, Message: msg}}
		}
		p.addRaw(line, true)
		p.cur.errMsg = msg
		return nil
	case "end":
		if p.cur == nil {
			return nil
		}
		p.addRaw(line, true)
		var d endData
		_ = json.Unmarshal(ev.Data, &d)
		if p.cur.errMsg != "" {
			return []Update{p.finish(&d, classify(p.cur.errMsg), p.cur.errMsg)}
		}
		return []Update{p.finish(&d, StatusOK, "")}
	}
	return nil
}

// Close ends a test in progress because the server process stopped.
func (p *Parser) Close(reason string) []Update {
	if p.cur == nil {
		return nil
	}
	if reason == "" {
		reason = "the iperf3 server stopped"
	}
	return []Update{p.finish(nil, StatusAborted, reason)}
}

// classify tells an early end (the phone left, the path broke) from a failure.
func classify(msg string) string {
	m := strings.ToLower(msg)
	for _, s := range []string{"unexpectedly closed", "control socket has closed", "interrupt", "idle timeout", "no data received", "timed out", "connection reset"} {
		if strings.Contains(m, s) {
			return StatusAborted
		}
	}
	return StatusFailed
}

func (p *Parser) begin(d startData, line []byte) {
	t := Test{Instance: p.Instance, ServerAddr: p.ServerAddr, ServerPort: p.ServerPort, IPerfVersion: d.Version}
	switch {
	case d.Timestamp.Millis > 0:
		t.Time = time.UnixMilli(d.Timestamp.Millis).UTC()
	case d.Timestamp.Secs > 0:
		t.Time = time.Unix(d.Timestamp.Secs, 0).UTC()
	default:
		t.Time = p.now().UTC()
	}
	t.ClientIP, t.ClientPort = d.Accepted.Host, d.Accepted.Port
	t.InitiatedBy = InitiatedPhone
	if p.Client {
		t.InitiatedBy = InitiatedCore
		t.ClientIP, t.ClientPort = p.PeerIP, p.PeerPort
		t.ServerAddr, t.ServerPort = p.ServerAddr, 0
	} else if len(d.Connected) > 0 {
		c := d.Connected[0]
		if t.ClientIP == "" {
			t.ClientIP, t.ClientPort = c.RemoteHost, c.RemotePort
		}
		if p.ServerAddr == "" {
			t.ServerAddr, t.ServerPort = c.LocalHost, c.LocalPort
		}
	}
	ts := d.TestStart
	t.Protocol = strings.ToLower(ts.Protocol)
	t.Streams, t.DurationS, t.BlockSize, t.TargetBps, t.OmitS = ts.Streams, ts.Duration, ts.BlockSize, ts.Target, ts.Omit
	switch {
	case bool(ts.Bidir):
		t.Direction = DirBidir
	case bool(ts.Reverse) != p.Client: // the server sends (-R) is the phone's download; the core's client's -R is the phone's upload
		t.Direction = DirDownload
	default:
		t.Direction = DirUpload
	}
	t.Status = StatusOK
	s := &session{t: t, client: p.Client}
	s.run = Running{RunID: p.RunID, InitiatedBy: t.InitiatedBy, TargetBps: t.TargetBps, Instance: t.Instance, ServerAddr: t.ServerAddr, ServerPort: t.ServerPort, ClientIP: t.ClientIP, ClientPort: t.ClientPort,
		Protocol: t.Protocol, Direction: t.Direction, Streams: t.Streams, DurationS: t.DurationS, StartedAt: t.Time, History: []Interval{}}
	p.cur = s
	p.addRaw(line, true)
}

// addRaw keeps a line for the result's raw JSON; the start and end lines are
// always kept, interval lines while the cap allows.
func (p *Parser) addRaw(line []byte, must bool) {
	s := p.cur
	if !must && s.rawLen+len(line)+1 > MaxRaw-4096 {
		return
	}
	if s.rawLen+len(line)+1 > MaxRaw {
		return
	}
	s.raw = append(s.raw, string(line))
	s.rawLen += len(line) + 1
}

func mean(v []int) *int {
	if len(v) == 0 {
		return nil
	}
	n := 0
	for _, x := range v {
		n += x
	}
	m := n / len(v)
	return &m
}

// interval folds one interval event into the session.
func (p *Parser) interval(d ivData) *Interval {
	s := p.cur
	iv := Interval{}
	any := false
	for _, sum := range []*ivStream{d.Sum, d.Reverse} {
		if sum == nil {
			continue
		}
		any = true
		bps := sum.Bps
		if sum.Sender { // the server sends: the phone downloads
			iv.DownBps = &bps
			iv.Retransmits = sum.Retransmits
			s.downBytes += sum.Bytes
		} else {
			iv.UpBps = &bps
			iv.JitterMs, iv.LostPackets, iv.LostPercent = sum.JitterMs, sum.LostPackets, sum.LostPercent
			s.upBytes += sum.Bytes
		}
		if iv.End < sum.End {
			iv.End = sum.End
		}
		if iv.Seconds < sum.Seconds {
			iv.Seconds = sum.Seconds
		}
		iv.Omitted = iv.Omitted || sum.Omitted
	}
	if !any {
		return nil
	}
	var rtts, cwnds []int
	for _, st := range d.Streams {
		if !st.Sender {
			continue
		}
		if st.RTT != nil {
			rtts = append(rtts, *st.RTT)
		}
		if st.Cwnd != nil {
			cwnds = append(cwnds, *st.Cwnd)
		}
	}
	iv.RTTUs, iv.CwndBytes = mean(rtts), mean(cwnds)
	s.ivs = append(s.ivs, iv)
	s.lastIv = iv.End
	return &iv
}

func (p *Parser) running() *Running {
	s := p.cur
	r := s.run
	r.ElapsedS = s.lastIv
	if n := len(s.ivs); n > 0 {
		last := s.ivs[n-1]
		r.Last = &last
		from := max(0, n-300)
		r.History = append([]Interval{}, s.ivs[from:]...)
	}
	r.Updated = p.now().UTC()
	return &r
}

func fptr(v float64) *float64 { return &v }
func uptr(v uint64) *uint64   { return &v }

// totals sets the per-direction results from the end event's sums; without
// them (an aborted test) from the intervals.
func (s *session) totals(d *endData) {
	t := &s.t
	pick := func(up bool) (*endSum, bool) {
		if d == nil {
			return nil, false
		}
		switch {
		case up:
			return d.SumReceived, true
		case t.Direction == DirBidir && !s.client:
			return d.SentRev, true
		default:
			return d.SumSent, true
		}
	}
	elapsed := s.lastIv
	if t.Direction != DirDownload {
		if sum, _ := pick(true); sum != nil && (sum.Bytes > 0 || sum.Bps > 0) {
			t.UpBps, t.UpBytes = fptr(sum.Bps), uptr(sum.Bytes)
			if sum.Seconds > elapsed {
				elapsed = sum.Seconds
			}
			if t.Protocol == "udp" {
				t.JitterMs, t.LostPackets, t.Packets, t.LostPercent = sum.JitterMs, sum.LostPackets, sum.Packets, sum.LostPercent
			}
		} else if s.upBytes > 0 && s.lastIv > 0 {
			t.UpBps, t.UpBytes = fptr(float64(s.upBytes)*8/s.lastIv), uptr(s.upBytes)
		}
	}
	if t.Direction != DirUpload {
		if sum, _ := pick(false); sum != nil && (sum.Bytes > 0 || sum.Bps > 0) {
			t.DownBps, t.DownBytes = fptr(sum.Bps), uptr(sum.Bytes)
			t.Retransmits = sum.Retransmits
			if sum.Seconds > elapsed {
				elapsed = sum.Seconds
			}
		} else if s.downBytes > 0 && s.lastIv > 0 {
			t.DownBps, t.DownBytes = fptr(float64(s.downBytes)*8/s.lastIv), uptr(s.downBytes)
		}
	}
	// The phone receives (the core's client sent): jitter and loss are the
	// phone's, as its server reported them in the final report.
	if s.client && d != nil && t.Direction == DirDownload && t.Protocol == "udp" && d.SumReceived != nil {
		sum := d.SumReceived
		t.JitterMs, t.LostPackets, t.Packets, t.LostPercent = sum.JitterMs, sum.LostPackets, sum.Packets, sum.LostPercent
	}
	if t.Retransmits == nil {
		var n int
		have := false
		for _, iv := range s.ivs {
			if iv.Retransmits != nil {
				n += *iv.Retransmits
				have = true
			}
		}
		if have {
			t.Retransmits = &n
		}
	}
	t.ElapsedS = math.Round(elapsed*1e6) / 1e6
	if d == nil {
		return
	}
	var rtts []int
	var minRTT, maxRTT, maxCwnd *int
	var ooo int64
	haveOOO := false
	for _, st := range d.Streams {
		if sd := st.Sender; sd != nil && sd.Sender {
			if sd.MeanRTT != nil {
				rtts = append(rtts, *sd.MeanRTT)
			}
			if sd.MinRTT != nil && (minRTT == nil || *sd.MinRTT < *minRTT) {
				v := *sd.MinRTT
				minRTT = &v
			}
			if sd.MaxRTT != nil && (maxRTT == nil || *sd.MaxRTT > *maxRTT) {
				v := *sd.MaxRTT
				maxRTT = &v
			}
			if sd.MaxCwnd != nil && (maxCwnd == nil || *sd.MaxCwnd > *maxCwnd) {
				v := *sd.MaxCwnd
				maxCwnd = &v
			}
		}
		if u := st.UDP; u != nil && !u.Sender {
			ooo += u.OutOfOrder
			haveOOO = true
		}
	}
	t.RTTMeanUs, t.RTTMinUs, t.RTTMaxUs, t.CwndMaxBytes = mean(rtts), minRTT, maxRTT, maxCwnd
	if haveOOO {
		t.OutOfOrder = &ooo
	}
	if c := d.CPU; c != nil {
		t.CPUServerPct = fptr(c.HostTotal)
		if c.RemoteTotal != 0 || c.RemoteUser != 0 || c.RemoteSys != 0 {
			t.CPUClientPct = fptr(c.RemoteTotal)
		}
	}
	t.Congestion = d.SenderCC
	if t.Congestion == "" {
		t.Congestion = d.ReceiverCC
	}
}

// thin keeps at most MaxIntervals points, evenly spaced.
func thin(ivs []Interval) ([]Interval, bool) {
	if len(ivs) <= MaxIntervals {
		return append([]Interval{}, ivs...), false
	}
	out := make([]Interval, 0, MaxIntervals)
	step := float64(len(ivs)) / float64(MaxIntervals)
	for i := 0; i < MaxIntervals; i++ {
		out = append(out, ivs[int(float64(i)*step)])
	}
	return out, true
}

// finish closes the session as a report.
func (p *Parser) finish(d *endData, status, reason string) Update {
	s := p.cur
	p.cur = nil
	s.totals(d)
	t := s.t
	t.Status, t.Reason = status, reason
	if status == StatusOK {
		t.Reason = ""
	}
	if len(t.Reason) > 255 {
		t.Reason = t.Reason[:255]
	}
	t.Intervals, t.Truncated = thin(s.ivs)
	return Update{Kind: UpdateEnd, Report: &Report{Test: t, Raw: strings.Join(s.raw, "\n")}}
}

// Describe is a one-line summary of a finished test, for the unit's log (and
// so the central Logs page).
func (t Test) Describe() string {
	rate := func(p *float64) string {
		if p == nil {
			return "-"
		}
		return fmt.Sprintf("%.2f", *p/1e6)
	}
	s := fmt.Sprintf("test %s client=%s:%d server=%s:%d proto=%s dir=%s streams=%d elapsed=%.1fs up=%s Mbit/s down=%s Mbit/s",
		t.Status, t.ClientIP, t.ClientPort, t.ServerAddr, t.ServerPort, t.Protocol, t.Direction, t.Streams, t.ElapsedS, rate(t.UpBps), rate(t.DownBps))
	if t.Retransmits != nil {
		s += fmt.Sprintf(" retransmits=%d", *t.Retransmits)
	}
	if t.LostPercent != nil {
		s += fmt.Sprintf(" lost=%.2f%%", *t.LostPercent)
	}
	if t.Reason != "" {
		s += " reason=" + fmt.Sprintf("%q", t.Reason)
	}
	return s
}
