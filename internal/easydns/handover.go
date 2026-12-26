package easydns

// The handover: the core's DNS from its own BIND to the EasyDNS servers it
// owns. One confirmation runs it as a job, in order:
//
//   - checks: EasyDNS is verified (the source, its DNS, the pair, lookups);
//   - resolve: this core node gets the core's names from ns1 and from ns2;
//   - peer: so does the other core node (a core pair; signed);
//   - core: the core plan in force is deployed in DNS mode easydns. The
//     resolver drop-in moves to ns1/ns2 (the phones keep their DNS address:
//     L3, the core's /32, which EasyDNS takes over; L2, EasyDNS's floating
//     recursive address), the deployment
//     checks the names resolve through them; BIND on both core nodes
//     becomes a forward-only cache of ns1/ns2 for its own host
//     (127.0.0.1, no zones: EasyDNS is the only authoritative server), and
//     the core's DNS /32 leaves the host;
//   - withdrawn: no router announces the /32 any more (EasyDNS's OSPF
//     routes);
//   - adopt: EasyDNS takes the /32 over: its own dummy announced into OSPF
//     (network apply and confirm), a floating listener in its DNS plan
//     (deploy), and on a pair the standby brought up to date;
//   - verify: lookups at ns1, ns2 and the adopted address, and EasyDNS's
//     checks again.
//
// Any failure rolls back in reverse: EasyDNS drops the /32 (unadopt), the
// core plan goes back to DNS mode local (restore: BIND back, the /32 back
// on the host), and BIND must answer (bind). Take DNS Back runs the same
// rollback on request. EasyDNS keeps serving the zones meanwhile (harmless).
// The withdrawn and adopt steps are skipped when the core has no DNS /32 of
// its own (L2: BIND answers on an interface address that stays).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/jobs"
)

// The handover's steps.
const (
	HStepChecks    = "checks"
	HStepResolve   = "resolve"
	HStepPeer      = "peer"
	HStepCore      = "core"
	HStepWithdrawn = "withdrawn"
	HStepAdopt     = "adopt"
	HStepVerify    = "verify"
	// The rollback's.
	HStepUnadopt = "unadopt"
	HStepRestore = "restore"
	HStepBIND    = "bind"
)

// The handover's states.
const (
	HStateRunning    = "running"
	HStateDone       = "done"        // the EasyDNS servers answer the core's names
	HStateRolledBack = "rolled_back" // a step failed and the rollback worked: BIND answers
	HStateFailed     = "failed"      // the rollback failed too: see the steps
	HStateReverting  = "reverting"
	HStateReverted   = "reverted" // taken back on request: BIND answers
)

// AdoptInterface is the dummy EasyDNS holds the core's DNS /32 on.
const AdoptInterface = "dummy-dns-core"

// bindServer is where the core's BIND answers this host.
const bindServer = "127.0.0.1"

// CorePlan is the core plan, as the handover reads and changes it.
type CorePlan interface {
	// DNS reads the plan in force's DNS, and what servers would change.
	DNS(ctx context.Context, servers []string, recursive string) (PlanDNS, error)
	// SetDNS deploys the plan in force in DNS mode easydns with servers
	// (local, BIND back, when servers is empty) and returns the job.
	SetDNS(ctx context.Context, servers []string, recursive, actor string) (uint64, error)
	// Wait waits for a deployment job and returns its error.
	Wait(ctx context.Context, job uint64) error
	// BGP reads the core's side of the BGP peering with EasyDNS.
	BGP(ctx context.Context) (CoreBGP, error)
	// SetBGP deploys the plan in force with the EasyDNS nodes as its BGP
	// neighbors (dns.bgp) and returns the job.
	SetBGP(ctx context.Context, peers []BGPPeer, actor string) (uint64, error)
}

// PlanDNS is the core plan's DNS, now and with the EasyDNS servers.
type PlanDNS struct {
	Deployed bool     `json:"deployed" doc:"The core plan has been deployed"`
	Mode     string   `json:"mode" enum:"local,easydns" doc:"The plan in force's DNS mode"`
	Servers  []string `json:"servers" doc:"The EasyDNS servers of the plan in force (easydns mode)"`
	// Address is the core's DNS /32 (L3), "" without one.
	Address string `json:"address" doc:"The core's DNS /32 (network.l3.dns_address) that EasyDNS takes over; empty in L2 (BIND answers on an interface address that stays)"`
	// Recursive is EasyDNS's floating recursive address the phones get on an L2 core.
	Recursive string `json:"recursive" doc:"On an L2 core (no DNS /32 to move): EasyDNS's floating recursive address, which takes the place of the core's DNS address in the data networks' DNS servers, so the phones use a floating address; empty on L3 (the phones keep the core's DNS /32) and in local mode before the handover"`
	// BIND is where BIND answers phones and EasyIMS now.
	BIND     string    `json:"bind" doc:"Where the core's BIND answers phones and EasyIMS now"`
	Resolver Change    `json:"resolver" doc:"The core resolver's DNS servers for the core's zones (the drop-in)"`
	UE       []UEDNS   `json:"ue" doc:"Each data network's DNS servers, now and after"`
	SMF      SMFChange `json:"smf" doc:"The SMF's one DNS list (all data networks combined): it hands UEs the first two IPv4 servers"`
	// Busy says why the core cannot deploy now ("" when it can).
	Busy string `json:"busy,omitempty" required:"false" doc:"Why the core cannot deploy now: a deployment runs, or a network change waits"`
	// UESources are the pools whose phones will ask ns1 and ns2, with the
	// gateway addresses the UE-source check sends from.
	UESources []UESource `json:"ue_sources" doc:"The UE pools whose phones will ask ns1 and ns2, each with its gateway address (the UE-source check sends from it)"`
	// Names are the core's names to resolve at ns1 and ns2.
	Names   []LookupName `json:"-"`
	Version uint64       `json:"version,omitempty" required:"false" doc:"The core plan version in force"`
}

// Change is a list now and after.
type Change struct {
	Now   []string `json:"now"`
	After []string `json:"after"`
}

// UEDNS is a data network's DNS servers now and after.
type UEDNS struct {
	DNN   string   `json:"dnn"`
	Now   []string `json:"now"`
	After []string `json:"after"`
}

