package provision

import (
	"strings"
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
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

// The iperf3 server's ports are open (TCP and UDP) on its gateway addresses to
// the UE pools only; off, nothing is opened.
func TestBindingsIPerf(t *testing.T) {
	h := labHost()
	s := siteL3(h)
	core.Normalize(&s)
	iperf := func(s core.Site) []network.Binding {
		var out []network.Binding
		for _, b := range Bindings(s) {
			if strings.HasPrefix(b.UsedBy, "iperf3") {
				out = append(out, b)
			}
		}
		return out
	}
	if got := iperf(s); len(got) != 0 {
		t.Fatalf("off: %v", got)
	}
	s.IPerf = core.IPerf{Enabled: true}
	core.Normalize(&s)
	got := iperf(s)
	if len(got) != 2 {
		t.Fatalf("on: %v", got)
	}
	gw := s.DNNs[0].Gateway
	for _, b := range got {
		if b.Address != gw || b.Ports != "5201-5204" || b.From != network.FromUE || (b.Proto != "tcp" && b.Proto != "udp") {
			t.Errorf("binding %+v", b)
		}
	}
	m := network.Model{Firewall: network.DefaultFirewall()}
	var pools []string
	for _, p := range CorePools(s) {
		pools = append(pools, p.Subnet)
	}
	r := network.RenderFirewall(m, got, map[string][]string{"ue": pools})
	for _, proto := range []string{"tcp", "udp"} {
		if !strings.Contains(r, "ip daddr "+gw+" ip saddr @ue_v4 "+proto+" dport 5201-5204 accept") {
			t.Errorf("no %s rule:\n%s", proto, r)
		}
	}
}
