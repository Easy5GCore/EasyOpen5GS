package cfgformat

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Statement formats: freeDiameter's "Key = value;" files and BIND's
// named.conf ("name value;" statements, "name { ... };" blocks). Both end
// statements with ';' outside quotes and braces. Edits replace only a
// value's characters; switching a one-line statement off comments it out.

// stmt is one parsed statement.
type stmt struct {
	name       string
	nameStart  int // byte offsets in the content
	valStart   int // after "=" (freeDiameter) or the name (BIND)
	valEnd     int // before ';'
	line       int // 1-based line of the name
	endLine    int
	block      []stmt // statements inside "{ ... }" (BIND blocks)
	blockOpen  int    // offset of "{", -1 without a block
	blockClose int    // offset of "}"
	label      string // BIND: the block's argument (zone "example")
}

type stmtSyntax struct {
	equals  bool // freeDiameter: name = value
	cstyle  bool // BIND: also // and /* */ comments
	nesting bool // parse "{ ... }" blocks as sub-statements
}

// scanStmts parses the statements between from and to.
func scanStmts(src string, from, to int, syn stmtSyntax) ([]stmt, error) {
	var out []stmt
	i := from
	line := 1 + strings.Count(src[:from], "\n")
	lineComment := func(k int) bool {
		return src[k] == '#' || syn.cstyle && src[k] == '/' && k+1 < to && src[k+1] == '/'
	}
	blockComment := func(k int) bool {
		return syn.cstyle && src[k] == '/' && k+1 < to && src[k+1] == '*'
	}
	for {
		// Blanks and comments.
		for i < to {
			c := src[i]
			if c == '\n' {
				line++
				i++
			} else if c == ' ' || c == '\t' || c == '\r' || c == ';' {
				i++
			} else if lineComment(i) {
				for i < to && src[i] != '\n' {
					i++
				}
			} else if blockComment(i) {
				j := strings.Index(src[i+2:to], "*/")
				if j < 0 {
					return out, fmt.Errorf("line %d: unterminated comment", line)
				}
				line += strings.Count(src[i:i+4+j], "\n")
				i += 4 + j
			} else {
				break
			}
		}
		if i >= to {
			return out, nil
		}
		st := stmt{nameStart: i, line: line, blockOpen: -1, blockClose: -1}
		j := i
		for j < to && isNameByte(src[j]) {
			j++
		}
		if j == i {
			return out, fmt.Errorf("line %d: expected a name, found %q", line, string(src[i]))
		}
		st.name = src[i:j]
		st.valStart = j
		if syn.equals {
			k := j
			for k < to && (src[k] == ' ' || src[k] == '\t') {
				k++
			}
			if k < to && src[k] == '=' {
				st.valStart = k + 1
			}
		}
		// Up to ';' at depth 0, outside quotes and comments.
		depth := 0
		k := st.valStart
		for {
			if k >= to {
				return out, fmt.Errorf("line %d: %s: missing ';'", st.line, st.name)
			}
			c := src[k]
			if c == '"' {
				for k++; k < to && src[k] != '"'; k++ {
					if src[k] == '\\' {
						k++
					} else if src[k] == '\n' {
						line++
					}
				}
			} else if c == '\n' {
				line++
			} else if lineComment(k) {
				for k < to && src[k] != '\n' {
					k++
				}
				continue
			} else if blockComment(k) {
				e := strings.Index(src[k+2:to], "*/")
				if e < 0 {
					return out, fmt.Errorf("line %d: unterminated comment", line)
				}
				line += strings.Count(src[k:k+4+e], "\n")
				k += 4 + e
				continue
			} else if c == '{' {
				if depth == 0 && st.blockOpen < 0 {
					st.blockOpen = k
				}
				depth++
			} else if c == '}' {
				depth--
				if depth == 0 && st.blockClose < 0 {
					st.blockClose = k
				}
				if depth < 0 {
					return out, fmt.Errorf("line %d: unexpected '}'", line)
				}
			} else if c == ';' && depth == 0 {
				break
			}
			k++
		}
		st.valEnd = k
		st.endLine = line
		if syn.nesting && st.blockOpen >= 0 && st.blockClose > st.blockOpen {
			st.label = strings.TrimSpace(src[st.valStart:st.blockOpen])
			// One level: the statements of options { } and zone { };
			// their own blocks ("listen-on { ::1; }") are values.
			inner := syn
			inner.nesting = false
			sub, err := scanStmts(src, st.blockOpen+1, st.blockClose, inner)
			if err != nil {
				return out, err
			}
			st.block = sub
		}
		out = append(out, st)
		i = k + 1
	}
}

