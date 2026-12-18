package provision

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/paulmataruso/easyopen5gs/internal/core"
	"github.com/paulmataruso/easyopen5gs/internal/network"
)

// NetOwned is what core deployments added to the host network model, so
// that a later deployment takes exactly that back out (and never an
// address or link the admin configured).
type NetOwned struct {
	// Interfaces were added to the model (the per-function dummies
	// dummy-<nf>, or eo5gs0 from an older version; a transit link the model
	// did not have).
	Interfaces []string `json:"interfaces,omitempty"`
	// Addresses were added to interfaces that were already there.
	Addresses []core.Binding `json:"addresses,omitempty"`
	// Transits were added to the routing section.
	Transits []string `json:"transits,omitempty"`
	// Advertise are the prefixes added to the advertisements.
	Advertise []string `json:"advertise,omitempty"`
	// Routing: the routing section was created; OSPF: OSPF was turned on.
	Routing bool `json:"routing,omitempty"`
	OSPF    bool `json:"ospf,omitempty"`
	// BGP: BGP was turned on; Neighbors were added to it.
	BGP       bool     `json:"bgp,omitempty"`
	Neighbors []string `json:"neighbors,omitempty"`
	// Source: the routing source address (set src) is the core's.
	Source bool `json:"source,omitempty"`
	// Notes are human sentences about this deployment's network changes
	// (hand-built dummies taken over); never stored.
	Notes []string `json:"-"`
}

func (o NetOwned) empty() bool {
	return len(o.Interfaces) == 0 && len(o.Addresses) == 0 && len(o.Transits) == 0 && len(o.Advertise) == 0 && !o.Routing && !o.OSPF &&
		!o.BGP && len(o.Neighbors) == 0 && !o.Source
}

// coreDesc marks the model entries a core deployment adds.
const coreDesc = "EasyOpen5GS core"

// stripCore removes from m what earlier deployments added (owned).
func stripCore(m network.Model, owned NetOwned) network.Model {
	m = cloneModel(m)
	m.Interfaces = slices.DeleteFunc(m.Interfaces, func(f network.Interface) bool { return slices.Contains(owned.Interfaces, f.Name) })
	for _, b := range owned.Addresses {
		if f := findIf(&m, b.Interface); f != nil {
			f.Addresses = slices.DeleteFunc(f.Addresses, func(a string) bool { return a == b.Address })
		}
	}
	if r := m.Routing; r != nil {
		r.Transits = slices.DeleteFunc(r.Transits, func(t network.Transit) bool { return slices.Contains(owned.Transits, t.Interface) })
		r.Advertise = slices.DeleteFunc(r.Advertise, func(a network.Advertised) bool { return slices.Contains(owned.Advertise, a.Prefix) })
		if owned.Source {
			r.SourceAddress = ""
		}
		if b := r.BGP; b != nil {
			b.Neighbors = slices.DeleteFunc(b.Neighbors, func(n network.Neighbor) bool { return slices.Contains(owned.Neighbors, n.Address) })
			if owned.BGP && len(b.Neighbors) == 0 {
				r.BGP = nil
			}
		}
		if owned.OSPF && !slices.ContainsFunc(r.Transits, func(t network.Transit) bool { return t.OSPF != nil }) {
			r.OSPF = nil
		}
		if owned.Routing && len(r.Transits) == 0 && len(r.Advertise) == 0 && r.BGP == nil && r.OSPF == nil {
			m.Routing = nil
		}
	}
	return m
}

