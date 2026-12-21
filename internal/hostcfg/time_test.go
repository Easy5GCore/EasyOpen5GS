package hostcfg

import (
	"reflect"
	"strings"
	"testing"
)

func TestTimeRoundTrip(t *testing.T) {
	in := TimeSettings{UbuntuPools: false, Servers: []TimeServer{{Host: "time.cloudflare.com", NTS: true, Prefer: true}, {Host: "pool.ntp.org", Pool: true}, {Host: "10.0.0.1"}},
		Allow: []string{"10.10.0.0/24"}, LocalStratum: 10}
	if err := in.Validate(); err != nil {
		t.Fatal(err)
	}
	s, c := in.Render()
	if want := header + "server time.cloudflare.com iburst nts prefer\npool pool.ntp.org iburst maxsources 4\nserver 10.0.0.1 iburst\n"; s != want {
		t.Fatalf("sources:\n%s", s)
	}
	got := ParseTime(s, c, false)
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("round trip: %+v", got)
	}
	for _, bad := range []TimeSettings{
		{},
		{Servers: []TimeServer{{Host: "bad host"}}},
		{UbuntuPools: true, Allow: []string{"not-a-net"}},
		{Servers: []TimeServer{{Host: "a.example"}, {Host: "a.example"}}},
	} {
		if bad.Validate() == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}

func TestSameZoneAndIsUTC(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"Etc/UTC", "UTC", true}, {"", "Etc/UTC", true}, {"Zulu", "UTC", true},
		{"America/Chicago", "america/chicago", true}, {"America/Chicago", "America/New_York", false}, {"UTC", "Europe/Paris", false},
	} {
		if SameZone(c.a, c.b) != c.same {
			t.Errorf("SameZone(%q,%q) != %v", c.a, c.b, c.same)
		}
	}
	if !IsUTC("Etc/UTC") || IsUTC("America/Chicago") {
		t.Error("IsUTC")
	}
}

// Saving the Time view keeps what the Chrony page added to the same files:
// options it doesn't show on the lines it shows, and every other line.
func TestMergeKeepsChronyPageLines(t *testing.T) {
	oldSources := header + "server 198.51.100.1 iburst minpoll 4 maxpoll 6\npool pool.example iburst maxsources 4 nts\npeer 192.0.2.9\n"
	oldConf := header + "allow 192.0.2.0/24\nallow all 198.18.0.0/15\nmaxdistance 16\nlocal stratum 10 orphan distance 2\nallow 203.0.113.0/24\n"
	ts := TimeSettings{
		Servers: []TimeServer{{Host: "198.51.100.1", Prefer: true, NTS: true}, {Host: "time.example"}},
		Allow:   []string{"203.0.113.0/24", "198.51.100.0/24"},
		// local: stratum 8, its other options kept.
		LocalStratum: 8,
	}
	src, conf := ts.Merge(oldSources, oldConf)
	wantSrc := header + "server 198.51.100.1 iburst minpoll 4 maxpoll 6 nts prefer\npeer 192.0.2.9\nserver time.example iburst\n"
	if src != wantSrc {
		t.Errorf("sources:\n%s\nwant\n%s", src, wantSrc)
	}
	wantConf := header + "allow all 198.18.0.0/15\nmaxdistance 16\nlocal stratum 8 orphan distance 2\nallow 203.0.113.0/24\nallow 198.51.100.0/24\n"
	if conf != wantConf {
		t.Errorf("conf:\n%s\nwant\n%s", conf, wantConf)
	}
	// Read back: what the view showed.
	got := ParseTime(src, conf, false)
	if len(got.Servers) != 2 || !got.Servers[0].NTS || !got.Servers[0].Prefer || got.LocalStratum != 8 || len(got.Allow) != 2 {
		t.Errorf("read back: %+v", got)
	}
	// Local off: the line goes; empty files: the plain rendering.
	ts.LocalStratum = 0
	if _, conf := ts.Merge(oldSources, oldConf); strings.Contains(conf, "local") {
		t.Errorf("local off:\n%s", conf)
	}
	s1, c1 := ts.Merge("", "")
	s2, c2 := ts.Render()
	if s1 != s2 || c1 != c2 {
		t.Error("empty files: not the rendering")
	}
	// A bare local means stratum 10.
	if ParseTime("", "local orphan\n", false).LocalStratum != 10 {
		t.Error("bare local")
	}
}
