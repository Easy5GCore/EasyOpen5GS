package agent

import (
	"fmt"
	"os"
	"strings"

	"github.com/Easy5GCore/EasyOpen5GS/internal/chronyconf"
)

// chronyConfigFile reports whether p (absolute) is one of chrony's
// configuration files: chrony.conf, conf.d/*.conf, sources.d/*.sources.
func chronyConfigFile(p string) (rel string, ok bool) {
	rel, ok = strings.CutPrefix(p, chronyDir+"/")
	return rel, ok && chronyFileRe.MatchString(rel)
}

// lineSet are a file's lines, trimmed.
func lineSet(content string) map[string]bool {
	out := map[string]bool{}
	for _, l := range strings.Split(content, "\n") {
		out[strings.TrimSpace(l)] = true
	}
	return out
}

// checkChronyContent checks the lines a write of a chrony configuration
// file brings in (lines already in the file, cur, stay as they are: a hand
// edit is not the agent's to judge): each must be a directive chronyconf
// accepts, its paths within chrony's own places, an NTS certificate or
// key one EasyOpen5GS installed, and a .sources file may hold only server,
// pool and peer lines. chronyd starts as root: this keeps a write through
// the agent from pointing it at any other file.
func checkChronyContent(rel, content, cur string) error {
	old := lineSet(cur)
	sources := strings.HasSuffix(rel, ".sources")
	for i, raw := range strings.Split(content, "\n") {
		t := strings.TrimSpace(raw)
		if t == "" || strings.ContainsRune(chronyconf.CommentChars, rune(t[0])) || old[t] {
			continue
		}
		l, err := chronyconf.Parse(t)
		if err == nil {
			if errs := chronyconf.Validate(l); len(errs) > 0 {
				err = errs[0]
			}
		}
		if err == nil && sources {
			if d, _ := chronyconf.Lookup(l.Directive); !d.Sources {
				err = fmt.Errorf("a .sources file holds only server, pool and peer lines")
			}
		}
		if err == nil && (l.Directive == "ntsservercert" || l.Directive == "ntsserverkey") {
			if _, serr := os.Stat(l.Args[0]); serr != nil {
				err = fmt.Errorf("%s is not installed: add the NTS certificate on the Chrony page first", l.Args[0])
			}
		}
		if err != nil {
			return badReq{fmt.Errorf("%s line %d %q: %w", rel, i+1, t, err)}
		}
	}
	return nil
}