// SMFChange is the SMF's DNS list now and after, with what its two slots drop.
type SMFChange struct {
	Now     []string `json:"now"`
	After   []string `json:"after"`
	Dropped []string `json:"dropped" doc:"IPv4 servers past the SMF's two slots after the handover: Open5GS ignores them"`
}

// ResolveRequest asks a core node to resolve names at name servers.
type ResolveRequest struct {
	Kind    string       `json:"kind"`
	At      time.Time    `json:"at"`
	Servers []string     `json:"servers"`
	Names   []LookupName `json:"names"`
}

// ResolveRequestKind tells the signed request from other signed values.
const ResolveRequestKind = "easydns.resolve-request"

// ResolveResult is one name at one server.
type ResolveResult struct {
	Server string   `json:"server"`
	Name   string   `json:"name"`
	Want   string   `json:"want"`
	Got    []string `json:"got"`
	OK     bool     `json:"ok"`
	Error  string   `json:"error,omitempty"`
}

// ResolveReport is a core node's answers.
type ResolveReport struct {
	Node    string          `json:"node"`
	At      time.Time       `json:"at"`
	Results []ResolveResult `json:"results"`
}

// Resolver resolves name's IPv4 addresses at server (host:53, "" the host
// resolver).
type Resolver func(ctx context.Context, server, name string) ([]string, error)

// NetResolver is the real Resolver: UDP 53 at server, 2 s.
func NetResolver(ctx context.Context, server, name string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	r := net.DefaultResolver
	if server != "" {
		r = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "udp", net.JoinHostPort(server, "53"))
		}}
	}
	ips, err := r.LookupIP(ctx, "ip4", strings.TrimSuffix(name, "."))
	var out []string
	for _, ip := range ips {
		out = append(out, ip.String())
	}
	return out, err
}

// ResolveAll asks every server for every name (at most 16 names).
func ResolveAll(ctx context.Context, resolve Resolver, servers []string, names []LookupName) []ResolveResult {
	if len(names) > 16 {
		names = names[:16]
	}
	out := []ResolveResult{}
	for _, srv := range servers {
		down := ""
		for _, n := range names {
			r := ResolveResult{Server: srv, Name: n.Name, Want: n.Data, Got: []string{}}
			if down != "" {
				// A server that does not answer is not asked again.
				r.Error = "not asked: " + down
				out = append(out, r)
				continue
			}
			got, err := resolve(ctx, srv, n.Name)
			if got != nil {
				r.Got = got
			}
			switch {
			case err != nil:
				r.Error = err.Error()
				if unreachable(err) {
					down = srv + " does not answer"
				}
			case slices.Contains(got, n.Data):
				r.OK = true
			default:
				r.Error = fmt.Sprintf("answers %s, not %s", orNone(got), n.Data)
			}
			out = append(out, r)
		}
	}
	return out
}

// unreachable: the server did not answer at all (not an NXDOMAIN).
func unreachable(err error) bool {
	var de *net.DNSError
	if errors.As(err, &de) {
		return de.IsTimeout || (!de.IsNotFound && !de.IsTemporary)
	}
	return !errors.Is(err, context.Canceled)
}

func orNone(l []string) string {
	if len(l) == 0 {
		return "nothing"
	}
	return strings.Join(l, ", ")
}

// resolveChecks sums results up as one check per server.
func resolveChecks(prefix string, servers []NameServer, res []ResolveResult) []Check {
	var out []Check
	for _, ns := range servers {
		c := Check{Name: prefix + " " + ns.Name}
		n, bad := 0, []string{}
		for _, r := range res {
			if r.Server != ns.Address {
				continue
			}
			n++
			if !r.OK {
				bad = append(bad, r.Name+": "+r.Error)
			}
		}
		switch {
		case n == 0:
			c.Detail = "no answer for " + ns.Address
		case len(bad) > 0:
			c.Detail = fmt.Sprintf("%d of %d names wrong at %s: %s", len(bad), n, ns.Address, strings.Join(bad, "; "))
		default:
			c.OK, c.Detail = true, fmt.Sprintf("%d names answered at %s", n, ns.Address)
		}
		out = append(out, c)
	}
	return out
}

// NameServer is ns1 or ns2.
type NameServer struct {
	Name    string `json:"name" doc:"ns1 or ns2 (the name server of a standalone EasyDNS is ns1)"`
	Node    string `json:"node" enum:"a,b"`
	Address string `json:"address" doc:"The node's loopback"`
}

// nameServers are the EasyDNS name servers the core moves to: ns1 (node
// a's loopback), and ns2 (node b's) on a pair.
func nameServers(rec *Record) []NameServer {
	out := []NameServer{}
	if a := rec.Addresses.Node("a").Loopback; a != "" {
		out = append(out, NameServer{Name: "ns1", Node: "a", Address: a})
	}
	if rec.Mode == "pair" {
		if b := rec.Addresses.Node("b").Loopback; b != "" {
			out = append(out, NameServer{Name: "ns2", Node: "b", Address: b})
		}
	}
	return out
}

func serverAddrs(l []NameServer) []string {
	out := make([]string, 0, len(l))
	for _, n := range l {
		out = append(out, n.Address)
	}
	return out
}

// HandoverPreview is GET /easydns/handover.
type HandoverPreview struct {
	Mode     string       `json:"mode" enum:"local,easydns" doc:"The core plan's DNS mode now"`
	Ready    bool         `json:"ready" doc:"Hand Over can run: nothing blocks and every check passes"`
	Blockers []string     `json:"blockers" doc:"What stops the handover now"`
	Servers  []NameServer `json:"servers" doc:"The EasyDNS name servers the core moves to"`
	Plan     PlanDNS      `json:"plan" doc:"What changes on the core"`
	// Named are the core nodes whose BIND becomes a forward-only cache.
	Named   []string `json:"named" doc:"The core nodes whose BIND becomes a forward-only cache of ns1/ns2 for its own host (127.0.0.1, no zones)"`
	Adopt   bool     `json:"adopt" doc:"EasyDNS takes over the core's DNS /32 (L3) as a floating address, so the phones keep their DNS address"`
	Checks  []Check  `json:"checks" doc:"EasyDNS's checks and the lookups from the core nodes, now"`
	Steps   []string `json:"steps" doc:"The steps Hand Over runs, in order"`
	CanBack bool     `json:"can_back" doc:"Take DNS Back can run (easydns mode, nothing running)"`
	// Record is the last handover.
	Record HandoverRec `json:"record"`
}

