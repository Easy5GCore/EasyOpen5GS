package core

import (
	"slices"
	"strings"
	"testing"
)

func easyDNSSite() (Site, HostFacts) {
	s, h := siteL3DNSClients()
	s.DNNs[1].DNS = []string{s.IMS.DNS}
	s = WithEasyDNS(s, []string{"192.0.2.30", "192.0.2.31"}, "192.0.2.40")
	return s, h
}

func fileOf(t *testing.T, files []File, path string) File {
	t.Helper()
	for _, f := range files {
		if f.Path == path {
			return f
		}
	}
	t.Fatalf("%s is not rendered", path)
	return File{}
}

func TestDNSModeUnitsAndFiles(t *testing.T) {
	local, _ := siteL3DNSClients()
	en, dis := Units(local)
	if !slices.Contains(en, DNSUnit) || slices.Contains(dis, DNSUnit) {
		t.Fatalf("local: BIND enabled %v disabled %v", en, dis)
	}
	s, _ := easyDNSSite()
	if !EasyDNSMode(s) || DNSMode(s) != DNSModeEasyDNS || DNSMode(local) != DNSModeLocal {
		t.Fatal("mode")
	}
	// BIND keeps running in easydns mode: a forward-only cache for this
	// host, holding no zone.
	en, dis = Units(s)
	if !slices.Contains(en, DNSUnit) || slices.Contains(dis, DNSUnit) {
		t.Fatalf("easydns: BIND enabled %v disabled %v", en, dis)
	}
	files, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	if r := fileOf(t, files, ResolvedDropIn).Content; !strings.Contains(r, "DNS=127.0.0.1\n") {
		t.Fatalf("resolver drop-in:\n%s", r)
	}
	o := fileOf(t, files, BindOptionsPath).Content
	for _, want := range []string{"listen-on port 53 { 127.0.0.1; };", "allow-query { localhost; };", "forward only;", "forwarders { 192.0.2.30; 192.0.2.31; };", "allow-recursion { localhost; };"} {
		if !strings.Contains(o, want) {
			t.Errorf("options lack %q:\n%s", want, o)
		}
	}
	if strings.Contains(o, "acl ") || strings.Contains(o, DNSServiceAddress(s)) {
		t.Errorf("the cache answers others:\n%s", o)
	}
	if l := fileOf(t, files, BindLocalPath).Content; strings.Contains(l, "zone ") {
		t.Errorf("BIND still holds zones:\n%s", l)
	}
	for _, f := range files {
		if IsZoneFile(f.Path) {
			t.Errorf("zone file %s rendered in easydns mode", f.Path)
		}
	}
	// Local mode keeps BIND in the drop-ins.
	lf, _ := Render(local)
	if !strings.Contains(fileOf(t, lf, ResolvedDropIn).Content, "DNS=127.0.0.1") {
		t.Fatal("local resolver drop-in changed")
	}
}

func TestDNSModeAddressAndUEDNS(t *testing.T) {
	local, h := siteL3DNSClients()
	addr := DNSServiceAddress(local)
	if addr == "" {
		t.Fatal("no DNS /32 in the fixture")
	}
	if !slices.ContainsFunc(Network(local).Dummies, func(d DummyIntent) bool { return d.NF == DummyDNS }) {
		t.Fatal("local: no DNS dummy")
	}
	s, _ := easyDNSSite()
	n := Network(s)
	if slices.ContainsFunc(n.Dummies, func(d DummyIntent) bool { return d.NF == DummyDNS }) || slices.Contains(n.Advertise, addr+"/32") {
		t.Fatalf("easydns: the DNS /32 is still on the host: %+v %v", n.Dummies, n.Advertise)
	}
	// The address stays the core's in the plan (EasyDNS adopts it).
	if DNSServiceAddress(s) != addr {
		t.Fatal("the plan lost its DNS address")
	}
	// UE DNS: on L3 the phones keep the core's DNS /32 (EasyDNS takes it
	// over as a floating address), so nothing changes for the SMF.
	if got := DNNDNS(s, s.DNNs[0]); strings.Join(got, ",") != addr+",8.8.8.8" {
		t.Fatalf("internet DNS %v", got)
	}
	if got := DNNDNS(local, local.DNNs[0]); strings.Join(got, ",") != addr+",8.8.8.8" {
		t.Fatalf("local internet DNS %v", got)
	}
	if strings.Join(SMFDNS(s), ",") != strings.Join(SMFDNS(local), ",") {
		t.Fatalf("SMFDNS differs: %v vs %v", SMFDNS(s), SMFDNS(local))
	}
	lf, _ := Render(local)
	files, _ := Render(s)
	if fileOf(t, files, "/etc/open5gs/smf.yaml").Content != fileOf(t, lf, "/etc/open5gs/smf.yaml").Content {
		t.Fatal("smf.yaml differs between local and easydns mode")
	}
	found := false
	for _, p := range Validate(s, h) {
		if p.Field == "dnns" && strings.Contains(p.Message, "first 2 IPv4 DNS servers") {
			found = true
		}
	}
	if !found {
		t.Fatal("no two-slot warning")
	}
}

