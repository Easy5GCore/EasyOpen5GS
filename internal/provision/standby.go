package provision

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hanet"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

// The standby node of a high-availability pair renders the same files as
// the active one from the replicated data, so that it can take over with
// its own configuration in place: the core plan in force, the SUCI keys,
// the Diameter certificates (from the pair's CA) and the host network. It
// starts nothing in the active target (its units are only linked there),
// changes no FRR (the controller applies the role's frr.conf), and writes
// nothing to the database, which is a read-only replica on the standby.
// The managed files carry the active node's hand edits and keep this node's
// own (standbymerge.go); the host network follows the replicated network
// model, as on a single node. The plan is the pair's, saved with the
// addresses of the node it was planned on: it is checked and rendered with
// this node's own (halocal.go), as the network model is (network/ha.go).

// StandbyNetwork is the part of the network service the standby rendering
// uses.
type StandbyNetwork interface {
	ApplyStandby(ctx context.Context) (network.StandbyResult, error)
}

// StandbyReport is what RenderStandby did, line by line.
type StandbyReport struct {
	Lines []string
}

func (r *StandbyReport) add(format string, args ...any) {
	r.Lines = append(r.Lines, fmt.Sprintf(format, args...))
}

// ErrNotStandby means this host is not the standby node of a pair.
var ErrNotStandby = errors.New("not the standby node of a high-availability pair")

