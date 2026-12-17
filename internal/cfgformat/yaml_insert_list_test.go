package cfgformat

import (
	"strings"
	"testing"
)

const amfDoc = `logger:
  level: info
amf:
  ngap:
    server:
      - address: amf.n2.example
  sbi:
    server:
      - address: amf.sbi.example
        port: 7777
      - address: amf2.sbi.example
  metrics:
    server:
      address: 127.0.0.1
`

func TestYAMLInsertListItems(t *testing.T) {
	y := YAML{}
	cases := []struct {
		name, path, value, typ string
		want                   string
	}{
		{"into first item", "amf.ngap.server[0].dev", "eth0", TypeString,
			"      - address: amf.n2.example\n        dev: eth0\n  sbi:"},
		{"[] is the first item", "amf.ngap.server[].port", "38412", TypeInt,
			"      - address: amf.n2.example\n        port: 38412\n"},
		{"into second item", "amf.sbi.server[1].port", "7778", TypeInt,
			"      - address: amf2.sbi.example\n        port: 7778\n  metrics:"},
		{"new item", "amf.sbi.server[2].address", "amf3.sbi.example", TypeString,
			"      - address: amf2.sbi.example\n      - address: amf3.sbi.example\n"},
		{"single mapping is item 0", "amf.metrics.server[0].port", "9090", TypeInt,
			"      address: 127.0.0.1\n      port: 9090\n"},
		{"new list under new block", "amf.ngap.server[0].option.sctp.srto_initial", "3000", TypeInt,
			"        option:\n          sctp:\n            srto_initial: 3000\n"},
		{"new block with a list", "amf.time.t3512.value", "540", TypeInt,
			"  time:\n    t3512:\n      value: 540\n"},
		{"new list", "amf.guami[0].amf_id.region", "2", TypeInt,
			"  guami:\n    - amf_id:\n        region: 2\n"},
		{"list value", "amf.security.integrity_order", "NIA2,NIA1", "list",
			"  security:\n    integrity_order: [\"NIA2\", \"NIA1\"]\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, err := y.yamlInsert(amfDoc, c.path, c.value, c.typ, true)
			if err != nil {
				t.Fatalf("insert %s: %v", c.path, err)
			}
			if !strings.Contains(out, c.want) {
				t.Fatalf("insert %s: missing\n%s\nin\n%s", c.path, c.want, out)
			}
			if _, err := yamlLeaves(out); err != nil {
				t.Fatalf("result doesn't parse: %v", err)
			}
		})
	}
	for _, bad := range []string{"amf.sbi.server[5].port", "amf.ngap.server[0].address", "amf.sbi.server[0].address[0]"} {
		if _, err := y.yamlInsert(amfDoc, bad, "x", TypeString, true); err == nil {
			t.Errorf("insert %s: want an error", bad)
		}
	}
}

func TestYAMLCommentedKeyAtKeyColumn(t *testing.T) {
	content := "logger:\n  file:\n    path: /var/log/open5gs/amf.log\n#  level: info   # fatal|error|warn|info(default)|debug|trace\n\nglobal:\n  max:\n    ue: 1024\n#    peer: 64\n"
	known := map[string]bool{"logger.level": true, "global.max.peer": true, "logger.file.path": true, "global.max.ue": true}
	y := YAML{Known: func(p string) bool { return known[p] }}
	st, err := y.Parse(content)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Setting{}
	for _, s := range st {
		got[s.Key] = s
	}
	for _, k := range []string{"yaml:logger.level", "yaml:global.max.peer"} {
		s, ok := got[k]
		if !ok || s.Enabled {
			t.Errorf("%s: %+v (have %v)", k, s, st)
		}
	}
	out, err := y.Apply(content, []Change{{Key: "yaml:logger.level", Value: "debug", Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "\n  level: debug") {
		t.Errorf("uncommented at the wrong column:\n%s", out)
	}
	if _, err := y.Parse(out); err != nil {
		t.Fatal(err)
	}
}
