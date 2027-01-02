package easydns

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyCore-HA/ownerclaim"
	"github.com/Easy5GCore/EasyOpen5GS/internal/jobs"
)

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// planSteps are a record's steps (their states kept when known).
func planSteps(rec *Record) []StepRec {
	names := []string{StepClaim, StepInputs, StepNetwork}
	if rec.Mode == "pair" {
		names = append(names, StepPair, StepToken)
	}
	names = append(names, StepSource, StepDNS, StepBGP, StepVerify)
	out := make([]StepRec, 0, len(names))
	for _, n := range names {
		st := StepRec{Name: n, State: SPending}
		if i := slices.IndexFunc(rec.Steps, func(s StepRec) bool { return s.Name == n }); i >= 0 {
			st = rec.Steps[i]
		}
		out = append(out, st)
	}
	return out
}

func upsertStep(rec *Record, name string) {
	if !slices.ContainsFunc(rec.Steps, func(s StepRec) bool { return s.Name == name }) {
		rec.Steps = append(rec.Steps, StepRec{Name: name, State: SPending})
	}
}

// missing lists the address fields still to give.
func missing(rec *Record) []string {
	var out []string
	a := rec.Addresses
	need := func(ok bool, f string) {
		if !ok {
			out = append(out, f)
		}
	}
	need(a.Auth != "", "auth")
	need(a.Recursive != "", "recursive")
	pair := rec.Mode == "pair"
	if pair {
		need(a.UpstreamRID != "", "upstream_rid")
		need(a.Zone != "", "zone")
	}
	for _, n := range rec.Nodes {
		na := a.Node(n.Node)
		p := "nodes." + n.Node + "."
		if n.Node == "a" {
			need(na.TransitInterface != "", p+"transit_interface")
		}
		need(na.Transit != "", p+"transit")
		need(na.Loopback != "", p+"loopback")
		if pair {
			need(na.Link != "", p+"link")
		}
	}
	return out
}

// validate checks the addresses' forms and that they are distinct.
func validate(rec *Record) error {
	a := rec.Addresses
	bad := func(f, format string, v ...any) error {
		return &Error{Status: 422, Code: "easydns.invalid", Detail: f + ": " + fmt.Sprintf(format, v...)}
	}
	seen := map[string]string{}
	addr := func(f, v string) error {
		if v == "" {
			return nil
		}
		ip, err := netip.ParseAddr(v)
		if err != nil || !ip.Is4() || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() {
			return bad(f, "%q is not a usable IPv4 address", v)
		}
		if o, ok := seen[ip.String()]; ok {
			return bad(f, "%s is also %s: every address is its own", ip, o)
		}
		seen[ip.String()] = f
		return nil
	}
	checks := [][2]string{{"auth", a.Auth}, {"recursive", a.Recursive}}
	if a.UpstreamRID != "" {
		if ip, err := netip.ParseAddr(a.UpstreamRID); err != nil || !ip.Is4() {
			return bad("upstream_rid", "%q is not a router ID (dotted quad)", a.UpstreamRID)
		}
	}
	if a.Zone != "" {
		z := strings.TrimSuffix(a.Zone, ".")
		if !strings.Contains(z, ".") || strings.ContainsAny(z, " /_") {
			return bad("zone", "%q is not a DNS zone (dns.example.net)", a.Zone)
		}
	}
	for _, n := range a.Nodes {
		p := "nodes." + n.Node + "."
		if n.Transit != "" {
			pf, err := netip.ParsePrefix(n.Transit)
			if err != nil || !pf.Addr().Is4() || pf.Bits() < 8 || pf.Bits() > 31 {
				return bad(p+"transit", "%q: an IPv4 address with its prefix length (192.0.2.20/24)", n.Transit)
			}
			checks = append(checks, [2]string{p + "transit", pf.Addr().String()})
		}
		if n.TransitInterface != "" && (len(n.TransitInterface) > 15 || strings.ContainsAny(n.TransitInterface, " /")) {
			return bad(p+"transit_interface", "%q is not an interface name", n.TransitInterface)
		}
		checks = append(checks, [2]string{p + "loopback", n.Loopback}, [2]string{p + "link", n.Link})
	}
	for _, c := range checks {
		if err := addr(c[0], c[1]); err != nil {
			return err
		}
	}
	return nil
}

// ------------------------------------------------------------- the run

// run is one run of the state machine.
type run struct {
	s     *Service
	rec   *Record
	codes Codes
	self  CoreSelf
	actor string
	sc    *jobs.StepContext
	step  string
}

// pause stops the run until the operator acts (State needs_input).
type pause struct {
	Code, Node, Detail string
}

func (p *pause) Error() string { return p.Detail }

// stepErr is a failure with a stable code.
func stepErr(code, node, format string, a ...any) error {
	return &Error{Status: http.StatusBadGateway, Code: code, Node: node, Detail: fmt.Sprintf(format, a...)}
}

func (r *run) ctx() context.Context {
	if r.sc != nil {
		return r.sc
	}
	return context.Background()
}

func (r *run) lease() {
	until := r.s.now().Add(leaseTTL)
	r.rec.Runner = Lease{Node: r.self.Node, Until: &until}
}

func (r *run) save() {
	r.lease()
	r.rec.UpdatedAt = r.s.now()
	if err := r.s.d.Store.Save(context.WithoutCancel(r.ctx()), r.rec); err != nil {
		r.s.d.Log.Warn("easydns: saving the record", "err", err)
	}
}

func (r *run) stepRec() *StepRec {
	for i := range r.rec.Steps {
		if r.rec.Steps[i].Name == r.step {
			return &r.rec.Steps[i]
		}
	}
	return nil
}

// note records progress (job log and the step's detail). Never a secret.
func (r *run) note(format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	if r.sc != nil && r.sc.Detail != nil {
		r.sc.Detail(msg)
	}
	if st := r.stepRec(); st != nil {
		st.Detail = msg
	}
	r.save()
}

func (r *run) secret(name, v string) {
	if r.sc != nil && r.sc.Log != nil && v != "" {
		r.sc.Log.Secret(name, v)
	}
}

func (r *run) sleep(d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-r.ctx().Done():
		return r.ctx().Err()
	case <-t.C:
		return nil
	}
}

func title(node string) string { return "EasyDNS " + strings.ToUpper(node) }

// token is a node's owner token from the secret store ("" when none).
func (r *run) token(n *NodeRec) string {
	if n == nil || n.Secret == "" {
		return ""
	}
	t, err := r.s.d.Secrets.Get(r.ctx(), n.Secret)
	if err != nil {
		return ""
	}
	r.secret("owner token", t)
	return t
}

// client calls one node with its own token (node a's for node b after the
// join).
func (r *run) client(node string) (*Client, error) {
	n := r.rec.node(node)
	if n == nil {
		return nil, fmt.Errorf("no node %s", node)
	}
	tn := n
	if n.Merged {
		tn = r.rec.node("a")
	}
	return NewClient(r.s.d.Dial, n.Endpoint(), r.token(tn))
}

func (r *run) public(node string) (*Client, error) {
	n := r.rec.node(node)
	if n == nil {
		return nil, fmt.Errorf("no node %s", node)
	}
	return NewClient(r.s.d.Dial, n.Endpoint(), "")
}

// pair is the pair client (token A; one node until the pair is formed).
func (r *run) pair() (*Pair, error) {
	p, err := r.s.pairClient(r.ctx(), r.rec)
	if err != nil {
		return nil, err
	}
	if r.rec.Pairing.Formed {
		p.FindActive(r.ctx())
	}
	return p, nil
}

