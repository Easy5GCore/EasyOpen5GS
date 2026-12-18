// Package ranblock is the radio block: it cuts the radios' signalling link to
// the core, per access technology, so the radios take their cells out of
// service. The core cannot switch a radio's RF off itself; commercial radios
// stop transmitting when their S1/NG link is lost and stay silent until it
// can be set up again.
//
//	4G: S1AP, SCTP 36412 to the MME (open5gs-mmed)
//	5G: NGAP, SCTP 38412 to the AMF (open5gs-amfd)
//
// The block is its own nftables table (inet easyopen5gs_ranblock, input hook)
// that drops inbound SCTP to those ports. No other component writes or
// flushes that table, so firewall changes, network applies and core
// deployments never touch it. Blocking a RAT also restarts its NF once so the
// existing SCTP associations close at once (the radios see the link go down
// immediately instead of after the SCTP heartbeat timeouts). Unblocking only
// deletes the rule: the radios retry S1/NG Setup on their own.
//
// The state is a JSON file (the source of truth) plus the rendered ruleset
// (loaded at boot by easyopen5gs-ranblock.service). The agent re-applies the
// block when it starts and re-checks it periodically.
package ranblock

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Table is the nftables table owned by this feature.
const Table = "easyopen5gs_ranblock"

// Default file locations.
const (
	StatePath   = "/etc/easyopen5gs/ranblock.json"
	RulesetPath = "/etc/easyopen5gs/ranblock.nft"
	AssocsPath  = "/proc/net/sctp/assocs"
)

// RAT names a blocked access technology.
const (
	RAT4G = "4g"
	RAT5G = "5g"
)

// Port, Unit and Protocol per RAT.
var rats = []struct {
	RAT, Unit, Proto string
	Port             int
}{
	{RAT4G, "open5gs-mmed.service", "S1AP", 36412},
	{RAT5G, "open5gs-amfd.service", "NGAP", 38412},
}

// Port returns the SCTP port the RAT's radios connect to.
func Port(rat string) int {
	for _, r := range rats {
		if r.RAT == rat {
			return r.Port
		}
	}
	return 0
}

// Unit returns the NF unit that terminates the RAT's radio link.
func Unit(rat string) string {
	for _, r := range rats {
		if r.RAT == rat {
			return r.Unit
		}
	}
	return ""
}

// RATState is one RAT's block.
type RATState struct {
	Blocked bool   `json:"blocked" doc:"The radios' link to the core is being dropped"`
	Since   string `json:"since,omitempty" doc:"RFC 3339 time the block was set"`
	By      string `json:"by,omitempty" doc:"Who set the block (the signed-in user or token name)"`
	Port    int    `json:"port" doc:"SCTP port that is dropped: 36412 (S1AP, MME) or 38412 (NGAP, AMF)"`
	Unit    string `json:"unit" doc:"The NF restarted once when the block was set, so existing associations close"`
	// InForce is the live check: the rule is loaded in the kernel now.
	InForce bool `json:"in_force" doc:"The drop rule is loaded in the kernel now; false while blocked means the agent is about to re-apply it"`
}

// State is the radio block for both RATs.
type BlockState struct {
	G4 RATState `json:"4g" doc:"4G: S1AP, SCTP 36412 to the MME"`
	G5 RATState `json:"5g" doc:"5G: NGAP, SCTP 38412 to the AMF"`
	// Table is the nftables table that holds the rules.
	Table string `json:"table" doc:"The nftables table the block lives in (inet)"`
}

// Any reports whether any RAT is blocked.
func (s BlockState) Any() bool { return s.G4.Blocked || s.G5.Blocked }

// Of returns the RAT's state.
func (s *BlockState) Of(rat string) *RATState {
	if rat == RAT5G {
		return &s.G5
	}
	return &s.G4
}

// Request asks for a change; nil leaves that RAT as it is.
type Request struct {
	G4 *bool `json:"4g,omitempty" doc:"true: block 4G (S1AP to the MME); false: unblock; omitted: unchanged"`
	G5 *bool `json:"5g,omitempty" doc:"true: block 5G (NGAP to the AMF); false: unblock; omitted: unchanged"`
}

// Runner is what the block needs from the host.
type Runner interface {
	// Run runs a command (nft, systemctl) and returns its output.
	Run(ctx context.Context, name string, args ...string) (string, error)
}

