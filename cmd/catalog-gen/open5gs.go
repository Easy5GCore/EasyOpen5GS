package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"embed"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/goccy/go-yaml"

	"github.com/Easy5GCore/EasyOpen5GS/internal/catalog"
)

// open5gsDocs holds the hand-written documentation of the Open5GS keys,
// written from the parsers' source (see docs-format in the package doc).
//
//go:embed open5gs/*.yaml
var open5gsDocs embed.FS

// o5Doc documents the keys whose path matches Match.
type o5Doc struct {
	Match  string   `yaml:"match"`
	NFs    []string `yaml:"nfs"`
	Group  string   `yaml:"group"`
	Type   string   `yaml:"type"`
	Values []any    `yaml:"values"`
	// ValueLabels names enum values whose spelling doesn't say what they
	// mean ({"1": "Profile A (X25519)"}).
	ValueLabels map[string]string `yaml:"value_labels"`
	Default     any               `yaml:"default"`
	DefaultText string            `yaml:"default_text"`
	Unit        string            `yaml:"unit"`
	Range       any               `yaml:"range"`
	Example     any               `yaml:"example"`
	Wizard      bool              `yaml:"wizard"`
	Secret      bool              `yaml:"secret"`
	Aliases     []string          `yaml:"aliases"`
	Desc        string            `yaml:"desc"`
	file        string
}

func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case []any, map[string]any:
		b, err := yaml.Marshal(x)
		if err != nil {
			return fmt.Sprint(x)
		}
		return strings.TrimSpace(string(b))
	}
	return fmt.Sprint(v)
}

func loadO5Docs() ([]o5Doc, error) {
	files, err := open5gsDocs.ReadDir("open5gs")
	if err != nil {
		return nil, err
	}
	var out []o5Doc
	for _, f := range files {
		b, err := open5gsDocs.ReadFile("open5gs/" + f.Name())
		if err != nil {
			return nil, err
		}
		var items []o5Doc
		if err := yaml.Unmarshal(b, &items); err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name(), err)
		}
		for i := range items {
			items[i].file = f.Name()
			if items[i].Match == "" {
				return nil, fmt.Errorf("%s: item %d has no match", f.Name(), i)
			}
		}
		out = append(out, items...)
	}
	return out, nil
}

// specificity ranks how closely a doc item targets a path for an NF; 0
// means it doesn't match.
func (d *o5Doc) specificity(nf, path string) int {
	if len(d.NFs) > 0 && !slices.Contains(d.NFs, nf) {
		return 0
	}
	m := d.Match
	switch {
	case m == "NF" || strings.HasPrefix(m, "NF.") || strings.HasPrefix(m, "NF["):
		if nf+m[2:] != path {
			return 0
		}
		if len(d.NFs) > 0 {
			return 3000 + len(m)
		}
		return 2000 + len(m)
	case strings.HasPrefix(m, "**."):
		suf := m[2:]
		if !strings.HasSuffix(path, suf) {
			return 0
		}
		return 1000 + len(m)
	}
	if m != path {
		return 0
	}
	return 4000 + len(m)
}

func bestDoc(docs []o5Doc, nf, path string) *o5Doc {
	var best *o5Doc
	score := 0
	for i := range docs {
		if s := docs[i].specificity(nf, path); s > score {
			best, score = &docs[i], s
		}
	}
	return best
}

// o5src selects the Open5GS source the catalog is built from (flags).
var o5src o5Source

type o5Source struct{ path, name, version, url string }

var (
	mesonProjectRe = regexp.MustCompile(`(?s)project\(\s*'([^']+)'.*?version\s*:\s*'([^']+)'`)
	githubRemoteRe = regexp.MustCompile(`^(?:https://github\.com/|git@github\.com:)([^/]+/[^/]+?)(?:\.git)?/?$`)
	knownNames     = map[string]string{"open5gs": "Open5GS", "easycore": "EasyCore-gOpen5GS", "globex5gs": "Globex5GS"}
)

