package chronyconf

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/catalog"
)

func chronyCatalog(t *testing.T) []catalog.Entry {
	t.Helper()
	cat, err := catalog.Default()
	if err != nil {
		t.Fatal(err)
	}
	p := cat.Project(catalog.Chrony)
	if p == nil {
		t.Fatal("no chrony catalog")
	}
	return p.Entries
}

// The table and chrony.conf(5) agree: every directive the manual of the
// installed chrony documents is in the table and the other way round, and
// so is every option, driver, driver option and mode.
func TestTableMatchesTheManual(t *testing.T) {
	entries := chronyCatalog(t)
	documented := map[string]catalog.Entry{}
	for _, e := range entries {
		documented[e.Name] = e
	}
	for _, d := range Directives() {
		if d.Alias != "" || d.Obsolete != "" {
			continue
		}
		if _, ok := documented[d.Name]; !ok {
			t.Errorf("%s is in the table but not in chrony.conf(5)", d.Name)
		}
	}
	for _, e := range entries {
		d, ok := Lookup(e.Name)
		if !ok {
			t.Errorf("chrony.conf(5) documents %s, the table lacks it", e.Name)
			continue
		}
		if d.Group != e.Group {
			t.Errorf("%s: group %q, the manual's is %q", e.Name, d.Group, e.Group)
		}
		for _, o := range e.Options {
			switch {
			case d.Name == "refclock" && strings.ToUpper(o.Name) == o.Name:
				drv, ok := d.Driver(o.Name)
				if !ok {
					t.Errorf("refclock: driver %s missing", o.Name)
					continue
				}
				for _, s := range o.Sub {
					if !slices.ContainsFunc(drv.Options, func(x OptionSpec) bool { return x.Name == s.Name }) {
						t.Errorf("refclock %s: option %s missing", o.Name, s.Name)
					}
				}
				if len(drv.Options) != len(o.Sub) {
					t.Errorf("refclock %s: %d options, the manual has %d", o.Name, len(drv.Options), len(o.Sub))
				}
			case d.Name == "authselectmode" || d.Name == "leapsecmode":
				if !slices.Contains(d.Forms[0][0].Values, o.Name) {
					t.Errorf("%s: mode %s missing", d.Name, o.Name)
				}
			default:
				spec, ok := d.Option(o.Name)
				if !ok {
					t.Errorf("%s: option %s missing", d.Name, o.Name)
					continue
				}
				if (spec.Value == nil) != (o.Arg == "") {
					t.Errorf("%s %s: flag/value mismatch (manual: %q)", d.Name, o.Name, o.Arg)
				}
			}
		}
	}
	// Every option of the table is documented, on the directive or the one
	// its docs come from.
	for _, d := range Directives() {
		if d.Alias != "" || d.Obsolete != "" {
			continue
		}
		for _, o := range d.Options {
			docs := documented[d.Name].Options
			if d.DocsFrom != "" {
				docs = append(slices.Clone(docs), documented[d.DocsFrom].Options...)
			}
			syntax := documented[d.Name].Description[strings.LastIndex(documented[d.Name].Description, "Syntax: "):]
			if !slices.ContainsFunc(docs, func(x catalog.Option) bool { return x.Name == o.Name }) && !strings.Contains(syntax, "["+o.Name+" ") {
				t.Errorf("%s: option %s is not documented", d.Name, o.Name)
			}
		}
	}
}

