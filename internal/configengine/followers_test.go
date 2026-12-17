package configengine

import (
	"slices"
	"strings"
	"testing"
)

func freeDiameterComponent(t *testing.T) Component {
	t.Helper()
	for _, c := range DefaultComponents() {
		if c.Name == "freediameter" {
			return c
		}
	}
	t.Fatal("no freediameter component")
	return Component{}
}

// A freeDiameter file change restarts only the NF that reads that file.
func TestFreeDiameterChangeRestartsItsNFOnly(t *testing.T) {
	c := freeDiameterComponent(t)
	got := c.withFollowers([]string{"/etc/freeDiameter/hss.conf"})
	if !slices.Equal(got.Units, []string{NFUnit("hss")}) || got.Apply != "restart" {
		t.Fatalf("hss.conf change: units %v, apply %s", got.Units, got.Apply)
	}
	if !strings.Contains(got.Disruptive, "HSS") {
		t.Fatalf("hss.conf change: disruptive %q", got.Disruptive)
	}
	got = c.withFollowers([]string{"/etc/freeDiameter/mme.conf", "/etc/freeDiameter/smf.conf"})
	if !slices.Equal(got.Units, []string{NFUnit("mme"), NFUnit("smf")}) {
		t.Fatalf("mme+smf change: units %v", got.Units)
	}
	if len(c.Units) != 0 {
		t.Fatal("withFollowers changed the component's own units")
	}
}

// Every NF has its own component, YAML-validated, restarting its unit.
func TestNFComponents(t *testing.T) {
	byName := map[string]Component{}
	for _, c := range DefaultComponents() {
		byName[c.Name] = c
	}
	for _, nf := range NFs() {
		c, ok := byName[nf.Name]
		if !ok {
			t.Fatalf("no component for %s", nf.Name)
		}
		if c.Root != Open5GSConfDir || c.Entry != nf.Name+".yaml" || c.Validator != "yaml" ||
			!slices.Equal(c.Units, []string{"open5gs-" + nf.Name + "d.service"}) || c.Apply != "restart" {
			t.Errorf("%s: %+v", nf.Name, c)
		}
		if !c.includes(nf.Name+".yaml") || c.includes("sepp1.yaml") {
			t.Errorf("%s: include %v", nf.Name, c.Include)
		}
	}
	if len(NFs()) != 16 {
		t.Errorf("%d NFs, want 16", len(NFs()))
	}
}

func TestFollowersOnceAndNotOwnUnits(t *testing.T) {
	c := Component{Name: "x", Units: []string{"a.service"}, Apply: "reload", Followers: []Follower{
		{Path: "/f1", Unit: "b.service", Why: "b reads f1."},
		{Path: "/f2", Unit: "b.service", Why: "b reads f2."},
		{Path: "/f2", Unit: "a.service", Why: "a is its own."},
	}}
	units, why := c.followers([]string{"/f1", "/f2"})
	if !slices.Equal(units, []string{"b.service"}) || why != "b reads f1. b reads f2." {
		t.Fatalf("followers: %v %q", units, why)
	}
	if got := c.withFollowers([]string{"/f1"}); got.Apply != "reload" || !slices.Equal(got.Units, []string{"a.service", "b.service"}) {
		t.Fatalf("withFollowers: %+v", got)
	}
	none := Component{Name: "y", Apply: "none", Followers: c.Followers}
	if got := none.withFollowers([]string{"/f1"}); got.Apply != "restart" || !slices.Equal(got.Units, []string{"b.service"}) {
		t.Fatalf("withFollowers of an apply-none component: %+v", got)
	}
}
