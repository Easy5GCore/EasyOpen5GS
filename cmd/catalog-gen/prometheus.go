package main

// Catalogs of the monitoring stack's files: Prometheus's prometheus.yml
// and command-line options (/etc/default/prometheus), and the options of
// the node and BIND exporters (/etc/default/prometheus-node-exporter,
// /etc/default/prometheus-bind-exporter). Versions are those Ubuntu 26.04
// ships (packaging/observability/install-observability.sh installs them
// from the distribution); Debian's packaging patches that change defaults
// or remove features are applied on top of the upstream sources.

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/paulmataruso/easyopen5gs/internal/catalog"
)

const (
	prometheusVersion   = "2.53.5"
	prometheusDebian    = "2.53.5+ds1-3"
	nodeExporterVersion = "1.10.2"
	nodeExporterDebian  = "1.10.2-1"
	bindExporterVersion = "0.8.0"
	bindExporterDebian  = "0.8.0-1"
)

var (
	promBase      = "https://raw.githubusercontent.com/prometheus/prometheus/v" + prometheusVersion + "/docs/"
	promConfigDoc = promBase + "configuration/configuration.md"
	promFlagsDoc  = promBase + "command-line/prometheus.md"
	// prometheus.io keeps no pages for this release: the reference as
	// tagged.
	promDocsURL      = "https://github.com/prometheus/prometheus/blob/v" + prometheusVersion + "/docs/configuration/configuration.md"
	promDebianBase   = "https://salsa.debian.org/go-team/packages/prometheus/-/raw/debian/" + prometheusDebian + "/debian/patches/"
	promDebianSeries = promDebianBase + "series"
)

// --- prometheus.yml ---

// promNode is an item of the configuration grammar.
type promNode struct {
	key      string
	typ      string // placeholder: "<duration>", "<tls_config>"
	def      string
	doc      []string
	required bool
	// list: "key: [ - <x> ... ]"; scalarList: a list of plain values;
	// mapping: free keys ("[ <labelname>: <labelvalue> ... ]").
	list, scalarList, mapping bool
	ref                       string // the type a block or list item has
	children                  []*promNode
}

// promSection is a "### `<name>`" part of the reference.
type promSection struct {
	name    string
	intro   string
	grammar []*promNode
	after   string // text after the grammar (relabel actions)
}

