package observability

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const nodeText = "# TYPE node_load1 gauge\nnode_load1 0.5\n"

func TestHostFeedServesDiscoveryAndMetrics(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	f := &HostFeed{Now: func() time.Time { return now }}
	if err := f.Put(FedHost{Host: "ePDG-A", Product: "EasyCore-ePDG", Pair: "epdg", Node: "a"}, []byte(nodeText)); err != nil {
		t.Fatal(err)
	}
	h := MetricsMux(http.NotFoundHandler(), f)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "http://127.0.0.1:9216/hosts/sd", nil)
	h.ServeHTTP(rec, req)
	var groups []TargetGroup
	if err := json.Unmarshal(rec.Body.Bytes(), &groups); err != nil || len(groups) != 1 {
		t.Fatalf("sd: %v %s", err, rec.Body)
	}
	g := groups[0]
	if g.Targets[0] != "127.0.0.1:9216" || g.Labels["__metrics_path__"] != "/hosts/m/ePDG-A" || g.Labels["instance"] != "ePDG-A" || g.Labels["pair"] != "epdg" {
		t.Errorf("sd group: %+v", g)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/hosts/m/ePDG-A", nil))
	if rec.Code != 200 || rec.Body.String() != nodeText {
		t.Errorf("metrics: %d %q", rec.Code, rec.Body)
	}

	// No push for a minute: the scrape fails, so up is 0.
	now = now.Add(HostFeedStale + time.Second)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/hosts/m/ePDG-A", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("stale push: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/hosts/m/nobody", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("unknown host: %d", rec.Code)
	}
}

func TestHostFeedValidation(t *testing.T) {
	f := &HostFeed{}
	for name, c := range map[string]struct {
		info FedHost
		text string
	}{
		"bad name":     {FedHost{Host: "a/b"}, nodeText},
		"empty name":   {FedHost{Host: ""}, nodeText},
		"bad label":    {FedHost{Host: "x", Pair: `a"b`}, nodeText},
		"empty body":   {FedHost{Host: "x"}, ""},
		"not exporter": {FedHost{Host: "x"}, "hello\n"},
		"too big":      {FedHost{Host: "x"}, nodeText + strings.Repeat("#", HostFeedMaxBytes)},
	} {
		if err := f.Put(c.info, []byte(c.text)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := f.Put(FedHost{Host: "manager", Product: "EasyManager"}, []byte(nodeText)); err != nil {
		t.Fatal(err)
	}
	if got := f.List(); len(got) != 1 || got[0].Bytes != len(nodeText) {
		t.Errorf("list: %+v", got)
	}
	if !f.Delete("manager") || f.Delete("manager") {
		t.Error("delete")
	}
}