// Ubuntu's chrony.conf parses and renders back as written.
func TestRoundTrip(t *testing.T) {
	for _, l := range []string{
		"confdir /etc/chrony/conf.d",
		"pool ntp.ubuntu.com iburst maxsources 4",
		"pool 1.ntp.ubuntu.com iburst maxsources 1 nts prefer",
		"server 192.0.2.10 iburst minpoll 4 maxpoll 6 xleave extfield F323 extfield F324",
		"sourcedir /run/chrony-dhcp",
		"sourcedir /etc/chrony/sources.d",
		"keyfile /etc/chrony/chrony.keys",
		"driftfile /var/lib/chrony/chrony.drift",
		"driftfile /var/lib/chrony/chrony.drift interval 3600",
		"ntsdumpdir /var/lib/chrony",
		"logdir /var/log/chrony",
		"maxupdateskew 100.0",
		"rtcsync",
		"makestep 1 3",
		"leapsectz right/UTC",
		"log tracking measurements statistics",
		"allow",
		"allow all",
		"allow 192.0.2.0/24",
		"deny all 192.0.2.0/25",
		"allow 10/8",
		"local stratum 10 orphan distance 0.1",
		"ratelimit interval 3 burst 8 leak 2 kod 1",
		"refclock PHC /dev/ptp0:extpps:pin=1 width 0.2 poll 2",
		"refclock SHM 0:perm=0644 refid GPS",
		"refclock SOCK /run/chrony.ttyS0.sock refid NMEA noselect",
		"initstepslew 30 192.0.2.1 192.0.2.2",
		"initstepslew 30",
		"ntstrustedcerts /etc/ssl/certs",
		"ntstrustedcerts 1 /etc/chrony/nts-bootstrap-ubuntu.crt",
		"tempcomp /sys/class/hwmon/hwmon0/temp2_input 30 26000 0.0 0.000183 0.0",
		"tempcomp /sys/class/hwmon/hwmon0/temp2_input 30 /etc/chrony/chrony.tempcomp",
		"smoothtime 400 0.001 leaponly",
		"broadcast 30 192.0.2.255 123",
		"hwtimestamp * rxfilter ntp",
		"opencommands",
		"opencommands tracking sources clients",
		"ntsaeads 30 15",
		"bindcmdaddress /run/chrony/chronyd.sock",
		"bindcmdaddress 127.0.0.1",
		"mailonchange root@localhost 0.5",
	} {
		p, err := Parse(l)
		if err != nil {
			t.Errorf("%q: %v", l, err)
			continue
		}
		if errs := Validate(p); len(errs) > 0 {
			t.Errorf("%q: %v", l, errs)
		}
		got, err := Render(p)
		if err != nil || got != l {
			t.Errorf("%q rendered as %q (%v)", l, got, err)
		}
	}
	p, _ := Parse("ntstrustedcerts 1 /etc/ssl/certs")
	if p.Args[0] != "1" || p.Args[1] != "/etc/ssl/certs" {
		t.Errorf("ntstrustedcerts set-ID: %q", p.Args)
	}
	p, _ = Parse("tempcomp /sys/class/hwmon/hwmon0/temp2_input 30 /etc/chrony/x")
	if p.Form != 1 {
		t.Errorf("tempcomp with a points file: form %d", p.Form)
	}
}

// Lines EasyOpen5GS refuses to write: unknown directives and options,
// values out of chronyd's ranges, paths outside chrony's own places.
func TestRefused(t *testing.T) {
	for _, l := range []string{
		"include /etc/shadow",
		"include /etc/chrony/../shadow",
		"include /etc/*/x.conf",
		"confdir /tmp",
		"sourcedir /home/x",
		"keyfile /etc/shadow",
		"keyfile /etc/chrony/keys/../../shadow",
		"driftfile /tmp/drift",
		"logdir /tmp",
		"dumpdir /",
		"ntsserverkey /etc/ssl/private/x.key",
		"ntsservercert /etc/chrony/x.crt",
		"pidfile /",
		"pidfile /tmp/x.pid",
		"bindcmdaddress /",
		"bindcmdaddress /tmp/chronyd.sock",
		"user root",
		"refclock PPS /etc/passwd",
		"refclock SOCK /tmp/x.sock",
		"refclock XYZ 0",
		"refclock SHM 0:perm=0777",
		"rtcdevice /dev/sda",
		"hwclockfile /etc/passwd",
		"server time.example.net minpoll 99",
		"server time.example.net bogus",
		"server time.example.net minpoll",
		"server -bad-",
		"server time.example.net iburst iburst",
		"peer 192.0.2.1 iburst",
		"pool pool.ntp.org maxsources 0",
		"local stratum 16",
		"dscp 64",
		"port 70000",
		"allow 300.1.2.3",
		"allow 192.0.2.0/33",
		"makestep one 3",
		"makestep 1",
		"leapsectz ../../etc/passwd",
		"mailonchange 'x;rm' 1",
		"commandkey 1",
		"frobnicate yes",
		"log nothing",
		"rtcsync now",
		"leapsecmode jump",
	} {
		if err := Check(l); err == nil {
			t.Errorf("%q passed", l)
		}
	}
}

