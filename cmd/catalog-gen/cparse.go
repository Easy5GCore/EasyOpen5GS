package main

// A small C tokenizer and a walker that recovers the YAML keys the Open5GS
// config parsers accept. Open5GS has no schema: every parser walks the YAML
// document with ogs_yaml_iter_* and compares each key with strcmp, e.g.
//
//	ogs_yaml_iter_recurse(&amf_iter, &ngap_iter);
//	while (ogs_yaml_iter_next(&ngap_iter)) {
//	    const char *ngap_key = ogs_yaml_iter_key(&ngap_iter);
//	    if (!strcmp(ngap_key, "server")) { ...
//
// The walker tracks which collection each iterator walks (its key path),
// which iterator each key variable reads, and the strcmp literals of the
// if-blocks enclosing every recurse, value read and call. Paths of the
// shared library parsers carry placeholders for their parameters
// ($iter, %key, {name}) that call sites fill in.

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

type ctok struct {
	kind byte // 'i' identifier, 's' string, 'n' number, 'p' punctuation
	text string
	line int
}

var cDefineRe = regexp.MustCompile(`(?m)^\s*#\s*define\s+([A-Za-z_][A-Za-z0-9_]*)\s+"([^"]*)"\s*$`)

// cDefines collects the string-literal #defines of a source or header.
func cDefines(src string, into map[string]string) {
	for _, m := range cDefineRe.FindAllStringSubmatch(src, -1) {
		into[m[1]] = m[2]
	}
}

// ctokenize splits C source into tokens, dropping comments and
// preprocessor lines; identifiers #defined as a string literal (in the file
// itself or in global) are replaced by that literal (APP_NAME,
// OGS_SBI_INTERFACE_NAME_N32F).
func ctokenize(src string, global map[string]string) []ctok {
	defs := map[string]string{}
	for k, v := range global {
		defs[k] = v
	}
	cDefines(src, defs)
	var out []ctok
	line := 1
	bol := true // only whitespace since the start of the line
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == '\n':
			line++
			bol = true
			i++
			continue
		case c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v':
			i++
			continue
		case c == '#' && bol:
			// Preprocessor line, with continuations.
			for i < len(src) && src[i] != '\n' {
				if src[i] == '\\' && i+1 < len(src) && src[i+1] == '\n' {
					line++
					i += 2
					continue
				}
				i++
			}
			continue
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			i += 2
			for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
				if src[i] == '\n' {
					line++
				}
				i++
			}
			i += 2
			continue
		}
		bol = false
		switch {
		case c == '"' || c == '\'':
			j := i + 1
			var sb strings.Builder
			for j < len(src) && src[j] != c {
				if src[j] == '\\' && j+1 < len(src) {
					sb.WriteByte(src[j+1])
					j += 2
					continue
				}
				if src[j] == '\n' {
					line++
				}
				sb.WriteByte(src[j])
				j++
			}
			kind := byte('s')
			if c == '\'' {
				kind = 'n'
			}
			// Adjacent string literals concatenate.
			if kind == 's' && len(out) > 0 && out[len(out)-1].kind == 's' {
				out[len(out)-1].text += sb.String()
			} else {
				out = append(out, ctok{kind, sb.String(), line})
			}
			i = j + 1
		case c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z':
			j := i
			for j < len(src) && (src[j] == '_' || src[j] >= 'A' && src[j] <= 'Z' || src[j] >= 'a' && src[j] <= 'z' || src[j] >= '0' && src[j] <= '9') {
				j++
			}
			w := src[i:j]
			if v, ok := defs[w]; ok {
				out = append(out, ctok{'s', v, line})
			} else {
				out = append(out, ctok{'i', w, line})
			}
			i = j
		case c >= '0' && c <= '9':
			j := i
			for j < len(src) && (src[j] == '.' || src[j] == '_' || src[j] >= '0' && src[j] <= '9' || src[j] >= 'A' && src[j] <= 'Z' || src[j] >= 'a' && src[j] <= 'z') {
				j++
			}
			out = append(out, ctok{'n', src[i:j], line})
			i = j
		default:
			two := ""
			if i+1 < len(src) {
				two = src[i : i+2]
			}
			switch two {
			case "->", "==", "!=", "&&", "||", "<=", ">=", "++", "--", "<<", ">>", "+=", "-=", "*=", "/=", "|=", "&=":
				out = append(out, ctok{'p', two, line})
				i += 2
			default:
				out = append(out, ctok{'p', string(c), line})
				i++
			}
		}
	}
	return out
}

