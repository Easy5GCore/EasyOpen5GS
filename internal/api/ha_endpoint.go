package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyCore-HA/hactl"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/haendpoint"
	"github.com/Easy5GCore/EasyOpen5GS/internal/link"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
	"github.com/Easy5GCore/EasyOpen5GS/internal/tlsutil"
)

// Endpoints is this node's API endpoint record and its peer's (an HA pair):
// what a linked EasyIMS needs to follow the active node (the manifest's
// api_nodes). See package haendpoint.
type Endpoints struct {
	// Listen is the API's listen address (http.listen).
	Listen string
	TLS    *tlsutil.Store
	HA     hactl.Control
	// Key reads the endpoint key (the agent's HAEndpointKey).
	Key func(ctx context.Context) ([]byte, error)
	// PeerURL, when set, is where the peer's API answers (tests).
	PeerURL string
	// Peer tracks the peer's record (the active node runs it).
	Peer *haendpoint.Tracker
	// BGP reads this node's own BGP neighbors from FRR (through the agent
	// alone: the standby has no database). nil: none can be read.
	BGP func(ctx context.Context) ([]network.BGPNeighbor, error)
	// Node reads this host's identity (its interfaces), for the report.
	Node func(ctx context.Context) (*agentapi.HANode, error)
	// FetchReport reads the peer's signed IMS report (tests replace it).
	FetchReport func(ctx context.Context, base string, key []byte, out any) error
	// Live reads this node's interfaces and FRR through the agent alone.
	Live func(ctx context.Context) ([]agentapi.NetLink, *network.RoutingStatus, error)
	// FetchNodeReport reads the peer's signed node report (tests replace it).
	FetchNodeReport func(ctx context.Context, base string, key []byte, out any) error

	rmu     sync.Mutex
	peerRep *HAIMSReport
	peerErr error
	peerAt  time.Time
	nodeRep *HANodeReport
	nodeErr error
	nodeAt  time.Time

	mu  sync.Mutex
	key []byte
}

// NewEndpoints builds the endpoint records' source for this node.
func NewEndpoints(listen string, tls *tlsutil.Store, ha hactl.Control, agent *agentapi.Client) *Endpoints {
	e := &Endpoints{Listen: listen, TLS: tls, HA: ha}
	if agent != nil {
		e.Key = agent.HAEndpointKey
		e.BGP = func(ctx context.Context) ([]network.BGPNeighbor, error) { return network.BGPNeighborsNow(ctx, agent) }
		e.Node = agent.HANode
		e.Live = func(ctx context.Context) ([]agentapi.NetLink, *network.RoutingStatus, error) {
			st, err := agent.NetState(ctx)
			if err != nil {
				return nil, nil, err
			}
			rs, rerr := network.RoutingNow(ctx, agent)
			return st.Links, rs, rerr
		}
	}
	e.Peer = &haendpoint.Tracker{Key: e.endpointKey, Peer: e.peerBase}
	return e
}

func (e *Endpoints) endpointKey(ctx context.Context) ([]byte, error) {
	e.mu.Lock()
	k := e.key
	e.mu.Unlock()
	if k != nil {
		return k, nil
	}
	if e.Key == nil {
		return nil, errors.New("no agent")
	}
	k, err := e.Key(ctx)
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	e.key = k
	e.mu.Unlock()
	return k, nil
}

// apiURL is https://host:port for a node: the listen address's host when it
// names one, else the node's management address, on the listen port.
func apiURL(listen string, mgmt netip.Addr) (string, error) {
	host, port, err := net.SplitHostPort(listen)
	if err != nil || port == "" {
		return "", fmt.Errorf("the listen address %q has no port", listen)
	}
	if a, err := netip.ParseAddr(host); host == "" || (err == nil && a.IsUnspecified()) {
		if !mgmt.IsValid() {
			return "", errors.New("no management address")
		}
		host = mgmt.String()
	}
	return "https://" + net.JoinHostPort(host, port), nil
}

// ErrNotPaired: the node is not part of a pair (no records).
var errEndpointNotPaired = errors.New("this node is not part of a high-availability pair")

