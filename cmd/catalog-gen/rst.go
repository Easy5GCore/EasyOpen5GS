package main

// reStructuredText to the plain text the settings help panel renders
// (web/src/components/config/SettingsView.tsx, DocText): paragraphs
// separated by blank lines, list items on their own lines ("• item"), and
// code as blocks whose every line is indented by four spaces. Inline markup
// (roles, literals, emphasis, links, substitutions) becomes plain words.
// Used for the BIND ARM (reference.rst) and the MongoDB manual.

import (
	"regexp"
	"strings"
)

// rstConv converts one document's rST. Subst holds its "|name|"
// substitutions; include returns the lines of an ".. include::" target (nil
// when unavailable).
type rstConv struct {
	subst   map[string]string
	include func(path string) []string
	// role post-processes the text of a role (":binary:`~bin.mongod`").
	role  func(role, text, target string) string
	depth int
}

var (
	rstDirectiveRe = regexp.MustCompile(`^\.\.\s+([A-Za-z0-9_:-]+)::\s*(.*)$`)
	rstSubstDefRe  = regexp.MustCompile(`^\.\.\s+\|([^|]+)\|\s+replace::\s*(.*)$`)
	rstBulletRe    = regexp.MustCompile(`^([-*+•]|#\.|\d+\.)\s+`)
	rstFieldRe     = regexp.MustCompile(`^:[A-Za-z_-]+:(\s|$)`)
	// :role:`text <target>`, :role:`text`, `text <url>`__, `text`_ and
	// plain `interpreted text`.
	rstInlineRe  = regexp.MustCompile("(?::([A-Za-z0-9:_~.-]+):)?`([^`]+)`(__|_)?")
	rstEmphRe    = regexp.MustCompile(`(^|[\s(\["'/])\*\*?([^*\s](?:[^*]*?[^*\s])?)\*\*?($|[\s)\].,;:!?"'/-])`)
	rstLabelRe   = regexp.MustCompile(`^\.\.\s+_[^:]+:\s*$`)
	rstSubRefRe  = regexp.MustCompile(`\|([A-Za-z0-9_-]+)\|`)
	rstTargetRe  = regexp.MustCompile(`^(.*?)\s*<([^<>]*)>$`)
	rstLiteralRe = regexp.MustCompile("``(.+?)``")
	rstFootRefRe = regexp.MustCompile(`\s*\[#?[A-Za-z0-9_-]*\]_`)
)

// rstDedent removes the indentation all non-blank lines share.
func rstDedent(lines []string) []string {
	min := -1
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		n := len(l) - len(strings.TrimLeft(l, " "))
		if min < 0 || n < min {
			min = n
		}
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		switch {
		case strings.TrimSpace(l) == "":
			out[i] = ""
		case min > 0:
			out[i] = strings.TrimRight(l[min:], " \t\r")
		default:
			out[i] = strings.TrimRight(l, " \t\r")
		}
	}
	return out
}

func indentOf(l string) int { return len(l) - len(strings.TrimLeft(l, " ")) }

// Text converts a body (any indentation) to help text.
func (c *rstConv) Text(lines []string) string {
	return strings.Join(c.blocks(rstDedent(expandTabs(lines))), "\n\n")
}

func expandTabs(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.ReplaceAll(l, "\t", "    ")
	}
	return out
}

