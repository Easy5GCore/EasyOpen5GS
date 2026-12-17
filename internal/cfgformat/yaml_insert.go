package cfgformat

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
)

var yamlSegRe = regexp.MustCompile(`^([A-Za-z0-9_\-]+)(?:\[(\d*)\])?$`)

// yamlSeg is one step of a key path: a mapping key, and the index of the
// list item under it ("server[0]"), or -1.
type yamlSeg struct {
	name string
	idx  int
}

func parseYAMLPath(path string) ([]yamlSeg, error) {
	var out []yamlSeg
	for _, p := range strings.Split(path, ".") {
		m := yamlSegRe.FindStringSubmatch(p)
		if m == nil {
			return nil, fmt.Errorf("only plain mapping keys and list items (key[0]) can be added here; edit other structures in Advanced mode")
		}
		s := yamlSeg{name: m[1], idx: -1}
		if strings.Contains(p, "[") {
			s.idx = 0 // "[]" is the first item
			if m[2] != "" {
				fmt.Sscan(m[2], &s.idx)
			}
		}
		out = append(out, s)
	}
	if out[len(out)-1].idx >= 0 {
		return nil, fmt.Errorf("a list value is set as a whole; give the key without an index")
	}
	return out, nil
}

// yamlInsert adds the key at a dotted path, creating missing parent
// mappings and list items ("amf.ngap.server[0].dev" adds dev to the first
// server; "[1]" past the last item appends a new item). The new lines go at
// the end of the deepest existing parent block, indented like that block's
// other keys; nothing else in the text changes. A disabled key is written
// commented out ("# key: value").
func (y YAML) yamlInsert(content, path, value, typ string, enabled bool) (string, error) {
	if strings.ContainsAny(value, "\n\r") {
		return "", fmt.Errorf("value must be a single line")
	}
	segs, err := parseYAMLPath(path)
	if err != nil {
		return "", err
	}
	f, err := parser.ParseBytes([]byte(content), parser.ParseComments)
	if err != nil {
		return "", err
	}
	var body ast.Node
	if len(f.Docs) > 0 {
		body = f.Docs[0].Body
	}
	lines := strings.Split(content, "\n")

	parentIndent := -1 // the root block has no key line
	parentLine := -1   // 0-based line of the parent key (or list item dash)
	childIndent := -1  // column of the parent block's keys, when known
	itemCol := -1      // >= 0: the new lines start a list item at this column
	cur := body
	depth := 0
	// path as the parser reports it once added (single mappings standing in
	// for a list have no index)
	var want []string
	label := func(i int) string {
		var b []string
		for _, s := range segs[:i+1] {
			b = append(b, s.name)
		}
		return strings.Join(b, ".")
	}
walk:
	for depth < len(segs) {
		m := yamlMapping(cur)
		if m == nil {
			break
		}
		s := segs[depth]
		var kv *ast.MappingValueNode
		for _, v := range m.Values {
			if yamlKeyName(v.Key) == s.name {
				kv = v
				break
			}
		}
		if kv == nil {
			if len(m.Values) > 0 {
				childIndent = m.Values[0].Key.GetToken().Position.Column - 1
			}
			break
		}
		if depth == len(segs)-1 {
			return "", fmt.Errorf("%s already exists", path)
		}
		tk := kv.Key.GetToken()
		keyCol, keyLine := tk.Position.Column-1, tk.Position.Line-1
		parentIndent, parentLine, childIndent = keyCol, keyLine, -1
		val := unwrapYAML(kv.Value)
		if s.idx < 0 {
			switch v := val.(type) {
			case *ast.MappingNode:
				if v.IsFlowStyle {
					return "", fmt.Errorf("%s is a flow mapping; edit it in Advanced mode", label(depth))
				}
			case *ast.NullNode, nil:
			default:
				if yamlMapping(v) == nil {
					return "", fmt.Errorf("%s is not a mapping", label(depth))
				}
			}
			want = append(want, s.name)
			cur = kv.Value
			depth++
			continue
		}
		switch v := val.(type) {
		case *ast.SequenceNode:
			if v.IsFlowStyle {
				return "", fmt.Errorf("%s is a flow list; edit it in Advanced mode", label(depth))
			}
			switch {
			case s.idx < len(v.Values):
				item := v.Values[s.idx]
				im := yamlMapping(unwrapYAML(item))
				if im == nil || len(im.Values) == 0 {
					return "", fmt.Errorf("item %d of %s is not a mapping; edit it in Advanced mode", s.idx, label(depth))
				}
				ktk := im.Values[0].Key.GetToken()
				line := ktk.Position.Line - 1
				col := ktk.Position.Column - 1
				dash := -1
				if line >= 0 && line < len(lines) && col <= len(lines[line]) {
					dash = strings.LastIndex(lines[line][:col], "-")
				}
				if dash < 0 {
					return "", fmt.Errorf("item %d of %s starts on its own line; edit it in Advanced mode", s.idx, label(depth))
				}
				parentIndent, parentLine, childIndent = dash, line, col
				want = append(want, fmt.Sprintf("%s[%d]", s.name, s.idx))
				cur = item
				depth++
			case s.idx == len(v.Values):
				// A new item after the last one, its dash aligned with theirs.
				itemCol = keyCol + 2
				if len(v.Values) > 0 {
					if tk := v.Values[0].GetToken(); tk != nil {
						line := tk.Position.Line - 1
						if line >= 0 && line < len(lines) {
							if d := strings.Index(lines[line], "-"); d >= 0 {
								itemCol = d
							}
						}
					}
				}
				want = append(want, fmt.Sprintf("%s[%d]", s.name, s.idx))
				depth++
				break walk
			default:
				return "", fmt.Errorf("%s has %d items; add item %d first", label(depth), len(v.Values), s.idx)
			}
		case *ast.MappingNode:
			// A single mapping where a list is accepted: it is item 0.
			if s.idx != 0 {
				return "", fmt.Errorf("%s is a single mapping, not a list; edit it in Advanced mode", label(depth))
			}
			if v.IsFlowStyle {
				return "", fmt.Errorf("%s is a flow mapping; edit it in Advanced mode", label(depth))
			}
			want = append(want, s.name)
			cur = v
			depth++
		case *ast.NullNode, nil:
			if s.idx != 0 {
				return "", fmt.Errorf("%s is empty; add item 0 first", label(depth))
			}
			itemCol = keyCol + 2
			want = append(want, fmt.Sprintf("%s[%d]", s.name, s.idx))
			depth++
			break walk
		default:
			return "", fmt.Errorf("%s is not a list", label(depth))
		}
	}
	if depth == 0 {
		childIndent = 0
		if m := yamlMapping(body); m != nil && len(m.Values) > 0 {
			childIndent = m.Values[0].Key.GetToken().Position.Column - 1
		}
	}
	if childIndent < 0 {
		childIndent = parentIndent + 2
	}
	step := 2
	if parentIndent >= 0 && childIndent > parentIndent && itemCol < 0 {
		step = childIndent - parentIndent
	}

	// Insertion point: after the last content line of the parent block.
	insertAt := len(lines)
	if parentLine >= 0 {
		last := parentLine
		for i := parentLine + 1; i < len(lines); i++ {
			t := strings.TrimSpace(lines[i])
			if t == "" || strings.HasPrefix(t, "#") {
				continue
			}
			ind := len(lines[i]) - len(strings.TrimLeft(lines[i], " \t"))
			if ind <= parentIndent {
				break
			}
			last = i
		}
		insertAt = last + 1
	} else {
		for insertAt > 0 && strings.TrimSpace(lines[insertAt-1]) == "" {
			insertAt--
		}
	}

	rendered, err := renderYAMLValue(value, typ)
	if err != nil {
		return "", err
	}
	if !enabled && (itemCol >= 0 || depth < len(segs)-1) {
		return "", fmt.Errorf("its block doesn't exist yet: add it switched on, then switch it off")
	}
	var add []string
	ind := childIndent
	pending := itemCol >= 0
	for i := depth; i < len(segs); i++ {
		s := segs[i]
		prefix := strings.Repeat(" ", ind)
		col := ind
		if pending {
			prefix = strings.Repeat(" ", itemCol) + "- "
			col = itemCol + 2
			ind = col
			pending = false
		}
		if i == len(segs)-1 {
			if enabled {
				add = append(add, prefix+s.name+": "+rendered)
			} else {
				add = append(add, prefix+"# "+s.name+": "+rendered)
			}
			want = append(want, s.name)
			break
		}
		add = append(add, prefix+s.name+":")
		if s.idx >= 0 {
			pending = true
			itemCol = col + step
			want = append(want, fmt.Sprintf("%s[%d]", s.name, 0))
		} else {
			ind = col + step
			want = append(want, s.name)
		}
	}
	out := make([]string, 0, len(lines)+len(add))
	out = append(out, lines[:insertAt]...)
	out = append(out, add...)
	out = append(out, lines[insertAt:]...)
	res := strings.Join(out, "\n")
	added := strings.Join(want, ".")
	// The result must parse and contain the key.
	leaves, err := yamlLeaves(res)
	if err != nil {
		return "", fmt.Errorf("the new key would break the file: %w", err)
	}
	if !enabled {
		if y.hasSetting(res, added, false) {
			return res, nil
		}
		return "", fmt.Errorf("could not add the key switched off; add it switched on instead")
	}
	for _, l := range leaves {
		if l.path == added || strings.HasPrefix(l.path, added+"[") {
			return res, nil
		}
	}
	return "", fmt.Errorf("could not add the key")
}

