package provision

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyCore-HA/hanode"
	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/configengine"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hanet"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
	"github.com/Easy5GCore/EasyOpen5GS/internal/observability"
)

// haNodePath is where the HA node identity is read from (tests change it).
var haNodePath = hanode.Path

// haUnitFiles are the unit files an HA node needs for a site (none on a
// single node).
func haUnitFiles(s core.Site) ([]core.File, error) {
	node, err := hanode.LoadOrNil(haNodePath)
	if err != nil || node == nil {
		return nil, err
	}
	enable, _ := core.Units(s)
	return hanet.UnitFiles(enable), nil
}

// renderOptions are the node-local inputs of the core's rendering: on a node
// of an HA pair the NFs read their own node's MongoDB directly (no replica
// set discovery that could follow a primary to the peer). A single node
// renders as before.
func renderOptions() (core.RenderOptions, error) {
	node, err := hanode.LoadOrNil(haNodePath)
	if err != nil || node == nil {
		return core.RenderOptions{}, err
	}
	return core.RenderOptions{DBURI: core.HADBURI}, nil
}

// File statuses in a preview.
const (
	StatusNew       = "new"
	StatusChanged   = "changed"
	StatusUnchanged = "unchanged"
	StatusDelete    = "delete"
)

// Unit actions in a preview.
const (
	ActStart   = "start"
	ActRestart = "restart"
	ActStop    = "stop"
	ActNone    = "none"
	// ActReload: the unit re-reads its changed configuration and keeps
	// running.
	ActReload = "reload"
	// ActReapply: every deployment re-applies or re-checks this, with no
	// traffic impact (not a change: "nothing to deploy" still holds).
	ActReapply = "reapply"
)

// PreviewFile is one file a deployment writes, with the live file (secrets
// masked) for a diff.
type PreviewFile struct {
	Path     string `json:"path"`
	Status   string `json:"status" enum:"new,changed,unchanged,delete"`
	Original string `json:"original"`
	Modified string `json:"modified"`
	Language string `json:"language"`
	// Edits is what happens to the admin's own edits of the live file
	// (changes made since the last deployment wrote it): kept (the new
	// rendering doesn't change this file), merged (into the new
	// rendering), conflict (both changed the same lines: the deployment
	// refuses until the file is fixed or listed in overwrite), overwrite
	// (replaced by the rendering, as asked). Empty: no edits.
	Edits     string   `json:"edits,omitempty" required:"false" enum:"kept,merged,conflict,overwrite"`
	Conflicts []string `json:"conflicts,omitempty" required:"false" doc:"The conflicting places (line ranges) when edits is conflict"`
	Notes     []string `json:"notes,omitempty" required:"false" doc:"Information about how the merge treated edits that are only comments or blank lines"`
}

// Edit outcomes.
const (
	EditsKept      = "kept"
	EditsMerged    = "merged"
	EditsConflict  = "conflict"
	EditsOverwrite = "overwrite"
)

// UnitAction is what a deployment does with a service.
type UnitAction struct {
	Unit   string `json:"unit"`
	Action string `json:"action" enum:"start,restart,reload,stop,reapply,none"`
	Reason string `json:"reason"`
}

// Risk is a consequence of the network change the deployment must be told
// to accept (acknowledge_risks).
type Risk struct {
	ID      string `json:"id"`
	Message string `json:"message"`
}

// NetworkPlan is the host network part of a deployment.
type NetworkPlan struct {
	Summary []string      `json:"summary"`
	Files   []PreviewFile `json:"files"`
	Risks   []Risk        `json:"risks"`
}

