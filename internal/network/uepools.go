package network

import "context"

// UEPools are the UE address pools the operator declared: the UE pool
// routes, then the firewall's UE pools, each once, in that order.
func (m Model) UEPools() []string {
	out := []string{}
	seen := map[string]bool{}
	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, r := range m.Routes {
		if r.Purpose == PurposeUEPool {
			add(r.Destination)
		}
	}
	if m.Firewall != nil {
		for _, p := range m.Firewall.UEPools {
			add(p)
		}
	}
	return out
}

// UEPools reads the declared UE pools of the network in force.
func (s *Service) UEPools(ctx context.Context) ([]string, error) {
	st, err := s.agent.NetState(ctx)
	if err != nil {
		return nil, err
	}
	m, _, _, err := s.current(ctx, st)
	if err != nil {
		return nil, err
	}
	return m.UEPools(), nil
}

// CorePool is one UE address pool of the core plan in force: a data
// network's (DNN's) subnet, served by the UPF on this host. The network
// pages show them read-only; they are edited in the core plan (Data
// networks). They are not the model's UE pool routes, which route the pools
// of packet cores on other hosts.
type CorePool struct {
	DNN       string `json:"dnn" doc:"The data network (DNN, APN in 4G) the pool belongs to"`
	Subnet    string `json:"subnet" doc:"The UE pool in CIDR form: phones on this DNN get their addresses from it"`
	Gateway   string `json:"gateway" doc:"The pool's gateway address on the tunnel interface"`
	Interface string `json:"interface" doc:"The UPF's tunnel interface the pool is routed to (ogstun)"`
	NAT       bool   `json:"nat" doc:"Phones' traffic leaves with the egress interface's address (source NAT) instead of their own"`
	Announced bool   `json:"announced" doc:"Announced over BGP to the core's BGP neighbors (EasyIMS), so replies reach the phones by their own addresses; never into OSPF"`
}

// SetCorePools sets where the core plan's UE pools come from (the
// provisioner's plan in force).
func (s *Service) SetCorePools(f func(ctx context.Context) []CorePool) { s.corePools = f }

// CorePools are the UE pools of the core plan in force (none before the
// first deployment or without a source).
func (s *Service) CorePools(ctx context.Context) []CorePool {
	var out []CorePool
	if s.corePools != nil {
		out = s.corePools(ctx)
	}
	if out == nil {
		out = []CorePool{}
	}
	return out
}
