package link

import (
	"slices"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

// L2 with an address per NF: no BGP, the UPF's own address is the next hop
// for every DNN's pool.
func TestCoreManifestUERoutingL2PerNF(t *testing.T) {
	h := testHost()
	s := core.Defaults(h)
	s.Identity.MCC, s.Identity.MNC = "001", "01"
	s.Network.Mode = core.ModeL2
	s.Network.L2 = &core.L2{PerNF: &core.L2PerNF{Interface: "ens18", Subnet: "198.51.100.0/24", Start: "198.51.100.30"}}
	s.DNNs = []core.DNN{{Name: "internet", Subnet: "10.45.0.0/24", MTU: 1400, NAT: true}, {Name: "ims", Subnet: "10.46.0.0/24", MTU: 1400}}
	core.Resolve(&s, h)
	m := BuildCoreManifest(ManifestInput{Site: s, Deployed: true, Host: h, Now: time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)})
	if m.Mode != core.ModeL2 || m.UERouting.AnnouncesBGP {
		t.Errorf("mode %q, announces_bgp %v", m.Mode, m.UERouting.AnnouncesBGP)
	}
	if want := s.Network.L2.PerNF.NFAddresses["upf"]; want == "" || m.UERouting.NextHop != want {
		t.Errorf("next_hop %q, want the UPF's %q", m.UERouting.NextHop, want)
	}
	if !slices.Equal(m.UERouting.Pools, []string{"10.45.0.0/24", "10.46.0.0/24"}) {
		t.Errorf("pools %v", m.UERouting.Pools)
	}
}

// L3 without BGP still lists the pools and the UPF's /32, and says it does
// not announce them.
func TestCoreManifestUERoutingL3NoBGP(t *testing.T) {
	s := TargetSite(testSite(), testManifest(t), DefaultPolicy)
	core.Normalize(&s)
	s.IMS.BGP = nil
	m := BuildCoreManifest(ManifestInput{Site: s, Deployed: true, Host: testHost(), Now: time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)})
	if m.UERouting.AnnouncesBGP || m.UERouting.NextHop == "" || len(m.UERouting.Pools) == 0 {
		t.Errorf("ue_routing %+v", m.UERouting)
	}
}
