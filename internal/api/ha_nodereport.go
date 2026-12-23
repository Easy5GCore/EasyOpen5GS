package api

// The node report: a node's own live interfaces and routing, signed for its
// peer, for the IP Information tab. Like the IMS report it comes from the
// agent and FRR alone (the standby has no database), is served on both nodes
// without a sign-in, and carries a MAC under the key both nodes derive from
// the pair key; the active node asks the standby for it (kept 5 s).

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/haendpoint"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
	"github.com/Easy5GCore/EasyOpen5GS/internal/version"
)

// HANodeReport is what one node sees of itself.
type HANodeReport struct {
	Node    string                 `json:"node" doc:"The reporting node: a or b"`
	At      time.Time              `json:"at" doc:"When the node read its interfaces and FRR"`
	Host    *agentapi.HANode       `json:"host,omitempty" required:"false" doc:"The node's identity file and transit interface"`
	Links   []agentapi.NetLink     `json:"links" doc:"Every host interface with its addresses, live"`
	Routing *network.RoutingStatus `json:"routing,omitempty" required:"false" doc:"The node's OSPF, BGP and BFD state from FRR"`
	Error   string                 `json:"error,omitempty" required:"false" doc:"Why part of the report is missing"`
	Version string                 `json:"version,omitempty" required:"false" doc:"The node's EasyOpen5GS version (empty from an older node)"`
}

// HANodeReportSigned is the report with its MAC.
type HANodeReportSigned haendpoint.Signed

// LocalNodeReport reads this node's interfaces and FRR.
func (e *Endpoints) LocalNodeReport(ctx context.Context) (HANodeReport, error) {
	mode, err := e.HA.Mode()
	if err != nil || !mode.Paired {
		return HANodeReport{}, errEndpointNotPaired
	}
	r := HANodeReport{Node: string(mode.Node.ID), At: time.Now().UTC(), Links: []agentapi.NetLink{}, Version: version.Version}
	if e.Live == nil {
		r.Error = "this node cannot read its interfaces"
		return r, nil
	}
	links, rs, err := e.Live(ctx)
	if err != nil {
		r.Error = err.Error()
	}
	if links != nil {
		r.Links = links
	}
	r.Routing = rs
	if e.Node != nil {
		if n, err := e.Node(ctx); err == nil {
			r.Host = n
		}
	}
	return r, nil
}

// SignedNodeReport is LocalNodeReport with its MAC, for the peer.
func (e *Endpoints) SignedNodeReport(ctx context.Context) (haendpoint.Signed, error) {
	r, err := e.LocalNodeReport(ctx)
	if err != nil {
		return haendpoint.Signed{}, err
	}
	key, err := e.endpointKey(ctx)
	if err != nil {
		return haendpoint.Signed{}, err
	}
	return haendpoint.SignReport(key, r)
}

// PeerNodeReport asks the peer for its node report (kept for 5 s).
func (e *Endpoints) PeerNodeReport(ctx context.Context) (HANodeReport, error) {
	e.rmu.Lock()
	if time.Since(e.nodeAt) < 5*time.Second {
		r, err := e.nodeRep, e.nodeErr
		e.rmu.Unlock()
		if r != nil {
			return *r, err
		}
		return HANodeReport{}, err
	}
	e.rmu.Unlock()
	base, node, ok := e.peerBase(ctx)
	if !ok {
		return HANodeReport{}, errEndpointNotPaired
	}
	key, err := e.endpointKey(ctx)
	var rep HANodeReport
	if err == nil {
		fetch := e.FetchNodeReport
		if fetch == nil {
			fetch = func(ctx context.Context, base string, key []byte, out any) error {
				return haendpoint.FetchReportAt(ctx, base, haendpoint.NodeReportPath, key, out)
			}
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
	e.nodeAt, e.nodeErr = time.Now(), err
	if err != nil {
		e.nodeRep = nil
		return HANodeReport{}, err
	}
	e.nodeRep = &rep
	return rep, nil
}

func (s *Server) registerHANodeReport() {
	huma.Register(s.api, huma.Operation{OperationID: "getHANodeReport", Method: http.MethodGet, Path: "/ha/node-report", Tags: []string{"high-availability"},
		Summary: "This node's own live interfaces and routing, signed for its peer (public)",
		Description: "Needs no sign-in; the standby serves it too. Every interface with its addresses and the OSPF, BGP and BFD state this node's FRR reports, " +
			"with a MAC under a key both nodes derive from the pair key. The other node reads it for the Network page's IP Information tab. A single node answers 404 ha.not_paired."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body HANodeReportSigned }, error) {
			if s.d.Endpoints == nil {
				return nil, huma.NewError(http.StatusNotFound, "this node is not part of a high-availability pair")
			}
			r, err := s.d.Endpoints.SignedNodeReport(ctx)
			if err != nil {
				status, _ := endpointProblem(err)
				return nil, huma.NewError(status, err.Error())
			}
			return &struct{ Body HANodeReportSigned }{Body: HANodeReportSigned(r)}, nil
		})
}

// standbyNodeReport serves GET /api/v1/ha/node-report on the standby.
func (s *Server) standbyNodeReport(w http.ResponseWriter, req *http.Request, writeJSON func(http.ResponseWriter, any)) {
	if s.d.Endpoints == nil {
		writeProblem(w, problem(http.StatusNotFound, "ha.not_paired", errEndpointNotPaired.Error()))
		return
	}
	r, err := s.d.Endpoints.SignedNodeReport(req.Context())
	if err != nil {
		status, code := endpointProblem(err)
		writeProblem(w, problem(status, code, err.Error()))
		return
	}
	writeJSON(w, r)
}
