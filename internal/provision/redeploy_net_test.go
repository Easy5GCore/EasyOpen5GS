package provision

import (
	"slices"
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

// TestCoreModelL2RedeployKeepsOwnedAddress: redeploying the same L2 plan
// (a restore does) keeps the N3 address an earlier deployment added, though
// the live host now has it.
func TestCoreModelL2RedeployKeepsOwnedAddress(t *testing.T) {
	h := labHost()
	s := siteL2(h)
	m1, owned, err := coreModel(labModel(), NetOwned{}, s, h)
	if err != nil {
		t.Fatal(err)
	}
	n3 := core.Binding{Interface: "eth0", Address: "198.51.100.234/24"}
	if !slices.Contains(owned.Addresses, n3) {
		t.Fatalf("first deployment does not own N3: %+v", owned)
	}
	// The host after the first deployment has the address.
	h2 := labHost()
	for i := range h2.Interfaces {
		if h2.Interfaces[i].Name == "eth0" {
			h2.Interfaces[i].Addresses = append(h2.Interfaces[i].Addresses, n3.Address)
		}
	}
	m2, owned2, err := coreModel(m1, owned, s, h2)
	if err != nil {
		t.Fatal(err)
	}
	f := findIf(&m2, "eth0")
	if f == nil || !slices.Contains(f.Addresses, n3.Address) {
		t.Fatalf("redeploy drops N3 from eth0: %+v", f)
	}
	if !slices.Contains(owned2.Addresses, n3) {
		t.Fatalf("redeploy no longer owns N3: %+v", owned2)
	}
	if len(h2.Interfaces) == 0 || !slices.Contains(h2.Interfaces[0].Addresses, n3.Address) && h2.Interfaces[0].Name == "eth0" {
		t.Fatalf("host facts were changed in place")
	}
}
