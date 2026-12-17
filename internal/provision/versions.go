package provision

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/paulmataruso/easyopen5gs/internal/audit"
	"github.com/paulmataruso/easyopen5gs/internal/core"
	"github.com/paulmataruso/easyopen5gs/internal/network"
)

// keepVersions is the retention limit; older versions are pruned.
const keepVersions = 100

// ErrVersionNotFound means no such version.
var ErrVersionNotFound = errors.New("no such core version")

// VersionMeta describes a deployed version without its content.
type VersionMeta struct {
	ID        uint64    `json:"id"`
	Created   time.Time `json:"created"`
	Source    string    `json:"source"`
	JobID     uint64    `json:"job_id"`
	ActorID   uint64    `json:"actor_id"`
	ActorName string    `json:"actor_name"`
	Summary   string    `json:"summary"`
}

// versionFile is one rendered file of a version.
type versionFile struct {
	Path    string `json:"path"`
	SHA256  string `json:"sha256"`
	Content string `json:"content"`
}

type versionRecord struct {
	site       core.Site
	files      []core.File
	units      []string
	source     string
	jobID      uint64
	actor      audit.Actor
	rollbackOf uint64
}

// summary describes a plan in a line.
func summary(s core.Site) string {
	mode := "L2"
	if s.Network.Mode == core.ModeL3 {
		mode = "L3"
		if l3 := s.Network.L3; l3 != nil {
			mode += fmt.Sprintf(" (%s %s, block %s)", l3.TransitInterface, l3.TransitAddress, l3.Block)
		}
	}
	var dnns []string
	for _, d := range s.DNNs {
		dnns = append(dnns, d.Name+" "+d.Subnet)
	}
	return fmt.Sprintf("%s core, PLMN %s/%s, %s, %d NFs; DNN %s", coreTypeName(s.CoreType), s.Identity.MCC, s.Identity.MNC, mode,
		len(core.EnabledNFs(s.CoreType)), strings.Join(dnns, ", "))
}

func (p *Provisioner) recordVersion(ctx context.Context, v versionRecord) (uint64, error) {
	site := stripSecrets(v.site)
	files := make([]versionFile, 0, len(v.files))
	for _, f := range v.files {
		h := sha256.Sum256([]byte(f.Content))
		files = append(files, versionFile{Path: f.Path, SHA256: hex.EncodeToString(h[:]), Content: f.Content})
	}
	sb, _ := json.Marshal(site)
	fb, _ := json.Marshal(files)
	units := v.units
	if units == nil {
		units = []string{}
	}
	ub, _ := json.Marshal(units)
	sum := summary(site)
	if v.rollbackOf != 0 {
		sum = fmt.Sprintf("rollback to version %d: %s", v.rollbackOf, sum)
	}
	if len(sum) > 500 {
		sum = sum[:500] + "…"
	}
	var actorID any
	if v.actor.Type == "user" && v.actor.ID != 0 {
		actorID = v.actor.ID
	}
	var job any
	if v.jobID != 0 {
		job = v.jobID
	}
	res, err := p.db.ExecContext(ctx, `INSERT INTO site_versions (source, job_id, actor_id, actor_name, summary, site, files, units, firewall, secret_ref)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULL, '')`, v.source, job, actorID, v.actor.Name, sum, string(sb), string(fb), string(ub))
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	_, _ = p.db.ExecContext(ctx, `DELETE FROM site_versions WHERE id < (SELECT MIN(id) FROM (SELECT id FROM site_versions ORDER BY id DESC LIMIT ?) AS keep)`, keepVersions)
	return uint64(id), nil
}

