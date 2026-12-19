package iperfrun

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/iperflog"
	"github.com/Easy5GCore/EasyOpen5GS/internal/speedlog"
)

// DefaultBin is the iperf3 binary the Ubuntu package installs.
const DefaultBin = "/usr/bin/iperf3"

// keepFinished is how many finished runs the manager remembers for the UI.
const keepFinished = 20

// Run states.
const (
	StateRunning  = "running"
	StateStopping = "stopping"
	StateDone     = "done"
)

// Sink is where a run's live state and result go: the iperflog service.
type Sink interface {
	ApplyLive(ctx context.Context, r iperflog.Running) error
	DropLive(runID string)
	IngestRun(ctx context.Context, runID string, rep iperflog.Report) (*iperflog.Result, error)
	Resolve(ctx context.Context, ip netip.Addr) *speedlog.UE
	InPools(ctx context.Context, ip netip.Addr) bool
}

// Config wires a Manager.
type Config struct {
	// Bin is the iperf3 binary (empty: DefaultBin).
	Bin  string
	Sink Sink
	// Gateway returns the gateway address of the data network whose pool holds
	// ip, and its name (ok false: none does).
	Gateway func(ctx context.Context, ip netip.Addr) (gateway, dnn string, ok bool)
	// Limits are the limits in force now (nil: the hard bounds).
	Limits func(ctx context.Context) RunLimits
	// Env is the client's environment (nil: LC_ALL=C only).
	Env []string
	Log *slog.Logger
	Now func() time.Time
}

// Run is one core-initiated test, as the UI shows it.
type Run struct {
	ID        string      `json:"id"`
	State     string      `json:"state" enum:"running,stopping,done"`
	StartedAt time.Time   `json:"started_at"`
	StartedBy string      `json:"started_by"`
	IP        string      `json:"ip"`
	Port      int         `json:"port"`
	DNN       string      `json:"dnn"`
	Gateway   string      `json:"gateway" doc:"The core's address the client bound (-B)"`
	Protocol  string      `json:"protocol"`
	Direction string      `json:"direction" enum:"download,upload"`
	RateMbit  float64     `json:"rate_mbit"`
	Duration  int         `json:"duration_s"`
	Streams   int         `json:"streams"`
	Length    int         `json:"length"`
	Command   string      `json:"command" doc:"The iperf3 command line that runs (no shell is involved)"`
	ResultID  uint64      `json:"result_id" doc:"The stored result's ID once the run is done; 0 before, or when storing failed"`
	Status    string      `json:"status" doc:"ok, aborted or failed once done"`
	Reason    string      `json:"reason" doc:"Why a run did not finish"`
	Stopped   bool        `json:"stopped" doc:"A user stopped it"`
	UE        speedlog.UE `json:"ue"`
	cancel    context.CancelFunc
	stoppedBy string
}

// Manager starts and tracks the core's iperf3 clients.
type Manager struct {
	c    Config
	mu   sync.Mutex
	runs map[string]*Run
	done []string // finished run IDs, oldest first
	wg   sync.WaitGroup
}

