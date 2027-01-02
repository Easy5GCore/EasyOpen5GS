package core

// Hand edits of the NF configuration files that change a name: the core
// renders every NF's listeners and peers as names of its zones (amf.5gc...,
// http://nrf.5gc...:7777); an operator may edit a file to use another name,
// or an address in place of a listener's name. The plan does not know, so
// its DNS records would not follow: LiveNames compares each NF file as the
// plan renders it with the file on disk and returns the names DNS must
// answer for the files to work. The DNS manifest gives EasyDNS these
// records (rule nf.hand-edit). The files are only read, never written.

import (
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// LiveName is a name a hand-edited NF file needs.
type LiveName struct {
	Name    string `json:"name" doc:"The name (no trailing dot)"`
	Address string `json:"address" doc:"The address it must answer"`
	// Replaces is the name the plan renders there ("" when the field is the
	// plan's own name with another address).
	Replaces string `json:"replaces,omitempty" required:"false" doc:"The plan's name in that field"`
	File     string `json:"file" doc:"The NF file the edit is in"`
	Field    string `json:"field" doc:"The field, as a path (amf.sbi.server[0].address)"`
	Reason   string `json:"reason" doc:"What the edit is, in words"`
}

// nameFields are the keys whose values hold a host: a listener's or a
// peer's address, a peer's URI, a listener's advertised name.
var nameFields = []string{"address", "uri", "advertise", "dev"}

// hostOf is the host a field's value holds: the value itself (address,
// advertise) or its URI's host (uri); "" when there is none.
func hostOf(key, v string) string {
	v = strings.TrimSpace(v)
	if key == "uri" {
		u, err := url.Parse(v)
		if err != nil {
			return ""
		}
		return strings.ToLower(u.Hostname())
	}
	if key == "dev" {
		return ""
	}
	return strings.ToLower(strings.TrimSuffix(v, "."))
}

// flatHosts walks a YAML document and returns path → (key, value) of every
// name field.
func flatHosts(doc string) map[string][2]string {
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(doc), &root); err != nil || len(root.Content) == 0 {
		return nil
	}
	out := map[string][2]string{}
	var walk func(n *yaml.Node, path string)
	walk = func(n *yaml.Node, path string) {
		switch n.Kind {
		case yaml.MappingNode:
			for i := 0; i+1 < len(n.Content); i += 2 {
				k, v := n.Content[i].Value, n.Content[i+1]
				p := k
				if path != "" {
					p = path + "." + k
				}
				if v.Kind == yaml.ScalarNode && slices.Contains(nameFields, k) {
					out[p] = [2]string{k, v.Value}
					continue
				}
				walk(v, p)
			}
		case yaml.SequenceNode:
			for i, c := range n.Content {
				walk(c, fmt.Sprintf("%s[%d]", path, i))
			}
		}
	}
	walk(root.Content[0], "")
	return out
}

func isAddr(h string) bool {
	_, err := netip.ParseAddr(h)
	return err == nil
}

// isListener: the field is one of the NF's own listeners (server address
// or advertised name), not a peer.
func isListener(path string) bool {
	return strings.Contains(path, ".server[") || strings.HasSuffix(path, ".advertise")
}

// LiveNames compares the NF files as the plan renders them (rendered: path
// → content) with the files on disk (live) and returns what DNS must answer
// for the files on disk: a name put in place of the plan's (it answers the
// address the plan's name has), a listener moved to another address (the
// plan's name answers it), an advertised name (it answers the listener's
// address). names are the plan's names (Names). Sorted by name.
func LiveNames(rendered, live map[string]string, names []NameRecord) []LiveName {
	addr := map[string]string{}
	for _, n := range names {
		if _, ok := addr[n.Name]; !ok && n.Address != "" {
			addr[n.Name] = n.Address
		}
	}
	var out []LiveName
	add := func(l LiveName) {
		if l.Name == "" || l.Address == "" || !ValidOwnerName(l.Name) {
			return
		}
		if slices.ContainsFunc(out, func(o LiveName) bool { return o.Name == l.Name }) {
			return // the first field that needs a name decides
		}
		out = append(out, l)
	}
	files := make([]string, 0, len(rendered))
	for f := range rendered {
		files = append(files, f)
	}
	sort.Strings(files)
	for _, f := range files {
		cur, ok := live[f]
		if !ok || cur == rendered[f] {
			continue
		}
		plan, disk := flatHosts(rendered[f]), flatHosts(cur)
		if disk == nil {
			continue
		}
		paths := make([]string, 0, len(disk))
		for p := range disk {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		for _, p := range paths {
			kv := disk[p]
			h := hostOf(kv[0], kv[1])
			if h == "" {
				continue
			}
			pv, inPlan := plan[p]
			ph := ""
			if inPlan {
				ph = hostOf(pv[0], pv[1])
			}
			switch {
			case h == ph:
				continue
			case kv[0] == "advertise" && !isAddr(h):
				// An advertised name answers the listener's address.
				srv := strings.TrimSuffix(p, "advertise") + "address"
				la := ""
				if sv, ok := disk[srv]; ok {
					la = hostOf(sv[0], sv[1])
				}
				if !isAddr(la) {
					la = addr[la]
				}
				add(LiveName{Name: h, Address: la, File: f, Field: p,
					Reason: fmt.Sprintf("Hand edit of %s: %s advertises %s", f, p, h)})
			case !isAddr(h) && ph != "" && !isAddr(ph) && addr[h] == "":
				// Another name in place of the plan's: it answers the
				// address the plan's name has.
				add(LiveName{Name: h, Address: addr[ph], Replaces: ph, File: f, Field: p,
					Reason: fmt.Sprintf("Hand edit of %s: %s names %s in place of %s", f, p, h, ph)})
			case isAddr(h) && ph != "" && !isAddr(ph) && isListener(p) && addr[ph] != "" && addr[ph] != h:
				// The listener moved to an address: the plan's name follows
				// it, so the peers that use the name reach it.
				add(LiveName{Name: ph, Address: h, File: f, Field: p,
					Reason: fmt.Sprintf("Hand edit of %s: %s listens on %s, not on %s", f, p, h, addr[ph])})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// NFFiles are the NF configuration files of a rendering (path → content):
// the Open5GS YAML files only.
func NFFiles(files []File) map[string]string {
	out := map[string]string{}
	for _, f := range files {
		if strings.HasPrefix(f.Path, "/etc/open5gs/") && strings.HasSuffix(f.Path, ".yaml") {
			out[f.Path] = f.Content
		}
	}
	return out
}
