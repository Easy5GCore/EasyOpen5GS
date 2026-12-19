package hostcfg

import (
	"reflect"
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