// blocks converts dedented lines into output blocks.
func (c *rstConv) blocks(lines []string) []string {
	var out []string
	add := func(b ...string) {
		for _, s := range b {
			if strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
	}
	i := 0
	// body returns the lines indented deeper than ind after line i
	// (blank lines included), and the index after them.
	body := func(from, ind int) ([]string, int) {
		j := from
		for j < len(lines) && (strings.TrimSpace(lines[j]) == "" || indentOf(lines[j]) > ind) {
			j++
		}
		// Trailing blank lines belong to what follows.
		k := j
		for k > from && strings.TrimSpace(lines[k-1]) == "" {
			k--
		}
		return lines[from:k], j
	}
	for i < len(lines) {
		l := lines[i]
		t := strings.TrimSpace(l)
		if t == "" {
			i++
			continue
		}
		ind := indentOf(l)
		if m := rstSubstDefRe.FindStringSubmatch(t); m != nil {
			if c.subst != nil {
				c.subst[m[1]] = c.inline(m[2])
			}
			_, i = body(i+1, ind)
			continue
		}
		if rstLabelRe.MatchString(t) {
			i++
			continue
		}
		if m := rstDirectiveRe.FindStringSubmatch(t); m != nil {
			b, next := body(i+1, ind)
			i = next
			add(c.directive(m[1], strings.TrimSpace(m[2]), b)...)
			continue
		}
		if strings.HasPrefix(t, ".. ") || t == ".." {
			// A comment.
			_, i = body(i+1, ind)
			continue
		}
		if rstFieldRe.MatchString(t) {
			// A directive option or field (":header-rows: 1").
			i++
			continue
		}
		if strings.HasPrefix(t, "| ") || t == "|" {
			// A line block: one output line per "|" line.
			var ls []string
			for i < len(lines) && strings.TrimSpace(lines[i]) != "" {
				s := strings.TrimSpace(lines[i])
				if strings.HasPrefix(s, "|") {
					ls = append(ls, strings.TrimSpace(strings.TrimPrefix(s, "|")))
				} else if len(ls) > 0 {
					ls[len(ls)-1] += " " + s
				}
				i++
			}
			for k := range ls {
				ls[k] = c.inline(ls[k])
			}
			add(strings.Join(ls, "\n"))
			continue
		}
		if bm := rstBulletRe.FindString(t); bm != "" && !strings.HasPrefix(t, "* -") {
			// A list: one line per item.
			var items []string
			for i < len(lines) {
				s := lines[i]
				st := strings.TrimSpace(s)
				if st == "" {
					// The list goes on if the next item follows the blank line.
					j := i
					for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
						j++
					}
					if j < len(lines) && indentOf(lines[j]) == ind && rstBulletRe.MatchString(strings.TrimSpace(lines[j])) {
						i = j
						continue
					}
					break
				}
				if indentOf(s) != ind || !rstBulletRe.MatchString(st) {
					break
				}
				marker := rstBulletRe.FindString(st)
				first := strings.TrimPrefix(st, marker)
				sub, next := body(i+1, ind)
				i = next
				inner := c.blocks(rstDedent(append([]string{first}, rstDedent(sub)...)))
				bullet := "•"
				if m := strings.TrimSpace(marker); m != "-" && m != "*" && m != "+" && m != "•" {
					bullet = m
					if m == "#." {
						bullet = itoa(len(items)+1) + "."
					}
				}
				items = append(items, bullet+" "+strings.Join(inner, " "))
			}
			add(strings.Join(items, "\n"))
			continue
		}
		// A paragraph: lines up to a blank line or a less indented line.
		var para []string
		for i < len(lines) && strings.TrimSpace(lines[i]) != "" && indentOf(lines[i]) >= ind {
			if len(para) > 0 && (rstDirectiveRe.MatchString(strings.TrimSpace(lines[i])) || indentOf(lines[i]) > ind) {
				break
			}
			para = append(para, strings.TrimSpace(lines[i]))
			i++
		}
		text := strings.Join(para, " ")
		literal := strings.HasSuffix(text, "::")
		if literal {
			text = strings.TrimSuffix(text, "::")
			if strings.TrimSpace(text) != "" && !strings.HasSuffix(text, " ") {
				text += ":"
			}
		}
		add(collapse(c.inline(text)))
		// An indented block after a paragraph: a literal block after "::",
		// otherwise a block quote.
		if i < len(lines) && strings.TrimSpace(lines[i]) != "" && indentOf(lines[i]) > ind || literal {
			j := i
			for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
				j++
			}
			if j < len(lines) && indentOf(lines[j]) > ind {
				b, next := body(j, ind)
				i = next
				if literal {
					add(codeBlock(b))
				} else {
					add(c.blocks(rstDedent(b))...)
				}
			}
		}
	}
	return out
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

// codeBlock indents a block's lines by four spaces (DocText renders such a
// block as code).
func codeBlock(lines []string) string {
	ls := rstDedent(lines)
	for len(ls) > 0 && strings.TrimSpace(ls[0]) == "" {
		ls = ls[1:]
	}
	for len(ls) > 0 && strings.TrimSpace(ls[len(ls)-1]) == "" {
		ls = ls[:len(ls)-1]
	}
	if len(ls) == 0 {
		return ""
	}
	var b strings.Builder
	for i, l := range ls {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("    " + l)
	}
	return b.String()
}

var rstAdmonitions = map[string]string{
	"note": "Note", "warning": "Warning", "important": "Important", "tip": "Tip", "caution": "Caution",
	"seealso": "See also", "danger": "Danger", "hint": "Hint", "attention": "Attention", "example": "Example",
}