// addCore adds the network intent of a site to m (which no longer holds
// what earlier deployments added) and reports what it added.
func addCore(m network.Model, in core.NetIntent, h core.HostFacts) (network.Model, NetOwned, error) {
	m = cloneModel(m)
	var owned NetOwned
	// ensureAddr puts addr on iface, adding the interface when the model
	// lacks it (a host link netplan never configured).
	ensureAddr := func(iface, addr string) error {
		f := findIf(&m, iface)
		if f == nil {
			hi, ok := hostIf(h, iface)
			if !ok {
				return fmt.Errorf("interface %s does not exist on this host", iface)
			}
			kind := network.KindEthernet
			if hi.Kind == network.KindVLAN || hi.Kind == network.KindBond || hi.Kind == network.KindBridge {
				kind = hi.Kind
			}
			m.Interfaces = append(m.Interfaces, network.Interface{Name: iface, Kind: kind, Enabled: true, MAC: hi.MAC,
				Description: coreDesc, Addresses: []string{addr}})
			if !slices.Contains(owned.Interfaces, iface) {
				owned.Interfaces = append(owned.Interfaces, iface)
			}
			return nil
		}
		if !f.Enabled {
			return fmt.Errorf("interface %s is disabled in the network settings", iface)
		}
		if slices.Contains(f.Addresses, addr) {
			return nil
		}
		f.Addresses = append(f.Addresses, addr)
		if !slices.Contains(owned.Interfaces, iface) {
			owned.Addresses = append(owned.Addresses, core.Binding{Interface: iface, Address: addr})
		}
		return nil
	}

	for _, b := range in.ExtraAddresses {
		if hasHostAddr(h, b) {
			continue // already on the host (the management address, say)
		}
		if err := ensureAddr(b.Interface, b.Address); err != nil {
			return m, owned, err
		}
	}

	// A hand-built dummy interface whose addresses are all core service /32s
	// is taken over: the core's per-function dummies replace it.
	taken := map[string]bool{}
	if len(in.Dummies) > 0 {
		all := in.Prefixes()
		var keep []network.Interface
		for _, f := range m.Interfaces {
			if f.Kind == network.KindDummy && len(f.Addresses) > 0 && !slices.ContainsFunc(f.Addresses, func(a string) bool { return !slices.Contains(all, a) }) {
				var moves []string
				for _, a := range f.Addresses {
					taken[a] = true
					moves = append(moves, a+" moves to "+dummyFor(in, a))
				}
				verb := "its "
				if len(moves) > 1 {
					verb = "its addresses: "
				}
				owned.Notes = append(owned.Notes, fmt.Sprintf("%s: taken over by the core; %s%s", f.Name, verb, strings.Join(moves, ", ")))
				continue
			}
			keep = append(keep, f)
		}
		m.Interfaces = keep
	}
	for _, d := range in.Dummies {
		if findIf(&m, d.Name) != nil {
			return m, owned, fmt.Errorf("interface %s is already configured in the network settings; remove it there first", d.Name)
		}
		m.Interfaces = append(m.Interfaces, network.Interface{Name: d.Name, Kind: network.KindDummy, Enabled: true,
			Description: coreDesc + " service address", Addresses: slices.Clone(d.Addresses)})
		owned.Interfaces = append(owned.Interfaces, d.Name)
	}

	if t := in.Transit; t != nil {
		if err := ensureAddr(t.Interface, t.Address); err != nil {
			return m, owned, err
		}
		if m.Routing == nil {
			m.Routing = &network.Routing{RouterID: t.RouterID, Transits: []network.Transit{}, Advertise: []network.Advertised{},
				Import: network.ImportPolicy{Preset: network.ImportAll, Accept: []string{}}}
			owned.Routing = true
		}
		r := m.Routing
		if r.RouterID == "" {
			r.RouterID = t.RouterID
		}
		if r.OSPF == nil {
			r.OSPF = &network.OSPF{}
			owned.OSPF = true
		}
		if !r.IsTransit(t.Interface) {
			link := &network.OSPFLink{Area: t.Area, Network: "broadcast", Hello: t.Hello, Dead: t.Dead, Auth: network.AuthNone,
				KeyID: 1, MTUIgnore: t.MTUIgnore, Priority: t.Priority}
			if t.Auth == core.AuthMD5 {
				link.Auth, link.Key = "md5", t.AuthKey
			}
			r.Transits = append(r.Transits, network.Transit{Interface: t.Interface, OSPF: link})
			owned.Transits = append(owned.Transits, t.Interface)
		}
	}

	if t := in.Transit; t != nil && t.SourceAddress != "" && m.Routing != nil && m.Routing.OSPF != nil {
		if m.Routing.SourceAddress == "" {
			m.Routing.SourceAddress = t.SourceAddress
			owned.Source = true
		}
	}

	if len(in.Advertise) > 0 {
		if m.Routing == nil {
			return m, owned, fmt.Errorf("advertising the service addresses needs a transit link")
		}
		for _, pfx := range in.Advertise {
			// Only the service /32s on the dummies are ours; anything else
			// (UE pools, only when AdvertiseUEPools is on) is not ours to
			// announce from here.
			if !onDummy(in, pfx) {
				continue
			}
			dummy := dummyFor(in, pfx)
			if i := slices.IndexFunc(m.Routing.Advertise, func(a network.Advertised) bool { return a.Prefix == pfx }); i >= 0 {
				// An advertisement of a taken-over address now points at the
				// core's dummy, and the core owns it.
				if a := &m.Routing.Advertise[i]; taken[pfx] && a.Kind == network.AdvServiceAddress {
					a.Interface = dummy
					owned.Advertise = append(owned.Advertise, pfx)
				}
				continue
			}
			m.Routing.Advertise = append(m.Routing.Advertise, network.Advertised{Prefix: pfx, Kind: network.AdvServiceAddress,
				Interface: dummy, Via: []string{"ospf"}, Description: coreDesc})
			owned.Advertise = append(owned.Advertise, pfx)
		}
	}
	if in.BGP != nil {
		if err := addBGP(&m, &owned, in, h); err != nil {
			return m, owned, err
		}
	}
	return m, owned, nil
}