func yamlMapping(n ast.Node) *ast.MappingNode {
	switch v := n.(type) {
	case *ast.MappingNode:
		return v
	case *ast.MappingValueNode:
		return &ast.MappingNode{Values: []*ast.MappingValueNode{v}}
	case *ast.DocumentNode:
		return yamlMapping(v.Body)
	}
	return nil
}

// renderYAMLValue renders a new value; lists are written in flow style from
// a JSON array or a comma-separated string.
func renderYAMLValue(value, typ string) (string, error) {
	switch typ {
	case "list":
		var items []any
		v := strings.TrimSpace(value)
		if strings.HasPrefix(v, "[") {
			if err := json.Unmarshal([]byte(v), &items); err != nil {
				return "", fmt.Errorf("list value must be a JSON array or comma-separated: %w", err)
			}
		} else if v != "" {
			for _, p := range strings.Split(v, ",") {
				items = append(items, strings.TrimSpace(p))
			}
		}
		var parts []string
		for _, it := range items {
			switch x := it.(type) {
			case string:
				r, err := renderYAMLScalar(x, TypeString, '"')
				if err != nil {
					return "", err
				}
				parts = append(parts, r)
			case float64, bool:
				b, _ := json.Marshal(x)
				parts = append(parts, string(b))
			default:
				return "", fmt.Errorf("lists of mappings are edited in Advanced mode")
			}
		}
		return "[" + strings.Join(parts, ", ") + "]", nil
	case "float":
		if strings.TrimSpace(value) == "" {
			return "", fmt.Errorf("a number is required")
		}
		var f float64
		if _, err := fmt.Sscan(value, &f); err != nil {
			return "", fmt.Errorf("%q is not a number", value)
		}
		return strings.TrimSpace(value), nil
	case TypeInt, TypeBool:
		return renderYAMLScalar(value, typ, 0)
	}
	return renderYAMLScalar(value, TypeString, 0)
}
