package main

// Grafana's grafana.ini, from the release the appliance installs: every
// section and key of conf/defaults.ini (the values Grafana uses for a key
// grafana.ini leaves out) and conf/sample.ini (the file the package
// installs as /etc/grafana/grafana.ini), explained by the configuration
// reference of the same release, with the files' own comments where the
// reference says nothing.

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/paulmataruso/easyopen5gs/internal/catalog"
	"github.com/paulmataruso/easyopen5gs/internal/secretkey"
)

// grafanaVersion is the release packaging/observability installs (the
// apt.grafana.com repository, major version pinned).
const grafanaVersion = "13.4.0"

var (
	grafanaBase     = "https://raw.githubusercontent.com/grafana/grafana/v" + grafanaVersion + "/"
	grafanaDefaults = grafanaBase + "conf/defaults.ini"
	grafanaSample   = grafanaBase + "conf/sample.ini"
	grafanaDoc      = grafanaBase + "docs/sources/setup-grafana/configure-grafana/_index.md"
	grafanaDocsURL  = "https://grafana.com/docs/grafana/v" + grafanaVersion[:strings.LastIndex(grafanaVersion, ".")] + "/setup-grafana/configure-grafana/"
	grafanaAuthDoc  = grafanaBase + "docs/sources/setup-grafana/configure-access/configure-authentication/"
	grafanaAuthURL  = "https://grafana.com/docs/grafana/v" + grafanaVersion[:strings.LastIndex(grafanaVersion, ".")] + "/setup-grafana/configure-access/configure-authentication/"
)

// gfAuthPages are the authentication guides that document a section's
// keys (in a settings table or in commented examples).
var gfAuthPages = []struct{ page, section string }{
	{"generic-oauth", "auth.generic_oauth"}, {"github", "auth.github"}, {"gitlab", "auth.gitlab"},
	{"google", "auth.google"}, {"okta", "auth.okta"}, {"entraid", "auth.azuread"},
	{"grafana-cloud", "auth.grafana_com"}, {"jwt", "auth.jwt"}, {"auth-proxy", "auth.proxy"}, {"ldap", "auth.ldap"},
}

// gfAliases are sections Grafana reads under another name.
var gfAliases = map[string]string{"auth.grafananet": "auth.grafana_com", "grafana_net": "grafana_com"}

var (
	gfBannerRe  = regexp.MustCompile(`^#{4,}\s*(.*?)\s*#{4,}\s*$`)
	gfSectionRe = regexp.MustCompile(`^\[([^\]]+)\]\s*$`)
	gfKeyRe     = regexp.MustCompile(`^(;?)\s*([A-Za-z0-9_.\-]+)\s*=\s*(.*?)\s*$`)
	gfDocSecRe  = regexp.MustCompile("^###\\s+`\\[([^\\]]+)\\]`")
	gfDocKeyRe  = regexp.MustCompile("^(#{3,5})\\s+`([^`]+)`\\s*$")
	gfAnchorRe  = regexp.MustCompile(`[^a-z0-9_-]+`)
	gfIntRe     = regexp.MustCompile(`^-?[1-9][0-9]*$|^0$`)
)

// gfKey is a key of grafana.ini as the sources describe it.
type gfKey struct {
	section, name string
	def           string
	hasDefault    bool
	comment       []string // from defaults.ini
	sample        []string // from sample.ini
	doc           string   // the reference
	guide         string   // an authentication guide
	guideURL      string
	// The comment, or the reference text, explains several keys.
	sharedComment, sharedDoc bool
}

