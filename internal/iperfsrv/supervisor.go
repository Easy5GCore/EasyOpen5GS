// Package iperfsrv is the core's iperf3 server: a supervisor, run by systemd
// as "easyopen5gs-agent iperf3 ...", that starts one iperf3 server process per
// gateway address and port (iperf3 serves one test at a time, so several
// instances on consecutive ports let several phones test at once), reads each
// one's --json-stream output and posts the live state and every finished test
// to the API's socket (internal/iperflog). It has no database access and runs
// as an unprivileged throwaway user; each process binds exactly one gateway
// address, so nothing listens on a management address.
package iperfsrv

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/iperflog"
)

// DefaultBin is the iperf3 binary the Ubuntu package installs.
const DefaultBin = "/usr/bin/iperf3"

// Config is what the unit passes.
type Config struct {
	Bin          string   // the iperf3 binary
	Addrs        []string // gateway addresses, one server set each
	BasePort     int
	Instances    int
	RcvTimeoutS  int // --rcv-timeout, seconds; 0: iperf3's default
	IdleTimeoutS int // --idle-timeout; 0: none
	BitrateMbit  int // --server-bitrate-limit in Mbit/s; 0: none
	MaxDurationS int // --server-max-duration; 0: none
	Socket       string
	// Post sends a message to the API (nil: iperflog.Post to Socket).
	Post func(ctx context.Context, m iperflog.Message) (uint64, error)
	// HasAddr reports whether the host has the address (nil: look at the interfaces).
	HasAddr func(addr string) bool
	Log     *slog.Logger
	// Heartbeat is how often an instance's state is repeated (default 10 s).
	Heartbeat time.Duration
	// Backoff bounds the restart delay of a failing instance.
	MinBackoff, MaxBackoff time.Duration
}

// Args are the iperf3 arguments of one server instance.
func (c Config) Args(addr string, port int) []string {
	a := []string{"-s", "-B", addr, "-p", strconv.Itoa(port), "--json-stream", "--forceflush"}
	if c.RcvTimeoutS > 0 {
		a = append(a, "--rcv-timeout", strconv.Itoa(c.RcvTimeoutS*1000))
	}
	if c.IdleTimeoutS > 0 {
		a = append(a, "--idle-timeout", strconv.Itoa(c.IdleTimeoutS))
	}
	if c.BitrateMbit > 0 {
		a = append(a, "--server-bitrate-limit", strconv.Itoa(c.BitrateMbit)+"M")
	}
	if c.MaxDurationS > 0 {
		a = append(a, "--server-max-duration", strconv.Itoa(c.MaxDurationS))
	}
	return a
}

// Command runs the supervisor with the unit's arguments.
func Command(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("iperf3", flag.ContinueOnError)
	var c Config
	fs.IntVar(&c.BasePort, "base-port", 5201, "port of the first instance")
	fs.IntVar(&c.Instances, "instances", 4, "instances per address, on consecutive ports")
	fs.IntVar(&c.RcvTimeoutS, "rcv-timeout", 0, "seconds without data before a test is ended (0: iperf3's default)")
	fs.IntVar(&c.IdleTimeoutS, "idle-timeout", 0, "seconds before a stuck instance restarts (0: never)")
	fs.IntVar(&c.BitrateMbit, "bitrate-limit", 0, "per-instance bit rate limit in Mbit/s (0: none)")
	fs.IntVar(&c.MaxDurationS, "max-duration", 0, "longest test in seconds (0: no limit)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c.Addrs = fs.Args()
	c.Bin = os.Getenv("EASYOPEN5GS_IPERF3_BIN")
	if c.Bin == "" {
		c.Bin = DefaultBin
	}
	c.Socket = os.Getenv("EASYOPEN5GS_IPERF3_INGEST")
	if c.Socket == "" {
		c.Socket = iperflog.IngestSocket
	}
	if len(c.Addrs) == 0 {
		return errors.New("iperf3: no gateway address to listen on")
	}
	if c.BasePort < 1 || c.BasePort > 65535 || c.Instances < 1 || c.Instances > 64 {
		return errors.New("iperf3: bad port or instance count")
	}
	for _, a := range c.Addrs {
		if ip := net.ParseIP(a); ip == nil || ip.To4() == nil {
			return fmt.Errorf("iperf3: %q is not an IPv4 address", a)
		}
	}
	c.Log = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey { // the journal stamps each line
			return slog.Attr{}
		}
		return a
	}}))
	return Run(ctx, c)
}

