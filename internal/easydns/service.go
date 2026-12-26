// Package easydns is the core's side of owning EasyDNS servers
// (easydns-ha-integration §4): the core claims each EasyDNS node with the
// owner code the operator pastes, then drives it over the EasyDNS API and
// owns it: node a's L3 network, the EasyDNS HA pair (a core pair owns an
// EasyDNS pair), the core as an EasyDNS source, the DNS plan, and the
// verification; and it releases them again.
//
// The orchestration is a resumable state machine stored in the core's
// replicated database (Record). Every step reads EasyDNS's live state first
// (GET /owner, /network, /ha/role, /ha/pairing, /sources, /dns/plan) and
// does only what is missing, so a retry, a restart or a core failover (the
// new active node takes the lease over) carries on where it stopped.
//
// Secrets: the owner tokens live in the core's secret store (encrypted,
// replicated) and are never logged. Owner codes, EasyDNS join codes and the
// core's pairing links are transient: they live in memory for one run only
// and are scrubbed from the job log.
package easydns

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/Easy5GCore/EasyCore-HA/ownerclaim"
	"github.com/Easy5GCore/EasyOpen5GS/internal/jobs"
)

// Error is a refusal with a stable code (the API's problem type is
// urn:easyopen5gs:problem:<Code>).
type Error struct {
	Status int
	Code   string
	Detail string
	Node   string
	// ManagerURL is set on managed_by_easymanager: where EasyManager is.
	ManagerURL string
}

func (e *Error) Error() string { return e.Detail }

func errf(status int, code, format string, a ...any) *Error {
	return &Error{Status: status, Code: code, Detail: fmt.Sprintf(format, a...)}
}

// CoreSelf is the claiming core as EasyDNS registers it.
type CoreSelf struct {
	InstanceID string
	Name       string
	Version    string
	// Paired: this core is an HA pair (two owner codes).
	Paired bool
	// Node is this core node (a, b; "" on a single core).
	Node string
	// Nodes are the core's nodes (URL and certificate pin), a first.
	Nodes []ownerclaim.OwnerNode
	// CallerAddresses are every address the core may call EasyDNS from
	// (both nodes' on a pair): they bind the owner token.
	CallerAddresses []string
}

// CoreFacts are what the core's own configuration gives the adoption.
type CoreFacts struct {
	// UEPools are the data networks' UE pools (CIDRs).
	UEPools []string
	// Addresses are the core's own addresses (both nodes' on a pair).
	Addresses []string
	// Zones are the core's DNS zones (the default ns zone is the first).
	Zones []string
	// UpstreamRID is the core's upstream OSPF router (its pair's, or the
	// DR it is adjacent to).
	UpstreamRID string
	// LinkHost is host:port EasyDNS reaches this core's API at.
	LinkHost string
}

// Core is what the adoption needs of the core.
type Core interface {
	Self(ctx context.Context) (CoreSelf, error)
	Facts(ctx context.Context) (CoreFacts, error)
}

// LookupName is a name the verification asks EasyDNS for.
type LookupName struct {
	Name, Type, Data string
}

// Link is the core's EasyDNS link (internal/link), as the adoption uses it.
type Link interface {
	// Mint makes a one-time EasyDNS pairing link for host (never stored).
	Mint(ctx context.Context, host, by string) (string, error)
	// Active reports whether the core has an active EasyDNS link.
	Active(ctx context.Context) (bool, error)
	// AllowedSources are the EasyDNS link token's allowed sources.
	AllowedSources(ctx context.Context) ([]string, error)
	SetAllowedSources(ctx context.Context, sources []string, by string) error
	// Unlink ends the core's EasyDNS link locally.
	Unlink(ctx context.Context, by string) error
	// Names are records of the core's DNS manifest to look up.
	Names(ctx context.Context) ([]LookupName, error)
}

