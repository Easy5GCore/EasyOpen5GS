package chronyconf

import (
	"errors"
	"fmt"
	"path"
	"strings"
)

// EasyOpen5GS's own files. The time settings view writes OwnSources and
// OwnConf (and keeps what it doesn't show); lines the chrony page adds go
// there too. NTPRoleFile belongs to the core plan's NTP service address.
const (
	OwnSources  = "/etc/chrony/sources.d/easyopen5gs.sources"
	OwnConf     = "/etc/chrony/conf.d/easyopen5gs.conf"
	NTPRoleFile = "/etc/chrony/conf.d/easyopen5gs-ntp.conf"
)

// OwnHeader starts a file EasyOpen5GS creates.
const OwnHeader = "# Managed by EasyOpen5GS (Chrony page). Lines edited by hand are kept.\n"

// Ops of a Change.
const (
	OpSet     = "set"
	OpAdd     = "add"
	OpRemove  = "remove"
	OpEnable  = "enable"
	OpDisable = "disable"
)

// LineChange is one edit of the configuration.
type LineChange struct {
	Op string `json:"op" enum:"set,add,remove,enable,disable"`
	// File and Line point at the line a set, remove, enable or disable
	// changes; Expect is its text as shown (Entry.Text), so a change to a
	// line that moved meanwhile goes to the right line or is refused.
	File   string `json:"file,omitempty"`
	Line   int    `json:"line,omitempty"`
	Expect string `json:"expect,omitempty"`
	// Value is the new line (set, add).
	Value *Line `json:"value,omitempty"`
}

// ErrConflict: the line a change names is no longer there.
var ErrConflict = errors.New("the configuration changed meanwhile")

// IsOwn reports whether a file is one EasyOpen5GS writes (lines removed
// from it are deleted; elsewhere they are commented out, so a file of
// Ubuntu's keeps its shape and the line can be brought back).
func IsOwn(p string) bool {
	return p == OwnSources || p == OwnConf || p == NTPRoleFile
}

// AddTarget is the file a new line goes to: server, pool and peer lines to
// EasyOpen5GS's .sources file (chronyd can reload those), any other to its
// conf.d file.
func AddTarget(l Line) string {
	if d, ok := Lookup(l.Directive); ok && d.Sources {
		return OwnSources
	}
	return OwnConf
}