// Preview is what deploying the draft would do.
type Preview struct {
	Files     []PreviewFile          `json:"files"`
	Units     []UnitAction           `json:"units"`
	Network   NetworkPlan            `json:"network"`
	Listeners []core.ListenerBinding `json:"listeners"`
	Problems  []core.Problem         `json:"problems"`
	// Expect hashes the plan in force, the target and this preview: a
	// deployment given it runs only if nothing changed since (409 stale).
	Expect string `json:"expect" doc:"Hash of the plan in force, the target and this preview: pass it to POST /core/deploy (expect) to deploy exactly what was previewed" example:"2f6d0c4e9a1b7c33"`
	// ComponentDrafts are the open component drafts (set by the API; not
	// part of expect).
	ComponentDrafts []ComponentDraft `json:"component_drafts,omitempty" required:"false" doc:"Unapplied component drafts (Open5GS function pages, BIND, ...): a draft of a file this deployment rewrites becomes stale, and applying it unrebased would revert the deployment's change"`
}

// ComponentDraft is an open component draft, as the core review shows it.
type ComponentDraft struct {
	Component string   `json:"component" example:"upf"`
	Title     string   `json:"title" example:"UPF"`
	Files     []string `json:"files" doc:"The draft's files"`
	Stale     []string `json:"stale,omitempty" required:"false" doc:"Files whose draft is already stale (the live file changed since the draft was made)"`
	Touched   []string `json:"touched,omitempty" required:"false" doc:"Files this deployment rewrites: their drafts become stale"`
}

// NoteDrafts lists the open component drafts in the preview, marking the
// files the deployment rewrites.
func (pv *Preview) NoteDrafts(drafts []configengine.OpenDraft) {
	writes := map[string]bool{}
	for _, f := range pv.Files {
		if f.Status != StatusUnchanged {
			writes[f.Path] = true
		}
	}
	pv.ComponentDrafts = nil
	for _, d := range drafts {
		cd := ComponentDraft{Component: d.Component, Title: d.Title, Files: []string{}}
		for _, f := range d.Files {
			cd.Files = append(cd.Files, f.Path)
			if f.Stale {
				cd.Stale = append(cd.Stale, f.Path)
			}
			if writes[f.Path] {
				cd.Touched = append(cd.Touched, f.Path)
			}
		}
		pv.ComponentDrafts = append(pv.ComponentDrafts, cd)
	}
}

// plan is a computed deployment: the preview plus what the job needs.
type plan struct {
	// site is the plan as this host runs it: resolved, and on a node of an
	// HA pair with the node's own addresses (halocal.go).
	site core.Site
	// saved is site as a deployment stores it: without this node's
	// localization (the pair's plan keeps the addresses it was planned
	// with; each node localizes it).
	saved   core.Site
	host    core.HostFacts
	files   []core.File
	changed map[string]bool // rendered paths whose live content differs
	units   []UnitAction
	enable  []string
	disable []string
	model   *network.Model // nil: no network change
	before  network.Model  // the model in force
	owned   NetOwned
	netAuto bool // the network change may be kept without confirmation
	// netAutoWhy is why a change with risks is kept without confirmation
	// (DeployRequest.AutoKeepNetwork); "" otherwise.
	netAutoWhy string
	preview    *Preview
	netFiles   []network.FileChange
	// rendered is each file's rendering before the admin's edits were
	// merged in: the base the next deployment merges against.
	rendered map[string]string
	// suci are the SUCI key files to write (suci.go).
	suci []suciFile
}

// Preview shows what deploying the saved draft would do.
func (p *Provisioner) Preview(ctx context.Context, admin network.Admin, overwrite ...string) (*Preview, error) {
	st, _, err := p.load(ctx)
	if err != nil {
		return nil, err
	}
	s := st.Site
	if !st.Saved {
		if st.Applied != nil {
			s = st.Applied.Clone()
		} else {
			h, err := p.HostFacts(ctx)
			if err != nil {
				return nil, err
			}
			s = core.Defaults(h)
		}
	}
	if err := p.ensureDraftSUCI(ctx, &st, &s); err != nil {
		return nil, err
	}
	pl, err := p.plan(ctx, s, st, admin, overwrite...)
	if err != nil {
		return nil, err
	}
	pl.preview.Expect = planExpect(st.Applied, pl)
	return pl.preview, nil
}