// Secrets is the core's secret store.
type Secrets interface {
	Put(ctx context.Context, name, value, description string) (bool, error)
	Get(ctx context.Context, name string) (string, error)
	Delete(ctx context.Context, name string) error
}

// JobRunner starts background jobs (jobs.Runner).
type JobRunner interface {
	Start(ctx context.Context, spec jobs.Spec) (uint64, error)
}

// Deps are the service's collaborators.
type Deps struct {
	Store   Store
	Secrets Secrets
	Core    Core
	Link    Link
	Jobs    JobRunner
	// Dial makes the pinned HTTPS client of an EasyDNS node (nil: the
	// real pinned client).
	Dial  Dialer
	Log   *slog.Logger
	Audit func(ctx context.Context, action, actor string, details map[string]any, err error)
	Now   func() time.Time
	// Poll is how often long steps look again (default 3 s).
	Poll time.Duration
	// BusyWait is how long a call EasyDNS answers "a DNS deployment is
	// running" is retried (default 3 min), BusyStep the first back-off
	// (default 2 s; 2.5 times longer each time, at most 15 s).
	BusyWait, BusyStep time.Duration
	// Timeouts of the long waits (defaults in New).
	PrereqWait, PairWait, VerifyWait, DeployWait time.Duration
	// ClaimEvery and ClaimBurst are EasyDNS's claim rate limit (one per
	// 10 s after a burst of 6).
	ClaimEvery time.Duration
	ClaimBurst int
	// Plan is the core plan the handover changes (nil: no handover).
	Plan CorePlan
	// Resolve resolves a name at a name server from this core node (nil:
	// NetResolver); PeerResolve asks the other core node (nil: a single
	// core, or none can be asked).
	Resolve     Resolver
	PeerResolve func(ctx context.Context, req ResolveRequest) (*ResolveReport, error)
	// ResolveFrom resolves a name at a name server from a local address (a
	// UE pool's gateway; nil: no UE-source check).
	ResolveFrom SourceResolver
	// BGPWait is how long the adoption's bgp step waits for the sessions
	// and the routes (default 3 min).
	BGPWait time.Duration
	// SyncWait is how long EasyDNS may take to accept a new revision of
	// the DNS manifest (default SyncWait).
	SyncWait time.Duration
	// RouteWait is how long the handover waits for OSPF to withdraw the
	// core's DNS /32 (default 2 min).
	RouteWait time.Duration
}

// Service is the core's EasyDNS ownership.
type Service struct {
	d Deps

	mu      sync.Mutex // one run at a time
	running bool

	lmu      sync.Mutex
	limiters map[string]*rate.Limiter

	vmu  sync.Mutex
	live *Live

	// sync is the last check of a DNS manifest change (SyncCheck).
	sync syncState
}

// New returns the service.
func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.Poll == 0 {
		d.Poll = 3 * time.Second
	}
	if d.BusyWait == 0 {
		d.BusyWait = 3 * time.Minute
	}
	if d.BusyStep == 0 {
		d.BusyStep = 2 * time.Second
	}
	if d.PrereqWait == 0 {
		d.PrereqWait = 5 * time.Minute
	}
	if d.PairWait == 0 {
		d.PairWait = 15 * time.Minute
	}
	if d.VerifyWait == 0 {
		d.VerifyWait = 4 * time.Minute
	}
	if d.BGPWait == 0 {
		d.BGPWait = 3 * time.Minute
	}
	if d.SyncWait == 0 {
		d.SyncWait = SyncWait
	}
	if d.RouteWait == 0 {
		d.RouteWait = 2 * time.Minute
	}
	if d.DeployWait == 0 {
		d.DeployWait = 10 * time.Minute
	}
	if d.ClaimEvery == 0 {
		d.ClaimEvery = 10 * time.Second
	}
	if d.ClaimBurst == 0 {
		d.ClaimBurst = 6
	}
	svc := &Service{d: d, limiters: map[string]*rate.Limiter{}}
	if d.Dial == nil {
		f := svc.recordPin
		pinSink.Store(&f)
	}
	return svc
}

