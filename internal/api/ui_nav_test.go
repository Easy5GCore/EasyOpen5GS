package api

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

func TestNavManifestFollowsTheDefinition(t *testing.T) {
	def, err := loadNavDef()
	if err != nil {
		t.Fatal(err)
	}
	all := func(string) bool { return true }
	nav := buildNav(def, nil, all)
	if nav.Product != "easyopen5gs" {
		t.Errorf("product %q", nav.Product)
	}
	var paths []string
	for _, s := range nav.Sections {
		for _, it := range s.Items {
			paths = append(paths, it.Path)
			if it.Scope != "pair" && it.Scope != "node" {
				t.Errorf("%s: scope %q", it.Path, it.Scope)
			}
		}
	}
	var want []string
	for _, s := range def.Sections {
		for _, it := range s.Items {
			want = append(want, it.Path)
		}
	}
	if !slices.Equal(paths, want) {
		t.Errorf("manifest paths %v, definition %v", paths, want)
	}
	for _, p := range []string{"/health", "/services", "/logs", "/system", "/dashboards"} {
		for _, s := range nav.Sections {
			for _, it := range s.Items {
				if it.Path == p && it.Scope != "node" {
					t.Errorf("%s should be a node page", p)
				}
			}
		}
	}
	// Only what the caller may open.
	none := buildNav(def, []navComponent{{"amf", "AMF"}}, func(string) bool { return false })
	if len(none.Sections) != 1 || len(none.Sections[0].Items) != 1 || none.Sections[0].Items[0].Path != "/" {
		t.Errorf("a caller with no permission sees %+v", none)
	}
}

// The grouping of the component pages is the one the sidebar draws: the
// fixture is also checked by navdrift.test.ts against groupComponents.
func TestNavComponentGroupsMatchTheFixture(t *testing.T) {
	b, err := os.ReadFile("../../web/src/lib/testdata/nav.fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx struct {
		Components []struct{ Name, Title string } `json:"components"`
		Groups     []struct {
			Key     string                         `json:"key"`
			Title   string                         `json:"title"`
			Entries []struct{ Name, Title string } `json:"entries"`
		} `json:"groups"`
	}
	if err := json.Unmarshal(b, &fx); err != nil {
		t.Fatal(err)
	}
	def, _ := loadNavDef()
	var comps []navComponent
	for _, c := range fx.Components {
		comps = append(comps, navComponent{c.Name, c.Title})
	}
	nav := buildNav(def, comps, func(string) bool { return true })
	sec := nav.Sections[len(nav.Sections)-1]
	if sec.ID != "components" || len(sec.Items) != len(fx.Groups) {
		t.Fatalf("components section: %+v", sec)
	}
	for i, g := range fx.Groups {
		got := sec.Items[i]
		if got.Label != g.Title || len(got.Children) != len(g.Entries) {
			t.Fatalf("group %d: %+v want %+v", i, got, g)
		}
		for j, e := range g.Entries {
			if c := got.Children[j]; c.Path != "/config/"+e.Name || c.Label != e.Title {
				t.Errorf("group %s entry %d: %+v want %+v", g.Key, j, c, e)
			}
		}
	}
}

// The page sections (web/src/lib/sections.json) are the page's second vertical navbar and its children in the
// manifest: the first child is the page's bare path, the others are <path>?tab=<id>, the labels are the navbar's, the
// steps of a page's own flow are left out, and a section needs its own permission when it names one.
type secKey struct{ Path, Label string }

func TestNavManifestListsThePageSections(t *testing.T) {
	def, err := loadNavDef()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := loadSectionsDef()
	if err != nil {
		t.Fatal(err)
	}
	all := func(string) bool { return true }
	nav := buildNav(def, nil, all)
	items := map[string]UINavItem{}
	for _, s := range nav.Sections {
		for _, it := range s.Items {
			items[it.Path] = it
		}
	}
	for page, pg := range sd.Pages {
		host := page
		if pg.Parent != "" {
			host = pg.Parent
		}
		it, ok := items[host]
		if !ok {
			t.Errorf("%s: sections for a page that is not in the sidebar", page)
			continue
		}
		var want []secKey
		for i, s := range pg.Sections {
			if s.Flow {
				continue
			}
			p := page
			if i > 0 {
				p = page + "?tab=" + s.ID
			}
			want = append(want, secKey{p, s.Label})
		}
		var got []secKey
		for _, c := range it.Children {
			if c.Path == page || len(c.Path) > len(page) && c.Path[:len(page)+1] == page+"?" {
				got = append(got, secKey{c.Path, c.Label})
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: children %v, sections %v", page, got, want)
		}
		if len(got) > 0 && got[0].Path != page {
			t.Errorf("%s: the first child must be the bare path, got %s", page, got[0].Path)
		}
	}
	// A section with its own permission is left out for a caller without it; the others stay.
	noDiag := func(p string) bool { return p != "diag.run" && p != "backup.full" }
	for _, s := range buildNav(def, nil, noDiag).Sections {
		for _, it := range s.Items {
			if it.Path != "/system" {
				continue
			}
			for _, c := range it.Children {
				if c.Path == "/system?tab=diag" || c.Path == "/system?tab=backup" {
					t.Errorf("%s listed without its permission", c.Path)
				}
			}
			if len(it.Children) != 5 {
				t.Errorf("/system children %d, want 5", len(it.Children))
			}
		}
	}
}