// RenderStandby renders this standby node's files from the replicated plan
// in force. active reports whether the node became active meanwhile (it
// is asked before anything is written and again before the services are
// touched): an active node's files come from its deployments.
func (p *Provisioner) RenderStandby(ctx context.Context, active func() bool) (*StandbyReport, error) {
	rep := &StandbyReport{}
	opts, err := renderOptions()
	if err != nil {
		return rep, err
	}
	if opts.DBURI == "" || active() {
		return rep, ErrNotStandby
	}
	st, _, err := p.load(ctx)
	if err != nil {
		return rep, err
	}
	if !st.Deployed || st.Applied == nil {
		rep.add("the active node has not deployed a core plan yet: nothing to render")
		return rep, nil
	}
	// Hand edits: the active node's are carried over, this node's own are
	// kept (standbymerge.go).
	sb := &standbyState{files: map[string]*standbyFile{}, now: time.Now()}
	recPath := p.standbyRecordPath()
	if sb.last, err = loadStandbyRecords(recPath); err != nil {
		rep.add("this node's record of its standby renderings cannot be read (%v): edits made by hand here are not told apart this time", err)
	}
	pl, err := p.plan(context.WithValue(ctx, standbyKey{}, sb), st.Applied.Clone(), st, network.Admin{})
	if err != nil {
		return rep, err
	}
	if core.HasErrors(pl.preview.Problems) {
		var msgs []string
		for _, pr := range pl.preview.Problems {
			if pr.Severity == core.SeverityError {
				msgs = append(msgs, pr.Message)
			}
		}
		return rep, fmt.Errorf("the plan in force does not render on this node: %s", strings.Join(msgs, "; "))
	}
	if active() {
		return rep, ErrNotStandby
	}

	// Files.
	changed, err := p.standbyFiles(ctx, pl)
	if err != nil {
		return rep, err
	}
	rep.add("%d of %d configuration files written", len(changed), len(pl.files))
	chronyChanged, err := p.standbyChrony(ctx, sb, rep)
	if err != nil {
		return rep, err
	}
	p.recordStandby(rep, sb, pl, recPath)
	n, err := p.standbySUCI(ctx, pl)
	if err != nil {
		return rep, err
	}
	if n > 0 {
		rep.add("%d SUCI key files written", n)
	}
	unitFiles := slices.ContainsFunc(changed, func(path string) bool { return strings.HasPrefix(path, "/etc/systemd/system/") })
	if unitFiles {
		if _, err := p.traced.UnitAction(ctx, core.NATUnit, "daemon-reload"); err != nil {
			return rep, err
		}
		rep.add("systemd unit definitions reloaded")
	}

	// Diameter certificates from the pair's CA (the helper keeps one that
	// matches its identity and verifies against the CA).
	var issued []string
	for _, nf := range core.EnabledNFs(pl.site.CoreType) {
		if !slices.Contains(core.DiameterNFs, nf) {
			continue
		}
		res, err := p.agent.DiameterCert(ctx, nf, core.DiameterIdentity(pl.site, nf))
		if err != nil {
			return rep, fmt.Errorf("%s certificate: %w", strings.ToUpper(nf), err)
		}
		if res.Result == "issued" {
			issued = append(issued, nf)
		}
	}
	if len(issued) > 0 {
		rep.add("Diameter certificates issued for %s", strings.Join(issued, ", "))
	}

	if active() {
		return rep, ErrNotStandby
	}
	// Services: linked into the active target (the HA drop-ins are in
	// place: the agent enables a managed unit there), none started. What
	// runs on both nodes is applied as a deployment applies it.
	for _, u := range pl.disable {
		if _, err := p.traced.UnitAction(ctx, u, "disable"); err != nil {
			rep.add("disable %s: %v", u, err)
		}
	}
	managed := hanet.Managed(pl.enable)
	for _, u := range managed {
		if _, err := p.traced.UnitAction(ctx, u, "enable"); err != nil {
			return rep, fmt.Errorf("link %s into the active target: %w", u, err)
		}
	}
	rep.add("%d services linked into the active target (not started)", len(managed))
	if slices.Contains(pl.enable, core.NATUnit) {
		if _, err := p.traced.UnitAction(ctx, core.NATUnit, "enable"); err != nil {
			return rep, err
		}
		if _, err := p.traced.UnitAction(ctx, core.NATUnit, "restart"); err != nil {
			return rep, err
		}
	}
	if _, err := p.traced.UnitAction(ctx, "systemd-sysctl.service", "restart"); err != nil {
		return rep, err
	}
	// chrony runs on both nodes: the standby keeps its clock in sync and
	// serves the NTP service address as soon as it holds it.
	if slices.Contains(changed, core.NTPChronyFile) || len(chronyChanged) > 0 {
		if _, err := p.traced.UnitAction(ctx, core.NTPUnit, "restart"); err != nil {
			return rep, err
		}
		rep.add("chrony restarted (its settings changed)")
	}
	if slices.Contains(changed, core.ResolvedDropIn) {
		if _, err := p.traced.UnitAction(ctx, core.ResolvedUnit, "restart"); err != nil {
			return rep, err
		}
	}

	// The UE pools' TUN device, in the UPF backend's queue mode (the UPF
	// does not run here).
	ts, err := p.agent.TunSync(ctx, pl.site.UPF.Native(), true)
	if err != nil {
		return rep, fmt.Errorf("check the %s queue mode: %w", core.TunInterface, err)
	}
	if ts.Mismatch {
		if _, err := p.agent.TunSync(ctx, pl.site.UPF.Native(), false); err != nil {
			return rep, fmt.Errorf("recreate %s: %w", core.TunInterface, err)
		}
		rep.add("%s recreated for the UPF backend", core.TunInterface)
	}
	if slices.ContainsFunc(changed, func(path string) bool { return strings.HasPrefix(path, network.NetworkDir+"/") }) || ts.Mismatch {
		if _, err := p.traced.UnitAction(ctx, "systemd-networkd.service", "reload"); err != nil {
			return rep, err
		}
	}

	// The host network and the firewall.
	sn, ok := p.net.(StandbyNetwork)
	if !ok {
		return rep, errors.New("the network service cannot render a standby node")
	}
	nr, err := sn.ApplyStandby(ctx)
	switch {
	case errors.Is(err, network.ErrNoModel):
		rep.add("no network configuration was confirmed on the active node: the host network is left alone")
	case err != nil:
		return rep, fmt.Errorf("host network: %w", err)
	case nr.Changed:
		rep.add("host network applied and kept (change %s): %d files; firewall reloaded %t", nr.TxID, len(nr.Files), nr.Firewall)
	default:
		rep.add("the host network already matches")
	}
	return rep, nil
}

