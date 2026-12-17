package provision

import (
	"context"
	"net/netip"
	"slices"

	"github.com/paulmataruso/easyopen5gs/internal/core"
	"github.com/paulmataruso/easyopen5gs/internal/network"
)

// CorePools are a plan's UE pools for the network pages: each DNN's
// subnet on ogstun, whether it is NATed and whether it is announced over
// BGP (to EasyIMS). A DNN marked Announce is announced only while BGP is on
// (core.AnnouncedPools).
func CorePools(s core.Site) []network.CorePool {
	s = s.Clone()
	core.Normalize(&s)
	announced := core.AnnouncedPools(s)
	out := []network.CorePool{}
	for _, d := range s.DNNs {
		if d.Subnet == "" {
			continue
		}
		subnet := d.Subnet
		if p, err := netip.ParsePrefix(d.Subnet); err == nil {
			subnet = p.Masked().String()
		}
		out = append(out, network.CorePool{DNN: d.Name, Subnet: subnet, Gateway: d.Gateway, Interface: core.TunInterface,
			NAT: d.NAT, Announced: slices.Contains(announced, subnet)})
	}
	return out
}

// CorePools are the UE pools of the plan in force (none before the first
// deployment), for the network service (network.Service.SetCorePools).
func (p *Provisioner) CorePools(ctx context.Context) []network.CorePool {
	st, _, err := p.load(ctx)
	if err != nil {
		p.log.Warn("core: UE pools: load the plan in force", "err", err)
		return nil
	}
	if st.Applied == nil || !st.Deployed {
		return nil
	}
	return CorePools(*st.Applied)
}
