package api

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"sync"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/web"
)

// GET /ui/nav: the web UI's navigation as data, for EasyManager's console
// (EasyManager architecture 10): the same definition the sidebar draws
// (web/src/lib/nav.json), plus the core's component configuration pages,
// grouped like the sidebar groups them.

// UINav is the navigation manifest.
type UINav struct {
	Product  string         `json:"product" example:"easyopen5gs"`
	Sections []UINavSection `json:"sections"`
}

// UINavSection is a titled group of items.
type UINavSection struct {
	ID    string      `json:"id" example:"monitoring"`
	Title string      `json:"title" doc:"The section's title (empty for the first section)"`
	Items []UINavItem `json:"items"`
}

// UINavItem is a page, or (path empty) a group of pages.
type UINavItem struct {
	Path       string      `json:"path" doc:"The page's route on this node, e.g. /network; empty for a group header that only has children"`
	Label      string      `json:"label"`
	Icon       string      `json:"icon" doc:"A lucide icon name"`
	Permission string      `json:"permission,omitempty" required:"false" doc:"The permission the page needs (the manifest lists only items the caller holds)"`
	Scope      string      `json:"scope" enum:"pair,node" doc:"pair: the pair's active node serves the page; node: each node has its own (health, services, logs, system, network...)"`
	Exact      bool        `json:"exact,omitempty" required:"false" doc:"The item is active only on exactly its path"`
	Children   []UINavItem `json:"children,omitempty" required:"false" doc:"The pages of a group"`
}

type navDefinition struct {
	Sections []struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		Items []struct {
			Path       string `json:"path"`
			Label      string `json:"label"`
			Icon       string `json:"icon"`
			Permission string `json:"permission"`
			Scope      string `json:"scope"`
			Exact      bool   `json:"exact"`
		} `json:"items"`
	} `json:"sections"`
	ComponentGroups []struct {
		Key     string   `json:"key"`
		Title   string   `json:"title"`
		Members []string `json:"members"`
	} `json:"componentGroups"`
	ComponentsHidden []string `json:"componentsHidden"`
	ComponentsIcon   string   `json:"componentsIcon"`
}

// sectionsDefinition is web/src/lib/sections.json: the sections of the pages that have a second vertical navbar.
type sectionsDefinition struct {
	Pages map[string]struct {
		Parent   string `json:"parent"`
		Sections []struct {
			ID         string `json:"id"`
			Label      string `json:"label"`
			Flow       bool   `json:"flow"`
			Permission string `json:"permission"`
		} `json:"sections"`
	} `json:"pages"`
}

var (
	secOnce sync.Once
	secDef  sectionsDefinition
	secErr  error
)

func loadSectionsDef() (*sectionsDefinition, error) {
	secOnce.Do(func() { secErr = json.Unmarshal(web.SectionsJSON, &secDef) })
	return &secDef, secErr
}

// sectionChildren are the pages sections as children of the page's item: the first is the page's bare path (its
// default section), then <path>?tab=<id> for the others. Steps of a page's own flow (Review, Deploy) are not listed.
// A section lists with its own permission, the parent's otherwise; only those the caller holds.
func sectionChildren(it UINavItem, page string, can func(string) bool) []UINavItem {
	sd, err := loadSectionsDef()
	if err != nil {
		return nil
	}
	pg, ok := sd.Pages[page]
	if !ok {
		return nil
	}
	var out []UINavItem
	for i, s := range pg.Sections {
		if s.Flow {
			continue
		}
		perm := it.Permission
		if s.Permission != "" {
			perm = s.Permission
		}
		if perm != "" && !can(perm) {
			continue
		}
		path := page
		if i > 0 {
			path = page + "?tab=" + s.ID
		}
		out = append(out, UINavItem{Path: path, Label: s.Label, Icon: it.Icon, Permission: perm, Scope: it.Scope, Exact: true})
	}
	return out
}

var (
	navOnce sync.Once
	navDef  navDefinition
	navErr  error
)

func loadNavDef() (*navDefinition, error) {
	navOnce.Do(func() { navErr = json.Unmarshal(web.NavJSON, &navDef) })
	return &navDef, navErr
}

// navComponent is a managed component as the sidebar lists it.
type navComponent struct{ Name, Title string }

var shortTitleRe = regexp.MustCompile(`\s*\(.*\)\s*$`)

