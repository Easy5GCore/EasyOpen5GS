package network

import (
	"context"
	"strings"
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
)

// A service listening on an address the change removes is warned about;
// one on a link the network model does not configure (the UPF's tunnel,
// where the speed test answers the UEs) is not: the change leaves that
// address alone. Seen live: a dissolve's single-node redeploy waited for
// Keep (and was rolled back) over the speed test on the UE gateway.
func TestRisksServiceOnUnmodelledLink(t *testing.T) {
	s := &Service{services: func(context.Context) Services {
		return Services{Bindings: []Binding{
			{Address: "198.51.100.1", UsedBy: "Speed test (LibreSpeed, UEs)", Proto: "tcp", Ports: "8080", From: FromUE},
			{Address: "192.0.2.40", UsedBy: "Open5GS AMF ngap", Proto: "sctp", Ports: "38412", From: FromAny},
		}}
	}}
	eth := Interface{Name: "ens19", Kind: KindEthernet, Enabled: true, Addresses: []string{"192.0.2.10/24"}}
	amf := Interface{Name: "dummy-amf", Kind: KindDummy, Enabled: true, Addresses: []string{"192.0.2.40/32"}}
	st := &agentapi.NetState{Links: []agentapi.NetLink{
		{Name: "ens19", Addresses: []agentapi.NetAddr{{CIDR: "192.0.2.10/24", Family: 4}}},
		{Name: "dummy-amf", Addresses: []agentapi.NetAddr{{CIDR: "192.0.2.40/32", Family: 4}}},
		{Name: "ogstun", Addresses: []agentapi.NetAddr{{CIDR: "198.51.100.1/24", Family: 4}}},
	}}
	old := Model{Interfaces: []Interface{eth, amf}}

	// Only the transit's MTU changes: no warning.
	m := Model{Interfaces: []Interface{eth, amf}}
	m.Interfaces[0].MTU = 9000
	if w := s.risks(context.Background(), st, old, m, Admin{}); len(w) != 0 {
		t.Fatalf("warnings for addresses the change keeps: %q", w)
	}

	// The AMF's dummy goes: its listener is warned about, the speed test
	// on the tunnel still is not.
	m = Model{Interfaces: []Interface{eth}}
	w := strings.Join(s.risks(context.Background(), st, old, m, Admin{}), "\n")
	if !strings.Contains(w, "AMF ngap listens on 192.0.2.40") {
		t.Fatalf("no warning for the removed AMF address: %q", w)
	}
	if strings.Contains(w, "Speed test") {
		t.Fatalf("the speed test on the tunnel is warned about: %q", w)
	}

	// A link the model configured before and drops now loses its address.
	st.Links = append(st.Links, agentapi.NetLink{Name: "dummy-st", Addresses: []agentapi.NetAddr{{CIDR: "198.51.100.9/32", Family: 4}}})
	old.Interfaces = append(old.Interfaces, Interface{Name: "dummy-st", Kind: KindDummy, Enabled: true, Addresses: []string{"198.51.100.9/32"}})
	s.services = func(context.Context) Services {
		return Services{Bindings: []Binding{{Address: "198.51.100.9", UsedBy: "iperf3 (UEs)", Proto: "tcp", Ports: "5201", From: FromUE}}}
	}
	if w := strings.Join(s.risks(context.Background(), st, old, Model{Interfaces: []Interface{eth, amf}}, Admin{}), "\n"); !strings.Contains(w, "iperf3 (UEs) listens on 198.51.100.9") {
		t.Fatalf("no warning for an address on a link the change drops: %q", w)
	}
}
