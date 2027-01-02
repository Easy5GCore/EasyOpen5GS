package core

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

func TestDefaults(t *testing.T) {
	h := labHost()
	s := Defaults(h)
	if s.Network.Mode != ModeL3 {
		t.Errorf("a new plan starts in %q, want L3", s.Network.Mode)
	}
	var e0 Site
	Normalize(&e0)
	if e0.Network.Mode != ModeL3 {
		t.Errorf("Normalize of an empty plan gives %q, want L3", e0.Network.Mode)
	}
	l2p := Site{Network: Networking{Mode: ModeL2}}
	Normalize(&l2p)
	if l2p.Network.Mode != ModeL2 {
		t.Errorf("Normalize changed an explicit L2 plan")
	}
	s = defaultsL2(h)
	id := s.Identity
	if s.CoreType != CoreBoth || id.MCC != "999" || id.MNC != "70" || !slices.Equal(id.TACs, []int{1}) ||
		!reflect.DeepEqual(id.Slices, []Slice{{SST: 1}}) {
		t.Errorf("identity defaults: %+v %+v", s.CoreType, id)
	}
	if len(s.DNNs) != 1 || !reflect.DeepEqual(s.DNNs[0], DNN{Name: "internet", Subnet: "10.45.0.0/16", Gateway: "10.45.0.1",
		DNS: []string{"8.8.8.8", "1.1.1.1"}, MTU: 1400, NAT: true}) {
		t.Errorf("DNN defaults: %+v", s.DNNs)
	}
	mgmt := Binding{Interface: "ens18", Address: "198.51.100.225/24"}
	l2 := s.Network.L2
	if s.Network.Mode != ModeL2 || *l2.S1MME != mgmt || *l2.S1U != mgmt || *l2.N2 != mgmt || *l2.N3 != (Binding{Interface: "ens18"}) {
		t.Errorf("L2 defaults: %+v %+v %+v %+v", l2.S1MME, l2.S1U, l2.N2, l2.N3)
	}
	l3 := s.Network.L3
	if l3.TransitInterface != "ens19" || l3.Area != "0.0.0.0" || l3.OSPFPriority != 0 || l3.Hello != 10 || l3.Dead != 40 || l3.Auth != AuthNone {
		t.Errorf("L3 defaults: %+v", l3)
	}
	if s.Network.NATInterface != "ens18" {
		t.Errorf("NAT interface %q", s.Network.NATInterface)
	}
	// The only thing the wizard must still answer is N3's address.
	ps := Validate(s, h)
	var errs []string
	for _, p := range ps {
		if p.Severity == SeverityError {
			errs = append(errs, p.Field)
		}
	}
	if !slices.Equal(errs, []string{"network.l2.n3.address"}) {
		t.Errorf("errors on defaults: %+v", ps)
	}
	// Defaults with no facts at all must not panic and leave blanks.
	e := Defaults(HostFacts{})
	if e.Network.L2.S1MME.Address != "" || e.Network.L3.TransitInterface != "" {
		t.Errorf("empty-host defaults: %+v", e.Network)
	}
}

func TestDefaultsTransitSuggestion(t *testing.T) {
	h := HostFacts{
		Interfaces: []HostIf{
			{Name: "eth0", Kind: "ethernet", Addresses: []string{"10.1.1.5/24"}},
			{Name: "eth1", Kind: "ethernet", Addresses: []string{"10.2.2.5/24"}},
			{Name: "br0", Kind: "bridge"},
			{Name: "eth2", Kind: "ethernet"},
			{Name: "eth3", Kind: "ethernet"},
		},
		DefaultInterface: "eth0",
		MgmtAddress:      "10.1.1.5",
	}
	if got := defaultsL2(h).Network.L3.TransitInterface; got != "eth2" {
		t.Errorf("transit suggestion %q, want eth2", got)
	}
}

