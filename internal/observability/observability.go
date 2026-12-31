// Package observability connects EasyOpen5GS to the monitoring stack the
// installer sets up (packaging/observability): Prometheus scrapes every
// Open5GS network function, the host, MongoDB, BIND and FRR, and Grafana
// shows the dashboards. Grafana is reached only through easyopen5gs-api,
// which reverse-proxies /grafana/ and signs the user in with Grafana's
// auth.proxy headers, so the app's session is the only login.
//
// The Open5GS metrics endpoints follow the core plan: every core
// deployment writes Prometheus's target list for the NFs it runs
// (CoreFiles), and Prometheus picks the change up by itself.
package observability

// These values are shared by the installed grafana.ini and provisioning
// files (packaging/observability) and the proxy: they must agree.
const (
	// SubPath is where Grafana is served (root_url and serve_from_sub_path).
	SubPath = "/grafana/"
	// GrafanaSocket is Grafana's listener. A Unix socket, not a TCP port:
	// auth.proxy trusts whoever can reach Grafana, and only members of the
	// grafana group (easyopen5gs-api) can open this socket.
	GrafanaSocket = "/run/grafana/grafana.sock"
	// GrafanaOrigin is the origin of Grafana's root_url. The proxy presents
	// it as the Origin and Host of the requests it forwards, so Grafana's
	// CSRF and Live (WebSocket) origin checks see a same-origin request.
	GrafanaOrigin = "http://localhost"
	// GrafanaHost is the host part of GrafanaOrigin.
	GrafanaHost = "localhost"

	// HeaderUser, HeaderName and HeaderRole are the auth.proxy headers.
	HeaderUser = "X-WEBAUTH-USER"
	HeaderName = "X-WEBAUTH-NAME"
	HeaderRole = "X-WEBAUTH-ROLE"

	// DashboardsDir holds the provisioned dashboard JSON files.
	DashboardsDir = "/etc/grafana/dashboards/easyopen5gs"
	// DatasourceUID is the provisioned Prometheus data source.
	DatasourceUID = "easyopen5gs-prometheus"
	// FolderUID is the Grafana folder of the provisioned dashboards.
	FolderUID = "easyopen5gs"

	// PrometheusURL is where the local Prometheus answers (loopback only).
	PrometheusURL = "http://127.0.0.1:9090"
	// PrometheusConfig is Prometheus's configuration file; it is written by
	// the installer and exists only when the monitoring stack is installed.
	PrometheusConfig = "/etc/prometheus/prometheus.yml"
	// Open5GSTargetsFile is the file_sd list of the Open5GS NF metrics
	// endpoints, rewritten by every core deployment.
	Open5GSTargetsFile = "/etc/prometheus/easyopen5gs-open5gs-targets.json"
	// FRRTargetsFile is the FRR exporter's target list, written by the
	// network change that turns dynamic routing on or off.
	FRRTargetsFile = "/etc/prometheus/easyopen5gs-frr-targets.json"
	// Open5GSCounterPattern matches the names of Open5GS's counters
	// (v2.8.0 src/*/metrics.c), and none of its gauges. Open5GS (libprom)
	// exposes counters without the _total suffix; the open5gs scrape job
	// appends it (metric_relabel_configs in prometheus.yml), so rate() and
	// increase() on them raise no "might not be a counter" notice and the
	// names follow the Prometheus convention.
	Open5GSCounterPattern = `fivegs_(?:amf|smf|upf|pcf|nrf|bsf|ausf|udm|udr|nssf)function_\w+(?:req|succ|fail|reject|update|report)|fivegs_(?:nrf|scp|bsf)function_(?:nfregistrations|nfderegistrations|requestsreceived|requestsforwarded|discoveriessent|errors|binding_registrations|binding_deregistrations|discovery_notfound)|fivegs_udrfunction_db_notfound|sgwc_s11_create_session_(?:requests|failures)|fivegs_ep_n3_gtp_[a-z0-9]+|(?:s6a|cx|swx|gx|rx)_(?:rx|tx)_[a-z]+(?:_error)?|(?:gtp_node_)?(?:s5c|gn)_rx_(?:[a-z]+|parse_failed)|gtp_new_node_failed|(?:easycore|globex5gs)_(?:sgwu_relay|upf_native)_[a-z_]+`
)

// The provisioned dashboards' UIDs. Link to one with DashboardURL; the web
// UI has the same map in web/src/lib/dashboards.ts.
const (
	DashOverview  = "eo5gs-overview"
	Dash5GC       = "eo5gs-5gc"
	DashEPC       = "eo5gs-epc"
	DashNRF       = "eo5gs-nrf"
	DashSCP       = "eo5gs-scp"
	DashAUSF      = "eo5gs-ausf"
	DashUDM       = "eo5gs-udm"
	DashUDR       = "eo5gs-udr"
	DashNSSF      = "eo5gs-nssf"
	DashBSF       = "eo5gs-bsf"
	DashSGWC      = "eo5gs-sgwc"
	DashSGWU      = "eo5gs-sgwu"
	DashUserPlane = "eo5gs-user-plane"
	DashRouting   = "eo5gs-routing"
	DashHost      = "eo5gs-host"
	DashMongoDB   = "eo5gs-mongodb"
	DashDNS       = "eo5gs-dns"
)

// HomeDashboardUID is Grafana's home dashboard.
const HomeDashboardUID = DashOverview

// DashboardURL is a dashboard's path behind the proxy.
func DashboardURL(uid string) string { return SubPath + "d/" + uid }