// New builds a manager.
func New(c Config) *Manager {
	if c.Bin == "" {
		c.Bin = DefaultBin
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
	return &Manager{c: c, runs: map[string]*Run{}}
}

// Limits are the limits in force.
func (m *Manager) Limits(ctx context.Context) RunLimits {
	if m.c.Limits == nil {
		return DefaultLimits()
	}
	return m.c.Limits(ctx).Normalize()
}

// Available reports whether the iperf3 binary exists.
func (m *Manager) Available() bool {
	_, err := exec.LookPath(m.c.Bin)
	return err == nil
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Start validates a request and starts the test. who is the user (for the
// record); the returned run is a snapshot.
func (m *Manager) Start(ctx context.Context, req RunRequest, who string) (*Run, error) {
	lim := m.Limits(ctx)
	spec, err := Validate(req, lim)
	if err != nil {
		return nil, err
	}
	if !m.Available() {
		return nil, ErrUnavailable
	}
	// Only an address inside a UE pool that a live session holds.
	if m.c.Sink == nil || !m.c.Sink.InPools(ctx, spec.IP) {
		return nil, ErrNoSession
	}
	ue := m.c.Sink.Resolve(ctx, spec.IP)
	if ue == nil || !ue.Known {
		return nil, ErrNoSession
	}
	var ok bool
	if m.c.Gateway != nil {
		spec.Gateway, spec.DNN, ok = m.c.Gateway(ctx, spec.IP)
	}
	if !ok || spec.Gateway == "" {
		return nil, ErrNoSession
	}
	if spec.DNN == "" {
		spec.DNN = ue.DNN
	}

	r := &Run{ID: newID(), State: StateRunning, StartedAt: m.c.Now().UTC(), StartedBy: who, IP: spec.IP.String(), Port: spec.Port, DNN: spec.DNN,
		Gateway: spec.Gateway, Protocol: spec.Protocol, Direction: map[bool]string{true: "upload", false: "download"}[spec.Reverse],
		RateMbit: float64(spec.RateKbit) / 1000, Duration: spec.Duration, Streams: spec.Streams, Length: spec.Length,
		Command: "iperf3 " + strings.Join(spec.Args(), " "), UE: *ue}

	m.mu.Lock()
	active := 0
	for _, x := range m.runs {
		if x.State != StateDone {
			active++
			if x.IP == r.IP {
				m.mu.Unlock()
				return nil, ErrBusy
			}
		}
	}
	if active >= lim.MaxConcurrent {
		m.mu.Unlock()
		return nil, ErrTooMany
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Duration(spec.Duration)*time.Second+time.Duration(ConnectTimeoutMs)*time.Millisecond+30*time.Second)
	r.cancel = cancel
	m.runs[r.ID] = r
	snap := *r
	m.mu.Unlock()

	// Show it in the live view at once; iperf3's own start event replaces it.
	_ = m.c.Sink.ApplyLive(ctx, iperflog.Running{RunID: r.ID, InitiatedBy: iperflog.InitiatedCore, ServerAddr: spec.Gateway, ClientIP: r.IP, ClientPort: spec.Port,
		Protocol: spec.Protocol, Direction: dirOf(spec), Streams: spec.Streams, DurationS: float64(spec.Duration), TargetBps: uint64(spec.RateKbit) * 1000,
		StartedAt: r.StartedAt, History: []iperflog.Interval{}})

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer cancel()
		m.exec(rctx, r, spec)
	}()
	m.c.Log.Info("iperf3 test started", "run", r.ID, "by", who, "ue", r.IP, "port", r.Port, "proto", r.Protocol, "dir", r.Direction, "rate_mbit", r.RateMbit)
	return &snap, nil
}

// dirOf is the test's direction from the phone's view.
func dirOf(s Spec) string {
	if s.Reverse {
		return iperflog.DirUpload
	}
	return iperflog.DirDownload
}

// Stop ends a run (iperf3 gets SIGINT and the test is stored as aborted).
func (m *Manager) Stop(id, who string) (*Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.runs[id]
	if r == nil {
		return nil, ErrNotFound
	}
	if r.State == StateRunning {
		r.State, r.Stopped, r.stoppedBy = StateStopping, true, who
		r.cancel()
	}
	c := *r
	return &c, nil
}

// Get returns a run.
func (m *Manager) Get(id string) (*Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.runs[id]
	if r == nil {
		return nil, ErrNotFound
	}
	c := *r
	return &c, nil
}

// List returns the running tests and the last finished ones, newest first.
func (m *Manager) List() []Run {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Run{}
	for _, r := range m.runs {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	return out
}

// Busy reports whether a test to ip is running.
func (m *Manager) Busy(ip string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.runs {
		if r.State != StateDone && r.IP == ip {
			return true
		}
	}
	return false
}

// Wait blocks until every run has finished (for shutdown and tests).
func (m *Manager) Wait() { m.wg.Wait() }

// StopAll ends every running test.
func (m *Manager) StopAll() {
	m.mu.Lock()
	for _, r := range m.runs {
		if r.State == StateRunning {
			r.State, r.Stopped, r.stoppedBy = StateStopping, true, "shutdown"
			r.cancel()
		}
	}
	m.mu.Unlock()
}

func (m *Manager) finish(r *Run, res *iperflog.Result, status, reason string) {
	m.mu.Lock()
	r.State, r.Status, r.Reason = StateDone, status, reason
	if res != nil {
		r.ResultID = res.ID
	}
	m.done = append(m.done, r.ID)
	for len(m.done) > keepFinished {
		delete(m.runs, m.done[0])
		m.done = m.done[1:]
	}
	m.mu.Unlock()
}

// errText turns iperf3's "error - unable to connect..." into a sentence.
func errText(s string) string {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "iperf3:"))
	s = strings.TrimSpace(strings.TrimPrefix(s, "error -"))
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// exec runs the iperf3 client and stores the result.
func (m *Manager) exec(ctx context.Context, r *Run, spec Spec) {
	sink := m.c.Sink
	defer sink.DropLive(r.ID)
	cmd := exec.CommandContext(ctx, m.c.Bin, spec.Args()...)
	cmd.Env = m.c.Env
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGINT) }
	cmd.WaitDelay = 5 * time.Second
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	cmd.Stdout, cmd.Stderr = outW, errW
	started := m.c.Now().UTC()
	fail := func(reason string) {
		m.mu.Lock()
		stopped, by := r.Stopped, r.stoppedBy
		m.mu.Unlock()
		status := iperflog.StatusFailed
		if stopped {
			status, reason = iperflog.StatusAborted, "stopped by "+by
		}
		rep := iperflog.Report{Test: iperflog.Test{Time: started, ClientIP: r.IP, ClientPort: spec.Port, ServerAddr: spec.Gateway, Protocol: spec.Protocol,
			Direction: dirOf(spec), Streams: spec.Streams, DurationS: float64(spec.Duration), BlockSize: spec.Length, TargetBps: uint64(spec.RateKbit) * 1000,
			Status: status, Reason: reason, InitiatedBy: iperflog.InitiatedCore, StartedBy: r.StartedBy, Intervals: []iperflog.Interval{}}}
		res, err := sink.IngestRun(context.WithoutCancel(ctx), r.ID, rep)
		if err != nil {
			m.c.Log.Warn("iperf3 test result not stored", "run", r.ID, "err", err)
		}
		m.finish(r, res, status, reason)
	}
	if err := cmd.Start(); err != nil {
		fail("iperf3 did not start: " + errText(err.Error()))
		return
	}
	parser := &iperflog.Parser{Client: true, PeerIP: r.IP, PeerPort: spec.Port, ServerAddr: spec.Gateway, RunID: r.ID}
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		report  *iperflog.Report
		lastErr string
		stderr  string
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(errR)
		for sc.Scan() {
			mu.Lock()
			if l := strings.TrimSpace(sc.Text()); l != "" && len(stderr) < 1000 {
				stderr += l + " "
			}
			mu.Unlock()
		}
		_, _ = io.Copy(io.Discard, errR)
	}()
	handle := func(u iperflog.Update) {
		switch u.Kind {
		case iperflog.UpdateStart, iperflog.UpdateInterval:
			run := *u.Running
			run.History = nil
			_ = sink.ApplyLive(ctx, run)
		case iperflog.UpdateEnd:
			mu.Lock()
			report = u.Report
			mu.Unlock()
		case iperflog.UpdateError:
			mu.Lock()
			lastErr = u.Message
			mu.Unlock()
		}
	}
	go func() {
		defer wg.Done()
		br := bufio.NewReaderSize(outR, 64<<10)
		for {
			line, err := br.ReadBytes('\n')
			if len(line) > 0 && len(line) <= 4<<20 {
				for _, u := range parser.Line(line) {
					handle(u)
				}
			}
			if err != nil {
				break
			}
		}
		_, _ = io.Copy(io.Discard, outR)
	}()
	werr := cmd.Wait()
	_ = outW.Close()
	_ = errW.Close()
	wg.Wait()
	m.mu.Lock()
	stopped, by := r.Stopped, r.stoppedBy
	m.mu.Unlock()
	reason := "stopped by " + by
	for _, u := range parser.Close(reason) {
		handle(u)
	}
	mu.Lock()
	rep, msg, se := report, lastErr, strings.TrimSpace(stderr)
	mu.Unlock()
	if rep == nil {
		switch {
		case stopped:
			msg = reason
		case msg != "":
			msg = errText(msg)
		case se != "":
			msg = errText(se)
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			msg = "the test did not finish in time"
		case werr != nil:
			msg = "iperf3 failed: " + errText(werr.Error())
		default:
			msg = "iperf3 ended without a report"
		}
		fail(msg)
		return
	}
	rep.StartedBy = r.StartedBy
	rep.BlockSize = max(rep.BlockSize, 0)
	if stopped && rep.Status != iperflog.StatusFailed {
		rep.Status, rep.Reason = iperflog.StatusAborted, reason
	}
	res, err := sink.IngestRun(context.WithoutCancel(ctx), r.ID, *rep)
	if err != nil {
		m.c.Log.Warn("iperf3 test result not stored", "run", r.ID, "err", err)
		m.finish(r, nil, rep.Status, fmt.Sprintf("the result was not stored: %v", err))
		return
	}
	m.finish(r, res, rep.Status, rep.Reason)
	m.c.Log.Info(rep.Test.Describe(), "run", r.ID)
}

// GatewayFor is the gateway address and data network name for a UE address
// (ok false: no pool holds it).
func (m *Manager) GatewayFor(ctx context.Context, ip netip.Addr) (gateway, dnn string, ok bool) {
	if m.c.Gateway == nil {
		return "", "", false
	}
	return m.c.Gateway(ctx, ip)
}
