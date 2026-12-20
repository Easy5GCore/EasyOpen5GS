package hanet

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/ha"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hanode"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

func testNode() hanode.Node {
	a := netip.MustParseAddr
	return hanode.Node{ID: hanode.B, Hostname: "b", Management: a("192.0.2.231"), Transit: a("198.51.100.231"), Loopback: a("203.0.113.30"), Link: a("203.0.113.31"),
		Peer: hanode.Peer{ID: hanode.A, Hostname: "a", Management: a("192.0.2.229"), Transit: a("198.51.100.229"), Loopback: a("203.0.113.47"), Link: a("203.0.113.48"), VMID: 201}}
}

// host is a fake host: it records what is done to it, in order.
type host struct {
	t      *testing.T
	paths  Paths
	events []string
	// per-command failures
	failFRR   error
	failStart error
	// answers of systemctl is-active, by unit (default "active")
	state map[string]string
	// the conf the source renders per role
	floating map[string][]string
}

func (h *host) Run(_ context.Context, name string, args ...string) (string, error) {
	cmd := name + " " + strings.Join(args, " ")
	h.events = append(h.events, cmd)
	switch {
	case cmd == "systemctl start "+hanode.ActiveTarget:
		if _, err := os.Stat(h.paths.Marker); err != nil {
			h.t.Errorf("the target started without the active marker")
		}
		return "", h.failStart
	case name == "systemctl" && args[0] == "is-active":
		var out []string
		for _, u := range args[1:] {
			s := h.state[u]
			if s == "" {
				s = "active"
			}
			out = append(out, s)
		}
		return strings.Join(out, "\n") + "\n", nil
	case name == "systemctl" && args[0] == "show":
		var b strings.Builder
		for _, u := range args[3:] {
			ls := "loaded"
			if h.state[u] == "missing" {
				ls = "not-found"
			}
			b.WriteString("Id=" + u + "\nLoadState=" + ls + "\n\n")
		}
		return b.String(), nil
	}
	return "", nil
}

func (h *host) RoleFiles(_ context.Context, r network.HA) (network.RoleFiles, error) {
	conf := "router-conf active=" + map[bool]string{true: "yes", false: "no"}[r.Active] + " cost=" + string(rune('0'+r.Cost/5)) + "\n"
	return network.RoleFiles{FRRConf: conf, Floating: h.floating}, nil
}

func (h *host) ApplyFRR(_ context.Context, conf string) error {
	h.events = append(h.events, "frr "+strings.TrimSpace(conf))
	return h.failFRR
}

// addrs reads what networkd would have configured from the drop-ins.
var addrRe = regexp.MustCompile(`(?m)^Address=(\S+)$`)

func (h *host) addrs(iface string) ([]netip.Addr, error) {
	b, err := os.ReadFile(filepath.Join(h.paths.DropinDir, network.FilePrefix+iface+".network.d", dropinName))
	if err != nil {
		return nil, nil
	}
	var out []netip.Addr
	for _, m := range addrRe.FindAllStringSubmatch(string(b), -1) {
		out = append(out, netip.MustParsePrefix(m[1]).Addr())
	}
	return out, nil
}

func newHost(t *testing.T) (*host, *Net) {
	t.Helper()
	dir := t.TempDir()
	h := &host{t: t, state: map[string]string{}, paths: Paths{
		Marker: filepath.Join(dir, "run", "active"), DropinDir: filepath.Join(dir, "networkd"),
		Applied: filepath.Join(dir, "run", "applied.json"), TargetWants: filepath.Join(dir, "wants")}}
	h.floating = map[string][]string{
		network.FilePrefix + "dummy-amf.network": {"192.0.2.32/32"},
		network.FilePrefix + "dummy-mme.network": {"192.0.2.30/32"},
	}
	if err := os.MkdirAll(h.paths.TargetWants, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"open5gs-amfd.service", "open5gs-mmed.service"} {
		if err := os.Symlink("/etc/systemd/system/"+u, filepath.Join(h.paths.TargetWants, u)); err != nil {
			t.Fatal(err)
		}
	}
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	n := New(testNode(), h, h, WithRunner(h), WithPaths(h.paths), WithAddrs(h.addrs), WithSettle(time.Second),
		WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))), WithClock(func() time.Time { clock = clock.Add(time.Second); return clock }))
	return h, n
}

func (h *host) cmds() []string {
	var out []string
	for _, e := range h.events {
		if !strings.HasPrefix(e, "systemctl is-active") {
			out = append(out, e)
		}
	}
	return out
}