// drive runs the adoption's steps in order.
func (r *run) drive() error {
	r.rec.Steps = planSteps(r.rec)
	fns := map[string]func() error{StepClaim: r.claim, StepInputs: r.inputs, StepNetwork: r.network, StepPair: r.pairUp,
		StepToken: r.switchToken, StepSource: r.source, StepDNS: r.dns, StepBGP: r.bgp, StepVerify: r.verify}
	r.rec.State = StateRunning
	for i := range r.rec.Steps {
		st := &r.rec.Steps[i]
		r.step = st.Name
		now := r.s.now()
		st.State, st.Started, st.Finished, st.Detail = SRunning, &now, nil, ""
		r.save()
		err := fns[st.Name]()
		end := r.s.now()
		st.Finished = &end
		var p *pause
		switch {
		case errors.As(err, &p):
			st.State, st.Detail = SWaiting, p.Detail
			r.rec.State = StateNeedsInput
			r.rec.LastError = &StepError{Step: st.Name, Code: p.Code, Detail: p.Detail, Node: p.Node, At: end}
			r.save()
			r.note("%s", p.Detail)
			return nil
		case err != nil:
			st.State, st.Detail = SFailed, err.Error()
			r.rec.State = StateFailed
			code, node := "easydns.failed", ""
			var e *Error
			if errors.As(err, &e) {
				code, node = e.Code, e.Node
			}
			r.rec.LastError = &StepError{Step: st.Name, Code: code, Detail: err.Error(), Node: node, At: end}
			r.save()
			return err
		}
		st.State = SDone
		r.save()
	}
	now := r.s.now()
	r.rec.State, r.rec.DoneAt, r.rec.LastError = StateDone, &now, nil
	r.step = ""
	r.save()
	r.s.refreshLive(context.WithoutCancel(r.ctx()))
	return nil
}

// ------------------------------------------------------------- a: claim

func (r *run) claim() error {
	for i := range r.rec.Nodes {
		if err := r.claimNode(&r.rec.Nodes[i]); err != nil {
			return err
		}
	}
	return nil
}

// formed reports whether the EasyDNS pair has formed: both nodes paired,
// one active and the other standby (GET /ha/role on both, public).
func (r *run) formed() (bool, map[string]*HARole) {
	roles := map[string]*HARole{}
	for _, n := range r.rec.Nodes {
		c, err := r.public(n.Node)
		if err != nil {
			continue
		}
		var hr HARole
		cctx, cancel := context.WithTimeout(r.ctx(), 5*time.Second)
		err = c.Do(cctx, Call{Method: http.MethodGet, Path: "/ha/role", Out: &hr})
		cancel()
		if err == nil {
			roles[n.Node] = &hr
		}
	}
	a, b := roles["a"], roles["b"]
	if a == nil || b == nil || !a.Paired || !b.Paired {
		return false, roles
	}
	set := []string{a.Role, b.Role}
	slices.Sort(set)
	return set[0] == "active" && set[1] == "standby", roles
}

func (r *run) claimNode(n *NodeRec) error {
	t := title(n.Node)
	if n.Merged {
		r.note("%s: claimed; since the join the pair works with EasyDNS A's token", t)
		return nil
	}
	if n.Claimed {
		if tok := r.token(n); tok != "" {
			ok, joined, err := r.tokenAccepted(n, tok)
			switch {
			case err != nil:
				return stepErr("easydns.unreachable", n.Node, "%s does not answer at %s:%d: %v", t, n.Address, n.Port, err)
			case ok:
				r.note("%s: claimed (owner token %s… accepted)", t, n.TokenPrefix)
				return nil
			case joined:
				r.note("%s: joined the pair; its own token is gone (node a's database won)", t)
				return nil
			}
		}
		r.note("%s no longer accepts the core's owner token (released on the node?): it must be claimed again", t)
		r.dropToken(n)
		n.Claimed = false
	}
	code := strings.TrimSpace(r.codes.of(n.Node))
	if code == "" {
		return &pause{Code: "easydns.code_needed", Node: n.Node,
			Detail: fmt.Sprintf("paste a new owner code for %s (on the node: Integrations, Appliances, EasyOpen5GS owner)", t)}
	}
	r.secret("owner code", code)
	c, err := ownerclaim.EasyDNS.ParseCode(code)
	if err != nil {
		return &pause{Code: "easydns.code_invalid", Node: n.Node, Detail: fmt.Sprintf("%s: %v", t, err)}
	}
	ep := EndpointOf(n.Node, c)
	n.Address, n.Port, n.Fingerprint = ep.Address, ep.Port, ep.Fingerprint
	r.note("%s: claiming at %s:%d (certificate %s)", t, ep.Address, ep.Port, shortFP(ep.Fingerprint))
	res, err := r.doClaim(n, c, code)
	if err != nil {
		return err
	}
	r.secret("owner token", res.Token)
	name := "easydns.owner." + n.Node
	if _, err := r.s.d.Secrets.Put(r.ctx(), name, res.Token, title(n.Node)+" owner token (EasyDNS ownership)"); err != nil {
		return fmt.Errorf("keeping %s's owner token: %w", t, err)
	}
	now := r.s.now()
	n.Claimed, n.ClaimedAt, n.TokenPrefix, n.Secret = true, &now, res.TokenPrefix, name
	n.InstanceID, n.Hostname, n.Version = res.Node.InstanceID, res.Node.Hostname, res.Node.Version
	r.save()
	cl, err := NewClient(r.s.d.Dial, ep, res.Token)
	if err != nil {
		return err
	}
	var st OwnerStatus
	if err := cl.Do(r.ctx(), Call{Method: http.MethodGet, Path: "/owner", Out: &st}); err != nil {
		return stepErr("easydns.claim_unverified", n.Node, "%s: the claim took, but GET /owner with the new token failed: %v", t, err)
	}
	if !st.Owned || st.Owner == nil || st.Owner.TokenPrefix != res.TokenPrefix {
		return stepErr("easydns.claim_unverified", n.Node, "%s: the claim took, but GET /owner does not show the core's token", t)
	}
	r.note("%s: claimed (%s, owner token %s…)", t, n.Hostname, n.TokenPrefix)
	return nil
}

// tokenAccepted checks the core's token on a node: GET /owner on the node,
// or through the pair when it is the standby of a formed pair. joined: node
// b has joined the pair (its own token went with its database).
func (r *run) tokenAccepted(n *NodeRec, tok string) (ok, joined bool, err error) {
	c, err := NewClient(r.s.d.Dial, n.Endpoint(), tok)
	if err != nil {
		return false, false, err
	}
	var st OwnerStatus
	err = c.Do(r.ctx(), Call{Method: http.MethodGet, Path: "/owner", Out: &st})
	if IsTransport(err) {
		return false, false, err
	}
	if err == nil && st.Owned && st.Owner != nil && st.Owner.TokenPrefix == n.TokenPrefix {
		return true, false, nil
	}
	if r.rec.Mode != "pair" {
		return false, false, nil
	}
	if formed, _ := r.formed(); !formed {
		return false, false, nil
	}
	r.rec.Pairing.Formed = true
	if n.Node == "b" {
		return false, true, nil
	}
	p, perr := r.pair()
	if perr != nil {
		return false, false, nil
	}
	st = OwnerStatus{}
	if err := p.Do(r.ctx(), Call{Method: http.MethodGet, Path: "/owner", Out: &st}); IsTransport(err) {
		return false, false, err
	} else if err == nil && st.Owned && st.Owner != nil && st.Owner.TokenPrefix == n.TokenPrefix {
		return true, false, nil
	}
	return false, false, nil
}

func shortFP(fp string) string {
	if len(fp) > 11 {
		return fp[:11] + "…"
	}
	return fp
}