func isNameByte(c byte) bool {
	return c == '_' || c == '-' || c == '.' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// stmtValue renders a statement's value for the GUI: a single quoted string
// without its quotes, anything else as written (on one line).
func stmtValue(raw string) (string, string, bool) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", TypeFlag, false
	}
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' && !strings.Contains(v[1:len(v)-1], `"`) {
		return v[1 : len(v)-1], TypeString, true
	}
	if _, err := strconv.ParseInt(v, 10, 64); err == nil {
		return v, TypeInt, false
	}
	switch strings.ToLower(v) {
	case "yes", "no", "true", "false":
		return v, TypeBool, false
	}
	return strings.Join(strings.Fields(v), " "), TypeString, false
}

// renderStmtValue writes a value, quoted when the old one was.
func renderStmtValue(v string, quoted bool) (string, error) {
	if strings.ContainsAny(v, "\n\r") {
		return "", fmt.Errorf("value must be a single line")
	}
	v = strings.TrimSpace(v)
	if quoted && !strings.HasPrefix(v, `"`) {
		return `"` + strings.ReplaceAll(v, `"`, `\"`) + `"`, nil
	}
	return v, nil
}

// lineBounds returns the byte offsets of a 1-based line (without "\n").
func lineBounds(src string, line int) (int, int) {
	start := 0
	for n := 1; n < line; n++ {
		i := strings.IndexByte(src[start:], '\n')
		if i < 0 {
			return len(src), len(src)
		}
		start += i + 1
	}
	end := strings.IndexByte(src[start:], '\n')
	if end < 0 {
		return start, len(src)
	}
	return start, start + end
}

func sortByLine[T any](items []T, line func(T) int) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && line(items[j]) < line(items[j-1]); j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

// numbered gives repeated keys "#n" suffixes in file order.
func numbered(keys []string, fold bool) []string {
	counts := map[string]int{}
	out := make([]string, len(keys))
	for i, k := range keys {
		c := k
		if fold {
			c = strings.ToLower(k)
		}
		if n := counts[c]; n > 0 {
			k = fmt.Sprintf("%s#%d", k, n)
		}
		counts[c]++
		out[i] = k
	}
	return out
}

// --- freeDiameter ---

// FreeDiameter handles freeDiameter's configuration (`Identity = "x";`,
// flags such as "No_SCTP;", `ConnectPeer = "id" { ConnectTo = "a"; };`).
// Keys are "fd:<Directive>"; directives that repeat (LoadExtension,
// ConnectPeer, ListenOn) get "#n" suffixes. A commented-out one-line
// directive ("#No_IPv6;") is a disabled setting when the name is a
// directive (Known, or freeDiameter 1.5's keyword list).
type FreeDiameter struct {
	Known func(name string) bool
}

// Name implements Format.
func (FreeDiameter) Name() string { return "freediameter" }

var fdDisabledRe = regexp.MustCompile(`^(\s*)#+\s*([A-Za-z_][A-Za-z0-9_]*)\s*(=\s*(.*?))?\s*;\s*$`)

// fdDirectives are freeDiameter 1.5's directives (libfdcore/fdd.l).
var fdDirectives = map[string]bool{}

func init() {
	for _, d := range strings.Fields("Identity Realm Port SecPort No_IP No_IPv6 No_TCP No_SCTP Prefer_TCP TLS_old_method SCTP_streams " +
		"AppServThreads RoutingInThreads RoutingOutThreads IncomingQueueLimit OutgoingQueueLimit LocalQueueLimit ListenOn " +
		"ThreadsPerServer ProcessingPeersPattern ProcessingPeersMinimum TcTimer TwTimer NoRelay LoadExtension ConnectPeer " +
		"TLS_Cred TLS_CA TLS_CRL TLS_Prio TLS_DH_bits TLS_DH_file RouteRecordInAnswers include") {
		fdDirectives[strings.ToLower(d)] = true
	}
}