func buildGrafana(f *fetcher) (*catalog.DataFile, error) {
	defaults, err := f.get(grafanaDefaults)
	if err != nil {
		return nil, err
	}
	sample, err := f.get(grafanaSample)
	if err != nil {
		return nil, err
	}
	doc, err := f.get(grafanaDoc)
	if err != nil {
		return nil, err
	}
	keys := map[string]*gfKey{}
	var order []string
	banners := map[string]string{}
	get := func(sec, name string) *gfKey {
		id := sec + "." + name
		k := keys[id]
		if k == nil {
			k = &gfKey{section: sec, name: name}
			keys[id] = k
			order = append(order, id)
		}
		return k
	}
	secComments := map[string]string{}
	gfReadINI(string(defaults), banners, secComments, func(sec, name, val string, comment []string, shared bool) {
		k := get(sec, name)
		if !k.hasDefault {
			k.def, k.hasDefault = val, true
		}
		if len(k.comment) == 0 {
			k.comment, k.sharedComment = comment, shared
		}
	})
	gfReadINI(string(sample), map[string]string{}, map[string]string{}, func(sec, name, val string, comment []string, shared bool) {
		k := get(sec, name)
		if len(k.sample) == 0 {
			k.sample = comment
		}
	})
	docs, intros, sharedDocs := gfReadDocs(string(doc))
	for id, d := range docs {
		sec, name, _ := strings.Cut(id, "\x00")
		k := get(sec, name)
		k.doc, k.sharedDoc = d, sharedDocs[id]
	}
	sources := []string{grafanaDefaults, grafanaSample, grafanaDoc}
	for _, a := range gfAuthPages {
		url := grafanaAuthDoc + a.page + "/index.md"
		b, err := f.get(url)
		if err != nil {
			return nil, err
		}
		sources = append(sources, url)
		for id, d := range gfReadGuide(string(b), a.section) {
			sec, name, _ := strings.Cut(id, "\x00")
			if k := keys[sec+"."+name]; k != nil && k.guide == "" {
				k.guide, k.guideURL = d, grafanaAuthURL+a.page+"/"
			}
		}
	}
	// The sections read under another name share its explanations; an
	// OAuth provider's key the guides leave out means what the generic
	// OAuth guide says (unless that text names the provider).
	for _, id := range order {
		k := keys[id]
		if g := keys["auth.generic_oauth."+k.name]; strings.HasPrefix(k.section, "auth.") && k.doc == "" && k.guide == "" &&
			g != nil && g.guide != "" && !strings.Contains(g.guide, "eneric OAuth") {
			k.guide, k.guideURL = g.guide, g.guideURL
		}
		if to, ok := gfAliases[k.section]; ok {
			if o := keys[to+"."+k.name]; o != nil {
				if k.doc == "" {
					k.doc = o.doc
				}
				if k.guide == "" {
					k.guide, k.guideURL = o.guide, o.guideURL
				}
			}
		}
	}
	sort.Strings(order)
	var out []catalog.Entry
	for _, id := range order {
		k := keys[id]
		if gfExample.MatchString(k.name) {
			continue // "# feature1 = true": the comment's examples
		}
		sectionKeys := map[string]bool{}
		for _, o := range order {
			if keys[o].section == k.section {
				sectionKeys[keys[o].name] = true
			}
		}
		intro := intros[k.section]
		if intro == "" {
			intro = secComments[k.section]
		}
		out = append(out, gfEntry(k, banners, intro, sectionKeys))
	}
	if len(out) < 400 {
		return nil, fmt.Errorf("only %d grafana.ini settings found", len(out))
	}
	return &catalog.DataFile{Project: "Grafana", Version: grafanaVersion, Sources: sources, Entries: out}, nil
}

