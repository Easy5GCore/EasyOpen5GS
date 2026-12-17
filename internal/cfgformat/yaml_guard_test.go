package cfgformat

import (
	"strings"
	"testing"
)

func TestCheckYAMLShape(t *testing.T) {
	before := "upf:\n  pfcp:\n    server:\n      - address: upf.example\n    client:\n      smf:\n        - address: smf.example\n  time:\n    t3512:\n      value: 540\n  level: info\n"
	cases := []struct {
		name, after string
		off         map[string]bool
		want        string // substring of the error; "" = accepted
	}{
		{"value edited", strings.Replace(before, "info", "debug", 1), nil, ""},
		{"key added", before + "  extra: 1\n", nil, ""},
		{"mapping flattened", strings.Replace(before, "    client:\n      smf:\n        - address: smf.example\n", "    client: x\n", 1), nil, "replace the block upf.pfcp.client"},
		{"list flattened", strings.Replace(before, "    server:\n      - address: upf.example\n", "    server: upf.example\n", 1), nil, "replace the block upf.pfcp.server"},
		{"subkey dropped", strings.Replace(before, "    t3512:\n      value: 540\n", "    t3512: {}\n", 1), nil, "remove upf.time.t3512.value"},
		{"block emptied by switching off its keys", strings.Replace(before, "      value: 540\n", "#      value: 540\n", 1), map[string]bool{"upf.time.t3512.value": true}, ""},
		{"block emptied silently", strings.Replace(before, "      value: 540\n", "", 1), nil, "remove upf.time.t3512.value"},
		{"key switched off", strings.Replace(before, "  level: info\n", "#  level: info\n", 1), map[string]bool{"upf.level": true}, ""},
		{"other key switched off", strings.Replace(before, "  level: info\n", "#  level: info\n", 1), map[string]bool{"upf.time": true}, "remove upf.level"},
	}
	for _, c := range cases {
		err := CheckYAMLShape(before, c.after, c.off)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: refused: %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
	// An empty block may be filled in.
	if err := CheckYAMLShape("upf:\n  pfcp:\n    client:\n", "upf:\n  pfcp:\n    client:\n      smf:\n        - address: smf.example\n", nil); err != nil {
		t.Errorf("filling an empty block refused: %v", err)
	}
}

func TestYAMLShape(t *testing.T) {
	got, err := YAMLShape("mme:\n  time:\n#    t3402:\n  s1ap:\n    server:\n      - address: a\n  empty: \"\"\n  n: 1\n")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"mme": ShapeMapping, "mme.time": ShapeNull, "mme.s1ap": ShapeMapping, "mme.s1ap.server": ShapeSequence,
		"mme.s1ap.server[0]": ShapeMapping, "mme.s1ap.server[0].address": ShapeScalar, "mme.empty": ShapeNull, "mme.n": ShapeScalar}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %q, want %q", k, got[k], v)
		}
	}
	if len(got) != len(want) {
		t.Errorf("paths: %v", got)
	}
}
