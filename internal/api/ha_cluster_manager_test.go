package api

import (
	"testing"

	"github.com/Easy5GCore/EasyCore-HA/ownerclaim"
)

// The EasyManager pair's nodes come from the owner record's nodes[]: none for
// a single EasyManager, two (a then b) for a pair, with role and health
// unknown (the record carries neither), the management address the URL's host.
func TestManagerNodes(t *testing.T) {
	if got := managerNodes(nil); got != nil {
		t.Fatalf("no nodes: %v", got)
	}
	one := []ownerclaim.OwnerNode{{URL: "https://198.51.100.40", Fingerprint: "AA"}}
	if got := managerNodes(one); got != nil {
		t.Fatalf("one node is the single EasyManager: %v", got)
	}
	two := []ownerclaim.OwnerNode{
		{Name: "MGR-A", URL: "https://198.51.100.40:8443", Fingerprint: "AA"},
		{URL: "https://198.51.100.41", Fingerprint: "BB"},
		{Name: "extra", URL: "https://198.51.100.42", Fingerprint: "CC"},
	}
	got := managerNodes(two)
	if len(got) != 2 {
		t.Fatalf("two nodes (the first two): %v", got)
	}
	if got[0].ID != "a" || got[0].Name != "MGR-A" || got[0].Management != "198.51.100.40" || got[0].URL != "https://198.51.100.40:8443" {
		t.Errorf("node a: %+v", got[0])
	}
	if got[1].ID != "b" || got[1].Name != "Node B" || got[1].Management != "198.51.100.41" {
		t.Errorf("node b: %+v", got[1])
	}
	for _, n := range got {
		if n.Role != "unknown" || n.Health != "unknown" {
			t.Errorf("the core cannot tell role or health: %+v", n)
		}
	}
}
