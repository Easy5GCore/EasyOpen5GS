// Package netmon runs a continuous network monitor from the core toward one
// connected UE: a long-running iperf3 client in one direction (download or
// upload) for throughput, alongside a ping for round-trip time, jitter and
// loss. It streams per-second samples into an in-memory live snapshot that the
// UI polls about once a second, and keeps the last few minutes of each metric
// in small ring buffers for a live chart. Nothing is stored in the database (a
// continuous monitor is not a discrete result): it is a live view only.
//
// This is a separate tool from "Run test" (internal/iperfrun), but it reuses
// that package's request validation, spec and limits so the iperf3 command is
// built the same way, and its error sentinels so the API maps the same
// statuses. A monitor runs until the user stops it or a safety cap is reached:
// the cap is enforced by the context timeout so a forgotten monitor cannot run
// forever. No user text reaches either command line and no shell is involved.
package netmon

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/netip"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/iperflog"
	"github.com/Easy5GCore/EasyOpen5GS/internal/iperfrun"
	"github.com/Easy5GCore/EasyOpen5GS/internal/speedlog"
)

// Binaries the Ubuntu packages install.
const (
	DefaultIPerfBin = "/usr/bin/iperf3"
	DefaultPingBin  = "/usr/bin/ping"
)

// keepFinished is how many finished monitors the manager remembers for the UI.
const keepFinished = 10

// MaxConcurrent is the most monitors the core runs at once, over all UEs.
const MaxConcurrent = 4

// SafetyCapS is the longest a monitor may run without a stop: a forgotten
// monitor ends here. It is clamped down to the iperf3 plan's longest test.
const SafetyCapS = 3600

// historyN is how many per-second samples each metric's ring buffer keeps.
const historyN = 300

// Monitor states.
const (
	StateRunning  = "running"
	StateStopping = "stopping"
	StateDone     = "done"
)

// Config wires a Manager.
type Config struct {
	// InPools reports whether ip is inside a UE pool of the plan in force.
	InPools func(ctx context.Context, ip netip.Addr) bool
	// Resolve is the UE that holds ip now (nil: none).
	Resolve func(ctx context.Context, ip netip.Addr) *speedlog.UE
	// Gateway returns the gateway address of the data network whose pool holds
	// ip, and its name (ok false: none does).
	Gateway func(ctx context.Context, ip netip.Addr) (gateway, dnn string, ok bool)
	// Limits are the iperf3 limits in force now (nil: the hard bounds).
	Limits func(ctx context.Context) iperfrun.RunLimits
	// IPerfBin is the iperf3 binary (empty: DefaultIPerfBin).
	IPerfBin string
	// PingBin is the ping binary (empty: DefaultPingBin).
	PingBin string
	// Env is the environment of both commands (nil: LC_ALL=C only).
	Env []string
	Log *slog.Logger
	Now func() time.Time
}

// Series is one metric's current value, session summary and recent history.
type Series struct {
	Current float64   `json:"current"`
	Min     float64   `json:"min,omitempty" doc:"Smallest value this session (round-trip time only)"`
	Avg     float64   `json:"avg,omitempty" doc:"Mean value this session (round-trip time only)"`
	Max     float64   `json:"max,omitempty" doc:"Largest value this session (round-trip time only)"`
	History []float64 `json:"history" doc:"The last 300 per-second samples, oldest first"`
}

