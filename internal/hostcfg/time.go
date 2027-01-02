// Package hostcfg manages host settings EasyOpen5GS owns besides the network:
// time (chrony), hostname and timezone.
package hostcfg

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	"github.com/Easy5GCore/EasyOpen5GS/internal/chronyconf"
)

// TimeSettings is EasyOpen5GS's chrony configuration.
type TimeSettings struct {
	// UbuntuPools keeps Ubuntu's NTS pools as sources.
	UbuntuPools bool         `json:"ubuntu_pools"`
	Servers     []TimeServer `json:"servers"`
	// Allow lists networks that may use this host as their time server
	// (for example eNodeBs/gNodeBs). Empty: the host serves no one.
	Allow []string `json:"allow"`
	// LocalStratum keeps serving time while no source is reachable (0: off).
	LocalStratum int `json:"local_stratum" minimum:"0" maximum:"15"`
}

// TimeServer is one NTP source.
type TimeServer struct {
	Host   string `json:"host"`
	Pool   bool   `json:"pool" doc:"A DNS name for several servers"`
	NTS    bool   `json:"nts" doc:"Authenticate with Network Time Security"`
	Prefer bool   `json:"prefer"`
}

var hostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9\-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9\-]{0,61}[A-Za-z0-9])?)*$`)

// Validate checks the settings.
func (t TimeSettings) Validate() error {
	if !t.UbuntuPools && len(t.Servers) == 0 {
		return errors.New("add at least one time server, or keep Ubuntu's pools")
	}
	seen := map[string]bool{}
	for _, s := range t.Servers {
		h := strings.TrimSpace(s.Host)
		if _, err := netip.ParseAddr(h); err != nil && !hostRe.MatchString(h) {
			return fmt.Errorf("%q is not a hostname or IP address", s.Host)
		}
		if seen[h] {
			return fmt.Errorf("%s is listed twice", h)
		}
		seen[h] = true
	}
	for _, a := range t.Allow {
		if _, err := netip.ParsePrefix(a); err != nil {
			if _, err := netip.ParseAddr(a); err != nil {
				return fmt.Errorf("%q is not a network (CIDR) or address", a)
			}
		}
	}
	if t.LocalStratum < 0 || t.LocalStratum > 15 {
		return errors.New("local stratum is 1-15, or 0 for off")
	}
	return nil
}

const header = "# Managed by EasyOpen5GS (Chrony → Time). Changes made here are shown in the GUI.\n"

// Render returns chrony's sources.d and conf.d files.
func (t TimeSettings) Render() (sources, conf string) {
	var b strings.Builder
	b.WriteString(header)
	for _, s := range t.Servers {
		kind := "server"
		opts := " iburst"
		if s.Pool {
			kind = "pool"
			opts += " maxsources 4"
		}
		if s.NTS {
			opts += " nts"
		}
		if s.Prefer {
			opts += " prefer"
		}
		fmt.Fprintf(&b, "%s %s%s\n", kind, strings.TrimSpace(s.Host), opts)
	}
	sources = b.String()
	b.Reset()
	b.WriteString(header)
	for _, a := range t.Allow {
		fmt.Fprintf(&b, "allow %s\n", a)
	}
	if t.LocalStratum > 0 {
		fmt.Fprintf(&b, "local stratum %d\n", t.LocalStratum)
	}
	conf = b.String()
	return sources, conf
}

// ParseTime reads the settings back from EasyOpen5GS's files: the server
// and pool lines, the allow lines that name one network, the local line.
// Other lines (the Chrony page's) are not the Time view's.
func ParseTime(sources, conf string, ubuntuPools bool) TimeSettings {
	t := TimeSettings{UbuntuPools: ubuntuPools, Servers: []TimeServer{}, Allow: []string{}}
	for _, l := range strings.Split(sources, "\n") {
		p, ok := timeLine(l)
		if !ok || (p.Directive != "server" && p.Directive != "pool") {
			continue
		}
		t.Servers = append(t.Servers, TimeServer{Host: p.Args[0], Pool: p.Directive == "pool", NTS: hasOpt(p, "nts"), Prefer: hasOpt(p, "prefer")})
	}
	for _, l := range strings.Split(conf, "\n") {
		p, ok := timeLine(l)
		switch {
		case !ok:
		case allowNet(p) != "":
			t.Allow = append(t.Allow, allowNet(p))
		case p.Directive == "local":
			t.LocalStratum = localStratum(p)
		}
	}
	return t
}

// Merge applies the settings to EasyOpen5GS's live chrony files (the Chrony
// page edits them too): the lines the Time view shows change in place, with
// the options it does not show kept (minpoll, maxsources, orphan...); the
// ones taken out go; new ones are appended. Every other line stays.
func (t TimeSettings) Merge(oldSources, oldConf string) (sources, conf string) {
	newSources, newConf := t.Render()
	if strings.TrimSpace(oldSources) == "" {
		sources = newSources
	} else {
		want := map[string]TimeServer{}
		for _, s := range t.Servers {
			want[strings.TrimSpace(s.Host)] = s
		}
		seen := map[string]bool{}
		var out []string
		for _, l := range lines(oldSources) {
			p, ok := timeLine(l)
			if !ok || (p.Directive != "server" && p.Directive != "pool") {
				out = append(out, l)
				continue
			}
			s, keep := want[p.Args[0]]
			if !keep || seen[p.Args[0]] {
				continue
			}
			seen[p.Args[0]] = true
			p.Directive = map[bool]string{true: "pool", false: "server"}[s.Pool]
			p = setFlag(p, "nts", s.NTS)
			p = setFlag(p, "prefer", s.Prefer)
			if r, err := chronyconf.Render(p); err == nil {
				l = r
			}
			out = append(out, l)
		}
		for _, l := range lines(newSources) {
			if p, ok := timeLine(l); ok && !seen[p.Args[0]] {
				out = append(out, l)
			}
		}
		sources = strings.Join(out, "\n") + "\n"
	}
	if strings.TrimSpace(oldConf) == "" {
		return sources, newConf
	}
	want := map[string]bool{}
	for _, a := range t.Allow {
		want[strings.TrimSpace(a)] = true
	}
	seen := map[string]bool{}
	local := false
	var out []string
	for _, l := range lines(oldConf) {
		p, ok := timeLine(l)
		switch {
		case !ok:
			out = append(out, l)
		case allowNet(p) != "":
			n := allowNet(p)
			if want[n] && !seen[n] {
				seen[n] = true
				out = append(out, l)
			}
		case p.Directive == "local":
			if t.LocalStratum <= 0 || local {
				continue
			}
			local = true
			p = setOpt(p, "stratum", strconv.Itoa(t.LocalStratum))
			if r, err := chronyconf.Render(p); err == nil {
				l = r
			}
			out = append(out, l)
		default:
			out = append(out, l)
		}
	}
	for _, a := range t.Allow {
		if a = strings.TrimSpace(a); !seen[a] {
			seen[a] = true
			out = append(out, "allow "+a)
		}
	}
	if t.LocalStratum > 0 && !local {
		out = append(out, fmt.Sprintf("local stratum %d", t.LocalStratum))
	}
	return sources, strings.Join(out, "\n") + "\n"
}

// lines splits a file into its lines (no final empty one).
func lines(s string) []string {
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// timeLine parses one line of EasyOpen5GS's chrony files (not a comment,
// a directive chronyd knows).
func timeLine(l string) (chronyconf.Line, bool) {
	f := strings.TrimSpace(l)
	if f == "" || strings.ContainsRune(chronyconf.CommentChars, rune(f[0])) {
		return chronyconf.Line{}, false
	}
	p, err := chronyconf.Parse(f)
	if err != nil {
		return chronyconf.Line{}, false
	}
	if (p.Directive == "server" || p.Directive == "pool") && len(p.Args) == 0 {
		return chronyconf.Line{}, false
	}
	return p, true
}

// allowNet is the network of an allow line that names exactly one (the
// Time view's); "" for every other line.
func allowNet(p chronyconf.Line) string {
	if p.Directive != "allow" || len(p.Args) != 2 || p.Args[0] != "" || p.Args[1] == "" || len(p.Options) > 0 {
		return ""
	}
	return p.Args[1]
}

// localStratum is the stratum of a local line (chrony's default is 10).
func localStratum(p chronyconf.Line) int {
	for _, o := range p.Options {
		if o.Name == "stratum" {
			n, _ := strconv.Atoi(o.Value)
			return n
		}
	}
	return 10
}

func hasOpt(p chronyconf.Line, name string) bool {
	for _, o := range p.Options {
		if o.Name == name {
			return true
		}
	}
	return false
}

// setFlag adds or removes a flag option.
func setFlag(p chronyconf.Line, name string, on bool) chronyconf.Line {
	has := hasOpt(p, name)
	switch {
	case on && !has:
		p.Options = append(p.Options, chronyconf.Opt{Name: name})
	case !on && has:
		var out []chronyconf.Opt
		for _, o := range p.Options {
			if o.Name != name {
				out = append(out, o)
			}
		}
		p.Options = out
	}
	return p
}

// setOpt sets an option's value, adding it first when missing.
func setOpt(p chronyconf.Line, name, value string) chronyconf.Line {
	for i, o := range p.Options {
		if o.Name == name {
			p.Options[i].Value = value
			return p
		}
	}
	p.Options = append([]chronyconf.Opt{{Name: name, Value: value}}, p.Options...)
	return p
}

// utcNames are the names the host uses for plain UTC.
var utcNames = map[string]bool{"": true, "utc": true, "etc/utc": true, "etc/uct": true, "uct": true, "etc/universal": true, "universal": true,
	"etc/zulu": true, "zulu": true, "etc/gmt": true, "gmt": true, "etc/gmt+0": true, "etc/gmt-0": true, "etc/gmt0": true, "etc/greenwich": true}

// IsUTC reports whether a zone name is plain UTC (or empty, which the host
// reports as UTC).
func IsUTC(zone string) bool { return utcNames[strings.ToLower(strings.TrimSpace(zone))] }

// SameZone reports whether two zone names give phones the same time: equal
// names, or both plain UTC under different names (UTC, Etc/UTC...).
func SameZone(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	return strings.EqualFold(a, b) || (IsUTC(a) && IsUTC(b))
}
