package provision

import (
	"slices"
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

// A draft saved before the EasyDNS handover still says local: read back, it
// carries the plan in force's EasyDNS fields, so deploying it from Core
// setup keeps the core's DNS on EasyDNS.
func TestDraftCarriesEasyDNSOfApplied(t *testing.T) {
	var draft core.Site
	draft.DNS.Clients = []string{"198.51.100.0/24"}
	applied := draft.Clone()
	applied.DNS.Clients = []string{"203.0.113.0/24"}
	applied.DNS.Mode, applied.DNS.Recursive = core.DNSModeEasyDNS, "192.0.2.31"
	applied.DNS.Servers = []string{"192.0.2.32", "192.0.2.33"}
	applied.DNS.BGP = []core.BGPNeighbor{{Address: "192.0.2.32", RemoteASN: 64513}}

	got := withEasyDNSOfApplied(stored{Site: draft, Applied: &applied, Saved: true}).Site
	if got.DNS.Mode != core.DNSModeEasyDNS || got.DNS.Recursive != "192.0.2.31" ||
		!slices.Equal(got.DNS.Servers, applied.DNS.Servers) || len(got.DNS.BGP) != 1 {
		t.Fatalf("draft DNS = %+v, want the plan in force's EasyDNS fields", got.DNS)
	}
	// The operator's own DNS settings stay the draft's.
	if !slices.Equal(got.DNS.Clients, []string{"198.51.100.0/24"}) {
		t.Fatalf("draft clients = %v, want the draft's own", got.DNS.Clients)
	}
	// A copy: the plan in force is not shared with the draft.
	got.DNS.Servers[0] = "x"
	if applied.DNS.Servers[0] != "192.0.2.32" {
		t.Fatal("the draft shares the plan in force's servers")
	}

	// A save never changes them: what was sent is replaced.
	sent := draft.Clone()
	sent.DNS.Mode, sent.DNS.Servers = core.DNSModeLocal, nil
	carryEasyDNS(&applied, &sent)
	if sent.DNS.Mode != core.DNSModeEasyDNS || len(sent.DNS.Servers) != 2 {
		t.Fatalf("saved DNS = %+v, want the plan in force's EasyDNS fields", sent.DNS)
	}

	// Before the first deployment there is nothing to carry.
	none := withEasyDNSOfApplied(stored{Site: draft, Saved: true}).Site
	if none.DNS.Mode != "" {
		t.Fatalf("undeployed draft mode = %q, want empty", none.DNS.Mode)
	}
}