// Live is a running (or just finished) monitor, as the UI shows it.
type Live struct {
	ID         string      `json:"id"`
	State      string      `json:"state" enum:"running,stopping,done"`
	StartedAt  time.Time   `json:"started_at"`
	StartedBy  string      `json:"started_by"`
	IP         string      `json:"ip"`
	DNN        string      `json:"dnn"`
	Gateway    string      `json:"gateway" doc:"The core's address both commands bind (iperf3 -B, ping -I)"`
	Protocol   string      `json:"protocol" enum:"tcp,udp"`
	Direction  string      `json:"direction" enum:"download,upload"`
	UE         speedlog.UE `json:"ue"`
	ElapsedS   int         `json:"elapsed_s" doc:"Seconds since the monitor started"`
	Samples    int         `json:"samples" doc:"Per-second samples taken so far"`
	Command    string      `json:"command" doc:"The iperf3 command line that runs (no shell is involved)"`
	Status     string      `json:"status" doc:"ok, aborted or failed once done"`
	Reason     string      `json:"reason" doc:"Why a monitor did not finish cleanly"`
	Stopped    bool        `json:"stopped" doc:"A user stopped it"`
	PingOK     bool        `json:"ping_ok" doc:"ping is running; false means throughput only (ping is missing or lacks ICMP privileges)"`
	LossPct    float64     `json:"loss_pct" doc:"Cumulative ping loss, percent"`
	Throughput Series      `json:"throughput_mbps" doc:"Throughput in Mbit/s"`
	RTT        Series      `json:"rtt_ms" doc:"Ping round-trip time in milliseconds"`
	Jitter     Series      `json:"jitter_ms" doc:"RFC 3550 interarrival jitter of the round-trip time, milliseconds"`
}

// StartRequest is what the UI asks for.
type StartRequest struct {
	IP        string  `json:"ip" maxLength:"45" doc:"The UE's IPv4 address, from the live sessions; it must be in a UE pool and held by a live session"`
	Port      int     `json:"port" required:"false" minimum:"0" maximum:"65535" doc:"The port the phone's iperf3 server listens on; 0: 5201"`
	Direction string  `json:"direction" enum:"download,upload" doc:"download: the core sends and the phone receives. upload: the phone's server sends (iperf3 -R)"`
	Protocol  string  `json:"protocol" required:"false" enum:"tcp,udp" default:"tcp" doc:"TCP or UDP (-u); TCP when unset"`
	RateMbit  float64 `json:"rate_mbit" required:"false" minimum:"0" maximum:"10000" doc:"Rate in Mbit/s (-b) the sender holds. Required for UDP; 0 for TCP: as fast as possible"`
	Streams   int     `json:"streams" required:"false" minimum:"0" maximum:"32" doc:"Parallel streams (-P); 0: 1"`
	Length    int     `json:"length" required:"false" minimum:"0" maximum:"1048576" doc:"Bytes per read or write (-l); 0: iperf3's default"`
	DurationS int     `json:"duration_s" required:"false" minimum:"0" maximum:"3600" doc:"How long to run before the safety cap stops it, seconds; 0: the cap. The monitor is meant to be stopped by the user before then"`
}

// ring is a fixed-size buffer of the newest samples, oldest first.
type ring struct {
	buf []float64
}

func (r *ring) push(v float64) {
	r.buf = append(r.buf, v)
	if len(r.buf) > historyN {
		copy(r.buf, r.buf[len(r.buf)-historyN:])
		r.buf = r.buf[:historyN]
	}
}

func (r *ring) slice() []float64 { return append([]float64{}, r.buf...) }

// monitor is the live state of one running monitor. The fast-changing sample
// fields and the state are all guarded by mu; the manager locks mu to read a
// monitor's state and never holds the manager lock and mu at the same time.
type monitor struct {
	id        string
	startedAt time.Time
	started   time.Time
	startedBy string
	ip        netip.Addr
	dnn       string
	gateway   string
	protocol  string
	direction string
	command   string
	ue        speedlog.UE
	now       func() time.Time
	cancel    context.CancelFunc

	mu        sync.Mutex
	state     string
	status    string
	reason    string
	stopped   bool
	stoppedBy string
	pingOK    bool

	tput    float64
	rttCur  float64
	prevRTT float64
	jitter  float64
	rttMin  float64
	rttMax  float64
	rttSum  float64
	rttN    int
	sent    int64
	lost    int64
	samples int

	tputHist   ring
	rttHist    ring
	jitterHist ring
}

// setTput records the newest throughput reading (Mbit/s).
func (mon *monitor) setTput(mbps float64) {
	mon.mu.Lock()
	mon.tput = mbps
	mon.mu.Unlock()
}