func (s *Service) now() time.Time { return s.d.Now().UTC() }

func (s *Service) audit(ctx context.Context, action, actor string, details map[string]any, err error) {
	if s.d.Audit != nil {
		s.d.Audit(context.WithoutCancel(ctx), action, actor, details, err)
	}
}

// limiter is EasyDNS's claim rate limit for one node address.
func (s *Service) limiter(addr string) *rate.Limiter {
	s.lmu.Lock()
	defer s.lmu.Unlock()
	l := s.limiters[addr]
	if l == nil {
		l = rate.NewLimiter(rate.Every(s.d.ClaimEvery), s.d.ClaimBurst)
		s.limiters[addr] = l
	}
	return l
}

// ------------------------------------------------------------- inspect

// Codes are the owner codes the operator pasted (transient).
type Codes struct {
	A string `json:"a,omitempty" required:"false" doc:"EasyDNS A's owner code (edns-owner1:...); white space is ignored"`
	B string `json:"b,omitempty" required:"false" doc:"EasyDNS B's owner code: on a core pair only"`
}

func (c Codes) of(node string) string {
	if node == "b" {
		return c.B
	}
	return c.A
}

// CodeInfo is what a code names (parsed only: nothing is contacted).
type CodeInfo struct {
	Node        string `json:"node" enum:"a,b"`
	Given       bool   `json:"given" doc:"A code was pasted for this node"`
	Valid       bool   `json:"valid"`
	Error       string `json:"error,omitempty" required:"false" doc:"Why the paste is not a code: paste all of it again"`
	Address     string `json:"address,omitempty" required:"false" doc:"The EasyDNS node's management address"`
	Port        int    `json:"port,omitempty" required:"false" doc:"Its web/API port"`
	Fingerprint string `json:"fingerprint,omitempty" required:"false" doc:"SHA-256 of its HTTPS certificate: compare it with the EasyDNS page (System, Certificate)"`
}

// Inspect parses the codes (no network).
func Inspect(c Codes) []CodeInfo {
	var out []CodeInfo
	for _, n := range []string{"a", "b"} {
		ci := CodeInfo{Node: n}
		s := strings.TrimSpace(c.of(n))
		if s != "" {
			ci.Given = true
			code, err := ownerclaim.EasyDNS.ParseCode(s)
			if err != nil {
				ci.Error = err.Error()
			} else {
				ci.Valid, ci.Address, ci.Port, ci.Fingerprint = true, code.Address.Addr().String(), int(code.Address.Port()), code.Fingerprint
			}
		}
		out = append(out, ci)
	}
	return out
}

// Prefill is what the core proposes before anything is claimed.
type Prefill struct {
	CorePaired  bool     `json:"core_paired" doc:"This core is an HA pair: paste codes for EasyDNS A and B (the core forms the EasyDNS pair)"`
	UpstreamRID string   `json:"upstream_rid" doc:"The upstream OSPF router the core uses (its pair's upstream router, or the DR it is adjacent to)"`
	Zone        string   `json:"zone" doc:"The zone proposed for the pair's name servers (the core's first zone)"`
	Zones       []string `json:"zones" doc:"The core's zones"`
}

// Prefill proposes what the core knows.
func (s *Service) Prefill(ctx context.Context) Prefill {
	out := Prefill{Zones: []string{}}
	// Self may fail on the peer's certificate and still say the core is a pair.
	self, _ := s.d.Core.Self(ctx)
	out.CorePaired = self.Paired
	if f, err := s.d.Core.Facts(ctx); err == nil {
		out.UpstreamRID = f.UpstreamRID
		out.Zones = append(out.Zones, f.Zones...)
		out.Zone = PreferredZone(f.Zones)
	}
	return out
}

// ------------------------------------------------------------- start