func (r *run) dropToken(n *NodeRec) {
	if n.Secret != "" {
		_ = r.s.d.Secrets.Delete(r.ctx(), n.Secret)
	}
	n.Secret, n.TokenPrefix = "", ""
}

// doClaim runs the hello and the claim within EasyDNS's rate limit: a
// burst of 6 requests, then one every 10 s; a 429 waits its Retry-After;
// a 422 owner.invalid (the hello's server nonce is spent) runs a fresh
// hello once.
func (r *run) doClaim(n *NodeRec, c ownerclaim.Code, code string) (*ownerclaim.Result, error) {
	t := title(n.Node)
	cl, err := ownerclaim.EasyDNS.NewClaimer(code)
	if err != nil {
		return nil, &pause{Code: "easydns.code_invalid", Node: n.Node, Detail: fmt.Sprintf("%s: %v", t, err)}
	}
	dial := r.s.d.Dial
	if dial == nil {
		dial = PinnedDialer
	}
	hc, err := dial(EndpointOf(n.Node, c), DefaultTimeout)
	if err != nil {
		return nil, err
	}
	client := &ownerclaim.Client{Base: c.Base(), HTTP: hc, Claimer: cl, Now: r.s.d.Now}
	core := ownerclaim.CoreInfo{InstanceID: r.self.InstanceID, Name: r.self.Name, Product: "easyopen5gs", Version: r.self.Version}
	owner := ownerclaim.Owner{InstanceID: r.self.InstanceID, Name: r.self.Name, Product: "easyopen5gs", Version: r.self.Version,
		Nodes: r.self.Nodes, CallerAddresses: r.self.CallerAddresses}
	lim := r.s.limiter(c.Address.String())
	freshHello := false
	for attempt := 0; attempt < 6; attempt++ {
		if err := lim.WaitN(r.ctx(), 2); err != nil {
			return nil, err
		}
		res, err := client.Claim(r.ctx(), core, owner)
		if err == nil {
			return res, nil
		}
		var pe *ownerclaim.PeerError
		switch {
		case errors.Is(err, ownerclaim.ErrFingerprint):
			return nil, &pause{Code: "easydns.fingerprint", Node: n.Node,
				Detail: fmt.Sprintf("%s presented another certificate than its code names: the code is from another node, or its certificate was renewed; make a new code on it", t)}
		case errors.As(err, &pe) && pe.Status == http.StatusTooManyRequests:
			wait := min(max(pe.RetryAfter, 1), 60)
			r.note("%s: rate limited, waiting %d s", t, wait)
			if err := r.sleep(time.Duration(wait) * time.Second); err != nil {
				return nil, err
			}
			continue
		case errors.As(err, &pe) && pe.Code == "owner.invalid" && !freshHello:
			freshHello = true
			r.note("%s refused the owner record (owner.invalid): trying once more with a fresh hello", t)
			continue
		case errors.As(err, &pe):
			return nil, claimErr(n.Node, pe, r.self.CallerAddresses)
		default:
			return nil, stepErr("easydns.unreachable", n.Node, "%s does not answer at %s: %v", t, c.Address, err)
		}
	}
	return nil, stepErr("easydns.rate_limited", n.Node, "%s kept refusing the claim (rate limit): retry in a minute", t)
}

func claimErr(node string, pe *ownerclaim.PeerError, callers []string) error {
	t := title(node)
	newCode := func(why string) error {
		return &pause{Code: "easydns.code_needed", Node: node, Detail: fmt.Sprintf("%s: %s: make a new owner code on the node and paste it", t, why)}
	}
	switch pe.Code {
	case "owner.no_code":
		return newCode("it has no open owner code (none made, revoked, or deleted by a release)")
	case "owner.code_expired":
		return newCode("the owner code has expired (codes are valid one hour)")
	case "owner.code_burnt":
		return newCode("the owner code was burnt after five wrong proofs")
	case "owner.bad_proof":
		return newCode("it refused the proof (a wrong code, or the code of another node)")
	case "owner.already_owned", "owner.code_used":
		return &Error{Status: 409, Code: "easydns.already_owned", Node: node,
			Detail: fmt.Sprintf("%s is already owned by a core: release it there first (or, as root on the node, easydnsctl owner release)", t)}
	case "owner.stale":
		return &Error{Status: 422, Code: "easydns.clock", Node: node,
			Detail: fmt.Sprintf("%s's clock and this core's differ by more than 2 minutes: check NTP on both", t)}
	case "owner.invalid":
		return &Error{Status: 422, Code: "easydns.caller_addresses", Node: node,
			Detail: fmt.Sprintf("%s refused the owner record: the core's caller addresses (%s) must cover the address it called from (%s)", t, strings.Join(callers, ", "), pe.Detail)}
	case "owner.account_exists":
		return &Error{Status: 409, Code: "easydns.account_exists", Node: node,
			Detail: fmt.Sprintf("%s already has a service account easyopen5gs-owner that no claim made: remove it on the node", t)}
	}
	return &Error{Status: http.StatusBadGateway, Code: "easydns.claim_refused", Node: node, Detail: fmt.Sprintf("%s refused the claim: %v", t, pe)}
}

// ------------------------------------------------------------- addresses

// inputs completes the addresses from what the EasyDNS nodes' networks
// already give and from the core's own configuration, then waits for the
// operator's confirmation (unless the addresses were all given).
func (r *run) inputs() error {
	a := &r.rec.Addresses
	for i := range r.rec.Nodes {
		n := &r.rec.Nodes[i]
		c, err := r.client(n.Node)
		if err != nil {
			return err
		}
		var st NetworkState
		if err := c.Do(r.ctx(), Call{Method: http.MethodGet, Path: "/network", Out: &st}); err != nil {
			if n.Merged || IsProblem(err, http.StatusServiceUnavailable, "ha.standby") {
				continue // the standby of a formed pair: its model is node a's
			}
			return stepErr("easydns.unreachable", n.Node, "%s: GET /network: %v", title(n.Node), err)
		}
		n.Interfaces = Interfaces(st.Model)
		live := ReadNetwork(st.Model).Over(st.Links)
		na := a.Node(n.Node)
		na.Management = n.Address
		fill(&na.TransitInterface, live.TransitInterface)
		fill(&na.Transit, live.Transit)
		fill(&na.Loopback, live.Loopback)
		if r.rec.Mode == "pair" {
			fill(&na.Link, SuggestLink(na.Loopback))
		}
		a.set(na)
		if n.Node == "a" {
			var ps DNSPlanState
			if err := c.Do(r.ctx(), Call{Method: http.MethodGet, Path: "/dns/plan", Out: &ps}); err == nil {
				pa, pr := PlanFloating(ps.Plan)
				fill(&a.Auth, pa)
				fill(&a.Recursive, pr)
				if r.rec.Mode == "pair" {
					fill(&a.Zone, PlanNSZone(ps.Plan))
				}
			}
			fill(&a.Auth, live.Auth)
			fill(&a.Recursive, live.Recursive)
		}
	}
	if f, err := r.s.d.Core.Facts(r.ctx()); err == nil {
		if r.rec.Mode == "pair" {
			fill(&a.UpstreamRID, f.UpstreamRID)
			fill(&a.Zone, PreferredZone(f.Zones))
		}
	}
	slices.SortFunc(a.Nodes, func(x, y NodeAddress) int { return strings.Compare(x.Node, y.Node) })
	r.save()
	if m := missing(r.rec); len(m) > 0 {
		r.rec.Confirmed = false
		return &pause{Code: "easydns.addresses_needed", Detail: "give the missing addresses: " + strings.Join(m, ", ")}
	}
	if !r.rec.Confirmed {
		return &pause{Code: "easydns.confirm_addresses", Detail: "confirm the addresses read from the EasyDNS nodes and the core"}
	}
	if err := validate(r.rec); err != nil {
		return err
	}
	r.note("addresses confirmed")
	return nil
}