// addRTT folds one ping reply into the session: round-trip time, the RFC 3550
// interarrival jitter over consecutive replies, and the min/avg/max.
func (mon *monitor) addRTT(rtt float64) {
	mon.mu.Lock()
	if mon.rttN > 0 {
		d := rtt - mon.prevRTT
		if d < 0 {
			d = -d
		}
		mon.jitter += (d - mon.jitter) / 16
	} else {
		mon.jitter = 0
		mon.rttMin, mon.rttMax = rtt, rtt
	}
	if rtt < mon.rttMin {
		mon.rttMin = rtt
	}
	if rtt > mon.rttMax {
		mon.rttMax = rtt
	}
	mon.prevRTT = rtt
	mon.rttCur = rtt
	mon.rttSum += rtt
	mon.rttN++
	mon.sent++
	mon.mu.Unlock()
}

// addLoss records one ping that went unanswered.
func (mon *monitor) addLoss() {
	mon.mu.Lock()
	mon.sent++
	mon.lost++
	mon.mu.Unlock()
}

// tick appends the latest readings to the ring buffers; it fires once a second.
func (mon *monitor) tick() {
	mon.mu.Lock()
	mon.tputHist.push(mon.tput)
	mon.rttHist.push(mon.rttCur)
	mon.jitterHist.push(mon.jitter)
	mon.samples++
	mon.mu.Unlock()
}

func (mon *monitor) setPingOK(ok bool) {
	mon.mu.Lock()
	mon.pingOK = ok
	mon.mu.Unlock()
}

func (mon *monitor) gotReply() bool {
	mon.mu.Lock()
	defer mon.mu.Unlock()
	return mon.rttN > 0
}

func (mon *monitor) setReason(reason string) {
	mon.mu.Lock()
	if mon.reason == "" {
		mon.reason = reason
	}
	mon.mu.Unlock()
}

// snapshot is a consistent copy of the monitor for the API.
func (mon *monitor) snapshot() Live {
	mon.mu.Lock()
	defer mon.mu.Unlock()
	l := Live{ID: mon.id, State: mon.state, StartedAt: mon.startedAt, StartedBy: mon.startedBy, IP: mon.ip.String(),
		DNN: mon.dnn, Gateway: mon.gateway, Protocol: mon.protocol, Direction: mon.direction, UE: mon.ue,
		Samples: mon.samples, Command: mon.command, Status: mon.status, Reason: mon.reason, Stopped: mon.stopped, PingOK: mon.pingOK}
	if e := int(mon.now().Sub(mon.started).Seconds()); e > 0 {
		l.ElapsedS = e
	}
	if mon.sent > 0 {
		l.LossPct = float64(mon.lost) / float64(mon.sent) * 100
	}
	l.Throughput = Series{Current: mon.tput, History: mon.tputHist.slice()}
	l.Jitter = Series{Current: mon.jitter, History: mon.jitterHist.slice()}
	rtt := Series{Current: mon.rttCur, History: mon.rttHist.slice()}
	if mon.rttN > 0 {
		rtt.Min, rtt.Max, rtt.Avg = mon.rttMin, mon.rttMax, mon.rttSum/float64(mon.rttN)
	}
	l.RTT = rtt
	return l
}

// Manager starts and tracks the core's network monitors.
type Manager struct {
	c    Config
	mu   sync.Mutex
	runs map[string]*monitor
	done []string // finished monitor IDs, oldest first
	wg   sync.WaitGroup
}

