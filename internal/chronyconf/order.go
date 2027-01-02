package chronyconf

import (
	"fmt"
	"net/netip"
	"path"
	"sort"
	"strings"
)

// The main configuration file, which chronyd reads first.
const MainFile = "/etc/chrony/chrony.conf"

// Ref points at a line of a file.
type Ref struct {
	File string `json:"file"`
	Line int    `json:"line"`
}

// ConfEntry is a directive line of a file, enabled or commented out.
type ConfEntry struct {
	File string `json:"file"`
	Line int    `json:"line"`
	// Text is the line as written, without leading white space (and,
	// for a commented-out one, without its comment mark).
	Text    string `json:"text"`
	Enabled bool   `json:"enabled"`
	Parsed  *Line  `json:"parsed,omitempty"`
	// Error: the line does not pass EasyOpen5GS's checks (or chronyd
	// skips it); the line stays as it is unless changed.
	Error string `json:"error,omitempty"`
	// Read: chronyd reads the line (enabled, in a file it reads).
	Read bool `json:"read"`
	// Order is the line's place in chronyd's reading order (read lines).
	Order int `json:"order,omitempty"`
	// Effective: chronyd uses the line; false for one a later line of the
	// same setting overrides (OverriddenBy).
	Effective    bool `json:"effective"`
	OverriddenBy *Ref `json:"overridden_by,omitempty"`
}

// ConfFile is a configuration file and how chronyd comes to read it.
type ConfFile struct {
	Path string `json:"path"`
	// Read: chronyd reads it (chrony.conf, or reached by confdir, include
	// or sourcedir).
	Read bool `json:"read"`
	// Via is the line that makes chronyd read it.
	Via *Ref `json:"via,omitempty"`
	// Sources: a sources.d file (server, pool and peer lines only).
	Sources bool `json:"sources,omitempty"`
}

// Config is chrony's configuration as chronyd reads it.
type Config struct {
	Files   []ConfFile  `json:"files"`
	Entries []ConfEntry `json:"entries"`
	// External are directories and patterns chronyd reads that are not in
	// the files given (DHCP sources, a site's own directory).
	External []string `json:"external,omitempty"`
}

// Read works out chronyd's reading order of files (path -> content, the
// whole configuration: chrony.conf and the files it reads), and which line
// of each setting counts: chronyd reads chrony.conf line by line, reads the
// files of a confdir (by file name, the first directory's file of a name)
// or include (in path order) where that line is, and the .sources files of
// sourcedir after the rest. A setting given more than once keeps the last
// line read (per address family for the bind addresses); sources, allow
// and deny rules, directories and log flags add up.
func Read(files map[string]string) Config {
	var cfg Config
	info := map[string]*ConfFile{}
	var names []string
	for p := range files {
		names = append(names, p)
	}
	sort.Strings(names)
	for _, p := range names {
		info[p] = &ConfFile{Path: p, Sources: strings.HasSuffix(p, ".sources")}
	}
	order := 0
	var sourceFiles []string
	var visit func(p string, via *Ref, depth int)
	visit = func(p string, via *Ref, depth int) {
		fi := info[p]
		if fi == nil || fi.Read || depth > 10 {
			return
		}
		fi.Read, fi.Via = true, via
		for _, e := range fileEntries(p, files[p], false) {
			if e.Enabled && e.Parsed != nil {
				order++
				e.Read, e.Order = true, order
			}
			cfg.Entries = append(cfg.Entries, e)
			if !e.Enabled || e.Parsed == nil {
				continue
			}
			ref := &Ref{File: p, Line: e.Line}
			switch e.Parsed.Directive {
			case "confdir", "sourcedir":
				suffix := ".conf"
				if e.Parsed.Directive == "sourcedir" {
					suffix = ".sources"
				}
				got := dirFiles(names, strings.Fields(e.Parsed.Args[0]), suffix)
				for _, d := range strings.Fields(e.Parsed.Args[0]) {
					if !hasDir(names, d) {
						cfg.External = append(cfg.External, d)
					}
				}
				for _, f := range got {
					if suffix == ".sources" {
						if !info[f].Read {
							info[f].Read, info[f].Via = true, ref
							sourceFiles = append(sourceFiles, f)
						}
						continue
					}
					visit(f, ref, depth+1)
				}
			case "include":
				pat := e.Parsed.Args[0]
				n := 0
				for _, f := range names {
					if ok, _ := path.Match(pat, f); ok {
						visit(f, ref, depth+1)
						n++
					}
				}
				if n == 0 {
					cfg.External = append(cfg.External, pat)
				}
			}
		}
	}
	visit(MainFile, nil, 0)
	// The .sources files: chronyd reads them after the configuration
	// (their order doesn't matter: every line adds a source).
	for _, f := range sourceFiles {
		for _, e := range fileEntries(f, files[f], true) {
			if e.Enabled && e.Parsed != nil && e.Error == "" {
				order++
				e.Read, e.Order = true, order
			}
			cfg.Entries = append(cfg.Entries, e)
		}
	}
	// Files nobody reads: their lines are listed, not read.
	for _, p := range names {
		if !info[p].Read {
			cfg.Entries = append(cfg.Entries, fileEntries(p, files[p], info[p].Sources)...)
		}
		cfg.Files = append(cfg.Files, *info[p])
	}
	resolve(cfg.Entries)
	return cfg
}

