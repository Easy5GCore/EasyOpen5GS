package main

import (
	"path"
	"slices"
	"sort"
	"strings"
)

// open5gsNFs are the NFs whose YAML files EasyOpen5GS manages; o5Keys adds
// the NFs a fork brings (Globex5GS's EIR). The SEPP (roaming) is left out.
var open5gsNFs = []string{"amf", "ausf", "bsf", "hss", "mme", "nrf", "nssf", "pcf", "pcrf", "scp", "sgwc", "sgwu", "smf", "udm", "udr", "upf"}

var o5Skip = map[string]bool{"sepp": true}

// o5ParserFile reports whether a source file of the tarball holds config
// parsers (lib/app, lib/sbi, lib/gtp, lib/pfcp, lib/metrics, src/<nf>).
func o5ParserFile(rel string) bool {
	if strings.HasSuffix(rel, ".h") {
		// Headers only give the string #defines the parsers compare
		// keys with (OGS_SST_STRING).
		return strings.HasPrefix(rel, "lib/") || strings.HasPrefix(rel, "src/")
	}
	if !strings.HasSuffix(rel, ".c") {
		return false
	}
	for _, d := range []string{"lib/app/", "lib/sbi/", "lib/gtp/", "lib/pfcp/", "lib/metrics/", "lib/diameter/"} {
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
	return out
}
