package provision

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

// The plan-from-site path: preview and deploy an explicit site without
// touching the operator's shared draft. The EasyIMS link and API clients
// (POST /core/preview and /core/deploy with a site) use it; the deployment
// is the normal job (validation, rendering, merge of hand edits, network
// transaction, version history, rollback).

// SourceLink is the version source of a deployment the EasyIMS link made;
// SourceAPI one of an explicit site sent to POST /core/deploy.
const (
	SourceLink = "link"
	SourceAPI  = "api"
	// SourceEasyDNS: the EasyDNS handover (DNS mode easydns and back).
	SourceEasyDNS = "easydns"
)

// planExpect hashes the plan in force, the target and the preview, so a
// deployment can insist on exactly what was previewed.
func planExpect(applied *core.Site, pl *plan) string {
	h := sha256.New()
	var cur []byte
	if applied != nil {
		a := stripSecrets(*applied)
		a.IMS.ManagedBy = ""
		cur, _ = json.Marshal(a)
	}
	t := stripSecrets(pl.site)
	t.IMS.ManagedBy = ""
	tgt, _ := json.Marshal(t)
	pv := *pl.preview
	pv.Expect = ""
	pb, _ := json.Marshal(pv)
	fmt.Fprintf(h, "%s\n%s\n%s", cur, tgt, pb)
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// SetIMSOwner installs who owns the EasyIMS settings: "" or "local" (the
// core's administrator) or "link:<id>" (the EasyIMS link). While a link
// owns them, saves of the draft keep the stored ims sub-document.
func (p *Provisioner) SetIMSOwner(fn func(ctx context.Context) string) { p.imsOwner = fn }

func (p *Provisioner) imsOwnerOf(ctx context.Context) string {
	if p.imsOwner == nil {
		return ""
	}
	return p.imsOwner(ctx)
}

// currentIMS is the draft's ims sub-document (the plan in force's when
// no draft was saved).
func currentIMS(st stored) core.IMS {
	if !st.Saved && st.Applied != nil {
		return st.Applied.IMS
	}
	return st.Site.IMS
}

// Plans are the core's plans as the link sees them.
type Plans struct {
	// Draft is the saved draft (the plan in force when none was saved).
	Draft core.Site
	// Applied is the plan in force (nil before the first deployment).
	Applied  *core.Site
	Deployed bool
	// DraftSaved says the draft holds a saved, possibly undeployed plan.
	DraftSaved bool
}

// Plans returns the draft and the plan in force, secrets aside.
func (p *Provisioner) Plans(ctx context.Context) (*Plans, error) {
	st, _, err := p.load(ctx)
	if err != nil {
		return nil, err
	}
	out := &Plans{Deployed: st.Deployed && st.Applied != nil, DraftSaved: st.Saved}
	if st.Applied != nil {
		a := st.Applied.Clone()
		out.Applied = &a
	}
	switch {
	case st.Saved:
		out.Draft = st.Site.Clone()
	case st.Applied != nil:
		out.Draft = st.Applied.Clone()
	default:
		h, err := p.HostFacts(ctx)
		if err != nil {
			return nil, err
		}
		out.Draft = core.Defaults(h)
	}
	return out, nil
}

// PlanSite previews deploying s (it never touches the draft). The
// preview's Expect is what DeploySite needs.
func (p *Provisioner) PlanSite(ctx context.Context, s core.Site, admin network.Admin) (*Preview, error) {
	return p.PreviewSite(ctx, s, admin)
}

// SiteDeploy deploys an explicit site, exactly as previewed.
type SiteDeploy struct {
	Site             core.Site
	Expect           string
	AcknowledgeRisks []string
	Overwrite        []string
	Req              DeployRequest
}

// DeploySite deploys s as a job, keeping the draft, when the plan still
// matches expect (ErrStale otherwise).
func (p *Provisioner) DeploySite(ctx context.Context, d SiteDeploy) (uint64, error) {
	req := d.Req
	s := d.Site.Clone()
	s.IMS.ManagedBy = ""
	req.Site = &s
	req.KeepDraft = true
	req.Expect = d.Expect
	req.AcknowledgeRisks = d.AcknowledgeRisks
	req.Overwrite = d.Overwrite
	if req.Source == "" {
		req.Source = SourceAPI
	}
	return p.Deploy(ctx, req)
}

// Draft rebase results.
const (
	RebaseOK        = "ok"
	RebaseNotNeeded = "not_needed"
	RebaseConflict  = "conflict"
)

// RebaseDraftIMS brings the saved draft in line with a link deployment:
// the draft's ims sub-document becomes the deployed one, and the DNNs the
// link ensured are added when missing. If the draft holds one of those
// DNNs with another pool, or NATs the IMS DNN, nothing changes and the
// result is RebaseConflict with the reason.
func (p *Provisioner) RebaseDraftIMS(ctx context.Context, deployed core.Site) (string, string, error) {
	st, _, err := p.load(ctx)
	if err != nil {
		return "", "", err
	}
	if !st.Saved {
		return RebaseNotNeeded, "", nil
	}
	d, res, why := rebaseIMS(st.Site, deployed, currentIMS(st))
	if res == RebaseConflict {
		return res, why, nil
	}
	if sameSite(d, st.Site) {
		return RebaseNotNeeded, "", nil
	}
	st.Site = d
	if err := p.save(ctx, st); err != nil {
		return "", "", err
	}
	return RebaseOK, "", nil
}

// rebaseIMS is the draft with the deployed ims sub-document and the DNNs
// the link ensured (RebaseConflict when the draft holds one of them
// differently).
func rebaseIMS(draft, deployed core.Site, cur core.IMS) (core.Site, string, string) {
	d := draft.Clone()
	dep := deployed.Clone()
	core.Normalize(&dep)
	for _, want := range dep.DNNs {
		if want.Purpose == "" {
			continue
		}
		found := false
		for i := range d.DNNs {
			have := &d.DNNs[i]
			if !strings.EqualFold(have.Name, want.Name) {
				continue
			}
			found = true
			if have.Subnet != want.Subnet {
				return draft, RebaseConflict, fmt.Sprintf("your draft gives the %s DNN the pool %s; EasyIMS's link deployed %s", want.Name, have.Subnet, want.Subnet)
			}
			if want.Purpose == core.DNNPurposeIMS && have.NAT {
				return draft, RebaseConflict, fmt.Sprintf("your draft NATs the %s DNN that EasyIMS needs unNATed", want.Name)
			}
			*have = want
		}
		if !found {
			d.DNNs = append(d.DNNs, want)
		}
	}
	ims := dep.IMS
	ims.ManagedBy = ""
	if cur.BGP != nil && ims.BGP != nil && cur.BGP.Address == ims.BGP.Address {
		ims.BGP.PasswordSet = cur.BGP.PasswordSet
	}
	d.IMS = ims
	return d, RebaseOK, ""
}

// JobVersion is the version a deployment job recorded (0: none yet).
func (p *Provisioner) JobVersion(ctx context.Context, jobID uint64) uint64 {
	var id uint64
	_ = p.db.QueryRowContext(ctx, `SELECT id FROM site_versions WHERE job_id = ? ORDER BY id DESC LIMIT 1`, jobID).Scan(&id)
	return id
}

// NetworkPending reports whether a network change waits for confirmation.
func (p *Provisioner) NetworkPending(ctx context.Context) (bool, error) {
	id, err := p.net.PendingChange(ctx)
	return id != "", err
}
