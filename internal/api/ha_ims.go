package api

// The linked EasyIMS on the High availability page: its BGP session to each
// node of the pair, and when and where it last called the link API.
//
// Each node reports its own FRR view of the EasyIMS peer. The standby has no
// database and no sign-in, so the active node asks it for a signed report
// (GET /ha/ims-report, MAC under a key derived from the pair key) and puts
// both nodes' sessions in GET /ha/ims.

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/haendpoint"
	"github.com/Easy5GCore/EasyOpen5GS/internal/link"
)

// HAIMSNeighbor is one BGP session of a node, as its FRR reports it.
type HAIMSNeighbor struct {
	Address    string `json:"address"`
	RemoteAS   uint32 `json:"remote_as"`
	State      string `json:"state" doc:"Established, Active, Connect, OpenSent, OpenConfirm or Idle"`
	UpSeconds  int64  `json:"up_seconds" doc:"Seconds the session has been up (0 when it is not Established)"`
	Sent       int    `json:"sent" doc:"Prefixes this node announces to the neighbor"`
	Received   int    `json:"received" doc:"Prefixes the neighbor announces to this node"`
	ResetCause string `json:"reset_cause,omitempty" required:"false" doc:"Why the session last went down, as FRR reports it"`
}

// HAIMSReport is what one node sees of its BGP sessions (the signed answer
// of GET /ha/ims-report).
type HAIMSReport struct {
	Node       string            `json:"node" doc:"The reporting node: a or b"`
	At         time.Time         `json:"at" doc:"When the node read FRR"`
	Neighbors  []HAIMSNeighbor   `json:"neighbors"`
	Interfaces *HANodeInterfaces `json:"interfaces,omitempty" required:"false" doc:"The node's own interface names (older nodes do not send them)"`
	Error      string            `json:"error,omitempty" required:"false" doc:"Why the node could not read its sessions (FRR or BGP not running)"`
}

// HANodeInterfaces names a node's interfaces by role: the pair drawing
// labels its wires with them. Each node reports its own (the nodes may
// differ); "" when the node has none.
type HANodeInterfaces struct {
	Transit    string `json:"transit,omitempty" required:"false" doc:"The L3 transit interface to the upstream router (OSPF)"`
	Management string `json:"management,omitempty" required:"false" doc:"The interface holding the management address"`
	Link       string `json:"link,omitempty" required:"false" doc:"The WireGuard pair-link interface (ha0)"`
	BGP        string `json:"bgp,omitempty" required:"false" doc:"The BGP loopback interface EasyIMS peers with"`
}

// nodeInterfaces finds a node's interfaces by role from its identity: each
// by the address it holds (the BGP loopback by name when its address is
// not found), the transit as the identity names it.
func nodeInterfaces(n *agentapi.HANode) *HANodeInterfaces {
	if n == nil {
		return nil
	}
	holding := func(addr string) string {
		if addr == "" {
			return ""
		}
		for _, l := range n.Interfaces {
			if slices.Contains(l.Addresses, addr) {
				return l.Name
			}
		}
		return ""
	}
	out := &HANodeInterfaces{Transit: n.TransitInterface, Management: holding(n.Self.Management), Link: holding(n.Self.Link)}
	if out.Transit == "" {
		out.Transit = holding(n.Self.Transit)
	}
	if out.BGP = holding(n.Self.Loopback); out.BGP == "" {
		for _, l := range n.Interfaces {
			if l.Name == "dummy-bgp" {
				out.BGP = l.Name
			}
		}
	}
	if *out == (HANodeInterfaces{}) {
		return nil
	}
	return out
}

// HAIMSReportSigned is the report with its MAC.
type HAIMSReportSigned haendpoint.Signed

// reportMaxAge is how old a peer's report may be to be shown.
const reportMaxAge = 2 * time.Minute

