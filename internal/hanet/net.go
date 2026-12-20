// Package hanet is the network and services part of an EasyOpen5GS HA pair:
// it makes a node's host match a role (internal/ha decides which). The
// active node holds the floating service addresses and runs the core; the
// standby holds neither. Everything that makes a node active lives under
// /run, so a node that boots is never active.
package hanet

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/ha"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hanode"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

// Source renders what a role needs from the replicated network
// configuration (network.Service).
type Source interface {
	RoleFiles(ctx context.Context, h network.HA) (network.RoleFiles, error)
}

// FRR applies a complete frr.conf through the product's own FRR path
// (frr-reload.py's delta: never a restart, never `systemctl reload frr`).
type FRR interface {
	ApplyFRR(ctx context.Context, conf string) error
}

// Paths are the files the node's activation touches (tests change them).
type Paths struct {
	// Marker exists only while the node is active.
	Marker string
	// DropinDir holds <file>.network.d/ha.conf with the floating addresses.
	DropinDir string
	// Applied records the role the network matches.
	Applied string
	// TargetWants lists the HA-managed units.
	TargetWants string
}

// DefaultPaths are the production paths.
func DefaultPaths() Paths {
	return Paths{Marker: hanode.ActiveMarker, DropinDir: hanode.NetworkDropinDir, Applied: hanode.AppliedFile, TargetWants: hanode.ActiveTargetWants}
}

// Net implements ha.Network for one node.
type Net struct {
	node  hanode.Node
	src   Source
	frr   FRR
	run   Runner
	paths Paths
	log   *slog.Logger
	now   func() time.Time
	// addrs lists the addresses of a link (the verification of the
	// drop-ins).
	addrs func(iface string) ([]netip.Addr, error)
	// settle is how long a link may take to take or lose an address.
	settle time.Duration

	mu    sync.Mutex
	since map[string]time.Time // unit -> first seen not active
	float floatCache
}

// Option configures a Net.
type Option func(*Net)

// WithRunner runs host commands through r.
func WithRunner(r Runner) Option { return func(n *Net) { n.run = r } }

// WithPaths changes the activation paths.
func WithPaths(p Paths) Option { return func(n *Net) { n.paths = p } }

// WithLogger logs the steps to l.
func WithLogger(l *slog.Logger) Option { return func(n *Net) { n.log = l } }

// WithClock replaces the clock.
func WithClock(now func() time.Time) Option { return func(n *Net) { n.now = now } }

// WithAddrs replaces the reading of a link's addresses.
func WithAddrs(f func(iface string) ([]netip.Addr, error)) Option {
	return func(n *Net) { n.addrs = f }
}

// WithSettle sets how long a link may take to take or lose an address.
func WithSettle(d time.Duration) Option { return func(n *Net) { n.settle = d } }

// New returns the network part of the node.
func New(node hanode.Node, src Source, frr FRR, opts ...Option) *Net {
	n := &Net{node: node, src: src, frr: frr, run: execRunner{}, paths: DefaultPaths(), log: slog.Default(), now: time.Now,
		addrs: linkAddrs, settle: 15 * time.Second, since: map[string]time.Time{}}
	for _, o := range opts {
		o(n)
	}
	return n
}

var _ ha.Network = (*Net)(nil)

func linkAddrs(iface string) ([]netip.Addr, error) {
	ifc, err := net.InterfaceByName(iface)
	if err != nil {
		return nil, err
	}
	as, err := ifc.Addrs()
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, a := range as {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			out = append(out, p.Addr())
		}
	}
	return out, nil
}

const dropinName = "ha.conf"

// DropinPath is where the floating addresses of the persistent .network file
// named file live while the node is active (dir: Paths.DropinDir).
func DropinPath(dir, file string) string { return filepath.Join(dir, file+".d", dropinName) }

// DropinContent is the drop-in of a link's floating addresses, exactly as
// activation writes it (so a drop-in written by the pairing is not
// rewritten by the controller).
func DropinContent(addrs []string) string { return dropin(addrs) }

// ApplyRole makes the host match role. RoleActive is activation with the
// given floating-interface OSPF cost; RoleStandby and RoleFault give
// everything back. It can be called again and again.
func (n *Net) ApplyRole(ctx context.Context, role ha.Role, cost int) error {
	switch role {
	case ha.RoleActive:
		if cost <= 0 {
			cost = ha.CostNormal
		}
		return n.activate(ctx, cost)
	case ha.RoleStandby, ha.RoleFault:
		return n.deactivate(ctx)
	}
	return fmt.Errorf("role %q is a transition, not a state the network can match", role)
}

