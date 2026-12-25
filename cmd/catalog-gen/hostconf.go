package main

// Catalogs of the host components' config files: freeDiameter (the
// Diameter stack of the MME, HSS, PCRF and SMF) and chrony.

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/Easy5GCore/EasyOpen5GS/internal/catalog"
)

// --- freeDiameter ---

var (
	fdDirectiveRe = regexp.MustCompile(`^#?\s*([A-Za-z_][A-Za-z_0-9]*)\s*(=\s*(.*?))?\s*;\s*(#.*)?$`)
	fdDefaultRe   = regexp.MustCompile(`^Default\s*:\s*(.*)$`)
	fdKeywordRe   = regexp.MustCompile(`\(\?i:"([A-Za-z_]+)"\)`)
)

// fdMulti lists the directives freeDiameter takes more than once.
var fdMulti = []string{"ListenOn", "TLS_CA", "LoadExtension", "ConnectPeer"}

// fdExtra documents what the sample only shows in prose.
var fdExtra = map[string]string{
	"ConnectPeer": "Parameters inside the braces: No_TCP, No_SCTP, No_IP, No_IPv6, Prefer_TCP, TLS_old_method, No_TLS " +
		"(no TLS on this connection: use it on a trusted network), Port = n (the peer's port; default 3868, or 5868 with TLS), " +
		"TcTimer = n and TwTimer = n (seconds, per-peer overrides), ConnectTo = \"address\" (an IP address to connect to; " +
		"several are allowed; without it the identity is resolved in DNS), TLS_Prio = \"...\" and Realm = \"realm\" " +
		"(reject the peer if its CER advertises another realm).",
	"LoadExtension": "Open5GS loads the dictionaries it needs (dict_nasreq, dict_nas_mipv6, dict_s6a, dict_dcca, " +
		"dict_dcca_3gpp, dict_rfc5777, dict_mip6i, dict_sip...) from its freeDiameter extension directory (*.fdx files); the " +
		"files EasyOpen5GS ships list them with their full paths.",
}

func buildFreeDiameter(f *fetcher) (*catalog.DataFile, error) {
	conf, err := f.get(freeDiameterConf)
	if err != nil {
		return nil, err
	}
	lex, err := f.get(freeDiameterLex)
	if err != nil {
		return nil, err
	}
	entries := freeDiameterEntries(string(conf))
	// Every top-level keyword of the lexer must be documented.
	have := map[string]bool{}
	for _, e := range entries {
		have[strings.ToLower(e.Name)] = true
	}
	peerOnly := map[string]bool{"connectto": true, "no_tls": true, "never": true, "always": true}
	for _, m := range fdKeywordRe.FindAllStringSubmatch(string(lex), -1) {
		k := strings.ToLower(m[1])
		if !have[k] && !peerOnly[k] {
			return nil, fmt.Errorf("keyword %s of the lexer is not in the sample", m[1])
		}
	}
	return &catalog.DataFile{Project: "freeDiameter", Version: strings.TrimPrefix(freeDiameterTag, "r"),
		Sources: []string{freeDiameterConf, freeDiameterLex + " (keywords)"}, Entries: entries}, nil
}