// Manager applies and persists the block.
type Manager struct {
	Runner      Runner
	StatePath   string
	RulesetPath string
	AssocsPath  string
	Now         func() time.Time
	// Log receives notes (may be nil).
	Log func(msg string, kv ...any)

	mu sync.Mutex
}

// NewManager returns a manager with the default paths.
func NewManager(r Runner) *Manager {
	return &Manager{Runner: r, StatePath: StatePath, RulesetPath: RulesetPath, AssocsPath: AssocsPath, Now: time.Now}
}

func (m *Manager) logf(msg string, kv ...any) {
	if m.Log != nil {
		m.Log(msg, kv...)
	}
}

// Render returns the nftables file for the state: "" when nothing is blocked.
// Loading it is idempotent (the table is declared, deleted and re-created).
func Render(s BlockState) string {
	if !s.Any() {
		return ""
	}
	var b strings.Builder
	b.WriteString("#!/usr/sbin/nft -f\n")
	b.WriteString("# Managed by easyopen5gs-agent (radio block). Do not edit.\n")
	fmt.Fprintf(&b, "table inet %s\n", Table)
	fmt.Fprintf(&b, "delete table inet %s\n", Table)
	fmt.Fprintf(&b, "table inet %s {\n\tchain input {\n\t\ttype filter hook input priority -10; policy accept;\n", Table)
	for _, r := range rats {
		if st := (&s).Of(r.RAT); st.Blocked {
			fmt.Fprintf(&b, "\t\tsctp dport %d counter drop comment \"radio block %s (%s)\"\n", r.Port, r.RAT, r.Proto)
		}
	}
	b.WriteString("\t}\n}\n")
	return b.String()
}

// fill sets the static fields.
func fill(s *BlockState) {
	s.Table = Table
	for _, r := range rats {
		st := s.Of(r.RAT)
		st.Port, st.Unit = r.Port, r.Unit
	}
}

// load reads the persisted state (the zero state when absent).
func (m *Manager) load() (BlockState, error) {
	var s BlockState
	b, err := os.ReadFile(m.StatePath)
	if errors.Is(err, fs.ErrNotExist) {
		fill(&s)
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, fmt.Errorf("%s: %w", m.StatePath, err)
	}
	fill(&s)
	s.G4.InForce, s.G5.InForce = false, false
	return s, nil
}

func writeAtomic(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".ranblock-*")
	if err != nil {
		return err
	}
	name := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		_ = os.Remove(name)
		return err
	}
	if err := f.Chmod(perm); err != nil {
		f.Close()
		_ = os.Remove(name)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	return os.Rename(name, path)
}

