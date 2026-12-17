package configengine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paulmataruso/easyopen5gs/internal/catalog"
	"github.com/paulmataruso/easyopen5gs/internal/cfgformat"
)

// goldenYAML returns the rendered Globex Open5GS configs of every core
// golden: component -> path -> content (one golden per component suffices
// for the shape, but every layout is checked).
func goldenYAML(t *testing.T) map[string]string {
	t.Helper()
	files, err := filepath.Glob("../core/testdata/golden/*/etc/open5gs/*.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no golden configs: %v", err)
	}
	out := map[string]string{}
	for _, fp := range files {
		b, err := os.ReadFile(fp)
		if err != nil {
			t.Fatal(err)
		}
		out[fp] = string(b)
	}
	return out
}

func componentOf(fp string) (string, string) {
	base := filepath.Base(fp)
	return strings.TrimSuffix(base, ".yaml"), "/etc/open5gs/" + base
}

// The settings form gets a block row (never a value box) for an empty
// mapping key the catalog documents as a block: SGW-U and UPF pfcp.client,
// MME time. freeDiameter, a block that also takes a file path, keeps its
// value box while it holds the path.
func TestGoldenEmptyBlocksAreBlockRows(t *testing.T) {
	cat, err := catalog.Default()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"sgwu yaml:sgwu.pfcp.client": false, "upf yaml:upf.pfcp.client": false, "mme yaml:mme.time": false}
	for fp, content := range goldenYAML(t) {
		comp, path := componentOf(fp)
		st, err := formatFor(comp, path).Parse(content)
		if err != nil {
			t.Fatalf("%s: %v", fp, err)
		}
		_, merged := cat.Merge(catalog.MergeInput{Component: comp, Path: path, Files: []catalog.FileSettings{{Path: path, Settings: st}}})
		for _, s := range merged {
			e, documented := cat.Project(catalog.ProjectFor(comp, path)).Lookup(comp, s.Key)
			emptySection := documented && e.Type == catalog.TypeSection && s.Value == ""
			if emptySection != (s.Type == cfgformat.TypeBlock) {
				t.Errorf("%s %s: type %q (catalog %q, value %q)", fp, s.Key, s.Type, e.Type, s.Value)
			}
			if s.Type == cfgformat.TypeBlock && s.NoToggle == "" {
				t.Errorf("%s %s: a block row needs its no-toggle reason", fp, s.Key)
			}
			if _, ok := want[comp+" "+s.Key]; ok && s.Type == cfgformat.TypeBlock {
				want[comp+" "+s.Key] = true
			}
			if strings.HasSuffix(s.Key, ".freeDiameter") && s.Value != "" && s.Type != cfgformat.TypeString {
				t.Errorf("%s %s: the file path lost its value box (%q)", fp, s.Key, s.Type)
			}
		}
	}
	for k, seen := range want {
		if !seen {
			t.Errorf("%s: not a block row in any golden", k)
		}
	}
}

// A form save on the real configs: giving a block a value is refused; the
// edits the form does offer (values, switching keys off, filling a block
// key by key) pass the shape guard.
func TestGoldenFormSaveKeepsBlocks(t *testing.T) {
	for fp, content := range goldenYAML(t) {
		comp, path := componentOf(fp)
		f := formatFor(comp, path)
		st, err := f.Parse(content)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range st {
			if !s.Enabled || strings.Contains(s.Value, "«secret:") {
				continue
			}
			if blockSetting(comp, path, s) {
				for _, v := range []string{"x", ""} {
					_, _, err := settingsEdit(comp, path, f, content, content, []cfgformat.Change{{Key: s.Key, Value: v, Enabled: v == ""}})
					if v == "x" && (err == nil || !strings.Contains(err.Error(), "block of settings")) {
						t.Errorf("%s %s: value for a block: %v", fp, s.Key, err)
					}
					if v == "" && err != nil {
						t.Errorf("%s %s: unchanged block refused: %v", fp, s.Key, err)
					}
				}
				continue
			}
			// The same value again, and switched off where the form allows it.
			if _, _, err := settingsEdit(comp, path, f, content, content, []cfgformat.Change{{Key: s.Key, Value: s.Value, Enabled: true}}); err != nil {
				t.Errorf("%s %s: unchanged value refused: %v", fp, s.Key, err)
			}
			if s.NoToggle == "" {
				_, _, err := settingsEdit(comp, path, f, content, content, []cfgformat.Change{{Key: s.Key, Value: s.Value, Enabled: false}})
				if err != nil && (strings.Contains(err.Error(), "replace the block") || strings.Contains(err.Error(), "did not show")) {
					t.Errorf("%s %s: switching off refused by the shape guard: %v", fp, s.Key, err)
				}
			}
		}
	}
	// Filling pfcp.client key by key turns the empty block into a mapping.
	for fp, content := range goldenYAML(t) {
		comp, path := componentOf(fp)
		if comp != "upf" {
			continue
		}
		next, _, err := settingsEdit(comp, path, formatFor(comp, path), content, content, []cfgformat.Change{
			{Key: "yaml:upf.pfcp.client.smf[0].address", Value: "smf.example.org", Enabled: true, Create: true}})
		if err != nil {
			t.Fatalf("%s: %v", fp, err)
		}
		shape, _ := cfgformat.YAMLShape(next)
		if shape["upf.pfcp.client"] != cfgformat.ShapeMapping || shape["upf.pfcp.server"] != cfgformat.ShapeSequence {
			t.Errorf("%s: client %q, server %q", fp, shape["upf.pfcp.client"], shape["upf.pfcp.server"])
		}
	}
}
