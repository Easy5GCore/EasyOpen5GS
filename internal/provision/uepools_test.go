package provision

import (
	"slices"
	"testing"

	"github.com/paulmataruso/easyopen5gs/internal/core"
	"github.com/paulmataruso/easyopen5gs/internal/network"
)

// The network pages show the core plan's pools, not the network model's
// UE pool routes (which stayed empty while three DNN pools were live and
// announced): each DNN's subnet, NAT and whether BGP announces it.
func TestCorePools(t *testing.T) {
	h := labHost()
	s := siteL3(h)
	// Without BGP nothing is announced, even a DNN marked Announce.
	s.DNNs[1].NAT, s.DNNs[1].Announce = false, true
	got := CorePools(s)
	want := []network.CorePool{
		{DNN: "internet", Subnet: "10.60.0.0/24", Gateway: "10.60.0.1", Interface: core.TunInterface, NAT: true},
		{DNN: "ims", Subnet: "10.61.0.0/24", Gateway: "10.61.0.1", Interface: core.TunInterface},
	}
	if len(got) != len(want) {
		t.Fatalf("pools %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("pool %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	// Linked to EasyIMS: BGP on, the IMS DNN added, and (as linking does)
	// every pool announced, each exactly as core.AnnouncedPools says.
	ims := core.IMSDefaults(s)
	ims.BGP.Address = "198.51.100.2"
	core.ApplyIMS(&s, ims)
	announced := core.AnnouncedPools(s)
	got = CorePools(s)
	if len(got) != 3 || len(announced) != 3 {
		t.Fatalf("pools %+v, announced %v", got, announced)
	}
	for _, p := range got {
		if !p.Announced || !slices.Contains(announced, p.Subnet) || p.Interface != core.TunInterface || p.Gateway == "" {
			t.Errorf("pool %+v (announced %v)", p, announced)
		}
	}
}
