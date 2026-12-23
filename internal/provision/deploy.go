package provision

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/configengine"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/jobs"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

// netConfirmTimeout is how long a risky network change waits for Keep.
const netConfirmTimeout = 180

// DeployRequest starts a deployment.
type DeployRequest struct {
	// Site is deployed instead of the saved draft (a rollback).
	Site *core.Site
	// AcknowledgeRisks are the IDs of the preview's network risks the
	// admin accepted; AcknowledgeAll accepts whatever they are.
	AcknowledgeRisks []string
	AcknowledgeAll   bool
	Actor            audit.Actor
	Admin            network.Admin
	// Source is recorded with the version (SourceDeploy when empty).
	Source string
	// RollbackOf is the version a rollback redeploys.
	RollbackOf uint64
	// KeepDraft leaves the saved draft as it is.
	KeepDraft bool
	// Overwrite lists files where the rendering replaces the admin's
	// conflicting edits.
	Overwrite []string
	// Title and Trigger, when set, name the job (a redeploy after a full
	// restore, see RedeployRestored).
	Title, Trigger string
	// Expect, when set, is the preview's expect hash: the deployment runs
	// only if the plan is still exactly what was previewed (ErrStale).
	Expect string
	// AutoKeepNetwork keeps the deployment's network change at once, never
	// waiting for Keep on the Network page, as long as it leaves the
	// management interface alone and does not take the host over from
	// netplan (the only lock-out risks the Keep guard exists for; either one
	// refuses the deployment before anything is applied). For operations
	// that were confirmed and carry their own checks and rollback (the
	// EasyDNS handover and adoption), never for an ordinary deploy.
	AutoKeepNetwork bool
}

// lockoutRisks are the network risk IDs that can cut the admin off.
var lockoutRisks = []string{"takeover", "mgmt-interface"}

// netKeep decides how the deployment's network change is kept. Without
// risks it is kept at once; with risks it waits for Keep on the Network
// page, unless autoKeep (DeployRequest.AutoKeepNetwork) asks to keep it at
// once: then only a lock-out risk refuses it. why is logged in the job
// when a change with risks is kept automatically.
func netKeep(risks []Risk, autoKeep bool) (auto bool, why string, err error) {
	if len(risks) == 0 {
		return true, "", nil
	}
	if !autoKeep {
		return false, "", nil
	}
	for _, r := range risks {
		if slices.Contains(lockoutRisks, r.ID) {
			return false, "", errors.New("the network change cannot be kept automatically: " + r.Message)
		}
	}
	return true, "it was confirmed with its operation (which checks it and rolls back by itself), and it touches neither the management interface nor netplan", nil
}

// ProblemsError means the plan doesn't validate on this host.
type ProblemsError struct{ Problems []core.Problem }

func (e *ProblemsError) Error() string {
	var m []string
	for _, p := range e.Problems {
		if p.Severity == core.SeverityError {
			if p.Field != "" {
				m = append(m, p.Field+": "+p.Message)
			} else {
				m = append(m, p.Message)
			}
		}
	}
	return "the core plan has errors: " + strings.Join(m, "; ")
}

// RisksError means network risks were not acknowledged.
type RisksError struct{ Risks []Risk }

func (e *RisksError) Error() string {
	var m []string
	for _, r := range e.Risks {
		m = append(m, r.ID+": "+r.Message)
	}
	return "acknowledge the network risks to deploy (acknowledge_risks): " + strings.Join(m, " | ")
}

// ErrNetworkPending means a network change waits for confirmation.
var ErrNetworkPending = errors.New("a network change is waiting for confirmation; keep or revert it on the Network page first")