// addBGP adds the core's BGP speaker: its neighbors (importing nothing
// from them), a BGP-only transit for each directly connected neighbor's
// link, and the announced UE pools, via BGP only. The pools are announced
// from ogstun's connected routes ("network" statements need the prefix in
// the routing table), so they are withdrawn when ogstun loses them; OSPF
// never carries them.
func addBGP(m *network.Model, owned *NetOwned, in core.NetIntent, h core.HostFacts) error {
	b := in.BGP
	if m.Routing == nil {
		rid := ""
		for _, n := range b.Neighbors {
			if rid = localAddrFor(*m, h, n); rid != "" {
				break
			}
		}
		m.Routing = &network.Routing{RouterID: rid, Transits: []network.Transit{}, Advertise: []network.Advertised{},
			Import: network.ImportPolicy{Preset: network.ImportAll, Accept: []string{}}}
		owned.Routing = true
	}
	r := m.Routing
	if r.BGP == nil {
		r.BGP = &network.BGP{ASN: b.ASN, GracefulRestart: "helper", Neighbors: []network.Neighbor{}}
		owned.BGP = true
	} else if r.BGP.ASN != b.ASN {
		return fmt.Errorf("BGP already runs as AS %d (Network page, dynamic routing); use that local AS in the core plan, or change it there", r.BGP.ASN)
	}
	for _, n := range b.Neighbors {
		if slices.ContainsFunc(r.BGP.Neighbors, func(x network.Neighbor) bool { return x.Address == n.Address }) {
			return fmt.Errorf("BGP neighbor %s is configured on the Network page; remove it there or from the core plan", n.Address)
		}
		nb := network.Neighbor{Address: n.Address, RemoteASN: n.RemoteASN, Description: n.Description, Auth: network.AuthNone,
			BFD: n.BFD, Multihop: n.Multihop, UpdateSource: n.UpdateSource, MaxPrefix: 100, MaxPrefixMode: "restart", MaxPrefixRetry: 15,
			Import: &network.ImportPolicy{Preset: network.ImportNone, Accept: []string{}}}
		if nb.Description == "" {
			nb.Description = coreDesc
		}
		if n.Password != "" {
			nb.Auth, nb.Password = network.AuthMD5, n.Password
		}
		r.BGP.Neighbors = append(r.BGP.Neighbors, nb)
		owned.Neighbors = append(owned.Neighbors, n.Address)
		if n.Multihop > 0 {
			continue
		}
		iface := connectedIf(*m, n.Address)
		if iface == "" {
			return fmt.Errorf("BGP neighbor %s is on no subnet of this host's managed interfaces: set multihop and an update source", n.Address)
		}
		if !r.IsTransit(iface) {
			r.Transits = append(r.Transits, network.Transit{Interface: iface})
			owned.Transits = append(owned.Transits, iface)
		}
	}
	for _, pfx := range b.Announce {
		if slices.ContainsFunc(r.Advertise, func(a network.Advertised) bool { return a.Prefix == pfx }) {
			continue
		}
		r.Advertise = append(r.Advertise, network.Advertised{Prefix: pfx, Kind: network.AdvCustom, Via: []string{network.ProtoBGP},
			Description: coreDesc + " UE pool (" + core.TunInterface + ")"})
		owned.Advertise = append(owned.Advertise, pfx)
	}
	return nil
}