var (
	promHeadRe    = regexp.MustCompile("^###\\s+`<([a-z0-9_]+)>`\\s*$")
	promItemRe    = regexp.MustCompile(`^\[\s*([A-Za-z_][A-Za-z0-9_]*):\s*(.*?)\s*\]$`)
	promReqRe     = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*):\s*(<[^>]+>.*)$`)
	promBlockRe   = regexp.MustCompile(`^\[?\s*([A-Za-z_][A-Za-z0-9_]*):\s*$`)
	promRefListRe = regexp.MustCompile(`^\[\s*-\s*<([a-z0-9_]+)>\s*(\.\.\.)?\s*\]$`)
	promScalarLRe = regexp.MustCompile(`^\[\s*-\s*'?<([a-z0-9_]+)>'?\s*(\.\.\.)?\s*\]$`)
	promRefRe     = regexp.MustCompile(`^\[\s*<([a-z0-9_]+)>\s*\]$`)
	promMapRe     = regexp.MustCompile(`^\[\s*<[a-z0-9_]+>:\s*.*\]\s*\]?$`)
	promLinkRe    = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)
	promEnumRe    = regexp.MustCompile(`(?i)(?:one of|options are|accepted values:?|supported values(?:\s*\([^)]*\))?:|valid values(?: are)?:?|supported compression:)\s+(.+?)(?:\.\s|\.$|$)`)
	promActionRe  = regexp.MustCompile("^\\*\\s+`([a-z]+)`:\\s*(.*)$")
)

// promScalars are the placeholders that are plain values.
var promScalars = map[string]string{
	"boolean": catalog.TypeBool, "int": catalog.TypeInt, "float": catalog.TypeFloat, "duration": catalog.TypeString,
	"string": catalog.TypeString, "secret": catalog.TypeString, "filename": catalog.TypeString, "path": catalog.TypeString,
	"host": catalog.TypeString, "labelname": catalog.TypeString, "labelvalue": catalog.TypeString, "size": catalog.TypeString,
	"regex": catalog.TypeString, "scheme": catalog.TypeEnum, "relabel_action": catalog.TypeEnum, "job_name": catalog.TypeString,
	"tmpl_string": catalog.TypeString, "filepath_glob": catalog.TypeString, "filename_pattern": catalog.TypeString,
}

func buildPrometheus(f *fetcher) (*catalog.DataFile, error) {
	doc, err := f.get(promConfigDoc)
	if err != nil {
		return nil, err
	}
	flags, err := f.get(promFlagsDoc)
	if err != nil {
		return nil, err
	}
	series, err := f.get(promDebianSeries)
	if err != nil {
		return nil, err
	}
	root, secs, err := promSections(string(doc))
	if err != nil {
		return nil, err
	}
	// Service discovery that Debian's build leaves out.
	disabled := map[string]bool{}
	var patches []string
	for _, p := range strings.Fields(string(series)) {
		if m := regexp.MustCompile(`Disable-([A-Za-z]+)-SD`).FindStringSubmatch(p); m != nil {
			n := strings.ToLower(m[1])
			if n == "xds" {
				n = "kuma"
			}
			disabled[n+"_sd_config"] = true
		}
		if strings.Contains(p, "Default-settings") || strings.Contains(p, "lockfile") {
			patches = append(patches, p)
		}
	}
	var out []catalog.Entry
	x := &promExpander{secs: secs, disabled: disabled, out: &out}
	x.expand("", root, 0)
	if len(out) < 150 {
		return nil, fmt.Errorf("only %d prometheus.yml settings found", len(out))
	}
	// /etc/default/prometheus: the command-line options.
	changes := map[string]flagChange{}
	var removed []string
	for _, p := range patches {
		b, err := f.get(promDebianBase + p)
		if err != nil {
			return nil, err
		}
		c, r := debianFlagChanges(string(b))
		for k, v := range c {
			changes[k] = v
		}
		removed = append(removed, r...)
	}
	fl := promFlagTable(string(flags))
	fl = applyFlagChanges(fl, changes, removed)
	out = append(out, argsEntry("Prometheus "+prometheusVersion+" (Ubuntu package "+prometheusDebian+")",
		"the Prometheus server", "/etc/default/prometheus", fl,
		"Prometheus "+prometheusVersion+" docs/command-line/prometheus.md, with Debian's default-settings patches",
		"https://github.com/prometheus/prometheus/blob/v"+prometheusVersion+"/docs/command-line/prometheus.md"))
	sources := []string{promConfigDoc, promFlagsDoc}
	for _, p := range patches {
		sources = append(sources, promDebianBase+p)
	}
	return &catalog.DataFile{Project: "Prometheus", Version: prometheusVersion, Sources: sources, Entries: out}, nil
}

// promSections splits the reference into its root grammar and the
// grammar of each "### `<type>`" section.
func promSections(doc string) ([]*promNode, map[string]*promSection, error) {
	lines := strings.Split(doc, "\n")
	secs := map[string]*promSection{}
	var root []*promNode
	type part struct {
		name  string
		lines []string
	}
	var parts []part
	cur := part{name: ""}
	for _, l := range lines {
		if m := promHeadRe.FindStringSubmatch(l); m != nil {
			parts = append(parts, cur)
			cur = part{name: m[1]}
			continue
		}
		cur.lines = append(cur.lines, l)
	}
	parts = append(parts, cur)
	for _, p := range parts {
		var blocks [][]string
		var prose, after []string
		var in []string
		inCode, isYAML := false, false
		for _, l := range p.lines {
			t := strings.TrimSpace(l)
			if strings.HasPrefix(t, "```") {
				if inCode {
					if isYAML {
						blocks = append(blocks, in)
						after = nil
					}
					inCode, in = false, nil
					continue
				}
				inCode, isYAML = true, t == "```yaml"
				continue
			}
			if inCode {
				in = append(in, l)
				continue
			}
			if len(blocks) == 0 {
				prose = append(prose, l)
			} else {
				after = append(after, l)
			}
		}
		if p.name == "" {
			// The root grammar follows "## Configuration file".
			for _, b := range blocks {
				if strings.Contains(strings.Join(b, "\n"), "scrape_configs:") {
					root = promGrammar(b)
				}
			}
			continue
		}
		s := &promSection{name: p.name, intro: promIntro(prose), after: strings.Join(after, "\n")}
		if len(blocks) > 0 {
			s.grammar = promGrammar(blocks[len(blocks)-1])
		}
		secs[p.name] = s
	}
	if root == nil {
		return nil, nil, fmt.Errorf("no root grammar found")
	}
	return root, secs, nil
}