// LocalReport reads this node's BGP sessions.
func (e *Endpoints) LocalReport(ctx context.Context) (HAIMSReport, error) {
	mode, err := e.HA.Mode()
	if err != nil || !mode.Paired {
		return HAIMSReport{}, errEndpointNotPaired
	}
	r := HAIMSReport{Node: string(mode.Node.ID), At: time.Now().UTC(), Neighbors: []HAIMSNeighbor{}}
	if e.Node != nil {
		if n, err := e.Node(ctx); err == nil {
			r.Interfaces = nodeInterfaces(n)
		}
	}
	if e.BGP == nil {
		r.Error = "this node cannot read FRR"
		return r, nil
	}
	ns, err := e.BGP(ctx)
	if err != nil {
		r.Error = err.Error()
		return r, nil
	}
	for _, n := range ns {
		r.Neighbors = append(r.Neighbors, HAIMSNeighbor{Address: n.Address, RemoteAS: n.RemoteAS, State: n.State,
			UpSeconds: n.UpMs / 1000, Sent: n.Sent, Received: n.Received, ResetCause: n.LastReset})
	}
	return r, nil
}

// SignedReport is LocalReport with its MAC, for the peer.
func (e *Endpoints) SignedReport(ctx context.Context) (haendpoint.Signed, error) {
	r, err := e.LocalReport(ctx)
	if err != nil {
		return haendpoint.Signed{}, err
	}
	key, err := e.endpointKey(ctx)
	if err != nil {
		return haendpoint.Signed{}, err
	}
	return haendpoint.SignReport(key, r)
}

// PeerReport asks the peer for its report (kept for 5 s, so a page that
// polls does not call the peer on every refresh).
func (e *Endpoints) PeerReport(ctx context.Context) (HAIMSReport, error) {
	e.rmu.Lock()
	if time.Since(e.peerAt) < 5*time.Second {
		r, err := e.peerRep, e.peerErr
		e.rmu.Unlock()
		if r != nil {
			return *r, err
		}
		return HAIMSReport{}, err
	}
	e.rmu.Unlock()
	base, node, ok := e.peerBase(ctx)
	if !ok {
		return HAIMSReport{}, errEndpointNotPaired
	}
	key, err := e.endpointKey(ctx)
	var rep HAIMSReport
	if err == nil {
		fetch := e.FetchReport
		if fetch == nil {
			fetch = haendpoint.FetchReport
		}
		err = fetch(ctx, base, key, &rep)
		if errors.Is(err, haendpoint.ErrMAC) {
			e.mu.Lock()
			e.key = nil
			e.mu.Unlock()
		}
	}
	if err == nil && rep.Node != node {
		err = errors.New("the answer is not the peer's")
	}
	if err == nil && time.Since(rep.At) > reportMaxAge {
		err = errors.New("the peer's report is stale")
	}
	e.rmu.Lock()
	defer e.rmu.Unlock()
	e.peerAt, e.peerErr = time.Now(), err
	if err != nil {
		e.peerRep = nil
		return HAIMSReport{}, err
	}
	e.peerRep = &rep
	return rep, nil
}

// HAIMSSession is one node's BGP session with EasyIMS.
type HAIMSSession struct {
	State     string `json:"state" doc:"Established, Active, Connect, OpenSent, OpenConfirm or Idle"`
	UpSeconds int64  `json:"up_seconds"`
	Sent      int    `json:"sent" doc:"Prefixes this node announces to EasyIMS: the UE pools on the active node, none on the standby"`
	Received  int    `json:"received" doc:"Prefixes EasyIMS announces to this node"`
	Cause     string `json:"cause,omitempty" required:"false" doc:"Why the session last went down"`
}

