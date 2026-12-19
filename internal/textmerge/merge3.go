// Package textmerge is the line-based three-way merge (diff3-like) used to
// keep the admin's edits across core deployments and to rebase a component
// draft onto a live file that changed under it.
package textmerge

import (
	"fmt"
	"strings"
)

// Conflict is one place where both sides changed the same base lines
// differently. Where both sides replaced a region line for line, each line
// is its own conflict; any other overlap is one conflict for the region.
type Conflict struct {
	// Line is the 1-based line of the base where the region starts.
	Line int
	// Ours and Theirs are the two versions of the region, with their newlines.
	Ours, Theirs []string
}

// Side is the answer to one conflict.
type Side int

// Answers to a conflict. Unset keeps ours (and leaves the conflict open).
const (
	Unset Side = iota
	Ours
	Theirs
)

// Merge3 merges two line-based edits of base: ours (for example the live
// file with the admin's edits, or a draft) and theirs (a new rendering, or
// the live file the draft must catch up with). It reports the lines
// where both changed the same place differently. Like diff3, a region that
// only one side changed takes that side's version; unlike diff3, where
// both sides replaced a region line for line, each line is resolved on its
// own, so neighbouring edits of different lines don't conflict.
func Merge3(base, ours, theirs string) (string, []string) {
	merged, cs := Merge3Detail(base, ours, theirs, nil)
	var out []string
	for _, c := range cs {
		out = append(out, fmt.Sprintf("near line %d: %s", c.Line, summarize(c.Ours, c.Theirs)))
	}
	return merged, out
}

// Merge3Detail is Merge3 with the conflicts in full and an answer for each:
// pick[i] says whose version of conflict i the result takes (Unset, or a
// missing entry, keeps ours). It returns every conflict, answered or not.
func Merge3Detail(base, ours, theirs string, pick []Side) (string, []Conflict) {
	b, o, t := splitKeep(base), splitKeep(ours), splitKeep(theirs)
	mo, mt := matchLines(b, o), matchLines(b, t)
	var out []string
	var conflicts []Conflict
	choose := func(line int, ro, rt []string) []string {
		i := len(conflicts)
		conflicts = append(conflicts, Conflict{Line: line + 1, Ours: ro, Theirs: rt})
		if i < len(pick) && pick[i] == Theirs {
			return rt
		}
		return ro // the admin's text; the caller decides
	}
	resolve := func(rb, ro, rt []string, baseLine int) {
		switch {
		case equal(ro, rb):
			out = append(out, rt...)
		case equal(rt, rb), same(ro, rt):
			out = append(out, ro...)
		case len(ro) == len(rb) && len(rt) == len(rb):
			for i := range rb {
				switch {
				case ro[i] == rb[i]:
					out = append(out, rt[i])
				case rt[i] == rb[i], sameLine(ro[i], rt[i]):
					out = append(out, ro[i])
				default:
					out = append(out, choose(baseLine+i, ro[i:i+1], rt[i:i+1])...)
				}
			}
		default:
			out = append(out, choose(baseLine, ro, rt)...)
		}
	}
	i, jo, jt := 0, 0, 0
	for {
		k := i
		for k < len(b) && (mo[k] < 0 || mt[k] < 0) {
			k++
		}
		if k == len(b) {
			resolve(b[i:], o[jo:], t[jt:], i)
			break
		}
		resolve(b[i:k], o[jo:mo[k]], t[jt:mt[k]], i)
		out = append(out, b[k])
		i, jo, jt = k+1, mo[k]+1, mt[k]+1
	}
	return strings.Join(out, ""), conflicts
}

func summarize(ours, theirs []string) string {
	first := func(l []string) string {
		for _, x := range l {
			if s := strings.TrimSpace(x); s != "" {
				if len(s) > 80 {
					s = s[:80] + "…"
				}
				return s
			}
		}
		return "(removed)"
	}
	return fmt.Sprintf("yours %q, new %q", first(ours), first(theirs))
}

// splitKeep splits into lines that keep their newline, so joining restores the text.
func splitKeep(s string) []string {
	if s == "" {
		return nil
	}
	return strings.SplitAfter(s, "\n")
}

// same reports whether both sides made the same change: line for line
// equal, or differing only in a trailing comment one of them added (sameLine).
// The merge then keeps ours, so an admin's comment survives a rendering that
// now writes the same setting.
func same(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !sameLine(a[i], b[i]) {
			return false
		}
	}
	return true
}

// sameLine reports whether two lines are equal once a trailing comment
// ("# ..." after the content and whitespace) and trailing
// whitespace are dropped. Comment-only and blank lines must match exactly,
// so two different comments never count as the same line.
func sameLine(a, b string) bool {
	if a == b {
		return true
	}
	ca, cb := uncommented(a), uncommented(b)
	return ca != "" && ca == cb
}

// uncommented is the line without its trailing comment and trailing
// whitespace, or "" for a blank or comment-only line. A '#' counts as a
// comment only after whitespace and outside single or double quotes.
func uncommented(l string) string {
	t := strings.TrimRight(l, " \t\r\n")
	var quote byte
	for i := 0; i < len(t); i++ {
		c := t[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '#' && (i == 0 || t[i-1] == ' ' || t[i-1] == '\t'):
			t = strings.TrimRight(t[:i], " \t")
			if strings.TrimSpace(t) == "" {
				return ""
			}
			return t
		}
	}
	if strings.TrimSpace(t) == "" {
		return ""
	}
	return t
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// matchLines maps each line of a to its partner in b in a longest common
// subsequence, or -1. Common prefix and suffix are matched directly, so the
// quadratic part only covers the region that differs.
func matchLines(a, b []string) []int {
	m := make([]int, len(a))
	for i := range m {
		m[i] = -1
	}
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		m[pre] = pre
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		m[len(a)-1-suf] = len(b) - 1 - suf
		suf++
	}
	ra, rb := a[pre:len(a)-suf], b[pre:len(b)-suf]
	n, k := len(ra), len(rb)
	if n == 0 || k == 0 {
		return m
	}
	// dp[i][j] = LCS length of ra[i:], rb[j:].
	dp := make([][]int32, n+1)
	for i := range dp {
		dp[i] = make([]int32, k+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := k - 1; j >= 0; j-- {
			switch {
			case ra[i] == rb[j]:
				dp[i][j] = dp[i+1][j+1] + 1
			case dp[i+1][j] >= dp[i][j+1]:
				dp[i][j] = dp[i+1][j]
			default:
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	for i, j := 0, 0; i < n && j < k; {
		switch {
		case ra[i] == rb[j]:
			m[pre+i] = pre + j
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			i++
		default:
			j++
		}
	}
	return m
}
