package provision

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

// labHost: management on eth0, an unaddressed transit NIC ens19.
func labHost() core.HostFacts {
	return core.HostFacts{
		Interfaces: []core.HostIf{
			{Name: "eth0", Kind: "ethernet", MAC: "02:00:00:00:00:01", Addresses: []string{"198.51.100.232/24"}, Up: true},
			{Name: "ens19", Kind: "ethernet", MAC: "02:00:00:00:00:02", Up: true},
		},
		DefaultInterface: "eth0",
		MgmtAddress:      "198.51.100.232/24",
	}
}

// labModel is the network model imported from netplan on the lab host.
func labModel() network.Model {
	return network.Model{Interfaces: []network.Interface{
		{Name: "eth0", Kind: network.KindEthernet, Enabled: true, MAC: "02:00:00:00:00:01", Addresses: []string{"198.51.100.232/24"}, Gateway4: "198.51.100.1"},
	}}
}

func siteL3(h core.HostFacts) core.Site {
	s := core.Defaults(h)
	s.Identity.MCC, s.Identity.MNC = "001", "01"
	s.Network.Mode = core.ModeL3
	s.Network.L3.TransitInterface = "ens19"
	s.Network.L3.TransitAddress = "203.0.113.232/24"
	s.Network.L3.Area = "0.0.0.0"
	s.Network.L3.Block = "10.10.50.96/27"
	s.DNNs = []core.DNN{
		{Name: "internet", Subnet: "10.60.0.0/24", DNS: []string{"8.8.8.8"}, MTU: 1400, NAT: true},
		{Name: "ims", Subnet: "10.61.0.0/24", DNS: []string{"8.8.8.8"}, MTU: 1400, NAT: true},
	}
	core.Resolve(&s, h)
	return s
}

func siteL2(h core.HostFacts) core.Site {
	s := siteL3(h)
	s.Network.Mode = core.ModeL2
	s.Network.L2 = &core.L2{
		S1MME: &core.Binding{Interface: "eth0", Address: "198.51.100.232/24"},
		S1U:   &core.Binding{Interface: "eth0", Address: "198.51.100.232/24"},
		N2:    &core.Binding{Interface: "eth0", Address: "198.51.100.232/24"},
		N3:    &core.Binding{Interface: "eth0", Address: "198.51.100.234/24"},
	}
	core.Resolve(&s, h)
	return s
}