// freeDiameterEntries reads the sample: "## Title" lines under a "####"
// banner give the groups; each comment block (lines up to a blank line)
// with a "#Directive = value;" (or "#Flag;") line documents that directive:
// the prose before it, its "Default:" line, and what follows it in the block
// (formats, examples, parameter lists, kept as code). Prose blocks without a
// directive in a group that documents a single directive (Extensions,
// Peers) belong to it.
func freeDiameterEntries(sample string) []catalog.Entry {
	var out []catalog.Entry
	idx := map[string]int{}
	group := ""
	groupEntries := map[string][]int{}
	var orphans []fdBlock // prose blocks of the current group
	lines := strings.Split(sample, "\n")
	flushGroup := func() {
		if es := groupEntries[group]; len(es) == 1 {
			e := &out[es[0]]
			for _, b := range orphans {
				if d := b.text(nil); d != "" {
					e.Description += "\n\n" + d
				}
			}
		}
		orphans = nil
	}
	for i := 0; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		switch {
		case t == "":
			continue
		case strings.HasPrefix(t, "####"):
			// A banner: the next line titles the group.
			if i+1 < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i+1]), "##") {
				flushGroup()
				i++
				group = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(lines[i]), "#"))
			}
			continue
		}
		// A block: the lines up to the next blank line or banner.
		var blk fdBlock
		for ; i < len(lines); i++ {
			bt := strings.TrimSpace(lines[i])
			if bt == "" || strings.HasPrefix(bt, "####") {
				i--
				break
			}
			blk = append(blk, strings.TrimRight(lines[i], " \t"))
		}
		// The directive it documents: the first line that is one, at the
		// start of the line ("#Port = 3868;", or set: "TLS_Cred = ...;").
		at := -1
		name := ""
		for k, l := range blk {
			if m := fdDirectiveRe.FindStringSubmatch(l); m != nil && fdStartsDirective(l) {
				if _, done := idx[strings.ToLower(m[1])]; !done {
					at, name = k, m[1]
					break
				}
			}
		}
		if at < 0 {
			// Another example of a documented directive, or prose.
			for _, l := range blk {
				if m := fdDirectiveRe.FindStringSubmatch(l); m != nil && fdStartsDirective(l) {
					if j, ok := idx[strings.ToLower(m[1])]; ok && out[j].Example == "" {
						out[j].Example = strings.TrimPrefix(strings.TrimSpace(l), "#")
					}
				}
			}
			if group != "" && !strings.HasPrefix(group, "Load") {
				orphans = append(orphans, blk)
			}
			continue
		}
		m := fdDirectiveRe.FindStringSubmatch(blk[at])
		e := catalog.Entry{Key: "fd:" + name, Kind: "fd", Name: name, Group: group, Impact: catalog.ImpactRestart,
			Source: "freeDiameter " + freeDiameterTag + " doc/freediameter.conf.sample", URL: strings.Replace(freeDiameterConf, "raw.githubusercontent.com", "github.com", 1)}
		e.URL = strings.Replace(e.URL, "/"+freeDiameterTag+"/", "/blob/"+freeDiameterTag+"/", 1)
		for _, l := range blk {
			c := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "#"))
			if d := fdDefaultRe.FindStringSubmatch(c); d != nil {
				e.DefaultText = strings.TrimSpace(d[1])
			}
		}
		if strings.EqualFold(strings.Trim(e.DefaultText, ". "), "no default") {
			e.DefaultText = ""
		}
		e.Description = blk.text(map[int]bool{at: fdShowDirective(blk, at)})
		if x := fdExtra[name]; x != "" {
			e.Description += "\n\n" + x
		}
		val := strings.TrimSpace(m[3])
		switch {
		case m[2] == "":
			e.Type = catalog.TypeFlag
		case regexp.MustCompile(`^-?\d+$`).MatchString(val):
			e.Type = catalog.TypeInt
		default:
			e.Type = catalog.TypeString
		}
		if dt := e.DefaultText; dt != "" {
			if n := regexp.MustCompile(`^(-?\d+)\b`).FindStringSubmatch(dt); n != nil && e.Type == catalog.TypeInt {
				e.Default = n[1]
			}
			if q := regexp.MustCompile(`^"([^"]*)"$`).FindStringSubmatch(dt); q != nil {
				e.Default = q[1]
			}
		}
		if strings.Contains(strings.ToLower(e.Description), "seconds") && e.Type == catalog.TypeInt {
			e.Unit = "seconds"
		}
		if name == "RouteRecordInAnswers" {
			e.Type, e.Values, e.Default = catalog.TypeEnum, []string{"Always", "Never"}, "Always"
		}
		if slices.Contains(fdMulti, name) {
			e.Multi = true
		}
		e.Example = strings.TrimPrefix(strings.TrimSpace(blk[at]), "#")
		idx[strings.ToLower(name)] = len(out)
		groupEntries[group] = append(groupEntries[group], len(out))
		out = append(out, e)
	}
	flushGroup()
	// The include keyword is documented in the file's header.
	out = append(out, catalog.Entry{Key: "fd:include", Kind: "fd", Name: "include", Group: "General settings", Type: catalog.TypeString,
		Multi: true, Impact: catalog.ImpactRestart, Example: `include "/etc/freeDiameter.d/*.conf"`,
		Description: "Imports additional files, exactly as if their content were pasted where the include keyword is. The pattern may use wildcards.",
		Source:      "freeDiameter " + freeDiameterTag + " doc/freediameter.conf.sample"})
	return out
}

// fdBlock is a comment block of the sample, lines as written.
type fdBlock []string

// fdStartsDirective: "#Name ..." or "Name ..." (not "#  Name", a parameter
// inside prose, nor "## Name", an example inside prose).
func fdStartsDirective(l string) bool {
	t := strings.TrimSpace(l)
	t = strings.TrimPrefix(t, "#")
	return t != "" && (t[0] >= 'A' && t[0] <= 'Z' || t[0] >= 'a' && t[0] <= 'z')
}