// activate: frr.conf for the active role and cost, the floating addresses,
// the marker, the target.
func (n *Net) activate(ctx context.Context, cost int) error {
	h := network.HA{Node: n.node, Active: true, Cost: cost}
	n.log.Info("ha network: activating", "cost", cost)
	rf, err := n.src.RoleFiles(ctx, h)
	if err != nil {
		return fmt.Errorf("render the active role: %w", err)
	}
	if rf.FRRConf != "" {
		if err := n.node.CheckFRR(rf.FRRConf); err != nil {
			return err
		}
	}
	// A promotion (the marker is not there yet): a standby rendering that
	// runs now would go on changing units, ogstun and the host network
	// under the activation. Stopped before anything changes, and again once
	// the marker exists (no new one starts after that).
	_, statErr := os.Stat(n.paths.Marker)
	promoting := statErr != nil
	if promoting {
		n.stopRender(ctx)
	}
	n.setFloating(rf)
	if err := hanode.WriteApplied(n.paths.Applied, hanode.Applied{Active: true, Cost: cost}); err != nil {
		return fmt.Errorf("record the role: %w", err)
	}
	if err := n.applyFRR(ctx, rf, "active role, cost "+fmt.Sprint(cost)); err != nil {
		return err
	}
	if err := n.writeDropins(ctx, rf.Floating); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(n.paths.Marker), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(n.paths.Marker, []byte(n.now().UTC().Format(time.RFC3339)+"\n"), 0o644); err != nil {
		return fmt.Errorf("create the active marker: %w", err)
	}
	n.log.Info("ha network: created the active marker", "path", n.paths.Marker)
	if promoting {
		n.stopRender(ctx)
	}
	if _, err := n.run.Run(ctx, "systemctl", "start", hanode.ActiveTarget); err != nil {
		return fmt.Errorf("start the active target: %w", err)
	}
	n.log.Info("ha network: started the active target")
	return nil
}

// stopRender stops a running standby rendering (systemctl stop waits until
// it is gone; the unit's stop timeout bounds the wait). A failure is logged,
// not fatal: the rendering itself also stops at its next role check.
func (n *Net) stopRender(ctx context.Context) {
	if out, err := n.run.Run(ctx, "systemctl", "stop", hanode.RenderUnit); err != nil {
		n.log.Warn("ha network: stopping the standby rendering", "err", err, "output", strings.TrimSpace(out))
	}
}

// deactivate is the reverse, in the reverse order. Every step runs; the
// error reports what failed, so a caller never takes a half release for
// a clean one.
func (n *Net) deactivate(ctx context.Context) error {
	n.log.Info("ha network: deactivating")
	var errs []error
	step := func(what string, err error) {
		if err != nil {
			n.log.Error("ha network: "+what+" failed", "err", err)
			errs = append(errs, fmt.Errorf("%s: %w", what, err))
			return
		}
		n.log.Info("ha network: " + what)
	}
	units := n.units()
	_, err := n.run.Run(ctx, "systemctl", "stop", hanode.ActiveTarget)
	step("stopped the active target", err)
	// The units are PartOf the target; anything it did not take along
	// (started by hand while the target was down) is stopped too.
	if len(units) > 0 {
		_, err = n.run.Run(ctx, "systemctl", append([]string{"stop"}, units...)...)
		step("stopped the HA-managed units", err)
	}
	step("removed the active marker", removeIfExists(n.paths.Marker))
	h := network.HA{Node: n.node, Active: false, Cost: ha.CostNormal}
	rf, rerr := n.src.RoleFiles(ctx, h)
	if rerr == nil {
		n.setFloating(rf)
	}
	step("recorded the standby role", hanode.WriteApplied(n.paths.Applied, hanode.Applied{Active: false, Cost: ha.CostNormal}))
	step("removed the floating addresses", n.writeDropins(ctx, nil))
	if rerr != nil {
		step("rendered the standby role", rerr)
	} else {
		step("applied frr.conf for the standby role", n.applyFRR(ctx, rf, "standby role"))
	}
	return errors.Join(errs...)
}