// connectedIf is the model interface whose subnet holds addr ("" if none).
func connectedIf(m network.Model, addr string) string {
	a, err := netip.ParseAddr(addr)
	if err != nil {
		return ""
	}
	for _, f := range m.Interfaces {
		for _, s := range f.Addresses {
			if p, err := netip.ParsePrefix(s); err == nil && p.Bits() < 32 && p.Masked().Contains(a) {
				return f.Name
			}
		}
	}
	return ""
}

// localAddrFor is this host's address towards a neighbor: the update
// source, else the address on the neighbor's subnet.
func localAddrFor(m network.Model, h core.HostFacts, n core.BGPNeighbor) string {
	if n.UpdateSource != "" {
		return n.UpdateSource
	}
	a, err := netip.ParseAddr(n.Address)
	if err != nil {
		return ""
	}
	for _, f := range m.Interfaces {
		for _, s := range f.Addresses {
			if p, err := netip.ParsePrefix(s); err == nil && p.Bits() < 32 && p.Masked().Contains(a) && p.Addr().Is4() {
				return p.Addr().String()
			}
		}
	}
	return ""
}

func onDummy(in core.NetIntent, pfx string) bool { return dummyFor(in, pfx) != "" }

// dummyFor is the core dummy holding pfx ("" if none).
func dummyFor(in core.NetIntent, pfx string) string {
	for _, d := range in.Dummies {
		if slices.Contains(d.Addresses, pfx) {
			return d.Name
		}
	}
	return ""
}

// coreModel is the network model a site needs: cur without what earlier
// deployments added (owned), plus the site's intent.
func coreModel(cur network.Model, owned NetOwned, s core.Site, h core.HostFacts) (network.Model, NetOwned, error) {
	return addCore(stripCore(cur, owned), core.Network(s), hostWithoutOwned(h, owned))
}

// hostWithoutOwned is h without the addresses an earlier deployment added:
// on the live host they look like addresses from another source, so a
// redeploy would skip them in addCore and then remove them (an L2 N3 or
// S1-U address on the management interface, say).
func hostWithoutOwned(h core.HostFacts, owned NetOwned) core.HostFacts {
	if len(owned.Addresses) == 0 {
		return h
	}
	out := h
	out.Interfaces = make([]core.HostIf, len(h.Interfaces))
	for i, hi := range h.Interfaces {
		hi.Addresses = slices.DeleteFunc(slices.Clone(hi.Addresses), func(a string) bool {
			return slices.Contains(owned.Addresses, core.Binding{Interface: hi.Name, Address: a})
		})
		out.Interfaces[i] = hi
	}
	return out
}

func findIf(m *network.Model, name string) *network.Interface {
	for i := range m.Interfaces {
		if m.Interfaces[i].Name == name {
			return &m.Interfaces[i]
		}
	}
	return nil
}

func hostIf(h core.HostFacts, name string) (core.HostIf, bool) {
	for _, hi := range h.Interfaces {
		if hi.Name == name {
			return hi, true
		}
	}
	return core.HostIf{}, false
}

// hasHostAddr reports whether the host already has b, from a source other
// than EasyOpen5GS's own core interfaces.
func hasHostAddr(h core.HostFacts, b core.Binding) bool {
	hi, ok := hostIf(h, b.Interface)
	if !ok {
		return false
	}
	return slices.Contains(hi.Addresses, b.Address)
}

// cloneModel deep-copies the parts of a model the core changes.
func cloneModel(m network.Model) network.Model {
	out := m
	out.Interfaces = make([]network.Interface, len(m.Interfaces))
	for i, f := range m.Interfaces {
		f.Addresses = slices.Clone(f.Addresses)
		out.Interfaces[i] = f
	}
	out.Routes = slices.Clone(m.Routes)
	if m.Routing != nil {
		r := *m.Routing
		r.Transits = make([]network.Transit, len(m.Routing.Transits))
		for i, t := range m.Routing.Transits {
			if t.OSPF != nil {
				l := *t.OSPF
				t.OSPF = &l
			}
			r.Transits[i] = t
		}
		r.Advertise = slices.Clone(m.Routing.Advertise)
		if m.Routing.OSPF != nil {
			o := *m.Routing.OSPF
			r.OSPF = &o
		}
		if m.Routing.BGP != nil {
			b := *m.Routing.BGP
			b.Neighbors = slices.Clone(m.Routing.BGP.Neighbors)
			r.BGP = &b
		}
		out.Routing = &r
	}
	return out
}

