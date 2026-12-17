package cfgformat

import (
	"fmt"
	"sort"
	"strings"

	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
)

// Shapes of YAML nodes, as YAMLShape reports them.
const (
	ShapeMapping  = "mapping"
	ShapeSequence = "sequence"
	ShapeNull     = "null"
	ShapeScalar   = "scalar"
)

// YAMLShape maps every key path of a YAML document ("upf.pfcp.client",
// "amf.sbi.server[0].address") to the shape of its value: mapping,
// sequence, null or scalar. Paths use the settings keys' notation (without
// the "yaml:" prefix).
func YAMLShape(content string) (map[string]string, error) {
	f, err := parser.ParseBytes([]byte(content), 0)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	var walk func(n ast.Node, path string)
	walk = func(n ast.Node, path string) {
		n = unwrapYAML(n)
		shape := ShapeScalar
		switch v := n.(type) {
		case nil, *ast.NullNode:
			shape = ShapeNull
		case *ast.MappingNode:
			shape = ShapeMapping
			for _, kv := range v.Values {
				walk(kv.Value, join(path, yamlKeyName(kv.Key)))
			}
		case *ast.MappingValueNode:
			shape = ShapeMapping
			walk(v.Value, join(path, yamlKeyName(v.Key)))
		case *ast.SequenceNode:
			shape = ShapeSequence
			for i, item := range v.Values {
				walk(item, fmt.Sprintf("%s[%d]", path, i))
			}
		case *ast.StringNode:
			if v.Value == "" {
				shape = ShapeNull // key: "" holds nothing either
			}
		}
		if path != "" {
			out[path] = shape
		}
	}
	for _, doc := range f.Docs {
		walk(doc.Body, "")
	}
	return out, nil
}

// CheckYAMLShape is the settings form's safety net: an edit made through
// the form may change values, add keys and switch single keys off, but it
// must never turn a mapping or a list into a single value (or one into the
// other), and never drop keys it was not asked to switch off. disabled
// holds the key paths (without "yaml:") the edit switches off on purpose.
func CheckYAMLShape(before, after string, disabled map[string]bool) error {
	b, err := YAMLShape(before)
	if err != nil {
		return nil // the edit itself reports an unreadable file
	}
	a, err := YAMLShape(after)
	if err != nil {
		return fmt.Errorf("the edit would leave the file unreadable (%v); make it in Advanced mode", err)
	}
	var lost, flattened []string
	for p, shape := range b {
		now, ok := a[p]
		switch {
		case !ok:
			if !disabled[p] && !underDisabled(p, disabled) {
				lost = append(lost, p)
			}
		case (shape == ShapeMapping || shape == ShapeSequence) && now != shape && now != ShapeNull:
			// Empty (null) is fine: its keys were all switched off, which
			// the check of each key above has verified.
			flattened = append(flattened, p)
		}
	}
	sort.Strings(lost)
	sort.Strings(flattened)
	switch {
	case len(flattened) > 0:
		return fmt.Errorf("the edit would replace the block %s with a single value; edit blocks key by key, or in Advanced mode", strings.Join(flattened, ", "))
	case len(lost) > 0:
		return fmt.Errorf("the edit would remove %s, which it did not show; make this change in Advanced mode", strings.Join(lost, ", "))
	}
	return nil
}

// underDisabled: p sits inside a key that is switched off (its value moves
// into the comment with it).
func underDisabled(p string, disabled map[string]bool) bool {
	for d := range disabled {
		if strings.HasPrefix(p, d+".") || strings.HasPrefix(p, d+"[") {
			return true
		}
	}
	return false
}