func ubuntu() map[string]string {
	return map[string]string{
		MainFile: `# Welcome to the chrony configuration file.
confdir /etc/chrony/conf.d

# Use Debian vendor zone.
#pool 2.debian.pool.ntp.org iburst

sourcedir /run/chrony-dhcp
sourcedir /etc/chrony/sources.d

keyfile /etc/chrony/chrony.keys
driftfile /var/lib/chrony/chrony.drift
ntsdumpdir /var/lib/chrony
#log tracking measurements statistics
logdir /var/log/chrony
maxupdateskew 100.0
rtcsync
makestep 1 3
leapsectz right/UTC
`,
		"/etc/chrony/conf.d/ubuntu-nts.conf":             "ntstrustedcerts /etc/chrony/nts-bootstrap-ubuntu.crt\n",
		"/etc/chrony/conf.d/easyopen5gs.conf":            "# Managed\nallow 192.0.2.0/24\nmakestep 0.1 -1\nbindaddress 192.0.2.5\n",
		"/etc/chrony/conf.d/easyopen5gs-ntp.conf":        "allow\nlog tracking\n",
		"/etc/chrony/sources.d/ubuntu-ntp-pools.sources": "pool 1.ntp.ubuntu.com iburst maxsources 1 nts prefer\n",
		"/etc/chrony/sources.d/easyopen5gs.sources":      "server 198.51.100.1 iburst\nrtcsync\nserver 198.51.100.2",
	}
}

// chronyd's reading order: conf.d where chrony.conf's confdir is (by file
// name), the .sources files last; the last line of a setting counts.
func TestReadOrder(t *testing.T) {
	cfg := Read(ubuntu())
	var order []string
	for _, e := range cfg.Entries {
		if e.Read {
			order = append(order, e.File[strings.LastIndex(e.File, "/")+1:]+":"+e.Parsed.Directive)
		}
	}
	want := []string{"chrony.conf:confdir", "easyopen5gs-ntp.conf:allow", "easyopen5gs-ntp.conf:log",
		"easyopen5gs.conf:allow", "easyopen5gs.conf:makestep", "easyopen5gs.conf:bindaddress",
		"ubuntu-nts.conf:ntstrustedcerts", "chrony.conf:sourcedir", "chrony.conf:sourcedir", "chrony.conf:keyfile",
		"chrony.conf:driftfile", "chrony.conf:ntsdumpdir", "chrony.conf:logdir", "chrony.conf:maxupdateskew",
		"chrony.conf:rtcsync", "chrony.conf:makestep", "chrony.conf:leapsectz",
		"easyopen5gs.sources:server", "ubuntu-ntp-pools.sources:pool"}
	if !slices.Equal(order, want) {
		t.Fatalf("reading order\n got %q\nwant %q", order, want)
	}
	find := func(file, text string) ConfEntry {
		for _, e := range cfg.Entries {
			if strings.HasSuffix(e.File, file) && e.Text == text {
				return e
			}
		}
		t.Fatalf("no %s %q", file, text)
		return ConfEntry{}
	}
	// makestep in conf.d is overridden by chrony.conf's, read after it.
	ms := find("easyopen5gs.conf", "makestep 0.1 -1")
	if ms.Effective || ms.OverriddenBy == nil || ms.OverriddenBy.File != MainFile {
		t.Errorf("makestep in conf.d: %+v", ms)
	}
	if e := find("chrony.conf", "makestep 1 3"); !e.Effective {
		t.Errorf("chrony.conf's makestep should count: %+v", e)
	}
	// Rules and flags add up.
	if !find("easyopen5gs-ntp.conf", "allow").Effective || !find("easyopen5gs.conf", "allow 192.0.2.0/24").Effective {
		t.Error("allow lines add up")
	}
	// A commented-out directive is listed, disabled; prose is not.
	if e := find("chrony.conf", "log tracking measurements statistics"); e.Enabled || e.Read {
		t.Errorf("commented-out log: %+v", e)
	}
	for _, e := range cfg.Entries {
		if strings.Contains(e.Text, "Welcome") || strings.Contains(e.Text, "vendor zone") {
			t.Errorf("prose listed: %+v", e)
		}
	}
	// .sources files: other directives and an unterminated last line are
	// skipped by chronyd.
	if e := find("easyopen5gs.sources", "rtcsync"); e.Error == "" || e.Read {
		t.Errorf("rtcsync in a .sources file: %+v", e)
	}
	if e := find("easyopen5gs.sources", "server 198.51.100.2"); e.Error == "" || e.Read {
		t.Errorf("unterminated last line: %+v", e)
	}
	if !slices.Contains(cfg.External, "/run/chrony-dhcp") {
		t.Errorf("external: %q", cfg.External)
	}
}

