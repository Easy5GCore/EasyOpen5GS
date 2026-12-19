package cfgformat

import (
	"fmt"
	"regexp"
	"strings"
)

// KindRemoveEntry is the Change.Kind that removes one entry of a YAML list
// of mappings, e.g. Key "yaml:upf.session[1]" drops the second UE pool.
const KindRemoveEntry = "remove-entry"

var yamlEntryPathRe = regexp.MustCompile(`^(.+)\[(\d+)\]$`)

// SplitYAMLEntry splits "upf.session[1]" into ("upf.session", 1).
func SplitYAMLEntry(path string) (string, int, bool) {
	m := yamlEntryPathRe.FindStringSubmatch(path)
	if m == nil {
		return "", 0, false
	}
	var n int
	fmt.Sscanf(m[2], "%d", &n)
	return m[1], n, true
}

// removeEntry deletes the block-style list entry at path (upf.session[1])
// with its lines; the other entries and comments stay as they are.
func (y YAML) removeEntry(content, path string) (string, error) {
	if _, _, ok := SplitYAMLEntry(path); !ok {
		return "", fmt.Errorf("%s is not a list entry", path)
	}
	d, err := scanYAML(content)
	if err != nil {
		return "", err
	}
	start := -1
	for _, lf := range d.leaves {
		if !strings.HasPrefix(lf.path, path+".") && !strings.HasPrefix(lf.path, path+"[") {
			continue
		}
		if lf.flow {
			return "", fmt.Errorf("%s is written in { } or [ ] style: remove it in Advanced mode", path)
		}
		line := 0
		if lf.key != nil {
			line = lf.key.Position.Line - 1
		} else if tk := lf.node.GetToken(); tk != nil {
			line = tk.Position.Line - 1
		}
		if start < 0 || line < start {
			start = line
		}
	}
	lines := strings.Split(content, "\n")
	if start < 0 || start >= len(lines) {
		return "", fmt.Errorf("%s: %w", path, ErrUnknownSetting)
	}
	dash := strings.Index(lines[start], "- ")
	if dash < 0 || strings.TrimSpace(lines[start][:dash]) != "" {
		// "-" alone on the line above the first key
		if start > 0 && strings.TrimSpace(lines[start-1]) == "-" {
			start--
			dash = strings.Index(lines[start], "-")
		} else {
			return "", fmt.Errorf("can't find where %s starts: remove it in Advanced mode", path)
		}
	}
	end := start + 1
	for end < len(lines) {
		l := lines[end]
		if strings.TrimSpace(l) != "" && len(l)-len(strings.TrimLeft(l, " ")) <= dash {
			break
		}
		end++
	}
	for end > start+1 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	out := strings.Join(append(append([]string{}, lines[:start]...), lines[end:]...), "\n")
	if _, err := scanYAML(out); err != nil {
		return "", fmt.Errorf("removing %s would leave the file unreadable: %v", path, err)
	}
	return out, nil
}