// o5Path is a key path a parser accepts.
type o5Path struct {
	Path string
	File string
	Line int
	// Hints are the value reads seen on the key: bool, int, float, string.
	Hints map[string]bool
	// Enum lists the literals the parser compares the value with.
	Enum []string
	// AliasOf names the key this one is an alternative spelling of
	// (strcmp(k, "apn") || strcmp(k, "dnn")).
	AliasOf string
}

// o5Call is a call from one parser function to another.
type o5Call struct {
	Callee string
	Args   []string // "iter:<path>", "key:<path>", "lit:<text>", "null", "?"
}

// o5Func is one parser function.
type o5Func struct {
	Name   string
	File   string
	Params []string
	Paths  []o5Path
	Calls  []o5Call
}

type o5frame struct {
	depth int
	iter  string   // iterator whose key the if compared
	paths []string // key paths (more than one for aliases joined with ||)
	// stmt marks an if without braces: the frame ends at the next ';'.
	stmt bool
}

// parseOpen5GSFuncs walks every function of a file that touches the YAML
// iterators (with all, every function: the NFs' init code only calls the
// library parsers).
func parseOpen5GSFuncs(file, src string, all bool, defs map[string]string) []*o5Func {
	toks := ctokenize(src, defs)
	var out []*o5Func
	depth := 0
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.kind == 'p' && t.text == "{" {
			if depth == 0 {
				// A function body: name ( params ) {
				name, params := funcHeader(toks, i)
				end := matchBrace(toks, i)
				if name != "" && (all || hasYAML(toks[i:end])) {
					f := &o5Func{Name: name, File: file, Params: params}
					walkBody(f, toks[i:end+1])
					out = append(out, f)
				}
				i = end
				continue
			}
			depth++
		} else if t.kind == 'p' && t.text == "}" {
			depth--
		}
	}
	return out
}

func hasYAML(toks []ctok) bool {
	for _, t := range toks {
		if t.kind == 'i' && strings.HasPrefix(t.text, "ogs_yaml_iter_") {
			return true
		}
	}
	return false
}

func matchBrace(toks []ctok, i int) int {
	d := 0
	for j := i; j < len(toks); j++ {
		if toks[j].kind != 'p' {
			continue
		}
		switch toks[j].text {
		case "{":
			d++
		case "}":
			d--
			if d == 0 {
				return j
			}
		}
	}
	return len(toks) - 1
}

func matchParen(toks []ctok, i int) int {
	d := 0
	for j := i; j < len(toks); j++ {
		if toks[j].kind != 'p' {
			continue
		}
		switch toks[j].text {
		case "(":
			d++
		case ")":
			d--
			if d == 0 {
				return j
			}
		}
	}
	return len(toks) - 1
}

// funcHeader reads "name(type a, type *b)" before the body's brace.
func funcHeader(toks []ctok, brace int) (string, []string) {
	j := brace - 1
	if j < 0 || toks[j].text != ")" {
		return "", nil
	}
	d := 0
	open := -1
	for k := j; k >= 0; k-- {
		switch toks[k].text {
		case ")":
			d++
		case "(":
			d--
		}
		if d == 0 {
			open = k
			break
		}
	}
	if open <= 0 || toks[open-1].kind != 'i' {
		return "", nil
	}
	var params []string
	last := ""
	for k := open + 1; k < j; k++ {
		switch {
		case toks[k].kind == 'i':
			last = toks[k].text
		case toks[k].text == ",":
			params = append(params, last)
			last = ""
		}
	}
	if last != "" && last != "void" {
		params = append(params, last)
	}
	return toks[open-1].text, params
}