// Deploy validates the plan, checks the risks were accepted and starts the
// deployment job.
func (p *Provisioner) Deploy(ctx context.Context, req DeployRequest) (uint64, error) {
	if id := p.Running(); id != 0 {
		return 0, fmt.Errorf("%w (job %d)", ErrBusy, id)
	}
	if id, err := p.net.PendingChange(ctx); err != nil {
		return 0, err
	} else if id != "" {
		return 0, ErrNetworkPending
	}
	st, _, err := p.load(ctx)
	if err != nil {
		return 0, err
	}
	var s core.Site
	switch {
	case req.Site != nil:
		s = req.Site.Clone()
	case st.Saved:
		s = st.Site.Clone()
	case st.Applied != nil:
		s = st.Applied.Clone()
	default:
		return 0, &ProblemsError{Problems: []core.Problem{{Message: "Save the core plan first.", Severity: core.SeverityError}}}
	}
	if req.Site == nil {
		if err := p.ensureDraftSUCI(ctx, &st, &s); err != nil {
			return 0, err
		}
	}
	pl, err := p.plan(ctx, s, st, req.Admin, req.Overwrite...)
	if err != nil {
		return 0, err
	}
	if req.Expect != "" && req.Expect != planExpect(st.Applied, pl) {
		return 0, ErrStale
	}
	if core.HasErrors(pl.preview.Problems) {
		return 0, &ProblemsError{Problems: pl.preview.Problems}
	}
	if pl.model != nil {
		auto, why, err := netKeep(pl.preview.Network.Risks, req.AutoKeepNetwork)
		if err != nil {
			return 0, err
		}
		pl.netAuto, pl.netAutoWhy = auto, why
	}
	if !req.AcknowledgeAll {
		var missing []Risk
		for _, r := range pl.preview.Network.Risks {
			if !slices.Contains(req.AcknowledgeRisks, r.ID) {
				missing = append(missing, r)
			}
		}
		if len(missing) > 0 {
			return 0, &RisksError{Risks: missing}
		}
	}
	if req.Source == "" {
		req.Source = SourceDeploy
	}
	release := func() {}
	if p.engine != nil {
		comps := []string{"freediameter", core.DNSComponent, "chrony"}
		comps = append(comps, core.AllNFs()...)
		r, err := p.engine.Reserve(comps...)
		if err != nil {
			return 0, err
		}
		release = r
	}
	p.mu.Lock()
	if p.running != 0 {
		p.mu.Unlock()
		release()
		return 0, fmt.Errorf("%w (job %d)", ErrBusy, p.running)
	}
	p.running = ^uint64(0) // reserved until the job has its ID
	p.mu.Unlock()
	kind, title, trigger := JobDeploy, "Deploy the core", "Core setup"
	if req.Source == SourceRollback {
		kind, title, trigger = JobRollback, fmt.Sprintf("Roll the core back to version %d", req.RollbackOf), "History"
	}
	if req.Title != "" {
		title, trigger = req.Title, req.Trigger
	}
	var by uint64
	if req.Actor.Type == "user" {
		by = req.Actor.ID
	}
	spec := p.deploySpec(req, st, pl)
	spec.Kind, spec.Title, spec.Trigger, spec.CreatedBy = kind, title, trigger, by
	spec.Input = map[string]any{"core_type": pl.site.CoreType, "mode": pl.site.Network.Mode, "source": req.Source, "rollback_of": req.RollbackOf,
		"acknowledged_risks": req.AcknowledgeRisks}
	jobID, err := p.jobs.Start(ctx, spec)
	if err != nil {
		p.mu.Lock()
		p.running = 0
		p.mu.Unlock()
		release()
		return 0, err
	}
	p.mu.Lock()
	p.running = jobID
	p.mu.Unlock()
	go func() {
		defer release()
		bg := context.WithoutCancel(ctx)
		for {
			time.Sleep(time.Second)
			j, err := p.jobs.Get(bg, jobID)
			if err == nil && j.FinishedAt == nil {
				continue
			}
			p.mu.Lock()
			if p.running == jobID {
				p.running = 0
			}
			p.mu.Unlock()
			if err != nil {
				return
			}
			result := audit.ResultSuccess
			if j.Status != jobs.StatusSucceeded {
				result = audit.ResultFailure
			}
			if p.audit != nil {
				_ = p.audit.Write(bg, audit.Entry{Actor: req.Actor, Action: kind, TargetType: "core", TargetID: pl.site.Network.Mode,
					Result: result, Error: j.Error, Details: map[string]any{"job_id": jobID, "status": j.Status, "core_type": pl.site.CoreType,
						"mode": pl.site.Network.Mode, "source": req.Source, "rollback_of": req.RollbackOf, "acknowledged_risks": req.AcknowledgeRisks}})
			}
			return
		}
	}()
	return jobID, nil
}

// snapshot is a file as it was before the deployment.
type snapshot struct {
	path, content string
	existed       bool
}

