package provision

import (
	"strings"
	"testing"

	"github.com/paulmataruso/easyopen5gs/internal/core"
	"github.com/paulmataruso/easyopen5gs/internal/network"
)

// The speed test's port is open on its gateway addresses to the UE pools
// only, and the firewall ruleset says so; off, nothing is opened.
func TestBindingsSpeedTest(t *testing.T) {
	h := labHost()
	s := siteL3(h)
	core.Normalize(&s)
	speed := func(s core.Site) []network.Binding {
		var out []network.Binding
		for _, b := range Bindings(s) {
			if strings.HasPrefix(b.UsedBy, "Speed test") {
				out = append(out, b)
			}
		}
		return out
	}
	s.SpeedTest = core.SpeedTest{Disabled: true}
	if got := speed(s); len(got) != 0 {
		t.Fatalf("off: %v", got)
	}
	s.SpeedTest = core.SpeedTest{}
	core.Normalize(&s)
	got := speed(s)
	if len(got) != 1 {
		t.Fatalf("on: %v", got)
	}
	gw := s.DNNs[0].Gateway
	if b := got[0]; b.Address != gw || b.Proto != "tcp" || b.Ports != "80" || b.From != network.FromUE {
		t.Errorf("binding %+v, want tcp/80 on %s from UEs", b, gw)
	}

	// The ruleset: from the UE pools of the plan, to the gateway only.
	m := network.Model{Firewall: network.DefaultFirewall()}
	pools := []string{}
	for _, p := range CorePools(s) {
		pools = append(pools, p.Subnet)
	}
	r := network.RenderFirewall(m, got, map[string][]string{"ue": pools})
	if !strings.Contains(r, "ip daddr "+gw+" ip saddr @ue_v4 tcp dport 80 accept") {
		t.Errorf("no rule for the speed test:\n%s", r)
	}
	if !strings.Contains(r, pools[0]) {
		t.Errorf("the UE pools are not in the @ue set:\n%s", r)
	}
}