// StartRequest starts an adoption.
type StartRequest struct {
	Codes Codes `json:"codes" doc:"The owner codes: a only on a single core, a and b on a core pair. Never stored or logged"`
	// Addresses may be partial: what is missing is read from the EasyDNS
	// nodes after the claim, and the run then waits for the operator to
	// confirm them (unless every field is given here).
	Addresses *Addresses `json:"addresses,omitempty" required:"false" doc:"The L3 addresses, all or some; absent or partial: the run claims the nodes, reads what their networks already give, and waits for you to confirm the addresses (POST /easydns/retry with addresses)"`
}

// StartResult answers a start, a retry or a release.
type StartResult struct {
	JobID uint64 `json:"job_id" doc:"The core job (GET /jobs/{id})"`
	State string `json:"state"`
}

func (s *Service) tryLock() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return false
	}
	s.running = true
	return true
}

func (s *Service) unlock() {
	s.mu.Lock()
	s.running = false
	s.mu.Unlock()
}

// Running reports whether a run is in progress on this node.
func (s *Service) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// Start claims the nodes and runs the adoption in the background.
func (s *Service) Start(ctx context.Context, in StartRequest, actor string) (*StartResult, error) {
	self, err := s.d.Core.Self(ctx)
	if err != nil {
		return nil, err
	}
	cur, err := s.d.Store.Load(ctx)
	if err != nil {
		return nil, err
	}
	if err := delegated(cur, "adopt EasyDNS servers"); err != nil {
		return nil, err
	}
	if cur != nil && cur.State != StateReleased {
		return nil, errf(409, "easydns.exists", "this core already has EasyDNS servers (%s): retry or release them first", cur.State)
	}
	infos := Inspect(in.Codes)
	nodes := []string{"a"}
	if self.Paired {
		nodes = append(nodes, "b")
	}
	rec := &Record{ID: newID(), Mode: "standalone", State: StateRunning, StartedAt: s.now(), StartedBy: actor}
	if self.Paired {
		rec.Mode = "pair"
	}
	for _, ci := range infos {
		need := slices.Contains(nodes, ci.Node)
		switch {
		case need && !ci.Given:
			return nil, &Error{Status: 422, Code: "easydns.code_needed", Node: ci.Node,
				Detail: fmt.Sprintf("paste the owner code of EasyDNS %s", strings.ToUpper(ci.Node))}
		case !need && ci.Given:
			return nil, &Error{Status: 422, Code: "easydns.invalid", Node: ci.Node,
				Detail: "this core is a single node: it owns one EasyDNS server (paste one code)"}
		case need && !ci.Valid:
			return nil, &Error{Status: 422, Code: "easydns.code_invalid", Node: ci.Node,
				Detail: fmt.Sprintf("EasyDNS %s: %s", strings.ToUpper(ci.Node), ci.Error)}
		case need:
			rec.Nodes = append(rec.Nodes, NodeRec{Node: ci.Node, Address: ci.Address, Port: ci.Port, Fingerprint: ci.Fingerprint})
		}
	}
	if len(rec.Nodes) == 2 && rec.Nodes[0].Fingerprint == rec.Nodes[1].Fingerprint {
		return nil, errf(422, "easydns.invalid", "both codes name the same EasyDNS node (same certificate): make the second code on the other node")
	}
	if in.Addresses != nil {
		rec.Addresses = *in.Addresses
	}
	for _, n := range rec.Nodes {
		na := rec.Addresses.Node(n.Node)
		na.Management = n.Address
		rec.Addresses.set(na)
	}
	slices.SortFunc(rec.Addresses.Nodes, func(x, y NodeAddress) int { return strings.Compare(x.Node, y.Node) })
	rec.Addresses.Nodes = slices.DeleteFunc(rec.Addresses.Nodes, func(n NodeAddress) bool { return !slices.Contains(nodes, n.Node) })
	if len(missing(rec)) == 0 {
		if err := validate(rec); err != nil {
			return nil, err
		}
		rec.Confirmed = true
	}
	rec.Steps = planSteps(rec)
	if !s.tryLock() {
		return nil, errf(409, "easydns.busy", "an EasyDNS run is in progress")
	}
	details := map[string]any{"mode": rec.Mode, "nodes": nodeAddrs(rec)} // before the job owns rec
	id, err := s.startJob(ctx, rec, in.Codes, actor, "Adopt the EasyDNS servers", "started by "+actor)
	if err != nil {
		s.unlock()
		return nil, err
	}
	s.audit(ctx, "easydns.adopt", actor, details, nil)
	return &StartResult{JobID: id, State: StateRunning}, nil
}