func TestEnabledNFs(t *testing.T) {
	cases := map[string][]string{
		Core4G:   {"mme", "sgwc", "sgwu", "smf", "upf", "hss", "pcrf", "nrf", "scp"},
		Core5G:   {"smf", "upf", "amf", "nrf", "scp", "ausf", "udm", "udr", "pcf", "nssf", "bsf"},
		CoreBoth: AllNFs(),
		"6g":     nil,
	}
	for ct, want := range cases {
		if got := EnabledNFs(ct); !slices.Equal(got, want) {
			t.Errorf("%s: %v", ct, got)
		}
	}
	if len(AllNFs()) != 16 || slices.Contains(AllNFs(), "sepp") {
		t.Errorf("AllNFs: %v", AllNFs())
	}
}

func TestUnitsAndRestartOrder(t *testing.T) {
	s, _ := site4GL2()
	en, dis := Units(s)
	wantEn := []string{NATUnit, DNSUnit, "open5gs-nrfd.service", "open5gs-scpd.service", "open5gs-hssd.service", "open5gs-pcrfd.service",
		"open5gs-upfd.service", "open5gs-sgwud.service", "open5gs-smfd.service", "open5gs-sgwcd.service", "open5gs-mmed.service", SpeedTestUnit}
	if !slices.Equal(en, wantEn) {
		t.Errorf("enable %v", en)
	}
	wantDis := []string{"open5gs-amfd.service", "open5gs-ausfd.service", "open5gs-udmd.service", "open5gs-udrd.service",
		"open5gs-pcfd.service", "open5gs-nssfd.service", "open5gs-bsfd.service", "open5gs-seppd.service", IPerfUnit}
	if !slices.Equal(dis, wantDis) {
		t.Errorf("disable %v", dis)
	}
	in := []string{"open5gs-mmed.service", "foo.service", "open5gs-amfd.service", "systemd-networkd.service",
		"open5gs-nrfd.service", "open5gs-mmed.service", "bar.service", "open5gs-udrd.service"}
	want := []string{"systemd-networkd.service", "open5gs-nrfd.service", "open5gs-udrd.service",
		"open5gs-amfd.service", "open5gs-mmed.service", "foo.service", "bar.service"}
	if got := RestartOrder(in); !slices.Equal(got, want) {
		t.Errorf("RestartOrder %v", got)
	}
}

func TestNetworkIntent(t *testing.T) {
	s, h := siteL2Both()
	n := Network(s)
	if len(n.Dummies) != 0 || n.Transit != nil || len(n.Advertise) != 0 || len(n.ExtraAddresses) != 2 {
		t.Fatalf("L2 intent %+v", n)
	}
	if got := n.Pending(h); !reflect.DeepEqual(got, []Binding{{Interface: "eth0", Address: "198.51.100.226/24"}}) {
		t.Errorf("Pending %+v", got)
	}

	s3, _ := siteL3Both()
	n3 := Network(s3)
	if n3.Transit.RouterID != "203.0.113.225" || n3.Transit.Interface != "ens19" || len(n3.ExtraAddresses) != 0 {
		t.Errorf("L3 transit %+v", n3.Transit)
	}
	// OSPF carries exactly the NF /32s and BIND's (the next free one, last),
	// never a UE pool.
	if len(n3.Advertise) != 17 || slices.ContainsFunc(n3.Advertise, func(a string) bool { return !strings.HasSuffix(a, "/32") }) ||
		n3.Advertise[16] != "10.10.50.113/32" {
		t.Errorf("OSPF advertisements %v", n3.Advertise)
	}
	if n3.BGP != nil {
		t.Errorf("BGP intent without BGP: %+v", n3.BGP)
	}
	// BGP announces only the DNNs marked Announce, in both modes: ims in
	// the L2 case; every DNN once EasyIMS is linked (the L3 case, which
	// also gained the xcap DNN).
	for _, c := range []struct {
		mk   func() (Site, HostFacts)
		want []string
	}{{siteL3BGP, []string{"10.60.0.0/24", "10.61.0.0/24", "10.46.0.0/16"}}, {siteL2BGP, []string{"10.61.0.0/24"}}} {
		sb, _ := c.mk()
		nb := Network(sb)
		if nb.BGP == nil || nb.BGP.ASN != DefaultCoreASN || !slices.Equal(nb.BGP.Announce, c.want) || len(nb.BGP.Neighbors) != 1 {
			t.Errorf("%s BGP intent %+v", sb.Network.Mode, nb.BGP)
		}
		for _, a := range nb.Advertise {
			if slices.Contains(c.want, a) || a == "10.60.0.0/24" {
				t.Errorf("%s: a UE pool is in the OSPF set %v", sb.Network.Mode, nb.Advertise)
			}
		}
		if got := AnnouncedPools(sb); !slices.Equal(got, c.want) {
			t.Errorf("AnnouncedPools %v", got)
		}
	}
}

