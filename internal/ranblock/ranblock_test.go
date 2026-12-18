package ranblock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeHost models the kernel's table and records commands.
type fakeHost struct {
	t        *testing.T
	ruleset  string // loaded table body ("" = not loaded)
	cmds     []string
	failUnit string
}

func (f *fakeHost) Run(_ context.Context, name string, args ...string) (string, error) {
	f.cmds = append(f.cmds, name+" "+strings.Join(args, " "))
	switch {
	case name == "nft" && len(args) > 0 && args[0] == "-f":
		b, err := os.ReadFile(args[1])
		if err != nil {
			return "", err
		}
		f.ruleset = string(b)
	case name == "nft" && args[0] == "list":
		if f.ruleset == "" {
			return "", errors.New("no such table")
		}
		return f.ruleset, nil
	case name == "nft" && args[0] == "delete":
		f.ruleset = ""
	case name == "systemctl" && args[0] == "restart":
		if args[1] == f.failUnit {
			return "", errors.New("boom")
		}
	}
	return "", nil
}

func (f *fakeHost) restarts() []string {
	var out []string
	for _, c := range f.cmds {
		if strings.HasPrefix(c, "systemctl restart ") {
			out = append(out, strings.TrimPrefix(c, "systemctl restart "))
		}
	}
	return out
}

func newMgr(t *testing.T) (*Manager, *fakeHost) {
	d := t.TempDir()
	f := &fakeHost{t: t}
	m := NewManager(f)
	m.StatePath = filepath.Join(d, "ranblock.json")
	m.RulesetPath = filepath.Join(d, "ranblock.nft")
	m.AssocsPath = filepath.Join(d, "assocs")
	m.Now = func() time.Time { return time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC) }
	return m, f
}

func ptr(b bool) *bool { return &b }

func TestRender(t *testing.T) {
	if Render(BlockState{}) != "" {
		t.Fatal("nothing blocked must render nothing")
	}
	s := BlockState{G4: RATState{Blocked: true}}
	r := Render(s)
	for _, w := range []string{"table inet easyopen5gs_ranblock", "delete table inet easyopen5gs_ranblock", "hook input", "sctp dport 36412 counter drop"} {
		if !strings.Contains(r, w) {
			t.Errorf("4G render lacks %q:\n%s", w, r)
		}
	}
	if strings.Contains(r, "38412") {
		t.Errorf("4G-only render mentions the NGAP port:\n%s", r)
	}
	s.G5.Blocked = true
	r = Render(s)
	if !strings.Contains(r, "36412") || !strings.Contains(r, "38412") {
		t.Errorf("both render: %s", r)
	}
}