// Versions lists the deployed versions, newest first.
func (p *Provisioner) Versions(ctx context.Context, limit int) ([]VersionMeta, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := p.db.QueryContext(ctx, `SELECT id, created_at, source, COALESCE(job_id, 0), COALESCE(actor_id, 0), actor_name, summary
		FROM site_versions ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VersionMeta{}
	for rows.Next() {
		var v VersionMeta
		if err := rows.Scan(&v.ID, &v.Created, &v.Source, &v.JobID, &v.ActorID, &v.ActorName, &v.Summary); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// Version returns a version's plan (it never holds the OSPF key).
func (p *Provisioner) Version(ctx context.Context, id uint64) (*VersionMeta, *core.Site, error) {
	var v VersionMeta
	var raw string
	err := p.db.QueryRowContext(ctx, `SELECT id, created_at, source, COALESCE(job_id, 0), COALESCE(actor_id, 0), actor_name, summary, site
		FROM site_versions WHERE id = ?`, id).Scan(&v.ID, &v.Created, &v.Source, &v.JobID, &v.ActorID, &v.ActorName, &v.Summary, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrVersionNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	var s core.Site
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return nil, nil, fmt.Errorf("version %d: %w", id, err)
	}
	return &v, &s, nil
}

// Live is the plan in force (nil before the first deployment).
func (p *Provisioner) Live(ctx context.Context) (*core.Site, error) {
	st, _, err := p.load(ctx)
	if err != nil || st.Applied == nil {
		return nil, err
	}
	a := st.Applied.Clone()
	return &a, nil
}

// RollbackPreview is what redeploying a version would do.
type RollbackPreview struct {
	Version *VersionMeta
	Target  core.Site
	Current *core.Site
	// Draft is the saved draft; DraftDiffers when it holds undeployed
	// settings.
	DraftDiffers bool
	Preview      *Preview
	// Blockers are reasons the rollback can't run now.
	Blockers []string
	// Expect fingerprints the preview: the rollback is refused if
	// anything changed since.
	Expect string
}

// PreviewRollback shows what redeploying version id would do.
func (p *Provisioner) PreviewRollback(ctx context.Context, id uint64, admin network.Admin) (*RollbackPreview, error) {
	v, s, err := p.Version(ctx, id)
	if err != nil {
		return nil, err
	}
	st, _, err := p.load(ctx)
	if err != nil {
		return nil, err
	}
	// SUCI keys are never lost to a rollback (suci.go rollbackSUCI).
	*s = rollbackSUCI(*s, suciCurrent(st))
	pl, err := p.plan(ctx, *s, st, admin)
	if err != nil {
		return nil, err
	}
	out := &RollbackPreview{Version: v, Target: *s, Current: st.Applied, Preview: pl.preview, Blockers: []string{}}
	if st.Saved && st.Applied != nil && !sameSite(st.Site, *st.Applied) {
		out.DraftDiffers = true
	}
	if r := p.Running(); r != 0 {
		out.Blockers = append(out.Blockers, fmt.Sprintf("A core deployment is running (job %d).", r))
	}
	if id, err := p.net.PendingChange(ctx); err == nil && id != "" {
		out.Blockers = append(out.Blockers, "A network change is waiting for confirmation; keep or revert it first.")
	}
	h := sha256.New()
	cur, _ := json.Marshal(st.Applied)
	tgt, _ := json.Marshal(s)
	pv, _ := json.Marshal(pl.preview)
	fmt.Fprintf(h, "%d\n%s\n%s\n%s\n%t", id, cur, tgt, pv, out.DraftDiffers)
	out.Expect = hex.EncodeToString(h.Sum(nil)[:16])
	return out, nil
}

// ErrStale means the plan or host changed since the rollback preview.
var ErrStale = errors.New("the core plan or the host changed since the preview; review the rollback again")

// RollbackRequest redeploys a version.
type RollbackRequest struct {
	ID          uint64
	Expect      string
	Acknowledge bool
	// Draft is "keep" or "replace" when the draft holds undeployed
	// settings.
	Draft string
	Actor audit.Actor
	Admin network.Admin
}

// Rollback redeploys version id exactly as previewed and returns the job.
func (p *Provisioner) Rollback(ctx context.Context, req RollbackRequest) (uint64, *RollbackPreview, error) {
	pv, err := p.PreviewRollback(ctx, req.ID, req.Admin)
	if err != nil {
		return 0, nil, err
	}
	if req.Expect != pv.Expect {
		return 0, pv, ErrStale
	}
	if len(pv.Blockers) > 0 {
		return 0, pv, fmt.Errorf("%w: %s", ErrBusy, strings.Join(pv.Blockers, " "))
	}
	if pv.DraftDiffers && req.Draft != "keep" && req.Draft != "replace" {
		return 0, pv, errors.New("the draft holds undeployed settings: choose to keep or replace it")
	}
	if len(pv.Preview.Network.Risks) > 0 && !req.Acknowledge {
		return 0, pv, &RisksError{Risks: pv.Preview.Network.Risks}
	}
	t := pv.Target
	job, err := p.Deploy(ctx, DeployRequest{Site: &t, AcknowledgeAll: req.Acknowledge, Actor: req.Actor, Admin: req.Admin,
		Source: SourceRollback, RollbackOf: req.ID, KeepDraft: pv.DraftDiffers && req.Draft == "keep"})
	return job, pv, err
}

// sameSite compares two plans as deployed (secrets aside).
func sameSite(a, b core.Site) bool {
	x, y := stripSecrets(a), stripSecrets(b)
	core.Normalize(&x)
	core.Normalize(&y)
	ja, _ := json.Marshal(x)
	jb, _ := json.Marshal(y)
	return string(ja) == string(jb)
}