func TestCloneIsDeep(t *testing.T) {
	s, _ := siteL3Both()
	s.Network.L2.N3 = &Binding{Interface: "x", Address: "1.2.3.4/24"}
	c := s.Clone()
	c.Identity.TACs[0] = 9
	c.Identity.Slices[0].SST = 9
	c.Network.L2.N3.Address = "changed"
	c.Network.L3.NFAddresses["amf"] = "changed"
	c.DNNs[1].PCSCF[0] = "changed"
	c.DNNs[0].DNS[0] = "changed"
	if s.Identity.TACs[0] == 9 || s.Identity.Slices[0].SST == 9 || s.Network.L2.N3.Address == "changed" ||
		s.Network.L3.NFAddresses["amf"] == "changed" || s.DNNs[1].PCSCF[0] == "changed" || s.DNNs[0].DNS[0] == "changed" {
		t.Fatal("Clone shares memory with the original")
	}
}

func TestRenderRefusesInvalid(t *testing.T) {
	s := defaultsL2(l2Host()) // N3 has no address yet
	if _, err := Render(s); err == nil || !strings.Contains(err.Error(), "network.l2.n3.address") {
		t.Errorf("Render of an invalid site: %v", err)
	}
	s2, _ := siteL2Both()
	s2.Network.NATInterface = ""
	if _, err := Render(s2); err == nil || !strings.Contains(err.Error(), "network.nat_interface") {
		t.Errorf("Render without a resolved NAT interface: %v", err)
	}
}

func TestRenderDeterministicAndScoped(t *testing.T) {
	for _, c := range propertyCases() {
		s, _ := c.make()
		a, err1 := Render(s)
		b, err2 := Render(s)
		if err1 != nil || err2 != nil || !reflect.DeepEqual(a, b) {
			t.Fatalf("%s: Render is not deterministic (%v %v)", c.name, err1, err2)
		}
		on := EnabledNFs(s.CoreType)
		for _, nf := range AllNFs() {
			has := slices.ContainsFunc(a, func(f File) bool { return f.Path == "/etc/open5gs/"+nf+".yaml" })
			if has != slices.Contains(on, nf) {
				t.Errorf("%s: %s.yaml rendered=%v enabled=%v", c.name, nf, has, slices.Contains(on, nf))
			}
		}
		for _, f := range a {
			if f.Mode != 0o644 || len(f.Units) == 0 || !strings.HasSuffix(f.Content, "\n") {
				t.Errorf("%s: %s mode %o units %v", c.name, f.Path, f.Mode, f.Units)
			}
		}
		// In L3 the L2 bindings must not leak into any file, and vice versa.
		// (BIND itself answers on 127.0.0.1, its only loopback.)
		if s.Network.Mode == ModeL3 {
			for _, f := range a {
				if strings.Contains(strings.ReplaceAll(f.Content, "127.0.0.1", ""), "127.0.0.") {
					t.Errorf("%s: %s still references a 127.0.0.x default", c.name, f.Path)
				}
			}
		}
	}
}

func TestNetworkNameQuoting(t *testing.T) {
	for _, name := range []string{"Open5GS", "Lab: core #1", `say "hi"`, "yes", "123", "a", "EasyOpen5GS Lab", "x-"} {
		var v struct{ N any }
		if err := yaml.Unmarshal([]byte("n: "+yamlScalar(name)+"\n"), &v.N); err != nil {
			t.Errorf("%q: %v", name, err)
			continue
		}
		m, _ := v.N.(map[string]any)
		if got, ok := m["n"].(string); !ok || got != name {
			t.Errorf("%q rendered as %s parses back as %#v", name, yamlScalar(name), m["n"])
		}
	}
	if yamlScalar("Open5GS") != "Open5GS" {
		t.Errorf("plain names should stay bare like the package default")
	}
}

