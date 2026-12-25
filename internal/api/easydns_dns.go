package api

// The core's DNS page on the EasyDNS servers it owns: their network (read,
// previewed and applied through EasyDNS's own preview/apply/confirm with
// the owner token, on the active node only) and lookups at their name
// servers.

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/easydns"
)

// EasyDNSNetworkInput is a network model to preview or apply.
type EasyDNSNetworkInput struct {
	Body struct {
		Model map[string]any `json:"model" doc:"The whole network model as GET /easydns/network gives it (every field: what is left out is removed on EasyDNS)"`
	}
}

func (in *EasyDNSNetworkInput) raw() json.RawMessage {
	b, _ := json.Marshal(in.Body.Model)
	return b
}

// EasyDNSLookupInput is POST /easydns/lookup.
type EasyDNSLookupInput struct {
	Body easydns.LookupRequest
}

func (s *Server) registerEasyDNSOps() {
	s.registerEasyDNSHandover()
	s.registerEasyDNSBGP()
	s.registerLinkIMSDNS()
	huma.Register(s.api, huma.Operation{OperationID: "getEasyDNSNetwork", Method: http.MethodGet, Path: "/easydns/network", Tags: easydnsTags,
		Summary: "The network of the EasyDNS servers this core owns",
		Description: "Every node's identity (role, management, transit, loopback name server, pair link) from its public role endpoint, and the network " +
			"model from the active node with the owner token: every field as EasyDNS keeps it, a summary (interfaces, OSPF on the transits, announced " +
			"prefixes, BGP, static routes), the live interfaces, a change waiting for confirmation, EasyDNS's warnings and the last change the core " +
			"made. A pair has one model: each node renders it with its own transit address and loopback. 404 easydns.not_adopted. Needs easydns.read."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body easydns.NetworkView }, error) {
			if _, err := require(ctx, auth.PermEasyDNSRead); err != nil {
				return nil, err
			}
			svc, err := s.easydnsSvc()
			if err != nil {
				return nil, err
			}
			v, err := svc.Network(ctx)
			if err != nil {
				return nil, s.easydnsErr(err)
			}
			return &struct{ Body easydns.NetworkView }{Body: *v}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "previewEasyDNSNetwork", Method: http.MethodPost, Path: "/easydns/network/preview", Tags: easydnsTags,
		Summary: "Preview a network model on the EasyDNS servers",
		Description: "EasyDNS's own preview on the active node (POST /network/preview, with ?pair=true on a pair): whether anything changes, its problems " +
			"and warnings, and the files it rewrites. Nothing changes. The core adds a problem when the model drops the management address it reaches " +
			"the node at. Needs easydns.manage."},
		func(ctx context.Context, in *EasyDNSNetworkInput) (*struct{ Body easydns.NetPreview }, error) {
			if _, err := require(ctx, auth.PermEasyDNSManage); err != nil {
				return nil, err
			}
			svc, err := s.easydnsSvc()
			if err != nil {
				return nil, err
			}
			pv, err := svc.PreviewNetwork(ctx, in.raw())
			if err != nil {
				return nil, s.easydnsErr(err)
			}
			return &struct{ Body easydns.NetPreview }{Body: *pv}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "applyEasyDNSNetwork", Method: http.MethodPost, Path: "/easydns/network/apply", Tags: easydnsTags,
		Summary: "Apply a network model on the EasyDNS servers",
		Description: "A background job (GET /jobs/{id}) on the active node with the owner token: preview, apply with the warnings acknowledged " +
			"(EasyDNS reverts it unless confirmed), confirm before EasyDNS's deadline, then on a pair bring the standby up to date (POST " +
			"/ha/standby/sync). Node b's network is never pushed: a pair keeps one model. 409 easydns.busy while another EasyDNS run works. Needs " +
			"easydns.manage.",
		DefaultStatus: http.StatusAccepted},
		func(ctx context.Context, in *EasyDNSNetworkInput) (*struct{ Body easydns.StartResult }, error) {
			p, err := require(ctx, auth.PermEasyDNSManage)
			if err != nil {
				return nil, err
			}
			svc, err := s.easydnsSvc()
			if err != nil {
				return nil, err
			}
			res, err := svc.ApplyNetwork(ctx, in.raw(), p.Username)
			if err != nil {
				return nil, s.easydnsErr(err)
			}
			return &struct{ Body easydns.StartResult }{Body: *res}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "lookupEasyDNS", Method: http.MethodPost, Path: "/easydns/lookup", Tags: easydnsTags,
		Summary: "Look a name up at an EasyDNS name server",
		Description: "The active EasyDNS node runs the query (its lookup tool) at ns1, ns2, the floating authoritative or recursive address, the core's " +
			"DNS address it took over, or an address given. A server that does not answer is a 200 with error set. Needs easydns.read."},
		func(ctx context.Context, in *EasyDNSLookupInput) (*struct{ Body easydns.LookupResponse }, error) {
			if _, err := require(ctx, auth.PermEasyDNSRead); err != nil {
				return nil, err
			}
			svc, err := s.easydnsSvc()
			if err != nil {
				return nil, err
			}
			r, err := svc.Lookup(ctx, in.Body)
			if err != nil {
				return nil, s.easydnsErr(err)
			}
			return &struct{ Body easydns.LookupResponse }{Body: *r}, nil
		})
}
