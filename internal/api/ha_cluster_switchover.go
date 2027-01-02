package api

// Switching any pair of the cluster over from any product's HA diagram. The
// core is the hub: it owns the cluster, so POST /ha/cluster/switchover here
// dispatches by pair, and EasyIMS and EasyDNS send whatever they do not
// switch themselves to the core over their link (POST
// /link/cluster-switchover). Every hop is authenticated and audited
// (ha.cluster_switchover), the user's ha.write is checked where the request
// starts, and the request names the node to make active: the pair's active
// node checks that it is its standby, heard, eligible and caught up.
//
//	core: this node's own HA controller;
//	dns:  the EasyDNS pair this core owns (its owner token, pinned TLS);
//	ims:  the linked EasyIMS pair, through the link: its active node posts
//	      its pair state every 3 s (link token, pinned TLS) and takes the
//	      switchover the core holds for it from the answer, then posts the
//	      result (POST /link/switchover-result); nothing new to provision;
//	epdg: the ePDG controller's signed POST /ha/switchover on its public role
//	      port, under the switchover key the ePDG pair derives from its pair
//	      key and the operator gives the core once (PUT
//	      /ha/cluster/epdg/switchover-key; ha_cluster_epdg_switch.go);
//	agw:  the Wi-Fi gateway (EasyAGW) the same way, under its own pair's
//	      switchover key (PUT /ha/cluster/agw/switchover-key).

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyCore-HA/ha"
	"github.com/Easy5GCore/EasyCore-HA/hactl"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/cluster"
	"github.com/Easy5GCore/EasyOpen5GS/internal/easydns"
	"github.com/Easy5GCore/EasyOpen5GS/internal/link"
)

// switchoverCode is the problem code of every refused cluster switchover.
const switchoverCode = "ha.cluster_switchover"

// switchoverAction is the audit action of every hop.
const switchoverAction = "ha.cluster_switchover"

// linkSwitchWindow is how far a linked peer's issued_at may be from this
// core's clock; its nonce is kept linkNonceKeep.
const (
	linkSwitchWindow = 2 * time.Minute
	linkNonceKeep    = 10 * time.Minute
)

// imsSwitchPickup and imsSwitchWait time a switchover of the EasyIMS pair.
// EasyIMS answers when its HA controller has ACCEPTED the switchover (the
// release has started), not when the peer has promoted, so the wait covers
// delivery and acceptance only:
//   - pickup: the active node posts its pair state every 3 s and a post can
//     take up to 5 s itself, so a healthy node takes the command within 8 s;
//     10 s leaves 2 s of margin, after which the command is no longer given;
//   - wait: pickup (10 s) + the node's own run (its 8 s switch timeout) + its
//     result post (2 tries of 4 s with a 1 s pause, 9 s) = 27 s worst case,
//     so 30 s is the ceiling. A normal switchover answers within about 4 s.
//
// They are variables so tests can shorten them.
var (
	imsSwitchWait   = 30 * time.Second
	imsSwitchPickup = 10 * time.Second
)

// imsStartedReason is what an accepted switchover says when EasyIMS gave no
// reason of its own, like the other pairs' answers.
const imsStartedReason = "releasing; the peer promotes when it sees the release"

// ClusterSwitchoverInput is POST /ha/cluster/switchover.
type ClusterSwitchoverInput struct {
	Body struct {
		Pair string `json:"pair" enum:"core,ims,epdg,dns,agw" doc:"The pair to switch over: core, ims (EasyIMS), epdg, dns (EasyDNS) or agw (the Wi-Fi gateway, EasyAGW)"`
		Node string `json:"node" enum:"a,b" doc:"The node to make active: it must be the pair's standby, heard, eligible and caught up"`
	}
}

// LinkClusterSwitchoverInput is POST /link/cluster-switchover: a linked
// EasyIMS or EasyDNS passes on a switchover its user asked for.
type LinkClusterSwitchoverInput struct {
	Body struct {
		Pair string `json:"pair" enum:"core,ims,epdg,dns,agw" doc:"The pair to switch over"`
		Node string `json:"node" enum:"a,b" doc:"The node to make active"`
		User string `json:"user" minLength:"1" maxLength:"128" doc:"The user signed in on the peer who asked (the peer checked their ha.write)"`
		Host string `json:"host" maxLength:"128" doc:"The peer node's host name, for the audit log"`
		// Nonce and IssuedAt make each request one-off.
		Nonce    string    `json:"nonce" pattern:"^[0-9a-f]{32,64}$" doc:"16 to 32 random bytes, hex: a request is taken once"`
		IssuedAt time.Time `json:"issued_at" doc:"When the peer sent it: refused when more than 2 minutes from the core's clock"`
	}
}

