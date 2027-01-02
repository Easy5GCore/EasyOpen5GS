package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/cluster"
	"github.com/Easy5GCore/EasyOpen5GS/internal/haendpoint"
)

// A single node has no standby to sign for: GET /ha/cluster-report answers 404.
func TestHAClusterReportSingleNode(t *testing.T) {
	r, _ := clusterRig(t, false)
	resp := r.api.Get("/ha/cluster-report")
	if resp.Code != http.StatusNotFound {
		t.Fatalf("GET /ha/cluster-report on a single node: %d %s", resp.Code, resp.Body)
	}
}

// When the active node's report cannot be read, the standby still answers
// all four pairs: the core from its own HA controller, the others unknown
// with the reason.
func TestStandbyClusterFallback(t *testing.T) {
	_, s := clusterRig(t, false)
	rec := httptest.NewRecorder()
	s.standbyCluster(rec, httptest.NewRequest(http.MethodGet, "/api/v1/ha/cluster", nil), func(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) })
	var m cluster.Model
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m.SchemaID != cluster.Schema || len(m.Pairs) != 4 {
		t.Fatalf("model %+v", m)
	}
	for i, k := range cluster.Kinds {
		p := m.Pairs[i]
		if p.Kind != k || p.Floating == nil || p.Nodes == nil {
			t.Fatalf("pair %d: %+v", i, p)
		}
		if k == cluster.KindCore {
			if p.Source != "local" || len(p.Nodes) == 0 {
				t.Fatalf("core pair not read locally: %+v", p)
			}
			continue
		}
		if p.State != "unknown" || !strings.Contains(p.Reason, "could not be read") {
			t.Fatalf("%s: state %q reason %q", k, p.State, p.Reason)
		}
	}
	if !strings.Contains(rec.Body.String(), `"floating":[]`) {
		t.Fatalf("empty lists must be [], not null: %s", rec.Body)
	}
}

// The signed report carries the whole model and verifies under the pair's key.
func TestHAClusterReportRoundTrip(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	at := time.Now().UTC()
	want := HAClusterReport{Node: "a", At: at, Cluster: cluster.Model{SchemaID: cluster.Schema, At: at, Reporter: "a",
		Pairs: []cluster.Pair{cluster.Absent(cluster.KindCore, "EasyOpen5GS"), cluster.Absent(cluster.KindIMS, "EasyIMS"), cluster.Absent(cluster.KindEPDG, "EasyCore-ePDG"), cluster.Absent(cluster.KindDNS, "EasyDNS")}}}
	sg, err := haendpoint.SignReport(key, want)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != clusterReportPath {
			http.NotFound(w, req)
			return
		}
		_ = json.NewEncoder(w).Encode(sg)
	}))
	defer srv.Close()
	var got HAClusterReport
	if err := haendpoint.FetchReportAt(context.Background(), srv.URL, clusterReportPath, key, &got); err != nil {
		t.Fatal(err)
	}
	if got.Node != "a" || got.Cluster.SchemaID != cluster.Schema || len(got.Cluster.Pairs) != 4 || got.Cluster.Pairs[3].Kind != cluster.KindDNS {
		t.Fatalf("report %+v", got)
	}
	if err := haendpoint.FetchReportAt(context.Background(), srv.URL, clusterReportPath, []byte("another key, another pair......."), &got); err == nil {
		t.Fatal("a report under another pair's key verified")
	}
}
