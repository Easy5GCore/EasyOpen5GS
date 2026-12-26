package easydns

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/cluster"
)

// Live is the last live reading of the EasyDNS servers (refreshed by Run
// every 15 s and after a run): roles from every node's public GET /ha/role,
// the active node's GET /ha/status, and the source.
type Live struct {
	At      time.Time
	Roles   map[string]*HARole
	RoleErr map[string]string
	HA      *HAStatusBody
	Source  *Source
	// Versions is the EasyDNS version each node runs now, read from the
	// active node's GET /system (a standby has no signed-in API; both nodes
	// of a pair run the same version). Absent: not read.
	Versions map[string]string
}

// liveVersion is the version of a node now: the live reading, else the one
// stored at the claim.
func liveVersion(lv *Live, n NodeRec) string {
	if lv != nil {
		if v := lv.Versions[n.Node]; v != "" {
			return v
		}
	}
	return n.Version
}

// versionOnly strips the commit from GET /system's "1.2.3 (abc1234)".
func versionOnly(v string) string {
	if i := strings.Index(v, " ("); i > 0 {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}

func (s *Service) clearLive() {
	s.vmu.Lock()
	s.live = nil
	s.vmu.Unlock()
}

func (s *Service) liveView() *Live {
	s.vmu.Lock()
	defer s.vmu.Unlock()
	return s.live
}

// refreshLive reads the EasyDNS servers now.
func (s *Service) refreshLive(ctx context.Context) {
	rec, err := s.d.Store.Load(ctx)
	if err != nil || rec == nil || rec.State == StateReleased || rec.node("a") == nil || !rec.node("a").Claimed {
		s.clearLive()
		return
	}
	lv := &Live{At: s.now(), Roles: map[string]*HARole{}, RoleErr: map[string]string{}}
	var eps []Endpoint
	for _, n := range rec.Nodes {
		eps = append(eps, n.Endpoint())
	}
	pub, err := NewPair(s.d.Dial, eps, "")
	if err == nil {
		for _, c := range pub.public {
			var r HARole
			cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
			err := c.Do(cctx, Call{Method: http.MethodGet, Path: "/ha/role", Out: &r})
			cancel()
			if err != nil {
				lv.RoleErr[c.EP.Node] = err.Error()
				continue
			}
			lv.Roles[c.EP.Node] = &r
		}
	}
	if p, err := s.pairClient(ctx, rec); err == nil {
		if rec.Pairing.Formed {
			p.FindActive(ctx)
		}
		s.syncRole(ctx, rec, p)
		if rec.Pairing.Formed {
			var hs HAStatusBody
			cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			if err := p.Do(cctx, Call{Method: http.MethodGet, Path: "/ha/status", Out: &hs}); err == nil {
				lv.HA = &hs
			}
			cancel()
		}
		var sys struct {
			Version string `json:"version"`
		}
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := p.Do(cctx, Call{Method: http.MethodGet, Path: "/system", Out: &sys})
		cancel()
		if v := versionOnly(sys.Version); err == nil && v != "" {
			lv.Versions = map[string]string{}
			for id := range lv.Roles {
				lv.Versions[id] = v
			}
		}
		if rec.Source.ID != "" {
			var src Source
			cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			if err := p.Do(cctx, Call{Method: http.MethodGet, Path: "/sources/" + url.PathEscape(rec.Source.ID), Out: &src}); err == nil {
				lv.Source = &src
			}
			cancel()
		}
	}
	s.vmu.Lock()
	s.live = lv
	s.vmu.Unlock()
	s.storeVersions(ctx, rec, lv)
}

// storeVersions keeps the live version in the record when it differs (so it
// persists); it writes nothing when nothing changed, nor while a run owns
// the record.
func (s *Service) storeVersions(ctx context.Context, rec *Record, lv *Live) {
	changed := false
	for i := range rec.Nodes {
		if v := lv.Versions[rec.Nodes[i].Node]; v != "" && v != rec.Nodes[i].Version {
			rec.Nodes[i].Version, changed = v, true
		}
	}
	if changed && !s.Running() {
		_ = s.d.Store.Save(ctx, rec)
	}
}

// ------------------------------------------------------------- status

// Status is GET /easydns.
type Status struct {
	Adopted    bool   `json:"adopted" doc:"This core owns EasyDNS servers (an adoption exists and is not released)"`
	State      string `json:"state" enum:"none,running,needs_input,failed,done,releasing,released" doc:"none: never adopted; running: a run works on it; needs_input: waiting for you (the addresses, or a new owner code: last_error says which); failed: a step failed (retry); done: adopted and verified; releasing; released"`
	Mode       string `json:"mode,omitempty" required:"false" enum:",standalone,pair" doc:"standalone: one EasyDNS server (a single core); pair: two, formed into an EasyDNS pair (a core pair)"`
	CorePaired bool   `json:"core_paired" doc:"This core is an HA pair (paste codes for EasyDNS A and B)"`
	Running    bool   `json:"running" doc:"A run is in progress on this core node"`
	JobID      uint64 `json:"job_id,omitempty" required:"false" doc:"The core job of the current or last run"`
	// Steps of the state machine, in order.
	Steps     []StepRec     `json:"steps" doc:"The steps in order: claim, addresses, network, pair and token (pair only), source, dns, verify (release while releasing); state pending, running, done, failed, waiting or skipped"`
	Nodes     []NodeStatus  `json:"nodes" doc:"The EasyDNS nodes, a first"`
	Addresses Addresses     `json:"addresses" doc:"The L3 addresses: what you gave, completed from the EasyDNS nodes' networks and the core"`
	Missing   []string      `json:"missing" doc:"Address fields still to give (while state is needs_input)"`
	Confirmed bool          `json:"confirmed" doc:"You confirmed the addresses"`
	Pair      *PairStatus   `json:"pair,omitempty" required:"false" doc:"The EasyDNS pair (pair mode)"`
	Floating  Floating      `json:"floating" doc:"The floating DNS addresses (the active node holds them)"`
	Network   NetRec        `json:"network"`
	Source    *SourceStatus `json:"source,omitempty" required:"false" doc:"This core as an EasyDNS source"`
	DNS       DNSRec        `json:"dns"`
	Verify    VerifyRec     `json:"verify"`
	LastError *StepError    `json:"last_error,omitempty" required:"false" doc:"Why the run stopped (state failed or needs_input)"`
	StartedAt *time.Time    `json:"started_at,omitempty" required:"false"`
	StartedBy string        `json:"started_by,omitempty" required:"false"`
	UpdatedAt *time.Time    `json:"updated_at,omitempty" required:"false"`
	DoneAt    *time.Time    `json:"done_at,omitempty" required:"false"`
	LiveAt    *time.Time    `json:"live_at,omitempty" required:"false" doc:"When roles, pair and source were last read live"`
	Handover  *HandoverView `json:"handover,omitempty" required:"false" doc:"The handover of the core's DNS to these servers (GET /easydns/handover has the whole of it)"`
	Owner     *OwnerView    `json:"owner,omitempty" required:"false" doc:"Who owns the EasyDNS servers: this core (role core), or EasyManager after an owner transfer (role delegate: this core manages the DNS plan, the appliances and telecom DNS only; the network, HA pair and handover are EasyManager's)"`
	Sync      *SyncView     `json:"sync,omitempty" required:"false" doc:"The check after the last change of the core's DNS manifest (this core node, since its API started): EasyDNS took the revision and answers the changed records"`
}

// HandoverView is the handover in short.
type HandoverView struct {
	State   string `json:"state" enum:",running,done,rolled_back,failed,reverting,reverted" doc:"empty: never run; running; done: the EasyDNS servers answer the core's names; rolled_back: a step failed and the rollback worked; failed: the rollback failed too; reverting; reverted: taken back to BIND"`
	Adopted string `json:"adopted,omitempty" required:"false" doc:"The core's DNS /32 EasyDNS serves"`
	JobID   uint64 `json:"job_id,omitempty" required:"false"`
}

// NodeStatus is one EasyDNS node.
type NodeStatus struct {
	Node        string     `json:"node" enum:"a,b"`
	Hostname    string     `json:"hostname,omitempty" required:"false"`
	Version     string     `json:"version,omitempty" required:"false"`
	Management  string     `json:"management" doc:"The management address (from its owner code)"`
	Port        int        `json:"port"`
	Fingerprint string     `json:"fingerprint" doc:"The pinned certificate fingerprint"`
	Claimed     bool       `json:"claimed"`
	ClaimedAt   *time.Time `json:"claimed_at,omitempty" required:"false"`
	TokenPrefix string     `json:"token_prefix,omitempty" required:"false" doc:"The owner token's prefix (the token itself is never shown)"`
	Merged      bool       `json:"merged" doc:"Node b after the join: its own token is gone, the pair works with node a's"`
	Interfaces  []string   `json:"interfaces" doc:"The node's interface names (its network model)"`
	NSName      string     `json:"ns_name,omitempty" required:"false" doc:"The name server it serves (ns1 on node a, ns2 on node b; pair only)"`
	Loopback    string     `json:"loopback,omitempty" required:"false" doc:"Its node loopback (the name server address)"`
	Transit     string     `json:"transit,omitempty" required:"false"`
	Link        string     `json:"link,omitempty" required:"false" doc:"Its ha0 pair-link address"`
	Role        string     `json:"role" doc:"active, standby, single (no pair), promoting, demoting, fault or unknown"`
	Answering   *bool      `json:"answering,omitempty" required:"false" doc:"It answered the last live read"`
	Detail      string     `json:"detail,omitempty" required:"false"`
	LastHeard   *time.Time `json:"last_heard,omitempty" required:"false" doc:"When the active node last heard this one (the standby)"`
}

// PairStatus is the EasyDNS pair.
type PairStatus struct {
	Formed    bool           `json:"formed"`
	Phase     string         `json:"phase,omitempty" required:"false" doc:"The pairing session's phase on node a: checked, running, failed, done, cancelled"`
	Stage     string         `json:"stage,omitempty" required:"false" doc:"adopt, bundle, send, join"`
	Error     string         `json:"error,omitempty" required:"false"`
	Retries   int            `json:"retries"`
	Local     []ProgressStep `json:"local" doc:"Node a's pairing steps"`
	Remote    []ProgressStep `json:"remote" doc:"Node b's join steps"`
	Checks    []HACheck      `json:"checks" doc:"The session's checks"`
	Active    string         `json:"active,omitempty" required:"false" enum:",a,b"`
	Degraded  bool           `json:"degraded" doc:"The standby does not serve the version in force"`
	Reason    string         `json:"reason,omitempty" required:"false"`
	Version   int64          `json:"version,omitempty" required:"false" doc:"The DNS version deployed on the active node"`
	LastPulse *time.Time     `json:"last_pulse,omitempty" required:"false" doc:"When the active node last heard the standby's heartbeat"`
}

// Floating are the floating DNS addresses.
type Floating struct {
	Auth      string `json:"auth,omitempty" required:"false" doc:"The authoritative floating /32"`
	Recursive string `json:"recursive,omitempty" required:"false" doc:"The recursive floating /32"`
}

// SourceStatus is this core as an EasyDNS source.
type SourceStatus struct {
	ID               string       `json:"id"`
	State            string       `json:"state" doc:"linked, unreachable, unlinked, trust_failed, error"`
	Policy           string       `json:"policy,omitempty" required:"false"`
	Revision         int64        `json:"revision"`
	AcceptedRevision int64        `json:"accepted_revision"`
	Held             bool         `json:"held"`
	HeldReason       string       `json:"held_reason,omitempty" required:"false"`
	Conflicts        int          `json:"conflicts"`
	Zones            int          `json:"zones"`
	Records          int          `json:"records"`
	HA               bool         `json:"ha" doc:"EasyDNS sees this core as a pair"`
	Nodes            []SourceNode `json:"nodes" doc:"The core nodes as EasyDNS follows them"`
	AllowedSources   []string     `json:"allowed_sources" doc:"Where the core's EasyDNS link token works from"`
	LastError        string       `json:"last_error,omitempty" required:"false"`
}

// Status is the adoption's status.
func (s *Service) Status(ctx context.Context) (*Status, error) {
	out := &Status{State: "none", Steps: []StepRec{}, Nodes: []NodeStatus{}, Missing: []string{}, Running: s.Running()}
	// Self may fail on the peer's certificate and still say the core is a pair.
	self, _ := s.d.Core.Self(ctx)
	out.CorePaired = self.Paired
	rec, err := s.d.Store.Load(ctx)
	if err != nil || rec == nil {
		return out, err
	}
	lv := s.liveView()
	out.State, out.Mode, out.JobID, out.Steps = rec.State, rec.Mode, rec.JobID, rec.Steps
	out.Adopted = rec.State != StateReleased
	out.Addresses, out.Confirmed, out.Network, out.DNS, out.Verify, out.LastError = rec.Addresses, rec.Confirmed, rec.Network, rec.DNS, rec.Verify, rec.LastError
	if out.Addresses.Nodes == nil {
		out.Addresses.Nodes = []NodeAddress{}
	}
	if rec.State == StateNeedsInput || rec.State == StateRunning || rec.State == StateFailed {
		out.Missing = append(out.Missing, missing(rec)...)
	}
	out.Floating = Floating{Auth: rec.Addresses.Auth, Recursive: rec.Addresses.Recursive}
	out.StartedAt, out.StartedBy, out.DoneAt = &rec.StartedAt, rec.StartedBy, rec.DoneAt
	out.Sync = s.syncView()
	out.Owner = ownerView(rec)
	if h := rec.Handover; h.State != "" {
		out.Handover = &HandoverView{State: h.State, Adopted: h.Adopted, JobID: h.JobID}
	}
	if !rec.UpdatedAt.IsZero() {
		out.UpdatedAt = &rec.UpdatedAt
	}
	if lv != nil {
		out.LiveAt = &lv.At
	}
	pv := s.pairView(rec, lv)
	for _, n := range rec.Nodes {
		na := rec.Addresses.Node(n.Node)
		ns := NodeStatus{Node: n.Node, Hostname: n.Hostname, Version: liveVersion(lv, n), Management: n.Address, Port: n.Port, Fingerprint: n.Fingerprint,
			Claimed: n.Claimed, ClaimedAt: n.ClaimedAt, TokenPrefix: n.TokenPrefix, Merged: n.Merged, Interfaces: n.Interfaces,
			Loopback: na.Loopback, Transit: na.Transit, Link: na.Link, Role: "unknown"}
		if ns.Interfaces == nil {
			ns.Interfaces = []string{}
		}
		for _, cn := range pv.Nodes {
			if cn.ID == n.Node {
				ns.NSName, ns.Role, ns.Answering, ns.Detail, ns.LastHeard = cn.NSName, cn.Role, cn.Answering, cn.Detail, cn.LastHeard
			}
		}
		out.Nodes = append(out.Nodes, ns)
	}
	if rec.Mode == "pair" {
		p := &PairStatus{Formed: rec.Pairing.Formed, Phase: rec.Pairing.Phase, Stage: rec.Pairing.Stage, Error: rec.Pairing.Error, Retries: rec.Pairing.Retries,
			Local: orEmpty(rec.Pairing.Local), Remote: orEmpty(rec.Pairing.Remote), Checks: rec.Pairing.Checks, Active: pv.Active, Degraded: pv.Degraded, Reason: pv.Reason}
		if p.Checks == nil {
			p.Checks = []HACheck{}
		}
		if pv.Health != nil {
			p.LastPulse = pv.Health.LastPulse
		}
		if lv != nil && lv.HA != nil && lv.HA.Pair != nil {
			p.Version = lv.HA.Pair.Version
		}
		out.Pair = p
	}
	if rec.Source.ID != "" {
		ss := &SourceStatus{ID: rec.Source.ID, State: rec.Source.State, AllowedSources: rec.Source.AllowedSources, Nodes: []SourceNode{}}
		if ss.AllowedSources == nil {
			ss.AllowedSources = []string{}
		}
		if lv != nil && lv.Source != nil {
			src := lv.Source
			ss.State, ss.Policy, ss.Revision, ss.AcceptedRevision, ss.Held, ss.HeldReason = src.State, src.Policy, src.Revision, src.AcceptedRevision, src.Held, src.HeldReason
			ss.Conflicts, ss.Zones, ss.Records, ss.HA, ss.LastError = src.Conflicts, src.Zones, src.Records, src.HA, src.LastError
			if src.Nodes != nil {
				ss.Nodes = src.Nodes
			}
		}
		out.Source = ss
	}
	return out, nil
}

func orEmpty(l []ProgressStep) []ProgressStep {
	if l == nil {
		return []ProgressStep{}
	}
	return l
}

// pairHeard is how recent a heartbeat must be for its path to count as up
// (the controller declares the peer lost after 3 s on both paths).
const pairHeard = 5 * time.Second

// ClusterPair is the EasyDNS entry of the cluster model.
func (s *Service) ClusterPair(ctx context.Context) cluster.Pair {
	rec, err := s.d.Store.Load(ctx)
	if err != nil {
		p := cluster.Absent(cluster.KindDNS, "EasyDNS")
		p.State, p.Reason = "unknown", err.Error()
		return p
	}
	return s.pairView(rec, s.liveView())
}

// pairView builds the cluster entry from the record and the live reading.
func (s *Service) pairView(rec *Record, lv *Live) cluster.Pair {
	if rec == nil || rec.State == StateReleased || len(rec.Nodes) == 0 {
		return cluster.Absent(cluster.KindDNS, "EasyDNS")
	}
	p := cluster.Pair{Kind: cluster.KindDNS, Product: "EasyDNS", Paired: rec.Mode == "pair" && rec.Pairing.Formed, Source: "owner"}
	p.Owner = clusterOwner(rec)
	if a := rec.node("a"); a != nil {
		p.Name = a.Hostname
	}
	ns1, ns2 := "", ""
	if rec.Mode == "pair" {
		ns1, ns2 = NSNames(rec.Addresses.Zone)
	}
	var peerHeard *time.Time
	var peer string
	if lv != nil {
		p.At = &lv.At
		if hs := lv.HA; hs != nil {
			seen := hs.Status.Peer.SeenLink
			if hs.Status.Peer.SeenMgmt.After(seen) {
				seen = hs.Status.Peer.SeenMgmt
			}
			if !seen.IsZero() {
				peerHeard = &seen
			}
			peer = hs.Status.Peer.Node
			// The ha0 link is up while heartbeats arrive on it: heard within
			// pairHeard of when the active node's controller wrote the status.
			at := hs.Status.Updated
			if at.IsZero() {
				at = lv.At
			}
			link := !hs.Status.Peer.SeenLink.IsZero() && at.Sub(hs.Status.Peer.SeenLink) < pairHeard
			p.Health = &cluster.Health{LinkUp: cluster.Bool(link), HeartbeatUp: cluster.Bool(!hs.Status.Peer.Lost), LastPulse: peerHeard}
			if pr := hs.Pair; pr != nil && pr.Degraded {
				p.Degraded, p.Reason = true, pr.ReasonCode
				if pr.Reason != "" {
					p.Reason = pr.Reason
				}
			}
		}
	}
	answering := 0
	for _, n := range rec.Nodes {
		na := rec.Addresses.Node(n.Node)
		cn := cluster.Node{ID: n.Node, Hostname: n.Hostname, Management: n.Address, Transit: hostOf(na.Transit), Loopback: na.Loopback, Link: na.Link,
			Version: liveVersion(lv, n), Role: "unknown"}
		if rec.Mode == "pair" {
			cn.NSName = ns1
			if n.Node == "b" {
				cn.NSName = ns2
			}
		}
		if lv != nil {
			if r := lv.Roles[n.Node]; r != nil {
				cn.Answering = cluster.Bool(true)
				answering++
				cn.Role = r.Role
				if !r.Paired {
					cn.Role = "single"
					if p.Active == "" {
						p.Active = n.Node
					}
				} else if r.Role == "active" {
					p.Active = n.Node
				}
				if r.Role == "" {
					cn.Role = "unknown"
				}
			} else {
				cn.Answering = cluster.Bool(false)
				cn.Detail = lv.RoleErr[n.Node]
			}
		}
		if peer == n.Node {
			cn.LastHeard = peerHeard
		}
		p.Nodes = append(p.Nodes, cn)
	}
	if rec.Mode == "pair" && !rec.Pairing.Formed {
		p.Active = ""
	}
	for _, f := range []struct{ a, purpose string }{{rec.Addresses.Auth, "dns-auth"}, {rec.Addresses.Recursive, "dns-recursive"}} {
		if f.a != "" {
			p.Floating = append(p.Floating, cluster.Address{Address: f.a, Purpose: f.purpose, Holder: p.Active})
		}
	}
	switch {
	case lv == nil:
		p.State, p.Reason = "unknown", "not read yet"
	case answering == 0:
		p.State, p.Reason = "down", "no EasyDNS node answers"
	case answering < len(rec.Nodes) || p.Degraded || p.Active == "":
		p.State = "degraded"
		if p.Reason == "" {
			p.Reason = "a node does not answer, or none is active"
		}
	default:
		p.State = "ok"
	}
	if rec.State != StateDone && p.State == "ok" {
		p.State, p.Reason = "degraded", "the adoption is "+rec.State
	}
	p.Normalize()
	return p
}