func TestNATRules(t *testing.T) {
	s, _ := siteL3Both()
	s.DNNs[1].NAT = true
	s.Network.NATInterface = "ens18"
	fs, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fs {
		if f.Path == NATPath {
			if strings.Count(f.Content, "masquerade") != 2 || !strings.Contains(f.Content, `ip saddr 10.61.0.0/24 oifname "ens18" masquerade`) {
				t.Errorf("NAT file:\n%s", f.Content)
			}
		}
	}
	s.DNNs[0].NAT, s.DNNs[1].NAT = false, false
	s.Network.NATInterface = ""
	fs, err = Render(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fs {
		if f.Path == NATPath && strings.Contains(f.Content, "masquerade") {
			t.Errorf("NAT off still masquerades:\n%s", f.Content)
		}
	}
}

func TestSiteJSONShape(t *testing.T) {
	s, _ := siteL3Both()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{`"core_type"`, `"identity"`, `"network_full"`, `"mme_gid"`, `"amf_pointer"`, `"slices"`, `"mode"`,
		`"nat_interface"`, `"transit_interface"`, `"nf_addresses"`, `"ospf_priority"`, `"mtu_ignore"`, `"dnns"`, `"pcscf"`, `"announce"`, `"ims"`, `"pcscf_identity"`} {
		if !strings.Contains(string(b), k) {
			t.Errorf("JSON lacks %s", k)
		}
	}
	var back Site
	if err := json.Unmarshal(b, &back); err != nil || !reflect.DeepEqual(back, s) {
		t.Errorf("JSON round trip changed the site: %v", err)
	}
	if ps := Validate(s, labHost()); ps == nil {
		t.Errorf("Validate returned nil instead of an empty list")
	}
}

// A multihop BGP session sourced from a loopback the admin added (not in the
// plan): Validate with the host facts checks the address is on the host;
// Render, which validates without host facts, accepts it.
func TestBGPUpdateSourceOnAdminLoopback(t *testing.T) {
	s, h := siteL3EasyIMSFull()
	s.IMS.BGP.Address, s.IMS.BGP.Multihop, s.IMS.BGP.UpdateSource = "192.0.2.86", 2, "192.0.2.127"
	hasErr := func(ps []Problem) bool {
		for _, p := range ps {
			if p.Severity == SeverityError && strings.HasSuffix(p.Field, ".update_source") {
				return true
			}
		}
		return false
	}
	if !hasErr(Validate(s, h)) {
		t.Error("an update source on no host interface was accepted")
	}
	h.Interfaces = append(h.Interfaces, HostIf{Name: "dummy-bgp", Kind: "dummy", Addresses: []string{"192.0.2.127/32"}, Up: true})
	if ps := Validate(s, h); hasErr(ps) {
		t.Errorf("an update source on the host's loopback was refused: %v", ps)
	}
	if _, err := Render(s); err != nil {
		t.Errorf("Render refused an update source on an admin loopback: %v", err)
	}
}

// The HA link and the BGP loopback sit inside the service block on purpose:
// no overlap warning for them, still one for any other interface.
func TestBlockOverlapIgnoresHALinkAndLoopback(t *testing.T) {
	s, h := siteL3Both()
	s.Network.L3.Block = "192.0.2.96/27"
	has := func(ps []Problem) bool {
		for _, p := range ps {
			if p.Field == "network.l3.block" && p.Severity == SeverityWarning {
				return true
			}
		}
		return false
	}
	h.Interfaces = append(h.Interfaces, HostIf{Name: "ha0", Kind: "wireguard", Addresses: []string{"192.0.2.110/32"}, Up: true},
		HostIf{Name: "dummy-bgp", Kind: "dummy", Addresses: []string{"192.0.2.111/24"}, Up: true})
	if ps := Validate(s, h); has(ps) {
		t.Errorf("HA link / BGP loopback raised an overlap warning: %v", ps)
	}
	h.Interfaces = append(h.Interfaces, HostIf{Name: "ens20", Kind: "ethernet", Addresses: []string{"192.0.2.112/24"}, Up: true})
	if ps := Validate(s, h); !has(ps) {
		t.Errorf("an ordinary interface in the block raised no warning: %v", ps)
	}
}
