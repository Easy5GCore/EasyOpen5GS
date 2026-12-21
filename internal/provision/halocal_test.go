package provision

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/ha"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hanode"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

// The pair of ha_test.go (haNodeYAML is node a), seen from node b.
const haNodeBYAML = `id: b
hostname: core-b
management: 192.0.2.231
transit: 198.51.100.231
loopback: 203.0.113.30
link: 203.0.113.31
peer:
  id: a
  hostname: core-a
  management: 192.0.2.229
  transit: 198.51.100.229
  loopback: 203.0.113.47
  link: 203.0.113.48
`

func useNode(t *testing.T, yaml string) *hanode.Node {
	t.Helper()
	old := haNodePath
	t.Cleanup(func() { haNodePath = old })
	haNodePath = filepath.Join(t.TempDir(), "node.yaml")
	if yaml == "" {
		return nil
	}
	if err := os.WriteFile(haNodePath, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := hanode.Load(haNodePath)
	if err != nil {
		t.Fatal(err)
	}
	return &n
}

// pairHost is a node's host: management on eth0, transit on ens19, the pair
// link, and (once its network was applied) the BGP loopback on dummy-bgp.
func pairHost(mgmt, transit, link, loopback string) *agentapi.NetState {
	addr := func(c string) []agentapi.NetAddr { return []agentapi.NetAddr{{CIDR: c, Family: 4}} }
	st := &agentapi.NetState{
		Links: []agentapi.NetLink{
			{Name: "lo", Kind: "device"},
			{Name: "eth0", Kind: "device", MAC: "02:00:00:00:00:01", Up: true, Addresses: addr(mgmt + "/24")},
			{Name: "ens19", Kind: "device", MAC: "02:00:00:00:00:02", Up: true, Addresses: addr(transit + "/24")},
			{Name: "ha0", Kind: "wireguard", Up: true, Addresses: addr(link + "/32")},
		},
		Routes: []agentapi.NetRoute{{Destination: "default", Gateway: "192.0.2.1", Interface: "eth0", Family: 4}},
	}
	if loopback != "" {
		st.Links = append(st.Links, agentapi.NetLink{Name: "dummy-bgp", Kind: "dummy", Up: true, Addresses: addr(loopback + "/32")})
	}
	return st
}

// pairSite is the pair's plan as node a deployed it: routed, EasyIMS a
// multihop BGP neighbor sourced from node a's BGP loopback. (4G: a 5G
// core needs a SUCI key from the secret store.)
func pairSite(h core.HostFacts) core.Site {
	s := core.Defaults(h)
	s.CoreType = core.Core4G
	s.Identity.MCC, s.Identity.MNC = "001", "01"
	s.Network.Mode = core.ModeL3
	l3 := s.Network.L3
	l3.TransitInterface, l3.TransitAddress, l3.Area, l3.Block = "ens19", "198.51.100.229/24", "0.0.0.0", "203.0.113.64/27"
	l3.NFAddresses = nil
	s.DNNs = []core.DNN{
		{Name: "internet", Subnet: "203.0.113.128/26", DNS: []string{"192.0.2.53"}, MTU: 1400, NAT: true},
		{Name: "ims", Subnet: "203.0.113.192/26", DNS: []string{"192.0.2.53"}, MTU: 1400, Announce: true},
	}
	s.IMS = core.IMS{Enabled: true, DNN: "ims", PCSCF: []string{"203.0.113.10"}, PCSCFPort: 3871, DNS: "203.0.113.11",
		BGP: &core.BGPNeighbor{Address: "203.0.113.100", RemoteASN: 65010, BFD: true, Multihop: 2, UpdateSource: "203.0.113.47"}}
	s.BGP = &core.BGP{ASN: 65030}
	core.Resolve(&s, h)
	return s
}

// planAgent is the agent plan() reads: the host, and no live files.
type planAgent struct{ st *agentapi.NetState }

func (a planAgent) ReadFile(_ context.Context, p string) (*agentapi.FileInfo, error) {
	return &agentapi.FileInfo{Path: p}, nil
}
func (a planAgent) StatFiles(_ context.Context, paths []string) ([]agentapi.FileInfo, error) {
	out := make([]agentapi.FileInfo, len(paths))
	for i, p := range paths {
		out[i] = agentapi.FileInfo{Path: p}
	}
	return out, nil
}
func (a planAgent) Units(context.Context, []string) ([]agentapi.UnitStatus, error) { return nil, nil }
func (a planAgent) Prerequisites(context.Context) ([]agentapi.Prerequisite, error) {
	return nil, errors.New("not checked in tests")
}
func (a planAgent) NetState(context.Context) (*agentapi.NetState, error) { return a.st, nil }
func (a planAgent) Listeners(context.Context, []string) ([]agentapi.UnitListeners, error) {
	return nil, nil
}
func (a planAgent) DiameterCert(context.Context, string, string) (*agentapi.DiameterCertResponse, error) {
	return nil, errors.New("unused")
}
func (a planAgent) TunSync(context.Context, bool, bool) (*agentapi.TunSyncResponse, error) {
	return nil, errors.New("unused")
}

// planNet is the network service as plan() uses it: the model in force (as
// the service reads it on this host), and a preview that validates the
// planned model as the service does.
type planNet struct {
	cur network.Model
	got *network.Model
}

func (n *planNet) Current(context.Context) (network.Model, error) { return n.cur, nil }
func (n *planNet) Preview(_ context.Context, m network.Model, _ network.Admin) (*network.Preview, error) {
	m.Normalize()
	n.got = &m
	return &network.Preview{Problems: m.Validate(), Changed: true}, nil
}
func (n *planNet) Apply(context.Context, network.ApplyRequest) (*network.Tx, *network.Preview, error) {
	return nil, nil, errors.New("unused")
}
func (n *planNet) Confirm(context.Context, string, audit.Actor) (*network.Tx, error) {
	return nil, errors.New("unused")
}
func (n *planNet) Revert(context.Context, string, audit.Actor) (*network.Tx, error) {
	return nil, errors.New("unused")
}
func (n *planNet) Transactions(context.Context) ([]network.Tx, error)         { return nil, nil }
func (n *planNet) PendingChange(context.Context) (string, error)              { return "", nil }
func (n *planNet) RefreshFirewall(context.Context, audit.Actor) (bool, error) { return false, nil }

// deployedOnA is the pair's plan, node a's network model and what node a's
// deployment added to it.
func deployedOnA(t *testing.T) (core.Site, network.Model, NetOwned) {
	t.Helper()
	return deployedOnASite(t, nil)
}

// deployedOnASite is deployedOnA with the plan changed by mut first.
func deployedOnASite(t *testing.T, mut func(*core.Site)) (core.Site, network.Model, NetOwned) {
	t.Helper()
	ha := hostFacts(pairHost("192.0.2.229", "198.51.100.229", "203.0.113.48", "203.0.113.47"), "192.0.2.229")
	s := pairSite(ha)
	if mut != nil {
		mut(&s)
	}
	base := network.Model{Interfaces: []network.Interface{
		{Name: "eth0", Kind: network.KindEthernet, Enabled: true, Addresses: []string{"192.0.2.229/24"}, Gateway4: "192.0.2.1"},
		{Name: "dummy-bgp", Kind: network.KindDummy, Enabled: true, Description: "BGP loopback", Addresses: []string{"203.0.113.47/32"}},
	}}
	m, owned, err := coreModel(base, NetOwned{}, s, ha)
	if err != nil {
		t.Fatal(err)
	}
	m.Routing.Advertise = append(m.Routing.Advertise, network.Advertised{Prefix: "203.0.113.47/32", Kind: network.AdvServiceAddress,
		Interface: "dummy-bgp", Via: []string{network.ProtoOSPF}})
	m.Normalize()
	if ps := m.Validate(); len(ps) > 0 {
		t.Fatalf("node a's model is not valid: %v", ps)
	}
	return s, m, owned
}

func planOn(t *testing.T, st *agentapi.NetState, mgmt string, cur network.Model, s core.Site, owned NetOwned) (*plan, *planNet) {
	t.Helper()
	n := &planNet{cur: cur}
	p := &Provisioner{agent: planAgent{st: st}, net: n, mgmtAddr: mgmt}
	pl, err := p.plan(context.Background(), s, stored{Site: s, Applied: &s, Deployed: true, Saved: true, Owned: owned}, network.Admin{})
	if err != nil {
		t.Fatal(err)
	}
	return pl, n
}

func errorsOf(ps []core.Problem) []string {
	var out []string
	for _, p := range ps {
		if p.Severity == core.SeverityError {
			out = append(out, p.Field+": "+p.Message)
		}
	}
	return out
}

// TestStandbyPlanIsNodeB: node b, joining, renders the pair's plan (node
// a's) before its own host network exists: the plan validates against node
// b's host with node b's own transit address and BGP update source (the
// plan named node a's), the host network plan is node b's, and the FRR
// configuration rendered from it is node b's on either role.
func TestStandbyPlanIsNodeB(t *testing.T) {
	s, modelA, owned := deployedOnA(t)
	nb := useNode(t, haNodeBYAML)
	hb := pairHost("192.0.2.231", "198.51.100.231", "203.0.113.31", "") // no dummy-bgp yet
	curB := (&network.HA{Node: *nb}).Identity(modelA)                   // what the network service reads on node b

	pl, n := planOn(t, hb, "192.0.2.231", curB, s, owned)
	if errs := errorsOf(pl.preview.Problems); len(errs) > 0 {
		t.Fatalf("node b can't render the pair's plan: %v", errs)
	}
	if got := pl.site.Network.L3.TransitAddress; got != "198.51.100.231/24" {
		t.Errorf("transit address %s, want node b's", got)
	}
	if got := pl.site.IMS.BGP.UpdateSource; got != "203.0.113.30" {
		t.Errorf("update source %s, want node b's loopback", got)
	}
	// What a deployment stores stays as planned.
	if pl.saved.Network.L3.TransitAddress != "198.51.100.229/24" || pl.saved.IMS.BGP.UpdateSource != "203.0.113.47" {
		t.Errorf("stored plan was localized: %s %s", pl.saved.Network.L3.TransitAddress, pl.saved.IMS.BGP.UpdateSource)
	}
	if s.IMS.BGP.UpdateSource != "203.0.113.47" || s.Network.L3.TransitAddress != "198.51.100.229/24" {
		t.Error("the caller's site was changed")
	}

	// The host network plan is node b's.
	if n.got == nil {
		t.Fatal("no host network plan")
	}
	m := *n.got
	nbr := m.Routing.BGP.Neighbors
	if len(nbr) != 1 || nbr[0].UpdateSource != "203.0.113.30" {
		t.Fatalf("BGP neighbors %+v, want EasyIMS from node b's loopback", nbr)
	}
	for _, f := range m.Interfaces {
		for _, a := range f.Addresses {
			if p := netip.MustParsePrefix(a).Addr(); p == nb.Peer.Transit || p == nb.Peer.Loopback || p == nb.Peer.Management {
				t.Errorf("%s carries node a's %s", f.Name, a)
			}
		}
	}

	// FRR as the controller renders it from that model: node b's router ID
	// and sources on both roles, and the node's own check accepts it.
	for _, active := range []bool{false, true} {
		conf := network.RenderFRR(m, network.FRRInput{HA: &network.HA{Node: *nb, Active: active, Cost: ha.FloatingCost(2)}}).Conf
		for _, want := range []string{" bgp router-id 198.51.100.231\n", " ospf router-id 198.51.100.231\n",
			" neighbor 203.0.113.100 update-source 203.0.113.30\n", " set src 203.0.113.30\n"} {
			if !strings.Contains(conf, want) {
				t.Errorf("active=%t: frr.conf lacks %q", active, want)
			}
		}
		for _, bad := range []string{"198.51.100.229", "203.0.113.47", "192.0.2.229"} {
			if strings.Contains(conf, bad) {
				t.Errorf("active=%t: frr.conf carries node a's %s", active, bad)
			}
		}
		if err := nb.CheckFRR(conf); err != nil {
			t.Errorf("active=%t: %v", active, err)
		}
		if active != strings.Contains(conf, "  network 203.0.113.192/26\n") {
			t.Errorf("active=%t: the UE pool is announced by the active node only", active)
		}
	}
}

// TestActivePlanIsUnchanged: on node a and on a single node the plan is
// planned exactly as given.
func TestActivePlanIsUnchanged(t *testing.T) {
	s, modelA, owned := deployedOnA(t)
	ha := pairHost("192.0.2.229", "198.51.100.229", "203.0.113.48", "203.0.113.47")
	for name, yaml := range map[string]string{"node a": haNodeYAML, "single node": ""} {
		t.Run(name, func(t *testing.T) {
			na := useNode(t, yaml)
			cur := modelA
			if na != nil {
				cur = (&network.HA{Node: *na}).Identity(modelA)
			}
			pl, n := planOn(t, ha, "192.0.2.229", cur, s, owned)
			if errs := errorsOf(pl.preview.Problems); len(errs) > 0 {
				t.Fatalf("problems: %v", errs)
			}
			if !sameSite(pl.site, s) || !sameSite(pl.saved, s) {
				t.Errorf("the plan was changed: transit %s, update source %s", pl.site.Network.L3.TransitAddress, pl.site.IMS.BGP.UpdateSource)
			}
			if u := n.got.Routing.BGP.Neighbors[0].UpdateSource; u != "203.0.113.47" {
				t.Errorf("update source %s, want node a's loopback", u)
			}
		})
	}
}

// TestValidatePairPlanWithoutLocalization is the failure node b hit: the
// pair's plan checked as it is stored against node b's host.
func TestValidatePairPlanWithoutLocalization(t *testing.T) {
	s, _, _ := deployedOnA(t)
	hb := hostFacts(pairHost("192.0.2.231", "198.51.100.231", "203.0.113.31", ""), "192.0.2.231")
	found := false
	for _, e := range errorsOf(core.Validate(s, hb)) {
		found = found || strings.Contains(e, "203.0.113.47 is not an address of this host")
	}
	if !found {
		t.Fatal("expected the stored plan to fail on node b's host as it is")
	}
	nb := useNode(t, haNodeBYAML)
	c := s.Clone()
	localizeSite(&c, nb)
	if errs := errorsOf(core.Validate(c, localHost(hb, c, nb))); len(errs) > 0 {
		t.Fatalf("localized: %v", errs)
	}
	// The node's loopback counts only for the routed plan, and only once.
	if h := localHost(hb, c, nil); len(h.Interfaces) != len(hb.Interfaces) {
		t.Error("a single node's host was changed")
	}
	withLo := hostFacts(pairHost("192.0.2.231", "198.51.100.231", "203.0.113.31", "203.0.113.30"), "192.0.2.231")
	if h := localHost(withLo, c, nb); len(h.Interfaces) != len(withLo.Interfaces) {
		t.Error("the loopback was added although the host has it")
	}
}

func TestLocalizeSite(t *testing.T) {
	nb := useNode(t, haNodeBYAML)
	s := core.Site{Network: core.Networking{Mode: core.ModeL3, L3: &core.L3{TransitAddress: "198.51.100.229/24"}},
		BGP: &core.BGP{ASN: 65030, Neighbors: []core.BGPNeighbor{
			{Address: "203.0.113.101", UpdateSource: "198.51.100.229"}, // node a's transit
			{Address: "203.0.113.102", UpdateSource: "203.0.113.70"},   // a service address: the same on both
			{Address: "198.51.100.1"},                                  // connected: none
		}},
		IMS: core.IMS{BGP: &core.BGPNeighbor{Address: "203.0.113.100", UpdateSource: "203.0.113.47"}}}
	c := s.Clone()
	localizeSite(&c, nb)
	if c.Network.L3.TransitAddress != "198.51.100.231/24" {
		t.Errorf("transit %s", c.Network.L3.TransitAddress)
	}
	if got := []string{c.BGP.Neighbors[0].UpdateSource, c.BGP.Neighbors[1].UpdateSource, c.BGP.Neighbors[2].UpdateSource, c.IMS.BGP.UpdateSource}; strings.Join(got, ",") != "198.51.100.231,203.0.113.70,,203.0.113.30" {
		t.Errorf("update sources %v", got)
	}
	// Idempotent, and node b's own values are node a's on node a.
	again := c.Clone()
	localizeSite(&again, nb)
	if !sameSite(again, c) {
		t.Error("not idempotent")
	}
	na := useNode(t, haNodeYAML)
	back := c.Clone()
	localizeSite(&back, na)
	if !sameSite(back, s) {
		t.Errorf("node a does not get its own back: %s %s", back.Network.L3.TransitAddress, back.IMS.BGP.UpdateSource)
	}
	o := localizeOwned(NetOwned{Addresses: []core.Binding{{Interface: "ens19", Address: "198.51.100.229/24"}}}, nb)
	if o.Addresses[0].Address != "198.51.100.231/24" {
		t.Errorf("owned %+v", o.Addresses)
	}
}

func TestHAProblems(t *testing.T) {
	nb := useNode(t, haNodeBYAML)
	l3 := func(transit string) core.Site {
		return core.Site{Network: core.Networking{Mode: core.ModeL3, L3: &core.L3{TransitAddress: transit}}}
	}
	if ps := haProblems(l3("198.51.100.231/24"), nb); len(ps) != 0 {
		t.Errorf("own transit: %v", ps)
	}
	if ps := haProblems(l3("198.51.100.230/24"), nb); len(ps) != 1 || ps[0].Field != "network.l3.transit_address" {
		t.Errorf("a transit address of neither node must be refused (both nodes would hold it): %v", ps)
	}
	if ps := haProblems(core.Site{Network: core.Networking{Mode: core.ModeL2}}, nb); len(ps) != 1 {
		t.Errorf("L2 on a pair must be refused: %v", ps)
	}
	if ps := haProblems(l3("198.51.100.230/24"), nil); len(ps) != 0 {
		t.Errorf("a single node: %v", ps)
	}
}

// TestNTPAddressIsFloating: the NTP service address (a floating /32 on
// dummy-ntp) is not localized, validates on node b (which holds no floating
// address) and on node a (which holds it on dummy-ntp after the deploy).
func TestNTPAddressIsFloating(t *testing.T) {
	const ntp = "203.0.113.90"
	s, modelA, owned := deployedOnASite(t, func(s *core.Site) { s.Network.L3.NTPAddress = ntp })

	hasNTP := func(m network.Model) bool {
		for _, f := range m.Interfaces {
			if f.Name == "dummy-ntp" {
				return slices.Contains(f.Addresses, ntp+"/32")
			}
		}
		return false
	}
	if !hasNTP(modelA) {
		t.Fatal("node a's model has no dummy-ntp with the NTP address")
	}

	// Node b: no floating address on its host.
	nb := useNode(t, haNodeBYAML)
	hb := pairHost("192.0.2.231", "198.51.100.231", "203.0.113.31", "")
	curB := (&network.HA{Node: *nb}).Identity(modelA)
	pl, n := planOn(t, hb, "192.0.2.231", curB, s, owned)
	if errs := errorsOf(pl.preview.Problems); len(errs) > 0 {
		t.Fatalf("node b refuses the NTP address: %v", errs)
	}
	if pl.site.Network.L3.NTPAddress != ntp || pl.saved.Network.L3.NTPAddress != ntp {
		t.Errorf("the NTP address was localized: %s / %s", pl.site.Network.L3.NTPAddress, pl.saved.Network.L3.NTPAddress)
	}
	if n.got == nil || !hasNTP(*n.got) {
		t.Error("node b's host network plan lost the NTP address")
	}
	// Floating: neither of node b's own addresses.
	for _, own := range []netip.Addr{nb.Transit, nb.Loopback, nb.Link, nb.Peer.Loopback, nb.Peer.Link} {
		if own.String() == ntp {
			t.Errorf("the NTP address is node address %s", own)
		}
	}

	// Node a, after the deploy: dummy-ntp holds the address on its host.
	na := useNode(t, haNodeYAML)
	ha := pairHost("192.0.2.229", "198.51.100.229", "203.0.113.48", "203.0.113.47")
	ha.Links = append(ha.Links, agentapi.NetLink{Name: "dummy-ntp", Kind: "dummy", Up: true, Addresses: []agentapi.NetAddr{{CIDR: ntp + "/32", Family: 4}}})
	curA := (&network.HA{Node: *na}).Identity(modelA)
	pl, _ = planOn(t, ha, "192.0.2.229", curA, s, owned)
	if errs := errorsOf(pl.preview.Problems); len(errs) > 0 {
		t.Fatalf("node a refuses the NTP address it holds: %v", errs)
	}
	if pl.site.Network.L3.NTPAddress != ntp {
		t.Errorf("node a's NTP address changed: %s", pl.site.Network.L3.NTPAddress)
	}
}
