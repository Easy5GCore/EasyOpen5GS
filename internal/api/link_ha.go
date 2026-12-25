package api

// The HA diagram's inputs, for every host of both pairs: what this core's
// HA page draws its diagram from, in one answer. GET /link/ha gives it to
// the linked EasyIMS (its HA page draws the same diagram), GET /ha/diagram
// to this node's own pages: on the active node it needs ha.read; the
// standby serves it without a sign-in, like its /ha/status, and reads the
// EasyIMS part (which needs the database it does not have) from the active
// node's signed report, GET /ha/ims-view-report.

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/haendpoint"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

// HADiagramBody is everything this core's HA page draws its diagram from.
type HADiagramBody struct {
	Status HAStatusBody `json:"status" doc:"As GET /ha/status: this node's HA status with its view of the peer"`
	// Node is this node's identity and the peer's (as GET /ha/settings node).
	Node *agentapi.HANode `json:"node,omitempty" required:"false" doc:"As GET /ha/settings node: both nodes' identities; absent when the agent cannot be read"`
	IMS  *HAIMSBody       `json:"ims,omitempty" required:"false" doc:"As GET /ha/ims: each node's BGP sessions with EasyIMS and the EasyIMS pair as last reported; absent when it cannot be read"`
	// IMSError says why IMS is absent (on the standby: the active node's report could not be read).
	IMSError string `json:"ims_error,omitempty" required:"false" doc:"Why ims is absent"`
	// Routing is the transit's OSPF reading, for its area and subnet.
	Routing *network.RoutingStatus `json:"routing,omitempty" required:"false" doc:"As GET /network/routing/status; absent when it cannot be read"`
}

// imsViewReportPath is the active node's signed EasyIMS view, for its standby.
const imsViewReportPath = "/api/v1/ha/ims-view-report"

// imsViewTTL is how long either side keeps the EasyIMS view report, so a
// page that polls does not rebuild it on every refresh.
const imsViewTTL = 3 * time.Second

// HAIMSViewReport is the active node's EasyIMS view, signed for its standby.
type HAIMSViewReport struct {
	Node string    `json:"node" doc:"The reporting node: a or b"`
	At   time.Time `json:"at" doc:"When it was read"`
	IMS  HAIMSBody `json:"ims" doc:"As GET /ha/ims"`
}

// HAIMSViewReportSigned is HAIMSViewReport with its MAC.
type HAIMSViewReportSigned haendpoint.Signed

// imsViewCache keeps the signed report (active) and the peer's report (standby).
type imsViewCache struct {
	mu      sync.Mutex
	signed  *haendpoint.Signed
	signAt  time.Time
	peer    *HAIMSViewReport
	peerErr error
	peerAt  time.Time
}

var imsViews imsViewCache

// localDiagram builds the diagram's inputs on the active node.
func (s *Server) localDiagram(ctx context.Context) HADiagramBody {
	ims := s.imsBody(ctx)
	b := HADiagramBody{Status: haStatusBody(ctx, s.d.HA), IMS: &ims}
	if s.d.Agent != nil {
		if n, err := s.d.Agent.HANode(ctx); err == nil {
			b.Node = n
		}
	}
	if s.d.Network != nil {
		if st, err := s.d.Network.CachedRoutingStatus(ctx, 1500*time.Millisecond); err == nil {
			b.Routing = st
		}
	}
	return b
}

// signedIMSView is the active node's signed EasyIMS view (kept imsViewTTL).
func (s *Server) signedIMSView(ctx context.Context) (haendpoint.Signed, error) {
	e := s.d.Endpoints
	if e == nil {
		return haendpoint.Signed{}, errEndpointNotPaired
	}
	mode, err := s.d.HA.Mode()
	if err != nil || !mode.Paired {
		return haendpoint.Signed{}, errEndpointNotPaired
	}
	imsViews.mu.Lock()
	if imsViews.signed != nil && time.Since(imsViews.signAt) < imsViewTTL {
		sg := *imsViews.signed
		imsViews.mu.Unlock()
		return sg, nil
	}
	imsViews.mu.Unlock()
	key, err := e.endpointKey(ctx)
	if err != nil {
		return haendpoint.Signed{}, err
	}
	sg, err := haendpoint.SignReport(key, HAIMSViewReport{Node: string(mode.Node.ID), At: time.Now().UTC(), IMS: s.imsBody(ctx)})
	if err != nil {
		return haendpoint.Signed{}, err
	}
	imsViews.mu.Lock()
	imsViews.signed, imsViews.signAt = &sg, time.Now()
	imsViews.mu.Unlock()
	return sg, nil
}

