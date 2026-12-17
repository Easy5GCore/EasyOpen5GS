package cfgformat

import (
	"fmt"
	"regexp"
	"strings"
)

// Chrony handles chrony.conf and its conf.d/*.conf and sources.d/*.sources
// files: one "directive arguments" per line, comments starting with '#',
// '!', ';' or '%'. Keys are "chrony:<directive>"; repeated directives
// (server, pool, allow...) get "#n" suffixes. A commented-out line
// ("#log tracking measurements statistics") is a disabled setting when
// its first word is a lowercase directive (Known, or the common ones
// below) and it doesn't read as prose (no final full stop).
type Chrony struct {
	Known func(name string) bool
}

// Name implements Format.
func (Chrony) Name() string { return "chrony" }

var (
	chronyLineRe     = regexp.MustCompile(`^(\s*)([A-Za-z][A-Za-z0-9_]*)(?:[ \t]+(.*?))?\s*$`)
	chronyDisabledRe = regexp.MustCompile(`^(\s*)[#!;%][#!;% ]?([a-z][a-z0-9_]*)(?:[ \t]+(.*?))?\s*$`)
)

// chronyCommon are directives chrony 4 accepts, for use without a catalog.
var chronyCommon = map[string]bool{}

func init() {
	for _, d := range strings.Fields("server pool peer refclock sourcedir confdir include keyfile driftfile makestep maxupdateskew " +
		"rtcsync rtcfile hwclockfile logdir log logchange leapsectz leapseclist allow deny cmdallow cmddeny bindaddress " +
		"bindcmdaddress port cmdport local ntsdumpdir ntsserverkey ntsservercert ntstrustedcerts dumpdir minsources " +
		"maxdistance hwtimestamp lock_all sched_priority user initstepslew smoothtime clientloglimit ratelimit authselectmode") {
		chronyCommon[d] = true
	}
}

func (c Chrony) known(name string) bool {
	if c.Known != nil && c.Known(name) {
		return true
	}
	return chronyCommon[name]
}

func (c Chrony) settings(content string) ([]Setting, error) {
	var out []Setting
	for n, l := range strings.Split(content, "\n") {
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		if strings.ContainsRune("#!;%", rune(t[0])) {
			m := chronyDisabledRe.FindStringSubmatch(l)
			if m == nil || !c.known(m[2]) || strings.HasSuffix(t, ".") || strings.HasSuffix(t, ":") {
				continue
			}
			s := Setting{Kind: "chrony", Name: m[2], Value: m[3], Type: TypeString, Line: n + 1}
			if m[3] == "" {
				s.Type = TypeFlag
			}
			out = append(out, s)
			continue
		}
		m := chronyLineRe.FindStringSubmatch(l)
		if m == nil {
			return nil, fmt.Errorf("line %d: expected a directive", n+1)
		}
		s := Setting{Kind: "chrony", Name: strings.ToLower(m[2]), Value: m[3], Type: TypeString, Enabled: true, Line: n + 1}
		if m[3] == "" {
			s.Type = TypeFlag
		}
		out = append(out, s)
	}
	keys := make([]string, len(out))
	for i := range out {
		keys[i] = "chrony:" + out[i].Name
	}
	for i, k := range numbered(keys, false) {
		out[i].Key = k
	}
	return out, nil
}

// Parse implements Format.
func (c Chrony) Parse(content string) ([]Setting, error) { return c.settings(content) }

// Apply implements Format.
func (c Chrony) Apply(content string, changes []Change) (string, error) {
	for _, ch := range changes {
		if strings.ContainsAny(ch.Value, "\r\n") {
			return "", fmt.Errorf("%s: value must be a single line", ch.Key)
		}
		st, err := c.settings(content)
		if err != nil {
			return "", err
		}
		var t *Setting
		for i := range st {
			if st[i].Key == ch.Key {
				t = &st[i]
				break
			}
		}
		val := strings.TrimSpace(ch.Value)
		if t == nil {
			if !ch.Create {
				return "", fmt.Errorf("%s: %w", ch.Key, ErrUnknownSetting)
			}
			name := ch.Name
			if name == "" {
				name = strings.TrimPrefix(ch.Key, "chrony:")
				if i := strings.LastIndex(name, "#"); i > 0 {
					name = name[:i]
				}
			}
			line := name
			if val != "" && ch.Type != TypeFlag {
				line += " " + val
			}
			if !ch.Enabled {
				line = "#" + line
			}
			// After the last line of the same directive, or at the end.
			after := 0
			for _, s := range st {
				if s.Name == name {
					after = s.Line
				}
			}
			if after > 0 {
				_, e := lineBounds(content, after)
				content = content[:e] + "\n" + line + content[e:]
				continue
			}
			if content != "" && !strings.HasSuffix(content, "\n") {
				content += "\n"
			}
			content += line + "\n"
			continue
		}
		if val == strings.TrimSpace(t.Value) && ch.Enabled == t.Enabled {
			continue
		}
		s, e := lineBounds(content, t.Line)
		indent := leadingSpace(content[s:e])
		line := t.Name
		if t.Type != TypeFlag || (val != "" && ch.Type != TypeFlag) {
			if val != "" {
				line += " " + val
			}
		}
		if !ch.Enabled {
			line = "#" + line
		}
		content = content[:s] + indent + line + content[e:]
	}
	return content, nil
}
