package catalog

import (
	"strings"

	"github.com/paulmataruso/easyopen5gs/internal/cfgformat"
)

// FileSettings is one parsed file of a component.
type FileSettings struct {
	Path     string
	Settings []cfgformat.Setting
}

// MergeInput describes the file whose settings are merged with the catalog.
type MergeInput struct {
	Component string
	// Path is the file being shown.
	Path string
	// Entry is the component's main file (e.g. amf.yaml), if any.
	Entry string
	// Files are all parsed files of the component documented by the same
	// project, including Path. A component may span several files: a
	// setting set in any of them is not "unset".
	Files []FileSettings
	// AllModules also lists the parameters of documented modules the
	// component doesn't load (they can't be added until the module is).
	AllModules bool
}

// FileCatalog is the catalog view of one file.
type FileCatalog struct {
	Project string `json:"project"`
	Title   string `json:"title"`
	// Home is true when settings that are not set anywhere are listed in
	// this file (where they would be added).
	Home bool `json:"home"`
	// Modules lists documented modules: the loaded ones, plus all documented
	// ones with AllModules.
	Modules []ModuleState `json:"modules,omitempty"`
	// Unset lists the catalog settings this file can show although it
	// doesn't set them.
	Unset []UnsetItem `json:"unset"`
}

// ModuleState is a module and where it is loaded.
type ModuleState struct {
	Name   string `json:"name"`
	Loaded bool   `json:"loaded"`
	// File loads the module (empty when not loaded).
	File      string   `json:"file,omitempty"`
	Condition []string `json:"condition,omitempty"`
	// Here is true when this file loads the module (its parameters are
	// added here).
	Here   bool `json:"here,omitempty"`
	Params int  `json:"params"`
}

// UnsetItem is a catalog setting that the file doesn't set.
type UnsetItem struct {
	// Key is the setting key to create; inside a YAML list it names the
	// item ("yaml:amf.sbi.server[1].port").
	Key string `json:"key"`
	// Doc is the catalog key documenting it when it differs from Key
	// ("yaml:amf.sbi.server[].port").
	Doc string `json:"doc,omitempty"`
	// SetIn names another file of the component that sets it.
	SetIn   string `json:"set_in,omitempty"`
	Managed bool   `json:"managed,omitempty"`
	// Addable is true when the GUI can add the setting to this file.
	Addable bool `json:"addable"`
	// Reason explains why it can't be added.
	Reason string `json:"reason,omitempty"`
}

// Merge annotates the file's settings with their catalog keys and managed
// flags, and lists the catalog settings that are not set. Settings that no
// file of the component sets are listed in their home file (the single
// config file of the component).
func (c *Catalog) Merge(in MergeInput) (*FileCatalog, []cfgformat.Setting) {
	projName := ProjectFor(in.Component, in.Path)
	p := c.projects[projName]
	var own []cfgformat.Setting
	for _, f := range in.Files {
		if f.Path == in.Path {
			own = f.Settings
		}
	}
	if p == nil {
		return nil, own
	}
	out := make([]cfgformat.Setting, len(own))
	copy(out, own)
	for i := range out {
		if k := p.Resolve(in.Component, out[i].Key); k != "" {
			out[i].Doc = k
			out[i].Managed = c.Managed(in.Component, k)
			if e, ok := p.Lookup(in.Component, out[i].Key); ok {
				markBlock(&out[i], e)
			}
		}
	}
	fc := &FileCatalog{Project: projName, Title: p.Title, Unset: []UnsetItem{}}

	// Where each catalog key is set in the component.
	setIn := map[string]string{}
	for _, f := range in.Files {
		for _, s := range f.Settings {
			if k := p.Resolve(in.Component, s.Key); k != "" {
				if cur, ok := setIn[k]; !ok || cur != in.Path && f.Path == in.Path {
					setIn[k] = f.Path
				}
			}
		}
	}
	item := func(e Entry, home bool, addable bool, reason string) {
		where, set := setIn[e.Key]
		if where == in.Path || !home || e.Pattern || e.Internal && !set {
			return
		}
		it := UnsetItem{Key: e.Key, Managed: c.Managed(in.Component, e.Key), Addable: addable && !set, Reason: reason}
		if set {
			it.SetIn = where
			it.Addable, it.Reason = false, ""
		}
		fc.Unset = append(fc.Unset, it)
	}

	if projName == MariaDB {
		// Server options are listed in the files with settings in a server
		// section ([mysqld], [mariadb], [server]...; not [galera] or
		// [embedded], which have files of their own), client options in
		// those with settings in a client section.
		has := map[string]bool{}
		for _, s := range own {
			sec := strings.ToLower(s.Section)
			if s.Kind == "ini" && !strings.HasPrefix(sec, "galera") && !strings.HasPrefix(sec, "embedded") {
				has[MariaDBGroup(sec)] = true
			}
		}
		for _, e := range p.For(in.Component) {
			home := has[e.Section]
			fc.Home = fc.Home || home
			item(e, home, home, "")
		}
		return fc, out
	}
	fc.Home = true
	have := ownKeys(out)
	inst := yamlInstances(out)
	// named.conf: statements are added inside the options and logging
	// blocks the file has (zones and top-level blocks in Advanced mode).
	blocks := map[string]bool{"include": true}
	for _, s := range out {
		if s.Kind == "bind" {
			blocks[strings.SplitN(s.Section, " ", 2)[0]] = true
		}
	}
	// A project documenting a program's config file and its command line
	// (prometheus.yml and /etc/default/prometheus) lists each in its file.
	envFile := strings.HasPrefix(in.Path, "/etc/default/")
	for _, e := range p.For(in.Component) {
		if e.Type == TypeSection || e.Pattern || (e.Kind == "env") != envFile {
			continue
		}
		if e.Kind == "bind" {
			block, _, nested := strings.Cut(strings.TrimPrefix(e.Key, "bind:"), ".")
			if block == "zone" || nested && !blocks[block] || !nested && block != "include" {
				continue
			}
		}
		if e.Kind == "yaml" && strings.Contains(e.Key, "[]") {
			// One row per list item the file has (or for the first item
			// when the list is missing).
			for _, k := range expandInstances(e.Key, inst, have) {
				if have[k] {
					continue
				}
				it := UnsetItem{Key: k, Managed: c.Managed(in.Component, e.Key), Addable: true}
				if k != e.Key {
					it.Doc = e.Key
				}
				fc.Unset = append(fc.Unset, it)
			}
			continue
		}
		item(e, true, true, "")
	}
	return fc, out
}