// promIntro is a section's first paragraphs (up to a list or code).
func promIntro(lines []string) string {
	var paras []string
	var cur []string
	flush := func() {
		if len(cur) > 0 {
			paras = append(paras, promMarkdown(collapse(strings.Join(cur, " "))))
			cur = nil
		}
	}
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" {
			flush()
			continue
		}
		if strings.HasPrefix(t, "#") || strings.HasPrefix(t, "* ") || strings.HasPrefix(t, "|") || strings.HasSuffix(t, ":") && len(paras) > 0 {
			flush()
			break
		}
		cur = append(cur, t)
	}
	flush()
	if len(paras) > 3 {
		paras = paras[:3]
	}
	return strings.Join(paras, "\n\n")
}

// promMarkdown turns the reference's inline markdown into plain text.
func promMarkdown(s string) string {
	s = promLinkRe.ReplaceAllString(s, "$1")
	s = strings.NewReplacer("`", "", "**", "", "<br>", " ").Replace(s)
	return s
}

// promGrammar parses a grammar block into items.
func promGrammar(lines []string) []*promNode {
	type frame struct {
		indent int
		node   *promNode
	}
	var top []*promNode
	var stack []frame
	var doc []string
	add := func(indent int, n *promNode) {
		for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}
		if len(stack) == 0 {
			top = append(top, n)
		} else {
			p := stack[len(stack)-1].node
			p.children = append(p.children, n)
		}
	}
	parent := func(indent int) *promNode {
		for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}
		if len(stack) == 0 {
			return nil
		}
		return stack[len(stack)-1].node
	}
	for _, raw := range lines {
		l := strings.TrimRight(raw, " \t")
		t := strings.TrimSpace(l)
		indent := len(l) - len(strings.TrimLeft(l, " "))
		switch {
		case t == "":
			doc = nil
			continue
		case strings.HasPrefix(t, "#"):
			doc = append(doc, strings.TrimSpace(strings.TrimPrefix(t, "#")))
			continue
		}
		// What a block holds.
		if p := parent(indent); p != nil && len(p.children) == 0 && p.ref == "" && !p.mapping && !p.list {
			switch {
			case promRefListRe.MatchString(t) && promScalars[promRefListRe.FindStringSubmatch(t)[1]] == "":
				p.list, p.ref = true, promRefListRe.FindStringSubmatch(t)[1]
				doc = nil
				continue
			case promScalarLRe.MatchString(t):
				p.list, p.scalarList = true, true
				p.typ = "<" + promScalarLRe.FindStringSubmatch(t)[1] + ">"
				doc = nil
				continue
			case promRefRe.MatchString(t) && promScalars[promRefRe.FindStringSubmatch(t)[1]] == "":
				p.ref = promRefRe.FindStringSubmatch(t)[1]
				doc = nil
				continue
			case promMapRe.MatchString(t):
				p.mapping = true
				doc = nil
				continue
			}
		}
		var n *promNode
		if m := promItemRe.FindStringSubmatch(t); m != nil && !strings.HasSuffix(m[2], ":") {
			n = &promNode{key: m[1]}
			typ, def, _ := strings.Cut(m[2], "|")
			n.typ = strings.TrimSpace(typ)
			def = strings.TrimSpace(def)
			for _, pre := range []string{"default =", "default:", "default"} {
				if strings.HasPrefix(def, pre) {
					def = strings.TrimSpace(strings.TrimPrefix(def, pre))
					break
				}
			}
			n.def = strings.Trim(def, "'")
			if strings.HasPrefix(n.typ, "[") || strings.HasPrefix(n.typ, "'['") {
				n.list, n.scalarList = true, true
			}
			if r := strings.Trim(n.typ, "<>"); promScalars[r] == "" && strings.HasPrefix(n.typ, "<") && strings.HasSuffix(n.typ, ">") && !strings.Contains(r, ".") {
				// "[ tsdb: <tsdb> ]": a block of that type.
				n.ref, n.typ = r, ""
			}
		} else if m := promReqRe.FindStringSubmatch(t); m != nil {
			n = &promNode{key: m[1], typ: strings.TrimSpace(m[2]), required: true}
		} else if m := promBlockRe.FindStringSubmatch(t); m != nil {
			n = &promNode{key: m[1]}
			if strings.HasPrefix(t, "[") {
				// "[ proxy_connect_header:" continues on the next line.
				n.mapping = true
			}
			n.doc = doc
			doc = nil
			add(indent, n)
			stack = append(stack, frame{indent, n})
			continue
		} else {
			doc = nil
			continue
		}
		n.doc = doc
		doc = nil
		add(indent, n)
	}
	return top
}

