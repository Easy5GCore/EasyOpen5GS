package core

// Lab host: management on ens18, an unaddressed transit NIC ens19.
func labHost() HostFacts {
	return HostFacts{
		Interfaces: []HostIf{
			{Name: "lo", Kind: "loopback", Addresses: []string{"127.0.0.1/8", "::1/128"}, Up: true},
			{Name: "ens18", Kind: "ethernet", MAC: "02:00:00:00:00:01", Addresses: []string{"198.51.100.225/24"}, Up: true},
			{Name: "ens19", Kind: "ethernet", MAC: "02:00:00:00:00:02", Up: true},
		},
		DefaultInterface: "ens18",
		MgmtAddress:      "198.51.100.225",
	}
}

// l2Host: a single-NIC host on eth0.
func l2Host() HostFacts {
	return HostFacts{
		Interfaces: []HostIf{
			{Name: "lo", Kind: "loopback", Addresses: []string{"127.0.0.1/8"}, Up: true},
			{Name: "eth0", Kind: "ethernet", MAC: "02:00:00:00:00:10", Addresses: []string{"198.51.100.225/24"}, Up: true},
		},
		DefaultInterface: "eth0",
		MgmtAddress:      "198.51.100.225/24",
	}
}

// siteL3Both is the lab plan: PLMN 001/01, routed, internet + ims.
func siteL3Both() (Site, HostFacts) {
	h := labHost()
	s := defaultsL2(h)
	s.Identity.MCC, s.Identity.MNC = "001", "01"
	s.Identity.NetworkFull, s.Identity.NetworkShort = "EasyOpen5GS Lab", "EO5GS"
	s.Network.Mode = ModeL3
	s.Network.L3.TransitAddress = "203.0.113.225/24"
	s.Network.L3.Block = "10.10.50.96/27"
	s.DNNs = []DNN{
		{Name: "internet", Subnet: "10.60.0.0/24", DNS: []string{"8.8.8.8", "1.1.1.1"}, MTU: 1400, NAT: true},
		{Name: "ims", Subnet: "10.61.0.0/24", DNS: []string{"8.8.8.8", "1.1.1.1"}, MTU: 1400, PCSCF: []string{"10.10.50.11"}},
	}
	Resolve(&s, h)
	return s, h
}

// siteL2Both: one NIC, N3 on a second address of eth0.
func siteL2Both() (Site, HostFacts) {
	h := l2Host()
	s := defaultsL2(h)
	s.Network.L2.N3.Address = "198.51.100.226/24"
	Resolve(&s, h)
	return s, h
}

// site4GL2: EPC only, S1-MME and S1-U on the management address.
func site4GL2() (Site, HostFacts) {
	h := l2Host()
	s := defaultsL2(h)
	s.CoreType = Core4G
	Resolve(&s, h)
	return s, h
}

// site5GL3: 5G SA routed, two slices, two TACs, AMF pointer set.
func site5GL3() (Site, HostFacts) {
	h := labHost()
	s := defaultsL2(h)
	s.CoreType = Core5G
	s.Identity.TACs = []int{1, 2}
	s.Identity.Slices = []Slice{{SST: 1}, {SST: 1, SD: "000001"}}
	s.Identity.AMFPointer = 1
	s.Network.Mode = ModeL3
	s.Network.L3.TransitAddress = "203.0.113.225/24"
	s.Network.L3.Block = "10.10.50.96/28"
	Resolve(&s, h)
	return s, h
}

// siteL3BGP is the lab plan next to EasyIMS: the ims pool announced over
// BGP to EasyIMS (AS 65010) with BFD, the PCRF peering with EasyIMS's
// P-CSCF on Rx, and the IMS domain forwarded to EasyIMS's DNS.
func siteL3BGP() (Site, HostFacts) {
	s, h := siteL3Both()
	s.DNNs[1].NAT, s.DNNs[1].Announce, s.DNNs[1].PCSCF = false, true, nil
	ims := IMSDefaults(s)
	ims.PCSCF = []string{"10.10.50.11"}
	ims.PCSCFAddress, ims.DNS = "10.10.50.14", "10.10.50.12"
	ims.BGP.Address = "203.0.113.210"
	ApplyIMS(&s, ims)
	Resolve(&s, h)
	return s, h
}

// siteL2BGP: one NIC, BGP to EasyIMS on the management subnet.
func siteL2BGP() (Site, HostFacts) {
	s, h := siteL2Both()
	s.DNNs = append(s.DNNs, DNN{Name: "ims", Subnet: "10.61.0.0/24", DNS: []string{"8.8.8.8"}, MTU: 1400, Announce: true})
	s.DNNs[0].Subnet = "10.60.0.0/24"
	s.DNNs[0].Gateway = ""
	s.BGP = &BGP{ASN: DefaultCoreASN, Neighbors: []BGPNeighbor{{Address: "198.51.100.233", RemoteASN: DefaultEasyIMSASN, Description: "EasyIMS"}}}
	Resolve(&s, h)
	return s, h
}