// RetryRequest goes on with a failed or waiting adoption.
type RetryRequest struct {
	Codes     *Codes     `json:"codes,omitempty" required:"false" doc:"New owner codes, for a node that must be claimed again (code_needed)"`
	Addresses *Addresses `json:"addresses,omitempty" required:"false" doc:"The confirmed addresses (all of them): needed while the run waits for them"`
}

// TODO(easydns §4.7): a standalone core that becomes a pair later. The
// owner record EasyDNS keeps (instance, both core nodes' API URLs and pins,
// caller addresses) was registered with one core node: after the core
// pair forms, PUT /owner (EasyDNS owner.Update, UpdateRecord) with
// CoreSelf of the pair, re-check the source's nodes and pins, and, when
// EasyDNS is a single node, offer a second owner code to form its pair
// (steps network, pair, token on the existing record). Until then, after
// a core failover the second node runs the record (it is replicated) but
// its address is not among the owner's caller addresses and its pin is
// not in the owner record: release and adopt again with new codes.

// Retry goes on from where the adoption stopped.
func (s *Service) Retry(ctx context.Context, in RetryRequest, actor string) (*StartResult, error) {
	rec, err := s.d.Store.Load(ctx)
	if err != nil {
		return nil, err
	}
	if rec == nil || rec.State == StateReleased {
		return nil, errf(404, "easydns.not_adopted", "this core owns no EasyDNS server")
	}
	if err := delegated(rec, "run the EasyDNS setup again"); err != nil {
		return nil, err
	}
	if rec.State == StateReleasing {
		return nil, errf(409, "easydns.busy", "the EasyDNS servers are being released: retry the release")
	}
	if !s.tryLock() {
		return nil, errf(409, "easydns.busy", "an EasyDNS run is in progress")
	}
	codes := Codes{}
	if in.Codes != nil {
		codes = *in.Codes
		for _, ci := range Inspect(codes) {
			if ci.Given && !ci.Valid {
				s.unlock()
				return nil, &Error{Status: 422, Code: "easydns.code_invalid", Node: ci.Node, Detail: fmt.Sprintf("EasyDNS %s: %s", strings.ToUpper(ci.Node), ci.Error)}
			}
		}
	}
	if in.Addresses != nil {
		a := *in.Addresses
		for _, n := range rec.Nodes {
			na := a.Node(n.Node)
			na.Management = n.Address
			a.set(na)
		}
		a.Nodes = slices.DeleteFunc(a.Nodes, func(x NodeAddress) bool { return rec.node(x.Node) == nil })
		slices.SortFunc(a.Nodes, func(x, y NodeAddress) int { return strings.Compare(x.Node, y.Node) })
		next := *rec
		next.Addresses = a
		if m := missing(&next); len(m) > 0 {
			s.unlock()
			return nil, errf(422, "easydns.invalid", "the addresses are incomplete: %s", strings.Join(m, ", "))
		}
		if err := validate(&next); err != nil {
			s.unlock()
			return nil, err
		}
		rec.Addresses, rec.Confirmed = a, true
	}
	rec.State, rec.LastError = StateRunning, nil
	id, err := s.startJob(ctx, rec, codes, actor, "Adopt the EasyDNS servers (retry)", "retried by "+actor)
	if err != nil {
		s.unlock()
		return nil, err
	}
	s.audit(ctx, "easydns.retry", actor, map[string]any{"addresses": in.Addresses != nil, "codes": in.Codes != nil}, nil)
	return &StartResult{JobID: id, State: StateRunning}, nil
}

