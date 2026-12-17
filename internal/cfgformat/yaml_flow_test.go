package cfgformat

import (
	"strings"
	"testing"
)

// Items of a flow sequence ([ a, b, c ]) are edited one by one without
// breaking the list (the MME/AMF security orders are written this way).
func TestYAMLFlowSequenceItems(t *testing.T) {
	const in = "mme:\n  security:\n    integrity_order : [ EIA2, EIA1, EIA0 ]\n    ciphering_order : [ EEA0, EEA1, EEA2 ] # preferred first\n  map: { a: x, b: y }\n"
	y := YAML{}
	var changes []Change
	for i, v := range []string{"EIA2", "EIA0", "EIA1"} {
		changes = append(changes, Change{Key: "yaml:mme.security.integrity_order[" + string(rune('0'+i)) + "]", Value: v, Enabled: true})
	}
	for i, v := range []string{"EEA2", "EEA0", "EEA1"} {
		changes = append(changes, Change{Key: "yaml:mme.security.ciphering_order[" + string(rune('0'+i)) + "]", Value: v, Enabled: true})
	}
	changes = append(changes, Change{Key: "yaml:mme.map.b", Value: "z", Enabled: true})
	out, err := y.Apply(in, changes)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"    integrity_order : [ EIA2, EIA0, EIA1 ]\n",
		"    ciphering_order : [ EEA2, EEA0, EEA1 ] # preferred first\n",
		"  map: { a: x, b: z }\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	st, err := y.Parse(out)
	if err != nil {
		t.Fatalf("result does not parse: %v", err)
	}
	got := map[string]string{}
	for _, s := range st {
		got[s.Key] = s.Value
	}
	if got["yaml:mme.security.ciphering_order[2]"] != "EEA1" || got["yaml:mme.map.a"] != "x" {
		t.Errorf("parsed back wrong: %v", got)
	}
}

// A value that needs quoting inside a flow collection is quoted.
func TestYAMLFlowSequenceQuotes(t *testing.T) {
	out, err := YAML{}.Apply("l: [ a, b ]\n", []Change{{Key: "yaml:l[0]", Value: "x, y", Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	if out != "l: [ \"x, y\", b ]\n" {
		t.Errorf("got %q", out)
	}
}
