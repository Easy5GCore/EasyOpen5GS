package core

import (
	"maps"
	"math/rand/v2"
	"net/netip"
	"slices"
	"testing"
)

func TestAllocateLab(t *testing.T) {
	got, err := Allocate("10.10.50.96/27", EnabledNFs(CoreBoth), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"mme": "10.10.50.97", "sgwc": "10.10.50.98", "sgwu": "10.10.50.99", "smf": "10.10.50.100",
		"upf": "10.10.50.101", "hss": "10.10.50.102", "pcrf": "10.10.50.103", "amf": "10.10.50.104",
		"nrf": "10.10.50.105", "scp": "10.10.50.106", "ausf": "10.10.50.107", "udm": "10.10.50.108",
		"udr": "10.10.50.109", "pcf": "10.10.50.110", "nssf": "10.10.50.111", "bsf": "10.10.50.112",
	}
	if !maps.Equal(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}

func TestAllocateDeterministic(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	keep := map[string]string{"amf": "10.10.50.98", "udr": "10.9.9.9"}
	first, err := Allocate("10.10.50.96/27", EnabledNFs(CoreBoth), keep)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		nfs := EnabledNFs(CoreBoth)
		r.Shuffle(len(nfs), func(a, b int) { nfs[a], nfs[b] = nfs[b], nfs[a] })
		got, err := Allocate("10.10.50.96/27", append(nfs, nfs[0]), maps.Clone(keep))
		if err != nil || !maps.Equal(got, first) {
			t.Fatalf("run %d: %v %v, want %v", i, got, err, first)
		}
	}
}

func TestAllocateKeepsOverrides(t *testing.T) {
	block := netip.MustParsePrefix("10.10.50.96/27")
	keep := map[string]string{
		"amf":  "10.10.50.98",  // inside the block, would be sgwc's
		"udr":  "10.9.9.9",    // outside the block: still kept
		"mme":  " 10.10.50.97", // kept (trimmed)
		"sepp": "10.10.50.99",  // not requested: dropped, not reserved
		"hss":  "nonsense",    // invalid: reallocated
	}
	got, err := Allocate(block.String(), EnabledNFs(CoreBoth), keep)
	if err != nil {
		t.Fatal(err)
	}
	if got["amf"] != "10.10.50.98" || got["udr"] != "10.9.9.9" || got["mme"] != "10.10.50.97" {
		t.Fatalf("overrides not kept: %v", got)
	}
	if _, ok := got["sepp"]; ok {
		t.Fatalf("sepp allocated: %v", got)
	}
	if got["sgwc"] != "10.10.50.99" {
		t.Errorf("sgwc = %s, want the next free address 10.10.50.99", got["sgwc"])
	}
	seen := map[string]string{}
	for nf, a := range got {
		if prev, dup := seen[a]; dup {
			t.Errorf("%s and %s share %s", nf, prev, a)
		}
		seen[a] = nf
		ip := netip.MustParseAddr(a)
		if nf != "udr" && (!block.Contains(ip) || ip == block.Addr() || ip == netip.MustParseAddr("10.10.50.127")) {
			t.Errorf("%s got %s", nf, a)
		}
	}
	if len(got) != 16 {
		t.Errorf("%d NFs allocated", len(got))
	}
}

// Growing 4G to both keeps the 4G addresses when they are passed as keep.
func TestAllocateStableWhenGrowing(t *testing.T) {
	g4, _ := Allocate("10.10.50.96/27", EnabledNFs(Core4G), nil)
	both, err := Allocate("10.10.50.96/27", EnabledNFs(CoreBoth), g4)
	if err != nil {
		t.Fatal(err)
	}
	for nf, a := range g4 {
		if both[nf] != a {
			t.Errorf("%s moved from %s to %s", nf, a, both[nf])
		}
	}
}

func TestAllocateSizes(t *testing.T) {
	cases := []struct {
		block string
		nfs   []string
		ok    bool
	}{
		{"10.10.50.96/27", EnabledNFs(CoreBoth), true},
		{"10.10.50.96/28", EnabledNFs(Core5G), true}, // 14 usable for 11
		{"10.10.50.96/28", EnabledNFs(CoreBoth), false},
		{"10.10.50.96/29", EnabledNFs(Core4G), false},
		{"10.10.50.97/32", []string{"amf"}, true},
		{"10.10.50.96/31", []string{"amf", "upf"}, true},
		{"10.10.50.96/31", []string{"amf", "upf", "smf"}, false},
		{"255.255.255.254/31", []string{"amf", "upf", "smf"}, false},
		{"not-a-cidr", []string{"amf"}, false},
		{"2001:db8::/64", []string{"amf"}, false},
	}
	for _, c := range cases {
		got, err := Allocate(c.block, c.nfs, nil)
		if (err == nil) != c.ok {
			t.Errorf("%s for %d NFs: %v %v", c.block, len(c.nfs), got, err)
		}
		if c.ok && len(got) != len(slices.Compact(slices.Clone(c.nfs))) {
			t.Errorf("%s: %v", c.block, got)
		}
	}
	m, _ := Allocate("10.10.50.97/32", []string{"amf"}, nil)
	if m["amf"] != "10.10.50.97" {
		t.Errorf("/32 block: %v", m)
	}
}