func fill(dst *string, v string) {
	if *dst == "" {
		*dst = v
	}
}

func hostOf(cidr string) string {
	if p, err := netip.ParsePrefix(cidr); err == nil {
		return p.Addr().String()
	}
	return cidr
}

// ------------------------------------------------------------- b: network

// network gives node a its L3 model: preview first, apply only when it
// changes anything, confirm before the deadline. Node b's network is never
// pushed: the join replicates node a's.
func (r *run) network() error {
	if r.rec.Mode == "pair" {
		if ok, _ := r.formed(); ok {
			r.rec.Pairing.Formed = true
			r.note("the EasyDNS pair is formed: its network was set before the join and the pair keeps it")
			return nil
		}
	}
	c, err := r.client("a")
	if err != nil {
		return err
	}
	var st NetworkState
	if err := c.Do(r.ctx(), Call{Method: http.MethodGet, Path: "/network", Out: &st}); err != nil {
		return stepErr("easydns.network", "a", "EasyDNS A: GET /network: %v", err)
	}
	if p := st.Pending; p != nil && p.ID != "" {
		if p.ID != r.rec.Network.TxID {
			return stepErr("easydns.network_pending", "a", "EasyDNS A has another network change waiting for confirmation (%s): confirm or revert it there, then retry", p.ID)
		}
		r.note("EasyDNS A: confirming the network change %s", p.ID)
		return r.confirmNetwork(c, p.ID, p.Deadline)
	}
	na := r.rec.Addresses.Node("a")
	res, err := BuildNetwork(st.Model, NodeNet{TransitInterface: na.TransitInterface, Transit: na.Transit, Loopback: na.Loopback},
		[]FloatingAddr{{Interface: AuthInterface, Address: r.rec.Addresses.Auth}, {Interface: RecursiveInterface, Address: r.rec.Addresses.Recursive}})
	if err != nil {
		return &Error{Status: 422, Code: "easydns.invalid", Node: "a", Detail: err.Error()}
	}
	r.rec.Network.AuthInterface, r.rec.Network.RecursiveInterface = res.Floating[0].Interface, res.Floating[1].Interface
	pair := r.rec.Mode == "pair"
	q := url.Values{}
	if pair {
		q.Set("pair", "true")
	}
	var pv NetworkPreview
	if err := c.Do(r.ctx(), Call{Method: http.MethodPost, Path: "/network/preview", Query: q, In: res.Model, Out: &pv}); err != nil {
		return stepErr("easydns.network", "a", "EasyDNS A: network preview: %v", err)
	}
	if len(pv.Problems) > 0 {
		return &Error{Status: 422, Code: "easydns.network_problems", Node: "a", Detail: "EasyDNS A refuses the network model: " + strings.Join(pv.Problems, "; ")}
	}
	if !pv.Changed {
		r.rec.Network.Outcome = "unchanged"
		r.note("EasyDNS A's network already has the L3 model (nothing to apply)")
		return nil
	}
	body := map[string]any{"model": res.Model, "acknowledge": true, "timeout_sec": 180, "for_pair": pair}
	var tx NetworkTx
	if err := c.Do(r.ctx(), Call{Method: http.MethodPost, Path: "/network/apply", In: body, Out: &tx}); err != nil {
		return stepErr("easydns.network", "a", "EasyDNS A: network apply: %v", err)
	}
	r.rec.Network.TxID = tx.ID
	r.note("EasyDNS A: network change %s applied (%d warnings acknowledged); confirming", tx.ID, len(pv.Warnings))
	return r.confirmNetwork(c, tx.ID, tx.Deadline)
}

// confirmNetwork keeps a pending network change before its deadline.
func (r *run) confirmNetwork(c *Client, id, deadline string) error {
	if err := r.s.confirmTx(r.ctx(), c, id, deadline, "a"); err != nil {
		return err
	}
	r.rec.Network.Outcome = "applied"
	r.note("EasyDNS A: network change %s confirmed", id)
	return nil
}