// standbyFiles writes the plan's files that differ from the live ones and
// returns their paths. No history is recorded (the database is read-only).
func (p *Provisioner) standbyFiles(ctx context.Context, pl *plan) ([]string, error) {
	paths := make([]string, len(pl.files))
	for i, f := range pl.files {
		paths[i] = f.Path
	}
	stats, err := p.agent.StatFiles(ctx, paths)
	if err != nil {
		return nil, err
	}
	cur := map[string]agentapi.FileInfo{}
	for _, x := range stats {
		cur[x.Path] = x
	}
	var items []agentapi.FileWrite
	var changed []string
	for _, f := range pl.files {
		x := cur[f.Path]
		if x.Exists {
			live, err := p.agent.ReadFile(ctx, f.Path)
			if err != nil {
				return nil, err
			}
			if live.Content == f.Content {
				continue
			}
		}
		items = append(items, agentapi.FileWrite{Path: f.Path, Content: f.Content, Mode: f.Mode, ExpectSHA256: x.SHA256, ExpectAbsent: !x.Exists})
		changed = append(changed, f.Path)
	}
	if len(items) == 0 {
		return nil, nil
	}
	if _, err := p.traced.WriteFiles(ctx, agentapi.FileWriteBatchRequest{Files: items}); err != nil {
		return nil, err
	}
	return changed, nil
}

// standbySUCI writes the SUCI key files that are missing or differ (the keys
// come from the replicated secret store).
func (p *Provisioner) standbySUCI(ctx context.Context, pl *plan) (int, error) {
	if len(pl.suci) == 0 {
		return 0, nil
	}
	paths := make([]string, len(pl.suci))
	for i, f := range pl.suci {
		paths[i] = f.path
	}
	stats, err := p.agent.StatFiles(ctx, paths)
	if err != nil {
		return 0, err
	}
	cur := map[string]agentapi.FileInfo{}
	for _, x := range stats {
		cur[x.Path] = x
	}
	req := agentapi.FileWriteBatchRequest{Secrets: map[string]string{}}
	for _, f := range pl.suci {
		name := suciSecret(f.id)
		pem, err := p.suciPEM(ctx, f.id)
		if err != nil {
			return 0, fmt.Errorf("SUCI key %d: %w", f.id, err)
		}
		x := cur[f.path]
		req.Secrets[name] = pem
		req.Files = append(req.Files, agentapi.FileWrite{Path: f.path, Content: "«secret:" + name + "»", Mode: 0o600,
			Owner: "open5gs", Group: "open5gs", ExpectSHA256: x.SHA256, ExpectAbsent: !x.Exists})
	}
	_, err = p.traced.WriteFiles(ctx, req)
	clear(req.Secrets)
	if err != nil {
		return 0, err
	}
	return len(req.Files), nil
}

// recordStandby remembers what this rendering wrote as the pair's content of
// each file (a file left alone keeps its earlier record; files the plan no
// longer has are forgotten) and reports the hand edits it carried over or
// kept.
func (p *Provisioner) recordStandby(rep *StandbyReport, sb *standbyState, pl *plan, recPath string) {
	next := map[string]string{}
	var fromActive, own []string
	paths := make([]string, 0, len(pl.files)+len(sb.extra))
	for _, f := range pl.files {
		paths = append(paths, f.Path)
	}
	for _, path := range slices.Concat(paths, sb.extra) {
		f := core.File{Path: path}
		sf := sb.files[f.Path]
		switch {
		case sf != nil && sf.record:
			next[f.Path] = sf.target
		case hasKey(sb.last, f.Path):
			next[f.Path] = sb.last[f.Path]
		}
		if sf == nil {
			continue
		}
		if sf.fromActive {
			fromActive = append(fromActive, f.Path)
		}
		if sf.own {
			own = append(own, f.Path)
		}
		for _, n := range sf.notes {
			rep.add("%s", n)
		}
	}
	if len(fromActive) > 0 {
		rep.add("%d files carry the active node's hand edits: %s", len(fromActive), strings.Join(fromActive, ", "))
	}
	if len(own) > 0 {
		rep.add("%d files keep edits made by hand on this node: %s", len(own), strings.Join(own, ", "))
	}
	if err := saveStandbyRecords(recPath, next); err != nil {
		rep.add("recording what was written (%s): %v; edits made by hand here are not told apart next time", recPath, err)
	}
}