// New builds a manager.
func New(c Config) *Manager {
	if c.IPerfBin == "" {
		c.IPerfBin = DefaultIPerfBin
	}
	if c.PingBin == "" {
		c.PingBin = DefaultPingBin
	}
	if c.Log == nil {
		c.Log = slog.New(slog.DiscardHandler)
	}
	if c.Env == nil {
		c.Env = []string{"LC_ALL=C"}
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	return &Manager{c: c, runs: map[string]*monitor{}}
}

// Limits are the iperf3 limits in force.
func (m *Manager) Limits(ctx context.Context) iperfrun.RunLimits {
	if m.c.Limits == nil {
		return iperfrun.DefaultLimits()
	}
	return m.c.Limits(ctx).Normalize()
}

// Cap is the safety duration a monitor runs to when none is asked for, in
// seconds: the shorter of SafetyCapS and the iperf3 plan's longest test.
func (m *Manager) Cap(ctx context.Context) int { return capFor(m.Limits(ctx)) }

func capFor(l iperfrun.RunLimits) int {
	c := l.MaxDurationS
	if c <= 0 || c > SafetyCapS {
		c = SafetyCapS
	}
	return c
}

// Available reports whether the iperf3 binary exists.
func (m *Manager) Available() bool {
	_, err := exec.LookPath(m.c.IPerfBin)
	return err == nil
}

// GatewayFor is the gateway address and data network name for a UE address
// (ok false: no pool holds it).
func (m *Manager) GatewayFor(ctx context.Context, ip netip.Addr) (gateway, dnn string, ok bool) {
	if m.c.Gateway == nil {
		return "", "", false
	}
	return m.c.Gateway(ctx, ip)
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Start validates a request and starts a monitor toward a UE. who is the user
// (for the record); the returned monitor is a snapshot.
func (m *Manager) Start(ctx context.Context, req StartRequest, who string) (*Live, error) {
	if req.Protocol == "" {
		req.Protocol = "tcp"
	}
	lim := m.Limits(ctx)
	dur := req.DurationS
	if dur <= 0 {
		dur = capFor(lim)
	}
	rr := iperfrun.RunRequest{IP: req.IP, Port: req.Port, Protocol: req.Protocol, Direction: req.Direction, RateMbit: req.RateMbit,
		Duration: dur, Streams: req.Streams, Length: req.Length}
	spec, err := iperfrun.Validate(rr, lim)
	if err != nil {
		return nil, err
	}
	if !m.Available() {
		return nil, iperfrun.ErrUnavailable
	}
	// Only an address inside a UE pool that a live session holds.
	if m.c.InPools == nil || !m.c.InPools(ctx, spec.IP) {
		return nil, iperfrun.ErrNoSession
	}
	var ue *speedlog.UE
	if m.c.Resolve != nil {
		ue = m.c.Resolve(ctx, spec.IP)
	}
	if ue == nil || !ue.Known {
		return nil, iperfrun.ErrNoSession
	}
	var ok bool
	if m.c.Gateway != nil {
		spec.Gateway, spec.DNN, ok = m.c.Gateway(ctx, spec.IP)
	}
	if !ok || spec.Gateway == "" {
		return nil, iperfrun.ErrNoSession
	}
	if spec.DNN == "" {
		spec.DNN = ue.DNN
	}

	now := m.c.Now().UTC()
	mon := &monitor{id: newID(), startedAt: now, started: now, startedBy: who, ip: spec.IP, dnn: spec.DNN,
		gateway: spec.Gateway, protocol: spec.Protocol, direction: req.Direction, ue: *ue, now: m.c.Now,
		command: "iperf3 " + strings.Join(spec.Args(), " "), state: StateRunning}

	m.mu.Lock()
	active := 0
	for _, x := range m.runs {
		x.mu.Lock()
		st, xip := x.state, x.ip
		x.mu.Unlock()
		if st != StateDone {
			active++
			if xip == mon.ip {
				m.mu.Unlock()
				return nil, iperfrun.ErrBusy
			}
		}
	}
	if active >= MaxConcurrent {
		m.mu.Unlock()
		return nil, iperfrun.ErrTooMany
	}
	timeout := time.Duration(dur)*time.Second + time.Duration(iperfrun.ConnectTimeoutMs)*time.Millisecond + 30*time.Second
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	mon.cancel = cancel
	m.runs[mon.id] = mon
	snap := mon.snapshot()
	m.mu.Unlock()

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer cancel()
		m.exec(rctx, mon, spec)
	}()
	m.c.Log.Info("network monitor started", "id", mon.id, "by", who, "ue", mon.ip.String(), "proto", mon.protocol, "dir", mon.direction, "duration_s", dur)
	return &snap, nil
}

// Stop ends a monitor (both commands are signalled and it is marked aborted).
func (m *Manager) Stop(id, who string) (*Live, error) {
	m.mu.Lock()
	mon := m.runs[id]
	m.mu.Unlock()
	if mon == nil {
		return nil, iperfrun.ErrNotFound
	}
	mon.mu.Lock()
	if mon.state == StateRunning {
		mon.state, mon.stopped, mon.stoppedBy = StateStopping, true, who
		if mon.cancel != nil {
			mon.cancel()
		}
	}
	mon.mu.Unlock()
	s := mon.snapshot()
	return &s, nil
}

// Get returns a monitor.
func (m *Manager) Get(id string) (*Live, error) {
	m.mu.Lock()
	mon := m.runs[id]
	m.mu.Unlock()
	if mon == nil {
		return nil, iperfrun.ErrNotFound
	}
	s := mon.snapshot()
	return &s, nil
}

// List returns the running monitors and the last finished ones, newest first.
func (m *Manager) List() []Live {
	m.mu.Lock()
	mons := make([]*monitor, 0, len(m.runs))
	for _, mon := range m.runs {
		mons = append(mons, mon)
	}
	m.mu.Unlock()
	out := make([]Live, 0, len(mons))
	for _, mon := range mons {
		out = append(out, mon.snapshot())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	return out
}

// Busy reports whether a monitor to ip is running.
func (m *Manager) Busy(ip string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, mon := range m.runs {
		mon.mu.Lock()
		st, xip := mon.state, mon.ip.String()
		mon.mu.Unlock()
		if st != StateDone && xip == ip {
			return true
		}
	}
	return false
}

// Wait blocks until every monitor has finished (for shutdown and tests).
func (m *Manager) Wait() { m.wg.Wait() }

// StopAll ends every running monitor.
func (m *Manager) StopAll() {
	m.mu.Lock()
	for _, mon := range m.runs {
		mon.mu.Lock()
		if mon.state == StateRunning {
			mon.state, mon.stopped, mon.stoppedBy = StateStopping, true, "shutdown"
			if mon.cancel != nil {
				mon.cancel()
			}
		}
		mon.mu.Unlock()
	}
	m.mu.Unlock()
}

// finish marks a monitor done and trims the remembered set.
func (m *Manager) finish(mon *monitor) {
	mon.mu.Lock()
	mon.state = StateDone
	switch {
	case mon.stopped:
		mon.status = iperflog.StatusAborted
		if mon.reason == "" {
			mon.reason = "stopped by " + mon.stoppedBy
		}
	case mon.reason != "":
		mon.status = iperflog.StatusFailed
	default:
		mon.status = iperflog.StatusOK
	}
	mon.mu.Unlock()

	m.mu.Lock()
	m.done = append(m.done, mon.id)
	for len(m.done) > keepFinished {
		delete(m.runs, m.done[0])
		m.done = m.done[1:]
	}
	m.mu.Unlock()
}

// exec runs iperf3 and ping under one context, samples once a second, and
// finishes when iperf3 ends (or a stop cancels it).
func (m *Manager) exec(rctx context.Context, mon *monitor, spec iperfrun.Spec) {
	ctx, cancel := context.WithCancel(rctx)
	defer cancel()
	defer m.finish(mon)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				mon.tick()
			}
		}
	}()
	go func() {
		defer wg.Done()
		m.runPing(ctx, mon, spec)
	}()

	m.runIPerf(ctx, mon, spec)
	cancel() // iperf3 ended: stop ping and the ticker
	wg.Wait()
}