func TestNormalizeAllocatesAndKeepsTypos(t *testing.T) {
	s, _ := siteL3Both()
	s.Network.L3.NFAddresses = map[string]string{"amf": "10.10.50.300", "smf": "10.10.50.120"}
	Normalize(&s)
	a := s.Network.L3.NFAddresses
	if a["amf"] != "10.10.50.300" || a["smf"] != "10.10.50.120" || a["mme"] != "10.10.50.97" || len(a) != 16 {
		t.Fatalf("NFAddresses after Normalize: %v", a)
	}
}

// BIND's L3 /32: the first free host of the block after the NFs', kept
// while it stays usable and no NF takes it.
func TestDNSAllocate(t *testing.T) {
	nfs, err := Allocate("10.10.50.96/27", EnabledNFs(CoreBoth), nil)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, block, cur, want string
		nfs                    map[string]string
	}{
		{"next free after 16 NFs", "10.10.50.96/27", "", "10.10.50.113", nfs},
		{"deterministic", "10.10.50.96/27", "", "10.10.50.113", maps.Clone(nfs)},
		{"keeps a user choice in the block", "10.10.50.96/27", "10.10.50.126", "10.10.50.126", nfs},
		{"keeps the one allocated before", "10.10.50.96/27", "10.10.50.113", "10.10.50.113", nfs},
		{"fills a gap the NFs leave", "10.10.50.96/27", "", "10.10.50.104", func() map[string]string {
			m := maps.Clone(nfs)
			m["amf"] = "10.10.50.120"
			return m
		}()},
		{"taken by an NF: moves", "10.10.50.96/27", "10.10.50.100", "10.10.50.113", nfs},
		{"outside the block: moves", "10.10.50.96/27", "10.9.9.9", "10.10.50.113", nfs},
		{"broadcast: moves", "10.10.50.96/27", "10.10.50.127", "10.10.50.113", nfs},
		{"typo kept for validation", "10.10.50.96/27", "10.10.50.x", "10.10.50.x", nfs},
		{"block too small", "10.10.50.96/28", "", "", map[string]string{
			"a": "10.10.50.97", "b": "10.10.50.98", "c": "10.10.50.99", "d": "10.10.50.100", "e": "10.10.50.101", "f": "10.10.50.102",
			"g": "10.10.50.103", "h": "10.10.50.104", "i": "10.10.50.105", "j": "10.10.50.106", "k": "10.10.50.107", "l": "10.10.50.108",
			"m": "10.10.50.109", "n": "10.10.50.110"}},
		{"no block", "", "", "", nfs},
	}
	for _, c := range cases {
		if got := DNSAllocate(c.block, c.nfs, c.cur); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// An L3 site saved before BIND had a /32 gets the next free one on
// Normalize; no NF address moves, and it stays put afterwards.
func TestNormalizeAddsDNSWithoutMovingNFs(t *testing.T) {
	s, _ := siteL3Both()
	Normalize(&s)
	before := maps.Clone(s.Network.L3.NFAddresses)
	s.Network.L3.DNSAddress = "" // a site from before
	Normalize(&s)
	if !maps.Equal(s.Network.L3.NFAddresses, before) {
		t.Fatalf("NF addresses moved: %v, was %v", s.Network.L3.NFAddresses, before)
	}
	if s.Network.L3.DNSAddress != "10.10.50.113" || DNSServiceAddress(s) != "10.10.50.113" {
		t.Fatalf("dns_address %q", s.Network.L3.DNSAddress)
	}
	Normalize(&s)
	if s.Network.L3.DNSAddress != "10.10.50.113" {
		t.Fatalf("dns_address moved on a second Normalize: %q", s.Network.L3.DNSAddress)
	}
	// L2 has none.
	s2, _ := siteL2Both()
	Normalize(&s2)
	if DNSServiceAddress(s2) != "" || IMSDNSAddress(s2) != "" {
		t.Fatalf("L2 dns %q %q", DNSServiceAddress(s2), IMSDNSAddress(s2))
	}
}
