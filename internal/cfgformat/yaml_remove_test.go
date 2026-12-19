package cfgformat

import (
	"strings"
	"testing"
)

const poolsDoc = `upf:
    pfcp:
      server:
        - address: 192.0.2.10
    session:
        - subnet: 192.0.2.0/24
          gateway: 192.0.2.1
          dnn: internet
          dev: ogstun
        # the IMS pool
        - subnet: 198.51.100.0/24
          gateway: 198.51.100.1
          dnn: ims
          dev: ogstun

        - subnet: 203.0.113.0/24
          dnn: extra
    metrics:
      server:
        - address: 192.0.2.10
`

func TestYAMLRemoveEntry(t *testing.T) {
	y := YAML{}
	out, err := y.Apply(poolsDoc, []Change{{Key: "yaml:upf.session[1]", Kind: KindRemoveEntry}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "ims") || strings.Contains(out, "198.51.100") {
		t.Fatalf("entry still there:\n%s", out)
	}
	for _, keep := range []string{"dnn: internet", "dnn: extra", "metrics:", "pfcp:"} {
		if !strings.Contains(out, keep) {
			t.Fatalf("%q lost:\n%s", keep, out)
		}
	}
	st, _ := y.Parse(out)
	got := map[string]bool{}
	for _, s := range st {
		got[s.Key] = true
	}
	if !got["yaml:upf.session[1].dnn"] || got["yaml:upf.session[2].dnn"] {
		t.Fatalf("entries not renumbered: %v", got)
	}
	// first and last entries, and the only one
	if _, err := y.Apply(poolsDoc, []Change{{Key: "yaml:upf.session[0]", Kind: KindRemoveEntry}, {Key: "yaml:upf.session[0]", Kind: KindRemoveEntry}, {Key: "yaml:upf.session[0]", Kind: KindRemoveEntry}}); err != nil {
		t.Fatal(err)
	}
	if _, err := y.Apply(poolsDoc, []Change{{Key: "yaml:upf.session[7]", Kind: KindRemoveEntry}}); err == nil {
		t.Fatal("missing entry accepted")
	}
}

// Rendering a file and saving each row unchanged leaves the file as it was,
// and an entry added key by key is read back as one entry.
func TestYAMLEntryRoundTripAndAdd(t *testing.T) {
	y := YAML{}
	st, err := y.Parse(poolsDoc)
	if err != nil {
		t.Fatal(err)
	}
	var same []Change
	for _, s := range st {
		same = append(same, Change{Key: s.Key, Value: s.Value, Enabled: s.Enabled})
	}
	out, err := y.Apply(poolsDoc, same)
	if err != nil || out != poolsDoc {
		t.Fatalf("unchanged save differs (%v):\n%s", err, out)
	}
	add := []Change{
		{Key: "yaml:upf.session[3].subnet", Value: "192.0.2.128/25", Enabled: true, Create: true, Type: TypeString},
		{Key: "yaml:upf.session[3].dnn", Value: "voice", Enabled: true, Create: true, Type: TypeString},
	}
	out, err = y.Apply(poolsDoc, add)
	if err != nil {
		t.Fatal(err)
	}
	st, _ = y.Parse(out)
	n := 0
	for _, s := range st {
		if strings.HasPrefix(s.Key, "yaml:upf.session[3].") {
			n++
		}
	}
	if n != 2 || !strings.Contains(out, "dnn: voice") {
		t.Fatalf("added entry not read back as one entry:\n%s", out)
	}
}
