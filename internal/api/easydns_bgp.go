package api

// BGP between the core and the EasyDNS servers it owns: the core's side as
// the EasyDNS adoption's bgp step needs it (its AS, the core nodes' BGP
// loopbacks, the UE pools to announce, the EasyDNS neighbors in the plan),
// the plan deployed with the EasyDNS neighbors (dns.bgp), the UE-source
// lookups, and GET /easydns/bgp: every core node's session with every
// EasyDNS node (this node's FRR, the other node's signed node report) and
// EasyDNS's own view (its sessions and its routes back to the pools).

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/easydns"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
	"github.com/Easy5GCore/EasyOpen5GS/internal/provision"
)

// BGP reads the core's side of the peering.
func (p easydnsPlan) BGP(ctx context.Context) (easydns.CoreBGP, error) {
	out := easydns.CoreBGP{ASN: core.DefaultCoreASN, Speakers: []easydns.BGPSpeaker{}, Pools: []string{}, Peers: []easydns.BGPPeer{}}
	pl, err := p.core.Plans(ctx)
	if err != nil {
		return out, err
	}
	if pl.Applied == nil {
		out.Why = "the core plan is not deployed"
		return out, nil
	}
	a := *pl.Applied
	if b := core.EffectiveBGP(a); b != nil {
		out.ASN = b.ASN
	}
	out.Pools = strsOrEmpty(core.EasyDNSPools(a))
	for _, n := range a.DNS.BGP {
		out.Peers = append(out.Peers, easydns.BGPPeer{Address: n.Address, ASN: n.RemoteASN, UpdateSource: n.UpdateSource, BFD: n.BFD, Multihop: n.Multihop})
	}
	out.Speakers, out.Why = p.speakers(a)
	return out, nil
}

// speakers are the core nodes' BGP loopbacks: both nodes' on a pair (their
// node.yaml), else the update source the plan's multihop neighbors use.
func (p easydnsPlan) speakers(a core.Site) ([]easydns.BGPSpeaker, string) {
	if p.ha != nil {
		if m, err := p.ha(); err == nil && m.Paired {
			l := []easydns.BGPSpeaker{{Node: string(m.Node.ID), Address: m.Node.Loopback.String()}, {Node: string(m.Node.Peer.ID), Address: m.Node.Peer.Loopback.String()}}
			slices.SortFunc(l, func(x, y easydns.BGPSpeaker) int { return strings.Compare(x.Node, y.Node) })
			return l, ""
		}
	}
	if b := core.EffectiveBGP(a); b != nil {
		for _, n := range b.Neighbors {
			if n.Multihop > 0 && n.UpdateSource != "" && !slices.Contains(core.DNSPeers(a), n.Address) {
				return []easydns.BGPSpeaker{{Address: n.UpdateSource}}, ""
			}
		}
	}
	for _, n := range a.DNS.BGP {
		if n.UpdateSource != "" {
			return []easydns.BGPSpeaker{{Address: n.UpdateSource}}, ""
		}
	}
	return []easydns.BGPSpeaker{}, "the core has no BGP loopback: give a multihop BGP neighbor (EasyIMS) an update source, or pair the core"
}

// SetBGP deploys the plan in force with the EasyDNS nodes as its BGP
// neighbors (the network's risks accepted: the step adds two neighbors and
// announces pools, and its job names them).
func (p easydnsPlan) SetBGP(ctx context.Context, peers []easydns.BGPPeer, actor string) (uint64, error) {
	pl, err := p.core.Plans(ctx)
	if err != nil {
		return 0, err
	}
	if pl.Applied == nil {
		return 0, errors.New("the core plan is not deployed")
	}
	target := pl.Applied.Clone()
	target.DNS.BGP = nil
	for _, pe := range peers {
		desc := "EasyDNS"
		if pe.Node != "" {
			desc = fmt.Sprintf("EasyDNS Node %s", strings.ToUpper(pe.Node))
		}
		target.DNS.BGP = append(target.DNS.BGP, core.BGPNeighbor{Address: pe.Address, RemoteASN: pe.ASN, Description: desc, BFD: pe.BFD,
			Multihop: pe.Multihop, UpdateSource: pe.UpdateSource})
	}
	pv, err := p.core.PlanSite(ctx, target, network.Admin{})
	if err != nil {
		return 0, err
	}
	var bad []string
	for _, pr := range pv.Problems {
		if pr.Severity == "error" {
			bad = append(bad, pr.Field+": "+pr.Message)
		}
	}
	if len(bad) > 0 {
		return 0, fmt.Errorf("the plan does not validate: %s", strings.Join(bad, "; "))
	}
	var risks []string
	for _, r := range pv.Network.Risks {
		risks = append(risks, r.ID)
	}
	return p.core.DeploySite(ctx, provision.SiteDeploy{Site: target, Expect: pv.Expect, AcknowledgeRisks: risks,
		Req: provision.DeployRequest{Actor: actorNamed(actor), Source: provision.SourceEasyDNS, Title: "Peer the core with EasyDNS over BGP",
			Trigger: "The EasyDNS adoption's BGP step, asked by " + actor, AutoKeepNetwork: true}})
}

// ueSources are the pools whose phones will ask ns1 and ns2, with their
// gateway addresses (on the UPF's TUN).
func ueSources(a core.Site) []easydns.UESource {
	pools := core.EasyDNSPools(a)
	out := []easydns.UESource{}
	for _, d := range a.DNNs {
		p, err := netip.ParsePrefix(strings.TrimSpace(d.Subnet))
		gw, gerr := netip.ParseAddr(strings.TrimSpace(d.Gateway))
		if err != nil || gerr != nil || !slices.Contains(pools, p.Masked().String()) {
			continue
		}
		out = append(out, easydns.UESource{DNN: d.Name, Pool: p.Masked().String(), Address: gw.String()})
	}
	return out
}