// detect fills what the flags left empty: the pinned Open5GS release, or
// the checkout's meson project name and version, git commit and GitHub URL.
func (o *o5Source) detect() {
	if o.path == "" || strings.HasSuffix(o.path, ".gz") || strings.HasSuffix(o.path, ".tgz") {
		if o.name == "" {
			o.name = "Open5GS"
		}
		if o.version == "" {
			o.version = open5gsVersion
		}
		if o.url == "" && o.path == "" {
			o.url = open5gsDocsBaseURL
		}
		return
	}
	name, version := "Open5GS", ""
	if b, err := os.ReadFile(filepath.Join(o.path, "meson.build")); err == nil {
		if m := mesonProjectRe.FindSubmatch(b); m != nil {
			name, version = string(m[1]), string(m[2])
			if n, ok := knownNames[name]; ok {
				name = n
			}
		}
	}
	branch, commit := gitHead(o.path)
	if commit != "" {
		short := commit[:min(7, len(commit))]
		if branch != "" {
			version += " (" + branch + " " + short + ")"
		} else {
			version += " (" + short + ")"
		}
	}
	if o.name == "" {
		o.name = name
	}
	if o.version == "" {
		o.version = strings.TrimSpace(version)
	}
	if o.url == "" && commit != "" {
		if repo := githubRepoOf(o.path); repo != "" {
			o.url = "https://github.com/" + repo + "/blob/" + commit + "/"
		}
	}
}

// githubRepoOf is the owner/name of a checkout's GitHub remote: "origin" when
// it has one (a fork's clone often lists the upstream remote first, and the
// pinned commit may exist only in the fork), else the first remote.
func githubRepoOf(root string) string {
	b, err := os.ReadFile(filepath.Join(root, ".git", "config"))
	if err != nil {
		return ""
	}
	first, section := "", ""
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "[") {
			section = l
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !ok || strings.TrimSpace(k) != "url" {
			continue
		}
		m := githubRemoteRe.FindStringSubmatch(strings.TrimSpace(v))
		if m == nil {
			continue
		}
		if section == `[remote "origin"]` {
			return m[1]
		}
		if first == "" {
			first = m[1]
		}
	}
	return first
}

// gitHead reads a checkout's branch and commit from .git (no git needed).
func gitHead(root string) (branch, commit string) {
	b, err := os.ReadFile(filepath.Join(root, ".git", "HEAD"))
	if err != nil {
		return "", ""
	}
	head := strings.TrimSpace(string(b))
	ref, ok := strings.CutPrefix(head, "ref: ")
	if !ok {
		return "", head
	}
	branch = strings.TrimPrefix(ref, "refs/heads/")
	if b, err := os.ReadFile(filepath.Join(root, ".git", filepath.FromSlash(ref))); err == nil {
		return branch, strings.TrimSpace(string(b))
	}
	if b, err := os.ReadFile(filepath.Join(root, ".git", "packed-refs")); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if f := strings.Fields(l); len(f) == 2 && f[1] == ref {
				return branch, f[0]
			}
		}
	}
	return branch, ""
}

func buildOpen5GS(f *fetcher) (*catalog.DataFile, string, error) {
	var sources map[string]string
	origin := open5gsTarball
	switch {
	case o5src.path == "":
		tgz, err := f.get(open5gsTarball)
		if err != nil {
			return nil, "", err
		}
		if sources, err = tarSources(tgz, o5ParserFile); err != nil {
			return nil, "", err
		}
	case strings.HasSuffix(o5src.path, ".tar.gz") || strings.HasSuffix(o5src.path, ".tgz"):
		tgz, err := os.ReadFile(o5src.path)
		if err != nil {
			return nil, "", err
		}
		if sources, err = tarSources(tgz, o5ParserFile); err != nil {
			return nil, "", err
		}
		origin = filepath.Base(o5src.path)
	default:
		var err error
		if sources, err = treeSources(o5src.path, o5ParserFile); err != nil {
			return nil, "", err
		}
		origin = o5src.name + " source tree"
	}
	if len(sources) == 0 {
		return nil, "", fmt.Errorf("no parser sources (lib/app, lib/sbi, src/...) in %s", origin)
	}
	docs, err := loadO5Docs()
	if err != nil {
		return nil, "", err
	}
	df, keys, gaps := open5gsCatalog(o5Keys(sources), docs)
	for _, g := range gaps {
		log.Printf("open5gs: no documentation for %s", g)
	}
	if len(gaps) > 0 {
		log.Printf("open5gs: %d keys without documentation: add items to cmd/catalog-gen/open5gs/*.yaml", len(gaps))
	}
	df.Sources = []string{origin + " (lib/app, lib/sbi, lib/gtp, lib/pfcp, lib/metrics, src/*: the YAML parsers)",
		"cmd/catalog-gen/open5gs/*.yaml (descriptions written from that source and the shipped sample configs)"}
	return df, keys, nil
}

// treeSources reads the files keep() selects from a checked-out tree.
func treeSources(root string, keep func(string) bool) (map[string]string, error) {
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); n == ".git" || n == "build" || n == "subprojects" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !d.Type().IsRegular() || !keep(rel) {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[rel] = string(b)
		return nil
	})
	return out, err
}

