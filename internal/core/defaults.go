package core

import (
	"slices"
	"strings"

	"github.com/Easy5GCore/EasyOpen5GS/internal/speedtest"
)

// Default values (the Open5GS package's test PLMN and identities).
const (
	DefaultMCC    = "999"
	DefaultMNC    = "70"
	DefaultMTU    = 1400
	DefaultArea   = "0.0.0.0"
	DefaultHello  = 10
	DefaultDead   = 40
	DefaultDNN    = "internet"
	DefaultUEPool = "10.45.0.0/16"
	AuthNone      = "none"
	// DefaultSourceNF is the NF whose /32 sources the host's traffic to
	// OSPF-learned destinations (it runs in every core type).
	DefaultSourceNF = "scp"
	AuthMD5         = "md5"
	defaultNetFull  = "Open5GS"
	defaultNetShrt  = "Next"
)

// DefaultDNS are the DNS servers a new DNN starts with.
var DefaultDNS = []string{"8.8.8.8", "1.1.1.1"}

// Defaults is the wizard's starting point on this host: both cores, PLMN
// 999/70, TAC 1, slice SST 1, DNN internet 10.45.0.0/16 with NAT, L2 mode
// with S1-MME, S1-U and N2 on the management address and N3 left empty on
// the same interface (the S1-U and N3 GTP-U servers cannot share an IP),
// and an L3 sub-plan prefilled with OSPF defaults and a suggested transit
// interface.
func Defaults(h HostFacts) Site {
	mgmtIf, mgmt := mgmtBinding(h)
	b := func(addr string) *Binding { return &Binding{Interface: mgmtIf, Address: addr} }
	s := Site{
		CoreType: CoreBoth,
		Identity: Identity{
			MCC: DefaultMCC, MNC: DefaultMNC, TACs: []int{1},
			NetworkFull: defaultNetFull, NetworkShort: defaultNetShrt,
			MMEGID: 2, MMECode: 1, AMFRegion: 2, AMFSet: 1, AMFPointer: 0,
			Slices: []Slice{{SST: 1}},
		},
		Network: Networking{
			Mode: ModeL3,
			L2:   &L2{S1MME: b(mgmt), S1U: b(mgmt), N2: b(mgmt), N3: b("")},
			L3: &L3{
				TransitInterface: suggestTransit(h), Area: DefaultArea,
				OSPFPriority: 0, Hello: DefaultHello, Dead: DefaultDead, Auth: AuthNone,
			},
			NATInterface: h.DefaultInterface,
		},
		DNNs: []DNN{{
			Name: DefaultDNN, Subnet: DefaultUEPool, Gateway: "10.45.0.1",
			DNS: slices.Clone(DefaultDNS), MTU: DefaultMTU, NAT: true,
		}},
		UPF:  UPF{Backend: UPFSocket, N6Steering: N6Fixed, ReceiveBuffer: DefaultGTPUReceiveBuffer},
		SGWU: SGWU{Backend: UPFSocket, ReceiveBuffer: DefaultGTPUReceiveBuffer},
		IMS:  IMS{DNN: DefaultIMSDNN, PCSCF: []string{}, Networks: []string{}, PCSCFPort: DefaultPCSCFPort},
	}
	// N3 can't share S1-U's address: a second host address, when there is
	// exactly one, is N3's.
	// (FillN3 only works on an L2 plan, so the L2 half is filled first: the
	// wizard starts in L3, and switching to L2 finds N3 ready.)
	s.Network.Mode = ModeL2
	FillN3(&s, h)
	s.Network.Mode = ModeL3
	return s
}

// Defaults of the BGP speaker (the lab's: the core is AS 65030, EasyIMS
// AS 65010).
const (
	DefaultCoreASN    = 65030
	DefaultEasyIMSASN = 65010
)

// mgmtBinding finds the management interface and its address as CIDR.
func mgmtBinding(h HostFacts) (string, string) {
	ifName := h.DefaultInterface
	ip := cidrIP(h.MgmtAddress)
	for _, hi := range h.Interfaces {
		for _, a := range hi.Addresses {
			if ip != "" && cidrIP(a) == ip && strings.Contains(a, "/") {
				return hi.Name, a
			}
		}
	}
	if strings.Contains(h.MgmtAddress, "/") {
		return ifName, strings.TrimSpace(h.MgmtAddress)
	}
	for _, hi := range h.Interfaces {
		if hi.Name != ifName {
			continue
		}
		for _, a := range hi.Addresses {
			if _, ok := parseV4Prefix(a); ok {
				return ifName, a
			}
		}
	}
	return ifName, ""
}