// Handover reads what the handover would change and runs its checks now
// (EasyDNS's, and the lookups from both core nodes).
func (s *Service) HandoverPreview(ctx context.Context) (*HandoverPreview, error) {
	rec, err := s.adopted(ctx)
	if err != nil {
		return nil, err
	}
	if s.d.Plan == nil {
		return nil, errf(503, "easydns.unavailable", "the core plan is not available to the handover")
	}
	servers := nameServers(rec)
	pd, err := s.d.Plan.DNS(ctx, serverAddrs(servers), rec.Addresses.Recursive)
	if err != nil {
		return nil, err
	}
	pv := &HandoverPreview{Mode: pd.Mode, Blockers: []string{}, Servers: servers, Plan: pd, Checks: []Check{}, Record: rec.Handover}
	self, _ := s.d.Core.Self(ctx)
	pv.Named = []string{"this core node"}
	if self.Paired {
		pv.Named = append(pv.Named, "the other core node")
	}
	pv.Adopt = pd.Address != ""
	pv.Steps = handoverSteps(self.Paired, pv.Adopt)
	running := s.Running()
	pv.CanBack = pd.Mode == "easydns" && !running && pd.Busy == ""
	block := func(format string, a ...any) { pv.Blockers = append(pv.Blockers, fmt.Sprintf(format, a...)) }
	switch {
	case pd.Mode == "easydns":
		block("The EasyDNS servers already answer the core's names")
	case rec.State != StateDone:
		block("The EasyDNS setup is %s: it must be done (verified) first", rec.State)
	}
	if !pd.Deployed {
		block("The core plan is not deployed yet")
	}
	if pd.Busy != "" {
		block("%s", pd.Busy)
	}
	if running {
		block("An EasyDNS run is in progress")
	}
	if len(servers) == 0 || (rec.Mode == "pair" && len(servers) < 2) {
		block("The EasyDNS name servers' addresses are missing")
	}
	if pd.Address == "" && pd.Mode != "easydns" && rec.Addresses.Recursive == "" {
		block("EasyDNS has no floating recursive address: on an L2 core the phones' DNS moves to it, so the handover cannot run")
	}
	if len(pd.Names) == 0 {
		block("The core has no names to check yet")
	}
	if pd.Mode != "easydns" && rec.State == StateDone && !running && len(servers) > 0 && len(pd.Names) > 0 {
		r := &run{s: s, rec: rec, actor: "", sc: nil}
		pv.Checks = append(pv.Checks, r.checksCtx(ctx)...)
		pv.Checks = append(pv.Checks, s.bgpChecksNow(ctx, rec)...)
		pv.Checks = append(pv.Checks, resolveChecks("this core node at", servers, ResolveAll(ctx, s.resolver(), serverAddrs(servers), pd.Names))...)
		pv.Checks = append(pv.Checks, s.ueSourceChecks(ctx, servers, pd.Names, pd.UESources)...)
		if self.Paired {
			pv.Checks = append(pv.Checks, s.peerChecks(ctx, servers, pd.Names)...)
		}
	}
	pv.Ready = len(pv.Blockers) == 0 && len(pv.Checks) > 0 && !slices.ContainsFunc(pv.Checks, func(c Check) bool { return !c.OK })
	return pv, nil
}

func handoverSteps(paired, adopt bool) []string {
	out := []string{HStepChecks, HStepResolve}
	if paired {
		out = append(out, HStepPeer)
	}
	out = append(out, HStepCore)
	if adopt {
		out = append(out, HStepWithdrawn, HStepAdopt)
	}
	return append(out, HStepVerify)
}

func (s *Service) resolver() Resolver {
	if s.d.Resolve != nil {
		return s.d.Resolve
	}
	return NetResolver
}

// peerChecks asks the other core node to resolve the names.
func (s *Service) peerChecks(ctx context.Context, servers []NameServer, names []LookupName) []Check {
	if s.d.PeerResolve == nil {
		return []Check{{Name: "the other core node", Detail: "this core cannot ask the other core node"}}
	}
	rep, err := s.d.PeerResolve(ctx, ResolveRequest{Kind: ResolveRequestKind, At: s.now(), Servers: serverAddrs(servers), Names: names})
	if err != nil {
		return []Check{{Name: "the other core node", Detail: err.Error()}}
	}
	return resolveChecks("the other core node at", servers, rep.Results)
}

// Handover starts the handover job (POST /easydns/handover/apply).
func (s *Service) Handover(ctx context.Context, actor string) (*StartResult, error) {
	if rec, err := s.d.Store.Load(ctx); err == nil {
		if err := delegated(rec, "hand the core's DNS over (it changes the servers' network)"); err != nil {
			return nil, err
		}
	}
	pv, err := s.HandoverPreview(ctx)
	if err != nil {
		return nil, err
	}
	if !pv.Ready {
		why := pv.Blockers
		for _, c := range pv.Checks {
			if !c.OK {
				why = append(why, c.Name+": "+c.Detail)
			}
		}
		return nil, errf(409, "easydns.handover_blocked", "the handover cannot run: %s", strings.Join(why, "; "))
	}
	return s.startHandover(ctx, actor, false, pv)
}

// Revert takes the core's DNS back to its BIND (POST /easydns/handover/rollback).
func (s *Service) Revert(ctx context.Context, actor string) (*StartResult, error) {
	rec, err := s.adopted(ctx)
	if err != nil {
		return nil, err
	}
	if err := delegated(rec, "take the core's DNS back (it changes the servers' network)"); err != nil {
		return nil, err
	}
	if s.d.Plan == nil {
		return nil, errf(503, "easydns.unavailable", "the core plan is not available to the handover")
	}
	pd, err := s.d.Plan.DNS(ctx, nil, "")
	if err != nil {
		return nil, err
	}
	if pd.Mode != "easydns" && rec.Handover.Adopted == "" {
		return nil, errf(409, "easydns.handover_not_done", "the core's BIND already answers its names")
	}
	if pd.Busy != "" {
		return nil, errf(409, "easydns.busy", "%s", pd.Busy)
	}
	return s.startHandover(ctx, actor, true, &HandoverPreview{Plan: pd, Servers: nameServers(rec)})
}