// netSummary describes a site's host network in a few lines. after is the
// host model the deployment leaves in force.
func netSummary(s core.Site, in core.NetIntent, owned NetOwned, prev NetOwned, after network.Model) []string {
	var out []string
	if len(in.Dummies) > 0 {
		what := "NF service addresses (/32)"
		if a := core.DNSServiceAddress(s); a != "" {
			what = "service addresses (/32): one per NF, and BIND's " + a + " for EasyIMS's DNS queries"
		}
		out = append(out, fmt.Sprintf("%d dummy interfaces (dummy-<name>, one per address) hold the %s", len(in.Dummies), what))
	}
	out = append(out, owned.Notes...)
	if t := in.Transit; t != nil {
		auth := "no authentication"
		if t.Auth == core.AuthMD5 {
			auth = "MD5 authentication"
		}
		out = append(out, fmt.Sprintf("Transit %s %s: OSPF area %s, broadcast, priority %d, hello %d s, dead %d s, %s; router ID %s",
			t.Interface, t.Address, t.Area, t.Priority, t.Hello, t.Dead, auth, t.RouterID))
		n := 0
		for _, a := range in.Advertise {
			if onDummy(in, a) {
				n++
			}
		}
		out = append(out, fmt.Sprintf("OSPF advertises the %d service /32s (never a UE pool); routes learned over OSPF are accepted (the import guard still applies)", n))
	}
	for _, b := range owned.Addresses {
		out = append(out, fmt.Sprintf("Add %s on %s", b.Address, b.Interface))
	}
	for _, b := range prev.Addresses {
		if !slices.Contains(owned.Addresses, b) {
			out = append(out, fmt.Sprintf("Remove %s from %s (added by an earlier core deployment)", b.Address, b.Interface))
		}
	}
	for _, n := range prev.Interfaces {
		if !slices.Contains(owned.Interfaces, n) {
			out = append(out, fmt.Sprintf("Remove interface %s (added by an earlier core deployment)", n))
		}
	}
	for _, t := range prev.Transits {
		if !slices.Contains(owned.Transits, t) {
			out = append(out, fmt.Sprintf("Stop OSPF on %s", t))
		}
	}
	// Routing the admin added (a BGP loopback's advertisement) keeps the
	// section, and with it FRR, after the core's part is taken out.
	if prev.Routing && !owned.Routing && after.Routing == nil {
		out = append(out, "Turn dynamic routing (FRR) off")
	}
	if b := in.BGP; b != nil {
		var ns []string
		for _, n := range b.Neighbors {
			x := fmt.Sprintf("%s (AS %d", n.Address, n.RemoteASN)
			if n.BFD {
				x += ", BFD"
			}
			ns = append(ns, x+")")
		}
		out = append(out, fmt.Sprintf("BGP as AS %d with %s: nothing is accepted from them", b.ASN, strings.Join(ns, ", ")))
		if len(b.Announce) > 0 {
			out = append(out, fmt.Sprintf("UE pools %s are announced over BGP only (never OSPF)", strings.Join(b.Announce, ", ")))
		}
	}
	if t := in.Transit; t != nil && t.SourceAddress != "" {
		out = append(out, fmt.Sprintf("This host's traffic to OSPF-learned destinations leaves from %s (set src)", t.SourceAddress))
	}
	var pools []string
	for _, d := range s.DNNs {
		if in.BGP == nil || !slices.Contains(in.BGP.Announce, d.Subnet) {
			pools = append(pools, d.Subnet)
		}
	}
	if len(pools) > 0 {
		out = append(out, fmt.Sprintf("UE pools %s stay local on %s (not advertised)", strings.Join(pools, ", "), core.TunInterface))
	}
	return out
}
