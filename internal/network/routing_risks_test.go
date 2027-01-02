package network

import (
	"strings"
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
)

// Announcing the management subnet is allowed (plan: "advertise only if
// you mean to") but warned about; other prefixes aren't (L12, live).
func TestRisksAnnounceManagementSubnet(t *testing.T) {
	admin := Admin{ServerAddr: "198.51.100.220", ClientAddr: "198.51.100.10"}
	st := &agentapi.NetState{}
	cases := []struct {
		name   string
		adv    Advertised
		expect bool
	}{
		{"custom mgmt subnet", Advertised{Prefix: "198.51.100.0/24", Kind: AdvCustom, Via: []string{"bgp"}}, true},
		{"custom more-specific", Advertised{Prefix: "198.51.100.0/25", Kind: AdvCustom, Via: []string{"bgp"}}, true},
		{"interface subnet", Advertised{Prefix: "198.51.100.0/24", Kind: AdvInterfaceSubnet, Interface: "eth0", Via: []string{"bgp"}}, true},
		{"other subnet", Advertised{Prefix: "10.20.30.0/24", Kind: AdvInterfaceSubnet, Interface: "vlan30", Via: []string{"bgp"}}, false},
		{"custom elsewhere", Advertised{Prefix: "10.199.0.0/24", Kind: AdvCustom, Via: []string{"bgp"}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			old := routingFixtures()["bgp-only"]
			m := routingFixtures()["bgp-only"]
			m.Routing.Advertise = append(m.Routing.Advertise, c.adv)
			w := routingRisks(st, old, m, admin, nil, false)
			got := false
			for _, s := range w {
				if strings.Contains(s, "covers the management network") {
					got = true
				}
			}
			if got != c.expect {
				t.Fatalf("warning %v, want %v: %q", got, c.expect, w)
			}
			// Not repeated once it is applied.
			if w := routingRisks(st, m, m, admin, nil, false); strings.Contains(strings.Join(w, "\n"), "covers the management network") {
				t.Fatalf("warned again for an applied announcement: %q", w)
			}
		})
	}
}

// A brand-new BGP neighbor resets nothing; an existing one still warns.
func TestRisksNoResetForNewNeighbor(t *testing.T) {
	old := routingFixtures()["bgp-only"]
	m := routingFixtures()["bgp-only"]
	m.Routing.BGP.Neighbors = append(m.Routing.BGP.Neighbors, Neighbor{Address: "192.0.2.77", RemoteASN: 65099})
	impacts := []RoutingImpact{
		{Class: ImpactBGPResetMaybe, Target: "192.0.2.77", Text: "resets the BGP session with 192.0.2.77", Lines: []string{"router bgp > neighbor 192.0.2.77 remote-as 65099"}},
	}
	st := &agentapi.NetState{}
	if w := strings.Join(routingRisks(st, old, m, Admin{}, impacts, false), "\n"); strings.Contains(w, "resets the BGP session") {
		t.Fatalf("warned about a new neighbor: %s", w)
	}
	// Known to the committed model: warns.
	if w := strings.Join(routingRisks(st, m, m, Admin{}, impacts, false), "\n"); !strings.Contains(w, "resets the BGP session") {
		t.Fatalf("no warning for an existing neighbor: %s", w)
	}
	// Running in FRR though not in the committed model: warns.
	st.Routing.FRRConf = "router bgp 65001\n neighbor 192.0.2.77 remote-as 65098\n"
	if w := strings.Join(routingRisks(st, old, m, Admin{}, impacts, false), "\n"); !strings.Contains(w, "resets the BGP session") {
		t.Fatalf("no warning for a running neighbor: %s", w)
	}
}