// deploySpec is the deployment job of a computed plan.
func (p *Provisioner) deploySpec(req DeployRequest, prev stored, pl *plan) jobs.Spec {
	s := pl.site
	var (
		snaps   []snapshot
		written = map[string]string{} // path -> sha256 written
		// prevBases: the bases of files without a component as they were
		// before this deployment recorded its own (restored on a rollback).
		prevBases map[string]fileBase
		// touched are the units the job restarted or started with the new
		// files, restarted again once the files are back on a rollback.
		touched []string
		stopped []string // units the job stopped and disabled
		netTx   string
		natWas  agentapi.UnitStatus
		// tunRecreated: ogstun was deleted for a UPF backend switch.
		tunRecreated bool
	)
	actor := req.Actor
	deployCtx := func(sc *jobs.StepContext, site *core.Site) context.Context {
		return WithSite(context.WithValue(sc, deployKey, sc.JobID), site)
	}
	nfUnits := slices.DeleteFunc(slices.Clone(pl.enable), func(u string) bool { return u == core.NATUnit || u == core.DNSUnit })
	var dnsWas agentapi.UnitStatus
	// The Diameter certificates and keys before the deployment (restored on
	// a rollback when one was issued).
	var certBackup []snapshot
	certIssued := false
	plannedAction := map[string]string{}
	for _, u := range pl.units {
		plannedAction[u.Unit] = u.Action
	}
	changedUnits := func(prefix string) bool {
		for _, f := range pl.files {
			if pl.changed[f.Path] && strings.HasPrefix(f.Path, prefix) {
				return true
			}
		}
		return false
	}

	steps := []jobs.Step{
		{Name: "Check installed software", Do: func(sc *jobs.StepContext) error {
			pre, err := p.traced.Prerequisites(sc)
			if err != nil {
				return err
			}
			if miss := missingSoftware(pre, s); len(miss) > 0 {
				return fmt.Errorf("missing on this host: %s (run install.sh)", strings.Join(miss, "; "))
			}
			sc.Detail(fmt.Sprintf("Open5GS, MongoDB and the %s tools are installed", map[bool]string{true: "OSPF", false: "networking"}[s.Network.Mode == core.ModeL3]))
			return nil
		}},
		{Name: "Write configuration files", Do: func(sc *jobs.StepContext) error {
			prevBases = map[string]fileBase{}
			for _, pf := range pl.preview.Files {
				switch pf.Edits {
				case EditsKept:
					sc.Log.Info("Kept your edits in " + pf.Path + " (the new configuration doesn't change this file)")
				case EditsMerged:
					sc.Log.Info("Merged your edits in " + pf.Path + " into the new configuration")
				case EditsOverwrite:
					sc.Log.Warn("Replacing your edits in " + pf.Path + " with the new configuration, as requested")
				}
			}
			paths := make([]string, len(pl.files))
			for i, f := range pl.files {
				paths[i] = f.Path
			}
			stats, err := p.traced.StatFiles(sc, paths)
			if err != nil {
				return err
			}
			cur := map[string]agentapi.FileInfo{}
			for _, x := range stats {
				cur[x.Path] = x
			}
			var items []agentapi.FileWrite
			var changed []core.File
			for _, f := range pl.files {
				x := cur[f.Path]
				sn := snapshot{path: f.Path, existed: x.Exists}
				if x.Exists {
					live, err := p.traced.ReadFile(sc, f.Path)
					if err != nil {
						return err
					}
					if live.Content == f.Content {
						p.recordFileBase(sc, pl, f, x.SHA256, prevBases)
						sc.Log.File(jobs.FileDiff{Component: component(f.Path), Path: f.Path, Language: languageOf(f.Path), Unchanged: true, Note: "already as rendered"})
						continue
					}
					sn.content = live.Content
					if c := component(f.Path); c != "" && p.engine != nil {
						if _, has, err := p.engine.LastBase(sc, c, f.Path); err == nil && !has {
							masked, _ := configengine.Mask(c, f.Path, live.Content)
							_ = p.engine.RecordWrite(sc, c, f.Path, masked, x.SHA256, configengine.SourceExternal, "", 0, "before the core deployment")
						}
					}
				}
				snaps = append(snaps, sn)
				changed = append(changed, f)
				items = append(items, agentapi.FileWrite{Path: f.Path, Content: f.Content, Mode: f.Mode, ExpectSHA256: x.SHA256, ExpectAbsent: !x.Exists})
			}
			if len(items) == 0 {
				sc.Detail(fmt.Sprintf("all %d files already up to date", len(pl.files)))
				return nil
			}
			out, err := p.traced.WriteFiles(sc, agentapi.FileWriteBatchRequest{Files: items})
			if err != nil {
				snaps = nil
				return err
			}
			for _, w := range out {
				written[w.Path] = w.SHA256
			}
			for i, f := range changed {
				sc.Log.File(jobs.FileDiff{Component: component(f.Path), Path: f.Path, Language: languageOf(f.Path),
					Before: snaps[i].content, After: f.Content, Existed: snaps[i].existed})
				if c := component(f.Path); c != "" && p.engine != nil {
					// The rendering is the base of the next merge; the file
					// written keeps the admin's edits merged into it.
					base, ok := pl.rendered[f.Path]
					if !ok || base == f.Content {
						if err := p.engine.RecordWrite(sc, c, f.Path, f.Content, written[f.Path], configengine.SourceBase, actor.Name, actor.ID, "core deployment"); err != nil {
							sc.Log.Warn("configuration history: " + err.Error())
						}
						continue
					}
					if err := p.engine.RecordWrite(sc, c, f.Path, base, "", configengine.SourceBase, actor.Name, actor.ID, "core deployment (rendering)"); err != nil {
						sc.Log.Warn("configuration history: " + err.Error())
					}
					if err := p.engine.RecordWrite(sc, c, f.Path, f.Content, written[f.Path], configengine.SourceEasyOpen5GS, actor.Name, actor.ID, "core deployment, your edits kept"); err != nil {
						sc.Log.Warn("configuration history: " + err.Error())
					}
				}
			}
			for _, f := range changed {
				p.recordFileBase(sc, pl, f, written[f.Path], prevBases)
			}
			sc.Detail(fmt.Sprintf("%d of %d files written", len(items), len(pl.files)))
			return nil
		}, Undo: func(sc *jobs.StepContext) error {
			for path, old := range prevBases {
				_ = p.restoreFileBase(sc, path, old)
			}
			if len(snaps) > 0 {
				var items []agentapi.FileWrite
				for _, sn := range snaps {
					it := agentapi.FileWrite{Path: sn.path, ExpectSHA256: written[sn.path]}
					if sn.existed {
						it.Content = sn.content
					} else {
						it.Delete = true
					}
					items = append(items, it)
				}
				if _, err := p.traced.WriteFiles(sc, agentapi.FileWriteBatchRequest{Files: items}); err != nil {
					return err
				}
				for _, sn := range snaps {
					if c := component(sn.path); c != "" && sn.existed && p.engine != nil {
						_ = p.engine.RecordWrite(sc, c, sn.path, sn.content, "", configengine.SourceBase, actor.Name, actor.ID, "core deployment rolled back")
					}
				}
			}
			tc := jobs.Tolerant(sc)
			_, _ = p.traced.UnitAction(tc, "systemd-networkd.service", "daemon-reload")
			if len(touched) > 0 {
				sc.Log.Info("Restarting the services the deployment started or restarted, with the restored files (failures are recorded and ignored)")
				for i := len(touched) - 1; i >= 0; i-- {
					u := touched[i]
					if u == "systemd-networkd.service" {
						_, _ = p.traced.UnitAction(tc, u, "reload")
						continue
					}
					_, _ = p.traced.UnitAction(tc, u, "restart")
				}
			}
			return nil
		}},
		{Name: "Reload systemd unit definitions", Do: func(sc *jobs.StepContext) error {
			if !changedUnits("/etc/systemd/system/") {
				sc.Detail("no unit file changed")
				return nil
			}
			_, err := p.traced.UnitAction(sc, core.NATUnit, "daemon-reload")
			return err
		}},
		{Name: "Apply the host network", Do: func(sc *jobs.StepContext) error {
			if pl.model == nil {
				sc.Detail("the host network already matches the plan")
				return nil
			}
			for _, l := range pl.preview.Network.Summary {
				sc.Log.Info(l)
			}
			for _, r := range pl.preview.Network.Risks {
				sc.Log.Warn("acknowledged: " + r.Message)
			}
			ctx := deployCtx(sc, &pl.site)
			tx, _, err := p.net.Apply(ctx, network.ApplyRequest{Model: *pl.model, Acknowledge: !pl.netAuto || pl.netAutoWhy != "", TimeoutSec: netConfirmTimeout,
				Admin: req.Admin, Actor: actor})
			if errors.Is(err, network.ErrNoChange) {
				sc.Detail("the host network already matches the plan")
				return nil
			}
			if err != nil {
				return fmt.Errorf("network change: %w", err)
			}
			netTx = tx.ID
			sc.Log.Infof("Network change %s applied (job %d); FRR: %s", tx.ID, tx.JobID, orDash(tx.Routing))
			if pl.netAuto {
				if pl.netAutoWhy != "" {
					sc.Log.Infof("Network change %s is kept automatically: %s", tx.ID, pl.netAutoWhy)
				}
				if _, err := p.net.Confirm(ctx, tx.ID, actor); err != nil {
					return fmt.Errorf("keep network change %s: %w", tx.ID, err)
				}
				sc.Detail(fmt.Sprintf("network change %s applied and kept", tx.ID))
				return nil
			}
			sc.Detail(fmt.Sprintf("network change %s waits for Keep on the Network page (until %s)", tx.ID, tx.Deadline))
			if err := p.awaitNetwork(sc, tx.ID); err != nil {
				return err
			}
			sc.Detail(fmt.Sprintf("network change %s kept", tx.ID))
			return nil
		}, Undo: func(sc *jobs.StepContext) error {
			if netTx == "" {
				return nil
			}
			var prevSite *core.Site
			if prev.Applied != nil {
				a := prev.Applied.Clone()
				prevSite = &a
			}
			ctx := context.WithValue(sc, deployKey, sc.JobID)
			if prevSite != nil {
				ctx = WithSite(ctx, prevSite)
			}
			status := p.netStatus(ctx, netTx)
			switch status {
			case "pending":
				_, err := p.net.Revert(ctx, netTx, actor)
				return err
			case "committed":
				tx, _, err := p.net.Apply(ctx, network.ApplyRequest{Model: pl.before, Acknowledge: true, TimeoutSec: netConfirmTimeout, Admin: req.Admin, Actor: actor})
				if errors.Is(err, network.ErrNoChange) {
					return nil
				}
				if err != nil {
					return err
				}
				_, err = p.net.Confirm(ctx, tx.ID, actor)
				return err
			}
			return nil // reverted already
		}},
		{Name: "Apply kernel settings (forwarding, rp_filter, SCTP)", Do: func(sc *jobs.StepContext) error {
			if _, err := p.traced.UnitAction(sc, "systemd-sysctl.service", "restart"); err != nil {
				return err
			}
			sc.Detail("applied " + core.SysctlPath)
			return nil
		}},
		{Name: "Load the UE NAT", Do: func(sc *jobs.StepContext) error {
			if us, err := p.traced.Units(sc, []string{core.NATUnit}); err == nil && len(us) == 1 {
				natWas = us[0]
			}
			if _, err := p.traced.UnitAction(sc, core.NATUnit, "enable"); err != nil {
				return err
			}
			touched = append(touched, core.NATUnit)
			// Running: reload, which replaces the table in one transaction
			// (no window without NAT); a restart deletes it first. A unit
			// that cannot reload (no ExecReload yet) is restarted.
			if natWas.ActiveState == "active" {
				if _, err := p.traced.UnitAction(sc, core.NATUnit, "reload"); err != nil {
					if _, err := p.traced.UnitAction(sc, core.NATUnit, "restart"); err != nil {
						return err
					}
				}
			} else if _, err := p.traced.UnitAction(sc, core.NATUnit, "restart"); err != nil {
				return err
			}
			var nat []string
			for _, d := range s.DNNs {
				if d.NAT {
					nat = append(nat, d.Subnet)
				}
			}
			if len(nat) == 0 {
				sc.Detail("no DNN uses NAT")
			} else {
				sc.Detail(fmt.Sprintf("masquerading %s out of %s", strings.Join(nat, ", "), s.Network.NATInterface))
			}
			return nil
		}, Undo: func(sc *jobs.StepContext) error {
			if natWas.ActiveState != "active" {
				tc := jobs.Tolerant(sc)
				touched = slices.DeleteFunc(touched, func(u string) bool { return u == core.NATUnit })
				_, _ = p.traced.UnitAction(tc, core.NATUnit, "stop")
				if natWas.UnitFileState != "enabled" {
					_, _ = p.traced.UnitAction(tc, core.NATUnit, "disable")
				}
			}
			return nil
		}},
		{Name: "Bring up " + core.TunInterface, Do: func(sc *jobs.StepContext) error {
			// networkd never changes an existing TUN: a switch of the UPF
			// backend (multi-queue or not) deletes it, with the UPF stopped,
			// so the reload below creates it in the new mode.
			native := s.UPF.Native()
			ts, err := p.agent.TunSync(sc, native, true)
			if err != nil {
				return fmt.Errorf("check the %s queue mode: %w", core.TunInterface, err)
			}
			if ts.Mismatch {
				mode := "single-queue (socket backend)"
				if native {
					mode = "multi-queue (native backend)"
				}
				sc.Log.Info("The UPF backend changes: stopping the UPF and recreating " + core.TunInterface + " " + mode)
				touched = append(touched, core.Unit("upf"))
				if _, err := p.traced.UnitAction(sc, core.Unit("upf"), "stop"); err != nil {
					return err
				}
				if _, err := p.agent.TunSync(sc, native, false); err != nil {
					return fmt.Errorf("recreate %s: %w", core.TunInterface, err)
				}
				tunRecreated = true
			}
			if changedUnits("/etc/systemd/network/") || !p.hasLink(sc, core.TunInterface) {
				touched = append(touched, "systemd-networkd.service")
				if _, err := p.traced.UnitAction(sc, "systemd-networkd.service", "reload"); err != nil {
					return err
				}
			}
			deadline := time.Now().Add(15 * time.Second)
			for !p.hasLink(sc, core.TunInterface) {
				if time.Now().After(deadline) {
					return fmt.Errorf("%s did not appear after reloading systemd-networkd", core.TunInterface)
				}
				select {
				case <-sc.Done():
					return sc.Err()
				case <-time.After(time.Second):
				}
			}
			sc.Detail(fmt.Sprintf("%s is up with %d DNN gateway(s)", core.TunInterface, len(s.DNNs)))
			return nil
		}, Undo: func(sc *jobs.StepContext) error {
			// Back to the old mode: delete the device again; the restored
			// files and networkd's reload (rollback of the files) create it.
			if tunRecreated {
				tc := jobs.Tolerant(sc)
				_, _ = p.traced.UnitAction(tc, core.Unit("upf"), "stop")
				_, _ = p.agent.TunSync(tc, !s.UPF.Native(), false)
			}
			return nil
		}},
		{Name: "Apply the NTP service (chrony)", Do: func(sc *jobs.StepContext) error {
			// chrony runs on every node (it is not one of the core's
			// services): a changed NTP service file restarts it.
			if !changedUnits(core.NTPChronyFile) {
				sc.Detail("the NTP service file is unchanged")
				return nil
			}
			touched = append(touched, core.NTPUnit)
			if _, err := p.traced.UnitAction(sc, core.NTPUnit, "restart"); err != nil {
				return err
			}
			if x := core.NTPServiceAddress(s); x != "" {
				sc.Detail(fmt.Sprintf("chrony restarted: it serves NTP at %s (UDP %d)", x, core.NTPPort))
			} else {
				sc.Detail("chrony restarted: no NTP service address (the host's time only)")
			}
			return nil
		}},
		{Name: dnsStepName(s), Do: func(sc *jobs.StepContext) error {
			// The NFs resolve their peers' names when they start: BIND and
			// the resolver routing come first.
			if core.Build.PackagedReadiness {
				// The source build ships the readiness gate: a copy this
				// deployment rendered before (package build) would shadow it.
				if f, err := p.traced.ReadFile(sc, core.DNSReadyPath); err == nil && f.Exists && strings.Contains(f.Content, core.DNSReadyMarker) {
					if _, err := p.traced.WriteFiles(sc, agentapi.FileWriteBatchRequest{Files: []agentapi.FileWrite{{Path: core.DNSReadyPath, Delete: true, ExpectSHA256: f.SHA256}}}); err != nil {
						return err
					}
					if _, err := p.traced.UnitAction(sc, "systemd-networkd.service", "daemon-reload"); err != nil {
						return err
					}
					sc.Log.Info("Removed " + core.DNSReadyPath + ": the core build installs its own readiness gate")
				}
			}
			if changedUnits(core.ResolvedDropIn) {
				touched = append(touched, core.ResolvedUnit)
				if _, err := p.traced.UnitAction(sc, core.ResolvedUnit, "restart"); err != nil {
					return err
				}
			}
			if us, err := p.traced.Units(sc, []string{core.DNSUnit}); err == nil && len(us) == 1 {
				dnsWas = us[0]
			}
			if _, err := p.traced.UnitAction(sc, core.DNSUnit, "enable"); err != nil {
				return err
			}
			act := plannedAction[core.DNSUnit]
			if act != ActNone {
				touched = append(touched, core.DNSUnit)
				a := map[string]string{ActStart: "start"}[act]
				if a == "" {
					a = "restart"
				}
				if _, err := p.traced.UnitAction(sc, core.DNSUnit, a); err != nil {
					return err
				}
			}
			if err := p.verifyUnits(sc, []string{core.DNSUnit}, 2*time.Second); err != nil {
				return err
			}
			// The NFs' start gate: the host resolver answers a core name
			// through BIND.
			if _, err := p.traced.UnitAction(sc, core.DNSReadyUnit, "restart"); err != nil {
				return fmt.Errorf("the core's names do not resolve through BIND: %w", err)
			}
			if err := p.verifyUnits(sc, []string{core.DNSReadyUnit}, 0); err != nil {
				return fmt.Errorf("the core's names do not resolve through BIND: %w", err)
			}
			if core.EasyDNSMode(s) {
				sc.Detail(fmt.Sprintf("BIND forwards %s to EasyDNS (%s)", strings.Join(core.Zones(s), ", "), strings.Join(core.EasyDNSServers(s), ", ")))
				return nil
			}
			sc.Detail(fmt.Sprintf("BIND serves %s", strings.Join(core.Zones(s), ", ")))
			return nil
		}, Undo: func(sc *jobs.StepContext) error {
			if dnsWas.ActiveState != "active" {
				tc := jobs.Tolerant(sc)
				touched = slices.DeleteFunc(touched, func(u string) bool { return u == core.DNSUnit })
				_, _ = p.traced.UnitAction(tc, core.DNSUnit, "stop")
				if dnsWas.UnitFileState != "enabled" {
					_, _ = p.traced.UnitAction(tc, core.DNSUnit, "disable")
				}
			}
			return nil
		}},
		{Name: "Issue the Diameter certificates", Do: func(sc *jobs.StepContext) error {
			// freeDiameter refuses a certificate whose owner is not its
			// Identity (<nf>.epc.mnc...): the helper keeps a matching one
			// or issues a new one from the core CA.
			var kept, issued []string
			for _, nf := range core.EnabledNFs(s.CoreType) {
				if !slices.Contains(core.DiameterNFs, nf) {
					continue
				}
				crt, key := core.TLSDir+"/"+nf+".crt", core.TLSDir+"/"+nf+".key"
				for _, path := range []string{crt, key} {
					if f, err := p.traced.ReadFile(sc, path); err == nil && f.Exists {
						certBackup = append(certBackup, snapshot{path: path, existed: true, content: f.Content})
					}
				}
				id := core.DiameterIdentity(s, nf)
				res, err := p.agent.DiameterCert(sc, nf, id)
				if err != nil {
					return fmt.Errorf("%s certificate for %s: %w", strings.ToUpper(nf), id, err)
				}
				if res.Result == "issued" {
					issued = append(issued, nf)
					certIssued = true
					if u := core.Unit(nf); plannedAction[u] == ActNone {
						plannedAction[u] = ActRestart
					}
				} else {
					kept = append(kept, nf)
				}
			}
			none := func(x []string) string {
				if len(x) == 0 {
					return "none"
				}
				return strings.Join(x, ", ")
			}
			sc.Detail(fmt.Sprintf("issued for %s; kept for %s", none(issued), none(kept)))
			return nil
		}, Undo: func(sc *jobs.StepContext) error {
			if !certIssued || len(certBackup) == 0 {
				return nil
			}
			var items []agentapi.FileWrite
			for _, b := range certBackup {
				items = append(items, agentapi.FileWrite{Path: b.path, Content: b.content})
			}
			_, err := p.traced.WriteFiles(jobs.Tolerant(sc), agentapi.FileWriteBatchRequest{Files: items})
			return err
		}},
		{Name: "Start the core services", Do: func(sc *jobs.StepContext) error {
			for _, u := range pl.disable {
				if plannedAction[u] != ActStop {
					continue
				}
				if _, err := p.traced.UnitAction(sc, u, "stop"); err != nil {
					return err
				}
				stopped = append(stopped, u)
				if _, err := p.traced.UnitAction(sc, u, "disable"); err != nil {
					return err
				}
			}
			n := 0
			for _, u := range core.RestartOrder(nfUnits) {
				if _, err := p.traced.UnitAction(sc, u, "enable"); err != nil {
					return err
				}
				act := plannedAction[u]
				if act == ActNone {
					continue
				}
				touched = append(touched, u)
				a := "restart"
				if act == ActStart {
					a = "start"
				}
				if _, err := p.traced.UnitAction(sc, u, a); err != nil {
					return err
				}
				n++
			}
			sc.Detail(fmt.Sprintf("%d of %d services (re)started; %d stopped", n, len(nfUnits), len(stopped)))
			return nil
		}, Undo: func(sc *jobs.StepContext) error {
			tc := jobs.Tolerant(sc)
			for i := len(stopped) - 1; i >= 0; i-- {
				_, _ = p.traced.UnitAction(tc, stopped[i], "enable")
				_, _ = p.traced.UnitAction(tc, stopped[i], "start")
			}
			return nil
		}},
		{Name: "Check the core is healthy", Do: func(sc *jobs.StepContext) error {
			if err := p.verifyUnits(sc, pl.enable, p.settle); err != nil {
				return err
			}
			n, err := p.verifyListeners(sc, pl.preview.Listeners, 30*time.Second)
			if err != nil {
				return err
			}
			sc.Detail(fmt.Sprintf("%d services active for %s; %d listeners bound", len(pl.enable), p.settle, n))
			return nil
		}},
		{Name: "Save the deployed plan", Do: func(sc *jobs.StepContext) error {
			cur, _, err := p.load(sc)
			if err != nil {
				return err
			}
			next := cur
			// As planned, not as this HA node localized it (halocal.go).
			a := pl.saved.Clone()
			next.Applied, next.Deployed, next.FollowNotes = &a, true, nil
			now := time.Now().UTC()
			next.DeployedAt = &now
			next.Owned = pl.owned
			if !req.KeepDraft {
				next.Site, next.Saved = pl.saved.Clone(), true
			}
			if err := p.save(sc, next); err != nil {
				return err
			}
			sc.Detail("the plan is in force")
			return nil
		}, Undo: func(sc *jobs.StepContext) error {
			return p.save(sc, prev)
		}},
		{Name: "Record the deployed version", Do: func(sc *jobs.StepContext) error {
			id, err := p.recordVersion(sc, versionRecord{site: pl.saved, files: pl.files, units: pl.enable, source: req.Source, jobID: sc.JobID,
				actor: actor, rollbackOf: req.RollbackOf})
			if err != nil {
				return err
			}
			sc.Detail(fmt.Sprintf("version %d", id))
			return nil
		}},
		{Name: "Refresh the firewall", Do: func(sc *jobs.StepContext) error {
			changed, err := p.net.RefreshFirewall(context.WithValue(sc, deployKey, sc.JobID), actor)
			switch {
			case err != nil:
				sc.Log.Warn("the firewall could not be refreshed for the core's listeners: " + err.Error())
				sc.Detail("not refreshed (see the log)")
			case changed:
				sc.Detail("rules updated for the core's listeners")
			default:
				sc.Detail("no change (or the firewall isn't managed)")
			}
			return nil
		}},
	}
	return jobs.Spec{Steps: p.withSUCISteps(steps, req, prev, pl)}
}