// docHost: documentation addresses only (RFC 5737): management on ens18,
// an unaddressed transit NIC ens19.
func docHost() HostFacts {
	return HostFacts{
		Interfaces: []HostIf{
			{Name: "lo", Kind: "loopback", Addresses: []string{"127.0.0.1/8", "::1/128"}, Up: true},
			{Name: "ens18", Kind: "ethernet", MAC: "02:00:00:00:00:21", Addresses: []string{"198.51.100.20/24"}, Up: true},
			{Name: "ens19", Kind: "ethernet", MAC: "02:00:00:00:00:22", Up: true},
		},
		DefaultInterface: "ens18",
		MgmtAddress:      "198.51.100.20",
	}
}

// docIMS is EasyIMS next to the core (documentation addresses): its P-CSCF,
// Rx and DNS, N5, Ut (xcap) and a BGP neighbor at bgp.
func docIMS(s Site, bgp string) IMS {
	ims := IMSDefaults(s)
	ims.PCSCF = []string{"192.0.2.70"}
	ims.PCSCFAddress, ims.DNS = "192.0.2.74", "192.0.2.72"
	ims.N5, ims.XCAP = true, true
	ims.BGP.Address = bgp
	return ims
}

// siteL2EasyIMS: L2, 4G and 5G, next to EasyIMS. The PCRF, the SCP and
// BIND also listen on the IMS-facing address 198.51.100.21 for EasyIMS.
func siteL2EasyIMS() (Site, HostFacts) {
	h := docHost()
	s := defaultsL2(h)
	s.Identity.MCC, s.Identity.MNC = "001", "01"
	s.Network.L2.N3.Address = "198.51.100.22/24"
	s.Network.L2.IMSFacing = &Binding{Interface: "ens18", Address: "198.51.100.21/24"}
	s.DNNs = []DNN{{Name: "internet", Subnet: "10.60.0.0/24", DNS: []string{"8.8.8.8"}, MTU: 1400, NAT: true}}
	ApplyIMS(&s, docIMS(s, "198.51.100.10"))
	Resolve(&s, h)
	return s, h
}

// siteL2PerNF: L2 with an address per function (4G and 5G, next to EasyIMS
// with a VoWiFi ePDG and its AAA server). Documentation addresses: the
// subnet 198.51.100.0/24 with the router at .1 and this host at .20, the
// functions from .30 and BIND after them.
func siteL2PerNF(ct string) func() (Site, HostFacts) {
	return func() (Site, HostFacts) {
		h := docHost()
		s := defaultsL2(h)
		s.CoreType = ct
		s.Identity.MCC, s.Identity.MNC = "001", "01"
		s.Network.L2 = &L2{PerNF: &L2PerNF{Interface: "ens18", Subnet: "198.51.100.0/24", Start: "198.51.100.30"}}
		s.DNNs = []DNN{{Name: "internet", Subnet: "10.60.0.0/24", DNS: []string{"8.8.8.8"}, MTU: 1400, NAT: true}}
		ims := docIMS(s, "198.51.100.10")
		ims.EPDG = "192.0.2.50"
		ims.AAAPeers = []AAAPeer{{Identity: "aaa.epc.mnc001.mcc001.3gppnetwork.org", Address: "192.0.2.80"}}
		ims.ShareMetrics = true
		ApplyIMS(&s, ims)
		Resolve(&s, h)
		// The NTP service address, as the planner proposes it.
		pn := s.Network.L2.PerNF
		pn.NTPAddress = NTPAllocate(pn.Subnet, pn.Start, pn.NFAddresses, pn.DNSAddress, "")
		return s, h
	}
}

// siteL3EasyIMSFull: L3, 4G and 5G, next to EasyIMS with every IMS
// setting: SMS over IMS, a VoWiFi AAA server on port 3869, metrics shared,
// EasyIMS's sources and networks, Ut (xcap).
func siteL3EasyIMSFull() (Site, HostFacts) {
	h := docHost()
	s := defaultsL2(h)
	s.Identity.MCC, s.Identity.MNC = "001", "01"
	s.Network.Mode = ModeL3
	s.Network.L3.TransitAddress = "203.0.113.20/24"
	s.Network.L3.Block = "192.0.2.96/27"
	s.DNNs = []DNN{{Name: "internet", Subnet: "10.60.0.0/24", DNS: []string{"8.8.8.8"}, MTU: 1400, NAT: true}}
	ims := docIMS(s, "203.0.113.10")
	ims.SMSOverIMS = "sip:smsc.ims.mnc001.mcc001.3gppnetwork.org:7090;transport=tcp"
	ims.AAAPeers = []AAAPeer{{Identity: "aaa.epc.mnc001.mcc001.3gppnetwork.org", Address: "192.0.2.80", Port: 3869}}
	ims.ShareMetrics = true
	ims.Sources = []string{"192.0.2.70", "192.0.2.72", "192.0.2.74", "203.0.113.10"}
	ims.Networks = []string{"192.0.2.64/27"}
	ApplyIMS(&s, ims)
	Resolve(&s, h)
	// The NTP service /32, as the planner proposes it (after BIND's).
	l3 := s.Network.L3
	l3.NTPAddress = NTPAllocate(l3.Block, "", l3.NFAddresses, DNSAllocate(l3.Block, l3.NFAddresses, l3.DNSAddress), "")
	return s, h
}

