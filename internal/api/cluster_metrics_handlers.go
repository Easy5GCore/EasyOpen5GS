package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/observability"
)

// Cluster metrics. The core's Prometheus is the cluster's metrics store: it
// holds this host's node exporter and the NF metrics itself, and the hosts that
// have no Prometheus (the ePDG nodes, EasyManager) arrive through the host feed.
// EasyManager reads each such host's exporter through the host's API and pushes
// it here every few seconds; Prometheus scrapes it from the loopback listener.
// The same EasyManager reads this Prometheus back (GET /observability/query) to
// evaluate its metric alert rules.

func (s *Server) hostFeed() (*observability.HostFeed, error) {
	if s.d.HostFeed == nil {
		return nil, huma.Error503ServiceUnavailable("the host feed is not running on this node")
	}
	return s.d.HostFeed, nil
}

// PutFedHostInput is PUT /observability/hosts/{host}.
type PutFedHostInput struct {
	Host    string `path:"host" doc:"The host's name, the instance label of its series (ePDG-A, manager)"`
	Product string `query:"product" doc:"The product on the host (EasyCore-ePDG, EasyManager)"`
	Pair    string `query:"pair" doc:"The pair the host belongs to (core, ims, dns, epdg); empty for EasyManager"`
	Node    string `query:"node" doc:"a or b; empty for EasyManager"`
	RawBody []byte
}

// QueryMetricsInput is GET /observability/query.
type QueryMetricsInput struct {
	Query string `query:"query" minLength:"1" maxLength:"2000" doc:"A PromQL expression, evaluated now"`
}

func (s *Server) registerClusterMetrics() {
	huma.Register(s.api, huma.Operation{OperationID: "queryMetrics", Method: http.MethodGet, Path: "/observability/query", Tags: []string{"observability"},
		Summary: "Run an instant PromQL query on this node's Prometheus",
		Description: "Returns every series of the result with its labels and value. EasyManager evaluates its metric alert rules " +
			"(an NF down, no gNB connected, registered UEs dropping, disk and memory full, DNS SERVFAIL) through it. Needs services.read."},
		func(ctx context.Context, in *QueryMetricsInput) (*struct{ Body []observability.Sample }, error) {
			if _, err := require(ctx, auth.PermServicesRead); err != nil {
				return nil, err
			}
			ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			out, err := observability.Prom{URL: observability.PrometheusURL, Client: &http.Client{Timeout: 8 * time.Second}}.Vector(ctx, in.Query)
			if err != nil {
				if strings.HasPrefix(err.Error(), "prometheus: bad_data") || strings.HasPrefix(err.Error(), "prometheus: execution") {
					return nil, huma.Error422UnprocessableEntity(err.Error())
				}
				return nil, huma.Error502BadGateway("Prometheus does not answer: " + err.Error())
			}
			return &struct{ Body []observability.Sample }{Body: out}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "listFedHosts", Method: http.MethodGet, Path: "/observability/hosts", Tags: []string{"observability"},
		Summary:     "The cluster hosts whose node-exporter metrics EasyManager pushed to this node's Prometheus",
		Description: "Needs services.read."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body []observability.FedHost }, error) {
			if _, err := require(ctx, auth.PermServicesRead); err != nil {
				return nil, err
			}
			f, err := s.hostFeed()
			if err != nil {
				return nil, err
			}
			return &struct{ Body []observability.FedHost }{Body: f.List()}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "putFedHost", Method: http.MethodPut, Path: "/observability/hosts/{host}", Tags: []string{"observability"},
		Summary: "Push a cluster host's node-exporter metrics to this node's Prometheus",
		Description: "The body is the Prometheus text format (up to 8 MiB) of the host's node exporter. Prometheus scrapes it as job cluster_hosts " +
			"with the labels instance, host, product, pair and node; it counts as down (up 0) when no push arrived for 60 seconds. " +
			"Kept in memory: EasyManager pushes again after a restart. Needs system.write.",
		DefaultStatus: http.StatusNoContent, MaxBodyBytes: observability.HostFeedMaxBytes},
		func(ctx context.Context, in *PutFedHostInput) (*struct{}, error) {
			if _, err := require(ctx, auth.PermSystemWrite); err != nil {
				return nil, err
			}
			f, err := s.hostFeed()
			if err != nil {
				return nil, err
			}
			if err := f.Put(observability.FedHost{Host: in.Host, Product: in.Product, Pair: in.Pair, Node: in.Node}, in.RawBody); err != nil {
				return nil, huma.Error422UnprocessableEntity(err.Error())
			}
			return nil, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "deleteFedHost", Method: http.MethodDelete, Path: "/observability/hosts/{host}", Tags: []string{"observability"},
		Summary: "Stop scraping a pushed cluster host", Description: "Needs system.write.", DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *struct {
			Host string `path:"host"`
		}) (*struct{}, error) {
			if _, err := require(ctx, auth.PermSystemWrite); err != nil {
				return nil, err
			}
			f, err := s.hostFeed()
			if err != nil {
				return nil, err
			}
			if !f.Delete(in.Host) {
				return nil, huma.Error404NotFound("that host is not fed")
			}
			return nil, nil
		})
}