// promExpander turns the grammar into catalog entries.
type promExpander struct {
	secs     map[string]*promSection
	disabled map[string]bool
	out      *[]catalog.Entry
	seen     map[string]bool
}

// promExpanded lists the discovery mechanisms whose settings are
// catalogued one by one (the others are documented as a block).
var promExpanded = map[string]bool{"static_config": true, "file_sd_config": true, "dns_sd_config": true}

func (x *promExpander) expand(prefix string, nodes []*promNode, depth int) {
	if x.seen == nil {
		x.seen = map[string]bool{}
	}
	for _, n := range nodes {
		path := n.key
		if prefix != "" {
			path = prefix + "." + n.key
		}
		key := "yaml:" + path
		if x.seen[key] {
			continue
		}
		x.seen[key] = true
		e := catalog.Entry{Key: key, Kind: "yaml", Name: n.key, Section: parentPath(path), Group: promGroup(path),
			Source: "Prometheus " + prometheusVersion + " docs/configuration/configuration.md", Impact: catalog.ImpactRestart}
		e.URL = promDocsURL + "#configuration-file"
		var paras []string
		if d := promDoc(n.doc); d != "" {
			paras = append(paras, d)
		}
		sec := x.secs[n.ref]
		if sec != nil {
			e.URL = promDocsURL + "#" + n.ref
			if sec.intro != "" && (len(paras) == 0 || n.list) {
				paras = append(paras, sec.intro)
			}
		}
		if len(paras) == 0 {
			paras = append(paras, promFallback(n, path))
		}
		if n.required {
			paras = append(paras, "Required.")
		}
		switch {
		case n.ref != "" || len(n.children) > 0 || n.mapping && !n.scalarList:
			e.Type = catalog.TypeSection
		case n.list:
			e.Type = catalog.TypeList
		default:
			if f := strings.Fields(n.typ); len(f) > 0 {
				e.Type = promScalars[strings.Trim(f[0], "<>'[")]
			}
			if e.Type == "" {
				e.Type = catalog.TypeString
			}
		}
		if n.typ == "<secret>" || strings.Contains(n.typ, "<secret>") {
			e.Secret = true
		}
		// Values.
		switch {
		case n.typ == "<scheme>":
			e.Values = []string{"http", "https"}
		case n.typ == "<relabel_action>" || n.key == "action" && strings.HasSuffix(prefix, "relabel_configs[]"):
			if s := x.secs["relabel_config"]; s != nil {
				vals, text := promActions(s.after)
				e.Values = vals
				if text != "" {
					paras = append(paras, text)
				}
			}
			e.Type = catalog.TypeEnum
		case e.Type == catalog.TypeString:
			if vals := promEnum(strings.Join(n.doc, " ")); len(vals) > 1 {
				e.Values = vals
				e.Type = catalog.TypeEnum
			}
		}
		if len(e.Values) > 0 && e.Type != catalog.TypeList {
			e.Type = catalog.TypeEnum
		}
		// Default.
		if d := n.def; d != "" {
			switch {
			case strings.HasPrefix(d, "<global_config.") || strings.HasPrefix(d, "<global."):
				g := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(d, "<global_config."), "<global."), ">")
				e.DefaultText = "global." + g + " (the global setting)"
			case strings.HasPrefix(d, "["):
				e.DefaultText = strings.Join(strings.Fields(strings.Trim(d, "[] ")), " ")
			default:
				e.Default = d
			}
		}
		if e.Type == catalog.TypeEnum && e.Default != "" && len(e.Values) > 0 && !contains(e.Values, e.Default) {
			// The comment's list doesn't name the default: not an enum.
			e.Type, e.Values = catalog.TypeString, nil
		}
		if x.disabled[n.ref] {
			paras = append(paras, "Not available in this build: Ubuntu's Prometheus package is built without this discovery mechanism.")
		} else if n.ref != "" && strings.HasSuffix(n.ref, "_sd_config") && !promExpanded[n.ref] {
			paras = append(paras, "Its settings are described in the Prometheus reference (link below); edit them in Advanced mode.")
		}
		e.Description = strings.Join(paras, "\n\n")
		if e.Description == "" {
			e.Description = promFallback(n, path)
		}
		*x.out = append(*x.out, e)
		// Free keys of a mapping ("labels: {site: a}") share one entry.
		if n.mapping {
			*x.out = append(*x.out, catalog.Entry{Key: key + ".*", Kind: "yaml", Name: "*", Section: path, Group: e.Group,
				Type: catalog.TypeString, Pattern: true, Description: "An entry of " + n.key + ": its key is the name, its value the value. " + e.Description,
				Source: e.Source, URL: e.URL, Impact: catalog.ImpactRestart, Secret: e.Secret})
		}
		if depth > 6 {
			continue
		}
		child := path
		if n.list {
			child = path + "[]"
		}
		if len(n.children) > 0 {
			x.expand(child, n.children, depth+1)
		}
		if sec != nil && sec.grammar != nil && (!strings.HasSuffix(n.ref, "_sd_config") || promExpanded[n.ref]) {
			x.expand(child, sec.grammar, depth+1)
		}
	}
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// promDoc joins a grammar comment into paragraphs ("#" alone breaks them).
func promDoc(lines []string) string {
	var paras []string
	var cur []string
	flush := func() {
		if len(cur) > 0 {
			p := promMarkdown(collapse(strings.Join(cur, " ")))
			if !fdTerminalRe.MatchString(p) {
				p += "."
			}
			paras = append(paras, p)
			cur = nil
		}
	}
	table := false
	endTable := func() {
		paras = append(paras, strings.Join(cur, "\n"))
		cur, table = nil, false
	}
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" {
			if table {
				endTable()
			}
			flush()
			continue
		}
		if strings.HasPrefix(t, "+--") || strings.HasPrefix(t, "|") {
			// The growth-factor table of native histograms.
			if !table {
				flush()
				table = true
			}
			if strings.HasPrefix(t, "|") {
				cells := strings.Split(strings.Trim(t, "|"), "|")
				for i := range cells {
					cells[i] = strings.TrimSpace(cells[i])
				}
				cur = append(cur, strings.Join(cells, " → "))
			}
			continue
		}
		if table {
			endTable()
		}
		cur = append(cur, t)
	}
	if table {
		endTable()
	}
	flush()
	return strings.Join(paras, "\n\n")
}