// PreviewSite shows what deploying s would do (a rollback's target).
func (p *Provisioner) PreviewSite(ctx context.Context, s core.Site, admin network.Admin) (*Preview, error) {
	st, _, err := p.load(ctx)
	if err != nil {
		return nil, err
	}
	pl, err := p.plan(ctx, s, st, admin)
	if err != nil {
		return nil, err
	}
	pl.preview.Expect = planExpect(st.Applied, pl)
	return pl.preview, nil
}

// plan resolves and validates s, renders it, and works out the files,
// services and host network a deployment changes.
//
// Files the admin edited since the last deployment wrote them keep those
// edits: they are merged into the new rendering (mergeEdits). Overlapping
// changes are conflicts (errors) unless the path is in overwrite.
func (p *Provisioner) plan(ctx context.Context, s core.Site, st stored, admin network.Admin, overwrite ...string) (*plan, error) {
	h, err := p.HostFacts(ctx)
	if err != nil {
		return nil, err
	}
	s = s.Clone()
	if err := p.withSecrets(ctx, &s); err != nil {
		return nil, err
	}
	core.Resolve(&s, h)
	saved := s.Clone()
	// On a node of an HA pair the plan runs with this node's own addresses
	// (halocal.go): it is validated, rendered and given its host network
	// as localized.
	node, nodeErr := haNode()
	localizeSite(&s, node)
	st.Owned = localizeOwned(st.Owned, node)
	pv := &Preview{Files: []PreviewFile{}, Units: []UnitAction{}, Listeners: []core.ListenerBinding{}, Problems: []core.Problem{},
		Network: NetworkPlan{Summary: []string{}, Files: []PreviewFile{}, Risks: []Risk{}}}
	pl := &plan{site: s, saved: saved, host: h, changed: map[string]bool{}, preview: pv, rendered: map[string]string{}}
	if nodeErr != nil {
		pv.Problems = append(pv.Problems, core.Problem{Field: "", Severity: core.SeverityError, Message: nodeErr.Error()})
	}
	pv.Problems = append(pv.Problems, core.Validate(s, localHost(h, s, node))...)
	pv.Problems = append(pv.Problems, haProblems(s, node)...)
	pv.Problems = append(pv.Problems, p.suciProblems(ctx, s)...)
	// Software the plan needs (BIND, FRR, the Diameter certificate helper):
	// refused here rather than crash-looping after the files are written.
	if pre, err := p.agent.Prerequisites(ctx); err == nil {
		if miss := missingSoftware(pre, s); len(miss) > 0 {
			pv.Problems = append(pv.Problems, core.Problem{Field: "", Severity: core.SeverityError,
				Message: "Missing on this host: " + strings.Join(miss, "; ") + ". Run install.sh (upgrade) first."})
		}
	}
	if core.HasErrors(pv.Problems) {
		return pl, nil
	}
	opts, err := renderOptions()
	if err != nil {
		pv.Problems = append(pv.Problems, core.Problem{Field: "", Message: err.Error(), Severity: core.SeverityError})
		return pl, nil
	}
	files, err := core.RenderWith(s, opts)
	if err != nil {
		pv.Problems = append(pv.Problems, core.Problem{Field: "", Message: err.Error(), Severity: core.SeverityError})
		return pl, nil
	}
	// Prometheus's list of the NFs' metrics endpoints follows the plan.
	files = append(files, observability.CoreFiles(s)...)
	// On a node of an HA pair the services run only while the node is
	// active: the active target and the HA drop-in of every managed unit.
	haf, err := haUnitFiles(s)
	if err != nil {
		pv.Problems = append(pv.Problems, core.Problem{Field: "", Message: err.Error(), Severity: core.SeverityError})
		return pl, nil
	}
	files = append(files, haf...)
	pl.files = files
	pv.Listeners = nonNil(core.Listeners(s))

	// Files: the live content (masked) against the rendering.
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.Path
	}
	stats, err := p.agent.StatFiles(ctx, paths)
	if err != nil {
		return nil, err
	}
	exists := map[string]bool{}
	for _, x := range stats {
		exists[x.Path] = x.Exists
	}
	now := time.Now()
	// Plan fields a hand edit of a data-plane file replaced in the draft
	// since it was saved: said, never silent.
	for _, n := range st.FollowNotes {
		pv.Problems = append(pv.Problems, core.Problem{Field: n.Field, Severity: core.SeverityWarning, Message: n.Message})
	}
	for i := range files {
		f := &files[i]
		pf := PreviewFile{Path: f.Path, Language: languageOf(f.Path), Status: StatusNew}
		liveContent, liveOK := "", false
		if exists[f.Path] {
			live, err := p.agent.ReadFile(ctx, f.Path)
			if err != nil && !agentapi.IsCode(err, "not_found") {
				return nil, fmt.Errorf("%s: %w", f.Path, err)
			}
			if err == nil && live.Exists {
				liveContent, liveOK = live.Content, true
			}
		}
		// A standby node of an HA pair takes the active node's files, hand
		// edits included, and keeps its own (standbymerge.go).
		var e editOutcome
		if sb := standbyOf(ctx); sb != nil {
			e, err = p.standbyEdits(ctx, sb, f, liveContent, liveOK)
		} else {
			adopted := ""
			if liveOK && perfNF(component(f.Path), f.Path) != "" {
				adopted = p.appliedRendering(ctx, st, h, f.Path)
			}
			e, err = p.mergeEdits(ctx, f, liveContent, liveOK, slices.Contains(overwrite, f.Path), now, adopted)
		}
		if err != nil {
			return nil, err
		}
		pl.rendered[f.Path] = e.rendered
		pf.Modified, pf.Edits, pf.Conflicts, pf.Notes = f.Content, e.status, e.conflicts, e.notes
		for _, n := range e.notes {
			p.log.Info("core: " + n)
		}
		if e.status == EditsConflict {
			pv.Problems = append(pv.Problems, core.Problem{Field: "files", Severity: core.SeverityError,
				Message: fmt.Sprintf("Your edits in %s conflict with the new configuration (%s): fix the file, or choose to replace your edits.", f.Path, strings.Join(e.conflicts, "; "))})
		}
		if liveOK {
			masked, _ := configengine.Mask(component(f.Path), f.Path, liveContent)
			pf.Original = masked
			pf.Status = StatusChanged
			if liveContent == f.Content {
				pf.Status = StatusUnchanged
			}
		}
		if pf.Status != StatusUnchanged {
			pl.changed[f.Path] = true
		}
		pv.Files = append(pv.Files, pf)
	}

	// Services.
	pl.enable, pl.disable = core.Units(s)
	pl.units, err = p.unitPlan(ctx, pl)
	if err != nil {
		return nil, err
	}
	if err := p.planSUCI(ctx, pl); err != nil {
		return nil, err
	}
	pv.Units = pl.units

	// Host network.
	if err := p.planNetwork(ctx, pl, st, admin); err != nil {
		return nil, err
	}
	return pl, nil
}