func hasDir(names []string, dir string) bool {
	for _, n := range names {
		if path.Dir(n) == dir {
			return true
		}
	}
	return false
}

// dirFiles are the files with suffix in dirs, by file name, the first
// directory's of a name (chronyd's search_dirs).
func dirFiles(names, dirs []string, suffix string) []string {
	byBase := map[string]string{}
	for _, d := range dirs {
		for _, n := range names {
			if path.Dir(n) == d && strings.HasSuffix(n, suffix) && len(path.Base(n)) > len(suffix) {
				if _, ok := byBase[path.Base(n)]; !ok {
					byBase[path.Base(n)] = n
				}
			}
		}
	}
	var bases []string
	for b := range byBase {
		bases = append(bases, b)
	}
	sort.Strings(bases)
	out := make([]string, len(bases))
	for i, b := range bases {
		out[i] = byBase[b]
	}
	return out
}

// fileEntries lists a file's directive lines: enabled ones (with any
// problem), and commented-out lines that read as a valid directive.
func fileEntries(p, content string, sources bool) []ConfEntry {
	var out []ConfEntry
	lines := strings.Split(content, "\n")
	unterminated := !strings.HasSuffix(content, "\n")
	for i, raw := range lines {
		if i == len(lines)-1 && raw == "" {
			break
		}
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		e := ConfEntry{File: p, Line: i + 1}
		if strings.ContainsRune(CommentChars, rune(t[0])) {
			c := strings.TrimSpace(strings.TrimLeft(t, CommentChars))
			if c == "" || strings.HasSuffix(c, ".") || strings.HasSuffix(c, ":") {
				continue
			}
			l, err := Parse(c)
			if err != nil || len(Validate(l)) > 0 || !strings.EqualFold(strings.Fields(c)[0], l.Directive) || l.Directive == "include" {
				continue
			}
			e.Text, e.Parsed = c, &l
			out = append(out, e)
			continue
		}
		e.Text, e.Enabled = t, true
		l, err := Parse(t)
		switch {
		case err != nil:
			e.Error = err.Error()
		default:
			e.Parsed = &l
			if errs := Validate(l); len(errs) > 0 {
				e.Error = errs[0].Error()
			}
		}
		if sources && e.Parsed != nil {
			if d, _ := Lookup(e.Parsed.Directive); d != nil && !d.Sources {
				e.Error = "chronyd reads only server, pool and peer lines from a .sources file and skips this one"
			}
		}
		if sources && i == len(lines)-1 && unterminated {
			e.Error = "chronyd skips the last line of a .sources file when it doesn't end with a newline"
		}
		out = append(out, e)
	}
	return out
}

// SettingKey is the setting a line sets, for directives of which the last
// line counts ("" when every line adds up): the directive (its current
// name for an alias), and the address family for the bind addresses.
func SettingKey(l Line) string {
	d, ok := Lookup(l.Directive)
	if !ok {
		return ""
	}
	name := d.Name
	if d.Alias != "" {
		name = d.Alias
	}
	switch d.Repeat {
	case RepeatOnce:
		return name
	case RepeatFamily:
		v := ""
		if len(l.Args) > 0 {
			v = l.Args[0]
		}
		if strings.HasPrefix(v, "/") {
			return name + "/path"
		}
		if ip, err := netip.ParseAddr(v); err == nil && ip.Is6() {
			return name + "/ipv6"
		}
		return name + "/ipv4"
	}
	return ""
}

// resolve marks which read lines count.
func resolve(entries []ConfEntry) {
	last := map[string]int{}
	for i, e := range entries {
		if !e.Read {
			continue
		}
		entries[i].Effective = true
		k := SettingKey(*e.Parsed)
		if k == "" {
			continue
		}
		if j, ok := last[k]; !ok || entries[j].Order < e.Order {
			last[k] = i
		}
	}
	for i, e := range entries {
		if !e.Read {
			continue
		}
		if k := SettingKey(*e.Parsed); k != "" && last[k] != i {
			w := entries[last[k]]
			entries[i].Effective = false
			entries[i].OverriddenBy = &Ref{File: w.File, Line: w.Line}
		}
	}
}

// Effective returns the line that counts for a setting key, if any.
func (c Config) Effective(key string) (ConfEntry, bool) {
	for _, e := range c.Entries {
		if e.Effective && e.Parsed != nil && SettingKey(*e.Parsed) == key {
			return e, true
		}
	}
	return ConfEntry{}, false
}

// String renders a reference.
func (r Ref) String() string { return fmt.Sprintf("%s:%d", r.File, r.Line) }
