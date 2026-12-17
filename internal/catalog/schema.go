package catalog

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// JSONSchema returns a JSON Schema (draft-07) for a component's YAML file,
// built from the project's YAML entries: the Advanced editor (monaco-yaml)
// uses it for key and value completion, hover docs and validation. Blocks
// the catalog documents completely reject unknown keys, so a typo is
// flagged; the top level stays open (a file may carry other NFs' sections,
// which Open5GS ignores).
func (p *Project) JSONSchema(component string) map[string]any {
	root := newSchemaNode()
	root.open = true
	for _, e := range p.For(component) {
		if e.Kind != "yaml" || e.Pattern || e.Internal {
			continue
		}
		path := strings.TrimPrefix(e.Key, "yaml:")
		n := root
		segs := splitSchemaPath(path)
		for i, s := range segs {
			child := n.props[s.name]
			if child == nil {
				child = newSchemaNode()
				n.props[s.name] = child
				n.order = append(n.order, s.name)
			}
			if s.list && i < len(segs)-1 {
				child.list = true
				if child.item == nil {
					child.item = newSchemaNode()
				}
				n = child.item
				continue
			}
			n = child
		}
		e := e
		n.entry = &e
	}
	out := root.schema(p.Title)
	out["$schema"] = "http://json-schema.org/draft-07/schema#"
	out["title"] = fmt.Sprintf("%s: %s", p.Title, component)
	return out
}

type schemaSeg struct {
	name string
	list bool
}

func splitSchemaPath(p string) []schemaSeg {
	var out []schemaSeg
	for _, part := range strings.Split(p, ".") {
		s := schemaSeg{name: strings.TrimSuffix(part, "[]")}
		s.list = strings.HasSuffix(part, "[]")
		out = append(out, s)
	}
	return out
}

type schemaNode struct {
	props map[string]*schemaNode
	order []string
	entry *Entry
	list  bool        // a list of mappings (item holds the item's keys)
	item  *schemaNode // keys of each item
	open  bool        // accept keys the catalog doesn't know
}

func newSchemaNode() *schemaNode { return &schemaNode{props: map[string]*schemaNode{}} }

func (n *schemaNode) schema(project string) map[string]any {
	var s map[string]any
	switch {
	case n.list && n.item != nil:
		item := n.item.object(project)
		s = map[string]any{
			// Open5GS also takes a single mapping where it takes a list.
			"anyOf": []any{map[string]any{"type": "array", "items": item}, item},
		}
	case len(n.props) > 0:
		s = n.object(project)
	default:
		s = leafSchema(n.entry)
	}
	if n.entry != nil {
		annotate(s, n.entry, project)
	}
	return s
}

func (n *schemaNode) object(project string) map[string]any {
	props := map[string]any{}
	names := append([]string(nil), n.order...)
	sort.Strings(names)
	for _, k := range names {
		props[k] = n.props[k].schema(project)
	}
	s := map[string]any{"type": []any{"object", "null"}, "properties": props}
	if !n.open {
		s["additionalProperties"] = false
	}
	return s
}

// leafSchema is the schema of a value. Open5GS reads every scalar as text,
// so a string setting also takes what YAML would read as a number (an MCC
// of 001, a TAC of 1).
func leafSchema(e *Entry) map[string]any {
	if e == nil {
		return map[string]any{}
	}
	scalar := map[string]any{"type": []any{"string", "number"}}
	switch e.Type {
	case TypeInt:
		scalar = map[string]any{"type": []any{"integer", "string"}, "pattern": `^-?(0x[0-9a-fA-F]+|[0-9]+)$`}
		if lo, hi, ok := parseRange(e.Range); ok {
			scalar = map[string]any{"type": "integer", "minimum": lo, "maximum": hi}
		}
	case TypeFloat:
		scalar = map[string]any{"type": "number"}
	case TypeBool:
		// ogs_yaml_iter_bool: true/yes (any case) or a non-zero number.
		scalar = map[string]any{"anyOf": []any{
			map[string]any{"type": "boolean"},
			map[string]any{"type": "string", "enum": []any{"yes", "no", "true", "false", "True", "False", "YES", "NO"}},
			map[string]any{"type": "integer"},
		}}
	case TypeEnum:
		if len(e.Values) > 0 {
			var vals []any
			for _, v := range e.Values {
				vals = append(vals, v)
				if n, err := strconv.ParseInt(v, 10, 64); err == nil {
					vals = append(vals, n)
				}
			}
			scalar = map[string]any{"enum": vals}
		}
	case TypeList:
		item := map[string]any{"type": []any{"string", "number"}}
		if len(e.Values) > 0 {
			var vals []any
			for _, v := range e.Values {
				vals = append(vals, v)
			}
			item = map[string]any{"enum": vals}
		}
		// A list of scalars, or one scalar.
		return map[string]any{"anyOf": []any{map[string]any{"type": "array", "items": item}, item}}
	case TypeSection:
		return map[string]any{"type": []any{"object", "array", "null", "string"}}
	}
	return scalar
}