// promEnum reads "One of SRV, A, AAAA, MX or NS." and the like.
func promEnum(doc string) []string {
	m := promEnumRe.FindStringSubmatch(doc)
	if m == nil {
		return nil
	}
	list := regexp.MustCompile(`\s*\([^)]*\)`).ReplaceAllString(m[1], "")
	list = strings.NewReplacer(" or ", ",", " and ", ",", "'", "", "\"", "", "`", "").Replace(list)
	var out []string
	for _, v := range strings.Split(list, ",") {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if !regexp.MustCompile(`^[A-Za-z0-9_.-]+$`).MatchString(v) {
			return nil
		}
		out = append(out, v)
	}
	return out
}

// promActions reads the relabel actions listed after the grammar.
func promActions(after string) ([]string, string) {
	var vals, lines []string
	for _, l := range strings.Split(after, "\n") {
		t := strings.TrimSpace(l)
		if m := promActionRe.FindStringSubmatch(t); m != nil {
			vals = append(vals, m[1])
			lines = append(lines, m[1]+": "+promMarkdown(m[2]))
			continue
		}
		if len(lines) > 0 && t != "" && !strings.HasPrefix(t, "*") && strings.HasPrefix(l, "  ") {
			lines[len(lines)-1] += " " + promMarkdown(t)
		} else if len(lines) > 0 && t != "" {
			break
		}
	}
	if len(vals) == 0 {
		return nil, ""
	}
	return vals, "Actions:\n" + strings.Join(lines, "\n")
}