// unitPlan decides what happens to each service: enabled NFs whose files
// changed restart, stopped ones start; the NFs the core type doesn't use
// stop.
// ntpRestartReason is why chrony restarts when the NTP service file
// changed: it starts serving the plan's address, or stops serving one.
func ntpRestartReason(s core.Site) string {
	if x := core.NTPServiceAddress(s); x != "" {
		return "serves the NTP service address " + x + " (" + core.NTPChronyFile + ")"
	}
	return "stops serving the NTP service address (" + core.NTPChronyFile + ")"
}

func (p *Provisioner) unitPlan(ctx context.Context, pl *plan) ([]UnitAction, error) {
	all := slices.Concat(pl.enable, pl.disable)
	all = append(all, "systemd-sysctl.service")
	states, err := p.agent.Units(ctx, all)
	if err != nil {
		return nil, err
	}
	byName := map[string]agentapi.UnitStatus{}
	for _, u := range states {
		byName[u.Name] = u
	}
	why := map[string][]string{}
	for _, f := range pl.files {
		if !pl.changed[f.Path] {
			continue
		}
		for _, u := range f.Units {
			why[u] = append(why[u], f.Path)
		}
	}
	var out []UnitAction
	for _, u := range pl.enable {
		st := byName[u]
		// The UE NAT is reloaded by every deployment (see "Load the UE NAT").
		if u == core.NATUnit && st.ActiveState == "active" {
			const how = "the NAT table is replaced in one nftables transaction, with no gap"
			if len(why[u]) > 0 {
				out = append(out, UnitAction{Unit: u, Action: ActReload, Reason: "configuration changed: " + strings.Join(why[u], ", ") + "; " + how})
			} else {
				out = append(out, UnitAction{Unit: u, Action: ActReapply, Reason: "reloaded by every deployment: " + how})
			}
			continue
		}
		switch {
		case st.LoadState == "not-found":
			out = append(out, UnitAction{Unit: u, Action: ActStart, Reason: "installed by this deployment"})
		case st.ActiveState != "active":
			r := "not running"
			if len(why[u]) > 0 {
				r += "; configuration changed: " + strings.Join(why[u], ", ")
			}
			out = append(out, UnitAction{Unit: u, Action: ActStart, Reason: r})
		case len(why[u]) > 0:
			out = append(out, UnitAction{Unit: u, Action: ActRestart, Reason: "configuration changed: " + strings.Join(why[u], ", ")})
		default:
			r := "running with this configuration"
			if st.UnitFileState != "enabled" {
				r += " (enabled at boot by this deployment)"
			}
			out = append(out, UnitAction{Unit: u, Action: ActNone, Reason: r})
		}
	}
	if len(why[core.ResolvedUnit]) > 0 {
		out = append(out, UnitAction{Unit: core.ResolvedUnit, Action: ActRestart, Reason: "routes the core's 3GPP zones to BIND (" + core.ResolvedDropIn + ")"})
	}
	if len(why[core.NTPUnit]) > 0 {
		out = append(out, UnitAction{Unit: core.NTPUnit, Action: ActRestart, Reason: ntpRestartReason(pl.site)})
	}
	// Every deployment applies the kernel settings and checks the core's
	// names resolve through BIND (the NFs' start gate): neither touches
	// traffic.
	if len(why["systemd-sysctl.service"]) > 0 {
		out = append(out, UnitAction{Unit: "systemd-sysctl.service", Action: ActRestart, Reason: "applies " + core.SysctlPath})
	} else {
		out = append(out, UnitAction{Unit: "systemd-sysctl.service", Action: ActReapply, Reason: "every deployment re-applies " + core.SysctlPath + " (kernel settings only, no traffic impact)"})
	}
	out = append(out, UnitAction{Unit: core.DNSReadyUnit, Action: ActReapply, Reason: "every deployment checks the core's names resolve through BIND (a one-shot check, no traffic impact)"})
	for _, u := range pl.disable {
		st := byName[u]
		if st.LoadState == "not-found" || st.LoadState == "" {
			continue
		}
		if st.ActiveState == "active" || st.ActiveState == "activating" || st.UnitFileState == "enabled" {
			why := "not used by a " + coreTypeName(pl.site.CoreType) + " core (stopped and disabled)"
			switch u {
			case core.SpeedTestUnit:
				why = "the speed test is turned off (stopped and disabled)"
			case core.IPerfUnit:
				why = "the iperf3 server is turned off (stopped and disabled)"
			}
			out = append(out, UnitAction{Unit: u, Action: ActStop, Reason: why})
		}
	}
	return nonNil(out), nil
}