// splitArgs splits the tokens between a call's parentheses at top-level commas.
func splitArgs(toks []ctok) [][]ctok {
	var out [][]ctok
	var cur []ctok
	d := 0
	for _, t := range toks {
		if t.kind == 'p' {
			switch t.text {
			case "(", "[", "{":
				d++
			case ")", "]", "}":
				d--
			case ",":
				if d == 0 {
					out = append(out, cur)
					cur = nil
					continue
				}
			}
		}
		cur = append(cur, t)
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

// argVar returns X for the argument "&X" or "X".
func argVar(a []ctok) string {
	if len(a) == 2 && a[0].text == "&" && a[1].kind == 'i' {
		return a[1].text
	}
	if len(a) == 1 && a[0].kind == 'i' {
		return a[0].text
	}
	return ""
}

var valueFuncs = map[string]string{
	"atoi": "int", "atol": "int", "atoll": "int", "strtol": "int", "strtoul": "int", "strtoll": "int",
	"strtoull": "int", "ogs_uint64_from_string": "int", "atof": "float", "strtod": "float",
}

func walkBody(f *o5Func, toks []ctok) {
	iterOver := map[string]string{}
	positioned := map[string]bool{} // parameter iterators: recurse yields their own path
	keyIter := map[string]string{}  // key variable -> iterator
	valIter := map[string]string{}  // value variable -> iterator
	isParam := map[string]bool{}
	for _, p := range f.Params {
		isParam[p] = true
	}
	var frames []o5frame
	depth := 0
	seen := map[string]int{}

	addPath := func(p string, line int, hint string) {
		if i, ok := seen[p]; ok {
			if hint != "" {
				f.Paths[i].Hints[hint] = true
			}
			return
		}
		h := map[string]bool{}
		if hint != "" {
			h[hint] = true
		}
		seen[p] = len(f.Paths)
		f.Paths = append(f.Paths, o5Path{Path: p, File: f.File, Line: line, Hints: h})
	}
	isIter := func(v string) bool {
		if _, ok := iterOver[v]; ok {
			return true
		}
		return positioned[v]
	}
	// mapping reports whether an iterator walks a mapping (a key variable
	// reads it).
	mapping := func(it string) bool {
		for _, i := range keyIter {
			if i == it {
				return true
			}
		}
		return false
	}
	// pathFor is the path of the node an iterator stands on: its current
	// key's path inside an if comparing that key, the item of a sequence,
	// or any key ("*") of a mapping outside such an if.
	pathFor := func(it string) string {
		for k := len(frames) - 1; k >= 0; k-- {
			if frames[k].iter == it && len(frames[k].paths) > 0 {
				return frames[k].paths[0]
			}
		}
		base, ok := iterOver[it]
		if !ok {
			if isParam[it] {
				return "$" + it
			}
			return "?"
		}
		if positioned[it] {
			return base
		}
		if mapping(it) {
			return base + ".*"
		}
		return base + "[]"
	}
	join := func(base, key string) string {
		if base == "" {
			return key
		}
		return base + "." + key
	}

	for i := 0; i < len(toks); i++ {
		t := toks[i]
		// Close braceless if-frames at the end of their statement.
		if t.kind == 'p' && t.text == ";" {
			for len(frames) > 0 && frames[len(frames)-1].stmt && frames[len(frames)-1].depth == depth {
				frames = frames[:len(frames)-1]
			}
		}
		if t.kind == 'p' && t.text == "{" {
			depth++
			continue
		}
		if t.kind == 'p' && t.text == "}" {
			for len(frames) > 0 && frames[len(frames)-1].depth >= depth {
				frames = frames[:len(frames)-1]
			}
			depth--
			continue
		}
		if t.kind != 'i' {
			continue
		}
		next := func(k int) string {
			if i+k < len(toks) {
				return toks[i+k].text
			}
			return ""
		}
		switch t.text {
		case "if":
			if next(1) != "(" {
				continue
			}
			end := matchParen(toks, i+1)
			cond := toks[i+2 : end]
			var fr o5frame
			for k := 0; k+5 < len(cond); k++ {
				if cond[k].text != "strcmp" || cond[k+1].text != "(" || cond[k+3].text != "," {
					continue
				}
				a, b := cond[k+2], cond[k+4]
				if a.kind != 'i' {
					continue
				}
				name := ""
				switch {
				case b.kind == 's':
					name = b.text
				case b.kind == 'i' && isParam[b.text]:
					name = "{" + b.text + "}"
				default:
					continue
				}
				it, ok := keyIter[a.text]
				var p string
				switch {
				case ok:
					p = join(iterOver[it], name)
				case isParam[a.text]:
					// A key passed in by the caller.
					it = "%" + a.text
					p = join("%"+a.text, name)
				default:
					continue
				}
				if fr.iter != "" && fr.iter != it {
					continue
				}
				fr.iter = it
				fr.paths = append(fr.paths, p)
				addPath(p, cond[k+4].line, "")
			}
			// Value comparisons: strcmp(v, "lit") with v read from an
			// iterator lists an allowed value of the key it stands on.
			for k := 0; k+5 < len(cond); k++ {
				fn := cond[k].text
				if fn != "strcmp" && fn != "strcasecmp" || cond[k+1].text != "(" || cond[k+3].text != "," {
					continue
				}
				a, b := cond[k+2], cond[k+4]
				it, ok := valIter[a.text]
				if a.kind != 'i' || b.kind != 's' || !ok {
					continue
				}
				p := pathFor(it)
				addPath(p, b.line, "")
				e := &f.Paths[seen[p]]
				if !slices.Contains(e.Enum, b.text) {
					e.Enum = append(e.Enum, b.text)
				}
			}
			if fr.iter == "" {
				// No key comparison: walk the condition too, for the
				// parsers it calls (if (!parse_domain(&item, d))).
				i++
				continue
			}
			for _, a := range fr.paths[1:] {
				if f.Paths[seen[a]].AliasOf == "" && a != fr.paths[0] {
					f.Paths[seen[a]].AliasOf = fr.paths[0]
				}
			}
			fr.depth = depth + 1
			if end+1 < len(toks) && toks[end+1].text != "{" {
				fr.depth = depth
				fr.stmt = true
			}
			frames = append(frames, fr)
			i = end
		case "ogs_yaml_iter_init":
			if next(1) == "(" {
				end := matchParen(toks, i+1)
				args := splitArgs(toks[i+2 : end])
				if len(args) > 0 {
					if v := argVar(args[0]); v != "" {
						iterOver[v] = ""
						delete(positioned, v)
					}
				}
				i = end
			}
		case "ogs_yaml_iter_key", "ogs_yaml_iter_next":
			// k = ogs_yaml_iter_key(&it); a parameter read this way walks
			// the caller's collection ("@it").
			if next(1) != "(" {
				continue
			}
			end := matchParen(toks, i+1)
			if v := argVar(toks[i+2 : end]); v != "" {
				if isParam[v] && !isIter(v) {
					iterOver[v] = "@" + v
				}
				if t.text == "ogs_yaml_iter_key" && i >= 2 && toks[i-1].text == "=" && toks[i-2].kind == 'i' {
					keyIter[toks[i-2].text] = v
				}
			}
			i = end
		case "ogs_yaml_iter_recurse":
			if next(1) != "(" {
				continue
			}
			end := matchParen(toks, i+1)
			args := splitArgs(toks[i+2 : end])
			if len(args) == 2 {
				par, child := argVar(args[0]), argVar(args[1])
				if par != "" && child != "" {
					if isParam[par] && !isIter(par) {
						iterOver[par] = "$" + par
						positioned[par] = true
					}
					iterOver[child] = pathFor(par)
					delete(positioned, child)
					addPath(iterOver[child], toks[i].line, "")
				}
			}
			i = end
		case "OGS_YAML_ARRAY_NEXT", "OGS_YAML_ARRAY_RECURSE":
			// Macros: the next item of a sequence, or the mapping itself.
			if next(1) != "(" {
				continue
			}
			end := matchParen(toks, i+1)
			args := splitArgs(toks[i+2 : end])
			if len(args) == 2 {
				arr, it := argVar(args[0]), argVar(args[1])
				if arr != "" && it != "" && isIter(arr) {
					iterOver[it] = iterOver[arr] + "[]"
					delete(positioned, it)
					addPath(iterOver[it], toks[i].line, "")
				}
			}
			i = end
		case "memcpy":
			if next(1) != "(" {
				continue
			}
			end := matchParen(toks, i+1)
			args := splitArgs(toks[i+2 : end])
			if len(args) >= 2 {
				dst, src := argVar(args[0]), argVar(args[1])
				if dst != "" && src != "" && isIter(src) {
					// A single mapping where a list is expected: the same
					// keys as one list item.
					iterOver[dst] = iterOver[src] + "[]"
					delete(positioned, dst)
				}
			}
			i = end
		case "ogs_yaml_iter_value", "ogs_yaml_iter_bool", "ogs_yaml_iter_has_value":
			if next(1) != "(" {
				continue
			}
			end := matchParen(toks, i+1)
			v := argVar(toks[i+2 : end])
			if v == "" || !isIter(v) && !isParam[v] {
				i = end
				continue
			}
			hint := "string"
			if t.text == "ogs_yaml_iter_bool" {
				hint = "bool"
			} else if t.text == "ogs_yaml_iter_has_value" {
				hint = ""
			} else if i >= 2 && toks[i-1].text == "(" {
				if h, ok := valueFuncs[toks[i-2].text]; ok {
					hint = h
				}
			}
			if isParam[v] && !isIter(v) {
				iterOver[v] = "$" + v
				positioned[v] = true
			}
			if i >= 2 && toks[i-1].text == "=" && toks[i-2].kind == 'i' {
				valIter[toks[i-2].text] = v
			}
			if p := pathFor(v); !strings.HasSuffix(p, ".*") {
				addPath(p, toks[i].line, hint)
			}
			i = end
		default:
			// A call to another function: keep it when it passes an
			// iterator, a key or a string (the caller filters callees).
			if next(1) != "(" || strings.HasPrefix(t.text, "ogs_yaml_") {
				continue
			}
			if i > 0 && (toks[i-1].text == "." || toks[i-1].text == "->") {
				continue
			}
			end := matchParen(toks, i+1)
			args := splitArgs(toks[i+2 : end])
			call := o5Call{Callee: t.text}
			useful := false
			for _, a := range args {
				v := argVar(a)
				switch {
				case len(a) == 1 && a[0].kind == 's':
					call.Args = append(call.Args, "lit:"+a[0].text)
				case v == "NULL":
					call.Args = append(call.Args, "null")
				case v != "" && isIter(v):
					call.Args = append(call.Args, "iter:"+pathFor(v)+"|"+iterOver[v])
					useful = true
				case v != "" && keyIter[v] != "":
					call.Args = append(call.Args, "key:"+iterOver[keyIter[v]])
					useful = true
				case v != "" && isParam[v]:
					call.Args = append(call.Args, "param:"+v)
					useful = true
				default:
					call.Args = append(call.Args, "?")
				}
				if strings.HasPrefix(call.Args[len(call.Args)-1], "lit:") {
					useful = true
				}
			}
			if useful {
				f.Calls = append(f.Calls, call)
			}
			// Keep walking inside the arguments (nested value reads).
		}
	}
}

// o5Expand resolves the parser functions reachable from the roots into
// absolute key paths. funcs maps a function name to its definitions
// (static functions of the same name in different files are told apart
// by preferring the caller's file).
func o5Expand(funcs map[string][]*o5Func, root *o5Func, out map[string]*o5Path) {
	type job struct {
		f     *o5Func
		bind  map[string]string
		d     int
		chain map[string]int // functions on the call chain
	}
	done := map[string]bool{}
	var run func(j job)
	run = func(j job) {
		if j.d > 8 || j.chain[j.f.Name] > 1 {
			return
		}
		sig := j.f.File + ":" + j.f.Name + fmt.Sprint(sortedBind(j.bind))
		if done[sig] {
			return
		}
		done[sig] = true
		for _, p := range j.f.Paths {
			ap, ok := substitute(p.Path, j.bind)
			if !ok {
				continue
			}
			if cur, ok := out[ap]; ok {
				for h := range p.Hints {
					cur.Hints[h] = true
				}
				for _, v := range p.Enum {
					if !slices.Contains(cur.Enum, v) {
						cur.Enum = append(cur.Enum, v)
					}
				}
				continue
			}
			h := map[string]bool{}
			for k := range p.Hints {
				h[k] = true
			}
			alias := ""
			if p.AliasOf != "" {
				alias, _ = substitute(p.AliasOf, j.bind)
			}
			out[ap] = &o5Path{Path: ap, File: p.File, Line: p.Line, Hints: h, Enum: slices.Clone(p.Enum), AliasOf: alias}
		}
		for _, c := range j.f.Calls {
			defs := funcs[c.Callee]
			if len(defs) == 0 {
				continue
			}
			callee := defs[0]
			for _, d := range defs {
				if d.File == j.f.File {
					callee = d
				}
			}
			bind := map[string]string{}
			ok := true
			for k, a := range c.Args {
				if k >= len(callee.Params) {
					break
				}
				p := callee.Params[k]
				kind, val, _ := strings.Cut(a, ":")
				switch kind {
				case "iter":
					at, over, _ := strings.Cut(val, "|")
					v, good := substitute(at, j.bind)
					w, good2 := substitute(over, j.bind)
					if !good || !good2 {
						ok = false
					}
					bind["$"+p] = v
					bind["@"+p] = w
				case "key":
					v, good := substitute(val, j.bind)
					if !good {
						ok = false
					}
					bind["%"+p] = v
				case "lit":
					bind["{"+p+"}"] = val
				case "param":
					// Pass the caller's own binding through.
					for _, pre := range []string{"$", "@", "%", "{"} {
						key := pre + val
						if pre == "{" {
							key += "}"
						}
						if v, has := j.bind[key]; has {
							nk := pre + p
							if pre == "{" {
								nk += "}"
							}
							bind[nk] = v
						}
					}
				}
			}
			if ok {
				chain := map[string]int{}
				for k, v := range j.chain {
					chain[k] = v
				}
				chain[j.f.Name]++
				run(job{callee, bind, j.d + 1, chain})
			}
		}
	}
	run(job{root, map[string]string{}, 0, map[string]int{}})
}

func sortedBind(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

var placeholderRe = regexp.MustCompile(`[$@%][A-Za-z_][A-Za-z0-9_]*|\{[A-Za-z_][A-Za-z0-9_]*\}`)

// substitute fills the placeholders of a path; false when one is unbound
// (the path belongs to another caller) or the result is not absolute.
func substitute(p string, bind map[string]string) (string, bool) {
	ok := true
	out := placeholderRe.ReplaceAllStringFunc(p, func(m string) string {
		v, has := bind[m]
		if !has {
			ok = false
		}
		return v
	})
	if !ok || strings.Contains(out, "?") {
		return "", false
	}
	return strings.TrimPrefix(out, "."), true
}
