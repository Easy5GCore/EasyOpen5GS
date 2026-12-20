package textmerge

import "strings"

// Comment-tolerant merging: a hand edit that only adds or changes comments,
// blank lines or whitespace is never a reason to refuse a deployment.

// isCommentLine reports whether l is a whole-line comment ("#", ";" or "!"
// first: YAML, sysctl/ini, zone and FRR files).
func isCommentLine(l string) bool {
	t := strings.TrimSpace(l)
	return strings.HasPrefix(t, "#") || strings.HasPrefix(t, ";") || strings.HasPrefix(t, "!")
}

// content is the line without comments, blank lines and surrounding
// whitespace: "" for a line that holds no setting.
func content(l string) string {
	if isCommentLine(l) {
		return ""
	}
	return strings.TrimSpace(uncommented(l))
}

// SameIgnoringComments reports whether a and b hold the same lines once
// comments, blank lines and whitespace at the line ends are dropped.
func SameIgnoringComments(a, b string) bool {
	x, y := skeleton(a), skeleton(b)
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

func skeleton(s string) []string {
	var out []string
	for _, l := range splitKeep(s) {
		if c := content(l); c != "" {
			out = append(out, c)
		}
	}
	return out
}

// trailing is the comment after the content of a line ("" when none).
func trailing(l string) string {
	t := strings.TrimRight(l, "\r\n")
	u := uncommented(t)
	if u == "" || len(u) >= len(strings.TrimRight(t, " \t")) {
		return ""
	}
	return strings.TrimSpace(t[len(u):])
}

type commentItem struct {
	anchor string // content the comment belongs to (trailing), or follows (own line)
	text   string
	own    bool // a comment line of its own
}

// MergeKeepingComments is Merge3 for an ours whose differences from base
// include comments that get in the way: ours' comment-only edits (a new or
// changed comment, a blank line) are set aside, the rest is merged, and the
// comments are put back where their line (or the line before) still is.
// ok is false when the remaining edits conflict. dropped lists the comments
// that could not be placed.
func MergeKeepingComments(base, ours, theirs string) (merged string, dropped []string, ok bool) {
	baseLines := map[string]bool{}
	byContent := map[string]string{}
	for _, l := range splitKeep(base) {
		baseLines[l] = true
		if c := content(l); c != "" {
			if _, seen := byContent[c]; !seen {
				byContent[c] = l
			}
		}
	}
	var items []commentItem
	var cleaned []string
	prev := ""
	for _, l := range splitKeep(ours) {
		c := content(l)
		switch {
		case baseLines[l]:
			cleaned = append(cleaned, l)
		case c == "":
			if isCommentLine(l) {
				items = append(items, commentItem{anchor: prev, text: strings.TrimSpace(l), own: true})
			}
		default:
			if tc := trailing(l); tc != "" {
				items = append(items, commentItem{anchor: c, text: tc})
			}
			if b, same := byContent[c]; same {
				cleaned = append(cleaned, b) // only its comment/whitespace differs
			} else {
				cleaned = append(cleaned, c+"\n")
			}
		}
		if c != "" {
			prev = c
		}
	}
	m, conflicts := Merge3(base, strings.Join(cleaned, ""), theirs)
	if len(conflicts) > 0 {
		return "", nil, false
	}
	lines := splitKeep(m)
	if n := len(lines); n > 0 && !strings.HasSuffix(lines[n-1], "\n") {
		lines[n-1] += "\n"
	}
	for _, it := range items {
		placed := false
		for i, l := range lines {
			if content(l) != it.anchor || it.anchor == "" {
				continue
			}
			if it.own {
				lines = append(lines[:i+1], append([]string{it.text + "\n"}, lines[i+1:]...)...)
				placed = true
			} else if trailing(l) == "" {
				lines[i] = strings.TrimRight(l, "\r\n") + " " + it.text + "\n"
				placed = true
			}
			break
		}
		if !placed {
			dropped = append(dropped, it.text)
		}
	}
	return strings.Join(lines, ""), dropped, true
}