func orDash(s string) string {
	if s == "" {
		return "unchanged"
	}
	return s
}

// awaitNetwork waits until a network change is kept or reverted.
func (p *Provisioner) awaitNetwork(sc *jobs.StepContext, id string) error {
	limit := time.Now().Add((netConfirmTimeout + 120) * time.Second)
	for time.Now().Before(limit) {
		select {
		case <-sc.Done():
			return sc.Err()
		case <-time.After(2 * time.Second):
		}
		switch st := p.netStatus(sc, id); st {
		case "pending", "":
			continue
		case "committed":
			return nil
		default:
			return fmt.Errorf("network change %s was %s, not kept", id, strings.ReplaceAll(st, "_", " "))
		}
	}
	return fmt.Errorf("network change %s was neither kept nor reverted in time", id)
}

// netStatus is a network change's status ("" when unknown).
func (p *Provisioner) netStatus(ctx context.Context, id string) string {
	txs, err := p.net.Transactions(ctx)
	if err != nil {
		return ""
	}
	for _, t := range txs {
		if t.ID == id {
			return t.Status
		}
	}
	return ""
}

// hasLink reports whether a link exists and is up.
func (p *Provisioner) hasLink(ctx context.Context, name string) bool {
	st, err := p.agent.NetState(ctx)
	if err != nil {
		return false
	}
	for _, l := range st.Links {
		if l.Name == name {
			return true
		}
	}
	return false
}