// tarSources returns the files of a source tarball that keep() selects,
// by path relative to the top directory.
func tarSources(tgz []byte, keep func(string) bool) (map[string]string, error) {
	zr, err := gzip.NewReader(bytes.NewReader(tgz))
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
		if h.Typeflag != tar.TypeReg {
			continue
		}
		parts := strings.SplitN(h.Name, "/", 2)
		if len(parts) != 2 || !keep(parts[1]) {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(tr, 16<<20))
		if err != nil {
			return nil, err
		}
		out[parts[1]] = string(b)
	}
	return out, nil
}

// o5Node is a collapsed key of one NF.
type o5Node struct {
	path string
	kind string // leaf, list (of scalars), section
	src  *o5Path
	wild bool
}

// o5Collapse turns the parser paths of one NF into catalog nodes: a list
// of scalars ("x[]" with nothing under it) becomes the list key "x"; the
// item marker of a list of mappings ("x[]") is dropped (its parent and
// children carry the docs). Keys of the SEPP-only N32f server are dropped.
func o5Collapse(keys map[string]*o5Path) []o5Node {
	paths := make([]string, 0, len(keys))
	for p := range keys {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	hasChild := func(p string) bool {
		i := sort.SearchStrings(paths, p)
		for ; i < len(paths); i++ {
			q := paths[i]
			if !strings.HasPrefix(q, p) {
				break
			}
			if q != p && (strings.HasPrefix(q, p+".") || strings.HasPrefix(q, p+"[")) {
				return true
			}
		}
		return false
	}
	nodes := map[string]o5Node{}
	for _, p := range paths {
		k := keys[p]
		if strings.Contains(p, "n32f") {
			continue
		}
		if strings.HasSuffix(p, "[]") {
			if hasChild(p) {
				continue
			}
			base := strings.TrimSuffix(p, "[]")
			only := true
			for _, q := range paths {
				if q != p && q != base && (strings.HasPrefix(q, base+".") || strings.HasPrefix(q, base+"[")) {
					only = false
					break
				}
			}
			if only {
				src := keys[base]
				if src == nil {
					src = k
				}
				merged := *src
				merged.Hints = map[string]bool{}
				for h := range k.Hints {
					merged.Hints[h] = true
				}
				merged.Enum = slices.Clone(k.Enum)
				nodes[base] = o5Node{path: base, kind: "list", src: &merged}
			}
			continue
		}
		if _, done := nodes[p]; done {
			continue
		}
		kind := "leaf"
		if hasChild(p) {
			kind = "section"
		}
		nodes[p] = o5Node{path: p, kind: kind, src: k, wild: strings.Contains(p, "*")}
	}
	out := make([]o5Node, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out
}

var o5Types = map[string]string{
	"int": catalog.TypeInt, "string": catalog.TypeString, "bool": catalog.TypeBool, "float": catalog.TypeFloat,
	"enum": catalog.TypeEnum, "list": catalog.TypeList, "section": catalog.TypeSection, "list-of-mappings": catalog.TypeSection,
}

// open5gsCatalog builds the catalog entries of every NF's keys. It returns
// the data file, the parser key list (one "nf<TAB>path<TAB>status" line per
// key) and the keys no documentation item matches.
func open5gsCatalog(perNF map[string]map[string]*o5Path, docs []o5Doc) (*catalog.DataFile, string, []string) {
	df := &catalog.DataFile{Project: o5src.name, Version: o5src.version}
	type acc struct {
		e   catalog.Entry
		nfs []string
	}
	entries := map[string]*acc{}
	var keyLines, gaps []string
	add := func(nf, path, kind string, src *o5Path, d *o5Doc) {
		key := "yaml:" + path
		a := entries[key]
		if a == nil {
			e := catalog.Entry{Key: key, Kind: "yaml", Name: lastKey(path), Section: parentPath(path)}
			if d != nil {
				e.Group = d.Group
				e.Type = o5Types[d.Type]
				for _, v := range d.Values {
					e.Values = append(e.Values, str(v))
				}
				if len(d.ValueLabels) > 0 {
					e.ValueLabels = maps.Clone(d.ValueLabels)
				}
				e.Default = str(d.Default)
				e.DefaultText = d.DefaultText
				e.Unit = d.Unit
				e.Range = str(d.Range)
				e.Example = str(d.Example)
				e.Description = strings.TrimSpace(d.Desc)
				e.Wizard = d.Wizard
				e.Aliases = d.Aliases
			}
			if e.Type == "" {
				e.Type = o5TypeFromHints(kind, src)
			}
			if kind == "section" {
				e.Type = catalog.TypeSection
			}
			if len(e.Values) == 0 && src != nil && len(src.Enum) > 0 {
				e.Values = slices.Clone(src.Enum)
				if e.Type == catalog.TypeString {
					e.Type = catalog.TypeEnum
				}
			}
			if src != nil && src.File != "" {
				e.URL = fmt.Sprintf("%s%s#L%d", o5src.url, src.File, src.Line)
				e.Source = fmt.Sprintf("%s %s parser: %s:%d", o5src.name, o5src.version, src.File, src.Line)
			}
			a = &acc{e: e}
			entries[key] = a
		}
		if !slices.Contains(a.nfs, nf) {
			a.nfs = append(a.nfs, nf)
		}
	}
	for _, nf := range open5gsNFs {
		for _, n := range o5Collapse(perNF[nf]) {
			if n.wild {
				// A key the parser compares with a caller's variable
				// (logger.<file|default>.path): the documented spellings.
				// Exact items, and "NF." items for this NF.
				re := wildRe(n.path)
				found := false
				seen := map[string]bool{}
				for i := range docs {
					m := docs[i].Match
					if strings.HasPrefix(m, "**") {
						continue
					}
					if rest, ok := strings.CutPrefix(m, "NF."); ok {
						if len(docs[i].NFs) > 0 && !slices.Contains(docs[i].NFs, nf) {
							continue
						}
						m = nf + "." + rest
					}
					if seen[m] || !re.MatchString(m) {
						continue
					}
					seen[m] = true
					found = true
					// The wildcard's kind is the union of its matches'
					// (logger.* is a section because logger.file is): the
					// item's own type decides.
					d := bestDoc(docs, nf, m)
					kind := n.kind
					if d != nil && d.Type != "" {
						kind = ""
					}
					add(nf, m, kind, n.src, d)
					keyLines = append(keyLines, nf+"\t"+m+"\tok")
				}
				if !found {
					keyLines = append(keyLines, nf+"\t"+n.path+"\tunmapped")
					gaps = append(gaps, nf+": "+n.path)
				}
				continue
			}
			d := bestDoc(docs, nf, n.path)
			status := "ok"
			if d == nil || strings.TrimSpace(d.Desc) == "" {
				status = "undocumented"
				gaps = append(gaps, nf+": "+n.path)
			}
			add(nf, n.path, n.kind, n.src, d)
			keyLines = append(keyLines, nf+"\t"+n.path+"\t"+status)
		}
	}
	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		a := entries[k]
		// Keys every NF accepts (logger, global) are not tied to a role;
		// the NF's own section and keys only some NFs read are.
		if len(a.nfs) < len(open5gsNFs) {
			sort.Strings(a.nfs)
			a.e.Roles = a.nfs
		}
		df.Entries = append(df.Entries, a.e)
	}
	sort.Strings(keyLines)
	keyLines = slices.Compact(keyLines)
	sort.Strings(gaps)
	gaps = slices.Compact(gaps)
	head := "# Every YAML key the " + o5src.name + " " + o5src.version + " config parsers accept, per NF, recovered from the\n" +
		"# C source by cmd/catalog-gen; TestOpen5GSCoverage checks the catalog documents each one.\n" +
		"# Columns: nf, key path ([] marks list items), status (ok, undocumented, unmapped).\n"
	return df, head + strings.Join(keyLines, "\n") + "\n", gaps
}

func o5TypeFromHints(kind string, src *o5Path) string {
	if kind == "list" {
		return catalog.TypeList
	}
	if kind == "section" {
		return catalog.TypeSection
	}
	if src == nil {
		return catalog.TypeString
	}
	switch {
	case src.Hints["bool"]:
		return catalog.TypeBool
	case src.Hints["int"]:
		return catalog.TypeInt
	case src.Hints["float"]:
		return catalog.TypeFloat
	}
	return catalog.TypeString
}

func wildRe(p string) *regexp.Regexp {
	parts := strings.Split(p, "*")
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	return regexp.MustCompile("^" + strings.Join(parts, `[A-Za-z0-9_\-]+`) + "$")
}

// lastKey is the last key of a path: "port" for "amf.ngap.server[].port".
func lastKey(p string) string {
	p = strings.TrimSuffix(p, "[]")
	if i := strings.LastIndex(p, "."); i >= 0 {
		return p[i+1:]
	}
	return p
}

// parentPath is the path of the block holding a key.
func parentPath(p string) string {
	p = strings.TrimSuffix(p, "[]")
	if i := strings.LastIndex(p, "."); i >= 0 {
		return p[:i]
	}
	return ""
}