// suggestTransit is the first ethernet interface other than the default
// one that has no address.
func suggestTransit(h HostFacts) string {
	for _, hi := range h.Interfaces {
		if isEthernet(hi.Kind) && hi.Name != h.DefaultInterface && len(hi.Addresses) == 0 {
			return hi.Name
		}
	}
	return ""
}

func isEthernet(kind string) bool {
	k := strings.ToLower(kind)
	return k == "ethernet" || k == "ether"
}

// Normalize tidies a site in place: trims and lower-cases enumerations,
// fills blank defaults (core type, mode, OSPF timers, MTU, gateway),
// canonicalises DNN subnets, clears the L2 bindings the core type does not
// use and, in L3, allocates a /32 to every enabled NF that has none
// (keeping the existing ones). It never needs host facts.
func Normalize(s *Site) {
	s.CoreType = strings.ToLower(strings.TrimSpace(s.CoreType))
	if s.CoreType == "" {
		s.CoreType = CoreBoth
	}
	id := &s.Identity
	id.MCC, id.MNC = strings.TrimSpace(id.MCC), strings.TrimSpace(id.MNC)
	id.NetworkFull, id.NetworkShort = strings.TrimSpace(id.NetworkFull), strings.TrimSpace(id.NetworkShort)
	for i := range id.Slices {
		sd := strings.ToLower(strings.TrimSpace(id.Slices[i].SD))
		id.Slices[i].SD = strings.TrimPrefix(sd, "0x")
	}
	normalizeExtraPLMNs(id)

	u := &s.UPF
	u.Backend = strings.ToLower(strings.TrimSpace(u.Backend))
	if u.Backend == "" {
		u.Backend = UPFSocket
	}
	u.N6Steering = strings.ToLower(strings.TrimSpace(u.N6Steering))
	if u.N6Steering == "" {
		u.N6Steering = N6Fixed
	}

	g := &s.SGWU
	g.Backend = strings.ToLower(strings.TrimSpace(g.Backend))
	if g.Backend == "" {
		g.Backend = UPFSocket
	}

	st := &s.SpeedTest
	st.DNNs = trimAll(st.DNNs)
	if st.Port == 0 {
		st.Port = speedtest.DefaultPort
	}

	s.IPerf.DNNs = trimAll(s.IPerf.DNNs)

	n := &s.Network
	n.Mode = strings.ToLower(strings.TrimSpace(n.Mode))
	if n.Mode == "" {
		n.Mode = ModeL3
	}
	n.NATInterface = strings.TrimSpace(n.NATInterface)
	if l2 := n.L2; l2 != nil {
		for _, b := range []**Binding{&l2.S1MME, &l2.S1U, &l2.N2, &l2.N3, &l2.IMSFacing} {
			if *b != nil {
				(*b).Interface = strings.TrimSpace((*b).Interface)
				(*b).Address = strings.TrimSpace((*b).Address)
			}
		}
		// The IMS-facing address is kept for every core type (and while
		// the EasyIMS settings are off); an empty one is none.
		if f := l2.IMSFacing; f != nil && f.Interface == "" && f.Address == "" {
			l2.IMSFacing = nil
		}
		if pn := l2.PerNF; pn != nil {
			normalizePerNF(s, pn)
		}
		if !has4G(s.CoreType) {
			l2.S1MME, l2.S1U = nil, nil
		}
		if !has5G(s.CoreType) {
			l2.N2, l2.N3 = nil, nil
		}
	}
	if l3 := n.L3; l3 != nil {
		l3.TransitInterface = strings.TrimSpace(l3.TransitInterface)
		l3.TransitAddress = strings.TrimSpace(l3.TransitAddress)
		l3.Block = strings.TrimSpace(l3.Block)
		l3.Area = strings.TrimSpace(l3.Area)
		if l3.Area == "" {
			l3.Area = DefaultArea
		}
		if l3.Hello == 0 {
			l3.Hello = DefaultHello
		}
		if l3.Dead == 0 {
			l3.Dead = 4 * l3.Hello
		}
		l3.Auth = strings.ToLower(strings.TrimSpace(l3.Auth))
		if l3.Auth == "" {
			l3.Auth = AuthNone
		}
		l3.SourceNF = strings.ToLower(strings.TrimSpace(l3.SourceNF))
		if l3.SourceNF == "" {
			l3.SourceNF = DefaultSourceNF
		}
		for k, v := range l3.NFAddresses {
			l3.NFAddresses[k] = strings.TrimSpace(v)
		}
		if p, ok := parseV4Prefix(l3.Block); ok {
			l3.Block = p.Masked().String()
			if m, err := Allocate(l3.Block, EnabledNFs(s.CoreType), l3.NFAddresses); err == nil {
				// Keep what the user typed but is not an address, so
				// validation reports it instead of it being replaced.
				for nf, v := range l3.NFAddresses {
					if _, ok := m[nf]; ok && v != "" && v != m[nf] {
						m[nf] = v
					}
				}
				l3.NFAddresses = m
			}
			l3.DNSAddress = DNSAllocate(l3.Block, l3.NFAddresses, l3.DNSAddress)
		}
		// The NTP service address is never allocated here (see L3.NTPAddress).
		l3.NTPAddress = strings.TrimSpace(l3.NTPAddress)
	}

	if b := s.BGP; b != nil {
		for i := range b.Neighbors {
			nb := &b.Neighbors[i]
			nb.Address = strings.TrimSpace(nb.Address)
			nb.UpdateSource = strings.TrimSpace(nb.UpdateSource)
			nb.Description = strings.TrimSpace(nb.Description)
			if nb.ClearPassword {
				nb.Password, nb.PasswordSet = "", false
			}
		}
	}
	ims := &s.IMS
	ims.DNN = strings.TrimSpace(ims.DNN)
	if ims.DNN == "" {
		ims.DNN = DefaultIMSDNN
	}
	ims.PCSCF = trimAll(ims.PCSCF)
	ims.Networks = trimAll(ims.Networks)
	if ims.Networks == nil {
		ims.Networks = []string{}
	}
	ims.SMSOverIMS = strings.TrimSpace(ims.SMSOverIMS)
	for i := range ims.AAAPeers {
		a := &ims.AAAPeers[i]
		a.Identity = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(a.Identity), "."))
		a.Address = strings.TrimSpace(a.Address)
	}
	if ims.AAAPeers == nil {
		ims.AAAPeers = []AAAPeer{}
	}
	ims.EPDG = strings.TrimSpace(ims.EPDG)
	ims.EPDGNodes = trimAll(ims.EPDGNodes)
	ims.EPDGSWu = trimAll(ims.EPDGSWu)
	if len(ims.EPDGNodes) == 0 {
		ims.EPDGNodes = nil
	}
	if len(ims.EPDGSWu) == 0 {
		ims.EPDGSWu = nil
	}
	if ims.EPDGS2b != nil && *ims.EPDGS2b == (EPDGS2b{}) {
		ims.EPDGS2b = nil
	}
	normalizeTWAG(&s.TWAG)
	s.DNS.Clients = trimAll(s.DNS.Clients)
	if s.DNS.Clients == nil {
		s.DNS.Clients = []string{}
	}
	for i := range s.DNS.Records {
		r := &s.DNS.Records[i]
		r.Name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(r.Name), "."))
		r.Address = strings.TrimSpace(r.Address)
		r.Type = strings.ToUpper(strings.TrimSpace(r.Type))
		if r.Type == "A" {
			r.Type = ""
		}
		r.Data = strings.Join(strings.Fields(r.Data), " ")
	}
	if s.DNS.Records == nil {
		s.DNS.Records = []DNSRecord{}
	}
	s.DNS.Mode = strings.ToLower(strings.TrimSpace(s.DNS.Mode))
	if s.DNS.Mode == DNSModeLocal {
		s.DNS.Mode = ""
	}
	s.DNS.Servers = trimAll(s.DNS.Servers)
	s.DNS.Recursive = strings.TrimSpace(s.DNS.Recursive)
	for i := range s.DNS.BGP {
		nb := &s.DNS.BGP[i]
		nb.Address = strings.TrimSpace(nb.Address)
		nb.UpdateSource = strings.TrimSpace(nb.UpdateSource)
		nb.Description = strings.TrimSpace(nb.Description)
	}
	if len(s.DNS.BGP) == 0 {
		s.DNS.BGP = nil
	}
	ims.Sources = trimAll(ims.Sources)
	if ims.Sources == nil {
		ims.Sources = []string{}
	}
	ims.PCSCFIdentity = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(ims.PCSCFIdentity), "."))
	ims.PCSCFAddress = strings.TrimSpace(ims.PCSCFAddress)
	ims.DNS = strings.TrimSpace(ims.DNS)
	if ims.PCSCFPort == 0 {
		ims.PCSCFPort = DefaultPCSCFPort
	}
	if nb := ims.BGP; nb != nil {
		nb.Address = strings.TrimSpace(nb.Address)
		nb.UpdateSource = strings.TrimSpace(nb.UpdateSource)
		nb.Description = strings.TrimSpace(nb.Description)
		if nb.ClearPassword {
			nb.Password, nb.PasswordSet = "", false
		}
	}

	for i := range s.DNNs {
		d := &s.DNNs[i]
		d.Name = strings.TrimSpace(d.Name)
		// The EasyIMS settings name the IMS and xcap DNNs' purposes.
		if d.Purpose == "" && ims.Enabled {
			switch {
			case strings.EqualFold(d.Name, ims.DNN):
				d.Purpose = DNNPurposeIMS
			case ims.XCAP && strings.EqualFold(d.Name, XCAPDNN):
				d.Purpose = DNNPurposeUt
			}
		}
		// The data network called wifi is the trusted Wi-Fi pool (twag.go).
		if d.Purpose == "" && strings.EqualFold(d.Name, WifiDNNName) {
			d.Purpose = DNNPurposeWifi
		}
		d.Subnet = strings.TrimSpace(d.Subnet)
		d.Gateway = strings.TrimSpace(d.Gateway)
		if p, ok := parseV4Prefix(d.Subnet); ok {
			d.Subnet = p.Masked().String()
			if d.Gateway == "" {
				d.Gateway = firstHost(p).String()
			}
		}
		if d.MTU == 0 {
			d.MTU = DefaultMTU
		}
		d.DNS = trimAll(d.DNS)
		d.PCSCF = trimAll(d.PCSCF)
	}
}