// fdShowDirective: the directive line is part of the explanation when a
// "Format:" line introduces it.
func fdShowDirective(b fdBlock, at int) bool {
	for k := at - 1; k >= 0; k-- {
		c := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(b[k]), "#"))
		if c == "" {
			continue
		}
		return strings.HasSuffix(c, ":")
	}
	return false
}

var (
	fdCodeRe      = regexp.MustCompile(`^([A-Za-z_][A-Za-z_0-9]*;\s*)+$`)
	fdStopWords   = map[string]bool{"a": true, "an": true, "the": true, "of": true, "for": true, "to": true, "and": true, "or": true, "with": true, "by": true, "in": true, "from": true, "as": true, "some": true, "on": true, "at": true}
	fdSentenceRe  = regexp.MustCompile(`^[A-Z][a-z]`)
	fdTerminalRe  = regexp.MustCompile(`[.:!?,;]$`)
	fdLastWordRe  = regexp.MustCompile(`([A-Za-z]+)\W*$`)
	fdItemStartRe = regexp.MustCompile(`^(\S+\s+-\s|\S+\s+:\s|[a-z]+_\*\s|\d+\s+-\s|http)`)
)

// text renders a block: prose joined into paragraphs (a "#" line or a
// line indented by two spaces starts a new one; the lines after a line
// ending in ":" stay one per line), directive-like lines as code (four
// spaces). The lines in show are the documented directive's: left out,
// or shown as code when true (after "Format:").
func (b fdBlock) text(show map[int]bool) string {
	var paras []string
	var cur []string
	var code []string
	list := false
	flush := func() {
		if len(cur) > 0 {
			p := cur[0]
			for _, l := range cur[1:] {
				if list {
					p += "\n" + l
				} else {
					p += " " + l
				}
			}
			if !fdTerminalRe.MatchString(p) && !list {
				p += "."
			}
			paras = append(paras, p)
			cur = nil
		}
		if len(code) > 0 {
			paras = append(paras, strings.Join(code, "\n"))
			code = nil
		}
	}
	for k, l := range b {
		raw := strings.TrimSpace(l)
		commented := strings.HasPrefix(raw, "#")
		c := strings.TrimLeft(raw, "#")
		indent := len(c) - len(strings.TrimLeft(c, " "))
		c = strings.TrimSpace(c)
		if v, ok := show[k]; ok {
			if v {
				flush()
				code = append(code, "    "+c)
			}
			continue
		}
		if c == "" {
			flush()
			list = false
			continue
		}
		if fdDefaultRe.MatchString(c) {
			continue
		}
		isCode := fdDirectiveRe.MatchString(c) && (fdStartsDirective(raw) || indent >= 2 || strings.HasPrefix(raw, "##")) || fdCodeRe.MatchString(c) || !commented
		if isCode {
			if len(cur) > 0 {
				flush()
			}
			code = append(code, "    "+c)
			continue
		}
		if len(code) > 0 {
			flush()
		}
		switch {
		case len(cur) == 0:
			cur = append(cur, c)
		case list:
			cur = append(cur, c)
		case indent >= 2 && !fdItemStartRe.MatchString(c):
			flush()
			cur = append(cur, c)
		default:
			prev := cur[len(cur)-1]
			if !fdTerminalRe.MatchString(prev) && fdSentenceRe.MatchString(c) {
				if w := fdLastWordRe.FindStringSubmatch(prev); w != nil && !fdStopWords[strings.ToLower(w[1])] {
					cur[len(cur)-1] = prev + "."
				}
			}
			cur = append(cur, c)
		}
		if strings.HasSuffix(c, ":") && !list {
			// What follows is a list (or a format: code), one per line.
			flush()
			list = true
		}
	}
	flush()
	return strings.Join(paras, "\n\n")
}

// --- chrony ---

var (
	chronyHeadRe   = regexp.MustCompile(`^\[\[([a-z_0-9]+)\]\]\s*(\*.*)?$`)
	chronyNameRe   = regexp.MustCompile(`^\*([a-z_]+)\*(.*?)::\s*$`)
	chronyOptionRe = regexp.MustCompile(`^\*([a-z_0-9-]+)\*(.*?):::\s*$`)
	chronyDefRe    = regexp.MustCompile(`(?:^|\. )The default(?: value)? is ([^.;,]*)`)
	asciiLinkRe    = regexp.MustCompile(`<<[^,>]*,([^>]*)>>`)
	asciiBoldRe    = regexp.MustCompile(`\*{1,2}([^*\n]+?)\*{1,2}`)
	asciiItalicRe  = regexp.MustCompile(`(^|[^A-Za-z0-9])_{1,2}([^_\n]+?)_{1,2}($|[^A-Za-z0-9])`)
)