// startJob saves the record and runs it (the caller holds the run lock).
func (s *Service) startJob(ctx context.Context, rec *Record, codes Codes, actor, title, trigger string) (uint64, error) {
	self, err := s.d.Core.Self(ctx)
	if err != nil {
		return 0, err
	}
	r := &run{s: s, rec: rec, codes: codes, self: self, actor: actor}
	r.lease()
	if err := s.d.Store.Save(ctx, rec); err != nil {
		return 0, err
	}
	release := rec.State == StateReleasing
	id, err := s.d.Jobs.Start(context.WithoutCancel(ctx), jobs.Spec{Kind: "easydns", Title: title, Trigger: trigger,
		Steps: []jobs.Step{{Name: title, Do: func(sc *jobs.StepContext) error {
			defer s.unlock()
			r.sc = sc
			rec.JobID = sc.JobID
			for _, c := range []string{codes.A, codes.B} {
				if c != "" {
					sc.Log.Secret("owner code", c)
				}
			}
			if release {
				return r.release()
			}
			return r.drive()
		}}}})
	if err != nil {
		return 0, err
	}
	return id, nil
}

// ------------------------------------------------------------- resume

// leaseTTL is how long a node's lease on a running record lasts without
// being renewed (every save renews it).
const leaseTTL = 2 * time.Minute

// Run resumes a running record whose runner is gone (this process
// restarted, or the core pair failed over and this node is the new active
// one) and keeps the live view fresh. Only the active core node runs the
// API process that calls it.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		s.resume(ctx)
		s.refreshLive(ctx)
		s.SyncPins(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Service) resume(ctx context.Context) {
	rec, err := s.d.Store.Load(ctx)
	if err != nil || rec == nil || (rec.State != StateRunning && rec.State != StateReleasing) {
		return
	}
	self, err := s.d.Core.Self(ctx)
	if err != nil {
		return
	}
	if rec.Runner.Node != self.Node && rec.Runner.Until != nil && s.now().Before(*rec.Runner.Until) {
		return // the other core node still holds the lease
	}
	if !s.tryLock() {
		return
	}
	title := "Adopt the EasyDNS servers (resumed)"
	if rec.State == StateReleasing {
		title = "Release the EasyDNS servers (resumed)"
	}
	s.d.Log.Info("easydns: resuming", "state", rec.State, "from_node", rec.Runner.Node)
	if _, err := s.startJob(ctx, rec, Codes{}, "system", title, "resumed after a restart or a core failover"); err != nil {
		s.unlock()
		s.d.Log.Warn("easydns: resume failed", "err", err)
	}
}

// ------------------------------------------------------------- operations

// Switchover asks the EasyDNS pair to switch over.
func (s *Service) Switchover(ctx context.Context, actor string) (*HASwitchoverResult, error) {
	rec, err := s.d.Store.Load(ctx)
	if err != nil {
		return nil, err
	}
	if rec == nil || rec.State == StateReleased {
		return nil, errf(404, "easydns.not_adopted", "this core owns no EasyDNS server")
	}
	// A delegate switches too (EasyDNS's delegate scope holds the switchover only).
	if rec.Mode != "pair" || !rec.Pairing.Formed {
		return nil, errf(409, "easydns.not_paired", "the EasyDNS servers are not a pair")
	}
	p, err := s.pairClient(ctx, rec)
	if err != nil {
		return nil, err
	}
	p.FindActive(ctx)
	var res HASwitchoverResult
	err = p.Do(ctx, Call{Method: http.MethodPost, Path: "/ha/switchover", Out: &res})
	s.audit(ctx, "easydns.switchover", actor, map[string]any{"from": p.Current(), "accepted": res.Accepted, "reason": res.Reason}, err)
	if err != nil {
		return nil, peerErr(err)
	}
	return &res, nil
}