// Resolve normalizes s and fills what depends on the host: an empty NAT
// egress becomes the default-route interface.
func Resolve(s *Site, h HostFacts) {
	Normalize(s)
	if s.Network.NATInterface == "" {
		s.Network.NATInterface = h.DefaultInterface
	}
}

func trimAll(in []string) []string {
	var out []string
	for _, v := range in {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// normalizePerNF trims the per-NF L2 plan and, once the subnet and the start
// address are valid, gives every enabled NF that has none the next free
// address from the start (keeping the ones it has), and BIND the next after
// them. Nothing is allocated without a start: the planner never assumes .1.
func normalizePerNF(s *Site, pn *L2PerNF) {
	pn.Interface = strings.TrimSpace(pn.Interface)
	pn.Subnet = strings.TrimSpace(pn.Subnet)
	pn.Start = strings.TrimSpace(pn.Start)
	pn.DNSAddress = strings.TrimSpace(pn.DNSAddress)
	pn.NTPAddress = strings.TrimSpace(pn.NTPAddress)
	for k, v := range pn.NFAddresses {
		pn.NFAddresses[k] = strings.TrimSpace(v)
	}
	p, ok := parseV4Prefix(pn.Subnet)
	if !ok {
		return
	}
	pn.Subnet = p.Masked().String()
	if st, ok := parseV4(pn.Start); !ok || !p.Contains(st) {
		return
	}
	if m, err := AllocateFrom(pn.Subnet, pn.Start, EnabledNFs(s.CoreType), pn.NFAddresses); err == nil {
		for nf, v := range pn.NFAddresses {
			if _, ok := m[nf]; ok && v != "" && v != m[nf] {
				m[nf] = v // not an address (or the user's own): validation reports it
			}
		}
		pn.NFAddresses = m
	}
	pn.DNSAddress = DNSAllocateFrom(pn.Subnet, pn.Start, pn.NFAddresses, pn.DNSAddress)
}