// HAIMSNode is one node's view.
type HAIMSNode struct {
	Node     string        `json:"node" enum:"a,b"`
	Local    bool          `json:"local" doc:"The node that answered this request"`
	Reported bool          `json:"reported" doc:"False when the node could not be asked or could not read FRR: session is then absent and detail says why"`
	At       *time.Time    `json:"at,omitempty" required:"false" doc:"When the node read FRR"`
	Detail   string        `json:"detail,omitempty" required:"false"`
	Session  *HAIMSSession `json:"session,omitempty" required:"false" doc:"Absent when the node has no BGP neighbor for EasyIMS (or did not report)"`
	// Interfaces are the node's interface names, for the pair drawing.
	Interfaces *HANodeInterfaces `json:"interfaces,omitempty" required:"false" doc:"The node's interface names by role, as it reported them"`
	// Peers are the node's sessions with each EasyIMS node when EasyIMS is
	// itself a pair.
	Peers []HAIMSPeerSession `json:"peers,omitempty" required:"false" doc:"When EasyIMS is a pair: this node's session with each EasyIMS node, a first"`
}

// HAIMSLink is the paired EasyIMS.
type HAIMSLink struct {
	ID              string     `json:"id"`
	Name            string     `json:"name" doc:"EasyIMS's name (its host name)"`
	Version         string     `json:"version,omitempty" required:"false"`
	UIURL           string     `json:"ui_url,omitempty" required:"false"`
	PairedAt        time.Time  `json:"paired_at"`
	LastContactAt   *time.Time `json:"last_contact_at,omitempty" required:"false" doc:"When EasyIMS last called a link endpoint (manifest, heartbeat, subscribers...)"`
	LastContactNode string     `json:"last_contact_node,omitempty" required:"false" enum:",a,b" doc:"The core node that answered that call"`
	LastContactFrom string     `json:"last_contact_from,omitempty" required:"false" doc:"The address EasyIMS made that call from"`
	BGPAddress      string     `json:"bgp_address,omitempty" required:"false" doc:"EasyIMS's BGP address (its loopback): the neighbor both nodes peer with"`
	BGPAS           uint32     `json:"bgp_as,omitempty" required:"false"`
	BGPSource       string     `json:"bgp_source,omitempty" required:"false" enum:",link,heartbeat,plan" doc:"Where bgp_address comes from: link (the IMS manifest the link carries), heartbeat (an address EasyIMS reported that matches a neighbor of the core plan) or plan (the only BGP neighbor of the core plan)"`
	BGPCandidates   []string   `json:"bgp_candidates,omitempty" required:"false" doc:"When bgp_address is empty because several BGP neighbors of the core plan could be EasyIMS: their addresses"`
	Pair            *HAIMSPair `json:"pair,omitempty" required:"false" doc:"EasyIMS's own high-availability pair, as its last heartbeat reported it (absent for a single EasyIMS node)"`
}

// HAIMSBody is GET /ha/ims.
type HAIMSBody struct {
	Paired bool        `json:"paired" doc:"This node is one node of a pair"`
	Linked bool        `json:"linked" doc:"An EasyIMS is linked to this core"`
	Link   *HAIMSLink  `json:"link,omitempty" required:"false"`
	Nodes  []HAIMSNode `json:"nodes" doc:"Both nodes' sessions with EasyIMS, node a first (empty when not linked or not paired)"`
}

// sessionOf picks the EasyIMS neighbor out of a node's report.
func sessionOf(r HAIMSReport, address string) *HAIMSSession {
	if address == "" {
		return nil
	}
	i := slices.IndexFunc(r.Neighbors, func(n HAIMSNeighbor) bool { return n.Address == address })
	if i < 0 {
		return nil
	}
	n := r.Neighbors[i]
	return &HAIMSSession{State: n.State, UpSeconds: n.UpSeconds, Sent: n.Sent, Received: n.Received, Cause: n.ResetCause}
}

