package api

import (
	"context"
	"net/http"
	"os"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/observability"
)

// ObservabilityState is the monitoring stack as the Dashboards page shows it.
type ObservabilityState struct {
	// Installed is false when the installer ran with --no-observability.
	Installed bool `json:"installed"`
	// GrafanaPath is where Grafana is served, behind the EasyOpen5GS session.
	GrafanaPath string `json:"grafana_path"`
	// GrafanaRole is the Grafana role the caller gets.
	GrafanaRole string                    `json:"grafana_role" enum:"Viewer,Editor,Admin"`
	Dashboards  []observability.Dashboard `json:"dashboards"`
	// Status is read from Prometheus and Grafana; absent when the stack
	// isn't installed.
	Status *observability.Status `json:"status,omitempty" required:"false"`
}

func (s *Server) registerObservability() {
	huma.Register(s.api, huma.Operation{OperationID: "getObservability", Method: http.MethodGet, Path: "/observability",
		Summary: "Monitoring: Prometheus scrape targets, Grafana and the provisioned dashboards", Tags: []string{"observability"}},
		func(ctx context.Context, _ *struct{}) (*struct{ Body ObservabilityState }, error) {
			p, err := require(ctx, auth.PermServicesRead)
			if err != nil {
				return nil, err
			}
			dashboards, err := observability.Dashboards()
			if err != nil {
				return nil, s.internal(err)
			}
			role, _ := observability.RoleFor(p)
			out := ObservabilityState{GrafanaPath: observability.SubPath, GrafanaRole: string(role), Dashboards: dashboards}
			if _, err := os.Stat(observability.PrometheusConfig); err == nil {
				out.Installed = true
				st := observability.Checker{PrometheusURL: observability.PrometheusURL,
					Upstream: observability.Upstream{Socket: observability.GrafanaSocket}}.Check(ctx)
				out.Status = &st
			}
			return &struct{ Body ObservabilityState }{Body: out}, nil
		})
}

// grafanaProxy serves /grafana/: Grafana on its Unix socket, signed in as
// the EasyOpen5GS user through auth.proxy.
func (s *Server) grafanaProxy() http.Handler {
	return observability.NewProxy(observability.ProxyOptions{
		Upstream:    observability.Upstream{Socket: observability.GrafanaSocket},
		Principal:   func(r *http.Request) *auth.Principal { return principalFrom(r.Context()) },
		DropCookies: []string{SessionCookie},
		LoginPath:   "/login",
		// Behind EasyManager's /p/<seg> proxy Grafana's pages and redirects are
		// rewritten to live under the prefix.
		Prefix: grafanaPrefix,
		Log:    s.d.Log,
	})
}

// grafanaPrefix is the proxy prefix Grafana's pages are rewritten to
// (EasyManager's /p/<seg>), by the same validation the UI's base path uses;
// "" for no header or an invalid one.
func grafanaPrefix(r *http.Request) string {
	p, _ := appBase(r)
	return p
}