// gfReadINI walks an ini file: each key with the comment above it (a
// comment block explains every key that follows until a blank line).
func gfReadINI(src string, banners, secComments map[string]string, key func(sec, name, val string, comment []string, shared bool)) {
	sec := ""
	banner := ""
	var pending, last, preamble []string
	for _, l := range strings.Split(src, "\n") {
		t := strings.TrimSpace(l)
		switch {
		case t == "":
			if len(pending) > 0 {
				preamble = append(preamble, pending...)
			}
			pending, last = nil, nil
		case gfBannerRe.MatchString(t):
			banner = gfBannerRe.FindStringSubmatch(t)[1]
			pending, last, preamble = nil, nil, nil
		case gfSectionRe.MatchString(t):
			sec = gfSectionRe.FindStringSubmatch(t)[1]
			if banner != "" {
				banners[sec] = banner
			}
			// The comment between the banner and the section explains it.
			if c := gfComment(append(preamble, pending...)); c != "" {
				secComments[sec] = c
			}
			banner = ""
			pending, last, preamble = nil, nil, nil
		case gfKeyRe.MatchString(t):
			m := gfKeyRe.FindStringSubmatch(t)
			c, shared := pending, false
			if c == nil {
				c, shared = last, last != nil
			} else {
				last = c
			}
			pending, preamble = nil, nil
			key(sec, m[2], gfUnquote(m[3]), c, shared)
		case strings.HasPrefix(t, "#") || strings.HasPrefix(t, ";"):
			pending = append(pending, strings.TrimSpace(strings.TrimLeft(t, "#;")))
		}
	}
}

var gfExample = regexp.MustCompile(`^feature[0-9]+$`)

func gfUnquote(v string) string {
	if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
		return v[1 : len(v)-1]
	}
	return v
}

// gfReadDocs reads the reference: "### `[section]`" and "#### `key`"
// (global keys are "### `key`" before the first section), keyed
// section NUL key.
func gfReadDocs(doc string) (docs, intros map[string]string, shared map[string]bool) {
	out := map[string]string{}
	intros, shared = map[string]string{}, map[string]bool{}
	sec := ""
	inSections := false
	var names []string
	var body []string
	intro := false
	flush := func() {
		text := mdText(body)
		if intro && text != "" {
			intros[sec] = text
		}
		for _, n := range names {
			if text != "" {
				out[sec+"\x00"+n] = text
				shared[sec+"\x00"+n] = len(names) > 1
			}
		}
		names, body, intro = nil, nil, false
	}
	fence := false
	for _, l := range strings.Split(doc, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "```") {
			fence = !fence
		}
		if !fence && strings.HasPrefix(t, "#") {
			if m := gfDocSecRe.FindStringSubmatch(t); m != nil {
				flush()
				sec, inSections, intro = m[1], true, true
				continue
			}
			if m := gfDocKeyRe.FindStringSubmatch(t); m != nil && (len(m[1]) == 4 || len(m[1]) == 3 && !inSections) {
				flush()
				if strings.Contains(m[2], "=") || strings.Contains(m[2], "<") {
					continue // FEATURE_NAME = <value>
				}
				for _, n := range regexp.MustCompile(`\s*(?:,|\band\b)\s*`).Split(m[2], -1) {
					if n = strings.TrimSpace(n); regexp.MustCompile(`^[A-Za-z0-9_.-]+$`).MatchString(n) {
						names = append(names, n)
					}
				}
				continue
			}
			if m := gfDocKeyRe.FindStringSubmatch(t); m != nil && len(m[1]) == 5 && len(names) > 0 {
				body = append(body, "", m[2]+":", "")
				continue
			}
			if strings.HasPrefix(t, "## ") || strings.HasPrefix(t, "### ") || strings.HasPrefix(t, "#### ") {
				flush()
				if strings.HasPrefix(t, "## ") {
					sec, inSections = "", false
				}
				continue
			}
		}
		body = append(body, l)
	}
	flush()
	return out, intros, shared
}

var (
	gfGuideKeyRe = regexp.MustCompile(`^[;#]?\s*([A-Za-z_][A-Za-z0-9_]*)\s*=`)
	gfGuideSecRe = regexp.MustCompile(`^#?\s*\[([a-z0-9_.]+)\]\s*$`)
)