func TestCoreModelL3(t *testing.T) {
	h := labHost()
	s := siteL3(h)
	if ps := core.Validate(s, h); core.HasErrors(ps) {
		t.Fatalf("site invalid: %+v", ps)
	}
	m, owned, err := coreModel(labModel(), NetOwned{}, s, h)
	if err != nil {
		t.Fatal(err)
	}
	nfs := core.EnabledNFs(s.CoreType)
	if findIf(&m, core.LegacyDummyInterface) != nil || len(nfs) != 16 {
		t.Fatalf("legacy dummy or NF count: %d", len(nfs))
	}
	var dummies []string
	for i, nf := range append(slices.Clone(nfs), core.DummyDNS) { // 16 NFs, then BIND's /32
		d := findIf(&m, core.DummyName(nf))
		if d == nil || d.Kind != network.KindDummy || len(d.Addresses) != 1 || d.Addresses[0] != fmt.Sprintf("10.10.50.%d/32", 97+i) {
			t.Fatalf("dummy %s: %+v", nf, d)
		}
		dummies = append(dummies, d.Name)
	}
	tr := findIf(&m, "ens19")
	if tr == nil || !slices.Equal(tr.Addresses, []string{"203.0.113.232/24"}) || tr.MAC != "02:00:00:00:00:02" || tr.DHCP4 {
		t.Fatalf("transit: %+v", tr)
	}
	r := m.Routing
	if r == nil || r.RouterID != "203.0.113.232" || r.OSPF == nil || len(r.Transits) != 1 || r.Import.Preset != network.ImportAll {
		t.Fatalf("routing: %+v", r)
	}
	l := r.Transits[0].OSPF
	if l == nil || l.Area != "0.0.0.0" || l.Network != "broadcast" || l.Priority != 0 || l.Hello != 10 || l.Dead != 40 || l.Auth != network.AuthNone {
		t.Fatalf("ospf link: %+v", l)
	}
	if len(r.Advertise) != 17 || r.Advertise[16].Prefix != "10.10.50.113/32" { // the NFs' and BIND's
		t.Fatalf("advertise: %d", len(r.Advertise))
	}
	for _, a := range r.Advertise {
		if a.Kind != network.AdvServiceAddress || a.Interface != dummyOf(&m, a.Prefix) || !slices.Equal(a.Via, []string{"ospf"}) || !strings.HasSuffix(a.Prefix, "/32") {
			t.Fatalf("advert: %+v", a)
		}
		if strings.HasPrefix(a.Prefix, "10.60.") || strings.HasPrefix(a.Prefix, "10.61.") {
			t.Fatalf("UE pool advertised: %s", a.Prefix)
		}
	}
	for _, rt := range m.Routes {
		if rt.Purpose == network.PurposeUEPool {
			t.Fatalf("ue_pool route added: %+v", rt)
		}
	}
	if !owned.Routing || !owned.OSPF || !slices.Equal(owned.Interfaces, append(slices.Clone(dummies), "ens19")) || len(owned.Advertise) != 17 {
		t.Fatalf("owned: %+v", owned)
	}
	// The network module accepts it.
	m.Normalize()
	if probs := m.Validate(); len(probs) > 0 {
		t.Fatalf("model invalid: %v", probs)
	}
	// The host's routed traffic leaves from the SCP's /32 by default.
	if m.Routing.SourceAddress != s.Network.L3.NFAddresses["scp"] || !owned.Source {
		t.Fatalf("source address %q (owned %v)", m.Routing.SourceAddress, owned.Source)
	}
}

// BGP toward EasyIMS: announced UE pools go to BGP only, never OSPF;
// nothing is imported; the neighbor's link becomes a BGP-only transit when
// it is not already one; stripping the core removes all of it.
func TestCoreModelBGP(t *testing.T) {
	h := labHost()
	s := siteL3(h)
	s.DNNs[1].NAT, s.DNNs[1].Announce = false, true
	ims := core.IMSDefaults(s)
	ims.BGP.Address = "198.51.100.233"
	core.ApplyIMS(&s, ims)
	core.Normalize(&s)
	if probs := core.Validate(s, h); core.HasErrors(probs) {
		t.Fatalf("site invalid: %v", probs)
	}
	m, owned, err := coreModel(labModel(), NetOwned{}, s, h)
	if err != nil {
		t.Fatal(err)
	}
	r := m.Routing
	if r.BGP == nil || r.BGP.ASN != core.DefaultCoreASN || len(r.BGP.Neighbors) != 1 {
		t.Fatalf("bgp: %+v", r.BGP)
	}
	nb := r.BGP.Neighbors[0]
	if nb.Address != "198.51.100.233" || nb.RemoteASN != core.DefaultEasyIMSASN || !nb.BFD || nb.Import == nil || nb.Import.Preset != network.ImportNone {
		t.Fatalf("neighbor: %+v", nb)
	}
	var viaBGP []string
	for _, a := range r.Advertise {
		if slices.Contains(a.Via, network.ProtoBGP) {
			viaBGP = append(viaBGP, a.Prefix)
			if slices.Contains(a.Via, network.ProtoOSPF) {
				t.Fatalf("UE pool into OSPF: %+v", a)
			}
		}
	}
	if !slices.Equal(viaBGP, []string{"10.60.0.0/24", "10.61.0.0/24", "10.46.0.0/16"}) { // linking EasyIMS announces every pool
		t.Fatalf("announced %v", viaBGP)
	}
	if i := slices.IndexFunc(r.Transits, func(t network.Transit) bool { return t.Interface == "eth0" }); i < 0 || r.Transits[i].OSPF != nil {
		t.Fatalf("eth0 is not a BGP-only transit: %+v", r.Transits)
	}
	m.Normalize()
	if probs := m.Validate(); len(probs) > 0 {
		t.Fatalf("model invalid: %v", probs)
	}
	back := stripCore(m, owned)
	if back.Routing != nil && (back.Routing.BGP != nil || len(back.Routing.Advertise) > 0) {
		t.Fatalf("strip left %+v", back.Routing)
	}
}

