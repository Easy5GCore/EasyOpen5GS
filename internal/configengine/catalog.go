package configengine

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/paulmataruso/easyopen5gs/internal/catalog"
	"github.com/paulmataruso/easyopen5gs/internal/cfgformat"
)

// attachCatalog annotates out.Settings with catalog keys and adds the
// catalog view of the file.
func (e *Engine) attachCatalog(ctx context.Context, c Component, d *Draft, path string, out *FileContent, opts FileOptions) error {
	project := catalog.ProjectFor(c.Name, path)
	if project == "" {
		return nil
	}
	cat, err := catalog.Default()
	if err != nil {
		return fmt.Errorf("settings catalog: %w", err)
	}
	in := catalog.MergeInput{Component: c.Name, Path: path, AllModules: opts.AllModules,
		Files: []catalog.FileSettings{{Path: path, Settings: out.Settings}}}
	if c.Entry != "" && c.Root != "" {
		in.Entry = filepath.Join(c.Root, c.Entry)
	}
	fc, st := cat.Merge(in)
	out.Settings = st
	out.Catalog = fc
	return nil
}

// formatFor returns the settings format of a component's file: YAML files a
// catalog documents only take documented keys from commented-out lines
// (so a comment such as "# Note: ..." is never a setting).
func formatFor(component, path string) cfgformat.Format {
	f := cfgformat.ForPath(path)
	if f == nil {
		return nil
	}
	project := catalog.ProjectFor(component, path)
	if project == "" {
		return f
	}
	cat, err := catalog.Default()
	if err != nil || cat.Project(project) == nil {
		return f
	}
	p := cat.Project(project)
	switch ff := f.(type) {
	case cfgformat.YAML:
		ff.Known = func(keyPath string) bool { return p.Resolve(component, "yaml:"+keyPath) != "" }
		return ff
	case cfgformat.FreeDiameter:
		ff.Known = func(name string) bool { return p.Resolve(component, "fd:"+name) != "" }
		return ff
	case cfgformat.Chrony:
		ff.Known = func(name string) bool { return p.Resolve(component, "chrony:"+name) != "" }
		return ff
	case cfgformat.Bind:
		ff.Known = func(key string) bool { return p.Resolve(component, key) != "" }
		return ff
	}
	return f
}

// effective returns a file's draft content, or its masked live content.
func (e *Engine) effective(ctx context.Context, c Component, d *Draft, path string) (string, error) {
	if d != nil {
		if df, ok := d.Files[path]; ok {
			return df.Content, nil
		}
	}
	live, _, err := e.readMasked(ctx, c, path)
	return live, err
}

// completeCreate fills a create change from the settings catalog: the
// client may send only the catalog key and value.
func completeCreate(component, path string, ch cfgformat.Change) (cfgformat.Change, error) {
	project := catalog.ProjectFor(component, path)
	cat, err := catalog.Default()
	if err != nil || project == "" {
		if ch.Kind == "" || ch.Name == "" {
			return ch, errors.New("unknown setting: give its kind and name")
		}
		return ch, nil
	}
	p := cat.Project(project)
	if p == nil {
		if ch.Kind == "" || ch.Name == "" {
			return ch, errors.New("unknown setting: give its kind and name")
		}
		return ch, nil
	}
	en, ok := p.Lookup(component, ch.Key)
	if !ok {
		if ch.Kind == "" || ch.Name == "" {
			return ch, fmt.Errorf("%s is not in the settings catalog; add it in Advanced mode", ch.Key)
		}
		return ch, nil
	}
	if en.Secret && !ch.Secret {
		return ch, fmt.Errorf("%s is a secret: type it in its password field", en.Name)
	}
	if en.Pattern {
		return ch, errors.New("custom global parameters are added in Advanced mode")
	}
	if en.Internal {
		return ch, fmt.Errorf("%s is an internal script constant: change it in Advanced mode", en.Name)
	}
	// A catalog setting the client names by key only takes the catalog's
	// key ("core:mpath" -> "core:loadpath"); one more line of a repeatable
	// setting keeps its "#n" suffix. A setting the client spells out (kind,
	// section and name, e.g. a MariaDB option in another section) keeps its
	// own key.
	if strings.HasPrefix(ch.Key, "yaml:") && strings.Contains(ch.Key, "[") {
		// A key inside a list item names the item ("server[1].port"):
		// keep it; the catalog key only documents it.
	} else if ch.Kind == "" || ch.Name == "" {
		suffix := ""
		if i := strings.LastIndex(ch.Key, "#"); i > 0 {
			suffix = ch.Key[i:]
		}
		ch.Key = en.Key + suffix
	}
	if ch.Kind == "" {
		ch.Kind = en.Kind
	}
	if ch.Name == "" {
		ch.Name = en.Name
	}
	if ch.Section == "" {
		ch.Section = en.Section
	}
	if ch.Type == "" {
		ch.Type = formatType(project, en)
	}
	if ch.Type == cfgformat.TypeInt && strings.TrimSpace(ch.Value) == "" {
		return ch, fmt.Errorf("%s needs a number", en.Name)
	}
	if len(en.Values) > 0 && en.Type == catalog.TypeEnum && !contains(en.Values, ch.Value) {
		return ch, fmt.Errorf("%s must be one of %s", en.Name, strings.Join(en.Values, ", "))
	}
	return ch, nil
}

// formatType maps a catalog type to the cfgformat type that renders it.
func formatType(_ string, en catalog.Entry) string {
	switch en.Type {
	case catalog.TypeInt, catalog.TypeBool, catalog.TypeList, catalog.TypeFloat, catalog.TypeFlag:
		return en.Type
	}
	return cfgformat.TypeString
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
