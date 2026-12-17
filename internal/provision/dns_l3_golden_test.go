package provision

import (
	"flag"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paulmataruso/easyopen5gs/internal/core"
	"github.com/paulmataruso/easyopen5gs/internal/network"
)

var updateDNSGolden = flag.Bool("update-dns-golden", false, "rewrite testdata/l3-dns-*.golden")

// siteL3IMS is the lab's L3 core with the EasyIMS settings on.
func siteL3IMS(h core.HostFacts) core.Site {
	s := siteL3(h)
	ims := core.IMSDefaults(s)
	ims.PCSCF = []string{"192.0.2.70"}
	ims.PCSCFAddress, ims.DNS = "192.0.2.74", "192.0.2.72"
	ims.BGP.Address = "192.168.253.210"
	core.ApplyIMS(&s, ims)
	core.Resolve(&s, h)
	core.Normalize(&s)
	return s
}

// The L3 DNS /32 end to end: the dummy holds it, OSPF advertises it with
// the NF /32s (never a UE pool), the firewall opens DNS on it to EasyIMS
// only, and BIND listens on it with the easyims ACL.
func TestL3DNSGolden(t *testing.T) {
	h := labHost()
	s := siteL3IMS(h)
	if ps := core.Validate(s, h); core.HasErrors(ps) {
		t.Fatalf("site invalid: %+v", ps)
	}
	m, _, err := coreModel(labModel(), NetOwned{}, s, h)
	if err != nil {
		t.Fatal(err)
	}
	m.Firewall = network.DefaultFirewall()
	m.Firewall.MgmtSources = []string{"172.16.0.0/24"}
	m.Normalize()
	files := map[string]string{
		"l3-dns-firewall.nft": network.RenderFirewall(m, Bindings(s), map[string][]string{"core": core.IMSPeers(s)}),
		"l3-dns-frr.conf":     network.RenderFRR(m, network.FRRInput{}).Conf,
	}
	// OSPF carries BIND's /32 like the NFs'; no UE pool ever.
	frr := files["l3-dns-frr.conf"]
	if !strings.Contains(frr, " ip ospf area 0.0.0.0 10.0.50.113\n") {
		t.Error("OSPF lacks BIND's /32")
	}
	for _, d := range s.DNNs {
		p, err := netip.ParsePrefix(d.Subnet)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(frr, "ip ospf area 0.0.0.0 "+strings.TrimSuffix(p.Addr().String(), ".0")) {
			t.Errorf("UE pool %s in OSPF", d.Subnet)
		}
	}
	fs, err := core.Render(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fs {
		if f.Path == core.BindOptionsPath {
			files["l3-dns-named.conf.options"] = f.Content
		}
	}
	if len(files) != 3 {
		t.Fatalf("named.conf.options not rendered")
	}
	for name, got := range files {
		path := filepath.Join("testdata", name+".golden")
		if *updateDNSGolden {
			if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%v (run go test ./internal/provision -run TestL3DNSGolden -update-dns-golden)", err)
		}
		if string(want) != got {
			t.Errorf("%s differs from its golden (run go test ./internal/provision -run TestL3DNSGolden -update-dns-golden)", name)
		}
	}
}