func TestBindAddressPerFamily(t *testing.T) {
	cfg := Read(map[string]string{MainFile: "bindaddress 192.0.2.1\nbindaddress 2001:db8::1\nbindaddress 192.0.2.2\n"})
	eff := 0
	for _, e := range cfg.Entries {
		if e.Effective {
			eff++
		}
	}
	if eff != 2 || cfg.Entries[0].Effective || !cfg.Entries[1].Effective || !cfg.Entries[2].Effective {
		t.Errorf("bindaddress: %+v", cfg.Entries)
	}
}

func TestApply(t *testing.T) {
	files := ubuntu()
	// A new server goes to EasyOpen5GS's .sources file.
	srv := Line{Directive: "server", Args: []string{"time.example.net"}, Options: []Opt{{Name: "iburst"}, {Name: "minpoll", Value: "4"}}}
	out, err := Apply(files, []LineChange{{Op: OpAdd, Value: &srv}})
	if err != nil {
		t.Fatal(err)
	}
	if got := out[OwnSources]; !strings.Contains(got, "server 198.51.100.2\nserver time.example.net iburst minpoll 4\n") {
		t.Errorf("server added:\n%s", got)
	}
	// Adding a setting that is set edits the line that counts.
	ms := Line{Directive: "makestep", Args: []string{"0.5", "-1"}}
	out, err = Apply(files, []LineChange{{Op: OpAdd, Value: &ms}})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || !strings.Contains(out[MainFile], "\nmakestep 0.5 -1\n") || strings.Contains(out[MainFile], "makestep 1 3") {
		t.Errorf("makestep: %v", out)
	}
	// A new setting goes to EasyOpen5GS's conf.d file, created if needed.
	delete(files, OwnConf)
	ls := Line{Directive: "local", Args: []string{}, Options: []Opt{{Name: "stratum", Value: "10"}, {Name: "orphan"}}}
	out, err = Apply(files, []LineChange{{Op: OpAdd, Value: &ls}})
	if err != nil {
		t.Fatal(err)
	}
	if out[OwnConf] != OwnHeader+"local stratum 10 orphan\n" {
		t.Errorf("new file: %q", out[OwnConf])
	}
	files = ubuntu()
	// Removing from Ubuntu's file comments the line out; from our own it goes.
	out, err = Apply(files, []LineChange{
		{Op: OpRemove, File: MainFile, Line: 16, Expect: "makestep 1 3"},
		{Op: OpRemove, File: OwnConf, Line: 2, Expect: "allow 192.0.2.0/24"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out[MainFile], "\n#makestep 1 3\n") || strings.Contains(out[OwnConf], "allow") {
		t.Errorf("remove:\n%s\n%s", out[MainFile], out[OwnConf])
	}
	// Enable a commented-out line; a line that moved is found by its text.
	out, err = Apply(files, []LineChange{{Op: OpEnable, File: MainFile, Line: 3, Expect: "log tracking measurements statistics"}})
	if err != nil || !strings.Contains(out[MainFile], "\nlog tracking measurements statistics\n") {
		t.Errorf("enable: %v\n%s", err, out[MainFile])
	}
	// A line that is gone is a conflict.
	_, err = Apply(files, []LineChange{{Op: OpRemove, File: MainFile, Line: 16, Expect: "makestep 9 9"}})
	if !errors.Is(err, ErrConflict) {
		t.Errorf("conflict: %v", err)
	}
	// An invalid line is refused with its field.
	bad := Line{Directive: "server", Args: []string{"time.example.net"}, Options: []Opt{{Name: "minpoll", Value: "99"}}}
	_, err = Apply(files, []LineChange{{Op: OpAdd, Value: &bad}})
	var ce *ChangeError
	if !errors.As(err, &ce) || ce.Errors[0].Field != "options.minpoll" {
		t.Errorf("invalid: %v", err)
	}
	// refclock never goes to a .sources file.
	rc := Line{Directive: "refclock", Args: []string{"PHC", "/dev/ptp0"}}
	out, err = Apply(files, []LineChange{{Op: OpAdd, Value: &rc}})
	if err != nil || !strings.Contains(out[OwnConf], "refclock PHC /dev/ptp0") {
		t.Errorf("refclock: %v %v", err, out)
	}
	if _, err := Apply(files, []LineChange{{Op: OpSet, File: OwnSources, Line: 1, Expect: "server 198.51.100.1 iburst", Value: &rc}}); err == nil {
		t.Error("refclock set into a .sources file")
	}
}