func (f FreeDiameter) known(name string) bool {
	if f.Known != nil && f.Known(name) {
		return true
	}
	return fdDirectives[strings.ToLower(name)]
}

type fdSetting struct {
	Setting
	st     *stmt
	quoted bool
}

func (f FreeDiameter) settings(content string) ([]fdSetting, error) {
	sts, err := scanStmts(content, 0, len(content), stmtSyntax{equals: true})
	if err != nil {
		return nil, err
	}
	var items []fdSetting
	for i := range sts {
		st := &sts[i]
		hasEq := st.valStart > st.nameStart+len(st.name)
		val, typ, quoted := stmtValue(content[st.valStart:st.valEnd])
		if !hasEq {
			val, typ = "", TypeFlag
		}
		s := fdSetting{Setting: Setting{Kind: "fd", Name: st.name, Value: val, Type: typ, Enabled: true, Line: st.line}, st: st, quoted: quoted}
		if st.endLine > st.line {
			s.NoToggle = "spans several lines: switch it off in Advanced mode"
		}
		items = append(items, s)
	}
	for n, l := range strings.Split(content, "\n") {
		m := fdDisabledRe.FindStringSubmatch(l)
		if m == nil || !f.known(m[2]) {
			continue
		}
		val, typ, quoted := stmtValue(m[4])
		if m[3] == "" {
			val, typ = "", TypeFlag
		}
		items = append(items, fdSetting{Setting: Setting{Kind: "fd", Name: m[2], Value: val, Type: typ, Line: n + 1}, quoted: quoted})
	}
	sortByLine(items, func(s fdSetting) int { return s.Line })
	keys := make([]string, len(items))
	for i := range items {
		keys[i] = "fd:" + items[i].Name
	}
	for i, k := range numbered(keys, true) {
		items[i].Key = k
	}
	return items, nil
}

// Parse implements Format.
func (f FreeDiameter) Parse(content string) ([]Setting, error) {
	st, err := f.settings(content)
	if err != nil {
		return nil, err
	}
	out := make([]Setting, len(st))
	for i := range st {
		out[i] = st[i].Setting
	}
	return out, nil
}

// Apply implements Format.
func (f FreeDiameter) Apply(content string, changes []Change) (string, error) {
	for _, ch := range changes {
		st, err := f.settings(content)
		if err != nil {
			return "", err
		}
		var t *fdSetting
		for i := range st {
			if strings.EqualFold(st[i].Key, ch.Key) {
				t = &st[i]
				break
			}
		}
		switch {
		case t == nil:
			if !ch.Create {
				return "", fmt.Errorf("%s: %w", ch.Key, ErrUnknownSetting)
			}
			name := ch.Name
			if name == "" {
				name = strings.TrimPrefix(ch.Key, "fd:")
				if i := strings.LastIndex(name, "#"); i > 0 {
					name = name[:i]
				}
			}
			line := name + ";"
			if ch.Type != TypeFlag {
				v, err := renderStmtValue(ch.Value, ch.Type != TypeInt && !strings.ContainsAny(ch.Value, `"{`))
				if err != nil {
					return "", fmt.Errorf("%s: %w", ch.Key, err)
				}
				line = name + " = " + v + ";"
			}
			if !ch.Enabled {
				line = "#" + line
			}
			if content != "" && !strings.HasSuffix(content, "\n") {
				content += "\n"
			}
			content += line + "\n"
		case t.st != nil:
			if t.Type != TypeFlag && ch.Value != t.Value {
				v, err := renderStmtValue(ch.Value, t.quoted)
				if err != nil {
					return "", fmt.Errorf("%s: %w", ch.Key, err)
				}
				content = content[:t.st.valStart] + " " + v + content[t.st.valEnd:]
			}
			if !ch.Enabled {
				if t.NoToggle != "" {
					return "", fmt.Errorf("%s %s", ch.Key, t.NoToggle)
				}
				s, _ := lineBounds(content, t.Line)
				content = content[:s] + "#" + content[s:]
			}
		default: // a commented-out directive
			s, e := lineBounds(content, t.Line)
			m := fdDisabledRe.FindStringSubmatch(content[s:e])
			if m == nil {
				return "", fmt.Errorf("%s: line %d changed", ch.Key, t.Line)
			}
			nl := m[2] + ";"
			if m[3] != "" {
				v, err := renderStmtValue(ch.Value, t.quoted)
				if err != nil {
					return "", fmt.Errorf("%s: %w", ch.Key, err)
				}
				nl = m[2] + " = " + v + ";"
			}
			if !ch.Enabled {
				nl = "#" + nl
			}
			content = content[:s] + m[1] + nl + content[e:]
		}
	}
	return content, nil
}