func TestSetBlockRestartsOnceAndUnblockOnlyDeletes(t *testing.T) {
	m, f := newMgr(t)
	ctx := context.Background()
	st, err := m.Set(ctx, Request{G4: ptr(true)}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if !st.G4.Blocked || st.G4.By != "alice" || st.G4.Since != "2026-12-18T10:00:00Z" || !st.G4.InForce || st.G5.Blocked {
		t.Fatalf("state: %+v", st)
	}
	if got := f.restarts(); len(got) != 1 || got[0] != "open5gs-mmed.service" {
		t.Fatalf("restarts after 4G block: %v", got)
	}
	// Blocking again changes nothing and restarts nothing.
	if _, err := m.Set(ctx, Request{G4: ptr(true)}, "bob"); err != nil {
		t.Fatal(err)
	}
	if len(f.restarts()) != 1 {
		t.Fatalf("repeat block restarted again: %v", f.restarts())
	}
	st, _ = m.Status(ctx)
	if st.G4.By != "alice" {
		t.Fatalf("repeat block changed the owner: %+v", st.G4)
	}
	// 5G on top: the AMF restarts, the MME does not.
	if _, err := m.Set(ctx, Request{G5: ptr(true)}, "bob"); err != nil {
		t.Fatal(err)
	}
	if got := f.restarts(); len(got) != 2 || got[1] != "open5gs-amfd.service" {
		t.Fatalf("restarts: %v", got)
	}
	if !strings.Contains(f.ruleset, "36412") || !strings.Contains(f.ruleset, "38412") {
		t.Fatalf("kernel rules: %s", f.ruleset)
	}
	// Unblock 4G: rule removed, nothing restarted.
	n := len(f.restarts())
	st, err = m.Set(ctx, Request{G4: ptr(false)}, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if st.G4.Blocked || !st.G5.Blocked || len(f.restarts()) != n {
		t.Fatalf("after unblock 4G: %+v restarts %v", st, f.restarts())
	}
	if strings.Contains(f.ruleset, "36412") || !strings.Contains(f.ruleset, "38412") {
		t.Fatalf("kernel rules after unblock 4G: %s", f.ruleset)
	}
	// Unblock all: table deleted, files gone.
	if _, err := m.Set(ctx, Request{G5: ptr(false)}, "bob"); err != nil {
		t.Fatal(err)
	}
	if f.ruleset != "" {
		t.Fatalf("table still loaded: %s", f.ruleset)
	}
	if _, err := os.Stat(m.RulesetPath); !os.IsNotExist(err) {
		t.Fatalf("ruleset file remains: %v", err)
	}
	if len(f.restarts()) != n {
		t.Fatalf("unblock restarted an NF: %v", f.restarts())
	}
}

func TestRestartFailureKeepsBlock(t *testing.T) {
	m, f := newMgr(t)
	f.failUnit = "open5gs-mmed.service"
	st, err := m.Set(context.Background(), Request{G4: ptr(true)}, "a")
	if err == nil || !st.G4.Blocked || !st.G4.InForce {
		t.Fatalf("want the block in force with an error, got %+v, %v", st, err)
	}
}

func TestPersistsAndReconciles(t *testing.T) {
	m, f := newMgr(t)
	ctx := context.Background()
	if _, err := m.Set(ctx, Request{G4: ptr(true), G5: ptr(true)}, "a"); err != nil {
		t.Fatal(err)
	}
	// A fresh manager (agent restart) with the table intact does nothing.
	m2 := NewManager(f)
	m2.StatePath, m2.RulesetPath, m2.AssocsPath = m.StatePath, m.RulesetPath, m.AssocsPath
	f.cmds = nil
	if changed, err := m2.Reconcile(ctx); err != nil || changed || len(f.cmds) != 1 {
		t.Fatalf("intact: changed=%v err=%v cmds=%v", changed, err, f.cmds)
	}
	// A reboot or flush empties the kernel: the rules come back. With one
	// association on the S1AP port only the MME restarts.
	f.ruleset = ""
	f.cmds = nil
	assocs := "ASSOC SOCK STY SST ST HBKT ASSOC-ID TX_QUEUE RX_QUEUE UID INODE LPORT RPORT LADDRS <-> RADDRS HBINT INS OUTS MAXRT T1X T2X RTXC wmema wmemq sndbuf rcvbuf\n" +
		"aaaa bbbb 2 1 3 1 5 0 0 0 1 36412 36412 192.0.2.1 <-> 192.0.2.9 30000 2 2 10 0 0 0 1 1 212992 212992\n"
	if err := os.WriteFile(m.AssocsPath, []byte(assocs), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := m2.Reconcile(ctx)
	if err != nil || !changed {
		t.Fatalf("flushed: changed=%v err=%v", changed, err)
	}
	if !strings.Contains(f.ruleset, "36412") || !strings.Contains(f.ruleset, "38412") {
		t.Fatalf("rules not reloaded: %q", f.ruleset)
	}
	if got := f.restarts(); len(got) != 1 || got[0] != "open5gs-mmed.service" {
		t.Fatalf("restarts on reapply: %v", got)
	}
	// The ruleset file is rebuilt from the state when it is gone.
	f.ruleset = ""
	_ = os.Remove(m.RulesetPath)
	if _, err := m2.Reconcile(ctx); err != nil || !strings.Contains(f.ruleset, "38412") {
		t.Fatalf("file rebuilt: %v %q", err, f.ruleset)
	}
	// Nothing blocked but a stale table: removed.
	_ = os.Remove(m.StatePath)
	if changed, err := m2.Reconcile(ctx); err != nil || !changed || f.ruleset != "" {
		t.Fatalf("stale table: changed=%v err=%v rules=%q", changed, err, f.ruleset)
	}
}

func TestAssociationsCount(t *testing.T) {
	m, _ := newMgr(t)
	if m.Associations(36412) != 0 {
		t.Fatal("missing file counts 0")
	}
	row := func(p string) string {
		return "a b 2 1 3 1 5 0 0 0 1 " + p + " 1 192.0.2.1 <-> 192.0.2.9 30000 2 2 10 0 0 0 1 1 1 1\n"
	}
	_ = os.WriteFile(m.AssocsPath, []byte("ASSOC SOCK STY SST ST HBKT ASSOC-ID TX_QUEUE RX_QUEUE UID INODE LPORT RPORT\n"+row("38412")+row("38412")+row("36412")), 0o644)
	if m.Associations(38412) != 2 || m.Associations(36412) != 1 {
		t.Fatalf("counts %d %d", m.Associations(38412), m.Associations(36412))
	}
}

// Nothing else may flush or delete the block's table: the firewall and
// network apply code only ever touches "inet easyopen5gs", the NAT unit its
// own table, and nobody flushes the whole ruleset. A network apply, a core
// deployment or an upgrade therefore leaves the block in force.
func TestNoOneElseTouchesTheBlockTable(t *testing.T) {
	roots := []string{"../agent", "../network", "../provision", "../core", "../../packaging"}
	for _, root := range roots {
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || strings.HasSuffix(p, "_test.go") || strings.Contains(p, "testdata") {
				return nil
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return nil
			}
			for i, line := range strings.Split(string(b), "\n") {
				l := strings.TrimSpace(line)
				if strings.HasPrefix(l, "#") || strings.HasPrefix(l, "//") {
					continue
				}
				if strings.Contains(l, "flush ruleset") || strings.Contains(l, "nft flush") {
					t.Errorf("%s:%d flushes the whole ruleset: %s", p, i+1, l)
				}
				if strings.Contains(l, Table) && !strings.Contains(p, "ranblock") {
					t.Errorf("%s:%d mentions the block's table outside the block", p, i+1)
				}
			}
			return nil
		})
	}
}