// BlockNoToggle explains a block row (see cfgformat.TypeBlock).
const BlockNoToggle = "A block of settings: set its keys in their own rows, or edit the block in Advanced mode."

// markBlock turns an empty YAML key that the catalog documents as a block
// (a mapping such as upf.pfcp.client or mme.time) into a block row: the
// form never offers a value box for it, which would turn the mapping into
// a single value. A block that also takes a single value (freeDiameter: a
// file path) keeps its value box while the file gives one.
func markBlock(s *cfgformat.Setting, e Entry) {
	if s.Kind != "yaml" || e.Type != TypeSection || strings.TrimSpace(s.Value) != "" {
		return
	}
	s.Type = cfgformat.TypeBlock
	s.NoToggle = BlockNoToggle
}

// ownKeys are the file's setting keys without "#n" suffixes and without
// the index of a list of scalars ("server[0].address[1]" -> "server[0].address").
func ownKeys(st []cfgformat.Setting) map[string]bool {
	out := map[string]bool{}
	for _, s := range st {
		k := s.Key
		if i := strings.LastIndex(k, "#"); i > 0 {
			k = k[:i]
		}
		for strings.HasSuffix(k, "]") {
			i := strings.LastIndex(k, "[")
			if i < 0 {
				break
			}
			k = k[:i]
		}
		out[k] = true
	}
	return out
}

// yamlInstances maps each list of the file ("yaml:amf.sbi.server[]") to
// its items ("yaml:amf.sbi.server[0]", "yaml:amf.sbi.server[1]").
func yamlInstances(st []cfgformat.Setting) map[string][]string {
	out := map[string][]string{}
	seen := map[string]bool{}
	for _, s := range st {
		if s.Kind != "yaml" {
			continue
		}
		k := s.Key
		if i := strings.LastIndex(k, "#"); i > 0 {
			k = k[:i]
		}
		for _, m := range listIndexRe.FindAllStringIndex(k, -1) {
			if m[1] == len(k) {
				break // a list of scalars
			}
			item := k[:m[1]]
			if seen[item] {
				continue
			}
			seen[item] = true
			list := k[:m[0]] + "[]"
			out[list] = append(out[list], item)
		}
	}
	return out
}

// expandInstances turns a catalog key with list markers into the keys of
// the matching items of the file: the items the file has, the first item
// of a list the file lacks, or the single mapping a file gives where a list
// is accepted ("metrics: server: address:").
func expandInstances(key string, inst map[string][]string, own map[string]bool) []string {
	i := strings.Index(key, "[]")
	if i < 0 {
		return []string{key}
	}
	parent, rest := key[:i], key[i+2:]
	items := inst[parent+"[]"]
	if len(items) == 0 {
		single := false
		for k := range own {
			if strings.HasPrefix(k, parent+".") {
				single = true
				break
			}
		}
		if single {
			items = []string{parent}
		} else {
			items = []string{parent + "[0]"}
		}
	}
	var out []string
	for _, it := range items {
		out = append(out, expandInstances(it+rest, inst, own)...)
	}
	return out
}