// IMSSwitchCommand is the switchover the core holds for the EasyIMS pair,
// in the answer to its active node's POST /link/pair-state.
type IMSSwitchCommand struct {
	ID        string `json:"id" doc:"The command's ID (hex): EasyIMS posts its result with it and runs it once"`
	Pair      string `json:"pair" enum:"ims" doc:"Always ims"`
	Node      string `json:"node" enum:"a,b" doc:"The EasyIMS node to make active"`
	User      string `json:"user" doc:"Who asked"`
	Origin    string `json:"origin" doc:"The product and host the request started on"`
	ExpiresIn int    `json:"expires_in_s" doc:"Seconds left to run it; a command taken later is dropped"`
}

// LinkPairStateAnswer is the answer to POST /link/pair-state.
type LinkPairStateAnswer struct {
	Switchover *IMSSwitchCommand `json:"switchover,omitempty" required:"false" doc:"A switchover of the EasyIMS pair the core holds for this node (EasyIMS that sent X-EasyCore-Features: switchover only)"`
}

// LinkSwitchoverResultInput is POST /link/switchover-result.
type LinkSwitchoverResultInput struct {
	Body struct {
		ID       string `json:"id" pattern:"^[0-9a-f]{32}$" doc:"The command's ID"`
		Accepted bool   `json:"accepted" doc:"The switchover started"`
		Code     string `json:"code" enum:"started,already_active,not_active,refused,error" doc:"started; already_active (the target was active); not_active (this EasyIMS node is not active); refused (the target cannot take over: the reason says why); error (the controller did not answer)"`
		Reason   string `json:"reason" maxLength:"512" doc:"Why, in words"`
	}
}

// switchReq is a switchover as it travels.
type switchReq struct {
	Pair, Node string
	// User and Origin are who asked and where ("EasyIMS ims-a").
	User, Origin string
}

func switchErr(status int, format string, a ...any) *ProblemDetails {
	return problem(status, switchoverCode, fmt.Sprintf(format, a...))
}

func nodeName(id string) string { return "Node " + strings.ToUpper(id) }

func thisHost() string {
	h, _ := os.Hostname()
	return h
}

// ------------------------------------------------------------ dispatch

// clusterSwitchover switches req.Pair so that req.Node is active. The pair's
// entry of the cluster model answers "already active" and the obvious
// refusals; the pair's active node checks again.
func (s *Server) clusterSwitchover(ctx context.Context, req switchReq) (*HASwitchoverResult, string, error) {
	var p cluster.Pair
	switch req.Pair {
	case cluster.KindCore:
		p = s.clusterCore(ctx)
	case cluster.KindIMS:
		p = s.clusterIMS(ctx)
	case cluster.KindEPDG:
		p = s.clusterEPDG(ctx)
	case cluster.KindDNS:
		p = s.clusterDNS(ctx)
	case cluster.KindAGW:
		p = s.clusterAGW(ctx)
	default:
		return nil, "", switchErr(http.StatusUnprocessableEntity, "unknown pair %q: core, ims, epdg, dns or agw", req.Pair)
	}
	if req.Node != "a" && req.Node != "b" {
		return nil, "", switchErr(http.StatusUnprocessableEntity, "unknown node %q: a or b", req.Node)
	}
	if p.State == "absent" {
		return nil, "", switchErr(http.StatusNotFound, "the %s pair is not part of this stack", p.Product)
	}
	if p.Active == req.Node {
		return &HASwitchoverResult{Accepted: false, Reason: "already active"}, "none", nil
	}
	if sw := s.switchFor(ctx, p); !sw.Available {
		return nil, "", switchErr(http.StatusConflict, "the %s pair cannot be switched from this core: %s", p.Product, sw.Reason)
	}
	if !slices.ContainsFunc(p.Nodes, func(n cluster.Node) bool { return n.ID == req.Node }) {
		return nil, "", switchErr(http.StatusUnprocessableEntity, "the %s pair has no %s", p.Product, nodeName(req.Node))
	}
	switch req.Pair {
	case cluster.KindCore:
		r, err := s.switchCore(ctx, req)
		return r, "local", err
	case cluster.KindDNS:
		r, err := s.switchDNS(ctx, req)
		return r, "easydns owner", err
	case cluster.KindIMS:
		r, err := s.switchIMS(ctx, req)
		return r, "easyims link", err
	case cluster.KindAGW:
		r, err := s.switchAGW(ctx, req)
		return r, "agw signed", err
	default:
		r, err := s.switchEPDG(ctx, req)
		return r, "epdg signed", err
	}
}