func (c *Config) defaults() {
	if c.Log == nil {
		c.Log = slog.New(slog.DiscardHandler)
	}
	if c.Post == nil {
		sock := c.Socket
		c.Post = func(ctx context.Context, m iperflog.Message) (uint64, error) { return iperflog.Post(ctx, sock, m) }
	}
	if c.HasAddr == nil {
		c.HasAddr = hostHasAddr
	}
	if c.Heartbeat <= 0 {
		c.Heartbeat = 10 * time.Second
	}
	if c.MinBackoff <= 0 {
		c.MinBackoff = time.Second
	}
	if c.MaxBackoff <= 0 {
		c.MaxBackoff = 30 * time.Second
	}
	if c.Bin == "" {
		c.Bin = DefaultBin
	}
}

// hostHasAddr reports whether addr is one of this host's addresses, by
// binding a throwaway UDP socket to it: the kernel refuses a bind to an
// address the host does not have (EADDRNOTAVAIL). It needs no netlink, which
// the unit's sandbox (RestrictAddressFamilies) does not allow, so listing the
// interface addresses would always fail there and the instance would wait for
// ever.
func hostHasAddr(addr string) bool {
	ip := net.ParseIP(addr)
	if ip == nil {
		return false
	}
	c, err := net.ListenUDP("udp", &net.UDPAddr{IP: ip})
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// Run supervises every instance until ctx ends.
func Run(ctx context.Context, c Config) error {
	c.defaults()
	var wg sync.WaitGroup
	for _, addr := range c.Addrs {
		for i := 0; i < c.Instances; i++ {
			wg.Add(1)
			go func(addr string, n int) {
				defer wg.Done()
				newInstance(c, addr, n).run(ctx)
			}(addr, i+1)
		}
	}
	c.Log.Info("iperf3 service started", "addresses", strings.Join(c.Addrs, ","), "ports", fmt.Sprintf("%d-%d", c.BasePort, c.BasePort+c.Instances-1))
	wg.Wait()
	return nil
}

type instance struct {
	c      Config
	addr   string
	port   int
	n      int
	parser *iperflog.Parser
	out    chan iperflog.Message
	state  string
	msg    string
	since  time.Time
	mu     sync.Mutex
}

func newInstance(c Config, addr string, n int) *instance {
	port := c.BasePort + n - 1
	return &instance{c: c, addr: addr, port: port, n: n, out: make(chan iperflog.Message, 64), since: time.Now(),
		parser: &iperflog.Parser{Instance: n, ServerAddr: addr, ServerPort: port}}
}

func (in *instance) setState(state, msg string) {
	in.mu.Lock()
	changed := in.state != state
	if changed {
		in.since = time.Now()
	}
	in.state, in.msg = state, msg
	st := iperflog.InstanceState{ServerAddr: in.addr, ServerPort: in.port, State: state, Message: msg, Since: in.since.UTC()}
	in.mu.Unlock()
	in.send(iperflog.Message{Kind: "instance", Instance: &st}, false)
}

// send queues a message for the poster; live and instance messages are
// dropped when the queue is full, results never are (they wait).
func (in *instance) send(m iperflog.Message, must bool) {
	if must {
		in.out <- m
		return
	}
	select {
	case in.out <- m:
	default:
	}
}

// poster delivers the queue in order. A result is retried a few times; live
// messages are tried once.
func (in *instance) poster(ctx context.Context, done chan<- struct{}) {
	defer close(done)
	for m := range in.out {
		tries := 1
		if m.Kind == "end" {
			tries = 4
		}
		for t := 0; t < tries; t++ {
			pc, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
			id, err := in.c.Post(pc, m)
			cancel()
			if err == nil {
				if m.Kind == "end" {
					in.c.Log.Info("test stored", "id", id, "client", m.Report.ClientIP, "port", in.port)
				}
				break
			}
			if errors.Is(err, iperflog.ErrNotAllowed) || errors.Is(err, iperflog.ErrInvalid) {
				in.c.Log.Warn("the API refused a message", "kind", m.Kind, "err", err)
				break
			}
			if t == tries-1 && m.Kind == "end" {
				in.c.Log.Error("a test result was lost", "client", m.Report.ClientIP, "err", err)
			} else if m.Kind == "end" {
				time.Sleep(time.Duration(t+1) * time.Second)
			}
		}
	}
}

func (in *instance) run(ctx context.Context) {
	done := make(chan struct{})
	go in.poster(ctx, done)
	hbCtx, stopHB := context.WithCancel(ctx)
	hbDone := make(chan struct{})
	go func() { defer close(hbDone); in.heartbeat(hbCtx) }()
	backoff := in.c.MinBackoff
	for ctx.Err() == nil {
		if !in.c.HasAddr(in.addr) {
			in.setState("waiting", "the address "+in.addr+" is not on this host yet")
			if !sleep(ctx, 2*time.Second) {
				break
			}
			continue
		}
		start := time.Now()
		err := in.runOnce(ctx)
		if ctx.Err() != nil {
			break
		}
		if time.Since(start) > 30*time.Second {
			backoff = in.c.MinBackoff
		}
		msg := "restarting"
		if err != nil {
			msg = err.Error()
		}
		in.c.Log.Warn("iperf3 server exited", "addr", in.addr, "port", in.port, "err", msg)
		in.setState("waiting", "restarting: "+msg)
		if !sleep(ctx, backoff) {
			break
		}
		backoff = min(backoff*2, in.c.MaxBackoff)
	}
	stopHB()
	<-hbDone
	in.setState("stopped", "")
	close(in.out)
	<-done
}

func (in *instance) heartbeat(ctx context.Context) {
	t := time.NewTicker(in.c.Heartbeat)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			in.mu.Lock()
			st := iperflog.InstanceState{ServerAddr: in.addr, ServerPort: in.port, State: in.state, Message: in.msg, Since: in.since.UTC()}
			in.mu.Unlock()
			if st.State != "" {
				in.send(iperflog.Message{Kind: "instance", Instance: &st}, false)
			}
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// runOnce starts the iperf3 process and reads it until it exits.
func (in *instance) runOnce(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, in.c.Bin, in.c.Args(in.addr, in.port)...)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 3 * time.Second
	// Writers rather than StdoutPipe: Wait then ends the copying (after
	// WaitDelay) even when something the process started still holds the pipe.
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	cmd.Stdout, cmd.Stderr = outW, errW
	if err := cmd.Start(); err != nil {
		return err
	}
	in.setState("listening", "")
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(errR)
		for sc.Scan() {
			if l := strings.TrimSpace(sc.Text()); l != "" {
				in.c.Log.Warn("iperf3", "port", in.port, "stderr", l)
			}
		}
		_, _ = io.Copy(io.Discard, errR)
	}()
	go func() {
		defer wg.Done()
		in.readStream(outR)
		_, _ = io.Copy(io.Discard, outR)
	}()
	werr := cmd.Wait()
	_ = outW.Close()
	_ = errW.Close()
	wg.Wait()
	for _, u := range in.parser.Close("the iperf3 server stopped during the test") {
		in.handle(u)
	}
	if ctx.Err() != nil {
		return nil
	}
	if werr == nil {
		werr = errors.New("exited")
	}
	return werr
}