// siteL3TWAG is the full EasyIMS core with an ePDG (S2b options on) and
// trusted Wi-Fi: two TWAG nodes, the S2a options on and the wifi data network.
func siteL3TWAG() (Site, HostFacts) {
	s, h := siteL3EasyIMSFull()
	s.IMS.EPDG = "192.0.2.50"
	s.IMS.EPDGNodes = []string{"192.0.2.51", "192.0.2.52"}
	s.IMS.EPDGS2b = &EPDGS2b{ReplaceCrossPeer: true, PathFailureHold: 90}
	s.TWAG = TWAG{Enabled: true, Nodes: []string{"192.0.2.61", "192.0.2.62"}, S2a: &TWAGS2a{ReplaceCrossPeer: true, PeerRestartCleanup: true, PathFailureHold: 120}}
	d := WifiDNN(s)
	s.DNNs = append(s.DNNs, d)
	Normalize(&s)
	return s, h
}

// siteL3NativeUPF is the full EasyIMS core with the UPF's native data
// plane: four workers pinned to CPUs 4-7.
func siteL3NativeUPF() (Site, HostFacts) {
	s, h := siteL3EasyIMSFull()
	s.UPF = UPF{Backend: UPFNative, Workers: 4, CPUAffinity: []int{4, 5, 6, 7}, N6Steering: N6Fixed, ReceiveBatch: 16, TransmitBatch: 16}
	return s, h
}

// siteL3SpeedTest is the full EasyIMS core with the speed test on the
// internet DNN's gateway (the default) and the IMS DNN's, on port 8080.
func siteL3SpeedTest() (Site, HostFacts) {
	s, h := siteL3EasyIMSFull()
	s.SpeedTest = SpeedTest{DNNs: []string{"internet", "ims"}, Port: 8080}
	return s, h
}

// siteL3DNSClients is the full EasyIMS core serving phones' DNS: the ePDG
// name, a Wi-Fi network and a management network as DNS clients, the
// internet DNN handing out the core's DNS address (its pool joins the
// clients), and two local records (one inside a core zone, one outside).
func siteL3DNSClients() (Site, HostFacts) {
	s, h := siteL3EasyIMSFull()
	s.IMS.EPDG = "192.0.2.50"
	s.DNS = CoreDNS{
		Clients: []string{"198.51.100.128/25", "203.0.113.64/26"},
		Records: []DNSRecord{
			{Name: "wo.example.net", Address: "192.0.2.60"},
			{Name: "Portal.epc.mnc001.mcc001.pub.3gppnetwork.org.", Address: "192.0.2.61"},
		},
	}
	s.DNNs[0].DNS = []string{DNSServiceAddress(s), "8.8.8.8"}
	Resolve(&s, h)
	return s, h
}

type fixture struct {
	name string
	make func() (Site, HostFacts)
}

var goldenCases = []fixture{
	{"l3-both", siteL3Both},
	{"l2-both", siteL2Both},
	{"l2-4g", site4GL2},
	{"l3-5g", site5GL3},
	{"l3-easyims", siteL3BGP},
	{"l2-both-easyims", siteL2EasyIMS},
	{"l2-pernf", siteL2PerNF(CoreBoth)},
	{"l2-pernf-4g", siteL2PerNF(Core4G)},
	{"l3-easyims-full", siteL3EasyIMSFull},
	{"l3-native-upf", siteL3NativeUPF},
	{"l3-dns-clients", siteL3DNSClients},
	{"l3-speedtest", siteL3SpeedTest},
	{"l3-twag", siteL3TWAG},
}

// defaultsL2 is Defaults switched to L2: most fixtures are L2 plans, and
// the default mode for a new plan is L3.
func defaultsL2(h HostFacts) Site {
	s := Defaults(h)
	// The golden files predate the GTP-U buffers: they stay the kernel default here.
	s.UPF.ReceiveBuffer, s.SGWU.ReceiveBuffer = 0, 0
	s.Network.Mode = ModeL2
	return s
}
