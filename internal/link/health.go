package link

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

func permsOf(scopes []string) []auth.Permission {
	out := make([]auth.Permission, 0, len(scopes))
	for _, s := range scopes {
		out = append(out, auth.Permission(s))
	}
	return out
}

func tokenOpts(perms []auth.Permission, sources []string) auth.TokenOptions {
	return auth.TokenOptions{Perms: perms, LinkScopes: true, AllowedSources: sources}
}

// CoreStatus is the core's status summary (heartbeat and status).
type CoreStatus struct {
	Deployed  bool      `json:"deployed"`
	ENBs      int       `json:"enbs"`
	GNBs      int       `json:"gnbs"`
	UEs4G     int       `json:"ues_4g"`
	UEs5G     int       `json:"ues_5g"`
	Sessions  int       `json:"sessions"`
	NFsDown   []string  `json:"nfs_down" doc:"Enabled NFs that aren't running"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Check is one check (the shape of EasyIMS's checks).
type Check struct {
	ID     string `json:"id" example:"bgp.session"`
	Title  string `json:"title" example:"BGP to EasyIMS"`
	Result string `json:"result" enum:"pass,warn,fail,skip" example:"pass"`
	Side   string `json:"side" enum:"core,ims" example:"core"`
	Detail string `json:"detail" example:"Established"`
	Fix    string `json:"fix,omitempty" required:"false"`
}

// PendingView is what waits on the core.
type PendingView struct {
	RestartMobility bool       `json:"restart_mobility" doc:"Subscriber DNN changes made through the link wait for POST /link/core/restart-mobility"`
	Since           *time.Time `json:"since,omitempty" required:"false"`
	IMSIs           int        `json:"imsis" doc:"Subscribers changed since (counted per ims-access call)"`
}

// Drift reports that the core no longer matches the applied intent.
type Drift struct {
	Detail string   `json:"detail" example:"the deployed ims settings differ from the applied link intent"`
	Paths  []string `json:"paths" example:"[\"ims.pcscf\"]"`
}

// StatusResult answers GET /link/status (and is the heartbeat's answer
// without the request).
type StatusResult struct {
	LinkState             string          `json:"link_state" enum:"pairing,linked,subscribers_only,out_of_step,unreachable,overridden,unlinked" example:"linked"`
	LinkID                string          `json:"link_id" example:"lnk_01JFX3M7Q2"`
	PeerKind              string          `json:"peer_kind" enum:"easyims,easydns" example:"easyims" doc:"The linked peer's kind"`
	CoreRevision          int64           `json:"core_revision" example:"42"`
	CoreETag              string          `json:"core_etag" example:"\"m42-9b0e1c2d\""`
	DNSRevision           *int64          `json:"dns_revision" nullable:"true" example:"7" doc:"EasyDNS link: the DNS manifest's revision (GET /link/dns when it changed); null for EasyIMS"`
	DNSETag               string          `json:"dns_etag" example:"\"d7-4e1f0a2b\"" doc:"EasyDNS link: the DNS manifest's ETag; empty for EasyIMS"`
	IntentRevision        *int64          `json:"intent_revision" nullable:"true" example:"17"`
	IntentAppliedRevision *int64          `json:"intent_applied_revision" nullable:"true" example:"17"`
	PendingChanges        []ChangeSummary `json:"pending_changes" doc:"Changes running or waiting for the core's approval"`
	ServerTime            time.Time       `json:"server_time"`
	CoreStatus            CoreStatus      `json:"core_status"`
	Checks                []Check         `json:"checks"`
	Drift                 *Drift          `json:"drift" nullref:"true"`
	Pending               PendingView     `json:"pending"`
	CoreBuild             core.BuildInfo  `json:"core_build"`
	Policy                Policy          `json:"policy"`
	Overridden            bool            `json:"overridden"`
	LastHeartbeatAt       *time.Time      `json:"last_heartbeat_at" nullable:"true"`
}

// HeartbeatRequest is EasyIMS's status report.
type HeartbeatRequest struct {
	IMSRevision int64          `json:"ims_revision" required:"false" example:"17" doc:"EasyIMS: the revision of its current IMS manifest. EasyDNS: 0 or absent"`
	SentAt      time.Time      `json:"sent_at" doc:"The peer's clock when it sent this (time.skew)"`
	Status      map[string]any `json:"status" required:"false" doc:"The peer's status, kept as sent and shown on the core's IMS & voice page. EasyIMS: deployed, registered_ues, calls_active, rx, n5, bgp, dns_forward, checks[], version (its running version; the core keeps it as the link's peer version); EasyDNS: its own summary (zones served, checks[])"`
}

// state computes the API link state.
func (s *Service) state(ctx context.Context, l *Link) string {
	if l == nil || l.State == StateUnlinked {
		return LinkUnlinked
	}
	if l.Overridden {
		return LinkOverridden
	}
	if l.LastHeartbeatAt != nil && s.now().Sub(*l.LastHeartbeatAt) > 3*time.Minute {
		return LinkUnreachable
	}
	if kindOf(l) == PeerEasyDNS {
		// EasyDNS only reads: it has no intent to be out of step with.
		return LinkLinked
	}
	if l.Intent == nil {
		// EasyIMS paired without IMS settings (it only reads subscribers).
		return LinkSubscribersOnly
	}
	if l.Applied == nil || l.Applied.Revision != l.Intent.Revision {
		return LinkOutOfStep
	}
	if list, err := s.d.Store.Changes(ctx, l.ID, 10); err == nil {
		for _, c := range list {
			if c.Status == ChangePending || (c.Status == ChangeRunning && c.Kind != KindRestart) {
				return LinkOutOfStep
			}
		}
	}
	return LinkLinked
}

// Status answers GET /link/status.
func (s *Service) Status(ctx context.Context, l *Link) (*StatusResult, error) {
	m, etag, err := s.Manifest(ctx)
	if err != nil {
		return nil, err
	}
	if cur, err := s.d.Store.GetLink(ctx, l.ID); err == nil {
		l = cur
	}
	out := &StatusResult{LinkState: s.state(ctx, l), LinkID: l.ID, PeerKind: kindOf(l), CoreRevision: m.Revision, CoreETag: etag, ServerTime: s.now(),
		PendingChanges: []ChangeSummary{}, CoreBuild: core.CoreBuild, Policy: l.Policy, Overridden: l.Overridden, LastHeartbeatAt: l.LastHeartbeatAt}
	if l.Intent != nil {
		r := l.Intent.Revision
		out.IntentRevision = &r
	}
	if l.Applied != nil {
		r := l.Applied.Revision
		out.IntentAppliedRevision = &r
	}
	if list, err := s.d.Store.Changes(ctx, l.ID, 20); err == nil {
		for i := range list {
			c := s.settle(ctx, &list[i])
			if c.Status == ChangePending || c.Status == ChangeRunning {
				out.PendingChanges = append(out.PendingChanges, summary(*c))
			}
		}
	}
	if s.d.CoreStatus != nil {
		out.CoreStatus = s.d.CoreStatus(ctx)
	}
	if out.CoreStatus.NFsDown == nil {
		out.CoreStatus.NFsDown = []string{}
	}
	out.Pending = PendingView{RestartMobility: l.PendingRestartSince != nil, Since: l.PendingRestartSince, IMSIs: l.PendingRestartIMSIs}
	if kindOf(l) == PeerEasyDNS {
		dm, detag, err := s.DNSManifest(ctx)
		if err != nil {
			return nil, err
		}
		rev := dm.Revision
		out.DNSRevision, out.DNSETag = &rev, detag
		out.Checks = s.dnsChecks(ctx, l, dm)
		return out, nil
	}
	out.Checks, out.Drift = s.checks(ctx, l, m)
	return out, nil
}

// maxPeerVersion caps the version a heartbeat can set.
const maxPeerVersion = 64

// peerVersion reads status["version"]: a string, trimmed and capped; anything
// else (missing, empty, not a string) is "" and leaves the stored one.
func peerVersion(status map[string]any) string {
	v, _ := status["version"].(string)
	v = strings.TrimSpace(v)
	if r := []rune(v); len(r) > maxPeerVersion {
		v = string(r[:maxPeerVersion])
	}
	return v
}

// Heartbeat records EasyIMS's report and answers with the core's status.
func (s *Service) Heartbeat(ctx context.Context, l *Link, in HeartbeatRequest) (*StatusResult, error) {
	s.mu.Lock()
	cur, err := s.d.Store.GetLink(ctx, l.ID)
	if err == nil {
		now := s.now()
		hb := Heartbeat(in)
		cur.LastHeartbeat, cur.LastHeartbeatAt = &hb, &now
		if v := peerVersion(in.Status); v != "" && v != cur.Peer.Version {
			cur.Peer.Version = v
		}
		err = s.d.Store.SaveLink(ctx, cur)
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return s.Status(ctx, cur)
}

func check(id, title, result, detail, fix string) Check {
	return Check{ID: id, Title: title, Result: result, Side: "core", Detail: detail, Fix: fix}
}

// checks are the core's side of the link checks (§7.2).
func (s *Service) checks(ctx context.Context, l *Link, m *CoreManifest) ([]Check, *Drift) {
	out := []Check{}
	plans, err := s.d.Core.Plans(ctx)
	if err != nil || !plans.Deployed || plans.Applied == nil {
		out = append(out, check("core.deployed", "The core is deployed", "fail", "no core plan is in force", "Deploy the core on EasyOpen5GS (Core setup)"))
		return out, nil
	}
	site := plans.Applied.Clone()
	core.Normalize(&site)
	out = append(out, check("core.deployed", "The core is deployed", "pass", "", ""))
	intent := l.Intent
	// link.version
	if intent == nil {
		out = append(out, check("link.version", "Link API version", "skip", "no IMS manifest yet", ""))
	} else if intent.SchemaVer == SchemaVersion {
		out = append(out, check("link.version", "Link API version", "pass", fmt.Sprintf("schema %d", intent.SchemaVer), ""))
	} else {
		out = append(out, check("link.version", "Link API version", "fail", fmt.Sprintf("schema %d, the core speaks %d", intent.SchemaVer, SchemaVersion), "Update the older side"))
	}
	if intent != nil {
		if intent.PLMN.MCC == site.Identity.MCC && intent.PLMN.MNC == site.Identity.MNC {
			out = append(out, check("plmn.match", "Same PLMN", "pass", site.Identity.MCC+"/"+site.Identity.MNC, ""))
		} else {
			out = append(out, check("plmn.match", "Same PLMN", "fail", fmt.Sprintf("EasyIMS %s/%s, core %s/%s", intent.PLMN.MCC, intent.PLMN.MNC, site.Identity.MCC, site.Identity.MNC), "Change one side's PLMN"))
		}
	}
	if c, ok := skewCheck(l); ok {
		out = append(out, c)
	}
	ims := site.IMS
	var dnnIMS, dnnUt *core.DNN
	for i := range site.DNNs {
		d := &site.DNNs[i]
		switch {
		case strings.EqualFold(d.Name, ims.DNN):
			dnnIMS = d
		case strings.EqualFold(d.Name, core.XCAPDNN):
			dnnUt = d
		}
	}
	resolver := ""
	if intent != nil {
		resolver = intent.DNS.UEResolver
		if resolver == "" && len(intent.DNS.Servers) > 0 {
			resolver = intent.DNS.Servers[0]
		}
	}
	switch {
	case !ims.Enabled:
		out = append(out, check("dnn.ims", "The IMS DNN", "fail", "the IMS settings are off on the core", "Apply the link"))
	case dnnIMS == nil:
		out = append(out, check("dnn.ims", "The IMS DNN", "fail", "no "+ims.DNN+" DNN", "Apply the link"))
	default:
		var bad []string
		if dnnIMS.NAT {
			bad = append(bad, "NATed")
		}
		if !slices.Contains(AnnouncedOf(site), dnnIMS.Subnet) {
			bad = append(bad, "not announced")
		}
		if dnnIMS.MTU > core.IMSMTU {
			bad = append(bad, fmt.Sprintf("MTU %d > %d", dnnIMS.MTU, core.IMSMTU))
		}
		if resolver != "" && !slices.Contains(dnnIMS.DNS, resolver) {
			bad = append(bad, "UE DNS isn't "+resolver)
		}
		if intent != nil && !slices.Equal(ims.PCSCF, intent.PCSCF.IPv4) {
			bad = append(bad, "P-CSCF list differs")
		}
		if len(bad) == 0 {
			out = append(out, check("dnn.ims", "The IMS DNN", "pass", fmt.Sprintf("%s %s, no NAT, announced", dnnIMS.Name, dnnIMS.Subnet), ""))
		} else {
			out = append(out, check("dnn.ims", "The IMS DNN", "fail", strings.Join(bad, "; "), "Apply the link"))
		}
	}
	if intent != nil && requested(*intent, "ut") != nil {
		switch {
		case dnnUt == nil:
			out = append(out, check("dnn.xcap", "The xcap DNN (Ut)", "fail", "no xcap DNN", "Apply the link"))
		case !slices.Contains(AnnouncedOf(site), dnnUt.Subnet):
			out = append(out, check("dnn.xcap", "The xcap DNN (Ut)", "fail", "not announced to EasyIMS", "Apply the link"))
		default:
			out = append(out, check("dnn.xcap", "The xcap DNN (Ut)", "pass", dnnUt.Subnet, ""))
		}
	}
	// nat.exempt
	if ims.Enabled {
		exempt := core.NATExempt(site)
		var miss []string
		if intent != nil {
			for _, a := range manifestAddresses(*intent) {
				if !containsAddr(exempt, a) {
					miss = append(miss, a)
				}
			}
		}
		if len(miss) == 0 {
			out = append(out, check("nat.exempt", "No NAT toward EasyIMS", "pass", fmt.Sprintf("%d addresses exempt", len(exempt)), ""))
		} else {
			out = append(out, check("nat.exempt", "No NAT toward EasyIMS", "fail", "not exempt: "+strings.Join(miss, ", "), "Apply the link"))
		}
	}
	// hss.sms_over_ims
	if intent != nil && core.Has4G(site.CoreType) {
		want := ""
		if intent.SMSC != nil && intent.SMSC.Enabled {
			want = intent.SMSC.SIPURI
		}
		if ims.SMSOverIMS == want {
			out = append(out, check("hss.sms_over_ims", "HSS sms_over_ims", "pass", orNone(want), ""))
		} else {
			out = append(out, check("hss.sms_over_ims", "HSS sms_over_ims", "fail", fmt.Sprintf("rendered %s, EasyIMS wants %s", orNone(ims.SMSOverIMS), orNone(want)), "Apply the link"))
		}
	}
	// pcf.qos_profiles
	if intent != nil && len(intent.N5QoSProfiles) > 0 {
		var miss []string
		for _, q := range intent.N5QoSProfiles {
			if !slices.Contains(m.N5.QoSReferences, q.Reference) {
				miss = append(miss, q.Reference)
			}
		}
		if len(miss) == 0 {
			out = append(out, check("pcf.qos_profiles", "PCF QoS references", "pass", strings.Join(m.N5.QoSReferences, ", "), ""))
		} else {
			out = append(out, check("pcf.qos_profiles", "PCF QoS references", "warn", "not rendered: "+strings.Join(miss, ", "), "v1 renders qosVoNR only"))
		}
	}
	// ims_facing
	if site.Network.Mode == core.ModeL2 && core.PerNFL2(site) == nil && ims.Enabled {
		if core.IMSFacingAddress(site) == "" {
			out = append(out, check("ims_facing", "IMS-facing address (L2)", "fail", "none: EasyIMS can't reach the PCRF, SCP or DNS", "Set the IMS-facing address on the core's Network step"))
		} else {
			out = append(out, check("ims_facing", "IMS-facing address (L2)", "pass", core.IMSFacingAddress(site), ""))
		}
	}
	// bgp.session
	if ims.Enabled && ims.BGP != nil {
		st := ""
		for _, n := range m.BGP.Neighbors {
			if n.Address == ims.BGP.Address {
				st = n.State
			}
		}
		switch {
		case strings.EqualFold(st, "Established"):
			out = append(out, check("bgp.session", "BGP to EasyIMS", "pass", "Established", ""))
		case st == "":
			out = append(out, check("bgp.session", "BGP to EasyIMS", "warn", "state unknown", "Check FRR on the core"))
		default:
			out = append(out, check("bgp.session", "BGP to EasyIMS", "fail", st, "Check TCP 179 between the peering addresses, the AS numbers and the password"))
		}
	}
	// subscribers.restart
	if l.PendingRestartSince != nil {
		age := s.now().Sub(*l.PendingRestartSince)
		res := "pass"
		if age > time.Hour {
			res = "warn"
		}
		out = append(out, check("subscribers.restart", "Subscriber changes reached the MME/AMF", res,
			fmt.Sprintf("pending since %s", l.PendingRestartSince.Format(time.RFC3339)), "Restart the MME/AMF (phones re-attach)"))
	} else {
		out = append(out, check("subscribers.restart", "Subscriber changes reached the MME/AMF", "pass", "nothing pending", ""))
	}
	// drift: the applied intent against what is deployed.
	var drift *Drift
	if l.Applied != nil && !l.Overridden {
		want := TargetSite(site, *l.Applied, l.Policy)
		paths := []string{}
		for _, c := range siteChanges(&site, want) {
			paths = append(paths, c.Path)
		}
		if len(paths) > 0 {
			drift = &Drift{Detail: "the deployed core differs from the applied link intent (a rollback or a hand edit)", Paths: paths}
			out = append(out, check("drift", "The core matches the link", "fail", strings.Join(paths, ", "), "Re-apply the link from EasyIMS, or accept the core's values there"))
		} else {
			out = append(out, check("drift", "The core matches the link", "pass", "", ""))
		}
	}
	return out, drift
}

// skewCheck is time.skew from the last heartbeat (ok false before one).
func skewCheck(l *Link) (Check, bool) {
	hb := l.LastHeartbeat
	if hb == nil || l.LastHeartbeatAt == nil || hb.SentAt.IsZero() {
		return Check{}, false
	}
	skew := math.Abs(float64(l.LastHeartbeatAt.Sub(hb.SentAt).Milliseconds()))
	res := "pass"
	switch {
	case skew > 5000:
		res = "fail"
	case skew > 500:
		res = "warn"
	}
	return check("time.skew", "Clocks agree", res, fmt.Sprintf("%.0f ms (heartbeat; includes the network delay)", skew), "Synchronise both hosts to the same NTP sources"), true
}

// dnsChecks are the core's side of an EasyDNS link's checks: the core is
// deployed (its DNS manifest has zones), the clocks agree.
func (s *Service) dnsChecks(_ context.Context, l *Link, dm *DNSManifest) []Check {
	out := []Check{}
	if !dm.Deployed {
		out = append(out, check("core.deployed", "The core is deployed", "fail", "no core plan is in force: the DNS manifest has no zones", "Deploy the core on EasyOpen5GS (Core setup)"))
	} else {
		out = append(out, check("core.deployed", "The core is deployed", "pass", "", ""))
		n := 0
		for _, z := range dm.Zones {
			n += len(z.Records)
		}
		out = append(out, check("dns.manifest", "DNS manifest", "pass", fmt.Sprintf("revision %d: %d zones, %d records", dm.Revision, len(dm.Zones), n), ""))
	}
	if c, ok := skewCheck(l); ok {
		out = append(out, c)
	}
	return out
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

func containsAddr(list []string, a string) bool {
	for _, x := range list {
		if x == a || x == a+"/32" || strings.HasPrefix(x, a+"/") {
			return true
		}
		if strings.Contains(x, "/") && cidrContains(x, a) {
			return true
		}
	}
	return false
}

// AnnouncedOf are the pools the core announces (masked).
func AnnouncedOf(s core.Site) []string { return core.AnnouncedPools(s) }

// ---------------------------------------------------------------- core view

// LinkView is the link as the core's IMS card shows it (GET /link).
type LinkView struct {
	State          string          `json:"state" enum:"pairing,linked,subscribers_only,out_of_step,unreachable,overridden,unlinked"`
	PeerKind       string          `json:"peer_kind" enum:"easyims,easydns" example:"easyims" doc:"The peer kind this view is about (GET /link?kind=)"`
	LinkID         string          `json:"link_id,omitempty" required:"false"`
	Peer           *Peer           `json:"peer" nullref:"true"`
	Scopes         []string        `json:"scopes"`
	Policy         Policy          `json:"policy"`
	AllowedSources []string        `json:"allowed_sources"`
	CreatedAt      *time.Time      `json:"created_at" nullable:"true"`
	Overridden     bool            `json:"overridden"`
	OverriddenAt   *time.Time      `json:"overridden_at" nullable:"true"`
	OverriddenBy   string          `json:"overridden_by"`
	PairingOpen    bool            `json:"pairing_open"`
	PairingExpires *time.Time      `json:"pairing_expires_at" nullable:"true"`
	Intent         *IntentRef      `json:"intent" nullref:"true"`
	Status         *StatusResult   `json:"status" nullref:"true"`
	Heartbeat      *Heartbeat      `json:"last_heartbeat" nullref:"true" doc:"The peer's last status report"`
	Changes        []ChangeSummary `json:"changes" doc:"The newest changes"`
}

// View answers GET /link for the core's administrator: a peer kind's
// link (easyims, easydns; "" is easyims) and its open pairing codes.
func (s *Service) View(ctx context.Context, kind string) (*LinkView, error) {
	kind = peerKind(kind)
	if !slices.Contains(PeerKinds, kind) {
		return nil, &Error{Status: 422, Code: "link.invalid", Detail: "unknown peer kind",
			Errors: []FieldError{{Location: "query.kind", Message: strings.Join(PeerKinds, " or "), Value: kind}}}
	}
	out := &LinkView{State: LinkUnlinked, PeerKind: kind, Scopes: []string{}, AllowedSources: []string{}, Changes: []ChangeSummary{}, Policy: DefaultPolicy}
	if codes, err := s.d.Store.OpenCodes(ctx, s.now()); err == nil {
		for _, c := range codes {
			if c.UsedAt == nil && !c.Burnt && peerKind(c.PeerKind) == kind {
				out.PairingOpen = true
				e := c.ExpiresAt
				out.PairingExpires = &e
			}
		}
	}
	l, err := s.active(ctx, kind)
	if err != nil {
		return nil, err
	}
	if l == nil {
		if out.PairingOpen {
			out.State = LinkPairing
		}
		return out, nil
	}
	p := l.Peer
	ca := l.CreatedAt
	out.LinkID, out.Peer, out.Scopes, out.Policy, out.AllowedSources, out.CreatedAt = l.ID, &p, l.Scopes, l.Policy, l.AllowedSources, &ca
	out.Overridden, out.OverriddenAt, out.OverriddenBy, out.Heartbeat = l.Overridden, l.OverriddenAt, l.OverriddenBy, l.LastHeartbeat
	if l.Intent != nil && l.IntentStoredAt != nil {
		out.Intent = &IntentRef{Revision: l.Intent.Revision, ETag: l.IntentETag, StoredAt: *l.IntentStoredAt}
	}
	st, err := s.Status(ctx, l)
	if err != nil {
		return nil, err
	}
	out.Status, out.State = st, st.LinkState
	if list, err := s.Changes(ctx, l, 0, 10); err == nil {
		out.Changes = list
	}
	return out, nil
}