// gfReadGuide reads an authentication guide: its settings table ("|
// Setting | Required | ... | Description | Default |") and the comments
// of its configuration examples, keyed section NUL key.
func gfReadGuide(doc, section string) map[string]string {
	out := map[string]string{}
	cols := map[string]int{}
	fence := false
	sec := section
	var comment []string
	var para []string // the paragraph before an example
	var lastPara, prevPara string
	var blockKeys []string
	blockDoc := map[string]string{}
	for _, l := range strings.Split(doc, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "```") {
			if fence {
				// The one key of an example the comments don't explain:
				// the paragraph before the example does.
				var bare []string
				for _, k := range blockKeys {
					if blockDoc[k] == "" {
						bare = append(bare, k)
					}
				}
				if len(bare) == 1 && lastPara != "" {
					blockDoc[bare[0]] = lastPara
				}
				for _, k := range blockKeys {
					if d := blockDoc[k]; d != "" && out[sec+"\x00"+k] == "" {
						out[sec+"\x00"+k] = d
					}
				}
				blockKeys, blockDoc, comment, sec = nil, map[string]string{}, nil, section
			} else {
				lastPara = prevPara
				if len(para) > 0 {
					lastPara = mdText(para)
				}
				para, prevPara = nil, ""
			}
			fence = !fence
			continue
		}
		if fence {
			switch {
			case t == "":
				comment = nil
			case gfGuideSecRe.MatchString(t):
				sec = gfGuideSecRe.FindStringSubmatch(t)[1]
				comment = nil
			case gfGuideKeyRe.MatchString(t):
				k := gfGuideKeyRe.FindStringSubmatch(t)[1]
				blockKeys = append(blockKeys, k)
				if _, ok := blockDoc[k]; !ok || blockDoc[k] == "" {
					blockDoc[k] = gfComment(comment)
				}
				comment = nil
			case strings.HasPrefix(t, "#"):
				if c := strings.TrimSpace(strings.TrimLeft(t, "#")); strings.Trim(c, ".") != "" {
					comment = append(comment, c)
				}
			}
			continue
		}
		if t == "" {
			if len(para) > 0 {
				prevPara, para = mdText(para), nil
			}
			continue
		}
		if strings.HasPrefix(t, "#") {
			para, prevPara = nil, ""
			continue
		}
		para = append(para, l)
		if !strings.HasPrefix(t, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(t, "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if len(cells) > 0 && strings.EqualFold(cells[0], "Setting") {
			cols = map[string]int{}
			for i, c := range cells {
				cols[strings.ToLower(c)] = i
			}
			continue
		}
		di, ok := cols["description"]
		if !ok || di >= len(cells) || !strings.HasPrefix(cells[0], "`") {
			continue
		}
		name := strings.Trim(cells[0], "`")
		text := mdText([]string{cells[di]})
		if ri, ok := cols["required"]; ok && ri < len(cells) && strings.EqualFold(cells[ri], "Yes") {
			text += "\n\nRequired when this sign-in method is enabled."
		}
		if text != "" {
			out[section+"\x00"+name] = text
		}
	}
	return out
}

var (
	mdAdmonRe   = regexp.MustCompile(`^\{\{<\s*admonition\s+type="([a-z]+)"\s*>\}\}$`)
	mdRelrefRe  = regexp.MustCompile(`\{\{<\s*relref\s+"[^"]*"\s*>\}\}`)
	mdShortRe   = regexp.MustCompile(`\{\{[<%][^}]*[>%]\}\}`)
	mdRefLinkRe = regexp.MustCompile(`\[([^\]]+)\]\[[^\]]*\]`)
	// "[[log] level](#level)", "[text]()" (a link whose target was a shortcode)
	mdNestedLinkRe = regexp.MustCompile(`\[((?:[^\[\]]*\[[^\]]*\])+[^\[\]]*)\]\([^)]*\)`)
	mdLinkRe       = regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`)
	mdRefDefRe     = regexp.MustCompile(`^\[[^\]]+\]:\s`)
	mdListRe       = regexp.MustCompile(`^(\s*)(?:[-*+]|\d+\.)\s+(.*)$`)
	mdEmRe         = regexp.MustCompile(`(^|[\s(])[*_]{1,2}([^*_\s][^*_]*?)[*_]{1,2}([\s.,;:)]|$)`)
	mdTagRe        = regexp.MustCompile(`</?[a-z]+[^>]*>`)
)

// mdInline turns inline markdown into plain text.
func mdInline(s string) string {
	s = mdRelrefRe.ReplaceAllString(s, "")
	s = mdNestedLinkRe.ReplaceAllString(s, "$1")
	s = mdLinkRe.ReplaceAllString(s, "$1")
	s = mdRefLinkRe.ReplaceAllString(s, "$1")
	s = mdShortRe.ReplaceAllString(s, "")
	s = mdTagRe.ReplaceAllString(s, " ")
	s = strings.ReplaceAll(s, "`", "")
	for i := 0; i < 2; i++ {
		s = mdEmRe.ReplaceAllString(s, "$1$2$3")
	}
	return strings.ReplaceAll(s, `\_`, "_")
}

