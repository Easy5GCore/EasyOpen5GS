package api

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

// LinkHABody is everything this core's HA page draws its diagram from, for
// the linked EasyIMS: its HA page draws the same picture from it, so every
// host of both pairs shows the same diagram.
type LinkHABody struct {
	Status HAStatusBody `json:"status" doc:"As GET /ha/status: this node's HA status with its view of the peer"`
	// Node is this node's identity and the peer's (as GET /ha/settings node).
	Node *agentapi.HANode `json:"node,omitempty" required:"false" doc:"As GET /ha/settings node: both nodes' identities; absent when the agent cannot be read"`
	IMS  HAIMSBody        `json:"ims" doc:"As GET /ha/ims: each node's BGP sessions with EasyIMS and the EasyIMS pair as last reported"`
	// Routing is the transit's OSPF reading, for its area and subnet.
	Routing *network.RoutingStatus `json:"routing,omitempty" required:"false" doc:"As GET /network/routing/status; absent when it cannot be read"`
}

// registerLinkHA serves GET /link/ha: the HA diagram's inputs in one answer,
// read live on every call (EasyIMS polls it while its HA page is open).
func (s *Server) registerLinkHA() {
	huma.Register(s.api, huma.Operation{OperationID: "getLinkHA", Method: http.MethodGet, Path: "/link/ha", Tags: linkTags,
		Summary: "The pair's HA diagram inputs, for EasyIMS's HA page",
		Description: "The link token or a session with ha.read. This node's HA status, both nodes' identities, the EasyIMS view (GET /ha/ims) and the routing status: " +
			"what this core's HA page draws its diagram from, so EasyIMS draws the same one. Read live; only the active node answers the link."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body LinkHABody }, error) {
			if p := principalFrom(ctx); p != nil && isLinkPrincipal(p) {
				if _, err := s.linkPeer(ctx); err != nil {
					return nil, err
				}
			} else if _, err := require(ctx, auth.PermHARead); err != nil {
				return nil, err
			}
			b := LinkHABody{Status: haStatusBody(ctx, s.d.HA), IMS: s.imsBody(ctx)}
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
			return &struct{ Body LinkHABody }{Body: b}, nil
		})
}