func TestCoreModelSwitchL3ToL2AndBack(t *testing.T) {
	h := labHost()
	l3, owned3, err := coreModel(labModel(), NetOwned{}, siteL3(h), h)
	if err != nil {
		t.Fatal(err)
	}
	// The host after the L3 deployment.
	h3 := labHost()
	h3.Interfaces[1].Addresses = []string{"203.0.113.232/24"}
	h3.Interfaces = append(h3.Interfaces, core.HostIf{Name: core.DummyName("mme"), Kind: "dummy", Addresses: []string{"10.10.50.97/32"}})

	l2, owned2, err := coreModel(l3, owned3, siteL2(h3), h3)
	if err != nil {
		t.Fatal(err)
	}
	if l2.Routing != nil {
		t.Fatalf("routing kept: %+v", l2.Routing)
	}
	if findIf(&l2, core.DummyName("mme")) != nil || findIf(&l2, "ens19") != nil {
		t.Fatalf("core interfaces kept: %+v", l2.Interfaces)
	}
	eth0 := findIf(&l2, "eth0")
	if eth0 == nil || !slices.Equal(eth0.Addresses, []string{"198.51.100.232/24", "198.51.100.234/24"}) {
		t.Fatalf("eth0: %+v", eth0)
	}
	if !slices.Equal(owned2.Addresses, []core.Binding{{Interface: "eth0", Address: "198.51.100.234/24"}}) || owned2.Routing || len(owned2.Interfaces) != 0 {
		t.Fatalf("owned L2: %+v", owned2)
	}
	// Back to L3: the N3 address goes, the management address stays.
	h2 := labHost()
	h2.Interfaces[0].Addresses = append(h2.Interfaces[0].Addresses, "198.51.100.234/24")
	back, _, err := coreModel(l2, owned2, siteL3(h2), h2)
	if err != nil {
		t.Fatal(err)
	}
	if e := findIf(&back, "eth0"); !slices.Equal(e.Addresses, []string{"198.51.100.232/24"}) {
		t.Fatalf("eth0 after L2->L3: %+v", e.Addresses)
	}
	if back.Routing == nil || len(back.Routing.Advertise) != 17 {
		t.Fatal("L3 routing missing after switching back")
	}
}

func TestCoreModelKeepsAdminRouting(t *testing.T) {
	h := labHost()
	base := labModel()
	base.Routing = &network.Routing{RouterID: "10.9.9.9", BGP: &network.BGP{ASN: 65001}, Transits: []network.Transit{},
		Advertise: []network.Advertised{{Prefix: "10.9.9.9/32", Kind: network.AdvServiceAddress, Interface: "eth0", Via: []string{"bgp"}}}}
	m, owned, err := coreModel(base, NetOwned{}, siteL3(h), h)
	if err != nil {
		t.Fatal(err)
	}
	if owned.Routing || m.Routing.RouterID != "10.9.9.9" || len(m.Routing.Advertise) != 18 {
		t.Fatalf("routing: owned=%+v id=%s adv=%d", owned, m.Routing.RouterID, len(m.Routing.Advertise))
	}
	back := stripCore(m, owned)
	if back.Routing == nil || back.Routing.BGP == nil || len(back.Routing.Advertise) != 1 || back.Routing.OSPF != nil || len(back.Routing.Transits) != 0 {
		t.Fatalf("strip: %+v", back.Routing)
	}
}

