package main

// The node and BIND exporters' command-line options, read from their Go
// sources (kingpin flags) at the versions Ubuntu 26.04 ships, with the
// flags they take from github.com/prometheus/exporter-toolkit (listen
// address, TLS) and github.com/prometheus/common (logging), and Debian's
// packaging patches applied.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/paulmataruso/easyopen5gs/internal/catalog"
)

var (
	nodeExporterTarball = "https://github.com/prometheus/node_exporter/archive/refs/tags/v" + nodeExporterVersion + ".tar.gz"
	nodeExporterPatch   = "https://salsa.debian.org/go-team/packages/prometheus-node-exporter/-/raw/debian/" + nodeExporterDebian + "/debian/patches/0001-Debian-defaults.patch"
	bindExporterTarball = "https://github.com/prometheus-community/bind_exporter/archive/refs/tags/v" + bindExporterVersion + ".tar.gz"
	goModRe             = regexp.MustCompile(`(?m)^\s*(github\.com/prometheus/(?:exporter-toolkit|common))\s+(v[0-9][^\s]*)`)
)

func buildNodeExporter(f *fetcher) (*catalog.DataFile, error) {
	files, err := tarGoFiles(f, nodeExporterTarball, func(p string) bool {
		return p == "go.mod" || p == "README.md" || strings.HasSuffix(p, ".go") && (path.Dir(p) == "." || path.Dir(p) == "collector")
	})
	if err != nil {
		return nil, err
	}
	patch, err := f.get(nodeExporterPatch)
	if err != nil {
		return nil, err
	}
	if err := applyPatch(files, string(patch)); err != nil {
		return nil, fmt.Errorf("debian patch: %w", err)
	}
	deps, sources, err := toolkitFlags(f, files)
	if err != nil {
		return nil, err
	}
	fl, collectors := goFlags(files)
	fl = append(fl, deps...)
	desc := collectorDocs(files["README.md"])
	for _, c := range collectors {
		help := "Enable the " + c.name + " collector."
		if d := desc[c.name]; d != "" {
			help = "The " + c.name + " collector: " + d
		}
		fl = append(fl, promFlag{name: "collector." + c.name, help: help, def: strconv.FormatBool(c.on), bool: true})
	}
	if len(fl) < 80 {
		return nil, fmt.Errorf("only %d node_exporter flags found", len(fl))
	}
	e := argsEntry("node_exporter "+nodeExporterVersion+" (Ubuntu package "+nodeExporterDebian+")", "the host metrics exporter",
		"/etc/default/prometheus-node-exporter", sortFlags(fl),
		"node_exporter "+nodeExporterVersion+" source (kingpin flags, README collector list), with Debian's default-settings patch",
		"https://github.com/prometheus/node_exporter/tree/v"+nodeExporterVersion+"#collectors")
	return &catalog.DataFile{Project: "node_exporter", Version: nodeExporterVersion,
		Sources: append([]string{nodeExporterTarball, nodeExporterPatch}, sources...), Entries: []catalog.Entry{e}}, nil
}

func buildBindExporter(f *fetcher) (*catalog.DataFile, error) {
	files, err := tarGoFiles(f, bindExporterTarball, func(p string) bool {
		return p == "go.mod" || strings.HasSuffix(p, ".go") && (path.Dir(p) == "." || path.Dir(p) == "bind")
	})
	if err != nil {
		return nil, err
	}
	deps, sources, err := toolkitFlags(f, files)
	if err != nil {
		return nil, err
	}
	fl, _ := goFlags(files)
	fl = append(fl, deps...)
	if len(fl) < 8 {
		return nil, fmt.Errorf("only %d bind_exporter flags found", len(fl))
	}
	e := argsEntry("bind_exporter "+bindExporterVersion+" (Ubuntu package "+bindExporterDebian+")", "the BIND metrics exporter",
		"/etc/default/prometheus-bind-exporter", sortFlags(fl),
		"bind_exporter "+bindExporterVersion+" source (kingpin flags)",
		"https://github.com/prometheus-community/bind_exporter/tree/v"+bindExporterVersion)
	return &catalog.DataFile{Project: "bind_exporter", Version: bindExporterVersion,
		Sources: append([]string{bindExporterTarball}, sources...), Entries: []catalog.Entry{e}}, nil
}