// Own returns this node's signed record.
func (e *Endpoints) Own(ctx context.Context) (haendpoint.Record, error) {
	mode, err := e.HA.Mode()
	if err != nil || !mode.Paired {
		return haendpoint.Record{}, errEndpointNotPaired
	}
	if e.TLS == nil {
		return haendpoint.Record{}, errors.New("no certificate store")
	}
	url, err := apiURL(e.Listen, mode.Node.Management)
	if err != nil {
		return haendpoint.Record{}, err
	}
	ca, _, err := e.TLS.CA()
	if err != nil {
		return haendpoint.Record{}, err
	}
	key, err := e.endpointKey(ctx)
	if err != nil {
		return haendpoint.Record{}, fmt.Errorf("the endpoint key: %w", err)
	}
	return haendpoint.Sign(key, haendpoint.Record{Node: string(mode.Node.ID), Hostname: mode.Node.Hostname, URL: url, CAPEM: string(ca)})
}

// peerBase is where the peer's API answers: its management address on this
// node's API port (both nodes install the same way).
func (e *Endpoints) peerBase(context.Context) (string, string, bool) {
	mode, err := e.HA.Mode()
	if err != nil || !mode.Paired || !mode.Node.Peer.Management.IsValid() {
		return "", "", false
	}
	if e.PeerURL != "" {
		return e.PeerURL, string(mode.Node.Peer.ID), true
	}
	_, port, err := net.SplitHostPort(e.Listen)
	if err != nil {
		return "", "", false
	}
	return "https://" + net.JoinHostPort(mode.Node.Peer.Management.String(), port), string(mode.Node.Peer.ID), true
}

// Nodes are the manifest's api_nodes: this node's record and the peer's
// last verified one, with their roles (pair: nil on a single node).
func (e *Endpoints) Nodes(ctx context.Context, pair *link.PairView) []link.CoreAPINode {
	if pair == nil {
		return nil
	}
	var out []link.CoreAPINode
	if own, err := e.Own(ctx); err == nil {
		out = append(out, link.CoreAPINode{Node: own.Node, Hostname: own.Hostname, URL: own.URL, CAPEM: own.CAPEM, Role: pair.Role})
	}
	if e.Peer != nil {
		if p, ok := e.Peer.PeerRecord(); ok && p.Node == string(pair.Node.Peer.ID) {
			out = append(out, link.CoreAPINode{Node: p.Node, Hostname: p.Hostname, URL: p.URL, CAPEM: p.CAPEM, Role: pair.PeerRole})
		}
	}
	return out
}

// endpointProblem maps an Own error to a problem.
func endpointProblem(err error) (int, string) {
	if errors.Is(err, errEndpointNotPaired) {
		return http.StatusNotFound, "ha.not_paired"
	}
	return http.StatusServiceUnavailable, "ha.endpoint"
}

// HAEndpoint is GET /ha/endpoint's answer (haendpoint.Record; the name
// keeps it apart from other Record types in the API's schemas).
type HAEndpoint haendpoint.Record

func (s *Server) registerHAEndpoint() {
	huma.Register(s.api, huma.Operation{OperationID: "getHAEndpoint", Method: http.MethodGet, Path: "/ha/endpoint", Tags: []string{"high-availability"},
		Summary: "This node's API endpoint and CA, authenticated for its peer (public)",
		Description: "Needs no sign-in; the standby serves it too. The node's API URL, its appliance CA certificate and a MAC under a key both nodes " +
			"derive from the pair key. The active node reads its peer's record this way and lists both in the EasyIMS link manifest (api_nodes), " +
			"so a linked EasyIMS can reach whichever node is active. A single node answers 404 ha.not_paired."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body HAEndpoint }, error) {
			if s.d.Endpoints == nil {
				return nil, huma.NewError(http.StatusNotFound, "this node is not part of a high-availability pair")
			}
			r, err := s.d.Endpoints.Own(ctx)
			if err != nil {
				status, _ := endpointProblem(err)
				return nil, huma.NewError(status, err.Error())
			}
			return &struct{ Body HAEndpoint }{Body: HAEndpoint(r)}, nil
		})
}

// standbyEndpoint serves GET /api/v1/ha/endpoint on the standby.
func (s *Server) standbyEndpoint(w http.ResponseWriter, req *http.Request, writeJSON func(http.ResponseWriter, any)) {
	if s.d.Endpoints == nil {
		writeProblem(w, problem(http.StatusNotFound, "ha.not_paired", errEndpointNotPaired.Error()))
		return
	}
	r, err := s.d.Endpoints.Own(req.Context())
	if err != nil {
		status, code := endpointProblem(err)
		writeProblem(w, problem(status, code, err.Error()))
		return
	}
	writeJSON(w, r)
}