func TestActivate(t *testing.T) {
	h, n := newHost(t)
	if err := n.ApplyRole(t.Context(), ha.RoleActive, ha.CostPromoted); err != nil {
		t.Fatal(err)
	}
	// A promotion stops a running standby rendering first, and again once
	// the marker exists (it cannot start after that).
	want := []string{
		"systemctl stop " + hanode.RenderUnit,
		"frr router-conf active=yes cost=1",
		"networkctl reload",
		"networkctl reconfigure dummy-amf dummy-mme",
		"systemctl stop " + hanode.RenderUnit,
		"systemctl start " + hanode.ActiveTarget,
	}
	if got := h.cmds(); !slices.Equal(got, want) {
		t.Fatalf("steps:\n%q\nwant\n%q", got, want)
	}
	b, err := os.ReadFile(filepath.Join(h.paths.DropinDir, network.FilePrefix+"dummy-amf.network.d", "ha.conf"))
	if err != nil || !strings.Contains(string(b), "[Network]\nAddress=192.0.2.32/32\n") {
		t.Fatalf("drop-in: %q %v", b, err)
	}
	if _, err := os.Stat(h.paths.Marker); err != nil {
		t.Fatal("no marker")
	}
	if a, ok := hanode.ReadApplied(h.paths.Applied); !ok || !a.Active || a.Cost != ha.CostPromoted {
		t.Fatalf("applied: %+v", a)
	}
	// Again (the reconcile of an active node): nothing for networkd to do,
	// no rendering to stop, everything else is repeated.
	h.events = nil
	if err := n.ApplyRole(t.Context(), ha.RoleActive, ha.CostPromoted); err != nil {
		t.Fatal(err)
	}
	if got := h.cmds(); !slices.Equal(got, []string{"frr router-conf active=yes cost=1", "systemctl start " + hanode.ActiveTarget}) {
		t.Fatalf("second call: %q", got)
	}
}

func TestActivateFailsClosed(t *testing.T) {
	h, n := newHost(t)
	h.failFRR = errors.New("frr-reload failed")
	if err := n.ApplyRole(t.Context(), ha.RoleActive, ha.CostPromoted); err == nil {
		t.Fatal("a failed FRR apply must fail the activation")
	}
	for _, p := range []string{h.paths.Marker, filepath.Join(h.paths.DropinDir, network.FilePrefix+"dummy-amf.network.d")} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s exists after a failed activation: nothing may be announced or started", p)
		}
	}
	for _, e := range h.events {
		if strings.HasPrefix(e, "systemctl start") || strings.HasPrefix(e, "networkctl") {
			t.Errorf("ran %q after the failure", e)
		}
	}
}

func TestActivateRefusesAnotherNodesRouterID(t *testing.T) {
	h, n := newHost(t)
	n.src = srcFunc(func(network.HA) network.RoleFiles {
		return network.RoleFiles{FRRConf: "router ospf\n ospf router-id 198.51.100.229\nexit\n"}
	})
	if err := n.ApplyRole(t.Context(), ha.RoleActive, 10); err == nil || !strings.Contains(err.Error(), "router id") {
		t.Fatalf("got %v", err)
	}
	if len(h.events) != 0 {
		t.Fatalf("applied something: %q", h.events)
	}
}

type srcFunc func(network.HA) network.RoleFiles

func (f srcFunc) RoleFiles(_ context.Context, h network.HA) (network.RoleFiles, error) {
	return f(h), nil
}

func TestDeactivate(t *testing.T) {
	for _, role := range []ha.Role{ha.RoleStandby, ha.RoleFault} {
		h, n := newHost(t)
		if err := n.ApplyRole(t.Context(), ha.RoleActive, ha.CostPromoted); err != nil {
			t.Fatal(err)
		}
		h.events = nil
		if err := n.ApplyRole(t.Context(), role, ha.CostPromoted); err != nil {
			t.Fatal(err)
		}
		want := []string{
			"systemctl stop " + hanode.ActiveTarget,
			"systemctl stop open5gs-amfd.service open5gs-mmed.service",
			"networkctl reload",
			"networkctl reconfigure dummy-amf dummy-mme",
			"frr router-conf active=no cost=2", // the standby role, at the normal cost
		}
		if got := h.cmds(); !slices.Equal(got, want) {
			t.Fatalf("%s steps:\n%q\nwant\n%q", role, got, want)
		}
		if _, err := os.Stat(h.paths.Marker); err == nil {
			t.Fatal("marker left behind")
		}
		if ents, _ := filepath.Glob(filepath.Join(h.paths.DropinDir, "*", "ha.conf")); len(ents) != 0 {
			t.Fatalf("drop-ins left behind: %v", ents)
		}
		if a, ok := hanode.ReadApplied(h.paths.Applied); !ok || a.Active || a.Cost != ha.CostNormal {
			t.Fatalf("applied: %+v", a)
		}
		// Idempotent.
		h.events = nil
		if err := n.ApplyRole(t.Context(), role, 0); err != nil {
			t.Fatal(err)
		}
		for _, e := range h.events {
			if strings.HasPrefix(e, "networkctl") {
				t.Errorf("a second release touched networkd: %q", e)
			}
		}
	}
}

// A release that fails is an error, but every step is still taken.
func TestDeactivateReportsFailureAfterAllSteps(t *testing.T) {
	h, n := newHost(t)
	if err := n.ApplyRole(t.Context(), ha.RoleActive, ha.CostPromoted); err != nil {
		t.Fatal(err)
	}
	h.failFRR = errors.New("frr down")
	err := n.ApplyRole(t.Context(), ha.RoleStandby, ha.CostNormal)
	if err == nil || !strings.Contains(err.Error(), "frr down") {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(h.paths.Marker); err == nil {
		t.Fatal("the marker must be gone even when FRR failed")
	}
}

func TestApplyRoleRejectsTransitions(t *testing.T) {
	_, n := newHost(t)
	for _, r := range []ha.Role{ha.RolePromoting, ha.RoleDemoting, "bogus"} {
		if err := n.ApplyRole(t.Context(), r, 10); err == nil {
			t.Errorf("role %q accepted", r)
		}
	}
}