// ReleaseRequest releases the EasyDNS servers.
type ReleaseRequest struct {
	KeepSource bool `json:"keep_source,omitempty" required:"false" doc:"Keep this core as an EasyDNS source (EasyDNS keeps serving the core's names, unowned); default: unpair it first"`
}

// Release unpairs the core as a source and gives up ownership: EasyDNS
// keeps every setting (network, HA pair, zones) and runs on its own.
func (s *Service) Release(ctx context.Context, in ReleaseRequest, actor string) (*StartResult, error) {
	rec, err := s.d.Store.Load(ctx)
	if err != nil {
		return nil, err
	}
	if rec == nil || rec.State == StateReleased {
		return nil, errf(404, "easydns.not_adopted", "this core owns no EasyDNS server")
	}
	if err := delegated(rec, "release the EasyDNS servers"); err != nil {
		return nil, err
	}
	// The core's names depend on EasyDNS after the handover: take the DNS
	// back to BIND first.
	if hs := rec.Handover.State; hs == HStateDone || hs == HStateRunning || hs == HStateReverting || hs == HStateFailed {
		return nil, errf(409, "easydns.handover_active", "the EasyDNS servers answer the core's names (handover %s): take the DNS back on the DNS page first", hs)
	}
	if !s.tryLock() {
		return nil, errf(409, "easydns.busy", "an EasyDNS run is in progress: wait for it to stop")
	}
	rec.State, rec.LastError = StateReleasing, nil
	if in.KeepSource {
		rec.Source.State = "kept"
	}
	upsertStep(rec, StepRelease)
	id, err := s.startJob(ctx, rec, Codes{}, actor, "Release the EasyDNS servers", "released by "+actor)
	if err != nil {
		s.unlock()
		return nil, err
	}
	s.audit(ctx, "easydns.release", actor, map[string]any{"keep_source": in.KeepSource}, nil)
	return &StartResult{JobID: id, State: StateReleasing}, nil
}

// pairClient is the client of the EasyDNS pair (or single node) with the
// pair's token (node a's).
func (s *Service) pairClient(ctx context.Context, rec *Record) (*Pair, error) {
	a := rec.node("a")
	if a == nil || a.Secret == "" {
		return nil, errf(409, "easydns.not_claimed", "EasyDNS A is not claimed")
	}
	tok, err := s.d.Secrets.Get(ctx, a.Secret)
	if err != nil {
		return nil, errf(409, "easydns.not_claimed", "EasyDNS A's owner token is not in the secret store: claim it again")
	}
	var eps []Endpoint
	for _, n := range rec.Nodes {
		eps = append(eps, n.Endpoint())
	}
	if rec.Mode != "pair" || !rec.Pairing.Formed {
		eps = eps[:1]
	}
	return NewPair(s.d.Dial, eps, tok)
}

// peerErr turns an EasyDNS answer into an API error.
func peerErr(err error) error {
	var p *Problem
	if errors.As(err, &p) {
		if p.Code == ManagedCode {
			return &Error{Status: http.StatusConflict, Code: ManagedCode, Detail: p.Detail, ManagerURL: p.ManagerURL}
		}
		return &Error{Status: http.StatusBadGateway, Code: "easydns.peer_error", Detail: p.Error()}
	}
	if IsTransport(err) {
		return &Error{Status: http.StatusBadGateway, Code: "easydns.unreachable", Detail: err.Error()}
	}
	return err
}

func nodeAddrs(rec *Record) []string {
	var out []string
	for _, n := range rec.Nodes {
		out = append(out, n.Node+"="+n.Address)
	}
	return out
}

func (r *Record) node(id string) *NodeRec {
	for i := range r.Nodes {
		if r.Nodes[i].Node == id {
			return &r.Nodes[i]
		}
	}
	return nil
}
