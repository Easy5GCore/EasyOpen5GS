package hapair

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/Easy5GCore/EasyOpen5GS/internal/ha"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hanet"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hanode"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

// The pieces the commands are made of. Each is idempotent and goes through
// run, so a dry run says what it would do.

// wireGuardKey makes sure this node has its WireGuard key and returns the
// public key ("" in a dry run that would create it).
func (r *run) wireGuardKey() (string, error) {
	if b, err := r.read(hanode.WireGuardKeyFile); err == nil {
		pub, err := WireGuardPublic(string(b))
		if err != nil {
			return "", fmt.Errorf("%s: %w", hanode.WireGuardKeyFile, err)
		}
		// The key stays; its owner and mode are put right.
		if _, err := r.write(file{path: hanode.WireGuardKeyFile, data: b, mode: 0o640, group: WireGuardGroup}); err != nil {
			return "", err
		}
		return pub, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	priv, err := NewWireGuardKey()
	if err != nil {
		return "", err
	}
	if _, err := r.write(file{path: hanode.WireGuardKeyFile, data: []byte(priv + "\n"), mode: 0o640, group: WireGuardGroup}); err != nil {
		return "", err
	}
	if r.dry {
		return "", nil
	}
	return WireGuardPublic(priv)
}

// ownWireGuardPublic reads this node's public key without creating one.
func (r *run) ownWireGuardPublic() (string, error) {
	b, err := r.read(hanode.WireGuardKeyFile)
	if err != nil {
		return "", err
	}
	return WireGuardPublic(string(b))
}

// secretFile is a root-only file under /etc/easyopen5gs/ha.
func secretFile(path string, data []byte) file {
	return file{path: path, data: data, mode: 0o600, dirMode: 0o700}
}

// nodeYAML writes the node identity. An existing, different identity is
// refused unless replace: the node belongs to another pair.
func (r *run) nodeYAML(n hanode.Node, replace bool) (bool, error) {
	b, err := marshalNode(n)
	if err != nil {
		return false, err
	}
	if cur, err := hanode.Load(r.path(hanode.Path)); err == nil {
		if !sameNode(cur, n) && !replace {
			return false, fmt.Errorf("%s already holds another identity (node %s, peer %s): this node belongs to a pair already", hanode.Path, cur.ID, cur.Peer.Management)
		}
	} else if !errors.Is(err, hanode.ErrNotPaired) && !replace {
		return false, fmt.Errorf("%s: %w", hanode.Path, err)
	}
	// Readable by the API (its group owns /etc/easyopen5gs): no secrets.
	return r.write(file{path: hanode.Path, data: b, mode: 0o644})
}

func sameNode(a, b hanode.Node) bool {
	ab, _ := yaml.Marshal(a)
	bb, _ := yaml.Marshal(b)
	return string(ab) == string(bb)
}

// pairKey makes sure the pair key exists (a new one, or the given one).
func (r *run) pairKey(given string) error {
	if given != "" {
		_, err := r.write(secretFile(ha.PairKeyFile, []byte(given+"\n")))
		return err
	}
	if b, err := r.read(ha.PairKeyFile); err == nil && len(strings.TrimSpace(string(b))) == 64 {
		_, err := r.write(secretFile(ha.PairKeyFile, b))
		return err
	}
	k, err := NewPairKey()
	if err != nil {
		return err
	}
	_, err = r.write(secretFile(ha.PairKeyFile, []byte(k+"\n")))
	return err
}

// checkFencing reads the peer VM's state through the hypervisor with fc (a
// read, never a stop, also in a dry run): a wrong API address, token, ACL or
// certificate fingerprint fails here, before anything changes, not on the
// day a failover needs the fencing.
func (r *run) checkFencing(ctx context.Context, fc ha.FenceConfig) error {
	if r.env.Hypervisor == nil {
		return nil
	}
	f, err := r.env.Hypervisor(fc)
	if err != nil {
		return fmt.Errorf("fencing settings: %w", err)
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	state, lock, err := f.PeerState(cctx)
	if err != nil {
		return fmt.Errorf("fencing does not work: the hypervisor does not answer for the peer's VM %d: %w", fc.PeerVMID, err)
	}
	if lock != "" {
		state += " (locked: " + lock + ")"
	}
	r.note("fencing works: the hypervisor reports the peer's VM %d %s", fc.PeerVMID, state)
	return nil
}

// fence writes the fencing settings after checking them.
func (r *run) fence(fc ha.FenceConfig) error {
	if err := fc.Validate(); err != nil {
		return fmt.Errorf("fencing settings: %w", err)
	}
	b, err := yaml.Marshal(fc)
	if err != nil {
		return err
	}
	_, err = r.write(secretFile(ha.FenceFile, append([]byte("# EasyOpen5GS HA fencing (Proxmox API token): root only.\n"), b...)))
	return err
}

// ------------------------------------------------------- floating addresses

var addressLine = regexp.MustCompile(`(?m)^Address=(\S+)\s*$`)

// floatingFiles reads the persistent dummy .network files and returns their
// floating service addresses by file name: every IPv4 /32 that is neither
// the node's loopback nor its link address (what an HA node keeps under
// /run). Exactly the addresses the files carry: the drop-ins written from
// them leave the links as they are.
func (r *run) floatingFiles(n hanode.Node) (map[string][]string, error) {
	ents, err := os.ReadDir(r.path(NetworkDir))
	if errors.Is(err, os.ErrNotExist) {
		return map[string][]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, e := range ents {
		name := e.Name()
		if !e.Type().IsRegular() || !strings.HasPrefix(name, network.FilePrefix) || !strings.HasSuffix(name, ".network") {
			continue
		}
		b, err := r.read(filepath.Join(NetworkDir, name))
		if err != nil {
			return nil, err
		}
		c := string(b)
		if !strings.Contains(c, "\nConfigureWithoutCarrier=yes\n") {
			continue // not a dummy
		}
		for _, m := range addressLine.FindAllStringSubmatch(c, -1) {
			p, err := netip.ParsePrefix(m[1])
			if err != nil || !p.Addr().Is4() || p.Bits() != 32 || p.Addr() == n.Loopback || p.Addr() == n.Link {
				continue
			}
			out[name] = append(out[name], p.String())
		}
	}
	return out, nil
}

// linkOf is the interface of a persistent .network file name.
func linkOf(file string) string {
	return strings.TrimSuffix(strings.TrimPrefix(file, network.FilePrefix), ".network")
}

// dropins writes the floating addresses under /run exactly as the
// controller's activation writes them.
func (r *run) dropins(floating map[string][]string) (bool, error) {
	names := make([]string, 0, len(floating))
	for n := range floating {
		names = append(names, n)
	}
	sort.Strings(names)
	changed := false
	for _, name := range names {
		c, err := r.write(file{path: hanet.DropinPath(hanode.NetworkDropinDir, name), data: []byte(hanet.DropinContent(floating[name])), mode: 0o644})
		if err != nil {
			return changed, err
		}
		changed = changed || c
	}
	return changed, nil
}

// linkFiles writes the pair link's networkd files (WireGuard ha0).
func (r *run) linkFiles(n hanode.Node) (bool, error) {
	h := network.HA{Node: n}
	changed := false
	for _, f := range h.LinkFiles() {
		c, err := r.write(file{path: filepath.Join(NetworkDir, f.Name), data: []byte(f.Content), mode: 0o644})
		if err != nil {
			return changed, err
		}
		changed = changed || c
	}
	return changed, nil
}

// waitAddrs waits until iface carries every address of want.
func (r *run) waitAddrs(ctx context.Context, iface string, want []netip.Addr) error {
	if r.dry {
		r.note("would wait until %s carries %s", iface, joinAddrs(want))
		return nil
	}
	return r.until(ctx, r.env.wait(r.env.LinkWait, 20*time.Second), func() (bool, string, error) {
		have, err := r.env.LinkAddrs(iface)
		if err != nil {
			return false, fmt.Sprintf("%s: %v", iface, err), nil
		}
		for _, a := range want {
			if !slices.Contains(have, a) {
				return false, fmt.Sprintf("%s lacks %s", iface, a), nil
			}
		}
		return true, "", nil
	})
}

func joinAddrs(as []netip.Addr) string {
	s := make([]string, len(as))
	for i, a := range as {
		s[i] = a.String()
	}
	return strings.Join(s, ", ")
}

// checkFloatingPresent checks that every floating address is still on its
// link (after the drop-ins were loaded).
func (r *run) checkFloatingPresent(ctx context.Context, floating map[string][]string) error {
	for name, as := range floating {
		var want []netip.Addr
		for _, a := range as {
			want = append(want, netip.MustParsePrefix(a).Addr())
		}
		if err := r.waitAddrs(ctx, linkOf(name), want); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------- services

// startController enables the controller and starts it when it is not
// running (a running controller is left alone: it reads its state at start).
func (r *run) startController(ctx context.Context) error {
	if _, err := r.cmd(ctx, "systemctl", "enable", ControllerUnit); err != nil {
		return err
	}
	if out, _ := r.query(ctx, "systemctl", "is-active", ControllerUnit); strings.TrimSpace(out) == "active" {
		r.note("%s is running", ControllerUnit)
		return nil
	}
	_, err := r.cmd(ctx, "systemctl", "start", ControllerUnit)
	return err
}

// waitRole waits until the controller publishes one of roles.
func (r *run) waitRole(ctx context.Context, roles ...ha.Role) (ha.Status, error) {
	var st ha.Status
	if r.dry {
		r.note("would wait until the controller publishes the role %s", roles[0])
		return st, nil
	}
	err := r.until(ctx, r.env.wait(r.env.ControllerWait, 45*time.Second), func() (bool, string, error) {
		s, fresh, err := r.env.Status()
		if err != nil || !fresh {
			return false, "the controller's status (" + ha.StatusFile + ") is not published yet", nil
		}
		st = s
		if slices.Contains(roles, s.Role) {
			return true, "", nil
		}
		why := "role " + string(s.Role)
		if s.Detail != "" {
			why += ": " + s.Detail
		}
		return false, why, nil
	})
	return st, err
}

// netPending refuses to go on while a network change waits for Keep.
func (r *run) netPending() error {
	if b, err := r.read(NetPending); err == nil {
		return fmt.Errorf("network change %s waits for confirmation: keep or revert it on the Network page first", strings.TrimSpace(string(b)))
	}
	return nil
}