func sortFlags(fl []promFlag) []promFlag {
	seen := map[string]bool{}
	var out []promFlag
	for _, f := range fl {
		if !seen[f.name] {
			seen[f.name] = true
			out = append(out, f)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

var addFlagsRe = regexp.MustCompile(`kingpinflag\.AddFlags\([^,]+,\s*"([^"]+)"\)|webflag\.AddFlags\([^,]+,\s*"([^"]+)"\)`)

// toolkitFlags reads the flags an exporter takes from exporter-toolkit
// (web.*) and prometheus/common (log.*), at the versions its go.mod pins.
func toolkitFlags(f *fetcher, files map[string]string) ([]promFlag, []string, error) {
	var out []promFlag
	var sources []string
	// The listen address the exporter passes to the toolkit.
	addr := ""
	for _, n := range sortedKeys(files) {
		if m := addFlagsRe.FindStringSubmatch(files[n]); m != nil {
			addr = m[1] + m[2]
		}
	}
	for _, m := range goModRe.FindAllStringSubmatch(files["go.mod"], -1) {
		paths := map[string][]string{
			"github.com/prometheus/exporter-toolkit": {"web/kingpinflag/flag.go"},
			"github.com/prometheus/common":           {"promslog/flag/flag.go", "promslog/slog.go"},
		}[m[1]]
		src := map[string]string{}
		for _, p := range paths {
			url := "https://raw.githubusercontent.com/" + strings.TrimPrefix(m[1], "github.com/") + "/" + m[2] + "/" + p
			b, err := f.get(url)
			if err != nil {
				return nil, nil, err
			}
			src[p] = string(b)
			sources = append(sources, url)
		}
		fl, _ := goFlags(src)
		for i := range fl {
			if fl[i].name == "web.listen-address" && fl[i].def == "" {
				fl[i].def = addr
			}
		}
		out = append(out, fl...)
	}
	if len(out) == 0 {
		return nil, nil, fmt.Errorf("no exporter-toolkit or prometheus/common flags found")
	}
	return out, sources, nil
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// tarGoFiles reads the files of a source tarball that keep matches (paths
// without the top directory).
func tarGoFiles(f *fetcher, url string, keep func(string) bool) (map[string]string, error) {
	b, err := f.get(url)
	if err != nil {
		return nil, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(zr)
	out := map[string]string{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		_, p, ok := strings.Cut(h.Name, "/")
		if !ok || h.Typeflag != tar.TypeReg || !keep(p) {
			continue
		}
		c, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}
		out[p] = string(c)
	}
	return out, nil
}

var hunkRe = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+\d+(?:,\d+)? @@`)

// applyPatch applies a unified diff to files (paths relative to the
// source root, as "a/<path>" in the diff).
func applyPatch(files map[string]string, patch string) error {
	lines := strings.Split(patch, "\n")
	var target string
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if strings.HasPrefix(l, "+++ ") {
			target = strings.TrimPrefix(strings.Fields(strings.TrimPrefix(l, "+++ "))[0], "b/")
			continue
		}
		m := hunkRe.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		var old, new []string
		j := i + 1
		for ; j < len(lines); j++ {
			h := lines[j]
			if strings.HasPrefix(h, "@@") || strings.HasPrefix(h, "diff ") || strings.HasPrefix(h, "--- ") && j+1 < len(lines) && strings.HasPrefix(lines[j+1], "+++ ") {
				break
			}
			switch {
			case h == "":
				old, new = append(old, ""), append(new, "")
			case h[0] == ' ':
				old, new = append(old, h[1:]), append(new, h[1:])
			case h[0] == '-':
				old = append(old, h[1:])
			case h[0] == '+':
				new = append(new, h[1:])
			case h[0] == '\\':
			default:
				j = len(lines) // the mail footer
			}
		}
		i = j - 1
		// Trailing blank context from the end of the patch text.
		for len(old) > 0 && len(new) > 0 && old[len(old)-1] == "" && new[len(new)-1] == "" {
			old, new = old[:len(old)-1], new[:len(new)-1]
		}
		content, ok := files[target]
		if !ok {
			continue // a file we don't read (tests, docs)
		}
		src := strings.Split(content, "\n")
		start, _ := strconv.Atoi(m[1])
		at := -1
		for d := 0; d < len(src) && at < 0; d++ {
			for _, p := range []int{start - 1 + d, start - 1 - d} {
				if p >= 0 && p+len(old) <= len(src) && equalLines(src[p:p+len(old)], old) {
					at = p
					break
				}
			}
		}
		if at < 0 {
			return fmt.Errorf("%s: hunk at line %s does not apply", target, m[1])
		}
		src = append(src[:at], append(append([]string{}, new...), src[at+len(old):]...)...)
		files[target] = strings.Join(src, "\n")
	}
	return nil
}

func equalLines(a, b []string) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// goCollector is a node_exporter collector and whether it is on by default.
type goCollector struct {
	name string
	on   bool
}

// goFlags reads the kingpin flags the Linux build of a package defines.
func goFlags(files map[string]string) ([]promFlag, []goCollector) {
	fset := token.NewFileSet()
	consts := &goEnv{strs: map[string]string{}, lists: map[string][]string{}}
	var parsed []*ast.File
	for _, n := range sortedKeys(files) {
		if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") || !linuxFile(n, files[n]) {
			continue
		}
		af, err := parser.ParseFile(fset, n, files[n], 0)
		if err != nil {
			continue
		}
		parsed = append(parsed, af)
	}
	// Twice: a value may use one declared in a later file.
	for pass := 0; pass < 2; pass++ {
		goDecls(parsed, consts)
	}
	return goFlagsOf(parsed, consts)
}

// goDecls records the string constants and string lists declared.
func goDecls(parsed []*ast.File, consts *goEnv) {
	for _, af := range parsed {
		for _, d := range af.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST && g.Tok != token.VAR {
				continue
			}
			for _, sp := range g.Specs {
				vs := sp.(*ast.ValueSpec)
				for i, id := range vs.Names {
					if i >= len(vs.Values) {
						continue
					}
					if s, ok := goString(vs.Values[i], consts); ok {
						consts.strs[id.Name] = s
					} else if l, ok := vs.Values[i].(*ast.CompositeLit); ok {
						consts.lists[id.Name] = goList(l, consts)
					}
				}
			}
		}
	}
}

func goFlagsOf(parsed []*ast.File, consts *goEnv) ([]promFlag, []goCollector) {
	var flags []promFlag
	var collectors []goCollector
	for _, af := range parsed {
		var stack []ast.Node
		ast.Inspect(af, func(n ast.Node) bool {
			if n == nil {
				stack = stack[:len(stack)-1]
				return true
			}
			stack = append(stack, n)
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "registerCollector" && len(call.Args) >= 2 {
				if name, ok := goString(call.Args[0], consts); ok {
					on := false
					if d, ok := call.Args[1].(*ast.Ident); ok {
						on = d.Name == "defaultEnabled" || d.Name == "true"
					}
					collectors = append(collectors, goCollector{name, on})
				}
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Flag" || len(call.Args) < 2 {
				return true
			}
			name, ok := goString(call.Args[0], consts)
			if !ok || strings.Contains(name, "%") {
				return true
			}
			help, _ := goString(call.Args[1], consts)
			fl := promFlag{name: name, help: help}
			hidden := false
			// The builder methods called on the flag, innermost first.
			var cur ast.Expr = call
			for k := len(stack) - 2; k >= 1; k -= 2 {
				s, ok := stack[k].(*ast.SelectorExpr)
				if !ok || s.X != cur {
					break
				}
				c, ok := stack[k-1].(*ast.CallExpr)
				if !ok || c.Fun != s {
					break
				}
				switch s.Sel.Name {
				case "Default":
					var vals []string
					for _, a := range c.Args {
						if v, ok := goString(a, consts); ok {
							vals = append(vals, v)
						}
					}
					fl.def = strings.Join(vals, ",")
				case "Hidden":
					hidden = true
				case "Bool", "BoolVar":
					fl.bool = true
				case "Strings", "StringsVar", "Enums":
					fl.repeat = true
				case "Enum", "EnumVar":
					for _, a := range c.Args {
						if v, ok := goString(a, consts); ok {
							fl.values = append(fl.values, v)
						}
					}
				}
				cur = c
			}
			if !hidden {
				if fl.repeat && !strings.Contains(strings.ToLower(fl.help), "repeatable") {
					fl.help = strings.TrimSpace(fl.help) + " (repeatable)"
				}
				flags = append(flags, fl)
			}
			return true
		})
	}
	return flags, collectors
}

// goEnv holds the string constants and string-list variables of the
// files read.
type goEnv struct {
	strs  map[string]string
	lists map[string][]string
}

func goList(l *ast.CompositeLit, env *goEnv) []string {
	var out []string
	for _, el := range l.Elts {
		if s, ok := goString(el, env); ok {
			out = append(out, s)
		}
	}
	return out
}

// goString evaluates a string expression: literals, constants and
// concatenations.
func goString(e ast.Expr, consts *goEnv) (string, bool) {
	switch v := e.(type) {
	case *ast.BasicLit:
		if v.Kind == token.STRING {
			s, err := strconv.Unquote(v.Value)
			return s, err == nil
		}
		if v.Kind == token.INT || v.Kind == token.FLOAT {
			return v.Value, true
		}
	case *ast.Ident:
		s, ok := consts.strs[v.Name]
		return s, ok
	case *ast.SelectorExpr:
		// bind.ServerStats: a constant of another package read.
		s, ok := consts.strs[v.Sel.Name]
		return s, ok
	case *ast.BinaryExpr:
		if v.Op == token.ADD {
			a, ok1 := goString(v.X, consts)
			b, ok2 := goString(v.Y, consts)
			return a + b, ok1 && ok2
		}
	case *ast.ParenExpr:
		return goString(v.X, consts)
	case *ast.CallExpr:
		s, ok := v.Fun.(*ast.SelectorExpr)
		if !ok {
			break
		}
		switch {
		case len(v.Args) == 1 && (s.Sel.Name == "Itoa" || s.Sel.Name == "Sprint"):
			// strconv.Itoa(n), fmt.Sprint(x): the literal argument.
			return goString(v.Args[0], consts)
		case s.Sel.Name == "Join" && len(v.Args) == 2:
			// strings.Join(promslog.LevelFlagOptions, ", ")
			sep, ok := goString(v.Args[1], consts)
			var list []string
			switch a := v.Args[0].(type) {
			case *ast.Ident:
				list = consts.lists[a.Name]
			case *ast.SelectorExpr:
				list = consts.lists[a.Sel.Name]
			}
			return strings.Join(list, sep), ok && list != nil
		case s.Sel.Name == "String" && len(v.Args) == 0:
			// (&statisticGroups{a, b}).String(): the values, comma-separated.
			x := s.X
			if p, ok := x.(*ast.ParenExpr); ok {
				x = p.X
			}
			if u, ok := x.(*ast.UnaryExpr); ok {
				x = u.X
			}
			if l, ok := x.(*ast.CompositeLit); ok {
				return strings.Join(goList(l, consts), ","), true
			}
		}
	}
	return "", false
}

var goOSes = []string{"aix", "android", "darwin", "dragonfly", "freebsd", "illumos", "ios", "js", "netbsd", "openbsd", "plan9", "solaris", "wasip1", "windows"}

// linuxFile reports whether a Go file is part of a linux/amd64 build.
func linuxFile(name, src string) bool {
	base := strings.TrimSuffix(path.Base(name), ".go")
	parts := strings.Split(base, "_")
	for _, p := range parts[1:] {
		for _, os := range goOSes {
			if p == os {
				return false
			}
		}
	}
	for _, l := range strings.Split(src, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "package ") {
			break
		}
		if constraint.IsGoBuild(t) {
			x, err := constraint.Parse(t)
			if err != nil {
				return true
			}
			return x.Eval(func(tag string) bool {
				switch tag {
				case "linux", "amd64", "unix", "gc", "cgo":
					return true
				}
				return strings.HasPrefix(tag, "go1.")
			})
		}
	}
	return true
}

var readmeRowRe = regexp.MustCompile(`^([a-z0-9_]+)\s*\|\s*(.*?)\s*\|\s*(.*)$`)

// collectorDocs reads the collector tables of node_exporter's README.
func collectorDocs(readme string) map[string]string {
	out := map[string]string{}
	in := false
	for _, l := range strings.Split(readme, "\n") {
		if strings.HasPrefix(l, "### ") {
			in = l == "### Enabled by default" || l == "### Disabled by default" || l == "### Deprecated"
			continue
		}
		m := readmeRowRe.FindStringSubmatch(strings.ReplaceAll(strings.TrimSpace(l), `\_`, "_"))
		if !in || m == nil || out[m[1]] != "" {
			continue
		}
		d := promMarkdown(strings.TrimSpace(m[2]))
		if !fdTerminalRe.MatchString(d) {
			d += "."
		}
		out[m[1]] = d
	}
	return out
}
