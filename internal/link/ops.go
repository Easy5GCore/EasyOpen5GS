package link

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/jobs"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
	"github.com/Easy5GCore/EasyOpen5GS/internal/provision"
)

// Change kinds.
const (
	KindApply   = "apply"
	KindRemove  = "remove"
	KindRestart = "restart_mobility"
)

// Change statuses.
const (
	ChangePending    = "pending_approval"
	ChangeRunning    = "running"
	ChangeSucceeded  = "succeeded"
	ChangeFailed     = "failed"
	ChangeRolledBack = "rolled_back"
	ChangePartial    = "partial"
	ChangeRejected   = "rejected"
	ChangeExpired    = "expired"
)

// API link states (§7.3).
const (
	LinkPairing         = "pairing"
	LinkLinked          = "linked"
	LinkSubscribersOnly = "subscribers_only"
	LinkOutOfStep       = "out_of_step"
	LinkUnreachable     = "unreachable"
	LinkOverridden      = "overridden"
	LinkUnlinked        = "unlinked"
)

// ---------------------------------------------------------------- manifest

func (s *Service) manifestInput(ctx context.Context, site core.Site, deployed bool) (ManifestInput, error) {
	id, err := s.d.Store.InstanceID(ctx)
	if err != nil {
		return ManifestInput{}, err
	}
	h, err := s.d.Core.HostFacts(ctx)
	if err != nil {
		return ManifestInput{}, err
	}
	in := ManifestInput{Site: site, Deployed: deployed, Host: h, InstanceID: id, Version: s.d.Version, Build: core.CoreBuild, Now: s.now()}
	if s.d.BGPStates != nil {
		in.BGPStates = s.d.BGPStates(ctx)
	}
	if s.d.Time != nil {
		in.Time = s.d.Time(ctx)
	}
	if s.d.Pair != nil {
		in.Pair = s.d.Pair(ctx)
	}
	if s.d.APINodes != nil {
		in.APINodes = s.d.APINodes(ctx)
	}
	if e := s.ownedEasyDNS(ctx); e != nil {
		c := *e
		pub, err := s.imsDNSPublished(ctx)
		if err != nil {
			return ManifestInput{}, err
		}
		c.IMSZones = pub != nil && deployed
		in.EasyDNS = &c
	}
	return in, nil
}

// Manifest returns the core manifest and its ETag (GET /link/manifest).
// The revision increases whenever the content changes.
func (s *Service) Manifest(ctx context.Context) (*CoreManifest, string, error) {
	plans, err := s.d.Core.Plans(ctx)
	if err != nil {
		return nil, "", err
	}
	site, deployed := plans.Draft, false
	if plans.Applied != nil && plans.Deployed {
		site, deployed = *plans.Applied, true
	}
	in, err := s.manifestInput(ctx, site, deployed)
	if err != nil {
		return nil, "", err
	}
	// The EasyIMS link's intent and pending restart (an EasyDNS link has
	// neither).
	l, err := s.active(ctx, PeerEasyIMS)
	if err != nil {
		return nil, "", err
	}
	if l != nil {
		in.UIURL = ""
		if l.Intent != nil {
			in.MetricsWanted = l.Intent.Metrics.Wanted
		}
		if l.PendingRestartSince != nil {
			in.Pending = Pending{RestartMobility: true, Since: l.PendingRestartSince.Format(time.RFC3339)}
		}
	}
	m := BuildCoreManifest(in)
	hash := ContentHash(m)
	rev, err := s.d.Store.BumpManifest(ctx, hash)
	if err != nil {
		return nil, "", err
	}
	m.Revision = rev
	m.Cluster = s.cluster(ctx)
	return &m, fmt.Sprintf("\"m%d-%s\"", m.Revision, hash[:8]), nil
}

// ---------------------------------------------------------------- views

// ChangeSummary is a change as lists show it.
type ChangeSummary struct {
	ID             string     `json:"id" example:"lc_01JFX3Q7KM"`
	Kind           string     `json:"kind" enum:"apply,remove,restart_mobility"`
	Status         string     `json:"status" enum:"pending_approval,running,succeeded,failed,rolled_back,partial,rejected,expired"`
	Impact         string     `json:"impact" enum:"none,hitless,brief,disruptive"`
	IntentRevision int64      `json:"intent_revision"`
	JobID          *uint64    `json:"job_id" nullable:"true"`
	CreatedAt      time.Time  `json:"created_at"`
	FinishedAt     *time.Time `json:"finished_at,omitempty" required:"false"`
}

// JobSummary is a change's job as EasyIMS shows it.
type JobSummary struct {
	Status string        `json:"status" example:"succeeded"`
	Title  string        `json:"title"`
	Steps  []JobStepView `json:"steps"`
	Error  string        `json:"error"`
}