// nodeView turns a report (or the reason there is none) into a node's view.
func nodeView(node string, local bool, r *HAIMSReport, why error, address string, pair *HAIMSPair) HAIMSNode {
	v := HAIMSNode{Node: node, Local: local}
	if r != nil && why == nil {
		v.Interfaces = r.Interfaces
	}
	switch {
	case why != nil:
		v.Detail = "not reachable: " + why.Error()
	case r == nil:
		v.Detail = "no report"
	case r.Error != "":
		v.Detail, v.At = r.Error, &r.At
	default:
		v.Reported, v.At = true, &r.At
		v.Session = sessionOf(*r, address)
		if pair != nil {
			v.Peers = peerSessions(*r, pair)
		}
		if v.Session == nil {
			v.Detail = "this node has no BGP neighbor for EasyIMS"
		}
	}
	return v
}

// imsBGP is EasyIMS's BGP neighbor as the core knows it.
type imsBGP struct {
	Address    string
	AS         uint32
	Source     string
	Candidates []string
}

// reportedAddrs collects the IP addresses EasyIMS put in its heartbeat's bgp status.
func reportedAddrs(l *link.Link) []string {
	if l.LastHeartbeat == nil {
		return nil
	}
	var out []string
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			if a, err := netip.ParseAddr(x); err == nil {
				out = append(out, a.String())
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(l.LastHeartbeat.Status["bgp"])
	return out
}

// findIMSBGP finds the neighbor both nodes peer with: the link's IMS
// manifest first; else, in the core plan's BGP neighbors, the one EasyIMS
// reported an address for, else the only one. Several candidates and
// nothing to tell them apart: no address, the candidates listed.
func findIMSBGP(l *link.Link, site *core.Site) imsBGP {
	if m := l.Applied; m != nil && m.BGP.Address != "" {
		return imsBGP{Address: m.BGP.Address, AS: m.BGP.ASN, Source: "link"}
	}
	if m := l.Intent; m != nil && m.BGP.Address != "" {
		return imsBGP{Address: m.BGP.Address, AS: m.BGP.ASN, Source: "link"}
	}
	if site == nil {
		return imsBGP{}
	}
	s := site.Clone()
	core.Normalize(&s)
	b := core.EffectiveBGP(s)
	if b == nil || len(b.Neighbors) == 0 {
		return imsBGP{}
	}
	for _, r := range reportedAddrs(l) {
		for _, n := range b.Neighbors {
			if n.Address == r {
				return imsBGP{Address: n.Address, AS: n.RemoteASN, Source: "heartbeat"}
			}
		}
	}
	if len(b.Neighbors) == 1 {
		n := b.Neighbors[0]
		return imsBGP{Address: n.Address, AS: n.RemoteASN, Source: "plan"}
	}
	out := imsBGP{}
	for _, n := range b.Neighbors {
		out.Candidates = append(out.Candidates, n.Address)
	}
	return out
}

// linkOf describes the paired EasyIMS.
func linkOf(l *link.Link, site *core.Site) *HAIMSLink {
	out := &HAIMSLink{ID: l.ID, Name: l.Peer.Name, Version: l.Peer.Version, UIURL: l.Peer.UIURL, PairedAt: l.CreatedAt,
		LastContactAt: l.LastContactAt, LastContactNode: l.LastContactNode, LastContactFrom: l.LastContactFrom}
	f := findIMSBGP(l, site)
	out.BGPAddress, out.BGPAS, out.BGPSource, out.BGPCandidates = f.Address, f.AS, f.Source, f.Candidates
	out.Pair = imsPairOf(l)
	return out
}

// imsBody builds GET /ha/ims.
func (s *Server) imsBody(ctx context.Context) HAIMSBody {
	out := HAIMSBody{Nodes: []HAIMSNode{}}
	mode, err := s.d.HA.Mode()
	out.Paired = err == nil && mode.Paired
	if s.d.Link != nil {
		if l, err := s.activeLink(ctx, s.d.Link, link.PeerEasyIMS); err == nil && l != nil {
			var site *core.Site
			if s.d.Core != nil {
				if p, err := s.d.Core.Plans(ctx); err == nil && p != nil {
					site = p.Applied
				}
			}
			out.Linked, out.Link = true, linkOf(l, site)
		}
	}
	// The nodes' reports also carry their interface names, which the pair
	// drawing shows with or without a linked EasyIMS.
	if !out.Paired || s.d.Endpoints == nil {
		return out
	}
	local, lerr := s.d.Endpoints.LocalReport(ctx)
	peer, perr := s.d.Endpoints.PeerReport(ctx)
	self := string(mode.Node.ID)
	a := ""
	var pair *HAIMSPair
	if out.Link != nil {
		a, pair = out.Link.BGPAddress, out.Link.Pair
	}
	noAddr := ""
	if !out.Linked {
		noAddr = "no EasyIMS is linked"
	} else if a == "" && len(out.Link.BGPCandidates) > 1 {
		noAddr = "several BGP neighbors in the core plan could be EasyIMS (" + strings.Join(out.Link.BGPCandidates, ", ") + "): none is picked"
	}
	views := []HAIMSNode{nodeView(self, true, &local, lerr, a, pair), nodeView(string(mode.Node.Peer.ID), false, &peer, perr, a, pair)}
	if perr != nil {
		views[1] = nodeView(string(mode.Node.Peer.ID), false, nil, perr, a, pair)
	}
	slices.SortFunc(views, func(x, y HAIMSNode) int {
		switch {
		case x.Node < y.Node:
			return -1
		case x.Node > y.Node:
			return 1
		}
		return 0
	})
	if noAddr != "" {
		for i := range views {
			if views[i].Reported && views[i].Session == nil {
				views[i].Detail = noAddr
			}
		}
	}
	out.Nodes = views
	return out
}

func (s *Server) registerHAIMS() {
	huma.Register(s.api, huma.Operation{OperationID: "getHAIMS", Method: http.MethodGet, Path: "/ha/ims", Tags: []string{"high-availability"},
		Summary: "The linked EasyIMS: its BGP session to each node of the pair, and its last contact",
		Description: "Link identity, when it was paired, when EasyIMS last called the link API and which node answered, and each node's own " +
			"FRR view of its BGP session with EasyIMS (state, uptime, prefixes sent and received). The peer's view is read from its signed " +
			"report (GET /ha/ims-report). Needs ha.read."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body HAIMSBody }, error) {
			if _, err := require(ctx, auth.PermHARead); err != nil {
				return nil, err
			}
			return &struct{ Body HAIMSBody }{Body: s.imsBody(ctx)}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "getHAIMSReport", Method: http.MethodGet, Path: "/ha/ims-report", Tags: []string{"high-availability"},
		Summary: "This node's own view of its BGP sessions, signed for its peer (public)",
		Description: "Needs no sign-in; the standby serves it too. The BGP neighbors this node's FRR reports (address, AS, state, uptime, " +
			"prefixes), with a MAC under a key both nodes derive from the pair key. The active node reads its peer's report this way for " +
			"GET /ha/ims. A single node answers 404 ha.not_paired."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body HAIMSReportSigned }, error) {
			if s.d.Endpoints == nil {
				return nil, huma.NewError(http.StatusNotFound, "this node is not part of a high-availability pair")
			}
			r, err := s.d.Endpoints.SignedReport(ctx)
			if err != nil {
				status, _ := endpointProblem(err)
				return nil, huma.NewError(status, err.Error())
			}
			return &struct{ Body HAIMSReportSigned }{Body: HAIMSReportSigned(r)}, nil
		})
}

// standbyIMSReport serves GET /api/v1/ha/ims-report on the standby.
func (s *Server) standbyIMSReport(w http.ResponseWriter, req *http.Request, writeJSON func(http.ResponseWriter, any)) {
	if s.d.Endpoints == nil {
		writeProblem(w, problem(http.StatusNotFound, "ha.not_paired", errEndpointNotPaired.Error()))
		return
	}
	r, err := s.d.Endpoints.SignedReport(req.Context())
	if err != nil {
		status, code := endpointProblem(err)
		writeProblem(w, problem(status, code, err.Error()))
		return
	}
	writeJSON(w, r)
}
