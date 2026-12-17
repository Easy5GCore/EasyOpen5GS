package provision

import (
	"context"
	"net/netip"
	"time"

	"github.com/paulmataruso/easyopen5gs/internal/core"
	"github.com/paulmataruso/easyopen5gs/internal/jobs"
)

// IMSState is the "next to EasyIMS" sub-document of the core plan, on its
// own, so that a client (EasyIMS itself) can read and set it without the
// rest of the site.
type IMSState struct {
	// IMS is the draft's: what the next deployment applies.
	IMS core.IMS `json:"ims"`
	// Applied is the one in force (null before the first deployment).
	Applied  *core.IMS `json:"applied"`
	Deployed bool      `json:"deployed"`
	// Defaults is what a client starts from: on, the ims DNN, EasyIMS's
	// P-CSCF identity and Rx port, EasyIMS as BGP neighbor (AS 65010, BFD;
	// its address to be given).
	Defaults core.IMS `json:"defaults"`
	// DNNDefault is the DNN a save adds when the draft lacks the IMS DNN.
	DNNDefault core.DNN `json:"dnn_default"`
	// DNN is the IMS DNN as the draft has it (null when it has none).
	DNN *core.DNN `json:"dnn"`
	// View is what EasyIMS configures on its side, from the draft.
	View IMSView `json:"view"`
	// Problems are the draft's validation findings (all of them; the IMS
	// ones have fields starting with "ims.").
	Problems []core.Problem `json:"problems"`
}

// IMSView is core.IMSView plus what depends on this host.
type IMSView struct {
	core.IMSView
	// PeerAddress is the address of this host EasyIMS's BGP session comes
	// to: the update source, else this host's address on EasyIMS's subnet
	// ("" when unknown).
	PeerAddress string `json:"peer_address"`
}

// IMS returns the IMS sub-document of the draft and the plan in force.
func (p *Provisioner) IMS(ctx context.Context) (*IMSState, error) {
	st, err := p.Load(ctx)
	if err != nil {
		return nil, err
	}
	h, err := p.HostFacts(ctx)
	if err != nil {
		return nil, err
	}
	return imsState(st, h), nil
}

// SaveIMS sets the draft's IMS sub-document (the rest of the draft is
// kept) and returns it with the draft's problems. A save that turns it on
// for a DNN the draft lacks adds that DNN (core.IMSDNN: a free pool, not
// NATed, announced over BGP). Nothing is applied until a deployment.
func (p *Provisioner) SaveIMS(ctx context.Context, ims core.IMS) (*IMSState, error) {
	st, err := p.Load(ctx)
	if err != nil {
		return nil, err
	}
	s := st.Site.Clone()
	// A password not re-sent stays as stored.
	if ims.BGP != nil && s.IMS.BGP != nil && ims.BGP.Password == "" && !ims.BGP.ClearPassword && ims.BGP.Address == s.IMS.BGP.Address {
		ims.BGP.PasswordSet = s.IMS.BGP.PasswordSet
	}
	s.IMS = ims
	if _, err := p.SaveDraft(ctx, s); err != nil {
		return nil, err
	}
	return p.IMS(ctx)
}

func imsState(st *State, h core.HostFacts) *IMSState {
	s := st.Site
	out := &IMSState{IMS: s.IMS, Deployed: st.Deployed, Defaults: core.IMSDefaults(s), DNNDefault: core.IMSDNN(s, s.IMS.DNN),
		Problems: nonNil(st.Problems), View: IMSView{IMSView: core.IMSViewOf(s)}}
	if out.IMS.PCSCF == nil {
		out.IMS.PCSCF = []string{}
	}
	if st.Applied != nil {
		a := st.Applied.IMS
		out.Applied = &a
	}
	name := s.IMS.DNN
	if name == "" {
		name = core.DefaultIMSDNN
	}
	for _, d := range s.DNNs {
		if d.Name == name {
			dd := d
			out.DNN = &dd
		}
	}
	if nb := s.IMS.BGP; nb != nil {
		out.View.PeerAddress = peerAddress(s, h, *nb)
	}
	return out
}

// peerAddress is the address of this host a BGP neighbor talks to.
func peerAddress(s core.Site, h core.HostFacts, n core.BGPNeighbor) string {
	if n.UpdateSource != "" {
		return n.UpdateSource
	}
	a, err := netip.ParseAddr(n.Address)
	if err != nil {
		return ""
	}
	var cands []string
	for _, hi := range h.Interfaces {
		cands = append(cands, hi.Addresses...)
	}
	if l3 := s.Network.L3; s.Network.Mode == core.ModeL3 && l3 != nil {
		cands = append(cands, l3.TransitAddress)
	}
	for _, c := range cands {
		if p, err := netip.ParsePrefix(c); err == nil && p.Bits() < 32 && p.Masked().Contains(a) {
			return p.Addr().String()
		}
	}
	return ""
}

// JobRestartMobility is the job that restarts the MME and AMF.
const JobRestartMobility = "core.restart_mobility"

// RestartMobility restarts the MME and AMF of the core in force, as a job:
// they cache subscriber profiles, so a subscriber's APN/DNN change reaches
// attached phones only after it. reason is shown on the job.
func (p *Provisioner) RestartMobility(ctx context.Context, by uint64, reason string) (uint64, error) {
	if id := p.Running(); id != 0 {
		return 0, ErrBusy
	}
	st, _, err := p.load(ctx)
	if err != nil {
		return 0, err
	}
	if st.Applied == nil || !st.Deployed {
		return 0, &ProblemsError{Problems: []core.Problem{{Message: "Deploy the core first.", Severity: core.SeverityError}}}
	}
	var units []string
	for _, nf := range core.EnabledNFs(st.Applied.CoreType) {
		if nf == "mme" || nf == "amf" {
			units = append(units, core.Unit(nf))
		}
	}
	steps := []jobs.Step{}
	for _, u := range units {
		steps = append(steps, jobs.Step{Name: "Restart " + u, Do: func(sc *jobs.StepContext) error {
			if _, err := p.traced.UnitAction(sc, u, "restart"); err != nil {
				return err
			}
			return p.verifyUnits(sc, []string{u}, 3*time.Second)
		}})
	}
	if reason == "" {
		reason = "subscriber profiles changed"
	}
	return p.jobs.Start(ctx, jobs.Spec{Kind: JobRestartMobility, Title: "Restart the MME and AMF", Trigger: reason, CreatedBy: by,
		Input: map[string]any{"units": units, "reason": reason}, Steps: steps})
}
