package observability

import (
	"encoding/json"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

func TestOpen5GSTargets(t *testing.T) {
	ls := []core.ListenerBinding{
		{NF: "amf", Role: "ngap", Proto: "sctp", Port: 38412, Address: "198.51.100.235"},
		{NF: "amf", Role: "metrics", Proto: "tcp", Port: 9090, Address: "10.10.50.104"},
		{NF: "smf", Role: "metrics", Proto: "tcp", Port: 9090, Address: "fd00::4"},
		{NF: "upf", Role: "metrics", Proto: "tcp", Port: 9090, Address: ""},
	}
	got := Open5GSTargets(ls)
	if len(got) != 2 {
		t.Fatalf("got %d groups: %+v", len(got), got)
	}
	if got[0].Targets[0] != "10.10.50.104:9090" || got[0].Labels["nf"] != "amf" || got[0].Labels["unit"] != "open5gs-amfd.service" {
		t.Errorf("amf: %+v", got[0])
	}
	if got[1].Targets[0] != "[fd00::4]:9090" {
		t.Errorf("smf: %+v", got[1])
	}
	if b, _ := json.Marshal(Open5GSTargets(nil)); string(b) != "[]" {
		t.Errorf("no NFs: %s", b)
	}
}

// TestCoreFiles checks the deployment's target list follows the plan's
// metrics listeners, whatever addresses the plan gives them.
func TestCoreFiles(t *testing.T) {
	s := core.Site{CoreType: "both"}
	fs := CoreFiles(s)
	if len(fs) != 1 || fs[0].Path != Open5GSTargetsFile || fs[0].Mode != 0o644 || len(fs[0].Units) != 0 {
		t.Fatalf("files: %+v", fs)
	}
	var groups []TargetGroup
	if err := json.Unmarshal([]byte(fs[0].Content), &groups); err != nil {
		t.Fatal(err)
	}
	want := 0
	for _, l := range core.Listeners(s) {
		if l.Role == "metrics" {
			want++
		}
	}
	if want == 0 || len(groups) != want {
		t.Errorf("%d target groups, the plan has %d metrics listeners", len(groups), want)
	}
}

func TestMongoExposition(t *testing.T) {
	var e expo
	serverStatusMetrics(&e, bson.M{
		"uptime":      float64(42),
		"connections": bson.D{{Key: "current", Value: int32(7)}, {Key: "available", Value: int32(800)}},
		"opcounters":  bson.M{"query": int64(12), "insert": int32(3)},
		"mem":         bson.M{"resident": int32(2)},
		"wiredTiger":  bson.M{"cache": bson.M{"bytes currently in the cache": float64(1024)}},
	})
	dbStatsMetrics(&e, "open5gs", bson.M{"objects": int32(5), "dataSize": float64(2048)})
	e.add("mongodb_up", "gauge", "up", nil, 1)
	out := e.String()
	for _, want := range []string{
		"# TYPE mongodb_op_counters_total counter\n",
		`mongodb_op_counters_total{type="insert"} 3` + "\n" + `mongodb_op_counters_total{type="query"} 12` + "\n",
		`mongodb_connections{state="available"} 800`,
		`mongodb_memory_bytes{type="resident"} 2097152`,
		`mongodb_wiredtiger_cache_bytes{type="used"} 1024`,
		`mongodb_db_data_bytes{db="open5gs"} 2048`,
		"mongodb_uptime_seconds 42\n",
		"mongodb_up 1\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Count(out, "# HELP mongodb_connections ") != 1 {
		t.Errorf("HELP repeated:\n%s", out)
	}
}

// TestCoreFilesIncludeSGWU: the SGW-U's metrics server is a Prometheus target
// (nf="sgwu", unit open5gs-sgwud.service) in a 4G or dual core.
func TestCoreFilesIncludeSGWU(t *testing.T) {
	for _, ct := range []string{"4g", "both"} {
		fs := CoreFiles(core.Site{CoreType: ct})
		var groups []TargetGroup
		if err := json.Unmarshal([]byte(fs[0].Content), &groups); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, g := range groups {
			if g.Labels["nf"] == "sgwu" {
				found = true
				if g.Labels["unit"] != "open5gs-sgwud.service" || len(g.Targets) != 1 || !strings.HasSuffix(g.Targets[0], ":9090") {
					t.Errorf("%s: %+v", ct, g)
				}
			}
		}
		if !found {
			t.Errorf("%s: no sgwu target in %s", ct, fs[0].Content)
		}
	}
	for _, g := range func() []TargetGroup {
		var gs []TargetGroup
		_ = json.Unmarshal([]byte(CoreFiles(core.Site{CoreType: "5g"})[0].Content), &gs)
		return gs
	}() {
		if g.Labels["nf"] == "sgwu" {
			t.Errorf("a 5G core has an sgwu target: %+v", g)
		}
	}
}

// TestCoreFilesIncludeEveryNF: every NF in the plan is a Prometheus target on
// 127.0.9.<order>:9090 with its unit; the 4G-only core has no 5G NFs.
func TestCoreFilesIncludeEveryNF(t *testing.T) {
	octet := map[string]string{"sgwc": "127.0.9.2", "nrf": "127.0.9.9", "scp": "127.0.9.10", "ausf": "127.0.9.11", "udm": "127.0.9.12", "udr": "127.0.9.13", "nssf": "127.0.9.15", "bsf": "127.0.9.16"}
	only4G := map[string]bool{"sgwc": true}
	only5G := map[string]bool{"ausf": true, "udm": true, "udr": true, "nssf": true, "bsf": true}
	for _, ct := range []string{"4g", "5g", "both"} {
		var groups []TargetGroup
		if err := json.Unmarshal([]byte(CoreFiles(core.Site{CoreType: ct})[0].Content), &groups); err != nil {
			t.Fatal(err)
		}
		got := map[string]TargetGroup{}
		for _, g := range groups {
			got[g.Labels["nf"]] = g
		}
		for nf := range octet {
			g, ok := got[nf]
			want := !(ct == "5g" && only4G[nf]) && !(ct == "4g" && only5G[nf])
			if nf == "nrf" || nf == "scp" {
				want = true // NRF and SCP run in 4G (IMS discovery) and 5G
			}
			if ok != want {
				t.Errorf("%s: %s target present=%v, want %v", ct, nf, ok, want)
				continue
			}
			if ok && (g.Labels["unit"] != "open5gs-"+nf+"d.service" || len(g.Targets) != 1 || !strings.HasSuffix(g.Targets[0], ":9090")) {
				t.Errorf("%s: %s %+v", ct, nf, g)
			}
		}
	}
}