// promFallback describes an item the reference has no comment for, from
// its type.
func promFallback(n *promNode, path string) string {
	if d, ok := promKnown[n.key]; ok {
		return d
	}
	switch {
	case n.key == "targets":
		return "The targets (host:port) to scrape."
	case n.key == "labels":
		return "Labels assigned to all metrics scraped from the targets."
	case n.list && n.ref != "":
		return "A list of " + strings.ReplaceAll(n.ref, "_", " ") + " items."
	case n.ref != "":
		return "The " + strings.ReplaceAll(n.ref, "_", " ") + " settings."
	}
	words := strings.ReplaceAll(n.key, "_", " ")
	t := strings.Trim(n.typ, "<>")
	if t == "" {
		return strings.ToUpper(words[:1]) + words[1:] + "."
	}
	return strings.ToUpper(words[:1]) + words[1:] + " (" + strings.ReplaceAll(t, "_", " ") + ")."
}

// promKnown explains keys whose meaning the reference gives in the
// comment of their block ("password and password_file are mutually
// exclusive").
var promKnown = map[string]string{
	"username":         "User name sent with HTTP basic authentication (in the Authorization header).",
	"password":         "Password sent with HTTP basic authentication. Mutually exclusive with password_file.",
	"password_file":    "File to read the HTTP basic authentication password from. Mutually exclusive with password.",
	"client_id":        "OAuth 2.0 client identifier, sent to token_url with the client credentials grant.",
	"client_secret":    "OAuth 2.0 client secret, sent to token_url with the client credentials grant. Mutually exclusive with client_secret_file.",
	"ca":               "CA certificate (PEM text) to validate the server certificate with. At most one of ca and ca_file is allowed.",
	"ca_file":          "File with the CA certificate to validate the server certificate with. At most one of ca and ca_file is allowed.",
	"cert":             "Client certificate (PEM text) for client certificate authentication. At most one of cert and cert_file is allowed.",
	"cert_file":        "File with the client certificate for client certificate authentication. At most one of cert and cert_file is allowed.",
	"key":              "Private key (PEM text) of the client certificate. At most one of key and key_file is allowed.",
	"key_file":         "File with the private key of the client certificate. At most one of key and key_file is allowed.",
	"access_key":       "AWS access key ID. If blank, the environment variable AWS_ACCESS_KEY_ID is used.",
	"secret_key":       "AWS secret access key. If blank, the environment variable AWS_SECRET_ACCESS_KEY is used.",
	"refresh_interval": "How often the discovered targets are refreshed.",
	"follow_redirects": "Whether requests follow HTTP 3xx redirects.",
	"enable_http2":     "Whether to enable HTTP/2.",
	"proxy_url":        "Optional proxy URL.",
	"no_proxy":         "Comma-separated IPs, CIDR blocks and domain names (optionally with ports) that are not sent through the proxy.",
}