// parseRange reads "1-65535" or "0..15".
func parseRange(r string) (int64, int64, bool) {
	r = strings.TrimSpace(strings.ReplaceAll(r, "..", "-"))
	if r == "" || strings.HasPrefix(r, "-") {
		return 0, 0, false
	}
	a, b, ok := strings.Cut(r, "-")
	if !ok {
		return 0, 0, false
	}
	lo, err1 := strconv.ParseInt(strings.TrimSpace(a), 10, 64)
	hi, err2 := strconv.ParseInt(strings.TrimSpace(b), 10, 64)
	if err1 != nil || err2 != nil || lo > hi {
		return 0, 0, false
	}
	return lo, hi, true
}

// annotate adds the entry's docs: a plain description, and the markdown
// hover monaco-yaml shows (default, unit, range, allowed values, example,
// who manages the value, the parser's source line).
func annotate(s map[string]any, e *Entry, project string) {
	if e.Description != "" {
		s["description"] = e.Description
	}
	var md []string
	if e.Description != "" {
		md = append(md, e.Description)
	}
	var facts []string
	if d := e.DefaultText; d != "" {
		facts = append(facts, "**Default:** "+d)
	} else if e.Default != "" {
		d := "`" + e.Default + "`"
		if e.Unit != "" {
			d += " " + e.Unit
		}
		facts = append(facts, "**Default:** "+d)
	} else if e.Type != TypeSection {
		facts = append(facts, "**Default:** not set")
	}
	if e.Unit != "" && e.Default == "" {
		facts = append(facts, "**Unit:** "+e.Unit)
	}
	if e.Range != "" {
		facts = append(facts, "**Range:** "+e.Range)
	}
	if len(e.Values) > 0 && (e.Type == TypeEnum || e.Type == TypeList) {
		facts = append(facts, "**Values:** `"+strings.Join(e.Values, "` · `")+"`")
	}
	if len(facts) > 0 {
		md = append(md, strings.Join(facts, "  \n"))
	}
	if e.Example != "" {
		if strings.Contains(e.Example, "\n") {
			md = append(md, "**Example:**\n```yaml\n"+e.Example+"\n```")
		} else {
			md = append(md, "**Example:** `"+e.Example+"`")
		}
	}
	if e.Wizard {
		md = append(md, "_Managed by Core settings: the core wizard writes this value and keeps it in step across the NFs._")
	}
	if e.URL != "" && e.Source != "" {
		md = append(md, fmt.Sprintf("[%s](%s)", e.Source, e.URL))
	}
	if len(md) > 0 {
		s["markdownDescription"] = strings.Join(md, "\n\n")
	}
	if e.Default != "" && e.Type != TypeSection {
		switch e.Type {
		case TypeInt:
			if n, err := strconv.ParseInt(e.Default, 10, 64); err == nil {
				s["default"] = n
			}
		case TypeBool:
			if b, err := strconv.ParseBool(e.Default); err == nil {
				s["default"] = b
			}
		case TypeList:
		default:
			s["default"] = e.Default
		}
	}
	if e.Example != "" && !strings.Contains(e.Example, "\n") && e.Type != TypeSection {
		s["examples"] = []any{e.Example}
	}
}
