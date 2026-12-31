package main

import (
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// open5gsNFs are the NFs whose YAML files EasyOpen5GS manages; o5Keys adds
// the NFs a fork brings (EasyCore-gOpen5GS's EIR). The SEPP (roaming) is left out.
var open5gsNFs = []string{"amf", "ausf", "bsf", "hss", "mme", "nrf", "nssf", "pcf", "pcrf", "scp", "sgwc", "sgwu", "smf", "udm", "udr", "upf"}

var o5Skip = map[string]bool{"sepp": true}

// o5ParserFile reports whether a source file of the tarball holds config
// parsers (lib/app, lib/sbi, lib/gtp, lib/pfcp, lib/metrics, lib/dataplane, src/<nf>).
func o5ParserFile(rel string) bool {
	if strings.HasSuffix(rel, ".h") {
		// Headers only give the string #defines the parsers compare
		// keys with (OGS_SST_STRING).
		return strings.HasPrefix(rel, "lib/") || strings.HasPrefix(rel, "src/")
	}
	if !strings.HasSuffix(rel, ".c") {
		return false
	}
	for _, d := range []string{"lib/app/", "lib/sbi/", "lib/gtp/", "lib/pfcp/", "lib/metrics/", "lib/diameter/", "lib/dataplane/"} {
		if strings.HasPrefix(rel, d) {
			return true
		}
	}
	return strings.HasPrefix(rel, "src/")
}

// o5Keys returns, per NF, every key path its parsers accept.
func o5Keys(sources map[string]string) map[string]map[string]*o5Path {
	funcs := map[string][]*o5Func{}
	byDir := map[string][]*o5Func{}
	files := make([]string, 0, len(sources))
	for f := range sources {
		files = append(files, f)
	}
	sort.Strings(files)
	defs := map[string]string{}
	for _, f := range files {
		if strings.HasSuffix(f, ".h") {
			cDefines(sources[f], defs)
		}
	}
	for _, f := range files {
		if !strings.HasSuffix(f, ".c") {
			continue
		}
		for _, fn := range parseOpen5GSFuncs(f, sources[f], strings.HasPrefix(f, "src/"), defs) {
			funcs[fn.Name] = append(funcs[fn.Name], fn)
			byDir[path.Dir(f)] = append(byDir[path.Dir(f)], fn)
		}
	}
	for d, fns := range byDir {
		nf, ok := strings.CutPrefix(d, "src/")
		if !ok || strings.Contains(nf, "/") || o5Skip[nf] || slices.Contains(open5gsNFs, nf) {
			continue
		}
		for _, fn := range fns {
			if fn.Name == nf+"_context_parse_config" {
				open5gsNFs = append(open5gsNFs, nf)
				break
			}
		}
	}
	sort.Strings(open5gsNFs)
	out := map[string]map[string]*o5Path{}
	for _, nf := range open5gsNFs {
		keys := map[string]*o5Path{}
		var roots []*o5Func
		roots = append(roots, byDir["src/"+nf]...)
		for _, fn := range byDir["lib/app"] {
			if fn.Name == "parse_config" {
				roots = append(roots, fn)
			}
		}
		for _, r := range roots {
			o5Expand(funcs, r, keys)
		}
		delete(keys, "")
		out[nf] = keys
	}
	addIOSettings(sources, out)
	return out
}

// ioSettingRe matches one row of the data plane's table of numeric settings
// (lib/dataplane/io-config.c: { "receive_batch", SEEN_RECEIVE_BATCH, ...).
var ioSettingRe = regexp.MustCompile(`\{\s*"([a-z_0-9]+)"\s*,\s*SEEN_`)

// addIOSettings adds the numeric keys of <nf>.performance that the shared
// parser reads from a table instead of strcmp() calls, which the walk above
// cannot follow, for every NF whose parser reaches the performance section.
func addIOSettings(sources map[string]string, out map[string]map[string]*o5Path) {
	const file = "lib/dataplane/io-config.c"
	src, ok := sources[file]
	if !ok {
		return
	}
	// upf.performance.n6_steering is read through a callback in src/upf.
	if keys := out["upf"]; keys["upf.performance"] != nil && keys["upf.performance.n6_steering"] == nil {
		keys["upf.performance.n6_steering"] = &o5Path{Path: "upf.performance.n6_steering",
			File: "src/upf/context.c", Line: 1, Hints: map[string]bool{"string": true}}
	}
	for _, m := range ioSettingRe.FindAllStringSubmatchIndex(src, -1) {
		key := src[m[2]:m[3]]
		line := 1 + strings.Count(src[:m[0]], "\n")
		for nf, keys := range out {
			if keys[nf+".performance"] == nil {
				continue
			}
			p := nf + ".performance." + key
			if keys[p] == nil {
				keys[p] = &o5Path{Path: p, File: file, Line: line, Hints: map[string]bool{"int": true}}
			}
		}
	}
}