// promGroup names the form section of a prometheus.yml key.
func promGroup(path string) string {
	top, rest, _ := strings.Cut(path, ".")
	top = strings.TrimSuffix(top, "[]")
	switch top {
	case "global":
		return "Global defaults"
	case "runtime":
		return "Runtime"
	case "rule_files":
		return "Rule files"
	case "scrape_config_files":
		return "Scrape config files"
	case "alerting":
		return "Alerting (Alertmanager)"
	case "remote_write":
		return "Remote write"
	case "remote_read":
		return "Remote read"
	case "storage":
		return "Storage"
	case "tracing":
		return "Tracing"
	case "scrape_configs":
		first, _, _ := strings.Cut(strings.TrimPrefix(rest, "[]."), ".")
		first = strings.TrimSuffix(first, "[]")
		switch {
		case rest == "" || first == "":
			return "Scrape jobs"
		case strings.HasSuffix(first, "_sd_configs") || first == "static_configs":
			return "Scrape jobs: targets"
		case first == "relabel_configs" || first == "metric_relabel_configs":
			return "Scrape jobs: relabelling"
		case first == "basic_auth" || first == "authorization" || first == "oauth2" || first == "tls_config" ||
			strings.Contains(first, "proxy") || first == "follow_redirects" || first == "enable_http2":
			return "Scrape jobs: HTTP client (authentication, TLS, proxy)"
		case strings.Contains(first, "limit") || first == "keep_dropped_targets" || strings.HasPrefix(first, "native_histogram"):
			return "Scrape jobs: limits"
		}
		return "Scrape jobs"
	}
	return "Other"
}

// --- command-line options (/etc/default/*) ---

// promFlag is a command-line option.
type promFlag struct {
	name, help, def string
	bool            bool
	repeat          bool
	values          []string
}

var (
	promCodeRe = regexp.MustCompile(`<code[^>]*>([^<]*)</code>`)
)

// promFlagTable reads the flags table of docs/command-line/prometheus.md.
func promFlagTable(doc string) []promFlag {
	var out []promFlag
	for _, l := range strings.Split(doc, "\n") {
		// "| flag | description | default |": cells are split on " | "
		// (a description may hold a bare "|", as in a regex).
		t := strings.TrimSpace(l)
		if !strings.HasPrefix(t, "| <code") {
			continue
		}
		t = strings.TrimSuffix(strings.TrimPrefix(t, "| "), "|")
		first := strings.Index(t, " | ")
		last := strings.LastIndex(t, " | ")
		if first < 0 || last <= first {
			continue
		}
		m := []string{"", t[:first], strings.TrimSpace(t[first+3 : last]), strings.TrimSpace(t[last+3:])}
		var name string
		for _, c := range promCodeRe.FindAllStringSubmatch(m[1], -1) {
			if strings.HasPrefix(c[1], "--") {
				name = strings.TrimPrefix(c[1], "--")
			}
		}
		if name == "" || name == "help" || name == "version" {
			continue
		}
		fl := promFlag{name: name, help: promMarkdown(m[2]), def: strings.Trim(m[3], "`")}
		if fl.def == "true" || fl.def == "false" {
			fl.bool = true
		}
		out = append(out, fl)
	}
	return out
}

// flagChange is what a Debian patch does to an option.
type flagChange struct {
	help, def string
	added     bool
}

var patchFlagRe = regexp.MustCompile(`(?:\bFlag\(\s*|(?:serverOnly|agentOnly)Flag\(\s*a,\s*)"([a-z0-9][a-z0-9.-]*)"(?:,\s*"((?:[^"\\]|\\.)*)")?`)
var patchDefaultRe = regexp.MustCompile(`\bDefault\("((?:[^"\\]|\\.)*)"\)`)