func TestBindings(t *testing.T) {
	h := labHost()
	bs := Bindings(siteL3(h))
	ext := map[string]bool{}
	for _, b := range bs {
		if b.From == network.FromAny {
			ext[b.Proto+"/"+b.Ports+"@"+b.Address] = true
		} else if b.From == network.FromUE && strings.HasPrefix(b.UsedBy, "Speed test") {
			continue // on by default, open to the UE pools only
		} else if b.From != network.FromLocal {
			t.Fatalf("unexpected source: %+v", b)
		}
	}
	want := []string{"sctp/36412@10.10.50.97", "udp/2152@10.10.50.99", "sctp/38412@10.10.50.104", "udp/2152@10.10.50.101"}
	if len(ext) != len(want) {
		t.Fatalf("external: %v", ext)
	}
	for _, w := range want {
		if !ext[w] {
			t.Fatalf("missing external %s in %v", w, ext)
		}
	}
	if len(bs) < 30 {
		t.Fatalf("only %d bindings", len(bs))
	}
}

func TestMissingListeners(t *testing.T) {
	want := []core.ListenerBinding{
		{NF: "amf", Role: "ngap", Proto: "sctp", Port: 38412, Address: "10.10.50.104"},
		{NF: "amf", Role: "sbi", Proto: "tcp", Port: 7777, Address: "10.10.50.104"},
		{NF: "upf", Role: "gtpu", Proto: "udp", Port: 2152, Address: "10.10.50.101"},
	}
	got := []agentapi.UnitListeners{
		{Unit: "open5gs-amfd.service", Listeners: []agentapi.Listener{{Proto: "sctp", Addr: "10.10.50.104", Port: 38412}, {Proto: "tcp", Addr: "10.10.50.104", Port: 7777}}},
		{Unit: "open5gs-upfd.service", Listeners: []agentapi.Listener{{Proto: "udp", Addr: "0.0.0.0", Port: 2152}}},
	}
	if m := missingListeners(want, got); len(m) != 0 {
		t.Fatalf("missing: %v", m)
	}
	got[0].Listeners = got[0].Listeners[1:]
	if m := missingListeners(want, got); len(m) != 1 || !strings.Contains(m[0], "AMF ngap sctp/38412") {
		t.Fatalf("missing: %v", m)
	}
}

func TestHostFacts(t *testing.T) {
	st := &agentapi.NetState{
		Links: []agentapi.NetLink{
			{Name: "lo", Kind: "device"},
			{Name: "eth0", Kind: "device", MAC: "02:00:00:61:07:bb", Up: true, Addresses: []agentapi.NetAddr{{CIDR: "198.51.100.232/24", Family: 4}, {CIDR: "fe80::1/64", Family: 6}}},
			{Name: "ens19", Kind: "device", Up: true},
		},
		Routes: []agentapi.NetRoute{{Destination: "default", Gateway: "198.51.100.1", Interface: "eth0", Family: 4}},
	}
	h := hostFacts(st, "198.51.100.232")
	if len(h.Interfaces) != 2 || h.Interfaces[0].Kind != "ethernet" || !slices.Equal(h.Interfaces[0].Addresses, []string{"198.51.100.232/24"}) {
		t.Fatalf("interfaces: %+v", h.Interfaces)
	}
	if h.DefaultInterface != "eth0" || h.MgmtAddress != "198.51.100.232/24" || mgmtInterface(h) != "eth0" {
		t.Fatalf("facts: %+v", h)
	}
}

func TestMgmtTouched(t *testing.T) {
	files := []network.FileChange{
		{Name: network.FilePrefix + "eth0.network", Status: "unchanged"},
		{Name: network.FilePrefix + "dummy-mme.netdev", Status: "added"},
	}
	if mgmtTouched(files, "eth0") {
		t.Fatal("unchanged eth0 reported")
	}
	files[0].Status = "changed"
	if !mgmtTouched(files, "eth0") {
		t.Fatal("changed eth0 missed")
	}
	a, b := riskID("x"), riskID("x")
	if a != b || a == riskID("y") {
		t.Fatal("risk IDs")
	}
}

func TestStripSecrets(t *testing.T) {
	h := labHost()
	s := siteL3(h)
	s.Network.L3.Auth, s.Network.L3.AuthKey = core.AuthMD5, "secret"
	c := stripSecrets(s)
	if c.Network.L3.AuthKey != "" || s.Network.L3.AuthKey != "secret" {
		t.Fatal("strip")
	}
	if !sameSite(s, c) {
		t.Fatal("sameSite must ignore the key")
	}
}