func (s *Service) startHandover(ctx context.Context, actor string, back bool, pv *HandoverPreview) (*StartResult, error) {
	if !s.tryLock() {
		return nil, errf(409, "easydns.busy", "an EasyDNS run is in progress")
	}
	rec, err := s.adopted(ctx)
	if err != nil {
		s.unlock()
		return nil, err
	}
	now := s.now()
	h := &rec.Handover
	title := "Hand the core's DNS over to EasyDNS"
	if back {
		title = "Take the core's DNS back to its BIND"
		h.State, h.LastError = HStateReverting, nil
		h.Rollback = &RollbackRec{Reason: "asked by " + actor, Steps: []StepRec{}, At: &now}
	} else {
		*h = HandoverRec{State: HStateRunning, Servers: serverAddrs(pv.Servers), Recursive: rec.Addresses.Recursive, Address: pv.Plan.Address, By: actor, StartedAt: &now,
			PlanBefore: pv.Plan.Version, Checks: pv.Checks}
		for _, n := range pv.Steps {
			h.Steps = append(h.Steps, StepRec{Name: n, State: SPending})
		}
	}
	if err := s.d.Store.Save(ctx, rec); err != nil {
		s.unlock()
		return nil, err
	}
	id, err := s.d.Jobs.Start(context.WithoutCancel(ctx), jobs.Spec{Kind: "easydns", Title: title, Trigger: "asked by " + actor,
		Steps: []jobs.Step{{Name: title, Do: func(sc *jobs.StepContext) error {
			defer s.unlock()
			h := &handover{s: s, sc: sc, actor: actor}
			if back {
				return h.revert()
			}
			return h.run()
		}}}})
	if err != nil {
		s.unlock()
		return nil, err
	}
	s.audit(ctx, "easydns.handover", actor, map[string]any{"job_id": id, "back": back}, nil)
	return &StartResult{JobID: id, State: map[bool]string{true: HStateReverting, false: HStateRunning}[back]}, nil
}

// handover is one handover (or take back) job.
type handover struct {
	s       *Service
	sc      *jobs.StepContext
	actor   string
	rec     *Record
	names   []LookupName
	sources []UESource
	// What the run changed (the rollback undoes it).
	coreStarted, coreDone, adoptStarted bool
	inRollback                          bool
}

func (h *handover) ctx() context.Context { return h.sc }

func (h *handover) note(format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	if h.sc.Detail != nil {
		h.sc.Detail(msg)
	}
	if st := h.step(h.cur()); st != nil {
		st.Detail = msg
	}
	h.save()
}

func (h *handover) save() {
	h.rec.UpdatedAt = h.s.now()
	_ = h.s.d.Store.Save(context.WithoutCancel(h.ctx()), h.rec)
}

func (h *handover) steps() *[]StepRec {
	if r := h.rec.Handover.Rollback; r != nil && (h.rec.Handover.State == HStateReverting || h.inRollback) {
		return &r.Steps
	}
	return &h.rec.Handover.Steps
}

func (h *handover) step(name string) *StepRec {
	l := h.steps()
	for i := range *l {
		if (*l)[i].Name == name {
			return &(*l)[i]
		}
	}
	return nil
}

func (h *handover) cur() string {
	for _, st := range *h.steps() {
		if st.State == SRunning {
			return st.Name
		}
	}
	return ""
}

// do runs one step and records it.
func (h *handover) do(name string, fn func() error) error {
	st := h.step(name)
	if st == nil {
		l := h.steps()
		*l = append(*l, StepRec{Name: name})
		st = &(*l)[len(*l)-1]
	}
	now := h.s.now()
	st.State, st.Started, st.Finished, st.Detail = SRunning, &now, nil, ""
	h.save()
	err := fn()
	st = h.step(name)
	end := h.s.now()
	st.Finished = &end
	if err != nil {
		st.State, st.Detail = SFailed, err.Error()
	} else {
		st.State = SDone
	}
	h.save()
	return err
}

func (h *handover) load() error {
	rec, err := h.s.adopted(h.ctx())
	if err != nil {
		return err
	}
	h.rec = rec
	rec.Handover.JobID = h.sc.JobID
	pd, err := h.s.d.Plan.DNS(h.ctx(), rec.Handover.Servers, rec.Handover.Recursive)
	if err != nil {
		return err
	}
	h.names, h.sources = pd.Names, pd.UESources
	return nil
}

func (h *handover) pair() (*Pair, error) { return h.s.ownPair(h.ctx(), h.rec) }

func hErr(code, format string, a ...any) error {
	return &Error{Status: 409, Code: code, Detail: fmt.Sprintf(format, a...)}
}

func (h *handover) run() error {
	if err := h.load(); err != nil {
		return err
	}
	ho := &h.rec.Handover
	fns := map[string]func() error{HStepChecks: h.checks, HStepResolve: h.resolveHere, HStepPeer: h.peer, HStepCore: h.core,
		HStepWithdrawn: h.withdrawn, HStepAdopt: h.adopt, HStepVerify: h.verify}
	for _, st := range slices.Clone(ho.Steps) {
		fn := fns[st.Name]
		if fn == nil {
			continue
		}
		if err := h.do(st.Name, fn); err != nil {
			ho = &h.rec.Handover
			ho.LastError = asStepError(st.Name, err, h.s.now())
			h.rollback(fmt.Sprintf("the %s step failed: %v", st.Name, err))
			return err
		}
	}
	ho = &h.rec.Handover
	now := h.s.now()
	ho.State, ho.DoneAt, ho.LastError = HStateDone, &now, nil
	h.note("the EasyDNS servers answer the core's names: BIND on the core nodes only forwards to them")
	return nil
}

// revert is Take DNS Back: the rollback of a done handover.
func (h *handover) revert() error {
	if err := h.load(); err != nil {
		return err
	}
	h.coreDone, h.coreStarted, h.adoptStarted = true, true, h.rec.Handover.Adopted != "" || h.rec.Handover.AdoptInterface != ""
	if ok := h.rollbackSteps(); !ok {
		h.rec.Handover.State = HStateFailed
		h.save()
		return hErr("easydns.handover_rollback_failed", "taking the DNS back failed: see the steps")
	}
	h.rec.Handover.State = HStateReverted
	h.note("the core's BIND answers its names again")
	return nil
}