// debianFlagChanges reads a packaging patch: options it renames, re-documents
// or gives another default.
func debianFlagChanges(patch string) (map[string]flagChange, []string) {
	changes := map[string]flagChange{}
	var removed []string
	var minus, plus string // the option the current lines belong to
	for _, l := range strings.Split(patch, "\n") {
		if strings.HasPrefix(l, "@@") || strings.HasPrefix(l, "diff ") {
			minus, plus = "", ""
			continue
		}
		if strings.HasPrefix(l, "---") || strings.HasPrefix(l, "+++") || l == "" {
			continue
		}
		sign, body := l[0], l[1:]
		m := patchFlagRe.FindStringSubmatch(body)
		switch sign {
		case ' ':
			if m != nil {
				minus, plus = m[1], m[1]
			}
		case '-':
			if m != nil {
				minus = m[1]
			}
		case '+':
			if m != nil {
				plus = m[1]
				c := changes[plus]
				if m[2] != "" {
					c.help = unescapeGo(m[2])
				}
				if plus != minus {
					c.added = true
					if minus != "" {
						removed = append(removed, minus)
					}
				}
				changes[plus] = c
			}
			if d := patchDefaultRe.FindStringSubmatch(body); d != nil && plus != "" {
				c := changes[plus]
				c.def = unescapeGo(d[1])
				changes[plus] = c
			}
		}
	}
	return changes, removed
}

func unescapeGo(s string) string {
	return strings.NewReplacer(`\\`, `\`, `\"`, `"`).Replace(s)
}

func applyFlagChanges(fl []promFlag, changes map[string]flagChange, removed []string) []promFlag {
	var out []promFlag
	byName := map[string]int{}
	for _, f := range fl {
		if contains(removed, f.name) {
			continue
		}
		byName[f.name] = len(out)
		out = append(out, f)
	}
	names := make([]string, 0, len(changes))
	for n := range changes {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		c := changes[n]
		i, ok := byName[n]
		if !ok {
			if !c.added {
				continue
			}
			out = append(out, promFlag{name: n})
			i = len(out) - 1
			byName[n] = i
		}
		if c.help != "" {
			out[i].help = c.help
		}
		if c.def != "" {
			out[i].def = c.def
			out[i].bool = c.def == "true" || c.def == "false"
		}
	}
	return out
}

// argsEntry documents the ARGS variable of an /etc/default file: every
// option, one per line.
func argsEntry(program, what, file string, fl []promFlag, source, url string) catalog.Entry {
	var bools, opts []string
	for _, f := range fl {
		line := "--" + f.name
		if f.bool {
			if f.def == "true" {
				line += " (on by default; --no-" + f.name + " turns it off)"
			} else {
				line += " (off by default)"
			}
			bools = append(bools, line+": "+strings.TrimSpace(promMarkdown(f.help)))
			continue
		}
		line += "=…"
		if f.def != "" {
			line += " (default " + f.def + ")"
		}
		if len(f.values) > 0 {
			line += " (one of " + strings.Join(f.values, ", ") + ")"
		}
		opts = append(opts, line+": "+strings.TrimSpace(promMarkdown(f.help)))
	}
	desc := "Command-line options of " + what + ", " + program + ": its systemd unit starts it with the options in ARGS. " +
		"Write them space-separated inside the quotes, each as --name=value; a switch as --name to turn it on or --no-name to turn it off. " +
		"An option that isn't given keeps its default."
	if len(opts) > 0 {
		desc += "\n\nOptions:\n" + strings.Join(opts, "\n")
	}
	if len(bools) > 0 {
		desc += "\n\nSwitches:\n" + strings.Join(bools, "\n")
	}
	e := catalog.Entry{Key: "env:ARGS", Kind: "env", Name: "ARGS", Section: "", Group: "Command-line options", Type: catalog.TypeString,
		Description: desc, Source: source, URL: url, Impact: catalog.ImpactRestart}
	if b, err := os.ReadFile("packaging/observability/bootstrap/etc/default/" + strings.TrimPrefix(file, "/etc/default/")); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(l, "ARGS="); ok {
				e.Shipped = strings.Trim(v, `"`)
			}
		}
	}
	return e
}
