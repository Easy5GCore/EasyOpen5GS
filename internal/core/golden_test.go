package core

import (
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/golden")

// goldenSet is everything a case renders, keyed by path under the case dir.
func goldenSet(t *testing.T, s Site) map[string]string {
	t.Helper()
	files, err := Render(s)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	out := map[string]string{}
	var index strings.Builder
	for _, f := range files {
		out[strings.TrimPrefix(f.Path, "/")] = f.Content
		fmt.Fprintf(&index, "%s %04o %s\n", f.Path, f.Mode, strings.Join(f.Units, ","))
	}
	out["_files.txt"] = index.String()

	var ls strings.Builder
	for _, l := range Listeners(s) {
		ran := l.RAN
		if ran == "" {
			ran = "-"
		}
		fmt.Fprintf(&ls, "%-5s %-9s %-4s %-15s %5d %s\n", l.NF, l.Role, l.Proto, l.Address, l.Port, ran)
	}
	out["_listeners.txt"] = ls.String()

	n, _ := json.MarshalIndent(Network(s), "", "  ")
	out["_network.json"] = string(n) + "\n"

	en, dis := Units(s)
	out["_units.txt"] = "enable: " + strings.Join(en, " ") + "\ndisable: " + strings.Join(dis, " ") + "\n"
	return out
}

func TestGolden(t *testing.T) {
	for _, c := range goldenCases {
		t.Run(c.name, func(t *testing.T) {
			s, h := c.make()
			if ps := Validate(s, h); HasErrors(ps) {
				t.Fatalf("fixture has errors: %+v", ps)
			}
			got := goldenSet(t, s)
			dir := filepath.Join("testdata", "golden", c.name)
			if *update {
				if err := os.RemoveAll(dir); err != nil {
					t.Fatal(err)
				}
				for p, content := range got {
					fp := filepath.Join(dir, filepath.FromSlash(p))
					if err := os.MkdirAll(filepath.Dir(fp), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(fp, []byte(content), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				return
			}
			seen := map[string]bool{}
			err := filepath.WalkDir(dir, func(fp string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				rel, _ := filepath.Rel(dir, fp)
				rel = filepath.ToSlash(rel)
				seen[rel] = true
				want, _ := os.ReadFile(fp)
				if g, ok := got[rel]; !ok {
					t.Errorf("%s: golden file is no longer rendered", rel)
				} else if g != string(want) {
					t.Errorf("%s differs from golden (run go test -run TestGolden -update):\n%s", rel, firstDiff(string(want), g))
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			for p := range got {
				if !seen[p] {
					t.Errorf("%s: rendered but has no golden file", p)
				}
			}
		})
	}
}

// firstDiff shows the first differing line.
func firstDiff(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := 0; i < len(w) || i < len(g); i++ {
		var wl, gl string
		if i < len(w) {
			wl = w[i]
		}
		if i < len(g) {
			gl = g[i]
		}
		if wl != gl {
			return fmt.Sprintf("line %d:\n  want %q\n  got  %q", i+1, wl, gl)
		}
	}
	return "(no line difference)"
}