func asStepError(step string, err error, at time.Time) *StepError {
	se := &StepError{Step: step, Code: "easydns.handover_failed", Detail: err.Error(), At: at}
	if e, ok := err.(*Error); ok {
		se.Code, se.Node = e.Code, e.Node
	}
	return se
}

// rollback undoes what the run changed, in reverse.
func (h *handover) rollback(reason string) {
	now := h.s.now()
	h.rec.Handover.Rollback = &RollbackRec{Reason: reason, Steps: []StepRec{}, At: &now}
	ok := h.rollbackSteps()
	if ok {
		h.rec.Handover.State = HStateRolledBack
	} else {
		h.rec.Handover.State = HStateFailed
	}
	h.save()
}

func (h *handover) rollbackSteps() bool {
	h.inRollback = true
	defer func() { h.inRollback = false }()
	ok := true
	rb := h.rec.Handover.Rollback
	if h.adoptStarted {
		if err := h.do(HStepUnadopt, h.unadopt); err != nil {
			ok = false
		}
	}
	if h.coreDone {
		if err := h.do(HStepRestore, h.restore); err != nil {
			ok = false
		}
	}
	if h.coreStarted {
		if err := h.do(HStepBIND, h.bindAnswers); err != nil {
			ok = false
		}
	}
	if rb != nil {
		rb.OK = ok
	}
	return ok
}

// ------------------------------------------------------------- the steps

func (h *handover) checks() error {
	r := &run{s: h.s, rec: h.rec, sc: h.sc, actor: h.actor}
	cs := r.checksCtx(h.ctx())
	cs = append(cs, h.s.bgpChecksNow(h.ctx(), h.rec)...)
	h.rec.Handover.Checks = cs
	var bad []string
	for _, c := range cs {
		if !c.OK {
			bad = append(bad, c.Name+" ("+c.Detail+")")
		}
	}
	if len(bad) > 0 {
		return hErr("easydns.handover_checks", "EasyDNS is not verified: %s", strings.Join(bad, "; "))
	}
	h.note("EasyDNS verified: %d checks passed", len(cs))
	return nil
}

func (h *handover) servers() []NameServer { return nameServers(h.rec) }

func (h *handover) resolveHere() error {
	res := ResolveAll(h.ctx(), h.s.resolver(), serverAddrs(h.servers()), h.names)
	cs := resolveChecks("this core node at", h.servers(), res)
	cs = append(cs, h.s.ueSourceChecks(h.ctx(), h.servers(), h.names, h.sources)...)
	h.rec.Handover.Checks = append(h.rec.Handover.Checks, cs...)
	if bad := failed(cs); bad != "" {
		return hErr("easydns.handover_resolve", "this core node does not get the core's names from EasyDNS: %s", bad)
	}
	h.note("this core node gets the core's names from %s", strings.Join(serverAddrs(h.servers()), " and "))
	return nil
}

func (h *handover) peer() error {
	cs := h.s.peerChecks(h.ctx(), h.servers(), h.names)
	h.rec.Handover.Checks = append(h.rec.Handover.Checks, cs...)
	if bad := failed(cs); bad != "" {
		return hErr("easydns.handover_peer", "the other core node does not get the core's names from EasyDNS: %s", bad)
	}
	h.note("the other core node gets the core's names from %s", strings.Join(serverAddrs(h.servers()), " and "))
	return nil
}

func failed(cs []Check) string {
	var bad []string
	for _, c := range cs {
		if !c.OK {
			bad = append(bad, c.Name+": "+c.Detail)
		}
	}
	return strings.Join(bad, "; ")
}

func (h *handover) core() error {
	h.coreStarted = true
	id, err := h.s.d.Plan.SetDNS(h.ctx(), h.rec.Handover.Servers, h.rec.Handover.Recursive, h.actor)
	if err != nil {
		return hErr("easydns.handover_deploy", "deploy the core plan in DNS mode easydns: %v", err)
	}
	h.rec.Handover.DeployJob = id
	h.note("deploying the core plan in DNS mode easydns (job %d)", id)
	if err := h.s.d.Plan.Wait(h.ctx(), id); err != nil {
		return hErr("easydns.handover_deploy", "the core deployment (job %d) failed: %v (it rolled itself back)", id, err)
	}
	h.coreDone = true
	if pd, err := h.s.d.Plan.DNS(h.ctx(), nil, ""); err == nil {
		h.rec.Handover.PlanAfter = pd.Version
	}
	h.note("the core resolves through EasyDNS; BIND is a forward-only cache (job %d)", id)
	return nil
}

func (h *handover) withdrawn() error {
	addr := h.rec.Handover.Address
	prefix := addr + "/32"
	wait := h.s.d.RouteWait
	end := h.s.now().Add(wait)
	for {
		p, err := h.pair()
		if err != nil {
			return err
		}
		var routes []struct {
			Prefix string `json:"prefix"`
		}
		err = p.Do(h.ctx(), Call{Method: http.MethodGet, Path: "/network/routing/ospf/routes", Out: &routes})
		switch {
		case err != nil:
			h.note("EasyDNS's OSPF routes: %v", err)
		case !slices.ContainsFunc(routes, func(r struct {
			Prefix string `json:"prefix"`
		}) bool {
			return r.Prefix == prefix
		}):
			h.note("no router announces %s any more", prefix)
			return nil
		default:
			h.note("%s is still announced: waiting for OSPF to withdraw it", prefix)
		}
		if h.s.now().After(end) {
			return hErr("easydns.handover_route", "%s is still announced after %s: another router announces it", prefix, wait)
		}
		if err := h.sleep(h.s.d.Poll); err != nil {
			return err
		}
	}
}

func (h *handover) sleep(d time.Duration) error { return sleepCtx(h.ctx(), d) }