// peerNotReady is why the active node's peer cannot be made active ("" when
// it can), from the active node's own status.
func peerNotReady(st ha.Status, target string) string {
	p, n := st.Peer, nodeName(target)
	switch {
	case st.Action != nil:
		return "an action is in progress on the active node (" + st.Action.Kind + "); try again"
	case p.Lost:
		return n + " is not heard by the active node: it cannot take over"
	case p.Role != ha.RoleStandby:
		return n + " is " + orUnknown(string(p.Role)) + ", not standby"
	case !p.Eligible:
		return n + " is not eligible to take over (health, routing or data)"
	case !p.CaughtUp:
		return n + " has not caught up with the active node's databases"
	}
	return ""
}

// switchCore switches this core's own pair: the request reaches the active
// node only (the standby serves no signed-in API).
func (s *Server) switchCore(ctx context.Context, req switchReq) (*HASwitchoverResult, error) {
	mode, err := s.d.HA.Mode()
	if err != nil || !mode.Paired {
		return nil, switchErr(http.StatusConflict, "this core is a single node: there is nothing to switch")
	}
	st, fresh, err := s.d.HA.ReadStatus()
	if err != nil || !fresh {
		return nil, switchErr(http.StatusServiceUnavailable, "this node's HA controller is not publishing its status")
	}
	self := string(mode.Node.ID)
	if st.Role != ha.RoleActive {
		return nil, switchErr(http.StatusServiceUnavailable, "this core node (%s) is %s, not active: switch from the active node", nodeName(self), st.Role)
	}
	if req.Node == self {
		return &HASwitchoverResult{Accepted: false, Reason: "already active"}, nil
	}
	if why := peerNotReady(st, req.Node); why != "" {
		return nil, switchErr(http.StatusConflict, "%s", why)
	}
	res, err := s.d.HA.Switchover(ctx)
	if err != nil {
		if errors.Is(err, hactl.ErrNoController) {
			return nil, switchErr(http.StatusServiceUnavailable, "the HA controller is not running on this node (easyopen5gs-ha.service)")
		}
		return nil, switchErr(http.StatusBadGateway, "the HA controller: %v", err)
	}
	if !res.Accepted {
		return nil, switchErr(http.StatusConflict, "the HA controller refused: %s", res.Reason)
	}
	return &HASwitchoverResult{Accepted: true, Reason: res.Reason}, nil
}

// switchDNS switches the EasyDNS pair this core owns.
func (s *Server) switchDNS(ctx context.Context, req switchReq) (*HASwitchoverResult, error) {
	if s.d.EasyDNS == nil {
		return nil, switchErr(http.StatusConflict, "this core owns no EasyDNS server")
	}
	res, err := s.d.EasyDNS.ClusterSwitchover(ctx, req.Node, easydns.SwitchOrigin{Product: originProduct(req.Origin), Host: originHost(req.Origin), User: req.User,
		Via: "EasyOpen5GS " + thisHost()})
	if err != nil {
		var e *easydns.Error
		if errors.As(err, &e) {
			return nil, switchErr(e.Status, "%s", e.Detail)
		}
		return nil, switchErr(http.StatusBadGateway, "EasyDNS: %v", err)
	}
	return &HASwitchoverResult{Accepted: res.Accepted, Reason: res.Reason}, nil
}

// originProduct and originHost split an origin ("EasyIMS ims-a").
func originProduct(origin string) string {
	p, _, _ := strings.Cut(origin, " ")
	return p
}

func originHost(origin string) string {
	_, h, _ := strings.Cut(origin, " ")
	return h
}

// ------------------------------------------------------------ EasyIMS

// imsSwitchResult is EasyIMS's answer to a command.
type imsSwitchResult struct {
	Accepted     bool
	Code, Reason string
}

// imsCommand is a switchover waiting for the EasyIMS pair.
type imsCommand struct {
	linkID  string
	cmd     IMSSwitchCommand
	expires time.Time // no node takes it after this
	taken   bool
	done    chan imsSwitchResult
}