// resolveFrom asks server for name's IPv4 addresses with RD set, from the
// local address src (UDP 53, 2 s).
func resolveFrom(ctx context.Context, server, name, src string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	la, err := netip.ParseAddr(src)
	if err != nil {
		return nil, err
	}
	r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		d := net.Dialer{LocalAddr: &net.UDPAddr{IP: la.AsSlice()}}
		return d.DialContext(ctx, "udp", net.JoinHostPort(server, "53"))
	}}
	ips, err := r.LookupIP(ctx, "ip4", strings.TrimSuffix(name, "."))
	var out []string
	for _, ip := range ips {
		out = append(out, ip.String())
	}
	return out, err
}

// ------------------------------------------------------------- the view

// EasyDNSBGPSession is one core node's session with one EasyDNS node.
type EasyDNSBGPSession struct {
	Core     string `json:"core" doc:"The core node: a or b (empty on a single core)"`
	EasyDNS  string `json:"easydns" enum:"a,b" doc:"The EasyDNS node"`
	Address  string `json:"address" doc:"The EasyDNS node's loopback (the neighbor)"`
	State    string `json:"state" doc:"Established, Active, Connect, OpenSent, OpenConfirm, Idle; Unknown when the core node could not be read"`
	UpMs     int64  `json:"up_ms" doc:"How long the session has been up (ms)"`
	Sent     int    `json:"sent" doc:"Prefixes the core node announces on it (the UE pools)"`
	Received int    `json:"received" doc:"Prefixes it receives (none: EasyDNS announces nothing over BGP)"`
	BFD      string `json:"bfd,omitempty" required:"false" doc:"The BFD session's state"`
	Error    string `json:"error,omitempty" required:"false" doc:"Why the core node could not be read"`
}

// EasyDNSBGPBody is GET /easydns/bgp.
type EasyDNSBGPBody struct {
	Sessions []EasyDNSBGPSession `json:"sessions" doc:"Every core node's session with every EasyDNS node, from the core nodes' own FRR"`
	EasyDNS  easydns.BGPView     `json:"easydns" doc:"EasyDNS's active node: its sessions with the core and its routes back to the UE pools"`
}

// coreSessions are the core nodes' sessions with the EasyDNS nodes.
func (s *Server) coreSessions(ctx context.Context, peers []easydns.BGPPeer, nodes map[string]string) []EasyDNSBGPSession {
	type nodeRS struct {
		id  string
		rs  *network.RoutingStatus
		err error
	}
	var reads []nodeRS
	me := ""
	if m, err := s.d.HA.Mode(); err == nil && m.Paired {
		me = string(m.Node.ID)
		if s.d.Endpoints != nil {
			rep, err := s.d.Endpoints.PeerNodeReport(ctx)
			reads = append(reads, nodeRS{id: string(m.Node.Peer.ID), rs: rep.Routing, err: err})
		}
	}
	if s.d.Network != nil {
		rs, err := s.d.Network.CachedRoutingStatus(ctx, 1500*time.Millisecond)
		reads = append([]nodeRS{{id: me, rs: rs, err: err}}, reads...)
	}
	slices.SortFunc(reads, func(x, y nodeRS) int { return strings.Compare(x.id, y.id) })
	out := []EasyDNSBGPSession{}
	for _, r := range reads {
		for _, pe := range peers {
			ss := EasyDNSBGPSession{Core: r.id, EasyDNS: nodes[pe.Address], Address: pe.Address, State: "Unknown"}
			switch {
			case r.err != nil:
				ss.Error = r.err.Error()
			case r.rs == nil || r.rs.BGP == nil:
				ss.State = "Not Running"
			default:
				ss.State = "Not Configured"
				for _, n := range r.rs.BGP.Neighbors {
					if n.Address == pe.Address {
						ss.State, ss.UpMs, ss.Sent, ss.Received, ss.BFD = n.State, n.UpMs, n.Sent, n.Received, n.BFD
					}
				}
			}
			out = append(out, ss)
		}
	}
	return out
}

func (s *Server) registerEasyDNSBGP() {
	huma.Register(s.api, huma.Operation{OperationID: "getEasyDNSBGP", Method: http.MethodGet, Path: "/easydns/bgp", Tags: easydnsTags,
		Summary: "The BGP peering between the core and the EasyDNS servers it owns",
		Description: "Every core node's session with every EasyDNS node, loopback to loopback (state, uptime, prefixes sent and received, BFD), " +
			"read from each core node's own FRR (the other core node's through its signed node report); and EasyDNS's active node: its " +
			"sessions with the core and whether it routes every UE pool the core announces back to the core. The adoption's bgp step " +
			"(re-run it from the EasyDNS Servers tab) sets the peering up. 404 easydns.not_adopted. Needs easydns.read."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body EasyDNSBGPBody }, error) {
			if _, err := require(ctx, auth.PermEasyDNSRead); err != nil {
				return nil, err
			}
			svc, err := s.easydnsSvc()
			if err != nil {
				return nil, err
			}
			v, err := svc.BGP(ctx)
			if err != nil {
				return nil, s.easydnsErr(err)
			}
			nodes := map[string]string{}
			if st, err := svc.Status(ctx); err == nil {
				for _, n := range st.Addresses.Nodes {
					nodes[n.Loopback] = n.Node
				}
			}
			for _, pe := range v.Core.Peers {
				if _, ok := nodes[pe.Address]; !ok {
					nodes[pe.Address] = "a"
				}
			}
			body := EasyDNSBGPBody{Sessions: s.coreSessions(ctx, v.Core.Peers, nodes), EasyDNS: *v}
			return &struct{ Body EasyDNSBGPBody }{Body: body}, nil
		})
}