// chronyMulti lists the directives chrony takes more than once.
var chronyMulti = []string{"server", "pool", "peer", "refclock", "allow", "deny", "cmdallow", "cmddeny", "include", "confdir",
	"sourcedir", "hwtimestamp", "bindaddress", "bindcmdaddress", "ntstrustedcerts", "ntsserverkey", "ntsservercert", "initstepslew"}

func buildChrony(f *fetcher) (*catalog.DataFile, error) {
	doc, err := f.get(chronyDoc)
	if err != nil {
		return nil, err
	}
	entries := chronyEntries(string(doc))
	if len(entries) < 80 {
		return nil, fmt.Errorf("only %d directives found", len(entries))
	}
	return &catalog.DataFile{Project: "chrony", Version: chronyVersion, Sources: []string{chronyDoc}, Entries: entries}, nil
}

func asciiText(s string) string {
	s = asciiLinkRe.ReplaceAllString(s, "$1")
	s = strings.ReplaceAll(s, "<<", "")
	s = strings.ReplaceAll(s, ">>", "")
	s = asciiBoldRe.ReplaceAllString(s, "$1")
	for i := 0; i < 2; i++ {
		s = asciiItalicRe.ReplaceAllString(s, "$1$2$3")
	}
	return s
}

func chronyEntries(doc string) []catalog.Entry {
	var out []catalog.Entry
	seen := map[string]bool{}
	lines := strings.Split(doc, "\n")
	group := ""
	inDirectives := false
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if strings.HasPrefix(l, "== ") {
			inDirectives = strings.TrimSpace(l) == "== DIRECTIVES"
			continue
		}
		if !inDirectives {
			continue
		}
		if strings.HasPrefix(l, "=== ") {
			group = strings.TrimSpace(strings.TrimPrefix(l, "=== "))
			continue
		}
		h := chronyHeadRe.FindStringSubmatch(l)
		if h == nil {
			continue
		}
		// The synopsis is on the anchor's line or on the next lines.
		var syn []string
		rest := strings.TrimSpace(h[2])
		j := i + 1
		if rest == "" {
			for j < len(lines) && chronyNameRe.MatchString(lines[j]) {
				syn = append(syn, lines[j])
				j++
			}
		} else {
			syn = append(syn, rest)
		}
		if len(syn) == 0 {
			continue
		}
		nm := chronyNameRe.FindStringSubmatch(syn[0])
		if nm == nil {
			continue
		}
		name := nm[1]
		// The body runs to the next anchor or heading.
		var body []string
		k := j
		for ; k < len(lines); k++ {
			if chronyHeadRe.MatchString(lines[k]) || strings.HasPrefix(lines[k], "==") {
				break
			}
			body = append(body, lines[k])
		}
		i = k - 1
		if seen[name] {
			// ntsaeads and ntsdumpdir are documented twice (client and
			// server); the second text adds the server side.
			for n := range out {
				if out[n].Name == name {
					out[n].Description += "\n\nServer side: " + chronyBody(body, nil)
				}
			}
			continue
		}
		seen[name] = true
		var synopsis []string
		for _, s := range syn {
			synopsis = append(synopsis, collapse(asciiText(strings.TrimSuffix(strings.TrimSpace(s), "::"))))
		}
		var examples []string
		desc := chronyBody(body, &examples)
		e := catalog.Entry{Key: "chrony:" + name, Kind: "chrony", Name: name, Group: group, Impact: catalog.ImpactRestart,
			Source: "chrony " + chronyVersion + " chrony.conf(5)", URL: "https://chrony-project.org/doc/" + chronyVersion + "/chrony.conf.html#" + h[1]}
		e.Description = desc + "\n\nSyntax: " + strings.Join(synopsis, " | ")
		if strings.TrimSpace(nm[2]) == "" && len(syn) == 1 {
			e.Type = catalog.TypeFlag
		} else {
			e.Type = catalog.TypeString
		}
		// The directive's own default: in the text before its options.
		main := desc
		if i := strings.Index(main, "\n\n• "); i >= 0 {
			main = main[:i]
		}
		if d := chronyDefRe.FindStringSubmatch(main); d != nil && e.Type != catalog.TypeFlag {
			e.DefaultText = strings.TrimSpace(strings.SplitN(d[1], " and ", 2)[0])
			if len(e.DefaultText) > 60 {
				e.DefaultText = ""
			}
		}
		if len(examples) > 0 {
			e.Example = examples[0]
		}
		e.Options = chronyOptions(body)
		if slices.Contains(chronyMulti, name) {
			e.Multi = true
		}
		out = append(out, e)
	}
	return out
}

