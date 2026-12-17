package cfgformat

import (
	"strings"
	"testing"
)

func lineOf(t *testing.T, content, needle string) int {
	t.Helper()
	for i, l := range strings.Split(content, "\n") {
		if strings.Contains(l, needle) {
			return i + 1
		}
	}
	t.Fatalf("%q not found in:\n%s", needle, content)
	return 0
}

func settingByKey(t *testing.T, st []Setting, key string) Setting {
	t.Helper()
	for _, s := range st {
		if s.Key == key {
			return s
		}
	}
	t.Fatalf("setting %s not found", key)
	return Setting{}
}

const yamlCfg = `## HSS Parameters
hss:
  transport: "TCP"
  # Port to listen on
  bind_port: 3868
  sctp:
    rtoMax: 5000
  # trailing comment of hss

api:
    page_size: 200 # comment

redis:
  host: localhost
`

func TestYAMLCreate(t *testing.T) {
	y := YAML{}
	out, err := y.Apply(yamlCfg, []Change{{Key: "yaml:hss.MCC", Create: true, Enabled: true, Value: "001", Type: TypeString}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "    rtoMax: 5000\n  MCC: \"001\"\n  # trailing comment of hss") {
		t.Errorf("hss.MCC misplaced:\n%s", out)
	}
	// Nested key under an existing mapping, keeping that block's indentation.
	out, err = y.Apply(yamlCfg, []Change{{Key: "yaml:api.enable_insecure_auc", Create: true, Enabled: true, Value: "false", Type: TypeBool}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "    page_size: 200 # comment\n    enable_insecure_auc: false\n") {
		t.Errorf("api key misplaced:\n%s", out)
	}
	// Missing parents are created.
	out, err = y.Apply(yamlCfg, []Change{{Key: "yaml:hss.roaming.inbound.reject_unknown_imsis_with", Create: true, Enabled: true, Value: "IMSI_UNKNOWN", Type: TypeString}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "  roaming:\n    inbound:\n      reject_unknown_imsis_with: IMSI_UNKNOWN\n") {
		t.Errorf("nested parents not created:\n%s", out)
	}
	// New top-level section at the end; lists in flow style.
	out, err = y.Apply(yamlCfg, []Change{
		{Key: "yaml:geored.endpoints", Create: true, Enabled: true, Value: `["http://a:8080", "http://b:8080"]`, Type: "list"},
		{Key: "yaml:geored.enabled", Create: true, Enabled: true, Value: "true", Type: TypeBool},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out, "redis:\n  host: localhost\ngeored:\n  endpoints: [\"http://a:8080\", \"http://b:8080\"]\n  enabled: true\n") {
		t.Errorf("top-level section misplaced:\n%s", out)
	}
	st, err := y.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if s := settingByKey(t, st, "yaml:geored.endpoints[1]"); s.Value != "http://b:8080" {
		t.Errorf("list item = %+v", s)
	}
	// Comments and the rest of the file are untouched.
	if !strings.Contains(out, "  # Port to listen on\n  bind_port: 3868\n") || !strings.HasPrefix(out, "## HSS Parameters\n") {
		t.Errorf("comments lost:\n%s", out)
	}
	// Existing keys and list paths are refused.
	if _, err := y.Apply(yamlCfg, []Change{{Key: "yaml:hss.sctp", Create: true, Value: "1", Type: TypeInt}}); err == nil {
		t.Error("creating an existing mapping key was accepted")
	}
	if _, err := y.Apply(yamlCfg, []Change{{Key: "yaml:hss.bind_ip[0]", Create: true, Value: "1.2.3.4"}}); err == nil {
		t.Error("creating a list item path was accepted")
	}
	if _, err := y.Apply(yamlCfg, []Change{{Key: "yaml:hss.bind_port.x", Create: true, Value: "1"}}); err == nil {
		t.Error("creating a key under a scalar was accepted")
	}
}

func TestINICreate(t *testing.T) {
	n := INI{}
	cfg := "[upf]\n# media address\ninterface = 192.0.2.1\nport-min = 30000\n\n[other]\nx = 1\n"
	out, err := n.Apply(cfg, []Change{{Key: "ini:upf.port-max", Create: true, Enabled: true, Section: "upf", Name: "port-max", Value: "40000"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "port-min = 30000\nport-max = 40000\n\n[other]") {
		t.Errorf("port-max misplaced:\n%s", out)
	}
	st, _ := n.Parse(out)
	if s := settingByKey(t, st, "ini:upf.port-max"); s.Value != "40000" || s.Section != "upf" {
		t.Errorf("port-max = %+v", s)
	}
	out, err = n.Apply(cfg, []Change{{Key: "ini:new.k", Create: true, Enabled: true, Section: "new", Name: "k", Value: "v"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out, "x = 1\n\n[new]\nk = v\n") {
		t.Errorf("new section not appended:\n%s", out)
	}
}