// JobStepView is one step of a job.
type JobStepView struct {
	Name   string `json:"name" example:"Write the configuration"`
	Status string `json:"status" example:"succeeded"`
}

// ChangeView is one change (GET /link/changes/{id}).
type ChangeView struct {
	ID             string      `json:"id" example:"lc_01JFX3Q7KM"`
	LinkID         string      `json:"link_id" example:"lnk_01JFX3M7Q2"`
	Kind           string      `json:"kind" enum:"apply,remove,restart_mobility"`
	IntentRevision int64       `json:"intent_revision" example:"17"`
	Status         string      `json:"status" enum:"pending_approval,running,succeeded,failed,rolled_back,partial,rejected,expired"`
	Impact         string      `json:"impact" enum:"none,hitless,brief,disruptive"`
	JobID          *uint64     `json:"job_id" nullable:"true" example:"187"`
	Job            *JobSummary `json:"job" nullref:"true"`
	Units          []string    `json:"units" doc:"restart_mobility: the units restarted"`
	Plan           *Plan       `json:"plan,omitempty" required:"false" doc:"The plan the change applies"`
	CoreVersionID  *uint64     `json:"core_version_id" nullable:"true" example:"23" doc:"The core version the deployment recorded (History; one-click rollback)"`
	ApprovedBy     *string     `json:"approved_by" nullable:"true"`
	RequestedBy    string      `json:"requested_by" example:"EasyIMS link (ims.example.net) for alice"`
	Reason         string      `json:"reason,omitempty" required:"false"`
	CreatedAt      time.Time   `json:"created_at"`
	FinishedAt     *time.Time  `json:"finished_at" nullable:"true"`
	DraftRebase    string      `json:"draft_rebase" enum:",ok,not_needed,conflict" doc:"After an apply: how the core admin's draft was rebased (conflict: the draft was left untouched)"`
	DraftRebaseWhy string      `json:"draft_rebase_why,omitempty" required:"false"`
	Error          string      `json:"error"`
}

func (s *Service) view(ctx context.Context, c *ChangeRec, withPlan bool) ChangeView {
	v := ChangeView{ID: c.ID, LinkID: c.LinkID, Kind: c.Kind, IntentRevision: c.IntentRevision, Status: c.Status, Impact: c.Impact,
		Units: c.Units, RequestedBy: c.RequestedBy, Reason: c.Reason, CreatedAt: c.CreatedAt, FinishedAt: c.FinishedAt,
		DraftRebase: c.DraftRebase, DraftRebaseWhy: c.DraftRebaseWhy, Error: c.Error}
	if v.Units == nil {
		v.Units = []string{}
	}
	if c.JobID != 0 {
		id := c.JobID
		v.JobID = &id
		if s.d.Jobs != nil {
			if j, err := s.d.Jobs.Get(ctx, c.JobID); err == nil {
				js := &JobSummary{Status: j.Status, Title: j.Title, Error: j.Error, Steps: []JobStepView{}}
				for _, st := range j.Steps {
					js.Steps = append(js.Steps, JobStepView{Name: st.Name, Status: st.Status})
				}
				v.Job = js
			}
		}
	}
	if c.CoreVersionID != 0 {
		id := c.CoreVersionID
		v.CoreVersionID = &id
	}
	if c.ApprovedBy != "" {
		a := c.ApprovedBy
		v.ApprovedBy = &a
	}
	if withPlan {
		v.Plan = c.Plan
	}
	return v
}

func summary(c ChangeRec) ChangeSummary {
	cs := ChangeSummary{ID: c.ID, Kind: c.Kind, Status: c.Status, Impact: c.Impact, IntentRevision: c.IntentRevision, CreatedAt: c.CreatedAt, FinishedAt: c.FinishedAt}
	if c.JobID != 0 {
		id := c.JobID
		cs.JobID = &id
	}
	return cs
}

// ---------------------------------------------------------------- changes

func (s *Service) newChange(l *Link, kind, impact, by string) *ChangeRec {
	return &ChangeRec{ID: randomID("lc_", 10), LinkID: l.ID, Kind: kind, Impact: impact, RequestedBy: by, CreatedAt: s.now()}
}

// LinkByID returns a stored link.
func (s *Service) LinkByID(ctx context.Context, id string) (*Link, error) {
	l, err := s.d.Store.GetLink(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil, errf(404, "link.not_linked", "no such link")
	}
	return l, err
}

// Change returns a change (finalized when its job has finished).
func (s *Service) Change(ctx context.Context, l *Link, id string) (*ChangeView, error) {
	c, err := s.d.Store.GetChange(ctx, id)
	if errors.Is(err, ErrNotFound) || (err == nil && l != nil && c.LinkID != l.ID) {
		return nil, errf(404, "not_found", "no such link change")
	}
	if err != nil {
		return nil, err
	}
	c = s.settle(ctx, c)
	v := s.view(ctx, c, true)
	return &v, nil
}

