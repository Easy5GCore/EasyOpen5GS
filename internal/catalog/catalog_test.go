package catalog

import (
	"bufio"
	"os"
	"strings"
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/cfgformat"
)

func mustDefault(t *testing.T) *Catalog {
	t.Helper()
	c, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestOpen5GSCoverage checks that every key the Open5GS (EasyCore-gOpen5GS) config
// parsers accept, as recovered from the C source by cmd/catalog-gen
// (testdata/open5gs-parser-keys.txt), is in the catalog with a description
// for the NF that reads it.
func TestOpen5GSCoverage(t *testing.T) {
	p := mustDefault(t).Project(Open5GS)
	if p == nil {
		t.Fatal("no open5gs catalog")
	}
	f, err := os.Open("testdata/open5gs-parser-keys.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var missing []string
	n := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		l := sc.Text()
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		c := strings.Split(l, "\t")
		if len(c) != 3 {
			t.Fatalf("bad line %q", l)
		}
		n++
		nf, path, status := c[0], c[1], c[2]
		e, ok := p.Lookup(nf, "yaml:"+path)
		switch {
		case status != "ok":
			missing = append(missing, nf+" "+path+" ("+status+")")
		case !ok:
			missing = append(missing, nf+" "+path+" (not in catalog)")
		case strings.TrimSpace(e.Description) == "":
			missing = append(missing, nf+" "+path+" (no description)")
		}
	}
	if n < 3000 {
		t.Fatalf("only %d parser keys listed", n)
	}
	if n := len(missing); n > 0 {
		if n > 25 {
			missing = append(missing[:25], "...")
		}
		t.Errorf("%d parser keys not documented (add items to cmd/catalog-gen/open5gs/*.yaml, then make catalog):\n%s", n, strings.Join(missing, "\n"))
	}
}

func TestResolveListItems(t *testing.T) {
	p := mustDefault(t).Project(Open5GS)
	for key, want := range map[string]string{
		"yaml:amf.ngap.server[0].address":         "yaml:amf.ngap.server[].address",
		"yaml:amf.ngap.server[1].address[0]":      "yaml:amf.ngap.server[].address",
		"yaml:amf.metrics.server.port":            "yaml:amf.metrics.server[].port",
		"yaml:amf.plmn_support[0].s_nssai[0].sst": "yaml:amf.plmn_support[].s_nssai[].sst",
		"yaml:logger.level":                       "yaml:logger.level",
	} {
		if got := p.Resolve("amf", key); got != want {
			t.Errorf("Resolve(%s) = %q, want %q", key, got, want)
		}
	}
	if got := p.Resolve("mme", "yaml:mme.gummei[0].plmn_id.mcc"); got != "yaml:mme.gummei[].plmn_id[].mcc" {
		t.Errorf("gummei plmn_id as a mapping resolved to %q", got)
	}
	if got := p.Resolve("smf", "yaml:amf.ngap.server[0].address"); got != "" {
		t.Errorf("an AMF key resolved for the SMF: %s", got)
	}
}

func TestHostCatalogs(t *testing.T) {
	c := mustDefault(t)
	for _, tc := range []struct{ project, component, key, want string }{
		{FreeDiameter, "freediameter", "fd:identity", "fd:Identity"},
		{FreeDiameter, "freediameter", "fd:LoadExtension#2", "fd:LoadExtension"},
		{Chrony, "chrony", "chrony:server#1", "chrony:server"},
		{Chrony, "chrony", "chrony:makestep", "chrony:makestep"},
		{Bind, "dns", "bind:options.recursion", "bind:options.recursion"},
		{Bind, "dns", "bind:zone.file#3", "bind:zone.file"},
		{MongoDB, "mongod", "yaml:net.bindIp", "yaml:net.bindIp"},
		{MongoDB, "mongod", "yaml:storage.dbPath", "yaml:storage.dbPath"},
		{Prometheus, "prometheus", "yaml:scrape_configs[2].static_configs[0].targets[1]", "yaml:scrape_configs[].static_configs[].targets"},
		{Prometheus, "prometheus", "yaml:scrape_configs[0].static_configs[0].labels.site", "yaml:scrape_configs[].static_configs[].labels.*"},
		{Prometheus, "prometheus", "yaml:global.scrape_interval", "yaml:global.scrape_interval"},
		{Prometheus, "prometheus", "env:ARGS", "env:ARGS"},
		{NodeExporter, "prometheus", "env:ARGS", "env:ARGS"},
		{BindExporter, "prometheus", "env:ARGS", "env:ARGS"},
		{Grafana, "grafana", "ini:server.http_port", "ini:server.http_port"},
		{Grafana, "grafana", "ini:auth.anonymous.enabled", "ini:auth.anonymous.enabled"},
		{Grafana, "grafana", "ini:.app_mode", "ini:.app_mode"},
	} {
		p := c.Project(tc.project)
		if p == nil {
			t.Fatalf("no %s catalog", tc.project)
		}
		if got := p.Resolve(tc.component, tc.key); got != tc.want {
			t.Errorf("%s: Resolve(%s) = %q, want %q", tc.project, tc.key, got, tc.want)
		}
		if e, _ := p.Lookup(tc.component, tc.key); e.Description == "" {
			t.Errorf("%s: %s has no description", tc.project, tc.key)
		}
	}
	for path, want := range map[string]string{
		"/etc/open5gs/amf.yaml":                 Open5GS,
		"/etc/easycore/upf.yaml":                Open5GS,
		"/etc/freeDiameter/mme.conf":            FreeDiameter,
		"/etc/easycore/freeDiameter/eir.conf":   FreeDiameter,
		"/etc/easycore/trusted-lan.yaml":        "",
		"/etc/globex5gs/upf.yaml":               Open5GS, // builds from before the rename
		"/etc/globex5gs/freeDiameter/eir.conf":  FreeDiameter,
		"/etc/chrony/sources.d/lab.sources":     Chrony,
		"/etc/bind/named.conf.options":          Bind,
		"/etc/mongod.conf":                      MongoDB,
		"/etc/bind/zones/db.5gc":                "",
		"/etc/prometheus/prometheus.yml":        Prometheus,
		"/etc/default/prometheus":               Prometheus,
		"/etc/default/prometheus-node-exporter": NodeExporter,
		"/etc/default/prometheus-bind-exporter": BindExporter,
		"/etc/grafana/grafana.ini":              Grafana,
		"/etc/prometheus/rules/open5gs.yml":     "",
	} {
		if got := ProjectFor("", path); got != want {
			t.Errorf("ProjectFor(%s) = %q, want %q", path, got, want)
		}
	}
}

func TestMergeListsUnsetPerListItem(t *testing.T) {
	c := mustDefault(t)
	y := cfgformat.YAML{}
	content := "amf:\n  ngap:\n    server:\n      - address: 10.0.0.1\n      - address: 10.0.0.2\n"
	st, err := y.Parse(content)
	if err != nil {
		t.Fatal(err)
	}
	fc, _ := c.Merge(MergeInput{Component: "amf", Path: "/etc/open5gs/amf.yaml", Entry: "/etc/open5gs/amf.yaml",
		Files: []FileSettings{{Path: "/etc/open5gs/amf.yaml", Settings: st}}})
	if fc == nil {
		t.Fatal("no catalog view")
	}
	got := map[string]UnsetItem{}
	for _, u := range fc.Unset {
		got[u.Key] = u
	}
	for _, k := range []string{"yaml:amf.ngap.server[0].port", "yaml:amf.ngap.server[1].port", "yaml:amf.time.t3512.value", "yaml:logger.level"} {
		u, ok := got[k]
		if !ok {
			t.Errorf("%s not listed as unset", k)
			continue
		}
		if strings.Contains(k, "[") && u.Doc != YAMLPattern(k) {
			t.Errorf("%s: doc = %q", k, u.Doc)
		}
	}
	if _, ok := got["yaml:amf.ngap.server[0].address"]; ok {
		t.Error("a set key is listed as unset")
	}
	if _, ok := got["yaml:smf.pfcp.server[0].address"]; ok {
		t.Error("an SMF key is listed in the AMF file")
	}
}

func TestJSONSchema(t *testing.T) {
	p := mustDefault(t).Project(Open5GS)
	s := p.JSONSchema("amf")
	props, _ := s["properties"].(map[string]any)
	amf, _ := props["amf"].(map[string]any)
	if amf == nil {
		t.Fatalf("no amf property: %v", keysOf(props))
	}
	if _, ok := props["smf"]; ok {
		t.Error("the AMF schema has the SMF section")
	}
	if _, ok := props["logger"]; !ok {
		t.Error("no logger section")
	}
	ap, _ := amf["properties"].(map[string]any)
	ngap, _ := ap["ngap"].(map[string]any)
	if ngap == nil || ngap["description"] == nil && ngap["markdownDescription"] == nil {
		t.Errorf("ngap undocumented: %v", ngap)
	}
	lp, _ := props["logger"].(map[string]any)["properties"].(map[string]any)
	level, _ := lp["level"].(map[string]any)
	if level == nil {
		t.Fatal("no logger.level")
	}
	if _, ok := level["enum"]; !ok && level["anyOf"] == nil {
		t.Errorf("logger.level has no enum: %v", level)
	}
	if m := mustDefault(t).Project(MongoDB).JSONSchema("mongod"); m["properties"].(map[string]any)["net"] == nil {
		t.Error("no net section in the MongoDB schema")
	}
}

func keysOf(m map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestMergeHostFormats(t *testing.T) {
	c := mustDefault(t)
	unset := func(component, path string, f cfgformat.Format, content string) map[string]UnsetItem {
		t.Helper()
		st, err := f.Parse(content)
		if err != nil {
			t.Fatal(err)
		}
		fc, out := c.Merge(MergeInput{Component: component, Path: path, Files: []FileSettings{{Path: path, Settings: st}}})
		if fc == nil {
			t.Fatalf("%s: no catalog view", path)
		}
		for _, s := range out {
			if s.Doc == "" {
				t.Errorf("%s: %s has no catalog entry", path, s.Key)
			}
		}
		m := map[string]UnsetItem{}
		for _, u := range fc.Unset {
			m[u.Key] = u
		}
		return m
	}
	named := unset("dns", "/etc/bind/named.conf.options", cfgformat.Bind{}, "options {\n\tdirectory \"/var/cache/bind\";\n};\n")
	if !named["bind:options.recursion"].Addable {
		t.Error("bind:options.recursion should be addable")
	}
	for _, k := range []string{"bind:zone.file", "bind:logging.channel", "bind:acl"} {
		if _, ok := named[k]; ok {
			t.Errorf("%s listed for a file without that block", k)
		}
	}
	fd := unset("freediameter", "/etc/freeDiameter/mme.conf", cfgformat.FreeDiameter{}, "Identity = \"mme.localdomain\";\nNo_SCTP;\n")
	if !fd["fd:TcTimer"].Addable {
		t.Error("fd:TcTimer should be addable")
	}
	if _, ok := fd["fd:Identity"]; ok {
		t.Error("a set directive is listed as unset")
	}
	ch := unset("chrony", "/etc/chrony/chrony.conf", cfgformat.Chrony{}, "pool 2.debian.pool.ntp.org iburst\nrtcsync\n")
	if !ch["chrony:makestep"].Addable {
		t.Error("chrony:makestep should be addable")
	}
}

func TestMergePrometheusConfigAndCommandLine(t *testing.T) {
	// prometheus.yml and /etc/default/prometheus share a catalog: each
	// lists only its own kind of setting.
	c := mustDefault(t)
	yml := "global:\n  scrape_interval: 15s\nscrape_configs:\n  - job_name: node\n    static_configs:\n      - targets: ['127.0.0.1:9100']\n        labels:\n          site: lab\n"
	ys, err := cfgformat.YAML{}.Parse(yml)
	if err != nil {
		t.Fatal(err)
	}
	es, err := cfgformat.Env{}.Parse("ARGS=\"--web.listen-address=127.0.0.1:9090\"\n")
	if err != nil {
		t.Fatal(err)
	}
	files := []FileSettings{{Path: "/etc/prometheus/prometheus.yml", Settings: ys}, {Path: "/etc/default/prometheus", Settings: es}}
	fc, st := c.Merge(MergeInput{Component: "prometheus", Path: "/etc/prometheus/prometheus.yml", Files: files})
	if fc == nil || fc.Project != Prometheus {
		t.Fatalf("catalog view = %+v", fc)
	}
	for _, s := range st {
		if s.Doc == "" {
			t.Errorf("%s has no catalog entry", s.Key)
		}
	}
	for _, u := range fc.Unset {
		if strings.HasPrefix(u.Key, "env:") {
			t.Errorf("prometheus.yml lists %s", u.Key)
		}
	}
	fc, st = c.Merge(MergeInput{Component: "prometheus", Path: "/etc/default/prometheus", Files: files})
	if fc == nil || len(st) != 1 || st[0].Doc != "env:ARGS" {
		t.Fatalf("ARGS not documented: %+v", st)
	}
	if len(fc.Unset) != 0 {
		t.Errorf("/etc/default/prometheus lists %d unset settings, first %s", len(fc.Unset), fc.Unset[0].Key)
	}
}