// mdText turns a markdown body into the help panel's paragraphs: lists
// as "• item" lines, code as four-space lines, notes as "Note: ...".
func mdText(lines []string) string {
	var paras []string
	var cur []string
	list := false
	note := ""
	flush := func() {
		if len(cur) == 0 {
			return
		}
		var p string
		if list {
			p = strings.Join(cur, "\n")
		} else {
			p = collapse(strings.Join(cur, " "))
		}
		if note != "" {
			p = note + ": " + p
			note = ""
		}
		paras = append(paras, p)
		cur, list = nil, false
	}
	fence := false
	var code []string
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "```") {
			if fence {
				if len(code) > 0 {
					paras = append(paras, strings.Join(code, "\n"))
				}
				code, fence = nil, false
			} else {
				flush()
				fence = true
			}
			continue
		}
		if fence {
			code = append(code, "    "+strings.TrimRight(l, " \t"))
			continue
		}
		switch {
		case t == "":
			flush()
		case mdAdmonRe.MatchString(t):
			flush()
			note = strings.ToUpper(mdAdmonRe.FindStringSubmatch(t)[1][:1]) + mdAdmonRe.FindStringSubmatch(t)[1][1:]
		case strings.HasPrefix(t, "{{< /admonition"):
			flush()
			note = ""
		case mdRefDefRe.MatchString(t):
		case strings.HasPrefix(t, "|"):
			if strings.Trim(t, "|-: ") == "" {
				continue
			}
			if !list {
				flush()
				list = true
			}
			cells := strings.Split(strings.Trim(t, "|"), "|")
			for i := range cells {
				cells[i] = mdInline(strings.TrimSpace(cells[i]))
			}
			cur = append(cur, strings.Join(cells, " | "))
		case mdListRe.MatchString(l):
			m := mdListRe.FindStringSubmatch(l)
			if !list {
				flush()
				list = true
			}
			cur = append(cur, "• "+mdInline(m[2]))
		default:
			if list && len(cur) > 0 && strings.HasPrefix(l, "  ") {
				cur[len(cur)-1] += " " + mdInline(t)
				continue
			}
			if list {
				flush()
			}
			cur = append(cur, mdInline(t))
		}
	}
	flush()
	return strings.TrimSpace(strings.Join(paras, "\n\n"))
}