// chronyItemRe is an item of a definition list in a directive's body: an
// option ("*minpoll* _poll_:::"), a mode or driver ("*PPS*:::"), or a
// driver's own option ("*perm*=_mode_::::").
var chronyItemRe = regexp.MustCompile(`^\*([A-Za-z_0-9-]+)\*(.*?)(:{3,4})\s*$`)

// chronyOptions reads the options a directive's body documents, each with
// its text; four-colon items are options of the item before (a refclock
// driver's parameters). "{blank}:::" continues the text of the item the
// nested list belongs to, "{blank}::" the directive's own text.
func chronyOptions(body []string) []catalog.Option {
	var out []catalog.Option
	var cur *catalog.Option
	var text []string
	flush := func() {
		if cur != nil && len(text) > 0 {
			d := chronyBody(text, nil)
			switch {
			case d == "":
				// Blank lines after a "{blank}:::" keep the item's text.
				d = cur.Description
			case cur.Description != "":
				d = cur.Description + "\n\n" + d
			}
			cur.Description = d
			if m := chronyDefRe.FindStringSubmatch(d); m != nil && cur.DefaultText == "" {
				if v := strings.TrimSpace(m[1]); len(v) <= 60 {
					cur.DefaultText = v
				}
			}
		}
		text = nil
	}
	for _, raw := range body {
		l := strings.TrimSpace(raw)
		if m := chronyItemRe.FindStringSubmatch(l); m != nil {
			flush()
			o := catalog.Option{Name: m[1], Arg: strings.TrimPrefix(collapse(asciiText(m[2])), " ")}
			if len(m[3]) == 3 {
				out = append(out, o)
				cur = &out[len(out)-1]
			} else if len(out) > 0 {
				p := &out[len(out)-1]
				p.Sub = append(p.Sub, o)
				cur = &p.Sub[len(p.Sub)-1]
			}
			continue
		}
		if strings.HasPrefix(l, "{blank}") {
			flush()
			if strings.HasSuffix(l, ":::") && len(out) > 0 {
				cur = &out[len(out)-1]
			} else {
				cur = nil
			}
			continue
		}
		if cur != nil {
			text = append(text, raw)
		}
	}
	flush()
	shareText(out)
	return out
}

// shareText gives items listed together without text of their own
// ("*ipv4*:::" right before "*ipv6*::: These options force...") the text
// of the next item of the group.
func shareText(os []catalog.Option) {
	for i := len(os) - 2; i >= 0; i-- {
		if os[i].Description == "" && len(os[i].Sub) == 0 {
			os[i].Description, os[i].DefaultText = os[i+1].Description, os[i+1].DefaultText
		}
	}
	for i := range os {
		shareText(os[i].Sub)
	}
}

// chronyBody turns an asciidoc directive body into plain paragraphs; option
// sub-lists ("*minpoll* _poll_:::") become "minpoll poll: text" paragraphs
// and code blocks ("----") are kept as examples.
func chronyBody(body []string, examples *[]string) string {
	var paras []string
	var cur []string
	flush := func() {
		if len(cur) > 0 {
			paras = append(paras, collapse(asciiText(strings.Join(cur, " "))))
			cur = nil
		}
	}
	for i := 0; i < len(body); i++ {
		l := strings.TrimSpace(body[i])
		switch {
		case l == "----":
			flush()
			var code []string
			for i++; i < len(body) && strings.TrimSpace(body[i]) != "----"; i++ {
				code = append(code, strings.TrimRight(body[i], " "))
			}
			if examples != nil && len(code) > 0 {
				*examples = append(*examples, strings.Join(code, "\n"))
			}
			paras = append(paras, "Example:\n"+strings.Join(code, "\n"))
		case l == "+" || l == "" || strings.HasPrefix(l, "{blank}"):
			flush()
		case chronyOptionRe.MatchString(l):
			flush()
			m := chronyOptionRe.FindStringSubmatch(l)
			cur = append(cur, "• "+m[1]+collapse(asciiText(m[2]))+":")
		default:
			cur = append(cur, l)
		}
	}
	flush()
	return strings.Join(paras, "\n\n")
}