func (h *handover) adopt() error {
	h.adoptStarted = true
	addr := h.rec.Handover.Address
	iface, err := h.network(func(m json.RawMessage) (json.RawMessage, string, error) { return AdoptAddress(m, AdoptInterface, addr) })
	if err != nil {
		return hErr("easydns.handover_adopt", "EasyDNS's network with %s: %v", addr, err)
	}
	h.rec.Handover.AdoptInterface = iface
	h.note("EasyDNS holds %s on %s, announced into OSPF", addr, iface)
	if err := h.dnsPlan(func(pl json.RawMessage) (json.RawMessage, bool, error) {
		return AddListener(pl, addr, ServiceOf(iface))
	}); err != nil {
		return hErr("easydns.handover_adopt", "EasyDNS's DNS plan with %s: %v", addr, err)
	}
	h.rec.Handover.Adopted = addr
	h.note("EasyDNS answers on %s", addr)
	return nil
}

func (h *handover) verify() error {
	p, err := h.pair()
	if err != nil {
		return err
	}
	if len(h.names) == 0 {
		return hErr("easydns.handover_verify", "no name to look up")
	}
	n := h.names[0]
	targets := serverAddrs(h.servers())
	if h.rec.Handover.Adopted != "" {
		targets = append(targets, h.rec.Handover.Adopted)
	}
	var bad []string
	for _, t := range targets {
		var lr LookupResult
		err := p.Do(h.ctx(), Call{Method: http.MethodPost, Path: "/dns/lookup", In: Lookup{Name: n.Name, Type: "A", Server: t, NoRec: true}, Out: &lr})
		switch {
		case err != nil:
			bad = append(bad, t+": "+err.Error())
		case lr.Error != "":
			bad = append(bad, t+": "+lr.Error)
		case !answerHas(lr, n.Data):
			bad = append(bad, fmt.Sprintf("%s: %s %s, not %s", t, n.Name, lr.Status, n.Data))
		}
	}
	r := &run{s: h.s, rec: h.rec, sc: h.sc, actor: h.actor}
	for _, c := range r.checksCtx(h.ctx()) {
		if !c.OK {
			bad = append(bad, c.Name+": "+c.Detail)
		}
	}
	if len(bad) > 0 {
		return hErr("easydns.handover_verify", "EasyDNS does not answer as it should: %s", strings.Join(bad, "; "))
	}
	h.note("%s answers at %s", n.Name, strings.Join(targets, ", "))
	return nil
}

func answerHas(lr LookupResult, data string) bool {
	for _, a := range lr.Answer {
		if strings.EqualFold(strings.TrimSuffix(a.Data, "."), strings.TrimSuffix(data, ".")) {
			return true
		}
	}
	return false
}

// ------------------------------------------------------------- the rollback

func (h *handover) unadopt() error {
	addr := h.rec.Handover.Address
	if addr == "" {
		addr = h.rec.Handover.Adopted
	}
	if addr == "" {
		return nil
	}
	if err := h.dnsPlan(func(pl json.RawMessage) (json.RawMessage, bool, error) { return RemoveListener(pl, addr) }); err != nil {
		return hErr("easydns.handover_unadopt", "EasyDNS's DNS plan without %s: %v", addr, err)
	}
	if _, err := h.network(func(m json.RawMessage) (json.RawMessage, string, error) { return DropAddress(m, addr) }); err != nil {
		return hErr("easydns.handover_unadopt", "EasyDNS's network without %s: %v", addr, err)
	}
	h.rec.Handover.Adopted, h.rec.Handover.AdoptInterface = "", ""
	h.note("EasyDNS no longer holds %s", addr)
	return nil
}

func (h *handover) restore() error {
	id, err := h.s.d.Plan.SetDNS(h.ctx(), nil, "", h.actor)
	if err != nil {
		return hErr("easydns.handover_restore", "deploy the core plan in DNS mode local: %v", err)
	}
	h.note("deploying the core plan in DNS mode local: BIND back (job %d)", id)
	if err := h.s.d.Plan.Wait(h.ctx(), id); err != nil {
		return hErr("easydns.handover_restore", "the core deployment (job %d) failed: %v", id, err)
	}
	return nil
}

func (h *handover) bindAnswers() error {
	if len(h.names) == 0 {
		return nil
	}
	end := h.s.now().Add(30 * time.Second)
	for {
		res := ResolveAll(h.ctx(), h.s.resolver(), []string{bindServer}, h.names[:1])
		if len(res) == 1 && res[0].OK {
			h.note("the core's BIND answers %s", res[0].Name)
			return nil
		}
		if h.s.now().After(end) {
			detail := "no answer"
			if len(res) == 1 {
				detail = res[0].Error
			}
			return hErr("easydns.handover_bind", "the core's BIND does not answer %s: %s", h.names[0].Name, detail)
		}
		if err := h.sleep(h.s.d.Poll); err != nil {
			return err
		}
	}
}

// ------------------------------------------------------------- EasyDNS changes

// network changes EasyDNS's network model on the active node.
func (h *handover) network(change modelChange) (string, error) {
	p, err := h.pair()
	if err != nil {
		return "", err
	}
	return h.s.pushModel(h.ctx(), h.rec, p, change, h.note)
}

// modelChange edits a network model; it returns the edited model and a
// name for what it made (an interface).
type modelChange func(json.RawMessage) (json.RawMessage, string, error)

// pushModel changes EasyDNS's network model on the active node (preview,
// apply, confirm, and on a pair the standby brought up to date).
func (s *Service) pushModel(ctx context.Context, rec *Record, p *Pair, change modelChange, note func(string, ...any)) (string, error) {
	if note == nil {
		note = func(string, ...any) {}
	}
	if err := s.waitIdle(ctx, rec, p, note); err != nil {
		return "", err
	}
	var st NetworkState
	if err := s.doBusy(ctx, p, Call{Method: http.MethodGet, Path: "/network", Out: &st}, note); err != nil {
		return "", err
	}
	if st.Pending != nil && st.Pending.ID != "" {
		return "", fmt.Errorf("a network change (%s) waits for confirmation on EasyDNS", st.Pending.ID)
	}
	model, name, err := change(st.Model)
	if err != nil {
		return "", err
	}
	pv, err := s.previewOn(ctx, rec, p, model)
	if err != nil {
		return "", err
	}
	if len(pv.Problems) > 0 {
		return "", fmt.Errorf("EasyDNS refuses the model: %s", strings.Join(pv.Problems, "; "))
	}
	if !pv.Changed {
		return name, nil
	}
	pair := rec.Mode == "pair"
	var tx NetworkTx
	if err := s.doBusy(ctx, p, Call{Method: http.MethodPost, Path: "/network/apply", In: map[string]any{"model": model, "acknowledge": true, "timeout_sec": 180, "for_pair": pair}, Out: &tx}, note); err != nil {
		return "", err
	}
	if err := s.confirmTx(ctx, p.Node(p.Current()), tx.ID, tx.Deadline, p.Current()); err != nil {
		return "", err
	}
	if pair && rec.Pairing.Formed {
		if err := s.syncStandby(ctx, p); err != nil {
			return "", err
		}
	}
	return name, nil
}