func (c *rstConv) directive(name, arg string, b []string) []string {
	// Options (":header-rows: 1") come first in the body.
	var opts []string
	k := 0
	for k < len(b) && rstFieldRe.MatchString(strings.TrimSpace(b[k])) {
		opts = append(opts, strings.TrimSpace(b[k]))
		k++
	}
	b = b[k:]
	switch name {
	case "code-block", "code", "sourcecode", "parsed-literal":
		return []string{codeBlock(b)}
	case "list-table":
		return []string{c.listTable(b)}
	case "include":
		if c.include == nil || c.depth > 3 {
			return nil
		}
		ls := c.include(arg)
		if ls == nil {
			return nil
		}
		c.depth++
		defer func() { c.depth-- }()
		return c.blocks(rstDedent(expandTabs(ls)))
	case "versionadded", "versionchanged", "deprecated":
		head := map[string]string{"versionadded": "New in version", "versionchanged": "Changed in version", "deprecated": "Deprecated since version"}[name]
		text := head + " " + arg + "."
		inner := c.blocks(rstDedent(b))
		if len(inner) > 0 && !strings.HasPrefix(inner[0], "    ") {
			text += " " + inner[0]
			inner = inner[1:]
		}
		return append([]string{text}, inner...)
	case "toctree", "meta", "facet", "default-domain", "contents", "index", "namedconf:statementlist", "glossary", "image", "figure":
		return nil
	}
	inner := c.blocks(rstDedent(b))
	if label, ok := rstAdmonitions[name]; ok {
		title := label + ":"
		if arg != "" {
			title += " " + c.inline(arg)
			if !strings.HasSuffix(title, ".") {
				title += "."
			}
		}
		if len(inner) > 0 && !strings.HasPrefix(inner[0], "    ") && !strings.HasPrefix(inner[0], "•") {
			inner[0] = title + " " + inner[0]
			return inner
		}
		return append([]string{title}, inner...)
	}
	if arg != "" && len(inner) == 0 {
		return []string{c.inline(arg)}
	}
	return inner
}

// listTable renders a list-table as one line per row, cells separated by
// " | ".
func (c *rstConv) listTable(b []string) string {
	var rows [][]string
	ls := rstDedent(b)
	for _, l := range ls {
		t := strings.TrimSpace(l)
		switch {
		case t == "":
		case strings.HasPrefix(t, "* - "):
			rows = append(rows, []string{strings.TrimPrefix(t, "* - ")})
		case strings.HasPrefix(t, "- ") && len(rows) > 0:
			rows[len(rows)-1] = append(rows[len(rows)-1], strings.TrimPrefix(t, "- "))
		case len(rows) > 0:
			r := rows[len(rows)-1]
			r[len(r)-1] += " " + t
		}
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		for j := range r {
			r[j] = collapse(c.inline(r[j]))
		}
		out[i] = strings.Join(r, " | ")
	}
	return strings.Join(out, "\n")
}

// inline converts inline markup to plain text.
func (c *rstConv) inline(s string) string {
	// Literals first: ``text``. A NUL keeps their backticks-free text
	// away from the role pattern.
	var lits []string
	s = rstLiteralRe.ReplaceAllStringFunc(s, func(m string) string {
		lits = append(lits, m[2:len(m)-2])
		return "\x00" + itoa(len(lits)-1) + "\x00"
	})
	s = rstInlineRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := rstInlineRe.FindStringSubmatch(m)
		role, body := sub[1], sub[2]
		if strings.Contains(body, "\x00") {
			body = restoreLits(body, lits)
		}
		text, target := body, ""
		if tm := rstTargetRe.FindStringSubmatch(body); tm != nil {
			text, target = strings.TrimSpace(tm[1]), strings.TrimSpace(tm[2])
		}
		if c.role != nil {
			if r := c.role(role, text, target); r != "" {
				return r
			}
		}
		switch role {
		case "rfc":
			return "RFC " + strings.TrimPrefix(strings.ToLower(text), "rfc")
		case "ref", "doc", "namedconf:ref", "rndcconf:ref":
			if text == "" || target == "" && !strings.Contains(text, " ") {
				// A bare label: its words.
				l := text
				if l == "" {
					l = target
				}
				l = strings.TrimPrefix(l, "~")
				if i := strings.LastIndex(l, "/"); i >= 0 {
					l = l[i+1:]
				}
				return strings.NewReplacer(".", " ", "_", " ", "-", " ").Replace(l)
			}
		}
		if text == "" {
			text = target
		}
		if strings.HasPrefix(text, "~") {
			// ~a.b.c shows the last component.
			text = text[1:]
			if i := strings.LastIndex(text, "."); i >= 0 {
				text = text[i+1:]
			}
		}
		return text
	})
	s = rstSubRefRe.ReplaceAllStringFunc(s, func(m string) string {
		name := strings.Trim(m, "|")
		if v, ok := c.subst[name]; ok {
			return v
		}
		if strings.Contains(name, "-") {
			// Defined in a file we don't have: its words.
			return strings.ReplaceAll(name, "-", " ")
		}
		return m
	})
	for range 2 {
		s = rstEmphRe.ReplaceAllString(s, "$1$2$3")
	}
	s = restoreLits(s, lits)
	s = strings.ReplaceAll(s, `\ `, "")
	return rstFootRefRe.ReplaceAllString(s, "")
}

var litRefRe = regexp.MustCompile("\x00(\\d+)\x00")

func restoreLits(s string, lits []string) string {
	return litRefRe.ReplaceAllStringFunc(s, func(m string) string {
		n := 0
		for _, ch := range m[1 : len(m)-1] {
			n = n*10 + int(ch-'0')
		}
		if n < len(lits) {
			return lits[n]
		}
		return m
	})
}