// imsMailbox holds at most one switchover for the EasyIMS pair.
type imsMailbox struct {
	mu  sync.Mutex
	cur *imsCommand
}

// offer puts c in the mailbox; false while another one waits.
func (m *imsMailbox) offer(c *imsCommand, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cur != nil && (m.cur.taken || now.Before(m.cur.expires)) {
		return false
	}
	m.cur = c
	return true
}

// take hands the waiting command of linkID to its active EasyIMS node, once.
func (m *imsMailbox) take(linkID string, now time.Time) *IMSSwitchCommand {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.cur
	if c == nil || c.taken || c.linkID != linkID || !now.Before(c.expires) {
		return nil
	}
	c.taken = true
	out := c.cmd
	out.ExpiresIn = max(1, int(c.expires.Sub(now).Seconds()))
	return &out
}

// answer delivers EasyIMS's result; false for an unknown or finished command.
func (m *imsMailbox) answer(linkID, id string, r imsSwitchResult) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.cur
	if c == nil || c.linkID != linkID || c.cmd.ID != id || !c.taken {
		return false
	}
	m.cur = nil
	c.done <- r
	return true
}

// withdraw drops c (the core stopped waiting); it reports whether EasyIMS
// had taken it.
func (m *imsMailbox) withdraw(c *imsCommand) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cur == c {
		m.cur = nil
	}
	return c.taken
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// switchIMS hands the switchover to the EasyIMS pair's active node over the
// link and waits for its answer.
func (s *Server) switchIMS(ctx context.Context, req switchReq) (*HASwitchoverResult, error) {
	if s.d.Link == nil {
		return nil, switchErr(http.StatusConflict, "this core has no EasyIMS link")
	}
	l, err := s.d.Link.ActiveLink(ctx, link.PeerEasyIMS)
	if err != nil || l == nil {
		return nil, switchErr(http.StatusConflict, "no EasyIMS is linked to this core")
	}
	if !livePairs.canSwitch(l.ID) {
		return nil, switchErr(http.StatusConflict, "EasyIMS's active node does not take switchovers over the link (it does not post its pair state live, or it is an older EasyIMS)")
	}
	now := time.Now()
	c := &imsCommand{linkID: l.ID, expires: now.Add(imsSwitchPickup), done: make(chan imsSwitchResult, 1),
		cmd: IMSSwitchCommand{ID: randomHex(16), Pair: cluster.KindIMS, Node: req.Node, User: req.User, Origin: req.Origin}}
	if !s.imsSwitch.offer(c, now) {
		return nil, switchErr(http.StatusConflict, "another switchover of the EasyIMS pair is in progress; try again in a few seconds")
	}
	wait := time.NewTimer(imsSwitchWait)
	defer wait.Stop()
	select {
	case r := <-c.done:
		switch r.Code {
		case "started":
			reason := r.Reason
			if reason == "" {
				reason = imsStartedReason
			}
			return &HASwitchoverResult{Accepted: true, Reason: reason}, nil
		case "already_active":
			return &HASwitchoverResult{Accepted: false, Reason: "already active"}, nil
		case "error":
			return nil, switchErr(http.StatusBadGateway, "EasyIMS: %s", r.Reason)
		}
		return nil, switchErr(http.StatusConflict, "EasyIMS refused: %s", r.Reason)
	case <-wait.C:
	case <-ctx.Done():
	}
	if s.imsSwitch.withdraw(c) {
		return nil, switchErr(http.StatusGatewayTimeout, "EasyIMS took the switchover but did not confirm that it started within %s: check its HA page", imsSwitchWait)
	}
	return nil, switchErr(http.StatusGatewayTimeout, "EasyIMS's active node did not pick up the switchover within %s (it posts its pair state every 3 s): is it running and linked?", imsSwitchPickup)
}

// ------------------------------------------------------------ availability