// save persists the state and the rendered ruleset.
func (m *Manager) save(s BlockState) error {
	persist := s
	persist.G4.InForce, persist.G5.InForce = false, false
	b, err := json.MarshalIndent(persist, "", "  ")
	if err != nil {
		return err
	}
	if err := writeAtomic(m.StatePath, append(b, '\n'), 0o640); err != nil {
		return err
	}
	rules := Render(s)
	if rules == "" {
		if err := os.Remove(m.RulesetPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	return writeAtomic(m.RulesetPath, []byte(rules), 0o640)
}

// kernelRules reports whether the table is loaded and which ports it drops.
func (m *Manager) kernelRules(ctx context.Context) (loaded bool, ports map[int]bool) {
	out, err := m.Runner.Run(ctx, "nft", "list", "table", "inet", Table)
	if err != nil {
		return false, nil
	}
	ports = map[int]bool{}
	for _, r := range rats {
		if strings.Contains(out, fmt.Sprintf("sctp dport %d", r.Port)) {
			ports[r.Port] = true
		}
	}
	return true, ports
}

// load into the kernel: replaces the table with the state's rules, or removes it.
func (m *Manager) applyKernel(ctx context.Context, s BlockState) error {
	if !s.Any() {
		loaded, _ := m.kernelRules(ctx)
		if loaded {
			if _, err := m.Runner.Run(ctx, "nft", "delete", "table", "inet", Table); err != nil {
				return err
			}
		}
		return nil
	}
	_, err := m.Runner.Run(ctx, "nft", "-f", m.RulesetPath)
	return err
}

// Associations counts the SCTP associations on a local port.
func (m *Manager) Associations(port int) int {
	f, err := os.Open(m.AssocsPath)
	if err != nil {
		return 0
	}
	defer f.Close()
	n := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fl := strings.Fields(sc.Text())
		// ASSOC SOCK STY SST ST HBKT ASSOC-ID TX_QUEUE RX_QUEUE UID INODE LPORT ...
		if len(fl) > 11 && fl[0] != "ASSOC" && fl[11] == fmt.Sprint(port) {
			n++
		}
	}
	return n
}

// restart restarts the RAT's NF so its associations close now.
func (m *Manager) restart(ctx context.Context, rat string) error {
	_, err := m.Runner.Run(ctx, "systemctl", "restart", Unit(rat))
	if err == nil {
		m.logf("radio block: restarted the NF so the radios' links close", "rat", rat, "unit", Unit(rat))
	}
	return err
}

// annotate sets InForce from the kernel.
func (m *Manager) annotate(ctx context.Context, s *BlockState) {
	loaded, ports := m.kernelRules(ctx)
	for _, r := range rats {
		st := s.Of(r.RAT)
		st.InForce = st.Blocked && loaded && ports[r.Port]
	}
}

// Status returns the persisted state with the live check.
func (m *Manager) Status(ctx context.Context) (BlockState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.load()
	if err != nil {
		return s, err
	}
	m.annotate(ctx, &s)
	return s, nil
}

// Set applies a request. A RAT that becomes blocked has its rule loaded and
// its NF restarted once; a RAT that becomes unblocked only loses its rule.
// Asking for the state a RAT already has changes nothing (no restart).
func (m *Manager) Set(ctx context.Context, req Request, by string) (BlockState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.load()
	if err != nil {
		return s, err
	}
	var newly []string
	now := m.Now().UTC().Format(time.RFC3339)
	for _, c := range []struct {
		rat string
		v   *bool
	}{{RAT4G, req.G4}, {RAT5G, req.G5}} {
		if c.v == nil {
			continue
		}
		st := s.Of(c.rat)
		switch {
		case *c.v && !st.Blocked:
			st.Blocked, st.Since, st.By = true, now, by
			newly = append(newly, c.rat)
		case !*c.v && st.Blocked:
			st.Blocked, st.Since, st.By = false, "", ""
		}
	}
	if err := m.save(s); err != nil {
		return s, err
	}
	if err := m.applyKernel(ctx, s); err != nil {
		return s, fmt.Errorf("load the radio block rules: %w", err)
	}
	var restartErr error
	for _, rat := range newly {
		if err := m.restart(ctx, rat); err != nil {
			restartErr = errors.Join(restartErr, err)
		}
	}
	m.annotate(ctx, &s)
	if restartErr != nil {
		return s, fmt.Errorf("the block is in force but restarting the NF failed (the radios' links close on their own after the SCTP timeouts): %w", restartErr)
	}
	return s, nil
}

// Reconcile makes the kernel match the persisted state: the agent runs it
// when it starts and periodically. Rules that are missing (a reboot, a
// flush by nftables.service) are loaded again, and then each blocked RAT's NF
// is restarted once if it still holds radio associations. It reports whether
// anything was changed.
func (m *Manager) Reconcile(ctx context.Context) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.load()
	if err != nil {
		return false, err
	}
	loaded, ports := m.kernelRules(ctx)
	if !s.Any() {
		if loaded {
			// A stale table (state file removed by hand): remove it.
			return true, m.applyKernel(ctx, s)
		}
		return false, nil
	}
	ok := loaded
	for _, r := range rats {
		if st := s.Of(r.RAT); st.Blocked != ports[r.Port] {
			ok = false
		}
	}
	if ok {
		return false, nil
	}
	// The ruleset file may be missing or stale: render it from the state.
	if err := m.save(s); err != nil {
		return false, err
	}
	if err := m.applyKernel(ctx, s); err != nil {
		return false, err
	}
	m.logf("radio block: rules re-applied")
	var restartErr error
	for _, r := range rats {
		if s.Of(r.RAT).Blocked && m.Associations(r.Port) > 0 {
			if err := m.restart(ctx, r.RAT); err != nil {
				restartErr = errors.Join(restartErr, err)
			}
		}
	}
	return true, restartErr
}

// Run reconciles now and then every interval until ctx ends.
func (m *Manager) Run(ctx context.Context, interval time.Duration) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		if _, err := m.Reconcile(ctx); err != nil {
			m.logf("radio block: reconcile failed", "err", err.Error())
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