// runIPerf runs the throughput client and feeds each interval's rate into the
// live snapshot. It returns when iperf3 ends.
func (m *Manager) runIPerf(ctx context.Context, mon *monitor, spec iperfrun.Spec) {
	cmd := exec.CommandContext(ctx, m.c.IPerfBin, spec.Args()...)
	cmd.Env = m.c.Env
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGINT) }
	cmd.WaitDelay = 5 * time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		mon.setReason("iperf3 output: " + errText(err.Error()))
		return
	}
	if err := cmd.Start(); err != nil {
		mon.setReason("iperf3 did not start: " + errText(err.Error()))
		return
	}
	parser := &iperflog.Parser{Client: true, PeerIP: mon.ip.String(), PeerPort: spec.Port, ServerAddr: spec.Gateway, RunID: mon.id}
	br := bufio.NewReaderSize(stdout, 64<<10)
	for {
		line, rerr := br.ReadBytes('\n')
		if len(line) > 0 && len(line) <= 4<<20 {
			for _, u := range parser.Line(line) {
				switch u.Kind {
				case iperflog.UpdateInterval:
					if u.Running != nil && u.Running.Last != nil {
						mon.setTput(intervalMbit(u.Running.Last))
					}
				case iperflog.UpdateError:
					mon.setReason(errText(u.Message))
				}
			}
		}
		if rerr != nil {
			break
		}
	}
	werr := cmd.Wait()
	if werr != nil && ctx.Err() == nil {
		mon.setReason("iperf3 failed: " + errText(werr.Error()))
	}
}