// switchFor is whether this core can switch p over now.
func (s *Server) switchFor(ctx context.Context, p cluster.Pair) cluster.Switch {
	if p.State == "absent" {
		return cluster.NoSwitch(cluster.SwitchAbsent)
	}
	switch p.Kind {
	case cluster.KindCore:
		mode, err := s.d.HA.Mode()
		if err != nil || !mode.Paired {
			return cluster.NoSwitch(cluster.SwitchSingle)
		}
		st, fresh, err := s.d.HA.ReadStatus()
		switch {
		case err != nil || !fresh:
			return cluster.NoSwitch("HA Controller Not Answering")
		case st.Isolated:
			return cluster.NoSwitch("Active Node Isolated From Its Routers")
		case mode.Standby():
			return cluster.NoSwitch(cluster.SwitchStandby)
		}
	case cluster.KindIMS:
		if !p.Paired {
			return cluster.NoSwitch(cluster.SwitchSingle)
		}
		if s.d.Link == nil {
			return cluster.NoSwitch("EasyIMS Not Linked")
		}
		l, err := s.d.Link.ActiveLink(ctx, link.PeerEasyIMS)
		if err != nil || l == nil {
			return cluster.NoSwitch("EasyIMS Not Linked")
		}
		if !livePairs.fresh(l.ID) {
			return cluster.NoSwitch("EasyIMS Pair State Not Live")
		}
		if !livePairs.canSwitch(l.ID) {
			return cluster.NoSwitch("EasyIMS Too Old To Switch")
		}
	case cluster.KindEPDG:
		return s.epdgSwitch(ctx, p)
	case cluster.KindAGW:
		return s.agwSwitch(ctx, p)
	case cluster.KindDNS:
		if p.Source != "owner" {
			return cluster.NoSwitch("EasyDNS Not Owned By This Core")
		}
		// EasyManager owning EasyDNS (p.Owner set) does not stop this core: as the delegate it still switches the pair
		// over, an operation EasyDNS's delegate scope allows, so Make Active works from this diagram too.
		if !p.Paired {
			return cluster.NoSwitch(cluster.SwitchSingle)
		}
		if !slices.ContainsFunc(p.Nodes, func(n cluster.Node) bool { return n.Answering != nil && *n.Answering }) {
			return cluster.NoSwitch("EasyDNS Not Answering")
		}
	}
	return cluster.CanSwitch()
}

// annotateSwitch sets every pair's switch for this node.
func (s *Server) annotateSwitch(ctx context.Context, m *cluster.Model) {
	for i := range m.Pairs {
		m.Pairs[i].Switch = s.switchFor(ctx, m.Pairs[i])
	}
}

// noSwitchHere marks every pair as not switchable from this node (the
// standby: it serves no signed-in API).
func noSwitchHere(m *cluster.Model, reason string) {
	for i := range m.Pairs {
		m.Pairs[i].Switch = cluster.NoSwitch(reason)
	}
}

// ------------------------------------------------------------ replay guard

// nonceSet remembers the nonces of the link's switchover requests.
type nonceSet struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

// add reports false for a nonce already used (within keep).
func (n *nonceSet) add(nonce string, now time.Time, keep time.Duration) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.seen == nil {
		n.seen = map[string]time.Time{}
	}
	for k, until := range n.seen {
		if now.After(until) {
			delete(n.seen, k)
		}
	}
	if _, ok := n.seen[nonce]; ok || len(n.seen) >= 4096 {
		return false
	}
	n.seen[nonce] = now.Add(keep)
	return true
}

// ------------------------------------------------------------ operations

func (s *Server) auditSwitch(ctx context.Context, req switchReq, hop string, res *HASwitchoverResult, err error) {
	d := map[string]any{"pair": req.Pair, "node": req.Node, "user": req.User, "origin": req.Origin, "hop": hop}
	if res != nil {
		d["accepted"], d["reason"] = res.Accepted, res.Reason
	}
	s.auditWrite(ctx, audit.Entry{Action: switchoverAction, TargetType: "ha", TargetID: req.Pair + "/" + req.Node, Result: resultOf(err), Error: errText(err), Details: d})
}

