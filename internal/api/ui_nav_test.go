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