// isBusy reports whether err is EasyDNS saying a DNS deployment runs (503).
func isBusy(err error) bool {
	var pr *Problem
	if !errors.As(err, &pr) || pr.Status != http.StatusServiceUnavailable {
		return false
	}
	return strings.Contains(strings.ToLower(pr.Detail+" "+pr.Title), "deployment is running")
}

// doBusy runs a call; while EasyDNS answers that a DNS deployment is
// running (the core's new manifest revision starts one), it backs off (2 s,
// 5 s, 12.5 s, then 15 s) for BusyWait, noting each wait, and only then
// fails.
func (s *Service) doBusy(ctx context.Context, p *Pair, call Call, note func(string, ...any)) error {
	end := s.now().Add(s.d.BusyWait)
	step := s.d.BusyStep
	for {
		err := p.Do(ctx, call)
		if err == nil || !isBusy(err) {
			return err
		}
		if !s.now().Add(step).Before(end) {
			return fmt.Errorf("EasyDNS is still busy after %s: %w", s.d.BusyWait, err)
		}
		note("EasyDNS is busy (%v); retrying %s %s in %s", err, call.Method, call.Path, step)
		if e := sleepCtx(ctx, step); e != nil {
			return e
		}
		if step = step * 5 / 2; step > 15*time.Second {
			step = 15 * time.Second
		}
	}
}

// waitIdle waits until EasyDNS has accepted the core's current manifest
// revision, so the DNS deployment that revision starts is not running when
// the network call comes (it answers 503 while one runs). The calls
// themselves are retried too (doBusy).
func (s *Service) waitIdle(ctx context.Context, rec *Record, p *Pair, note func(string, ...any)) error {
	if rec == nil || rec.Source.ID == "" {
		return nil
	}
	end := s.now().Add(s.d.BusyWait)
	for {
		var src Source
		err := p.Do(ctx, Call{Method: http.MethodGet, Path: "/sources/" + url.PathEscape(rec.Source.ID), Out: &src})
		if err != nil || src.AcceptedRevision >= src.Revision {
			return nil // unknown source: the call itself says if EasyDNS is busy
		}
		if s.now().After(end) {
			return fmt.Errorf("EasyDNS has accepted revision %d of the core's DNS, not %d, after %s", src.AcceptedRevision, src.Revision, s.d.BusyWait)
		}
		note("EasyDNS has accepted revision %d of the core's DNS, not %d: waiting", src.AcceptedRevision, src.Revision)
		if e := sleepCtx(ctx, s.d.Poll); e != nil {
			return e
		}
	}
}