// navTitle is the sidebar title of a component: "SMF (PGW-C)" is "SMF" for the
// network functions (the first four groups), the title otherwise.
func navTitle(def *navDefinition, name, title string) string {
	for i, g := range def.ComponentGroups {
		if i >= 4 {
			break
		}
		for _, m := range g.Members {
			if m == name {
				if short := strings.TrimSpace(shortTitleRe.ReplaceAllString(title, "")); short != "" {
					return short
				}
			}
		}
	}
	return title
}

// buildNav is the manifest for a caller who holds can's permissions, with
// the given managed components.
func buildNav(def *navDefinition, comps []navComponent, can func(string) bool) UINav {
	out := UINav{Product: "easyopen5gs", Sections: []UINavSection{}}
	for _, s := range def.Sections {
		sec := UINavSection{ID: s.ID, Title: s.Title, Items: []UINavItem{}}
		for _, it := range s.Items {
			if it.Permission != "" && !can(it.Permission) {
				continue
			}
			item := UINavItem{Path: it.Path, Label: it.Label, Icon: it.Icon, Permission: it.Permission, Scope: it.Scope, Exact: it.Exact}
			item.Children = sectionChildren(item, it.Path, can)
			if sd, err := loadSectionsDef(); err == nil {
				for page, pg := range sd.Pages {
					if pg.Parent == it.Path {
						item.Children = append(item.Children, sectionChildren(item, page, can)...)
					}
				}
			}
			sec.Items = append(sec.Items, item)
		}
		if len(sec.Items) > 0 {
			out.Sections = append(out.Sections, sec)
		}
	}
	if !can("config.read") {
		return out
	}
	hidden := map[string]bool{}
	for _, h := range def.ComponentsHidden {
		hidden[h] = true
	}
	by := map[string]navComponent{}
	known := map[string]bool{}
	for _, c := range comps {
		if !hidden[c.Name] {
			by[c.Name] = c
		}
	}
	var other []string
	for _, g := range def.ComponentGroups {
		for _, m := range g.Members {
			known[m] = true
		}
	}
	for _, c := range comps {
		if !hidden[c.Name] && !known[c.Name] {
			other = append(other, c.Name)
		}
	}
	type grp struct {
		key, title string
		members    []string
	}
	groups := []grp{}
	for _, g := range def.ComponentGroups {
		groups = append(groups, grp{g.Key, g.Title, g.Members})
	}
	groups = append(groups, grp{"other", "Other", other})
	sec := UINavSection{ID: "components", Title: "Components", Items: []UINavItem{}}
	for _, g := range groups {
		item := UINavItem{Label: g.title, Icon: def.ComponentsIcon, Permission: "config.read", Scope: "pair", Children: []UINavItem{}}
		for _, m := range g.members {
			if c, ok := by[m]; ok {
				item.Children = append(item.Children, UINavItem{Path: "/config/" + c.Name, Label: navTitle(def, c.Name, c.Title), Icon: def.ComponentsIcon,
					Permission: "config.read", Scope: "pair"})
			}
		}
		if len(item.Children) > 0 {
			sec.Items = append(sec.Items, item)
		}
	}
	if len(sec.Items) > 0 {
		out.Sections = append(out.Sections, sec)
	}
	return out
}

func (s *Server) registerUINav() {
	huma.Register(s.api, huma.Operation{OperationID: "getUINav", Method: http.MethodGet, Path: "/ui/nav", Tags: []string{"ui"},
		Summary: "The web UI's navigation, for EasyManager's console",
		Description: "The sidebar's sections and items (the same definition AppShell draws: web/src/lib/nav.json), only those the caller may open, " +
			"and a Components section with the managed components' configuration pages (/config/<name>) grouped like the sidebar groups them. " +
			"scope says whether the pair's active node serves a page (pair) or each node has its own (node). Any signed-in user."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body UINav }, error) {
			p, err := require(ctx, "")
			if err != nil {
				return nil, err
			}
			def, err := loadNavDef()
			if err != nil {
				return nil, s.internal(err)
			}
			var comps []navComponent
			if s.d.Config2 != nil {
				for _, c := range s.d.Config2.Components() {
					comps = append(comps, navComponent{Name: c.Name, Title: c.Title})
				}
			}
			return &struct{ Body UINav }{Body: buildNav(def, comps, func(perm string) bool { return p.Can(auth.Permission(perm)) })}, nil
		})
}