// --- BIND ---

// Bind handles named.conf files. Settings are the statements inside the
// options and logging blocks ("bind:options.recursion") and inside each
// zone block ("bind:zone.file", section `zone "example"`, "#n" for the
// next zones), plus the top-level include statements. Values are shown as
// written (a single quoted string without its quotes). A commented-out
// one-line statement inside those blocks is a disabled setting when Known
// says it's a statement of that block.
type Bind struct {
	Known func(key string) bool
}

// Name implements Format.
func (Bind) Name() string { return "bind" }

var (
	bindDisabledRe = regexp.MustCompile(`^(\s*)(?://+|#+)\s*([a-z0-9][a-z0-9-]*)(\s+(.*?))?\s*;\s*$`)
	bindBlocks     = map[string]bool{"options": true, "logging": true, "zone": true}
)

type bindSetting struct {
	Setting
	st     *stmt
	quoted bool
}

func (b Bind) settings(content string) ([]bindSetting, error) {
	sts, err := scanStmts(content, 0, len(content), stmtSyntax{cstyle: true, nesting: true})
	if err != nil {
		return nil, err
	}
	var out []bindSetting
	lines := strings.Split(content, "\n")
	for i := range sts {
		top := &sts[i]
		if !bindBlocks[top.name] || top.blockOpen < 0 {
			if top.name == "include" {
				val, typ, q := stmtValue(content[top.valStart:top.valEnd])
				out = append(out, bindSetting{Setting: Setting{Key: "bind:include", Kind: "bind", Name: "include", Value: val, Type: typ, Enabled: true, Line: top.line}, st: top, quoted: q})
			}
			continue
		}
		section := top.name
		if top.label != "" {
			section += " " + top.label
		}
		var items []bindSetting
		for j := range top.block {
			st := &top.block[j]
			val, typ, q := stmtValue(content[st.valStart:st.valEnd])
			s := bindSetting{Setting: Setting{Key: "bind:" + top.name + "." + st.name, Kind: "bind", Section: section, Name: st.name, Value: val, Type: typ, Enabled: true, Line: st.line}, st: st, quoted: q}
			if st.endLine > st.line {
				s.NoToggle = "spans several lines: switch it off in Advanced mode"
			}
			items = append(items, s)
		}
		openLine := 1 + strings.Count(content[:top.blockOpen], "\n")
		closeLine := 1 + strings.Count(content[:top.blockClose], "\n")
		for n := openLine; n < closeLine-1 && n < len(lines); n++ {
			m := bindDisabledRe.FindStringSubmatch(lines[n])
			key := "bind:" + top.name + "." + m2(m)
			if m == nil || b.Known == nil || !b.Known(key) {
				continue
			}
			val, typ, q := stmtValue(m[4])
			items = append(items, bindSetting{Setting: Setting{Key: key, Kind: "bind", Section: section, Name: m[2], Value: val, Type: typ, Line: n + 1}, quoted: q})
		}
		sortByLine(items, func(s bindSetting) int { return s.Line })
		out = append(out, items...)
	}
	keys := make([]string, len(out))
	for i := range out {
		keys[i] = out[i].Key
	}
	for i, k := range numbered(keys, false) {
		out[i].Key = k
	}
	return out, nil
}

func m2(m []string) string {
	if m == nil {
		return ""
	}
	return m[2]
}