// verifyUnits waits until every unit has been active for settle.
func (p *Provisioner) verifyUnits(ctx context.Context, units []string, settle time.Duration) error {
	deadline := time.Now().Add(settle + 45*time.Second)
	var stable time.Time
	jl := jobs.From(ctx)
	jl.Infof("Watching %d services until they have all been active for %s", len(units), settle)
	for {
		us, err := p.traced.Units(ctx, units)
		if err != nil {
			return err
		}
		ok, problem := true, ""
		for _, u := range us {
			if u.ActiveState != "active" {
				ok = false
				problem = fmt.Sprintf("%s is %s (%s); see its log", u.Name, u.ActiveState, u.SubState)
				if u.ActiveState == "failed" {
					return errors.New(problem)
				}
			}
		}
		now := time.Now()
		if ok {
			if stable.IsZero() {
				stable = now
			}
			if now.Sub(stable) >= settle {
				return nil
			}
		} else {
			stable = time.Time{}
		}
		if now.After(deadline) {
			return errors.New(problem)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// verifyListeners waits until every listener is bound by its NF's unit
// (TCP listening, UDP bound, SCTP endpoints).
func (p *Provisioner) verifyListeners(ctx context.Context, want []core.ListenerBinding, wait time.Duration) (int, error) {
	units := map[string]bool{}
	for _, l := range want {
		units[core.Unit(l.NF)] = true
	}
	var names []string
	for u := range units {
		names = append(names, u)
	}
	slices.Sort(names)
	jl := jobs.From(ctx)
	deadline := time.Now().Add(wait)
	for {
		got, err := p.agent.Listeners(ctx, names)
		if err != nil {
			return 0, err
		}
		missing := missingListeners(want, got)
		if len(missing) == 0 {
			return len(want), nil
		}
		if time.Now().After(deadline) {
			for _, m := range missing {
				jl.Error("not bound: " + m)
			}
			return 0, fmt.Errorf("%d of %d listeners are not bound: %s", len(missing), len(want), strings.Join(firstN(missing, 6), "; "))
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// missingListeners lists the wanted listeners no unit has bound.
func missingListeners(want []core.ListenerBinding, got []agentapi.UnitListeners) []string {
	have := map[string]bool{}
	for _, u := range got {
		for _, l := range u.Listeners {
			have[u.Unit+"|"+l.Proto+"|"+l.Addr+"|"+strconv.Itoa(int(l.Port))] = true
		}
	}
	var out []string
	for _, w := range want {
		u := core.Unit(w.NF)
		port := strconv.Itoa(w.Port)
		if have[u+"|"+w.Proto+"|"+w.Address+"|"+port] || have[u+"|"+w.Proto+"|0.0.0.0|"+port] || have[u+"|"+w.Proto+"|::|"+port] {
			continue
		}
		out = append(out, fmt.Sprintf("%s %s %s/%d on %s", NFTitle(w.NF), w.Role, w.Proto, w.Port, w.Address))
	}
	return out
}

func firstN(s []string, n int) []string {
	if len(s) <= n {
		return s
	}
	return append(slices.Clone(s[:n]), fmt.Sprintf("and %d more", len(s)-n))
}

// dnsStepName names the deployment's DNS step: BIND starts, in easydns
// mode as a forward-only cache of the EasyDNS servers.
func dnsStepName(s core.Site) string {
	if core.EasyDNSMode(s) {
		return "Start the DNS cache (BIND, forwarding to EasyDNS)"
	}
	return "Start the DNS server (BIND)"
}