// runPing runs the latency probe and feeds each reply or loss into the live
// snapshot. It is best-effort: if ping is missing or lacks ICMP privileges the
// monitor keeps going with throughput only.
func (m *Manager) runPing(ctx context.Context, mon *monitor, spec iperfrun.Spec) {
	if _, err := exec.LookPath(m.c.PingBin); err != nil {
		mon.setPingOK(false)
		return
	}
	// -n no DNS, -O print a line for each unanswered probe, -i 1 once a second,
	// -I <gateway> bind the source to the data network's gateway address.
	cmd := exec.CommandContext(ctx, m.c.PingBin, "-n", "-O", "-i", "1", "-I", spec.Gateway, spec.IP.String())
	cmd.Env = m.c.Env
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		mon.setPingOK(false)
		return
	}
	if err := cmd.Start(); err != nil {
		mon.setPingOK(false)
		return
	}
	mon.setPingOK(true)
	sc := bufio.NewScanner(stdout)
	for sc.Scan() {
		rtt, kind := parsePingLine(sc.Text())
		switch kind {
		case pingReply:
			mon.addRTT(rtt)
		case pingLost:
			mon.addLoss()
		}
	}
	werr := cmd.Wait()
	if werr != nil && ctx.Err() == nil && !mon.gotReply() {
		mon.setPingOK(false)
	}
}

// intervalMbit is the interval's throughput in Mbit/s, whichever direction it
// carries (download sets down_bps, upload sets up_bps).
func intervalMbit(iv *iperflog.Interval) float64 {
	switch {
	case iv.DownBps != nil:
		return *iv.DownBps / 1e6
	case iv.UpBps != nil:
		return *iv.UpBps / 1e6
	}
	return 0
}

// pingKind is what one ping stdout line meant.
type pingKind int

const (
	pingOther pingKind = iota
	pingReply
	pingLost
)

// parsePingLine reads one iputils ping stdout line: a reply carries
// "time=<ms> ms", an unanswered probe under -O is a "no answer yet" line, and
// every other line (headers, the final statistics) is ignored.
func parsePingLine(line string) (float64, pingKind) {
	line = strings.TrimSpace(line)
	if i := strings.Index(line, "time="); i >= 0 {
		fields := strings.Fields(line[i+len("time="):])
		if len(fields) > 0 {
			if v, err := strconv.ParseFloat(fields[0], 64); err == nil {
				return v, pingReply
			}
		}
	}
	if strings.Contains(line, "no answer yet") {
		return 0, pingLost
	}
	return 0, pingOther
}

// errText trims iperf3's "error - ..." prefixes and caps the length.
func errText(s string) string {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "iperf3:"))
	s = strings.TrimSpace(strings.TrimPrefix(s, "error -"))
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}