// Changes lists changes, newest first (l nil: the EasyIMS link's, the
// only kind that makes changes; every link's without one).
func (s *Service) Changes(ctx context.Context, l *Link, revision int64, limit int) ([]ChangeSummary, error) {
	id := ""
	if l != nil {
		id = l.ID
	} else if cur, err := s.active(ctx, PeerEasyIMS); err == nil && cur != nil {
		id = cur.ID
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	list, err := s.d.Store.Changes(ctx, id, limit)
	if err != nil {
		return nil, err
	}
	out := []ChangeSummary{}
	for i := range list {
		c := s.settle(ctx, &list[i])
		if revision != 0 && c.IntentRevision != revision {
			continue
		}
		out = append(out, summary(*c))
	}
	return out, nil
}

// settle finalizes a running change whose job finished and expires a
// pending approval older than 24 hours.
func (s *Service) settle(ctx context.Context, c *ChangeRec) *ChangeRec {
	switch c.Status {
	case ChangeRunning:
		if c.JobID != 0 && s.d.Jobs != nil {
			if j, err := s.d.Jobs.Get(ctx, c.JobID); err == nil && j.FinishedAt != nil {
				if done, err := s.finalize(ctx, c.ID, j); err == nil {
					return done
				}
			}
		}
	case ChangePending:
		if s.now().Sub(c.CreatedAt) > 24*time.Hour {
			c.Status = ChangeExpired
			now := s.now()
			c.FinishedAt = &now
			_ = s.d.Store.PutChange(ctx, c)
		}
	}
	return c
}

// watch polls a change's job and finalizes it when it finishes.
func (s *Service) watch(id string, jobID uint64) {
	s.wmu.Lock()
	if s.watching[id] {
		s.wmu.Unlock()
		return
	}
	s.watching[id] = true
	s.wmu.Unlock()
	go func() {
		defer func() {
			s.wmu.Lock()
			delete(s.watching, id)
			s.wmu.Unlock()
		}()
		ctx := context.Background()
		deadline := time.Now().Add(2 * time.Hour)
		for time.Now().Before(deadline) {
			time.Sleep(s.d.Poll)
			j, err := s.d.Jobs.Get(ctx, jobID)
			if err != nil || j.FinishedAt == nil {
				continue
			}
			if _, err := s.finalize(ctx, id, j); err != nil {
				s.d.Log.Warn("link change", "id", id, "err", err)
			}
			return
		}
	}()
}

func jobOutcome(j *jobs.Job) string {
	switch j.Status {
	case jobs.StatusSucceeded:
		return ChangeSucceeded
	case jobs.StatusPartial:
		return ChangePartial
	}
	if strings.Contains(strings.ToLower(j.Error+" "+j.Summary), "rolled back") {
		return ChangeRolledBack
	}
	return ChangeFailed
}

// finalize records a finished job's outcome on its change (once).
func (s *Service) finalize(ctx context.Context, id string, j *jobs.Job) (*ChangeRec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.d.Store.GetChange(ctx, id)
	if err != nil {
		return nil, err
	}
	if c.Status != ChangeRunning {
		return c, nil
	}
	c.Status = jobOutcome(j)
	c.FinishedAt = j.FinishedAt
	if c.Status != ChangeSucceeded {
		c.Error = j.Error
	}
	l, err := s.d.Store.GetLink(ctx, c.LinkID)
	if err != nil {
		return nil, err
	}
	switch c.Kind {
	case KindApply:
		c.CoreVersionID = s.d.Core.JobVersion(ctx, c.JobID)
		if c.Status == ChangeSucceeded {
			var target core.Site
			if json.Unmarshal(c.Target, &target) == nil {
				c.DraftRebase, c.DraftRebaseWhy, err = s.d.Core.RebaseDraftIMS(ctx, target)
				if err != nil {
					c.DraftRebase, c.DraftRebaseWhy = RebaseConflictCode, err.Error()
				}
			}
			if l.Intent != nil && l.Intent.Revision == c.IntentRevision {
				m := *l.Intent
				now := s.now()
				l.Applied, l.AppliedAt = &m, &now
			}
		}
	case KindRemove:
		c.CoreVersionID = s.d.Core.JobVersion(ctx, c.JobID)
		if c.Status == ChangeSucceeded {
			s.unlinkLocked(ctx, l, "remove")
		}
	case KindRestart:
		now := s.now()
		l.LastRestartAt = &now
		if c.Status == ChangeSucceeded && l.PendingRestartSince != nil && !l.PendingRestartSince.After(c.CreatedAt) {
			l.PendingRestartSince, l.PendingRestartIMSIs = nil, 0
		}
	}
	if err := s.d.Store.PutChange(ctx, c); err != nil {
		return nil, err
	}
	if c.Kind != KindRemove || c.Status != ChangeSucceeded {
		if err := s.d.Store.SaveLink(ctx, l); err != nil {
			return nil, err
		}
	}
	s.audit(ctx, "link.change."+c.Status, principalName(kindOf(l), l.Peer.Name), map[string]any{"change_id": c.ID, "kind": c.Kind, "job_id": c.JobID}, nil)
	return c, nil
}

// RebaseConflictCode marks a rebase that couldn't run.
const RebaseConflictCode = provision.RebaseConflict

// ---------------------------------------------------------------- apply

// ApplyRequest applies the stored intent's plan.
type ApplyRequest struct {
	Expect            string `json:"expect" example:"2f6d0c4e9a1b7c33" doc:"The plan's expect (from PUT /link/ims or GET /link/ims): the apply runs only if the core still plans exactly that (link.stale_plan). Empty when the plan is null (in sync): the apply then just records the intent as applied"`
	AcknowledgeImpact string `json:"acknowledge_impact,omitempty" required:"false" enum:",hitless,brief,disruptive" example:"disruptive" doc:"The impact a person accepted on EasyIMS: required when the plan's impact is above the policy's auto_apply, and always for disruptive"`
}

// ApplyResult answers POST /link/ims/apply.
type ApplyResult struct {
	ChangeID string  `json:"change_id" example:"lc_01JFX3Q7KM"`
	Status   string  `json:"status" enum:"running,pending_approval,succeeded" example:"running" doc:"succeeded: nothing to do (in sync); pending_approval: the core's administrator must approve it (job_id null)"`
	JobID    *uint64 `json:"job_id" nullable:"true" example:"187"`
	Impact   string  `json:"impact" enum:"none,hitless,brief,disruptive"`
}

func ackCovers(ack, impact string, pol Policy) bool {
	if impact == ImpactDisruptive {
		return ack == ImpactDisruptive
	}
	if atMost(impact, pol.AutoApply) {
		return true
	}
	return ack != "" && atMost(impact, ack)
}

func (s *Service) existingChange(ctx context.Context, l *Link, key string) (*ChangeRec, bool) {
	if key == "" {
		return nil, false
	}
	c, err := s.d.Store.ChangeByKey(ctx, l.ID, key)
	if err != nil || s.now().Sub(c.CreatedAt) > 24*time.Hour {
		return nil, false
	}
	return s.settle(ctx, c), true
}

func applyResult(c *ChangeRec) *ApplyResult {
	r := &ApplyResult{ChangeID: c.ID, Status: c.Status, Impact: c.Impact}
	if c.JobID != 0 {
		id := c.JobID
		r.JobID = &id
	}
	return r
}

// Apply applies the stored intent (POST /link/ims/apply).
func (s *Service) Apply(ctx context.Context, l *Link, in ApplyRequest, key string, actor audit.Actor) (*ApplyResult, error) {
	if c, ok := s.existingChange(ctx, l, key); ok {
		return applyResult(c), nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	l, err := s.d.Store.GetLink(ctx, l.ID)
	if err != nil {
		return nil, err
	}
	if l.Overridden {
		return nil, s.overridden(l)
	}
	if l.Intent == nil {
		return nil, errf(409, "link.no_intent", "no IMS manifest is stored: PUT /link/ims first")
	}
	if e := s.busyOrPending(ctx, l); e != nil {
		return nil, e
	}
	plans, err := s.d.Core.Plans(ctx)
	if err != nil {
		return nil, err
	}
	if !plans.Deployed || plans.Applied == nil {
		return nil, errf(409, "link.core_not_deployed", "the core hasn't been deployed yet")
	}
	pl, target, err := s.plan(ctx, l, *l.Intent, plans, network.Admin{}, false)
	if err != nil {
		return nil, err
	}
	by := requestedBy(l, actor)
	if pl == nil {
		c := s.newChange(l, KindApply, ImpactNone, by)
		c.IntentRevision, c.Status, c.IdempotencyKey, c.Reason = l.Intent.Revision, ChangeSucceeded, key, "already in sync"
		c.FinishedAt = &c.CreatedAt
		m := *l.Intent
		l.Applied, l.AppliedAt = &m, &c.CreatedAt
		_ = s.d.Store.SaveLink(ctx, l)
		return applyResult(c), s.d.Store.PutChange(ctx, c)
	}
	// In sync (above) needs no plan, so no expect: EasyIMS records its
	// intent as applied even when the core already matched it.
	if in.Expect == "" {
		return nil, &Error{Status: 422, Code: "link.invalid", Detail: "expect is required", Errors: []FieldError{{Location: "body.expect", Message: "the plan's expect"}}}
	}
	if pl.Expect != in.Expect {
		return nil, errf(409, "link.stale_plan", "the core changed since that plan: PUT /link/ims (or GET /link/ims) for the new plan")
	}
	if e := planErrors(pl); e != nil {
		return nil, e
	}
	if !ackCovers(in.AcknowledgeImpact, pl.Impact, l.Policy) {
		return nil, errf(409, "link.impact_not_acknowledged", "the plan's impact is %s (policy auto-applies up to %s): a person must accept it (acknowledge_impact=%s)",
			pl.Impact, l.Policy.AutoApply, pl.Impact)
	}
	c := s.newChange(l, KindApply, pl.Impact, by)
	c.IntentRevision, c.Expect, c.IdempotencyKey, c.Plan = l.Intent.Revision, pl.Expect, key, pl
	c.Target, _ = json.Marshal(target)
	if pl.NeedsCoreApproval {
		c.Status = ChangePending
		if err := s.d.Store.PutChange(ctx, c); err != nil {
			return nil, err
		}
		s.audit(ctx, "link.apply", by, map[string]any{"change_id": c.ID, "status": c.Status, "impact": c.Impact}, nil)
		return applyResult(c), nil
	}
	if err := s.deploy(ctx, c, *target, nil, actor, "Apply the EasyIMS link change", "EasyIMS link"); err != nil {
		return nil, err
	}
	return applyResult(c), nil
}

func requestedBy(l *Link, actor audit.Actor) string {
	if actor.Type == "token" || strings.HasPrefix(actor.Name, "link:") {
		return "EasyIMS link (" + l.Peer.Name + ")"
	}
	return actor.Name
}

func planErrors(pl *Plan) *Error {
	if !core.HasErrors(pl.Problems) {
		return nil
	}
	e := &Error{Status: 409, Code: "link.plan_has_errors", Detail: "the plan doesn't validate on this core"}
	for _, p := range pl.Problems {
		if p.Severity == core.SeverityError {
			e.Errors = append(e.Errors, FieldError{Location: p.Field, Message: p.Message})
		}
	}
	return e
}

// busyOrPending: a running deployment, a network confirmation, or a link
// change waiting for approval.
func (s *Service) busyOrPending(ctx context.Context, l *Link) *Error {
	if e := s.busy(ctx); e != nil {
		return e
	}
	if list, err := s.d.Store.Changes(ctx, l.ID, 20); err == nil {
		for i := range list {
			c := s.settleLocked(ctx, &list[i])
			if c.Status == ChangePending || (c.Status == ChangeRunning && c.Kind != KindRestart) {
				return &Error{Status: 409, Code: "link.busy", Detail: "link change " + c.ID + " is " + c.Status, RetryAfter: 30}
			}
		}
	}
	return nil
}

// settleLocked expires old approvals without taking s.mu (finalizing is
// left to the watcher).
func (s *Service) settleLocked(ctx context.Context, c *ChangeRec) *ChangeRec {
	if c.Status == ChangePending && s.now().Sub(c.CreatedAt) > 24*time.Hour {
		c.Status = ChangeExpired
		now := s.now()
		c.FinishedAt = &now
		_ = s.d.Store.PutChange(ctx, c)
	}
	return c
}

// deploy starts the change's deployment (s.mu held).
func (s *Service) deploy(ctx context.Context, c *ChangeRec, target core.Site, risks []string, actor audit.Actor, title, trigger string) error {
	jobID, err := s.d.Core.DeploySite(ctx, provision.SiteDeploy{Site: target, Expect: c.Expect, AcknowledgeRisks: risks,
		Req: provision.DeployRequest{Actor: actor, Source: provision.SourceLink, Title: title, Trigger: trigger}})
	if err != nil {
		var pe *provision.ProblemsError
		var re *provision.RisksError
		switch {
		case errors.Is(err, provision.ErrStale):
			return errf(409, "link.stale_plan", "the core changed since that plan: plan again")
		case errors.Is(err, provision.ErrBusy):
			return &Error{Status: 409, Code: "link.busy", Detail: err.Error(), RetryAfter: 30}
		case errors.Is(err, provision.ErrNetworkPending):
			return &Error{Status: 409, Code: "link.busy", Detail: err.Error(), RetryAfter: 30}
		case errors.As(err, &pe):
			return planErrors(&Plan{Problems: pe.Problems})
		case errors.As(err, &re):
			return errf(409, "link.network_risks", "the plan has network risks only the core's administrator may accept")
		}
		return err
	}
	c.JobID, c.Status = jobID, ChangeRunning
	if err := s.d.Store.PutChange(ctx, c); err != nil {
		return err
	}
	s.audit(ctx, "link."+c.Kind, c.RequestedBy, map[string]any{"change_id": c.ID, "job_id": jobID, "impact": c.Impact}, nil)
	if s.d.Jobs != nil {
		s.watch(c.ID, jobID)
	}
	return nil
}

// Approve runs a change that waits for the core's administrator.
func (s *Service) Approve(ctx context.Context, id string, risks []string, actor audit.Actor) (*ApplyResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.d.Store.GetChange(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil, errf(404, "not_found", "no such link change")
	}
	if err != nil {
		return nil, err
	}
	c = s.settleLocked(ctx, c)
	if c.Status != ChangePending {
		return nil, errf(409, "link.not_pending", "the change is %s, not pending approval", c.Status)
	}
	var target core.Site
	if err := json.Unmarshal(c.Target, &target); err != nil {
		return nil, err
	}
	pv, err := s.d.Core.PlanSite(ctx, target, network.Admin{})
	if err != nil {
		return nil, err
	}
	if pv.Expect != c.Expect {
		c.Status, c.Error = ChangeExpired, "the core changed since the plan"
		now := s.now()
		c.FinishedAt = &now
		_ = s.d.Store.PutChange(ctx, c)
		return nil, errf(409, "link.stale_plan", "the core changed since the plan: the change expired; EasyIMS plans again on its next sync")
	}
	for _, r := range pv.Network.Risks {
		ok := false
		for _, a := range risks {
			ok = ok || a == r.ID
		}
		if !ok {
			return nil, &Error{Status: 409, Code: "core.risks_unacknowledged", Detail: "acknowledge every network risk: " + r.ID,
				Errors: []FieldError{{Location: "body.acknowledge_risks", Message: r.Message, Value: r.ID}}}
		}
	}
	c.ApprovedBy = actor.Name
	if err := s.deploy(ctx, c, target, risks, actor, "Apply the EasyIMS link change", "EasyIMS link (approved)"); err != nil {
		return nil, err
	}
	return applyResult(c), nil
}

// Reject drops a change that waits for approval.
func (s *Service) Reject(ctx context.Context, id string, actor audit.Actor) (*ChangeView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.d.Store.GetChange(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil, errf(404, "not_found", "no such link change")
	}
	if err != nil {
		return nil, err
	}
	if c.Status != ChangePending {
		return nil, errf(409, "link.not_pending", "the change is %s, not pending approval", c.Status)
	}
	now := s.now()
	c.Status, c.FinishedAt, c.ApprovedBy = ChangeRejected, &now, actor.Name
	if err := s.d.Store.PutChange(ctx, c); err != nil {
		return nil, err
	}
	s.audit(ctx, "link.reject", actor.Name, map[string]any{"change_id": c.ID}, nil)
	v := s.view(ctx, c, false)
	return &v, nil
}

// ---------------------------------------------------------------- intent view

// IntentView answers GET /link/ims.
type IntentView struct {
	Intent          *IMSManifest `json:"intent" nullref:"true" doc:"The stored IMS manifest (null: none yet)"`
	ETag            string       `json:"etag" example:"\"i17-5c1d2e3f\""`
	StoredAt        *time.Time   `json:"stored_at" nullable:"true"`
	AppliedRevision *int64       `json:"applied_revision" nullable:"true" example:"17" doc:"The intent revision the core applied last"`
	AppliedAt       *time.Time   `json:"applied_at" nullable:"true"`
	InSync          bool         `json:"in_sync" doc:"The plan in force already matches the intent"`
	Plan            *Plan        `json:"plan" nullref:"true" doc:"The plan of the intent against the plan in force (null in sync or without an intent)"`
}

// Intent returns the stored intent with its current plan.
func (s *Service) Intent(ctx context.Context, l *Link, diffs bool) (*IntentView, error) {
	v := &IntentView{Intent: l.Intent, ETag: l.IntentETag, StoredAt: l.IntentStoredAt, AppliedAt: l.AppliedAt}
	if l.Applied != nil {
		r := l.Applied.Revision
		v.AppliedRevision = &r
	}
	if l.Intent == nil {
		return v, nil
	}
	plans, err := s.d.Core.Plans(ctx)
	if err != nil {
		return nil, err
	}
	if !plans.Deployed || plans.Applied == nil {
		return v, nil
	}
	pl, _, err := s.plan(ctx, l, *l.Intent, plans, network.Admin{}, diffs)
	if err != nil {
		return nil, err
	}
	v.Plan, v.InSync = pl, pl == nil
	return v, nil
}

// ---------------------------------------------------------------- unlink

// UnpairRequest unlinks.
type UnpairRequest struct {
	Mode              string `json:"mode" enum:"detach,remove" example:"detach" doc:"detach: the core keeps its IMS settings (now managed by hand) and the token is revoked at once; remove: a plan that turns the IMS settings off (disruptive): sent without acknowledge_impact it is returned for review, with it the change runs and the token is revoked when it finishes. EasyDNS: every mode unlinks at once (it owns nothing on the core)"`
	AcknowledgeImpact string `json:"acknowledge_impact,omitempty" required:"false" enum:",disruptive"`
	Expect            string `json:"expect,omitempty" required:"false" doc:"remove: the reviewed plan's expect"`
}

// UnpairResult answers an unlink.
type UnpairResult struct {
	State    string  `json:"state" enum:"unlinked,linked" example:"unlinked" doc:"linked while a removal is only planned or running"`
	Plan     *Plan   `json:"plan,omitempty" required:"false" doc:"remove without acknowledge_impact: the removal plan to review"`
	ChangeID string  `json:"change_id,omitempty" required:"false"`
	JobID    *uint64 `json:"job_id,omitempty" required:"false"`
	Status   string  `json:"status,omitempty" required:"false"`
}

// Unpair unlinks (POST /link/unpair from EasyIMS, DELETE /link from the
// core's administrator).
func (s *Service) Unpair(ctx context.Context, l *Link, in UnpairRequest, actor audit.Actor, coreAdmin bool) (*UnpairResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, err := s.d.Store.GetLink(ctx, l.ID)
	if err != nil {
		return nil, err
	}
	if l.State == StateUnlinked {
		return nil, errf(404, "not_found", "not linked")
	}
	if kindOf(l) == PeerEasyDNS {
		// EasyDNS owns nothing on the core: every mode just unlinks.
		switch in.Mode {
		case "", "detach", "remove":
			s.unlinkLocked(ctx, l, "detach")
			s.audit(ctx, "link.unlink", actor.Name, map[string]any{"link_id": l.ID, "peer_kind": PeerEasyDNS, "mode": "detach"}, nil)
			return &UnpairResult{State: LinkUnlinked}, nil
		}
	}
	switch in.Mode {
	case "", "detach":
		s.unlinkLocked(ctx, l, "detach")
		s.audit(ctx, "link.unlink", actor.Name, map[string]any{"link_id": l.ID, "mode": "detach"}, nil)
		return &UnpairResult{State: LinkUnlinked}, nil
	case "remove":
	default:
		return nil, &Error{Status: 422, Code: "link.invalid", Detail: "mode is detach or remove",
			Errors: []FieldError{{Location: "body.mode", Message: "detach or remove", Value: in.Mode}}}
	}
	plans, err := s.d.Core.Plans(ctx)
	if err != nil {
		return nil, err
	}
	if !plans.Deployed || plans.Applied == nil || !plans.Applied.IMS.Enabled {
		s.unlinkLocked(ctx, l, "remove")
		return &UnpairResult{State: LinkUnlinked}, nil
	}
	target := plans.Applied.Clone()
	off := target.IMS
	off.Enabled = false
	core.ApplyIMS(&target, off)
	core.Normalize(&target)
	pl, tp, err := s.planTarget(ctx, l, target, plans, network.Admin{}, false, nil)
	if err != nil {
		return nil, err
	}
	pl.NeedsCoreApproval = len(pl.Network.Risks) > 0 && !coreAdmin
	if in.AcknowledgeImpact == "" {
		return &UnpairResult{State: LinkLinked, Plan: pl}, nil
	}
	if !ackCovers(in.AcknowledgeImpact, pl.Impact, Policy{AutoApply: ImpactNone}) {
		return nil, errf(409, "link.impact_not_acknowledged", "the removal's impact is %s", pl.Impact)
	}
	if in.Expect != pl.Expect {
		return nil, errf(409, "link.stale_plan", "the core changed since that plan: plan the removal again")
	}
	if e := planErrors(pl); e != nil {
		return nil, e
	}
	if e := s.busy(ctx); e != nil {
		return nil, e
	}
	c := s.newChange(l, KindRemove, pl.Impact, requestedBy(l, actor))
	c.Expect, c.Plan = pl.Expect, pl
	c.Target, _ = json.Marshal(tp)
	if pl.NeedsCoreApproval {
		c.Status = ChangePending
		if err := s.d.Store.PutChange(ctx, c); err != nil {
			return nil, err
		}
		return &UnpairResult{State: LinkLinked, ChangeID: c.ID, Status: c.Status}, nil
	}
	var risks []string
	if coreAdmin {
		for _, r := range pl.Network.Risks {
			risks = append(risks, r.ID)
		}
	}
	if err := s.deploy(ctx, c, *tp, risks, actor, "Remove the EasyIMS link settings", "EasyIMS unlink"); err != nil {
		return nil, err
	}
	r := &UnpairResult{State: LinkLinked, ChangeID: c.ID, Status: c.Status}
	if c.JobID != 0 {
		id := c.JobID
		r.JobID = &id
	}
	return r, nil
}

// unlinkLocked revokes the link's token and marks it unlinked.
func (s *Service) unlinkLocked(ctx context.Context, l *Link, mode string) {
	if l.PrincipalID != 0 {
		_ = s.d.Principals.DisableServiceAccount(ctx, l.PrincipalID)
	}
	now := s.now()
	l.State, l.UnlinkedAt, l.UnlinkMode = StateUnlinked, &now, mode
	_ = s.d.Store.SaveLink(ctx, l)
}

// ---------------------------------------------------------------- settings

// Settings changes the link from the core (PUT /link/settings).
type Settings struct {
	Policy         *Policy  `json:"policy,omitempty" required:"false"`
	AllowedSources []string `json:"allowed_sources,omitempty" required:"false" example:"[\"198.51.100.10/32\"]" doc:"Where the link token works from (CIDRs); absent: unchanged"`
	Override       *bool    `json:"override,omitempty" required:"false" doc:"true: the core's administrator takes the IMS settings over (link writes get link.overridden); false: give them back to the link"`
}

// UpdateSettings applies Settings to a peer kind's link.
func (s *Service) UpdateSettings(ctx context.Context, kind string, in Settings, actor audit.Actor) (*Link, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, err := s.active(ctx, kind)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, errf(404, "not_found", "not linked")
	}
	if kindOf(l) == PeerEasyDNS && (in.Policy != nil || in.Override != nil) {
		return nil, &Error{Status: 422, Code: "link.invalid", Detail: "an EasyDNS link has no policy or IMS settings to override: only allowed_sources applies",
			Errors: []FieldError{{Location: "body", Message: "allowed_sources only"}}}
	}
	if in.Policy != nil {
		if e := checkPolicy(*in.Policy); e != nil {
			return nil, e
		}
		l.Policy = *in.Policy
	}
	if in.AllowedSources != nil {
		if len(in.AllowedSources) == 0 {
			return nil, &Error{Status: 422, Code: "link.invalid", Detail: "give at least one source", Errors: []FieldError{{Location: "body.allowed_sources", Message: "CIDRs"}}}
		}
		if err := s.d.Principals.SetTokenSources(ctx, l.TokenID, in.AllowedSources); err != nil {
			return nil, &Error{Status: 422, Code: "link.invalid", Detail: err.Error(), Errors: []FieldError{{Location: "body.allowed_sources", Message: err.Error()}}}
		}
		l.AllowedSources = in.AllowedSources
	}
	if in.Override != nil {
		now := s.now()
		l.Overridden = *in.Override
		if l.Overridden {
			l.OverriddenAt, l.OverriddenBy = &now, actor.Name
		} else {
			l.OverriddenAt, l.OverriddenBy = nil, ""
		}
	}
	if err := s.d.Store.SaveLink(ctx, l); err != nil {
		return nil, err
	}
	s.audit(ctx, "link.settings", actor.Name, map[string]any{"link_id": l.ID, "policy": l.Policy, "allowed_sources": l.AllowedSources, "overridden": l.Overridden}, nil)
	return l, nil
}

// ---------------------------------------------------------------- token

// RotateResult is a rotated token.
type RotateResult struct {
	Token          string    `json:"token" doc:"The new link token"`
	TokenPrefix    string    `json:"token_prefix"`
	OldValidUntil  time.Time `json:"old_valid_until" doc:"The old token keeps working until then (10 minutes)"`
	AllowedSources []string  `json:"allowed_sources"`
}

// RotateToken issues a new link token; the old one works 10 more minutes.
func (s *Service) RotateToken(ctx context.Context, l *Link) (*RotateResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, err := s.d.Store.GetLink(ctx, l.ID)
	if err != nil {
		return nil, err
	}
	perms := permsOf(l.Scopes)
	tok, err := s.d.Principals.CreateToken(ctx, l.PrincipalID, peerTitle(kindOf(l))+" link", tokenOpts(perms, l.AllowedSources))
	if err != nil {
		return nil, err
	}
	until := s.now().Add(10 * time.Minute)
	if l.OldTokenID != 0 {
		_ = s.d.Principals.RevokeAPIToken(ctx, l.OldTokenID, l.PrincipalID)
	}
	if err := s.d.Principals.SetTokenExpiry(ctx, l.TokenID, until); err != nil {
		return nil, err
	}
	l.OldTokenID, l.TokenID = l.TokenID, tok.ID
	if err := s.d.Store.SaveLink(ctx, l); err != nil {
		return nil, err
	}
	s.audit(ctx, "link.token_rotate", principalName(kindOf(l), l.Peer.Name), map[string]any{"link_id": l.ID}, nil)
	return &RotateResult{Token: tok.Token, TokenPrefix: tok.Prefix, OldValidUntil: until, AllowedSources: l.AllowedSources}, nil
}
