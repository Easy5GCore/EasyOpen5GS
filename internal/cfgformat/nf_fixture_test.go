package cfgformat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

const webFixture = "../../web/src/lib/testdata/nf-settings.json"

// Every NF's generated config, read as the settings view reads it: saving
// each row unchanged leaves the file alone, and the settings keys of all NFs
// are written to the web fixture the grouping test reads
// (UPDATE_WEB_FIXTURE=1 rewrites it).
func TestNFConfigsRoundTripAndWebFixture(t *testing.T) {
	files, _ := filepath.Glob("../core/testdata/golden/*/etc/open5gs/*.yaml")
	if len(files) == 0 {
		t.Fatal("no golden NF configs found")
	}
	keys := map[string]map[string]bool{}
	y := YAML{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		nf := strings.TrimSuffix(filepath.Base(f), ".yaml")
		st, err := y.Parse(string(b))
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		var same []Change
		if keys[nf] == nil {
			keys[nf] = map[string]bool{}
		}
		for _, s := range st {
			keys[nf][s.Key] = true
			if s.Enabled {
				same = append(same, Change{Key: s.Key, Value: s.Value, Enabled: true})
			}
		}
		out, err := y.Apply(string(b), same)
		if err != nil || out != string(b) {
			t.Errorf("%s: saving unchanged rows changed the file (%v)", f, err)
		}
	}
	out := map[string][]string{}
	for nf, m := range keys {
		for k := range m {
			out[nf] = append(out[nf], k)
		}
		sort.Strings(out[nf])
	}
	want, _ := json.MarshalIndent(out, "", " ")
	want = append(want, '\n')
	if os.Getenv("UPDATE_WEB_FIXTURE") != "" {
		if err := os.MkdirAll(filepath.Dir(webFixture), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(webFixture, want, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	have, _ := os.ReadFile(webFixture)
	if string(have) != string(want) {
		t.Errorf("%s is out of date: run UPDATE_WEB_FIXTURE=1 go test ./internal/cfgformat", webFixture)
	}
	// the fixture must contain list-of-maps entries (the grouping's input)
	re := regexp.MustCompile(`\[\d+\]\.`)
	if !re.Match(want) {
		t.Error("no list of maps in any NF config")
	}
}
