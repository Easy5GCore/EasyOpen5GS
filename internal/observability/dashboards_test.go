package observability

import (
	"bufio"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// verifiedMetrics reads testdata/metrics.txt: every metric name seen on the
// installed versions' endpoints or in their source (see the file's notes).
func verifiedMetrics(t *testing.T) map[string]bool {
	t.Helper()
	f, err := os.Open("testdata/metrics.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out[line] = true
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if len(out) < 500 {
		t.Fatalf("only %d verified metrics", len(out))
	}
	return out
}

var (
	reString   = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)
	reMatchers = regexp.MustCompile(`\{[^}]*\}`)
	reRange    = regexp.MustCompile(`\[[^\]]*\]`)
	reGrouping = regexp.MustCompile(`\b(by|without|on|ignoring|group_left|group_right)\s*\([^)]*\)`)
	reToken    = regexp.MustCompile(`[0-9]+(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?|[a-zA-Z_:][a-zA-Z0-9_:]*|\S`)
	reLabelVal = regexp.MustCompile(`label_values\(\s*([a-zA-Z_:][a-zA-Z0-9_:]*)`)
)

var promqlKeywords = []string{"by", "without", "on", "ignoring", "group_left", "group_right", "bool", "and", "or", "unless", "offset", "atan2", "inf", "nan"}

// metricNames returns the metric names a PromQL expression selects.
func metricNames(expr string) []string {
	e := strings.NewReplacer("$__rate_interval", "5m", "$__range", "1h", "$__interval", "1m").Replace(expr)
	e = reString.ReplaceAllString(e, `""`)
	e = reMatchers.ReplaceAllString(e, " ")
	e = reRange.ReplaceAllString(e, " ")
	e = reGrouping.ReplaceAllString(e, " ")
	toks := reToken.FindAllString(e, -1)
	var out []string
	for i, tok := range toks {
		c := tok[0]
		if !(c == '_' || c == ':' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			continue
		}
		if slices.Contains(promqlKeywords, strings.ToLower(tok)) {
			continue
		}
		if i+1 < len(toks) && toks[i+1] == "(" {
			continue // a function
		}
		out = append(out, tok)
	}
	return out
}

func TestMetricNames(t *testing.T) {
	got := metricNames(`sum by (nf) (rate(fivegs_amffunction_rm_reginitreq{nf="$nf", x=~"a|b"}[$__rate_interval])) / scalar(count(count by (cpu) (node_cpu_seconds_total))) * 8 + 1e3 - time()`)
	want := []string{"fivegs_amffunction_rm_reginitreq", "node_cpu_seconds_total"}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

type panel struct {
	ID          int                      `json:"id"`
	Type        string                   `json:"type"`
	Title       string                   `json:"title"`
	Description string                   `json:"description"`
	Datasource  *datasourceRef           `json:"datasource"`
	GridPos     struct{ H, W, X, Y int } `json:"gridPos"`
	Targets     []struct {
		Expr       string         `json:"expr"`
		Datasource *datasourceRef `json:"datasource"`
	} `json:"targets"`
	Panels []panel `json:"panels"`
}

type datasourceRef struct {
	Type string `json:"type"`
	UID  string `json:"uid"`
}

// TestDashboards checks every provisioned dashboard: valid JSON, unique
// uids, the provisioned datasource, sane layout, and that every metric a
// query uses is a verified metric of the installed versions.
func TestDashboards(t *testing.T) {
	ds, err := Dashboards()
	if err != nil {
		t.Fatal(err)
	}
	if len(ds) < 8 || ds[0].UID != HomeDashboardUID {
		t.Fatalf("got %d dashboards, first %q", len(ds), ds[0].UID)
	}
	known := verifiedMetrics(t)
	uids := map[string]bool{}
	used := map[string]bool{}
	for _, d := range ds {
		if uids[d.UID] {
			t.Errorf("duplicate uid %s", d.UID)
		}
		uids[d.UID] = true
		if d.URL != SubPath+"d/"+d.UID {
			t.Errorf("%s: URL %q", d.UID, d.URL)
		}
		var board struct {
			UID        string  `json:"uid"`
			Editable   bool    `json:"editable"`
			Panels     []panel `json:"panels"`
			Templating struct {
				List []struct {
					Name       string         `json:"name"`
					Datasource *datasourceRef `json:"datasource"`
					Definition string         `json:"definition"`
				} `json:"list"`
			} `json:"templating"`
		}
		if err := json.Unmarshal(d.JSON, &board); err != nil {
			t.Fatalf("%s: %v", d.File, err)
		}
		check := func(where, expr string) {
			if strings.TrimSpace(expr) == "" {
				t.Errorf("%s %s: empty query", d.UID, where)
				return
			}
			names := metricNames(expr)
			if len(names) == 0 {
				t.Errorf("%s %s: no metric in %q", d.UID, where, expr)
			}
			for _, n := range names {
				used[n] = true
				if !known[n] {
					t.Errorf("%s %s: metric %s is not in testdata/metrics.txt", d.UID, where, n)
				}
			}
		}
		for _, v := range board.Templating.List {
			if v.Datasource == nil || v.Datasource.UID != DatasourceUID {
				t.Errorf("%s variable %s: datasource %v", d.UID, v.Name, v.Datasource)
			}
			m := reLabelVal.FindStringSubmatch(v.Definition)
			if m == nil {
				t.Errorf("%s variable %s: unexpected query %q", d.UID, v.Name, v.Definition)
				continue
			}
			check("variable "+v.Name, m[1])
		}
		ids := map[int]bool{}
		var walk func(ps []panel)
		walk = func(ps []panel) {
			for _, p := range ps {
				if ids[p.ID] {
					t.Errorf("%s: duplicate panel id %d", d.UID, p.ID)
				}
				ids[p.ID] = true
				if p.GridPos.W <= 0 || p.GridPos.X+p.GridPos.W > 24 {
					t.Errorf("%s %q: gridPos %+v", d.UID, p.Title, p.GridPos)
				}
				if p.Type == "row" {
					walk(p.Panels)
					continue
				}
				if strings.TrimSpace(p.Description) == "" {
					t.Errorf("%s %q: no description", d.UID, p.Title)
				}
				if need, room := titleWidth(p.Title), titleRoom(p.GridPos.W); need > room {
					t.Errorf("%s %q: title needs about %.0f px, a w=%d panel shows %.0f px (widen it or shorten the title)",
						d.UID, p.Title, need, p.GridPos.W, room)
				}
				if p.Datasource == nil || p.Datasource.UID != DatasourceUID {
					t.Errorf("%s %q: datasource %v", d.UID, p.Title, p.Datasource)
				}
				if len(p.Targets) == 0 {
					t.Errorf("%s %q: no queries", d.UID, p.Title)
				}
				for _, q := range p.Targets {
					if q.Datasource == nil || q.Datasource.UID != DatasourceUID {
						t.Errorf("%s %q: query datasource %v", d.UID, p.Title, q.Datasource)
					}
					check(p.Title, q.Expr)
				}
			}
		}
		walk(board.Panels)
	}
	// Every function feeds the dashboards.
	for _, prefix := range []string{"fivegs_amffunction_", "fivegs_smffunction_", "fivegs_upffunction_", "fivegs_pcffunction_",
		"enb_ue", "s6a_", "gx_", "rx_", "node_", "frr_", "bind_", "mongodb_", "prometheus_"} {
		found := false
		for n := range used {
			if strings.HasPrefix(n, prefix) {
				found = true
			}
		}
		if !found {
			t.Errorf("no dashboard uses %s* metrics", prefix)
		}
	}
}

// titleRoom is the width Grafana gives a panel's title in the Dashboards
// page at 1440 pixels (sidebar open): the panel's share of the grid less
// the padding and the description and menu icons. Measured: 83 px at w=4,
// 174 px at w=6.
func titleRoom(w int) float64 { return 45.5*float64(w) - 99 }

// titleWidth estimates a title's width in Grafana's panel-title font (Inter,
// 14 px) from character classes fitted to measured titles (within 5 px),
// plus that margin.
func titleWidth(s string) float64 {
	px := 5.0
	for _, c := range s {
		switch {
		case c == ' ':
			px += 4.85
		case strings.ContainsRune("iljtfrI1().,:![]|'", c):
			px += 5.24
		case strings.ContainsRune("mwMW", c):
			px += 12.42
		case c >= 'A' && c <= 'Z':
			px += 9.29
		case c >= '0' && c <= '9':
			px += 11.64
		default:
			px += 8.57
		}
	}
	return px
}