// gfEntry makes the catalog entry of a key.
func gfEntry(k *gfKey, banners map[string]string, intro string, sectionKeys map[string]bool) catalog.Entry {
	e := catalog.Entry{Key: "ini:" + k.section + "." + k.name, Kind: "ini", Section: k.section, Name: k.name,
		Group: gfGroup(k.section, banners), Impact: catalog.ImpactRestart,
		Source: "Grafana " + grafanaVersion + " conf/defaults.ini and the configuration reference"}
	anchor := k.name
	if k.section != "" {
		anchor = k.section
	}
	e.URL = grafanaDocsURL + "#" + gfAnchorRe.ReplaceAllString(strings.ToLower(anchor), "")
	comment := gfComment(k.comment)
	if comment == "" {
		comment = gfComment(k.sample)
	}
	var paras []string
	switch {
	case k.doc != "":
		paras = append(paras, k.doc)
	case gfExtra[gfAlias(k.section)+"."+k.name] != "":
		paras = append(paras, gfExtra[gfAlias(k.section)+"."+k.name])
	case k.guide != "":
		paras = append(paras, k.guide)
		e.URL = k.guideURL
	case comment != "":
		paras = append(paras, comment)
	case intro != "":
		w := strings.NewReplacer("_", " ", "-", " ").Replace(k.name)
		paras = append(paras, strings.ToUpper(w[:1])+w[1:]+", a setting of the ["+k.section+"] section. "+intro)
	default:
		w := strings.NewReplacer("_", " ", "-", " ").Replace(k.name)
		paras = append(paras, strings.ToUpper(w[:1])+w[1:]+" setting of the ["+k.section+"] section.")
	}
	if to, ok := gfAliases[k.section]; ok {
		paras = append(paras, "["+k.section+"] is the former name of ["+to+"], still read; set it there instead.")
	}
	// Type and default.
	def := k.def
	switch {
	case !k.hasDefault:
	case def == "true" || def == "false":
		e.Type = catalog.TypeBool
		e.Default = def
	case gfIntRe.MatchString(def):
		e.Type = catalog.TypeInt
		e.Default = def
	default:
		e.Default = def
	}
	if e.Type == "" {
		e.Type = catalog.TypeString
		if v, ok := gfEnums[k.section+"."+k.name]; ok {
			e.Type, e.Values = catalog.TypeEnum, v
		} else if !gfNotEnum[k.section+"."+k.name] {
			var texts []string
			if !k.sharedComment {
				texts = append(texts, comment)
			}
			if !k.sharedDoc {
				texts = append(texts, k.doc)
			}
			texts = append(texts, k.guide)
			if vals := gfEnum(texts...); len(vals) > 1 && (def == "" || contains(vals, def)) && !anyIn(vals, sectionKeys) {
				e.Type, e.Values = catalog.TypeEnum, vals
			}
		}
	}
	if strings.Contains(def, "${") {
		e.Default, e.DefaultText = "", def+" (an environment variable)"
	}
	// Secrets: passwords, tokens and keys that aren't paths or switches.
	if e.Type == catalog.TypeString {
		switch secretkey.Classify(k.name) {
		case secretkey.Password:
			e.Secret = true
		case secretkey.Key:
			low := strings.ToLower(strings.Join(paras, " "))
			e.Secret = !secretkey.PathLike(def) && !strings.Contains(low, "path to") && !strings.Contains(low, "file") &&
				!strings.Contains(k.name, "tls") && !strings.Contains(k.name, "cert") && !strings.HasPrefix(k.name, "client_key")
		}
	}
	if !k.hasDefault {
		paras = append(paras, "Not in Grafana's defaults: it has no value unless set here.")
	}
	e.Description = strings.Join(paras, "\n\n")
	return e
}

func gfAlias(sec string) string {
	if to, ok := gfAliases[sec]; ok {
		return to
	}
	return sec
}

func anyIn(vals []string, set map[string]bool) bool {
	for _, v := range vals {
		if set[v] {
			return true
		}
	}
	return false
}

// gfEnums are value lists the sources state in prose the parser can't
// read (Grafana's code accepts exactly these).
var gfEnums = map[string][]string{
	"grpc_server.network": {"tcp", "unix"},
	"log.syslog.network":  {"udp", "tcp", "unix"},
	// "See [log] level for values."
	"log.console.level": {"debug", "info", "warn", "error"},
	"log.file.level":    {"debug", "info", "warn", "error"},
	"log.syslog.level":  {"debug", "info", "warn", "error"},
}

