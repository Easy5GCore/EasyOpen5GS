package core

import (
	"strings"
	"testing"
)

type want struct{ field, severity string }

func errAt(f string) want  { return want{f, SeverityError} }
func warnAt(f string) want { return want{f, SeverityWarning} }

func TestValidate(t *testing.T) {
	l2 := siteL2Both
	l3 := siteL3Both
	cases := []struct {
		name   string
		base   func() (Site, HostFacts)
		mut    func(s *Site, h *HostFacts)
		want   []want // each must be reported
		clean  bool   // no errors at all
		noWarn string // no problem at all on this field
	}{
		// Fixtures are clean.
		{name: "l2 both ok", base: l2, clean: true},
		{name: "l3 both ok", base: l3, clean: true},
		{name: "4g l2 ok without N2/N3", base: site4GL2, clean: true},
		{name: "5g l3 ok", base: site5GL3, clean: true},

		// Core and mode.
		{name: "core type", base: l2, mut: func(s *Site, _ *HostFacts) { s.CoreType = "6g" }, want: []want{errAt("core_type")}},
		{name: "mode", base: l2, mut: func(s *Site, _ *HostFacts) { s.Network.Mode = "l4" }, want: []want{errAt("network.mode")}},
		{name: "l3 without plan", base: l2, mut: func(s *Site, _ *HostFacts) { s.Network.Mode, s.Network.L3 = ModeL3, nil }, want: []want{errAt("network.l3")}},
		{name: "l2 without plan", base: l2, mut: func(s *Site, _ *HostFacts) { s.Network.L2 = nil }, want: []want{errAt("network.l2")}},

		// Identity.
		{name: "mcc 2 digits", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.MCC = "99" }, want: []want{errAt("identity.mcc")}},
		{name: "mcc letters", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.MCC = "abc" }, want: []want{errAt("identity.mcc")}},
		{name: "mnc 1 digit", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.MNC = "1" }, want: []want{errAt("identity.mnc")}},
		{name: "mnc 4 digits", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.MNC = "0011" }, want: []want{errAt("identity.mnc")}},
		{name: "mnc 3 digits leading zeros ok", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.MCC, s.Identity.MNC = "001", "001" }, clean: true},
		{name: "no tac", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.TACs = nil }, want: []want{errAt("identity.tacs")}},
		{name: "tac 0", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.TACs = []int{0} }, want: []want{errAt("identity.tacs[0]")}},
		{name: "tac over 16 bits with 4g", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.TACs = []int{70000} }, want: []want{errAt("identity.tacs[0]")}},
		{name: "tac 24 bits 5g only ok", base: site5GL3, mut: func(s *Site, _ *HostFacts) { s.Identity.TACs = []int{70000} }, clean: true},
		{name: "tac 25 bits", base: site5GL3, mut: func(s *Site, _ *HostFacts) { s.Identity.TACs = []int{1 << 24} }, want: []want{errAt("identity.tacs[0]")}},
		{name: "tac duplicate", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.TACs = []int{1, 1} }, want: []want{errAt("identity.tacs[1]")}},
		{name: "network name empty", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.NetworkFull = " " }, want: []want{errAt("identity.network_full")}},
		{name: "network name non-ascii", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.NetworkShort = "Réseau" }, want: []want{errAt("identity.network_short")}},
		{name: "network name with colon ok", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.NetworkFull = `Lab: "core" #1` }, clean: true},
		{name: "mme gid", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.MMEGID = 70000 }, want: []want{errAt("identity.mme_gid")}},
		{name: "mme code", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.MMECode = 256 }, want: []want{errAt("identity.mme_code")}},
		{name: "amf region", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.AMFRegion = 256 }, want: []want{errAt("identity.amf_region")}},
		{name: "amf set", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.AMFSet = 1024 }, want: []want{errAt("identity.amf_set")}},
		{name: "amf pointer", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.AMFPointer = 64 }, want: []want{errAt("identity.amf_pointer")}},
		{name: "no slice in 5g", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.Slices = nil }, want: []want{errAt("identity.slices")}},
		{name: "no slice in 4g ok", base: site4GL2, mut: func(s *Site, _ *HostFacts) { s.Identity.Slices = nil }, clean: true},
		{name: "sst 0", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.Slices = []Slice{{SST: 0}} }, want: []want{errAt("identity.slices[0].sst")}},
		{name: "sd short", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.Slices = []Slice{{SST: 1, SD: "12345"}} }, want: []want{errAt("identity.slices[0].sd")}},
		{name: "sd not hex", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.Slices = []Slice{{SST: 1, SD: "00000g"}} }, want: []want{errAt("identity.slices[0].sd")}},
		{name: "sd upper case ok", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.Slices = []Slice{{SST: 1, SD: "0xABCDEF"}} }, clean: true},
		{name: "eps only with a p-cscf ok", base: l3, mut: func(s *Site, _ *HostFacts) { s.Identity.EPSOnlyCombinedAttach = true }, clean: true, noWarn: "identity.eps_only_combined_attach"},
		{name: "eps only without ims warns", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.EPSOnlyCombinedAttach = true }, want: []want{warnAt("identity.eps_only_combined_attach")}},
		{name: "eps only with easyims ok", base: siteL3EasyIMSFull, mut: func(s *Site, _ *HostFacts) { s.Identity.EPSOnlyCombinedAttach = true }, clean: true, noWarn: "identity.eps_only_combined_attach"},
		{name: "slice duplicate", base: l2, mut: func(s *Site, _ *HostFacts) { s.Identity.Slices = []Slice{{SST: 1}, {SST: 1}} }, want: []want{errAt("identity.slices[1]")}},

		// L2.
		{name: "default n3 empty", base: func() (Site, HostFacts) { return defaultsL2(l2Host()), l2Host() }, want: []want{errAt("network.l2.n3.address")}},
		{name: "s1u equals n3 in both", base: l2, mut: func(s *Site, _ *HostFacts) { s.Network.L2.N3.Address = "198.51.100.225/24" }, want: []want{errAt("network.l2.n3.address")}},
		{name: "s1mme n2 s1u share ok", base: l2, clean: true},
		{name: "n3 equals n2 in 5g ok", base: l2, mut: func(s *Site, _ *HostFacts) { s.CoreType = Core5G; s.Network.L2.N3.Address = "198.51.100.225/24" }, clean: true},
		{name: "binding unknown interface", base: l2, mut: func(s *Site, _ *HostFacts) { s.Network.L2.S1MME.Interface = "eth9" }, want: []want{errAt("network.l2.s1mme.interface")}},
		{name: "binding no interface", base: l2, mut: func(s *Site, _ *HostFacts) { s.Network.L2.N2 = nil }, want: []want{errAt("network.l2.n2.interface")}},
		{name: "binding on owned interface", base: l2, mut: func(s *Site, _ *HostFacts) { s.Network.L2.N2.Interface = "ogstun" }, want: []want{errAt("network.l2.n2.interface")}},
		{name: "binding address on other interface", base: l2, mut: func(s *Site, h *HostFacts) {
			h.Interfaces = append(h.Interfaces, HostIf{Name: "eth1", Kind: "ethernet", Addresses: []string{"192.0.2.5/24"}})
			s.Network.L2.N3.Address = "192.0.2.5/24"
		}, want: []want{errAt("network.l2.n3.address")}},
		{name: "binding prefix differs from host", base: l2, mut: func(s *Site, _ *HostFacts) { s.Network.L2.S1MME.Address = "198.51.100.225/23" }, want: []want{errAt("network.l2.s1mme.address")}},
		{name: "binding loopback", base: l2, mut: func(s *Site, _ *HostFacts) { s.Network.L2.N3.Address = "127.0.0.7/8" }, want: []want{errAt("network.l2.n3.address")}},
		{name: "binding not cidr", base: l2, mut: func(s *Site, _ *HostFacts) { s.Network.L2.N3.Address = "198.51.100.300/24" }, want: []want{errAt("network.l2.n3.address")}},
		{name: "binding in ue pool", base: l2, mut: func(s *Site, _ *HostFacts) { s.Network.L2.N3.Address = "10.45.0.9/24" }, want: []want{errAt("network.l2.n3.address")}},

		// DNNs.
		{name: "no dnn", base: l2, mut: func(s *Site, _ *HostFacts) { s.DNNs = nil }, want: []want{errAt("dnns")}},
		{name: "internet missing", base: l2, mut: func(s *Site, _ *HostFacts) { s.DNNs[0].Name = "web" }, want: []want{errAt("dnns")}},
		{name: "dnn name", base: l2, mut: func(s *Site, _ *HostFacts) { s.DNNs[0].Name = "in ternet" }, want: []want{errAt("dnns[0].name")}},
		{name: "dnn duplicate", base: l3, mut: func(s *Site, _ *HostFacts) { s.DNNs[1].Name = "Internet" }, want: []want{errAt("dnns[1].name")}},
		{name: "dnn subnets overlap", base: l3, mut: func(s *Site, _ *HostFacts) { s.DNNs[1].Subnet = "10.60.0.128/25"; s.DNNs[1].Gateway = "" }, want: []want{errAt("dnns[1].subnet")}},
		{name: "dnn subnet overlaps host", base: l2, mut: func(s *Site, _ *HostFacts) { s.DNNs[0].Subnet = "198.51.0.0/16"; s.DNNs[0].Gateway = "" }, want: []want{errAt("dnns[0].subnet")}},
		{name: "dnn subnet not cidr", base: l2, mut: func(s *Site, _ *HostFacts) { s.DNNs[0].Subnet = "10.45.0.0" }, want: []want{errAt("dnns[0].subnet")}},
		{name: "dnn subnet too small", base: l2, mut: func(s *Site, _ *HostFacts) { s.DNNs[0].Subnet = "10.45.0.0/31" }, want: []want{errAt("dnns[0].subnet")}},
		{name: "dnn pool on our own ogstun ok", base: l2, mut: func(_ *Site, h *HostFacts) {
			h.Interfaces = append(h.Interfaces, HostIf{Name: "ogstun", Kind: "tun", Addresses: []string{"10.45.0.1/16"}})
		}, clean: true},
		{name: "gateway outside subnet", base: l2, mut: func(s *Site, _ *HostFacts) { s.DNNs[0].Gateway = "10.46.0.1" }, want: []want{errAt("dnns[0].gateway")}},
		{name: "gateway network address", base: l2, mut: func(s *Site, _ *HostFacts) { s.DNNs[0].Gateway = "10.45.0.0" }, want: []want{errAt("dnns[0].gateway")}},
		{name: "dns empty", base: l2, mut: func(s *Site, _ *HostFacts) { s.DNNs[0].DNS = nil }, want: []want{errAt("dnns[0].dns")}},
		{name: "dns bad", base: l2, mut: func(s *Site, _ *HostFacts) { s.DNNs[0].DNS = []string{"dns.google"} }, want: []want{errAt("dnns[0].dns[0]")}},
		{name: "dns differ warns", base: l3, mut: func(s *Site, _ *HostFacts) { s.DNNs[1].DNS = []string{"9.9.9.9"} }, want: []want{warnAt("dnns[1].dns")}},
		{name: "dns address typo", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.DNSAddress = "10.10.50.x" }, want: []want{errAt("network.l3.dns_address")}},
		// Outside the block (here in a UE pool), Normalize moves it to the
		// next free address of the block.
		{name: "dns address outside the block moves", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.DNSAddress = "10.60.0.9" }, clean: true},
		{name: "mtu range", base: l2, mut: func(s *Site, _ *HostFacts) { s.DNNs[0].MTU = 100 }, want: []want{errAt("dnns[0].mtu")}},
		{name: "mtu differ warns on the larger", base: l3, mut: func(s *Site, _ *HostFacts) { s.DNNs[1].MTU = 1300 }, want: []want{warnAt("dnns[0].mtu")}},
		{name: "mtu differ smallest wins", base: l3, mut: func(s *Site, _ *HostFacts) { s.DNNs[1].MTU = 1500 }, want: []want{warnAt("dnns[1].mtu")}},
		{name: "pcscf on internet warns", base: l2, mut: func(s *Site, _ *HostFacts) { s.DNNs[0].PCSCF = []string{"10.10.50.11"} }, want: []want{warnAt("dnns[0].pcscf")}},
		{name: "pcscf bad", base: l3, mut: func(s *Site, _ *HostFacts) { s.DNNs[1].PCSCF = []string{"pcscf"} }, want: []want{errAt("dnns[1].pcscf[0]")}},

		// NAT.
		{name: "nat interface unknown", base: l2, mut: func(s *Site, _ *HostFacts) { s.Network.NATInterface = "eth7" }, want: []want{errAt("network.nat_interface")}},
		{name: "nat interface ogstun", base: l2, mut: func(s *Site, _ *HostFacts) { s.Network.NATInterface = "ogstun" }, want: []want{errAt("network.nat_interface")}},
		{name: "nat interface unresolved", base: l2, mut: func(s *Site, h *HostFacts) { s.Network.NATInterface = ""; h.DefaultInterface = "" }, want: []want{errAt("network.nat_interface")}},
		{name: "nat interface empty resolves to default", base: l2, mut: func(s *Site, _ *HostFacts) { s.Network.NATInterface = "" }, clean: true},
		{name: "no nat no egress needed", base: l2, mut: func(s *Site, h *HostFacts) {
			s.Network.NATInterface, h.DefaultInterface = "", ""
			s.DNNs[0].NAT = false
		}, clean: true},

		// L3.
		{name: "duplicate /32", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.NFAddresses["amf"] = "10.10.50.100" }, want: []want{errAt("network.l3.nf_addresses.amf")}},
		{name: "/32 outside block warns", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.NFAddresses["amf"] = "10.10.51.1" }, want: []want{warnAt("network.l3.nf_addresses.amf")}},
		{name: "/32 on a host interface", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.NFAddresses["amf"] = "198.51.100.225" }, want: []want{errAt("network.l3.nf_addresses.amf")}},
		{name: "/32 already on our dummies ok", base: l3, mut: func(s *Site, h *HostFacts) {
			for nf, a := range s.Network.L3.NFAddresses {
				h.Interfaces = append(h.Interfaces, HostIf{Name: DummyName(nf), Kind: "dummy", Addresses: []string{a + "/32"}})
			}
		}, clean: true},
		{name: "/32 in transit subnet", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.NFAddresses["amf"] = "203.0.113.10" }, want: []want{errAt("network.l3.nf_addresses.amf")}},
		{name: "/32 in ue pool", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.NFAddresses["upf"] = "10.60.0.5" }, want: []want{errAt("network.l3.nf_addresses.upf")}},
		{name: "/32 not an address", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.NFAddresses["amf"] = "10.10.50.300" }, want: []want{errAt("network.l3.nf_addresses.amf")}},
		{name: "/32 loopback", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.NFAddresses["amf"] = "127.0.0.5" }, want: []want{errAt("network.l3.nf_addresses.amf")}},
		{name: "no block no addresses", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.Block, s.Network.L3.NFAddresses = "", nil }, want: []want{errAt("network.l3.block"), errAt("network.l3.nf_addresses.mme")}},
		{name: "block too small", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.Block = "10.10.50.96/29" }, want: []want{errAt("network.l3.block")}},
		{name: "block overlaps transit", base: l3, mut: func(s *Site, _ *HostFacts) {
			s.Network.L3.Block, s.Network.L3.NFAddresses = "203.0.113.0/27", nil
		}, want: []want{errAt("network.l3.block")}},
		{name: "block overlaps mgmt warns", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.Block = "198.51.0.0/16" }, want: []want{warnAt("network.l3.block")}},
		{name: "transit missing", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.TransitInterface = "" }, want: []want{errAt("network.l3.transit_interface")}},
		{name: "transit unknown", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.TransitInterface = "ens99" }, want: []want{errAt("network.l3.transit_interface")}},
		{name: "transit on mgmt warns", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.TransitInterface = "ens18" }, want: []want{warnAt("network.l3.transit_interface")}},
		{name: "transit address on another interface", base: l3, mut: func(_ *Site, h *HostFacts) {
			h.Interfaces = append(h.Interfaces, HostIf{Name: "ens20", Kind: "ethernet", Addresses: []string{"203.0.113.225/24"}})
		}, want: []want{errAt("network.l3.transit_address")}},
		{name: "transit address already on transit ok", base: l3, mut: func(_ *Site, h *HostFacts) {
			h.Interfaces[2].Addresses = []string{"203.0.113.225/24"}
		}, clean: true},
		{name: "transit /32", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.TransitAddress = "203.0.113.225/32" }, want: []want{errAt("network.l3.transit_address")}},
		{name: "transit not cidr", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.TransitAddress = "203.0.113.225" }, want: []want{errAt("network.l3.transit_address")}},
		{name: "transit overlaps mgmt subnet", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.TransitAddress = "198.51.100.230/24" }, want: []want{errAt("network.l3.transit_address")}},
		{name: "area bad", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.Area = "backbone" }, want: []want{errAt("network.l3.area")}},
		{name: "area number ok", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.Area = "0" }, clean: true},
		{name: "dead not above hello", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.Dead = 10 }, want: []want{errAt("network.l3.dead")}},
		{name: "hello range", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.Hello = -1 }, want: []want{errAt("network.l3.hello")}},
		{name: "priority range", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.OSPFPriority = 300 }, want: []want{errAt("network.l3.ospf_priority")}},
		{name: "md5 without key", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.Auth = "md5" }, want: []want{errAt("network.l3.auth_key")}},
		{name: "md5 with key ok", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.Auth, s.Network.L3.AuthKey = "MD5", "s3cret" }, clean: true},
		{name: "auth unknown", base: l3, mut: func(s *Site, _ *HostFacts) { s.Network.L3.Auth = "sha256" }, want: []want{errAt("network.l3.auth")}},
		{name: "host checks skipped without facts", base: l3, mut: func(_ *Site, h *HostFacts) { *h = HostFacts{DefaultInterface: "ens18"} }, clean: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, h := c.base()
			if c.mut != nil {
				c.mut(&s, &h)
			}
			ps := Validate(s, h)
			if c.clean && HasErrors(ps) {
				t.Fatalf("unexpected errors: %+v", ps)
			}
			for _, p := range ps {
				if c.noWarn != "" && p.Field == c.noWarn {
					t.Errorf("unexpected %s on %s: %s", p.Severity, p.Field, p.Message)
				}
			}
			for _, w := range c.want {
				found := false
				for _, p := range ps {
					if p.Field == w.field && p.Severity == w.severity && strings.TrimSpace(p.Message) != "" {
						found = true
					}
				}
				if !found {
					t.Errorf("want %s on %s, got %+v", w.severity, w.field, ps)
				}
			}
		})
	}
}

// Validate must not modify its input.
func TestValidateDoesNotMutate(t *testing.T) {
	s, h := siteL2Both()
	s.Network.NATInterface = ""
	s.DNNs[0].Gateway = ""
	before := s.Clone()
	Validate(s, h)
	if s.Network.NATInterface != before.Network.NATInterface || s.DNNs[0].Gateway != "" {
		t.Fatalf("Validate changed its input")
	}
}