// peerIMSView reads the active node's EasyIMS view on the standby (kept imsViewTTL).
func (s *Server) peerIMSView(ctx context.Context) (*HAIMSBody, error) {
	e := s.d.Endpoints
	if e == nil {
		return nil, errEndpointNotPaired
	}
	imsViews.mu.Lock()
	if time.Since(imsViews.peerAt) < imsViewTTL {
		r, err := imsViews.peer, imsViews.peerErr
		imsViews.mu.Unlock()
		if r != nil {
			return &r.IMS, nil
		}
		return nil, err
	}
	imsViews.mu.Unlock()
	base, node, ok := e.peerBase(ctx)
	if !ok {
		return nil, errEndpointNotPaired
	}
	key, err := e.endpointKey(ctx)
	var rep HAIMSViewReport
	if err == nil {
		cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		err = haendpoint.FetchReportAt(cctx, base, imsViewReportPath, key, &rep)
		cancel()
	}
	if err == nil && rep.Node != node {
		err = errors.New("the answer is not the peer's")
	}
	if err == nil && time.Since(rep.At) > reportMaxAge {
		err = errors.New("the peer's report is stale")
	}
	imsViews.mu.Lock()
	defer imsViews.mu.Unlock()
	imsViews.peerAt, imsViews.peerErr, imsViews.peer = time.Now(), err, nil
	if err != nil {
		return nil, err
	}
	imsViews.peer = &rep
	return &rep.IMS, nil
}

// standbyDiagram serves GET /api/v1/ha/diagram on the standby: its own
// status, identity and routing, and the active node's EasyIMS view.
func (s *Server) standbyDiagram(w http.ResponseWriter, req *http.Request, writeJSON func(http.ResponseWriter, any)) {
	ctx := req.Context()
	b := HADiagramBody{Status: haStatusBody(ctx, s.d.HA)}
	if s.d.Agent != nil {
		if n, err := s.d.Agent.HANode(ctx); err == nil {
			b.Node = n
		}
	}
	if e := s.d.Endpoints; e != nil && e.Live != nil {
		if _, rt, err := e.Live(ctx); err == nil {
			b.Routing = rt
		}
	}
	if ims, err := s.peerIMSView(ctx); err == nil {
		b.IMS = ims
	} else {
		b.IMSError = err.Error()
	}
	writeJSON(w, b)
}

// registerLinkHA serves GET /link/ha, GET /ha/diagram and the active
// node's GET /ha/ims-view-report.
func (s *Server) registerLinkHA() {
	huma.Register(s.api, huma.Operation{OperationID: "getLinkHA", Method: http.MethodGet, Path: "/link/ha", Tags: linkTags,
		Summary: "The pair's HA diagram inputs, for EasyIMS's HA page",
		Description: "The link token or a session with ha.read. This node's HA status, both nodes' identities, the EasyIMS view (GET /ha/ims) and the routing status: " +
			"what this core's HA page draws its diagram from, so EasyIMS draws the same one. Read live; only the active node answers the link."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body HADiagramBody }, error) {
			if p := principalFrom(ctx); p != nil && isLinkPrincipal(p) {
				if _, err := s.linkPeer(ctx); err != nil {
					return nil, err
				}
			} else if _, err := require(ctx, auth.PermHARead); err != nil {
				return nil, err
			}
			return &struct{ Body HADiagramBody }{Body: s.localDiagram(ctx)}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "getHADiagram", Method: http.MethodGet, Path: "/ha/diagram", Tags: []string{"high-availability"},
		Summary: "The HA diagram's inputs: status, identities, the EasyIMS view and routing",
		Description: "What the HA page draws its diagram from, in one answer. Needs ha.read. The standby serves it without a sign-in (like its /ha/status): " +
			"its own status, identities and routing, and the EasyIMS view read from the active node's signed report (ims_error says why it is missing)."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body HADiagramBody }, error) {
			if _, err := require(ctx, auth.PermHARead); err != nil {
				return nil, err
			}
			return &struct{ Body HADiagramBody }{Body: s.localDiagram(ctx)}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "getHAIMSViewReport", Method: http.MethodGet, Path: "/ha/ims-view-report", Tags: []string{"high-availability"},
		Summary: "The active node's EasyIMS view, signed for its standby (public)",
		Description: "Needs no sign-in; only the active node serves it (the standby has no database). GET /ha/ims's answer with a MAC under a key both nodes derive " +
			"from the pair key: the standby reads it so its page draws the same diagram. Kept 3 s. A single node answers 404 ha.not_paired."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body HAIMSViewReportSigned }, error) {
			sg, err := s.signedIMSView(ctx)
			if err != nil {
				status, _ := endpointProblem(err)
				return nil, huma.NewError(status, err.Error())
			}
			return &struct{ Body HAIMSViewReportSigned }{Body: HAIMSViewReportSigned(sg)}, nil
		})
}