// gfExtra explains keys that neither the reference, nor the guides, nor
// the files' comments describe; the text follows how Grafana's
// pkg/setting reads them.
var gfExtra = map[string]string{
	".target": "Which of Grafana's modules this instance runs, comma- or space-separated. Empty means all: a single Grafana server runs every module.",
	"analytics.plugin_import_telemetry_packages": "Packages (comma- or space-separated) whose imports by plugins the frontend reports with Grafana's usage analytics. Empty reports none.",
	"auth.basic.enabled":                         "Whether Grafana's HTTP API accepts HTTP basic authentication (a user name and password in the Authorization header).",
	"auth.grafana_com.enabled":                   "Whether users can sign in with their Grafana.com account (OAuth 2.0).",
	"auth.grafana_com.name":                      "Name of this sign-in method on Grafana's login page.",
	"auth.grafana_com.icon":                      "Icon of this sign-in method on Grafana's login page.",
	"auth.grafana_com.client_id":                 "Client ID of the OAuth application created in Grafana.com for this Grafana.",
	"auth.grafana_com.client_secret":             "Client secret of the OAuth application created in Grafana.com for this Grafana.",
	"auth.grafana_com.scopes":                    "OAuth scopes requested from Grafana.com, comma- or space-separated.",
	"auth.grafana_com.allow_sign_up":             "Create a Grafana user the first time a Grafana.com user signs in. If false, only users that already exist in Grafana can sign in this way.",
	"auth.grafana_com.auto_login":                "Skip the login page and sign users in through Grafana.com straight away.",
	"auth.grafana_com.allowed_organizations":     "Grafana.com organizations (comma- or space-separated) whose members may sign in. Empty allows any Grafana.com user.",
	"auth.grafana_com.use_refresh_token":         "Use the refresh token Grafana.com returns to renew a user's access token when it expires.",
	"auth.jwt.jwk_set_url":                       "URL of the JSON Web Key Set (JWKS, an https endpoint) whose keys verify the tokens.",
	"auth.azuread.managed_identity_client_id":    "Client ID of the Azure managed identity Grafana authenticates to Entra ID with, when client_authentication is managed_identity.",
	"grafana_com.api_url":                        "URL of the Grafana.com API, used for the plugin catalog, plugin installs and update checks.",
	"grpc_server.network":                        "Network type of the gRPC server's listener: tcp (address is host:port) or unix (address is a socket path).",
	"grpc_server.address":                        "Address the gRPC server listens on: host:port for tcp, a socket path for unix.",
	"grpc_server.use_tls":                        "Serve gRPC over TLS, with cert_file and cert_key.",
	"grpc_server.cert_file":                      "TLS certificate file of the gRPC server (with use_tls).",
	"grpc_server.cert_key":                       "TLS private key file of the gRPC server (with use_tls).",
	"secure_socks_datasource_proxy.enabled":      "Let data sources connect through a secure SOCKS5 proxy (proxy_address).",
	"secure_socks_datasource_proxy.root_ca_cert": "CA certificate files (space-separated) that validate the proxy's TLS certificate.",
	"secure_socks_datasource_proxy.client_key":   "Private key file of the client certificate Grafana presents to the proxy.",
	"secure_socks_datasource_proxy.client_cert":  "Client certificate file Grafana presents to the proxy.",
	"secure_socks_datasource_proxy.server_name":  "Server name the proxy's TLS certificate must carry.",
}

// gfComment joins an ini comment into text.
func gfComment(lines []string) string {
	var paras []string
	var cur []string
	for _, l := range lines {
		if l == "" {
			if len(cur) > 0 {
				paras = append(paras, collapse(strings.Join(cur, " ")))
				cur = nil
			}
			continue
		}
		// A line that ends a sentence without its period, before one
		// that starts the next ("in minutes" / "If combined ...").
		if n := len(cur); n > 0 && !fdTerminalRe.MatchString(cur[n-1]) && l[0] >= 'A' && l[0] <= 'Z' && !strings.HasPrefix(l, "Example") {
			cur[n-1] += "."
		}
		cur = append(cur, l)
	}
	if len(cur) > 0 {
		paras = append(paras, collapse(strings.Join(cur, " ")))
	}
	for i, p := range paras {
		p = strings.ToUpper(p[:1]) + p[1:]
		if !fdTerminalRe.MatchString(p) {
			p += "."
		}
		paras[i] = mdInline(p)
	}
	return strings.Join(paras, "\n\n")
}

