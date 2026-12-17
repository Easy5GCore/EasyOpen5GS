package observability

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

// conditionalMetrics are metrics a healthy appliance exposes only in some
// states; the live test reports them as absent but doesn't fail.
var conditionalMetrics = []struct {
	re  *regexp.Regexp
	why string
}{
	{regexp.MustCompile(`^frr_`), "dynamic routing is off (L2 networking): the FRR exporter isn't scraped"},
	// Open5GS creates a labelled series on the first event with that label
	// set (libprom): a cause counter appears with the first failure, a
	// per-slice or per-DNN gauge with the first UE on it.
	{regexp.MustCompile(`^fivegs_\w+fail_total$`), "no failure with a cause has happened yet"},
	{regexp.MustCompile(`^fivegs_amffunction_rm_registeredsubnbr$|^fivegs_smffunction_sm_(sessionnbr|qos_flow_nbr|pdusession\w+)$|^fivegs_pcffunction_pa_\w+$|^fivegs_upffunction_upf_qosflows$`),
		"no UE has used a slice or DNN since the function started"},
	// BIND's resolver statistics and zone serials need BIND running with
	// its statistics channel on 127.0.0.1:8053.
	{regexp.MustCompile(`^bind_(resolver_|zone_serial|boot_time|recursive_clients|response_rcodes|responses_total|query_|incoming_)`),
		"BIND is not running or has not answered a query yet"},
	{regexp.MustCompile(`^mongodb_db_|^open5gs_subscribers$`), "the open5gs database does not exist yet"},
}

// metricOwners names the Open5GS function that exposes each metric family.
// A core type without that function (a 5G-only core has no MME, HSS or
// PCRF) has no target for it, so its metrics are reported, not failed.
var metricOwners = []struct {
	re *regexp.Regexp
	nf string
}{
	{regexp.MustCompile(`^(enb|enb_ue|mme_session)$`), "mme"},
	{regexp.MustCompile(`^(hss_|s6a_|cx_|swx_)`), "hss"},
	{regexp.MustCompile(`^(gx_|rx_)`), "pcrf"},
	{regexp.MustCompile(`^(fivegs_amffunction_|ran_ue$|amf_session$|gnb$)`), "amf"},
	{regexp.MustCompile(`^(fivegs_smffunction_|ues_active$|bearers_active$|gtp\w*_active$|pfcp_sessions_active$|s5c_|gn_)`), "smf"},
	{regexp.MustCompile(`^(fivegs_upffunction_|upf_|globex5gs_upf_)`), "upf"},
	{regexp.MustCompile(`^fivegs_pcffunction_`), "pcf"},
}

// TestDashboardMetricsLive checks the dashboards against a running
// appliance's Prometheus: every query must evaluate without an error, and
// every metric a query names must be one Prometheus has ingested, unless
// it is one that appears only in some states (conditionalMetrics, reported
// in the log). It is skipped unless EASYOPEN5GS_PROMETHEUS_URL names the
// Prometheus to ask (on an appliance http://127.0.0.1:9090; from a
// workstation through an SSH tunnel).
func TestDashboardMetricsLive(t *testing.T) {
	base := strings.TrimRight(os.Getenv("EASYOPEN5GS_PROMETHEUS_URL"), "/")
	if base == "" {
		t.Skip("EASYOPEN5GS_PROMETHEUS_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	getJSON := func(path string, v url.Values, out any) error {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+path+"?"+v.Encode(), nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		return json.NewDecoder(resp.Body).Decode(out)
	}
	var names struct {
		Status string   `json:"status"`
		Data   []string `json:"data"`
	}
	if err := getJSON("/api/v1/label/__name__/values", url.Values{}, &names); err != nil || names.Status != "success" {
		t.Fatalf("metric names: %v (%s)", err, names.Status)
	}
	live := map[string]bool{}
	for _, n := range names.Data {
		live[n] = true
	}

	// The Open5GS functions this core runs: one open5gs target per NF.
	var up struct {
		Status string `json:"status"`
		Data   struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := getJSON("/api/v1/query", url.Values{"query": {`up{job="open5gs"}`}}, &up); err != nil || up.Status != "success" {
		t.Fatalf("open5gs targets: %v (%s)", err, up.Status)
	}
	deployed := map[string]bool{}
	for _, r := range up.Data.Result {
		deployed[r.Metric["nf"]] = true
	}

	ds, err := Dashboards()
	if err != nil {
		t.Fatal(err)
	}
	type query struct{ board, panel, expr string }
	var queries []query
	for _, d := range ds {
		var board struct {
			Panels []panel `json:"panels"`
		}
		if err := json.Unmarshal(d.JSON, &board); err != nil {
			t.Fatal(err)
		}
		var walk func([]panel)
		walk = func(ps []panel) {
			for _, p := range ps {
				walk(p.Panels)
				for _, q := range p.Targets {
					queries = append(queries, query{d.UID, p.Title, q.Expr})
				}
			}
		}
		walk(board.Panels)
	}

	absent := map[string]string{} // name -> why
	for _, q := range queries {
		expr := strings.NewReplacer("$__rate_interval", "1m", "$__range", "1h", "$__interval", "15s").Replace(q.expr)
		var r struct {
			Status string `json:"status"`
			Error  string `json:"error"`
		}
		if err := getJSON("/api/v1/query", url.Values{"query": {expr}}, &r); err != nil {
			t.Fatalf("%s %q: %v", q.board, q.panel, err)
		}
		if r.Status != "success" {
			t.Errorf("%s %q: query %q failed: %s", q.board, q.panel, expr, r.Error)
		}
		for _, n := range metricNames(q.expr) {
			if live[n] {
				continue
			}
			why := ""
			for _, o := range metricOwners {
				if o.re.MatchString(n) && !deployed[o.nf] {
					why = "this core type has no " + strings.ToUpper(o.nf)
					break
				}
			}
			for _, c := range conditionalMetrics {
				if why != "" {
					break
				}
				if c.re.MatchString(n) {
					why = c.why
					break
				}
			}
			if why == "" {
				t.Errorf("%s %q: metric %s is not exposed by any target", q.board, q.panel, n)
				continue
			}
			absent[n] = why
		}
	}
	missing := make([]string, 0, len(absent))
	for n, why := range absent {
		missing = append(missing, n+" ("+why+")")
	}
	sort.Strings(missing)
	nfs := make([]string, 0, len(deployed))
	for nf := range deployed {
		nfs = append(nfs, nf)
	}
	sort.Strings(nfs)
	t.Logf("%d queries evaluated; Open5GS targets %v; %d metrics live; %d absent in this state:\n  %s", len(queries), nfs, len(live), len(missing), strings.Join(missing, "\n  "))
}