// Apply makes the changes to files (path -> content; a file missing from
// it is created when a line is added to it) and returns the files it
// changed. Every new line is validated. An "add" of a setting of which the
// last line counts edits that line instead when there is one, so a
// setting is never given twice by the page.
func Apply(files map[string]string, changes []LineChange) (map[string]string, error) {
	out := map[string]string{}
	get := func(p string) (string, bool) {
		if c, ok := out[p]; ok {
			return c, true
		}
		c, ok := files[p]
		return c, ok
	}
	for i, ch := range changes {
		var text string
		if ch.Op == OpSet || ch.Op == OpAdd {
			if ch.Value == nil {
				return nil, fmt.Errorf("change %d: %s needs the new line", i+1, ch.Op)
			}
			if errs := Validate(*ch.Value); len(errs) > 0 {
				return nil, &ChangeError{Index: i, Errors: errs}
			}
			t, err := Render(*ch.Value)
			if err != nil {
				return nil, err
			}
			if err := Check(t); err != nil {
				return nil, &ChangeError{Index: i, Errors: []FieldError{{Message: err.Error()}}}
			}
			text = t
		}
		if ch.Op == OpAdd {
			cur := map[string]string{}
			for p, c := range files {
				cur[p] = c
			}
			for p, c := range out {
				cur[p] = c
			}
			if k := SettingKey(*ch.Value); k != "" {
				if e, ok := Read(cur).Effective(k); ok {
					ch = LineChange{Op: OpSet, File: e.File, Line: e.Line, Expect: e.Text, Value: ch.Value}
				}
			}
		}
		if ch.Op == OpAdd {
			target := ch.File
			if target == "" {
				target = AddTarget(*ch.Value)
			}
			if d, _ := Lookup(ch.Value.Directive); strings.HasSuffix(target, ".sources") && !d.Sources {
				return nil, fmt.Errorf("change %d: a .sources file holds only server, pool and peer lines", i+1)
			}
			c, ok := get(target)
			if !ok || strings.TrimSpace(c) == "" {
				c = OwnHeader
			}
			out[target] = addLine(c, text, ch.Value.Directive)
			continue
		}
		c, ok := get(ch.File)
		if !ok {
			return nil, fmt.Errorf("%w: %s is gone", ErrConflict, ch.File)
		}
		lines := strings.Split(c, "\n")
		idx, err := locate(lines, ch)
		if err != nil {
			return nil, err
		}
		indent := lines[idx][:len(lines[idx])-len(strings.TrimLeft(lines[idx], " \t"))]
		switch ch.Op {
		case OpSet:
			if strings.HasSuffix(ch.File, ".sources") {
				if d, _ := Lookup(ch.Value.Directive); !d.Sources {
					return nil, fmt.Errorf("change %d: a .sources file holds only server, pool and peer lines", i+1)
				}
			}
			lines[idx] = indent + text
		case OpRemove:
			if IsOwn(ch.File) {
				lines = append(lines[:idx], lines[idx+1:]...)
			} else if t := strings.TrimSpace(lines[idx]); !strings.ContainsRune(CommentChars, rune(t[0])) {
				lines[idx] = indent + "#" + t
			}
		case OpDisable:
			t := strings.TrimSpace(lines[idx])
			if !strings.ContainsRune(CommentChars, rune(t[0])) {
				lines[idx] = indent + "#" + t
			}
		case OpEnable:
			t := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(lines[idx]), CommentChars))
			if err := Check(t); err != nil {
				return nil, &ChangeError{Index: i, Errors: []FieldError{{Message: err.Error()}}}
			}
			lines[idx] = indent + t
		default:
			return nil, fmt.Errorf("change %d: unknown op %q", i+1, ch.Op)
		}
		out[ch.File] = strings.Join(lines, "\n")
	}
	return out, nil
}

// locate finds the line a change names: at its line number when the text
// there is the one expected, otherwise the only line with that text.
func locate(lines []string, ch LineChange) (int, error) {
	match := func(l string) bool {
		t := strings.TrimSpace(l)
		if t == "" {
			return false
		}
		if t == ch.Expect {
			return true
		}
		return strings.ContainsRune(CommentChars, rune(t[0])) && strings.TrimSpace(strings.TrimLeft(t, CommentChars)) == ch.Expect
	}
	if ch.Line >= 1 && ch.Line <= len(lines) && match(lines[ch.Line-1]) {
		return ch.Line - 1, nil
	}
	found := -1
	for i, l := range lines {
		if match(l) {
			if found >= 0 {
				return 0, fmt.Errorf("%w: %s line %d changed, and %q is on several lines", ErrConflict, path.Base(ch.File), ch.Line, ch.Expect)
			}
			found = i
		}
	}
	if found < 0 {
		return 0, fmt.Errorf("%w: %q is no longer in %s; reload the page", ErrConflict, ch.Expect, ch.File)
	}
	return found, nil
}

// addLine adds a line after the file's last line of the same directive,
// or at the end.
func addLine(content, line, directive string) string {
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	after := -1
	for i, l := range lines {
		if f := strings.Fields(l); len(f) > 0 && strings.EqualFold(f[0], directive) {
			after = i
		}
	}
	if after < 0 {
		lines = append(lines, line)
	} else {
		lines = append(lines[:after+1], append([]string{line}, lines[after+1:]...)...)
	}
	return strings.Join(lines, "\n") + "\n"
}

// ChangeError lists the problems of one change's new line.
type ChangeError struct {
	Index  int
	Errors []FieldError
}

func (e *ChangeError) Error() string {
	var m []string
	for _, x := range e.Errors {
		m = append(m, x.Error())
	}
	return fmt.Sprintf("change %d: %s", e.Index+1, strings.Join(m, "; "))
}