func (n *Net) applyFRR(ctx context.Context, rf network.RoleFiles, what string) error {
	if rf.FRRConf == "" {
		n.log.Info("ha network: no dynamic routing configured; frr.conf left alone")
		return nil
	}
	if err := n.node.CheckFRR(rf.FRRConf); err != nil {
		return err
	}
	if err := n.frr.ApplyFRR(ctx, rf.FRRConf); err != nil {
		return fmt.Errorf("apply frr.conf (%s): %w", what, err)
	}
	n.log.Info("ha network: applied frr.conf", "role", what)
	return nil
}

// writeDropins makes the drop-ins under DropinDir exactly floating (file name
// -> addresses) and has networkd take the change: a reload, then a
// reconfigure of the links whose drop-in changed.
func (n *Net) writeDropins(ctx context.Context, floating map[string][]string) error {
	changed := map[string][]string{} // link -> addresses wanted (empty: none)
	// Stale first: a drop-in of ours for a file no longer floating.
	stale, _ := filepath.Glob(filepath.Join(n.paths.DropinDir, network.FilePrefix+"*.network.d", dropinName))
	for _, p := range stale {
		name := strings.TrimSuffix(filepath.Base(filepath.Dir(p)), ".d")
		if _, keep := floating[name]; keep {
			continue
		}
		if err := os.Remove(p); err != nil {
			return err
		}
		_ = os.Remove(filepath.Dir(p))
		changed[linkOf(name)] = nil
		n.log.Info("ha network: removed a floating-address drop-in", "file", name)
	}
	for name, addrs := range floating {
		dir := filepath.Join(n.paths.DropinDir, name+".d")
		want := dropin(addrs)
		p := filepath.Join(dir, dropinName)
		if old, err := os.ReadFile(p); err == nil && string(old) == want {
			continue
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(want), 0o644); err != nil {
			return err
		}
		changed[linkOf(name)] = addrs
		n.log.Info("ha network: wrote a floating-address drop-in", "file", name, "addresses", addrs)
	}
	if len(changed) == 0 {
		return nil
	}
	links := make([]string, 0, len(changed))
	for l := range changed {
		links = append(links, l)
	}
	slices.Sort(links)
	if _, err := n.run.Run(ctx, "networkctl", "reload"); err != nil {
		return err
	}
	if _, err := n.run.Run(ctx, "networkctl", append([]string{"reconfigure"}, links...)...); err != nil {
		return err
	}
	// The addresses are really there (or gone) before anything goes on.
	deadline := n.now().Add(n.settle)
	for {
		bad := n.addrMismatch(links, changed)
		if bad == "" {
			return nil
		}
		if n.now().After(deadline) {
			return fmt.Errorf("networkd did not settle: %s", bad)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (n *Net) addrMismatch(links []string, want map[string][]string) string {
	for _, l := range links {
		have, err := n.addrs(l)
		if err != nil {
			return fmt.Sprintf("%s: %v", l, err)
		}
		for _, a := range want[l] {
			p, _ := netip.ParsePrefix(a)
			if !slices.Contains(have, p.Addr()) {
				return fmt.Sprintf("%s lacks %s", l, a)
			}
		}
		if len(want[l]) == 0 {
			// Removed: no floating address may remain.
			for _, a := range have {
				if n.isFloating(a) {
					return fmt.Sprintf("%s still has %s", l, a)
				}
			}
		}
	}
	return ""
}

// dropin is the networkd drop-in of a link's floating addresses.
func dropin(addrs []string) string {
	var b strings.Builder
	b.WriteString("# Managed by EasyOpen5GS HA: the floating addresses of the active node. Lives under /run: gone after a reboot.\n[Network]\n")
	sorted := slices.Clone(addrs)
	slices.Sort(sorted)
	for _, a := range sorted {
		b.WriteString("Address=" + a + "\n")
	}
	return b.String()
}

// linkOf is the interface of a persistent file name.
func linkOf(file string) string {
	return strings.TrimSuffix(strings.TrimPrefix(file, network.FilePrefix), ".network")
}

func removeIfExists(p string) error {
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// units are the HA-managed units: the ones linked into the target.
func (n *Net) units() []string {
	ents, err := os.ReadDir(n.paths.TargetWants)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	slices.Sort(out)
	return out
}