// Parse implements Format.
func (b Bind) Parse(content string) ([]Setting, error) {
	st, err := b.settings(content)
	if err != nil {
		return nil, err
	}
	out := make([]Setting, len(st))
	for i := range st {
		out[i] = st[i].Setting
	}
	return out, nil
}

// Apply implements Format.
func (b Bind) Apply(content string, changes []Change) (string, error) {
	for _, ch := range changes {
		st, err := b.settings(content)
		if err != nil {
			return "", err
		}
		var t *bindSetting
		for i := range st {
			if st[i].Key == ch.Key {
				t = &st[i]
				break
			}
		}
		if t == nil {
			if !ch.Create {
				return "", fmt.Errorf("%s: %w", ch.Key, ErrUnknownSetting)
			}
			if content, err = b.insert(content, ch); err != nil {
				return "", fmt.Errorf("%s: %w", ch.Key, err)
			}
			continue
		}
		v, err := renderStmtValue(ch.Value, t.quoted)
		if err != nil {
			return "", fmt.Errorf("%s: %w", ch.Key, err)
		}
		if t.st != nil {
			if ch.Value != t.Value {
				content = content[:t.st.valStart] + " " + v + content[t.st.valEnd:]
			}
			if !ch.Enabled {
				if t.NoToggle != "" {
					return "", fmt.Errorf("%s %s", ch.Key, t.NoToggle)
				}
				s, _ := lineBounds(content, t.Line)
				ind := leadingSpace(content[s:])
				content = content[:s] + ind + "// " + content[s+len(ind):]
			}
			continue
		}
		s, e := lineBounds(content, t.Line)
		m := bindDisabledRe.FindStringSubmatch(content[s:e])
		if m == nil {
			return "", fmt.Errorf("%s: line %d changed", ch.Key, t.Line)
		}
		nl := m[2] + ";"
		if v != "" {
			nl = m[2] + " " + v + ";"
		}
		if !ch.Enabled {
			nl = "// " + nl
		}
		content = content[:s] + m[1] + nl + content[e:]
	}
	return content, nil
}

// insert adds a statement at the end of its block ("bind:options.x"), or a
// top-level include.
func (b Bind) insert(content string, ch Change) (string, error) {
	k := strings.TrimPrefix(ch.Key, "bind:")
	if i := strings.LastIndex(k, "#"); i > 0 {
		k = k[:i]
	}
	block, name, ok := strings.Cut(k, ".")
	if !ok {
		if block != "include" {
			return "", fmt.Errorf("top-level statements are added in Advanced mode")
		}
		v, err := renderStmtValue(ch.Value, true)
		if err != nil {
			return "", err
		}
		if content != "" && !strings.HasSuffix(content, "\n") {
			content += "\n"
		}
		return content + "include " + v + ";\n", nil
	}
	if block == "zone" {
		return "", fmt.Errorf("zone statements are added in Advanced mode")
	}
	sts, err := scanStmts(content, 0, len(content), stmtSyntax{cstyle: true, nesting: true})
	if err != nil {
		return "", err
	}
	for _, st := range sts {
		if st.name != block || st.blockOpen < 0 {
			continue
		}
		indent := "\t"
		if len(st.block) > 0 {
			s, _ := lineBounds(content, st.block[0].line)
			indent = leadingSpace(content[s:])
		}
		v, err := renderStmtValue(ch.Value, false)
		if err != nil {
			return "", err
		}
		line := indent + name + " " + v + ";"
		if v == "" {
			line = indent + name + ";"
		}
		if !ch.Enabled {
			line = indent + "// " + strings.TrimLeft(line, " \t")
		}
		closeLine := 1 + strings.Count(content[:st.blockClose], "\n")
		s, _ := lineBounds(content, closeLine)
		if strings.TrimSpace(content[s:st.blockClose]) != "" {
			// "};" shares a line with a statement: add it before the brace.
			return content[:st.blockClose] + "\n" + line + "\n" + content[st.blockClose:], nil
		}
		return content[:s] + line + "\n" + content[s:], nil
	}
	return "", fmt.Errorf("this file has no %s block; add one in Advanced mode", block)
}