// readStream feeds the parser line by line.
func (in *instance) readStream(r io.Reader) {
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			if len(line) > 4<<20 { // never keep a runaway line
				line = line[:0]
			}
			for _, u := range in.parser.Line(line) {
				in.handle(u)
			}
		}
		if err != nil {
			return
		}
	}
}

// handle reports one parsed update.
func (in *instance) handle(u iperflog.Update) {
	switch u.Kind {
	case iperflog.UpdateStart:
		r := *u.Running
		r.History = nil
		in.setState("busy", "")
		in.c.Log.Info("test started", "client", r.ClientIP, "port", in.port, "proto", r.Protocol, "dir", r.Direction, "streams", r.Streams)
		in.send(iperflog.Message{Kind: "live", Running: &r}, false)
	case iperflog.UpdateInterval:
		r := *u.Running
		r.History = nil
		in.send(iperflog.Message{Kind: "live", Running: &r}, false)
	case iperflog.UpdateEnd:
		in.c.Log.Info(u.Report.Test.Describe())
		in.send(iperflog.Message{Kind: "end", Report: u.Report}, true)
		in.setState("listening", "")
	case iperflog.UpdateError:
		in.c.Log.Warn("iperf3 refused or dropped a connection", "port", in.port, "error", u.Message)
	}
}
