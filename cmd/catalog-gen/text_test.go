package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestRSTText(t *testing.T) {
	c := &rstConv{}
	got := c.Text([]string{
		"This sets ``max-cache-size`` (see :ref:`cache_settings`) to a",
		"value; :rfc:`8198` explains *why*.",
		"",
		"   - ``yes`` turns it on",
		"   - ``no`` turns it off",
		"",
		".. note::",
		"",
		"   Only for **recursive** servers.",
	})
	want := "This sets max-cache-size (see cache settings) to a value; RFC 8198 explains why.\n\n" +
		"• yes turns it on\n• no turns it off\n\nNote: Only for recursive servers."
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestPromGrammar(t *testing.T) {
	nodes := promGrammar(strings.Split(`# How often to scrape.
[ scrape_interval: <duration> | default = 1m ]

# The job name.
job_name: <job_name>

static_configs:
  [ - <static_config> ... ]

labels:
  [ <labelname>: <labelvalue> ... ]

# Which DNS query. One of SRV, A, AAAA, MX or NS.
[ type: <string> | default = 'SRV' ]`, "\n"))
	byKey := map[string]*promNode{}
	for _, n := range nodes {
		byKey[n.key] = n
	}
	if n := byKey["scrape_interval"]; n == nil || n.typ != "<duration>" || n.def != "1m" || n.doc[0] != "How often to scrape." {
		t.Errorf("scrape_interval = %+v", n)
	}
	if n := byKey["job_name"]; n == nil || !n.required {
		t.Errorf("job_name = %+v", n)
	}
	if n := byKey["static_configs"]; n == nil || !n.list || n.ref != "static_config" {
		t.Errorf("static_configs = %+v", n)
	}
	if n := byKey["labels"]; n == nil || !n.mapping {
		t.Errorf("labels = %+v", n)
	}
	if n := byKey["type"]; n == nil || n.def != "SRV" || !reflect.DeepEqual(promEnum(strings.Join(n.doc, " ")), []string{"SRV", "A", "AAAA", "MX", "NS"}) {
		t.Errorf("type = %+v", n)
	}
}

func TestGrafanaEnums(t *testing.T) {
	for text, want := range map[string][]string{
		`Either "debug", "info", "warn", "error". Default is "info"`: {"debug", "info", "warn", "error"},
		"Protocol (http, https, h2, socket, socket_h2)":              {"http", "https", "h2", "socket", "socket_h2"},
		"http, https, h2, socket or socket_h2":                       {"http", "https", "h2", "socket", "socket_h2"},
		"The port to bind to, defaults to 3000.":                     nil,
	} {
		if got := gfEnum(text); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
}

func TestApplyPatchAndFlagChanges(t *testing.T) {
	files := map[string]string{"main.go": "package main\n\nvar foo = app.Flag(\"no-lockfile\", \"Do not create a lockfile.\").Bool()\n"}
	patch := `--- a/main.go
+++ b/main.go
@@ -1,3 +1,3 @@
 package main
 
-var foo = app.Flag("no-lockfile", "Do not create a lockfile.").Bool()
+var foo = app.Flag("use-lockfile", "Create a lockfile.").Default("false").Bool()
`
	if err := applyPatch(files, patch); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(files["main.go"], `Flag("use-lockfile"`) {
		t.Errorf("patched:\n%s", files["main.go"])
	}
	changes, removed := debianFlagChanges(patch)
	if c := changes["use-lockfile"]; !c.added || c.help != "Create a lockfile." || c.def != "false" {
		t.Errorf("changes = %+v", changes)
	}
	if !reflect.DeepEqual(removed, []string{"no-lockfile"}) {
		t.Errorf("removed = %v", removed)
	}
	fl, _ := goFlags(files)
	if len(fl) != 1 || fl[0].name != "use-lockfile" || !fl[0].bool || fl[0].def != "false" {
		t.Errorf("flags = %+v", fl)
	}
}