// confirmTx confirms a pending network change on node before its
// deadline, and reads the transactions when a confirm is refused (it may
// have been kept already, or reverted).
func (s *Service) confirmTx(ctx context.Context, c *Client, id, deadline, node string) error {
	end := s.now().Add(170 * time.Second)
	if d, err := time.Parse(time.RFC3339, deadline); err == nil {
		end = d.Add(-10 * time.Second)
	}
	who := title(node)
	var last error
	for {
		var tx NetworkTx
		err := c.Do(ctx, Call{Method: http.MethodPost, Path: "/network/transactions/" + url.PathEscape(id) + "/confirm", Out: &tx})
		if err == nil {
			return nil
		}
		last = err
		if !IsTransport(err) {
			var list []NetworkTx
			if lerr := c.Do(ctx, Call{Method: http.MethodGet, Path: "/network/transactions", Out: &list}); lerr == nil {
				for _, t := range list {
					if t.ID != id {
						continue
					}
					switch t.Status {
					case "committed":
						return nil
					case "pending":
					default:
						return stepErr("easydns.network_reverted", node, "%s reverted the network change %s (%s): %s", who, id, t.Status, strings.Join(append(t.Errors, t.Reason), " "))
					}
				}
			}
		}
		if s.now().After(end) {
			return stepErr("easydns.network_unconfirmed", node, "%s: the network change %s could not be confirmed before its deadline: %v", who, id, last)
		}
		t := time.NewTimer(s.d.Poll)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
}

// ------------------------------------------------------------- c: pair

func identity(na NodeAddress) *HAPairIdentity {
	return &HAPairIdentity{Management: na.Management, Transit: hostOf(na.Transit), Loopback: na.Loopback, Link: na.Link}
}

// pairUp forms the EasyDNS pair: prerequisites, the offer on node b, the
// session on node a, its confirmation, then follows GET /ha/pairing until
// the pair is formed.
func (r *run) pairUp() error {
	if ok, _ := r.formed(); ok {
		r.rec.Pairing.Formed, r.rec.Pairing.Phase = true, "done"
		r.note("the EasyDNS pair is formed")
		return nil
	}
	r.rec.Pairing.Formed = false
	ca, err := r.client("a")
	if err != nil {
		return err
	}
	var pg HAPairing
	if err := ca.Do(r.ctx(), Call{Method: http.MethodGet, Path: "/ha/pairing", Out: &pg}); err != nil {
		return stepErr("easydns.pairing", "a", "EasyDNS A: GET /ha/pairing: %v", err)
	}
	if s := pg.Session; s != nil {
		switch s.Phase {
		case "running", "done":
			r.note("EasyDNS A: a pairing is %s; following it", s.Phase)
			return r.followPairing(ca)
		case "failed":
			return r.retryPairing(ca, s)
		case "checked":
			if err := blocking(s.Checks); err != nil {
				return err
			}
			return r.confirmPairing(ca)
		}
	}
	if err := r.prerequisites(ca); err != nil {
		return err
	}
	cb, err := r.client("b")
	if err != nil {
		return err
	}
	var offer HAOffer
	if err := cb.Do(r.ctx(), Call{Method: http.MethodPost, Path: "/ha/pairing/offer", Out: &offer}); err != nil {
		return stepErr("easydns.pairing", "b", "EasyDNS B: join code: %v", err)
	}
	r.secret("join code", offer.Code)
	b := r.rec.node("b")
	if fp, err := ownerclaim.NormFingerprint(offer.Fingerprint); err != nil || fp != b.Fingerprint {
		return stepErr("easydns.fingerprint", "b", "EasyDNS B's join offer names another certificate (%s) than its owner code (%s)", shortFP(offer.Fingerprint), shortFP(b.Fingerprint))
	}
	a := r.rec.Addresses
	start := HAPairStart{Mode: "pair", PeerAddress: b.Address, Fingerprint: b.Fingerprint, Code: offer.Code, UpstreamRID: a.UpstreamRID,
		Own: identity(a.Node("a")), Peer: identity(a.Node("b"))}
	var sess HAPairSession
	if err := ca.Do(r.ctx(), Call{Method: http.MethodPost, Path: "/ha/pairing/session", In: start, Out: &sess}); err != nil {
		return stepErr("easydns.pairing", "a", "EasyDNS A: pairing session: %v", err)
	}
	r.rec.Pairing.Phase, r.rec.Pairing.Checks = sess.Phase, sess.Checks
	r.note("EasyDNS A: the pairing checks ran (%d checks)", len(sess.Checks))
	if err := blocking(sess.Checks); err != nil {
		return err
	}
	return r.confirmPairing(ca)
}

func blocking(checks []HACheck) error {
	var bad []string
	for _, c := range checks {
		if !c.OK && !c.Warning {
			bad = append(bad, c.Name+": "+c.Detail)
		}
	}
	if len(bad) > 0 {
		return &Error{Status: 409, Code: "easydns.pairing_checks", Node: "a", Detail: "the EasyDNS pairing checks failed: " + strings.Join(bad, "; ")}
	}
	return nil
}

// prerequisites waits until node a is ready to pair and node b ready to
// join (OSPF needs a minute after a network change).
func (r *run) prerequisites(ca *Client) error {
	cb, err := r.client("b")
	if err != nil {
		return err
	}
	end := r.s.now().Add(r.s.d.PrereqWait)
	for {
		var pa, pb HAPrerequisites
		qa := url.Values{"upstream_rid": {r.rec.Addresses.UpstreamRID}}
		errA := ca.Do(r.ctx(), Call{Method: http.MethodGet, Path: "/ha/prerequisites", Query: qa, Out: &pa})
		var errB error
		if errA == nil {
			ti := pa.Network.TransitInterface
			if ti == "" {
				ti = r.rec.Addresses.Node("a").TransitInterface
			}
			qb := url.Values{"transit_interface": {ti}, "version": {pa.Version}}
			errB = cb.Do(r.ctx(), Call{Method: http.MethodGet, Path: "/ha/prerequisites", Query: qb, Out: &pb})
		}
		if errA == nil && errB == nil && pa.ReadyToPair && pb.ReadyToJoin {
			r.note("EasyDNS A is ready to pair and EasyDNS B ready to join")
			return nil
		}
		why := []string{}
		switch {
		case errA != nil:
			why = append(why, "EasyDNS A: "+errA.Error())
		case errB != nil:
			why = append(why, "EasyDNS B: "+errB.Error())
		default:
			why = append(why, failing("EasyDNS A", pa.Checks, "pair")...)
			why = append(why, failing("EasyDNS B", pb.Checks, "join")...)
		}
		if r.s.now().After(end) {
			return &Error{Status: 409, Code: "easydns.prerequisites", Detail: "the EasyDNS nodes are not ready to pair: " + strings.Join(why, "; ")}
		}
		r.note("waiting for the pairing prerequisites: %s", strings.Join(why, "; "))
		if err := r.sleep(r.s.d.Poll); err != nil {
			return err
		}
	}
}

func failing(who string, checks []HAPrereq, need string) []string {
	var out []string
	for _, c := range checks {
		if !c.OK && (len(c.NeededFor) == 0 || slices.Contains(c.NeededFor, need)) {
			out = append(out, who+": "+c.Name+" ("+c.Detail+")")
		}
	}
	return out
}

func (r *run) confirmPairing(ca *Client) error {
	var sess HAPairSession
	if err := ca.Do(r.ctx(), Call{Method: http.MethodPost, Path: "/ha/pairing/session/confirm", Out: &sess}); err != nil {
		return stepErr("easydns.pairing", "a", "EasyDNS A: confirm the pairing: %v", err)
	}
	r.note("EasyDNS A: pairing confirmed; it runs in the background")
	return r.followPairing(ca)
}

func (r *run) retryPairing(ca *Client, s *HAPairSession) error {
	if r.rec.Pairing.Retries >= 3 {
		return stepErr("easydns.pairing_failed", "a", "the EasyDNS pairing failed (%s, stage %s): %s", s.Phase, s.Stage, s.Error)
	}
	r.rec.Pairing.Retries++
	r.note("EasyDNS A: the pairing failed at %s (%s): retrying from that stage", s.Stage, s.Error)
	var sess HAPairSession
	if err := ca.Do(r.ctx(), Call{Method: http.MethodPost, Path: "/ha/pairing/session/retry", Out: &sess}); err != nil {
		return stepErr("easydns.pairing", "a", "EasyDNS A: retry the pairing: %v", err)
	}
	return r.followPairing(ca)
}

func steps(p *Progress) []ProgressStep {
	if p == nil {
		return nil
	}
	return p.Steps
}

// followPairing mirrors GET /ha/pairing until the session is done, then
// waits for both nodes' roles to agree.
func (r *run) followPairing(ca *Client) error {
	end := r.s.now().Add(r.s.d.PairWait)
	for {
		var pg HAPairing
		err := ca.Do(r.ctx(), Call{Method: http.MethodGet, Path: "/ha/pairing", Out: &pg})
		if err == nil && pg.Session != nil {
			s := pg.Session
			pr := &r.rec.Pairing
			pr.Phase, pr.Stage, pr.Error, pr.Local, pr.Remote = s.Phase, s.Stage, s.Error, steps(s.Local), steps(s.Remote)
			if len(s.Checks) > 0 {
				pr.Checks = s.Checks
			}
			switch s.Phase {
			case "done":
				return r.waitFormed()
			case "failed":
				return r.retryPairing(ca, s)
			case "cancelled":
				return stepErr("easydns.pairing_failed", "a", "the EasyDNS pairing was cancelled on EasyDNS A")
			}
			r.note("pairing EasyDNS A and B: %s, stage %s", s.Phase, s.Stage)
		} else if ok, _ := r.formed(); ok {
			return r.waitFormed()
		}
		if r.s.now().After(end) {
			return stepErr("easydns.pairing_timeout", "a", "the EasyDNS pairing did not finish in %s", r.s.d.PairWait)
		}
		if err := r.sleep(r.s.d.Poll); err != nil {
			return err
		}
	}
}

func (r *run) waitFormed() error {
	end := r.s.now().Add(3 * time.Minute)
	for {
		ok, roles := r.formed()
		if ok {
			r.rec.Pairing.Formed, r.rec.Pairing.Phase = true, "done"
			act := "a"
			if b := roles["b"]; b != nil && b.Role == "active" {
				act = "b"
			}
			r.note("the EasyDNS pair is formed: node %s active", strings.ToUpper(act))
			return nil
		}
		if r.s.now().After(end) {
			return stepErr("easydns.pairing_timeout", "", "the EasyDNS pairing finished but the nodes' roles do not agree (one active, one standby)")
		}
		if err := r.sleep(r.s.d.Poll); err != nil {
			return err
		}
	}
}

// ------------------------------------------------------------- token

// switchToken checks that the pair takes token A (node a's database won
// the join, so node b's token B is gone) and drops token B.
func (r *run) switchToken() error {
	a, b := r.rec.node("a"), r.rec.node("b")
	p, err := r.pair()
	if err != nil {
		return err
	}
	var st OwnerStatus
	if err := p.Do(r.ctx(), Call{Method: http.MethodGet, Path: "/owner", Out: &st}); err != nil {
		if IsProblem(err, http.StatusUnauthorized, "") {
			return stepErr("easydns.token_refused", "a", "the EasyDNS pair refuses EasyDNS A's owner token (%v): if it was released on the node, release here and adopt again with new codes", err)
		}
		return stepErr("easydns.unreachable", "", "the EasyDNS pair: GET /owner: %v", err)
	}
	if !st.Owned || st.Owner == nil || st.Owner.TokenPrefix != a.TokenPrefix {
		return stepErr("easydns.token_refused", "a", "the EasyDNS pair does not show EasyDNS A's owner token as its owner")
	}
	if a.InstanceID != "" && st.InstanceID != a.InstanceID {
		return stepErr("easydns.token_refused", "a", "the EasyDNS pair reports instance %s, not EasyDNS A's %s", st.InstanceID, a.InstanceID)
	}
	if b != nil && !b.Merged {
		r.dropToken(b)
		b.Merged, b.InstanceID = true, a.InstanceID
	}
	r.note("the EasyDNS pair (node %s active) takes EasyDNS A's token; EasyDNS B's own token is dropped", strings.ToUpper(p.Current()))
	return nil
}

// ------------------------------------------------------------- d: source

// source registers the core as an EasyDNS source (policy auto) and widens
// the EasyDNS link token's allowed sources to every EasyDNS node.
func (r *run) source() error {
	p, err := r.pair()
	if err != nil {
		return err
	}
	find := func() (*Source, error) {
		var sl SourceList
		if err := p.Do(r.ctx(), Call{Method: http.MethodGet, Path: "/sources", Out: &sl}); err != nil {
			return nil, err
		}
		for i := range sl.Sources {
			if sl.Sources[i].InstanceID == r.self.InstanceID {
				return &sl.Sources[i], nil
			}
		}
		return nil, nil
	}
	src, err := find()
	if err != nil {
		return stepErr("easydns.sources", "", "EasyDNS: GET /sources: %v", err)
	}
	active, err := r.s.d.Link.Active(r.ctx())
	if err != nil {
		return err
	}
	if src != nil && src.State != "unlinked" && src.State != "error" && active {
		r.rec.Source.ID, r.rec.Source.State = src.ID, src.State
		r.note("this core is EasyDNS source %s (%s)", src.ID, src.State)
	} else {
		if src != nil {
			r.note("EasyDNS has a stale source for this core (%s): removing it", src.State)
			if err := p.Do(r.ctx(), Call{Method: http.MethodDelete, Path: "/sources/" + url.PathEscape(src.ID)}); err != nil && !IsProblem(err, http.StatusNotFound, "") {
				return stepErr("easydns.sources", "", "EasyDNS: remove the stale source: %v", err)
			}
		}
		if active {
			r.note("the core's EasyDNS link has no source on EasyDNS: ending it here first")
			if err := r.s.d.Link.Unlink(r.ctx(), r.actor); err != nil {
				return err
			}
		}
		f, err := r.s.d.Core.Facts(r.ctx())
		if err != nil {
			return err
		}
		pl, err := r.s.d.Link.Mint(r.ctx(), f.LinkHost, r.actor)
		if err != nil {
			return fmt.Errorf("the EasyDNS pairing link: %w", err)
		}
		r.secret("pairing link", pl)
		var sv Source
		err = p.Do(r.ctx(), Call{Method: http.MethodPost, Path: "/sources/pair", In: PairSource{Link: pl, Policy: "auto"}, Out: &sv})
		if IsProblem(err, http.StatusConflict, "sources.already_paired") {
			s2, ferr := find()
			if ferr != nil || s2 == nil {
				return stepErr("easydns.sources", "", "EasyDNS says this core is already a source but does not list it")
			}
			sv, err = *s2, nil
		}
		if err != nil {
			return stepErr("easydns.source_pair", "", "EasyDNS could not pair with this core at %s: %v", f.LinkHost, err)
		}
		r.rec.Source.ID, r.rec.Source.State = sv.ID, sv.State
		r.note("this core is now EasyDNS source %s (policy auto)", sv.ID)
	}
	cur, err := r.s.d.Link.AllowedSources(r.ctx())
	if err != nil {
		return err
	}
	want := slices.Clone(cur)
	for _, n := range r.rec.Nodes {
		na := r.rec.Addresses.Node(n.Node)
		for _, a := range []string{n.Address, hostOf(na.Transit), na.Loopback} {
			if ip, err := netip.ParseAddr(a); err == nil {
				if p := netip.PrefixFrom(ip, ip.BitLen()).String(); !slices.Contains(want, p) {
					want = append(want, p)
				}
			}
		}
	}
	if !slices.Equal(want, cur) {
		if err := r.s.d.Link.SetAllowedSources(r.ctx(), want, r.actor); err != nil {
			return fmt.Errorf("widening the EasyDNS link token's allowed sources: %w", err)
		}
		r.note("the EasyDNS link token works from %s", strings.Join(want, ", "))
	}
	r.rec.Source.AllowedSources = want
	return nil
}

// ------------------------------------------------------------- e: DNS

type planProblem struct {
	Field    string `json:"field"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

func problems(raw []json.RawMessage) (errs, warns []string) {
	for _, b := range raw {
		var p planProblem
		if json.Unmarshal(b, &p) != nil {
			continue
		}
		msg := p.Message
		if p.Field != "" {
			msg = p.Field + ": " + msg
		}
		if p.Severity == "warning" || p.Severity == "info" {
			warns = append(warns, msg)
		} else {
			errs = append(errs, msg)
		}
	}
	return errs, warns
}

// dnsServer is what the core sets in EasyDNS's DNS plan.
func (r *run) dnsServer() (DNSServer, error) {
	f, err := r.s.d.Core.Facts(r.ctx())
	if err != nil {
		return DNSServer{}, err
	}
	a := r.rec.Addresses
	authIf, recIf := r.rec.Network.AuthInterface, r.rec.Network.RecursiveInterface
	if authIf == "" {
		authIf = AuthInterface
	}
	if recIf == "" {
		recIf = RecursiveInterface
	}
	d := DNSServer{Pair: r.rec.Mode == "pair", Zone: a.Zone, Loopback: a.Node("a").Loopback,
		Auth: a.Auth, AuthService: ServiceOf(authIf), Recursive: a.Recursive, RecursiveService: ServiceOf(recIf)}
	for _, n := range r.rec.Nodes {
		na := a.Node(n.Node)
		for _, x := range []string{n.Address, hostOf(na.Transit), na.Loopback} {
			if x != "" {
				d.NodeAddresses = appendOnce(d.NodeAddresses, x)
			}
		}
	}
	for _, p := range f.UEPools {
		if pf, err := netip.ParsePrefix(p); err == nil {
			d.AllowRecursion = appendOnce(d.AllowRecursion, pf.Masked().String())
		}
	}
	for _, x := range f.Addresses {
		if ip, err := netip.ParseAddr(hostOf(x)); err == nil {
			d.AllowRecursion = appendOnce(d.AllowRecursion, netip.PrefixFrom(ip, ip.BitLen()).String())
		}
	}
	return d, nil
}

func appendOnce(l []string, v string) []string {
	if slices.Contains(l, v) {
		return l
	}
	return append(l, v)
}

// dns sets EasyDNS's listeners, name servers and recursion, previews and
// deploys, and follows the deploy job.
func (r *run) dns() error {
	p, err := r.pair()
	if err != nil {
		return err
	}
	d, err := r.dnsServer()
	if err != nil {
		return err
	}
	for attempt := 0; attempt < 4; attempt++ {
		var st DNSPlanState
		var h http.Header
		if err := p.Do(r.ctx(), Call{Method: http.MethodGet, Path: "/dns/plan", Out: &st, RespHeader: &h}); err != nil {
			return stepErr("easydns.dns", "", "EasyDNS: GET /dns/plan: %v", err)
		}
		plan, changed, err := BuildDNSPlan(st.Plan, d)
		if err != nil {
			return err
		}
		if !changed && st.Deployed && !st.Pending && SameServer(st.Plan, st.Applied) {
			r.rec.DNS.Changed = false
			r.note("EasyDNS's DNS plan already has the core's listeners, name servers and recursion")
			return nil
		}
		r.rec.DNS.Changed = true
		if changed {
			hdr := http.Header{}
			if et := h.Get("ETag"); et != "" {
				hdr.Set("If-Match", et)
			}
			err := p.Do(r.ctx(), Call{Method: http.MethodPut, Path: "/dns/plan", Header: hdr, In: json.RawMessage(plan)})
			if IsProblem(err, http.StatusPreconditionFailed, "") {
				r.note("EasyDNS's DNS plan changed meanwhile: reading it again")
				continue
			}
			if err != nil {
				return stepErr("easydns.dns", "", "EasyDNS: save the DNS plan: %v", err)
			}
		}
		var pv DNSPreview
		if err := p.Do(r.ctx(), Call{Method: http.MethodPost, Path: "/dns/plan/preview", In: map[string]any{"plan": json.RawMessage(plan)}, Out: &pv}); err != nil {
			return stepErr("easydns.dns", "", "EasyDNS: DNS preview: %v", err)
		}
		if errs, _ := problems(pv.Problems); len(errs) > 0 {
			return &Error{Status: 422, Code: "easydns.dns_problems", Detail: "EasyDNS refuses the DNS plan: " + strings.Join(errs, "; ")}
		}
		var dep DNSDeploy
		err = p.Do(r.ctx(), Call{Method: http.MethodPost, Path: "/dns/plan/deploy", In: map[string]any{"expect": pv.Expect}, Out: &dep})
		switch {
		case IsProblem(err, http.StatusConflict, "dns.stale"):
			r.note("EasyDNS's DNS plan changed after the preview: again")
			continue
		case IsProblem(err, http.StatusConflict, "dns.busy"):
			r.note("EasyDNS is deploying: waiting")
			if err := r.sleep(5 * time.Second); err != nil {
				return err
			}
			continue
		case err != nil:
			return stepErr("easydns.dns", "", "EasyDNS: deploy: %v", err)
		}
		r.rec.DNS.JobID, r.rec.DNS.Status = dep.JobID, "running"
		r.note("EasyDNS: deploying (job %d)", dep.JobID)
		return r.followDeploy(p, dep.JobID)
	}
	return stepErr("easydns.dns", "", "EasyDNS's DNS plan kept changing: retry")
}

func (r *run) followDeploy(p *Pair, id int64) error {
	end := r.s.now().Add(r.s.d.DeployWait)
	for {
		var j Job
		err := p.Do(r.ctx(), Call{Method: http.MethodGet, Path: fmt.Sprintf("/jobs/%d", id), Query: url.Values{"wait": {"30"}}, Out: &j, Wait: 30 * time.Second})
		if err == nil {
			r.rec.DNS.Status = j.Status
			switch j.Status {
			case "succeeded":
				r.note("EasyDNS: the DNS deploy succeeded (job %d)", id)
				return nil
			case "failed", "partial", "rolled_back":
				return stepErr("easydns.deploy_failed", "", "EasyDNS's DNS deploy %s (job %d): %s", j.Status, id, j.Error)
			}
		}
		if r.s.now().After(end) {
			return stepErr("easydns.deploy_timeout", "", "EasyDNS's DNS deploy (job %d) did not finish in %s", id, r.s.d.DeployWait)
		}
		if err := r.sleep(r.s.d.Poll); err != nil {
			return err
		}
	}
}

// ------------------------------------------------------------- verify

// verify waits until EasyDNS serves the core's names: the source is
// linked and in step, the deploy is loaded, the pair's standby serves the
// version in force, and every name server answers the core's names.
func (r *run) verify() error {
	end := r.s.now().Add(r.s.d.VerifyWait)
	for {
		checks := r.checks()
		now := r.s.now()
		ok := !slices.ContainsFunc(checks, func(c Check) bool { return !c.OK })
		r.rec.Verify = VerifyRec{At: &now, OK: ok, Checks: checks}
		if ok {
			r.note("verified: %d checks passed", len(checks))
			return nil
		}
		var bad []string
		for _, c := range checks {
			if !c.OK {
				bad = append(bad, c.Name+" ("+c.Detail+")")
			}
		}
		if now.After(end) {
			return &Error{Status: 409, Code: "easydns.verify_failed", Detail: "EasyDNS is not verified: " + strings.Join(bad, "; ")}
		}
		r.note("verifying: waiting for %s", strings.Join(bad, "; "))
		if err := r.sleep(2 * r.s.d.Poll); err != nil {
			return err
		}
	}
}

// nameServers are the addresses the core's names are looked up at.
func (r *run) nameServers() [][2]string {
	a := r.rec.Addresses
	out := [][2]string{}
	if r.rec.Mode == "pair" {
		ns1, ns2 := NSNames(a.Zone)
		out = append(out, [2]string{strings.TrimSuffix(ns1, "."), a.Node("a").Loopback}, [2]string{strings.TrimSuffix(ns2, "."), a.Node("b").Loopback})
	} else {
		out = append(out, [2]string{"node loopback", a.Node("a").Loopback})
	}
	return append(out, [2]string{"authoritative floating", a.Auth})
}

func (r *run) checks() []Check {
	ctx := r.ctx()
	var out []Check
	p, err := r.pair()
	if err != nil {
		return []Check{{Name: "easydns", Detail: err.Error()}}
	}
	// The source.
	c := Check{Name: "source"}
	var src Source
	if err := p.Do(ctx, Call{Method: http.MethodGet, Path: "/sources/" + url.PathEscape(r.rec.Source.ID), Out: &src}); err != nil {
		c.Detail = err.Error()
	} else {
		r.rec.Source.State = src.State
		switch {
		case src.State != "linked":
			c.Detail = "state " + src.State + lastErr(src.LastError)
		case src.Held:
			c.Detail = "a change is held (" + src.HeldReason + ")"
		case src.AcceptedRevision != src.Revision:
			c.Detail = fmt.Sprintf("revision %d accepted, %d current", src.AcceptedRevision, src.Revision)
		case src.Conflicts > 0:
			c.Detail = fmt.Sprintf("%d conflicts", src.Conflicts)
		case r.self.Paired && !src.HA:
			c.Detail = "EasyDNS does not see this core as a pair yet"
		case r.self.Paired && slices.ContainsFunc(src.Nodes, func(n SourceNode) bool { return n.PinState != "verified" }):
			c.Detail = "a core node's certificate pin is not verified yet"
		default:
			c.OK, c.Detail = true, fmt.Sprintf("linked, revision %d, %d zones, %d records", src.Revision, src.Zones, src.Records)
		}
	}
	out = append(out, c)
	// The deploy.
	c = Check{Name: "dns_status"}
	var ds DNSStatus
	if err := p.Do(ctx, Call{Method: http.MethodGet, Path: "/dns/status", Out: &ds}); err != nil {
		c.Detail = err.Error()
	} else {
		bad := ""
		for _, z := range ds.Zones {
			// A signed or dynamic zone's live serial runs ahead of the
			// planned one (inline signing, updates): behind is not loaded.
			if !z.Loaded || !serialAtLeast(z.LiveSerial, z.Serial) {
				bad = fmt.Sprintf("zone %s: loaded %t, serial %d, live %d", z.Zone, z.Loaded, z.Serial, z.LiveSerial)
				break
			}
		}
		switch {
		case !ds.Deployed:
			c.Detail = "not deployed"
		case ds.Pending:
			c.Detail = "a deploy is pending"
		case !ds.Named.Active:
			c.Detail = "named is not running"
		case bad != "":
			c.Detail = bad
		default:
			c.OK, c.Detail = true, fmt.Sprintf("%d zones loaded", len(ds.Zones))
		}
	}
	out = append(out, c)
	// The pair.
	if r.rec.Mode == "pair" {
		c = Check{Name: "pair"}
		var hs HAStatusBody
		if err := p.Do(ctx, Call{Method: http.MethodGet, Path: "/ha/status", Out: &hs}); err != nil {
			c.Detail = err.Error()
		} else {
			pr := hs.Pair
			switch {
			case !hs.Paired:
				c.Detail = "not paired"
			case pr == nil:
				c.Detail = "no pair deploy state yet"
			case pr.Degraded:
				c.Detail = "degraded: " + pr.ReasonCode + " " + pr.Reason
			case pr.Standby == nil || pr.Standby.State != "done":
				c.Detail = "the standby has not rendered yet"
			case pr.Standby.Version != pr.Version:
				c.Detail = fmt.Sprintf("the standby serves version %d, the active %d", pr.Standby.Version, pr.Version)
			case !hs.Status.Peer.CaughtUp:
				c.Detail = "the standby is not caught up"
			case !hs.Status.Peer.IdentityOK:
				c.Detail = "the standby's identity does not match"
			case !sameSerials(pr.Zones, pr.Standby.Zones):
				c.Detail = "the standby's zone serials differ"
			default:
				c.OK, c.Detail = true, fmt.Sprintf("version %d on both nodes", pr.Version)
			}
		}
		out = append(out, c)
	}
	// Lookups at every name server.
	names, err := r.s.d.Link.Names(ctx)
	if err != nil || len(names) == 0 {
		return append(out, Check{Name: "lookup", OK: true, Detail: "the core has no record to look up yet (no deployment)"})
	}
	n := names[0]
	for _, ns := range r.nameServers() {
		c := Check{Name: "lookup " + ns[0]}
		var lr LookupResult
		err := p.Do(ctx, Call{Method: http.MethodPost, Path: "/dns/lookup", In: Lookup{Name: n.Name, Type: n.Type, Server: ns[1], NoRec: true}, Out: &lr})
		switch {
		case err != nil:
			c.Detail = err.Error()
		case lr.Error != "":
			c.Detail = ns[1] + ": " + lr.Error
		case !slices.ContainsFunc(lr.Answer, func(a struct {
			Name string `json:"name"`
			Type string `json:"type"`
			Data string `json:"data"`
		}) bool {
			return strings.EqualFold(strings.TrimSuffix(a.Data, "."), strings.TrimSuffix(n.Data, "."))
		}):
			c.Detail = fmt.Sprintf("%s %s at %s: %s, not %s", n.Name, n.Type, ns[1], lr.Status, n.Data)
		default:
			c.OK, c.Detail = true, fmt.Sprintf("%s %s at %s: %s", n.Name, n.Type, ns[1], n.Data)
		}
		out = append(out, c)
	}
	return out
}

func lastErr(s string) string {
	if s == "" {
		return ""
	}
	return ": " + s
}

// sameSerials: every zone the standby reports is at least the active
// node's planned serial. A signed or dynamic zone the standby holds by
// transfer reports its live serial, which runs ahead of the plan's.
func sameSerials(a, b []HAZoneSerial) bool {
	m := map[string]int64{}
	for _, z := range a {
		m[z.Zone+"|"+z.View] = z.Serial
	}
	for _, z := range b {
		if s, ok := m[z.Zone+"|"+z.View]; ok && !serialAtLeast(z.Serial, s) {
			return false
		}
	}
	return true
}

// serialAtLeast compares SOA serials in RFC 1982 arithmetic: x == y or x
// is after y.
func serialAtLeast(x, y int64) bool {
	d := uint32(x) - uint32(y)
	return d < 1<<31
}

// ------------------------------------------------------------- g: release

// release unpairs the core as a source (unless kept) and releases the
// ownership of every node; EasyDNS keeps its settings and runs on its own.
func (r *run) release() error {
	r.step = StepRelease
	st := r.stepRec()
	now := r.s.now()
	if st != nil {
		st.State, st.Started, st.Finished = SRunning, &now, nil
	}
	err := r.doRelease()
	end := r.s.now()
	if st != nil {
		st.Finished = &end
	}
	if err != nil {
		if st != nil {
			st.State, st.Detail = SFailed, err.Error()
		}
		code := "easydns.failed"
		var e *Error
		if errors.As(err, &e) {
			code = e.Code
		}
		r.rec.State = StateFailed
		r.rec.LastError = &StepError{Step: StepRelease, Code: code, Detail: err.Error(), At: end}
		r.save()
		return err
	}
	if st != nil {
		st.State = SDone
	}
	r.rec.State, r.rec.LastError = StateReleased, nil
	r.save()
	r.s.clearLive()
	return nil
}

func (r *run) doRelease() error {
	ctx := r.ctx()
	formed := r.rec.Mode == "pair" && r.rec.Pairing.Formed
	if r.rec.Source.ID != "" && r.rec.Source.State != "kept" {
		if p, err := r.pair(); err == nil {
			err := p.Do(ctx, Call{Method: http.MethodDelete, Path: "/sources/" + url.PathEscape(r.rec.Source.ID)})
			switch {
			case err == nil, IsProblem(err, http.StatusNotFound, ""):
				r.note("EasyDNS no longer serves this core as a source")
			case IsProblem(err, http.StatusUnauthorized, ""):
				r.note("EasyDNS refuses the owner token (released on the node?): the source stays there")
			default:
				return stepErr("easydns.sources", "", "EasyDNS: remove the source: %v", err)
			}
		}
		if active, err := r.s.d.Link.Active(ctx); err == nil && active {
			_ = r.s.d.Link.Unlink(ctx, r.actor)
		}
		r.rec.Source.ID, r.rec.Source.State = "", ""
		r.save()
	}
	released := func(err error) bool {
		return err == nil || IsProblem(err, http.StatusNotFound, "owner.not_owned") || IsProblem(err, http.StatusUnauthorized, "")
	}
	if formed {
		p, err := r.pair()
		if err == nil {
			err = p.Do(ctx, Call{Method: http.MethodPost, Path: "/owner/release"})
		}
		if !released(err) {
			return stepErr("easydns.release", "", "the EasyDNS pair: release: %v", err)
		}
		r.note("the EasyDNS pair is released: it runs on its own with every setting kept")
	} else {
		for i := range r.rec.Nodes {
			n := &r.rec.Nodes[i]
			if !n.Claimed || n.Merged {
				continue
			}
			c, err := NewClient(r.s.d.Dial, n.Endpoint(), r.token(n))
			if err == nil {
				err = c.Do(ctx, Call{Method: http.MethodPost, Path: "/owner/release"})
			}
			if !released(err) {
				return stepErr("easydns.release", n.Node, "%s: release: %v", title(n.Node), err)
			}
			r.note("%s is released", title(n.Node))
		}
	}
	for i := range r.rec.Nodes {
		n := &r.rec.Nodes[i]
		r.dropToken(n)
		n.Claimed = false
	}
	_ = r.s.d.Secrets.Delete(ctx, "easydns.owner.a")
	_ = r.s.d.Secrets.Delete(ctx, "easydns.owner.b")
	return nil
}