func TestDNSModeValidation(t *testing.T) {
	s, h := easyDNSSite()
	bad := func(mut func(*Site), field string) {
		t.Helper()
		c := s.Clone()
		mut(&c)
		for _, p := range Validate(c, h) {
			if p.Severity == SeverityError && p.Field == field {
				return
			}
		}
		t.Errorf("no error on %s", field)
	}
	bad(func(c *Site) { c.DNS.Servers = nil }, "dns.servers")
	bad(func(c *Site) { c.DNS.Servers = []string{"192.0.2.1", "192.0.2.2", "192.0.2.3"} }, "dns.servers")
	bad(func(c *Site) { c.DNS.Servers = []string{"nope"} }, "dns.servers[0]")
	bad(func(c *Site) { c.DNS.Mode = "other" }, "dns.mode")
	for _, p := range Validate(s, h) {
		if p.Severity == SeverityError && strings.HasPrefix(p.Field, "dns.") {
			t.Errorf("%s: %s", p.Field, p.Message)
		}
	}
	// Normalize keeps local as empty and trims the servers.
	c := s.Clone()
	c.DNS.Mode, c.DNS.Servers = " Local ", []string{" 192.0.2.30 "}
	Normalize(&c)
	if c.DNS.Mode != "" || c.DNS.Servers[0] != "192.0.2.30" {
		t.Fatalf("normalize: %q %v", c.DNS.Mode, c.DNS.Servers)
	}
	if l := WithEasyDNS(s, nil, ""); EasyDNSMode(l) || l.DNS.Servers != nil {
		t.Fatal("WithEasyDNS(nil) is not local")
	}
}

// The EasyDNS nodes as BGP neighbors: they join the speaker and learn the
// pools whose phones ask the core's DNS, besides the announced ones.
func TestDNSPeers(t *testing.T) {
	s, h := siteL3DNSClients()
	internet := s.DNNs[0]
	pool := strings.TrimSpace(internet.Subnet)
	if got := EasyDNSPools(s); !slices.Contains(got, pool) {
		t.Fatalf("pools %v, want %s", got, pool)
	}
	before := AnnouncedPools(s)
	if slices.Contains(before, pool) && !internet.Announce {
		t.Fatal("the internet pool is announced before EasyDNS is a neighbor")
	}
	lo := strings.TrimSuffix(Network(s).Advertise[0], "/32") // one of the core's own /32s
	s.DNS.BGP = []BGPNeighbor{
		{Address: "192.0.2.30", RemoteASN: 65020, BFD: true, Multihop: 2, UpdateSource: lo},
		{Address: "192.0.2.31", RemoteASN: 65020, BFD: true, Multihop: 2, UpdateSource: lo},
	}
	n := Network(s)
	if n.BGP == nil || !slices.Contains(n.BGP.Announce, pool) {
		t.Fatalf("announce %+v", n.BGP)
	}
	for _, p := range before {
		if !slices.Contains(n.BGP.Announce, p) {
			t.Errorf("%s is no longer announced", p)
		}
	}
	var addrs []string
	for _, nb := range n.BGP.Neighbors {
		addrs = append(addrs, nb.Address+"/"+nb.Description)
	}
	if !slices.Contains(addrs, "192.0.2.30/EasyDNS") || !slices.Contains(addrs, "192.0.2.31/EasyDNS") {
		t.Fatalf("neighbors %v", addrs)
	}
	if !slices.Equal(DNSPeers(s), []string{"192.0.2.30", "192.0.2.31"}) {
		t.Fatal("DNSPeers")
	}
	for _, p := range Validate(s, h) {
		if p.Severity == "error" && strings.HasPrefix(p.Field, "dns.bgp") {
			t.Errorf("%s: %s", p.Field, p.Message)
		}
	}
	c := s.Clone()
	c.DNS.BGP[0].Address = "192.0.2.99"
	if s.DNS.BGP[0].Address != "192.0.2.30" {
		t.Fatal("Clone shares dns.bgp")
	}
}

// On an L2 core there is no DNS /32 to move: in easydns mode the core's DNS
// address becomes EasyDNS's floating recursive address, never ns1 or ns2.
func TestDNSModeL2UsesRecursiveFloat(t *testing.T) {
	local, h := siteL2EasyIMS()
	if DNSServiceAddress(local) != "" {
		t.Fatal("L2 has a DNS /32")
	}
	own := DNSAddress(local)
	if own == "" {
		t.Fatal("no DNS address in the fixture")
	}
	local.DNNs[0].DNS = []string{own, "8.8.8.8"}
	s := WithEasyDNS(local, []string{"192.0.2.30", "192.0.2.31"}, "192.0.2.40")
	if got := DNNDNS(s, s.DNNs[0]); strings.Join(got, ",") != "192.0.2.40,8.8.8.8" {
		t.Fatalf("L2 internet DNS %v", got)
	}
	if got := DNNDNS(local, local.DNNs[0]); strings.Join(got, ",") != own+",8.8.8.8" {
		t.Fatalf("local DNS %v", got)
	}
	// Without the float the plan does not validate.
	s.DNS.Recursive = ""
	found := false
	for _, p := range Validate(s, h) {
		if p.Severity == SeverityError && p.Field == "dns.recursive" {
			found = true
		}
	}
	if !found {
		t.Fatal("no dns.recursive error on L2")
	}
}