func (s *Server) registerClusterSwitchover() {
	type swOut struct{ Body HASwitchoverResult }
	huma.Register(s.api, huma.Operation{OperationID: "switchoverHACluster", Method: http.MethodPost, Path: "/ha/cluster/switchover", Tags: []string{"high-availability"},
		Summary: "Make a node of any pair of the cluster active",
		Description: "Switches the named pair (core, ims, epdg, dns or agw) over so that the named node becomes active: the pair's active node checks that the node is its " +
			"standby, heard, eligible and caught up, and releases; the standby promotes. The core reaches each pair itself: its own HA controller, the EasyDNS pair it owns " +
			"(owner token), the linked EasyIMS pair (its active node takes the switchover with its next pair-state post), the ePDG pair and the Wi-Fi gateway pair " +
			"(a signed call under each pair's switchover key, PUT /ha/cluster/epdg/switchover-key and PUT /ha/cluster/agw/switchover-key). GET /ha/cluster says per pair whether this core can (switch.available). The node already active " +
			"answers 200 with accepted false and the reason \"already active\"; any other refusal is a problem with the code ha.cluster_switchover that says why. " +
			"Audited as ha.cluster_switchover. Needs ha.write (admin role only)."},
		func(ctx context.Context, in *ClusterSwitchoverInput) (*swOut, error) {
			p, err := require(ctx, auth.PermHAWrite)
			if err != nil {
				return nil, err
			}
			req := switchReq{Pair: in.Body.Pair, Node: in.Body.Node, User: p.Username, Origin: "EasyOpen5GS " + thisHost()}
			res, hop, err := s.clusterSwitchover(ctx, req)
			s.auditSwitch(ctx, req, hop, res, err)
			if err != nil {
				return nil, err
			}
			return &swOut{Body: *res}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "postLinkClusterSwitchover", Method: http.MethodPost, Path: "/link/cluster-switchover", Tags: linkTags,
		MaxBodyBytes: 4 << 10,
		Summary:      "A linked EasyIMS or EasyDNS passes on a cluster switchover",
		Description: "Link token (EasyIMS or EasyDNS). The peer's user asked to make a node of a pair active on the peer's HA diagram and the peer checked their " +
			"ha.write; the core runs it as POST /ha/cluster/switchover does and answers the same way. Each request is taken once: its nonce is kept 10 minutes and " +
			"issued_at must be within 2 minutes of the core's clock. Audited as ha.cluster_switchover with the peer's user and host."},
		func(ctx context.Context, in *LinkClusterSwitchoverInput) (*swOut, error) {
			l, err := s.linkPeer(ctx)
			if err != nil {
				return nil, err
			}
			b := in.Body
			req := switchReq{Pair: b.Pair, Node: b.Node, User: clipText(b.User), Origin: peerProduct(l.Peer.Kind) + " " + orText(clipText(b.Host), l.Peer.Name)}
			now := time.Now()
			if d := now.Sub(b.IssuedAt); d > linkSwitchWindow || d < -linkSwitchWindow {
				err := switchErr(http.StatusConflict, "the request was issued %s from this core's clock (more than %s): check both clocks", d.Round(time.Second), linkSwitchWindow)
				s.auditSwitch(ctx, req, "link", nil, err)
				return nil, err
			}
			if !s.linkNonces.add(b.Nonce, now, linkNonceKeep) {
				err := switchErr(http.StatusConflict, "this request was already taken (nonce used): send a new one")
				s.auditSwitch(ctx, req, "link", nil, err)
				return nil, err
			}
			res, hop, err := s.clusterSwitchover(ctx, req)
			s.auditSwitch(ctx, req, hop, res, err)
			if err != nil {
				return nil, err
			}
			return &swOut{Body: *res}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "postLinkSwitchoverResult", Method: http.MethodPost, Path: "/link/switchover-result", Tags: linkTags,
		DefaultStatus: http.StatusNoContent, MaxBodyBytes: 4 << 10,
		Summary: "EasyIMS's answer to a switchover the core handed it",
		Description: "EasyIMS link token. The active EasyIMS node ran the switchover it took from the answer to its POST /link/pair-state (or refused it) and " +
			"posts the result with the command's ID as soon as the switchover is accepted (the release has started), not when the peer has promoted; the core then answers the user. 404 for an unknown or finished command (a result posted twice is answered 404 the second time)."},
		func(ctx context.Context, in *LinkSwitchoverResultInput) (*struct{}, error) {
			l, err := s.imsPeer(ctx)
			if err != nil {
				return nil, err
			}
			b := in.Body
			if !s.imsSwitch.answer(l.ID, b.ID, imsSwitchResult{Accepted: b.Accepted, Code: b.Code, Reason: clipText(b.Reason)}) {
				return nil, problem(http.StatusNotFound, switchoverCode, "no switchover with this ID is waiting for an answer")
			}
			return nil, nil
		})
}

// clipText keeps a peer's words printable and short.
func clipText(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if len(s) > 128 {
		s = s[:128]
	}
	return s
}

// peerProduct names a link's peer kind.
func peerProduct(kind string) string {
	if kind == link.PeerEasyDNS {
		return "EasyDNS"
	}
	return "EasyIMS"
}

func orText(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