var (
	gfParenListRe = regexp.MustCompile(`\(([A-Za-z0-9_.-]+(?:\s*,\s*[A-Za-z0-9_.-]+)+)\)`)
	gfLeadRe      = regexp.MustCompile(`(?i)(?:possible values|valid options|options are|available options are|accepted values|valid values|supported values|values are|either|one of|can be set to|can be)\s*(?:are|is)?\s*:?\s*(.+)`)
	gfTokenRe     = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
)

// gfNotEnum are keys whose text lists values of another setting.
var gfNotEnum = map[string]bool{"remote_cache.connstr": true}

// gfEnum reads the values a comment or the reference lists.
func gfEnum(texts ...string) []string {
	for _, text := range texts {
		if text == "" {
			continue
		}
		first := strings.SplitN(text, "\n\n", 2)[0]
		if m := gfLeadRe.FindStringSubmatch(first); m != nil {
			if v := gfList(m[1]); len(v) > 1 {
				return v
			}
		}
		if m := gfParenListRe.FindStringSubmatch(first); m != nil {
			if v := gfList(m[1]); len(v) > 1 {
				return v
			}
		}
		// A paragraph that is only the values ("http, https, h2, socket or socket_h2").
		if v := gfList(first); len(v) > 1 && len(strings.Fields(first)) <= 2*len(v)+1 {
			return v
		}
	}
	return nil
}

// gfList splits "a, b or c. More text" into its values, or nothing when
// the text isn't a list of values.
func gfList(s string) []string {
	if i := strings.Index(s, ". "); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSuffix(strings.TrimSpace(s), ".")
	var out []string
	for _, p := range regexp.MustCompile(`\s*(?:,|\bor\b|\band\b|/)\s*`).Split(s, -1) {
		p = strings.Trim(strings.TrimSpace(p), "\"'`")
		if p == "" || p == "empty" || p == "blank" {
			continue
		}
		if !gfTokenRe.MatchString(p) {
			return nil
		}
		out = append(out, p)
	}
	return out
}

// gfGroup names a section's part of the form: the banner defaults.ini
// puts above it, or its parent's banner and its own name.
func gfGroup(sec string, banners map[string]string) string {
	if sec == "" {
		return "General"
	}
	if t, ok := gfTitles[sec]; ok {
		return t
	}
	if b := banners[sec]; b != "" {
		return b
	}
	if i := strings.LastIndex(sec, "."); i > 0 {
		return gfGroup(sec[:i], banners) + ": " + gfHuman(sec[i+1:])
	}
	return gfHuman(sec)
}

// gfTitles names the sections defaults.ini puts no banner above.
var gfTitles = map[string]string{
	"environment": "Environment", "secretscan": "Secret scanning", "service_accounts": "Service accounts",
	"auth": "Authentication", "auth.grafana_com": "Grafana.com Auth", "emails": "SMTP / Emailing: email templates",
	"security.smtp": "Security: SMTP hosts", "rendering": "Image rendering", "panels": "Panels", "plugins": "Plugins",
	"enterprise": "Enterprise", "feature_toggles": "Feature toggles", "time_picker": "Time picker",
	"date_formats": "Date formats", "expressions": "Expressions", "geomap": "Geomap",
	"recording_rules": "Recording rules", "remote.alertmanager": "Remote Alertmanager",
	"navigation.app_sections": "Navigation: app sections", "navigation.app_standalone_pages": "Navigation: app standalone pages",
	"grafana_com": "Grafana.com integration", "security.encryption": "Security: encryption",
}

func gfHuman(s string) string {
	w := strings.NewReplacer("_", " ", "-", " ").Replace(s)
	if w == "" {
		return s
	}
	return strings.ToUpper(w[:1]) + w[1:]
}