func coreTypeName(ct string) string {
	switch ct {
	case core.Core4G:
		return "4G"
	case core.Core5G:
		return "5G"
	}
	return "4G+5G"
}

// planNetwork works out the host network change: the model in force without
// what earlier deployments added, plus this site's intent.
func (p *Provisioner) planNetwork(ctx context.Context, pl *plan, st stored, admin network.Admin) error {
	pv := pl.preview
	cur, err := p.net.Current(ctx)
	if err != nil {
		return err
	}
	pl.before = cur
	in := core.Network(pl.site)
	m, owned, err := coreModel(cur, st.Owned, pl.site, pl.host)
	if err != nil {
		pv.Problems = append(pv.Problems, core.Problem{Field: "network", Message: err.Error(), Severity: core.SeverityError})
		return nil
	}
	pl.owned = owned
	pv.Network.Summary = netSummary(pl.site, in, owned, st.Owned, m)
	np, err := p.net.Preview(WithSite(ctx, &pl.site), m, admin)
	if err != nil {
		return err
	}
	for _, msg := range np.Problems {
		pv.Problems = append(pv.Problems, core.Problem{Field: "network", Message: "Host network: " + msg, Severity: core.SeverityError})
	}
	pl.netFiles = np.Files
	for _, f := range np.Files {
		pf := PreviewFile{Path: f.Path, Language: languageOf(f.Path), Original: f.Before, Modified: f.After}
		switch f.Status {
		case "added":
			pf.Status = StatusNew
		case "removed":
			pf.Status = StatusDelete
		case "unchanged":
			pf.Status = StatusUnchanged
		default:
			pf.Status = StatusChanged
		}
		if pf.Path == "" {
			pf.Path = network.NetworkDir + "/" + f.Name
		}
		pv.Network.Files = append(pv.Network.Files, pf)
	}
	if !np.Changed {
		pv.Network.Summary = append(pv.Network.Summary, "The host network already matches; it is not changed")
		pl.netAuto = true
		return nil
	}
	pl.model = &m
	// Risks: the network module's warnings, a netplan takeover, and any
	// change to the management interface. Without them the change is kept
	// at once; with them it waits for confirmation like any network change.
	for _, w := range np.Warnings {
		pv.Network.Risks = append(pv.Network.Risks, Risk{ID: riskID(w), Message: w})
	}
	if np.Takeover {
		pv.Network.Risks = append(pv.Network.Risks, Risk{ID: "takeover", Message: "EasyOpen5GS takes the host network over from netplan (its files are moved aside and every interface is rewritten as systemd-networkd files). The change must be confirmed on the Network page within 3 minutes or it is reverted."})
	}
	if mi := mgmtInterface(pl.host); mi != "" && !np.Takeover && mgmtTouched(np.Files, mi) {
		pv.Network.Risks = append(pv.Network.Risks, Risk{ID: "mgmt-interface", Message: fmt.Sprintf("The management interface %s changes. The change must be confirmed on the Network page within 3 minutes or it is reverted.", mi)})
	}
	pl.netAuto = len(pv.Network.Risks) == 0
	if pl.netAuto {
		pv.Network.Summary = append(pv.Network.Summary, "The network change is kept at once (no risks, the management interface is untouched)")
	} else {
		pv.Network.Summary = append(pv.Network.Summary, "The network change has risks: acknowledge them to deploy; it then waits for confirmation (Keep) on the Network page")
	}
	sort.SliceStable(pv.Network.Files, func(i, j int) bool { return pv.Network.Files[i].Path < pv.Network.Files[j].Path })
	return nil
}

// mgmtTouched reports whether a network preview changes the management
// interface's networkd files.
func mgmtTouched(files []network.FileChange, iface string) bool {
	for _, f := range files {
		if f.Status == "unchanged" {
			continue
		}
		base := strings.TrimPrefix(f.Name, network.FilePrefix)
		if i := strings.LastIndexByte(base, '.'); i > 0 && base[:i] == iface {
			return true
		}
	}
	return false
}

// riskID is a stable identifier of a risk message.
func riskID(msg string) string {
	h := sha256.Sum256([]byte(msg))
	return "net-" + hex.EncodeToString(h[:5])
}

// appliedRendering is path as the plan in force renders it ("" when there is
// none or it can't be rendered): what the deployment would have written had
// the plan's data-plane fields been the file's.
func (p *Provisioner) appliedRendering(ctx context.Context, st stored, h core.HostFacts, path string) string {
	if st.Applied == nil {
		return ""
	}
	a := st.Applied.Clone()
	if err := p.withSecrets(ctx, &a); err != nil {
		return ""
	}
	core.Resolve(&a, h)
	files, err := core.Render(a)
	if err != nil {
		return ""
	}
	for _, f := range files {
		if f.Path == path {
			return f.Content
		}
	}
	return ""
}