// syncStandby brings the standby up to date and waits until its identity
// matches (the floating set is part of it: until the standby renders it,
// neither node takes over).
func (s *Service) syncStandby(ctx context.Context, p *Pair) error {
	var ps HAPairState
	if err := p.Do(ctx, Call{Method: http.MethodPost, Path: "/ha/standby/sync", Out: &ps}); err != nil {
		return fmt.Errorf("bring the standby up to date: %w", err)
	}
	end := s.now().Add(s.d.PairWait)
	for {
		var hs HAStatusBody
		err := p.Do(ctx, Call{Method: http.MethodGet, Path: "/ha/status", Out: &hs})
		if err == nil && hs.Status.Peer.IdentityOK && hs.Status.Peer.CaughtUp {
			return nil
		}
		if s.now().After(end) {
			return fmt.Errorf("the standby's identity does not match after %s", s.d.PairWait)
		}
		if err := sleepCtx(ctx, s.d.Poll); err != nil {
			return err
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// dnsPlan changes EasyDNS's DNS plan and deploys it.
func (h *handover) dnsPlan(change func(json.RawMessage) (json.RawMessage, bool, error)) error {
	p, err := h.pair()
	if err != nil {
		return err
	}
	for attempt := 0; attempt < 4; attempt++ {
		var st DNSPlanState
		var hdr http.Header
		if err := p.Do(h.ctx(), Call{Method: http.MethodGet, Path: "/dns/plan", Out: &st, RespHeader: &hdr}); err != nil {
			return err
		}
		plan, changed, err := change(st.Plan)
		if err != nil {
			return err
		}
		if !changed && st.Deployed && !st.Pending {
			return nil
		}
		if changed {
			ih := http.Header{}
			if et := hdr.Get("ETag"); et != "" {
				ih.Set("If-Match", et)
			}
			err := p.Do(h.ctx(), Call{Method: http.MethodPut, Path: "/dns/plan", Header: ih, In: json.RawMessage(plan)})
			if IsProblem(err, http.StatusPreconditionFailed, "") {
				continue
			}
			if err != nil {
				return err
			}
		}
		var pv DNSPreview
		if err := p.Do(h.ctx(), Call{Method: http.MethodPost, Path: "/dns/plan/preview", In: map[string]any{"plan": json.RawMessage(plan)}, Out: &pv}); err != nil {
			return err
		}
		if errs, _ := problems(pv.Problems); len(errs) > 0 {
			return fmt.Errorf("EasyDNS refuses the DNS plan: %s", strings.Join(errs, "; "))
		}
		var dep DNSDeploy
		err = p.Do(h.ctx(), Call{Method: http.MethodPost, Path: "/dns/plan/deploy", In: map[string]any{"expect": pv.Expect}, Out: &dep})
		switch {
		case IsProblem(err, http.StatusConflict, "dns.stale"):
			continue
		case IsProblem(err, http.StatusConflict, "dns.busy"):
			if err := h.sleep(5 * time.Second); err != nil {
				return err
			}
			continue
		case err != nil:
			return err
		}
		h.note("EasyDNS: deploying its DNS plan (job %d)", dep.JobID)
		return h.followDeploy(p, dep.JobID)
	}
	return fmt.Errorf("EasyDNS's DNS plan kept changing")
}

func (h *handover) followDeploy(p *Pair, id int64) error {
	end := h.s.now().Add(h.s.d.DeployWait)
	for {
		var j Job
		err := p.Do(h.ctx(), Call{Method: http.MethodGet, Path: fmt.Sprintf("/jobs/%d", id), Query: map[string][]string{"wait": {"30"}}, Out: &j, Wait: 30 * time.Second})
		if err == nil {
			switch j.Status {
			case "succeeded":
				return nil
			case "failed", "partial", "rolled_back":
				return fmt.Errorf("EasyDNS's DNS deploy %s (job %d): %s", j.Status, id, j.Error)
			}
		}
		if h.s.now().After(end) {
			return fmt.Errorf("EasyDNS's DNS deploy (job %d) did not finish in %s", id, h.s.d.DeployWait)
		}
		if err := h.sleep(h.s.d.Poll); err != nil {
			return err
		}
	}
}

// ------------------------------------------------------------- model edits

// AdoptAddress puts addr/32 on its own dummy (iface, or the dummy that
// already holds it), enabled and announced into OSPF; everything else is
// kept. It returns the dummy's name.
func AdoptAddress(raw json.RawMessage, iface, addr string) (json.RawMessage, string, error) {
	if !validIPv4(addr) {
		return nil, "", fmt.Errorf("address %q: an IPv4 address", addr)
	}
	m, err := decode(raw)
	if err != nil {
		return nil, "", err
	}
	ifs := list(m, "interfaces")
	name := ifaceHolding(ifs, addr)
	if name == "" || name == LoopbackInterface {
		name = iface
	}
	f := findIface(ifs, name)
	if f == nil {
		f = newIface(name, "dummy", nil)
		ifs = append(ifs, f)
	}
	f["kind"], f["enabled"] = "dummy", true
	setIPv4(f, addr+"/32")
	f["description"] = "The core's DNS address, taken over from EasyOpen5GS"
	m["interfaces"] = ifs
	r := child(m, "routing")
	if r == nil {
		return nil, "", fmt.Errorf("EasyDNS's network has no routing (OSPF) section")
	}
	adv := list(r, "advertise")
	found := false
	for _, e := range adv {
		if x, ok := e.(obj); ok && str(x, "prefix") == addr+"/32" {
			found = true
			if via := strs(x["via"]); !slices.Contains(via, "ospf") {
				x["via"] = toAny(append(via, "ospf"))
			}
		}
	}
	if !found {
		adv = append(adv, obj{"prefix": addr + "/32", "kind": "service-address", "interface": name, "via": []any{"ospf"}, "anchor": false,
			"description": "The core's DNS address, taken over from EasyOpen5GS"})
	}
	r["advertise"] = adv
	b, err := json.Marshal(m)
	return b, name, err
}

// DropAddress takes addr/32 off the model: its announcement, and the
// address (with its dummy when the dummy holds nothing else).
func DropAddress(raw json.RawMessage, addr string) (json.RawMessage, string, error) {
	m, err := decode(raw)
	if err != nil {
		return nil, "", err
	}
	cidr := addr + "/32"
	var ifs []any
	for _, e := range list(m, "interfaces") {
		f, ok := e.(obj)
		if !ok {
			ifs = append(ifs, e)
			continue
		}
		as := strs(f["addresses"])
		if !slices.Contains(as, cidr) {
			ifs = append(ifs, f)
			continue
		}
		as = slices.DeleteFunc(as, func(a string) bool { return a == cidr })
		if len(as) == 0 && str(f, "kind") == "dummy" && str(f, "name") != LoopbackInterface {
			continue
		}
		f["addresses"] = toAny(as)
		ifs = append(ifs, f)
	}
	if ifs == nil {
		ifs = []any{}
	}
	m["interfaces"] = ifs
	if r := child(m, "routing"); r != nil {
		adv := []any{}
		for _, e := range list(r, "advertise") {
			if x, ok := e.(obj); ok && str(x, "prefix") == cidr {
				continue
			}
			adv = append(adv, e)
		}
		r["advertise"] = adv
	}
	b, err := json.Marshal(m)
	return b, "", err
}

// AddListener adds a floating listener on addr (both roles) to EasyDNS's
// DNS plan; it reports whether the plan changed.
func AddListener(raw json.RawMessage, addr, service string) (json.RawMessage, bool, error) {
	p, err := decode(raw)
	if err != nil {
		return nil, false, err
	}
	srv := child(p, "server")
	if srv == nil {
		return nil, false, fmt.Errorf("EasyDNS's DNS plan has no server section")
	}
	for _, e := range list(srv, "listeners") {
		if l, ok := e.(obj); ok && str(l, "address") == addr {
			return raw, false, nil
		}
	}
	srv["listeners"] = append(list(srv, "listeners"), obj{"address": addr, "role": "both", "service": service, "node": "floating"})
	b, err := json.Marshal(p)
	return b, true, err
}

// RemoveListener takes the listener on addr out of EasyDNS's DNS plan.
func RemoveListener(raw json.RawMessage, addr string) (json.RawMessage, bool, error) {
	p, err := decode(raw)
	if err != nil {
		return nil, false, err
	}
	srv := child(p, "server")
	if srv == nil {
		return raw, false, nil
	}
	var out []any
	changed := false
	for _, e := range list(srv, "listeners") {
		if l, ok := e.(obj); ok && str(l, "address") == addr {
			changed = true
			continue
		}
		out = append(out, e)
	}
	if !changed {
		return raw, false, nil
	}
	if out == nil {
		out = []any{}
	}
	srv["listeners"] = out
	b, err := json.Marshal(p)
	return b, true, err
}

// checksCtx is checks() for a caller without a job (the preview).
func (r *run) checksCtx(ctx context.Context) []Check {
	if r.sc == nil {
		r.sc = &jobs.StepContext{Context: ctx}
	}
	return r.checks()
}
