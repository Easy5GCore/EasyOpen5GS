package backup

import (
	"path"
	"strings"
	"testing"

	"github.com/paulmataruso/easyopen5gs/internal/configengine"
)

// covered reports whether a full backup copies (and a restore writes
// back) the managed file p, which may be a pattern.
func covered(p string) bool {
	src, rel, ok := sourceOf(p)
	if !ok {
		return false
	}
	if rel == "" {
		return true
	}
	if skipped(rel, src.Skip) || skipped(rel, src.KeepHost) {
		return false
	}
	if len(src.Include) == 0 {
		return true
	}
	for _, inc := range src.Include {
		if inc == rel {
			return true
		}
		if ok, _ := path.Match(inc, rel); ok {
			return true
		}
	}
	return false
}

// Every file the configuration engine manages is in a full backup, so the
// operator's hand edits come back with a restore.
func TestSourcesCoverManagedFiles(t *testing.T) {
	n := 0
	for _, c := range configengine.DefaultComponents() {
		var files []string
		for _, inc := range c.Include {
			files = append(files, path.Join(c.Root, inc))
		}
		files = append(files, c.Files...)
		for _, f := range files {
			n++
			if !covered(f) {
				t.Errorf("component %s: %s is not in a full backup (add it to dirSources)", c.Name, f)
			}
		}
	}
	if n < 10 {
		t.Fatalf("only %d managed files", n)
	}
	for _, s := range dirSources {
		if strings.HasSuffix(s.Path, "/") {
			t.Errorf("%s: no trailing slash", s.Path)
		}
	}
}
