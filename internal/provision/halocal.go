package provision

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hanode"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

// The core plan of an HA pair is replicated: it names the addresses of the
// node it was planned on (the transit address, the BGP update sources), and
// each node runs it with its own. This is the network model's identity
// (internal/network/ha.go) for the core plan, with the same swap
// (hanode.Node.Own): validation, rendering and the host network plan all
// see the localized plan; what a deployment stores stays as it was planned.
// A single node (no node.yaml) is unchanged.

// haNode is this host's HA identity (nil on a single node).
func haNode() (*hanode.Node, error) { return hanode.LoadOrNil(haNodePath) }

// localizeSite gives s this node's own addresses where it holds the peer's:
// the transit address (its prefix length kept) and the BGP update sources.
// s must be a clone the caller owns.
func localizeSite(s *core.Site, n *hanode.Node) {
	if n == nil {
		return
	}
	if l3 := s.Network.L3; l3 != nil {
		if p, err := netip.ParsePrefix(strings.TrimSpace(l3.TransitAddress)); err == nil {
			l3.TransitAddress = netip.PrefixFrom(n.Own(p.Addr()), p.Bits()).String()
		}
	}
	for _, nb := range bgpNeighbors(s) {
		if a, err := netip.ParseAddr(strings.TrimSpace(nb.UpdateSource)); err == nil {
			nb.UpdateSource = n.Own(a).String()
		}
	}
}

// localizeOwned is what earlier deployments added to the network model, as
// this node has it (an address added to an interface the model already
// had may be the peer's transit address).
func localizeOwned(o NetOwned, n *hanode.Node) NetOwned {
	if n == nil || len(o.Addresses) == 0 {
		return o
	}
	o.Addresses = slices.Clone(o.Addresses)
	for i, b := range o.Addresses {
		if p, err := netip.ParsePrefix(b.Address); err == nil {
			o.Addresses[i].Address = netip.PrefixFrom(n.Own(p.Addr()), p.Bits()).String()
		}
	}
	return o
}

// localHost is h as the validation of a localized routed plan sees it: the
// node's own loopback counts as an address of this host. The HA network
// rendering always puts it there (on the interface that holds the peer's
// in the model, else on network.HALoopbackInterface, whenever OSPF is on,
// which a routed plan turns on), but a standby gets its host network only
// after the plan's files are written, so a joining node b may not have it
// yet. h is not changed.
func localHost(h core.HostFacts, s core.Site, n *hanode.Node) core.HostFacts {
	if n == nil || s.Network.Mode != core.ModeL3 {
		return h
	}
	lo := netip.PrefixFrom(n.Loopback, 32)
	for _, hi := range h.Interfaces {
		for _, a := range hi.Addresses {
			if p, err := netip.ParsePrefix(a); err == nil && p.Addr() == n.Loopback {
				return h
			}
		}
	}
	out := h
	out.Interfaces = append(slices.Clone(h.Interfaces), core.HostIf{Name: network.HALoopbackInterface, Kind: network.KindDummy, Up: true,
		Addresses: []string{lo.String()}})
	return out
}

// haProblems are what a localized plan can't be on a node of an HA pair:
// another transit address than the node's own (both nodes would put it on
// the transit network), or the L2 plan (its addresses are host addresses,
// not floating ones: both nodes would hold them at once).
func haProblems(s core.Site, n *hanode.Node) []core.Problem {
	if n == nil {
		return nil
	}
	var out []core.Problem
	switch s.Network.Mode {
	case core.ModeL2:
		out = append(out, core.Problem{Field: "network.mode", Severity: core.SeverityError,
			Message: "This node is part of a high-availability pair, which needs the routed (L3) plan: in L2 the functions' addresses would be on both nodes at once."})
	case core.ModeL3:
		if l3 := s.Network.L3; l3 != nil {
			if p, err := netip.ParsePrefix(l3.TransitAddress); err == nil && p.Addr() != n.Transit {
				out = append(out, core.Problem{Field: "network.l3.transit_address", Severity: core.SeverityError,
					Message: fmt.Sprintf("On a node of a high-availability pair the transit address is the node's own (%s here, %s on the peer; node.yaml): %s is neither node's. Dissolve the pair to change the pair's addresses.", n.Transit, n.Peer.Transit, p.Addr())})
			}
		}
	}
	return out
}
