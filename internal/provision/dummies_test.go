package provision

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paulmataruso/easyopen5gs/internal/core"
	"github.com/paulmataruso/easyopen5gs/internal/network"
)

// dummyOf is the interface an advertisement of pfx should point at: the
// dummy of m that holds it.
func dummyOf(m *network.Model, pfx string) string {
	for _, f := range m.Interfaces {
		if f.Kind == network.KindDummy && slices.Contains(f.Addresses, pfx) {
			return f.Name
		}
	}
	return ""
}

func l3Intent(t *testing.T) (core.NetIntent, core.HostFacts) {
	t.Helper()
	h := labHost()
	return core.Network(siteL3(h)), h
}

// Every core dummy is passive in FRR: one "ip ospf passive" per /32, each on
// its own interface.
func TestFRRPassivePerDummy(t *testing.T) {
	h := labHost()
	m, _, err := coreModel(labModel(), NetOwned{}, siteL3(h), h)
	if err != nil {
		t.Fatal(err)
	}
	m.Normalize()
	conf := network.RenderFRR(m, network.FRRInput{}).Conf
	n := 0
	for _, f := range m.Interfaces {
		if f.Kind != network.KindDummy {
			continue
		}
		n++
		a := strings.TrimSuffix(f.Addresses[0], "/32")
		want := fmt.Sprintf("interface %s\n", f.Name)
		i := strings.Index(conf, want)
		if i < 0 {
			t.Fatalf("no interface block for %s", f.Name)
		}
		blk := conf[i:]
		if j := strings.Index(blk[len(want):], "\ninterface "); j >= 0 {
			blk = blk[:len(want)+j]
		}
		if !strings.Contains(blk, "ip ospf passive "+a) || !strings.Contains(blk, "ip ospf area 0.0.0.0 "+a) {
			t.Errorf("%s not passive/announced:\n%s", f.Name, blk)
		}
	}
	if n != 17 {
		t.Fatalf("%d dummies", n)
	}
}

// A host deployed by the old version (eo5gs0) is migrated: the next deploy
// removes eo5gs0 and the network plan deletes the link.
func TestMigrateLegacyDummy(t *testing.T) {
	h := labHost()
	old := labModel()
	old.Interfaces = append(old.Interfaces, network.Interface{Name: core.LegacyDummyInterface, Kind: network.KindDummy, Enabled: true,
		Addresses: []string{"10.0.50.97/32", "10.0.50.98/32"}})
	m, owned, err := coreModel(old, NetOwned{Interfaces: []string{core.LegacyDummyInterface}}, siteL3(h), h)
	if err != nil {
		t.Fatal(err)
	}
	if findIf(&m, core.LegacyDummyInterface) != nil || findIf(&m, "dummy-mme") == nil || slices.Contains(owned.Interfaces, core.LegacyDummyInterface) {
		t.Fatalf("not migrated: %+v", owned.Interfaces)
	}
	p := network.MakePlan(old, m)
	if !slices.Contains(p.Delete, core.LegacyDummyInterface) {
		t.Fatalf("plan does not delete eo5gs0: %+v", p)
	}
	if slices.Contains(p.Delete, "dummy-mme") {
		t.Fatalf("plan deletes a new dummy: %+v", p)
	}
}

func handDummy(name string, addrs ...string) network.Interface {
	return network.Interface{Name: name, Kind: network.KindDummy, Enabled: true, Addresses: addrs}
}

func TestTakeOverDummies(t *testing.T) {
	in, h := l3Intent(t)
	mme, amf := in.Dummies[0].Addresses[0], ""
	for _, d := range in.Dummies {
		if d.NF == "amf" {
			amf = d.Addresses[0]
		}
	}
	base := labModel()
	base.Routing = &network.Routing{RouterID: "192.168.253.232", Transits: []network.Transit{}, Advertise: []network.Advertised{
		{Prefix: mme, Kind: network.AdvServiceAddress, Interface: "dummy-s1mme", Via: []string{"ospf"}},
	}, Import: network.ImportPolicy{Preset: network.ImportAll, Accept: []string{}}}

	t.Run("same and different name", func(t *testing.T) {
		cur := cloneModel(base)
		cur.Routing = base.Routing
		cur.Interfaces = append(cur.Interfaces, handDummy("dummy-amf", amf), handDummy("dummy-s1mme", mme))
		m, owned, err := addCore(cur, in, h)
		if err != nil {
			t.Fatal(err)
		}
		if findIf(&m, "dummy-s1mme") != nil || findIf(&m, "dummy-amf") == nil || !slices.Equal(findIf(&m, "dummy-amf").Addresses, []string{amf}) ||
			findIf(&m, "dummy-mme") == nil {
			t.Fatalf("interfaces: %+v", m.Interfaces)
		}
		if f := findIf(&m, "dummy-amf"); f.Description != coreDesc+" service address" || !slices.Contains(owned.Interfaces, "dummy-amf") {
			t.Fatalf("dummy-amf not the core's: %+v %v", f, owned.Interfaces)
		}
		want := "dummy-s1mme: taken over by the core; its " + mme + " moves to dummy-mme"
		if !slices.Contains(owned.Notes, want) || len(owned.Notes) != 2 {
			t.Fatalf("notes: %q", owned.Notes)
		}
		for _, a := range m.Routing.Advertise {
			if a.Prefix == mme && a.Interface != "dummy-mme" {
				t.Fatalf("advert still on %s", a.Interface)
			}
		}
		if !slices.Contains(owned.Advertise, mme) || strings.Count(strings.Join(owned.Advertise, " "), mme) != 1 {
			t.Fatalf("advert not owned once: %v", owned.Advertise)
		}
		if s := netSummary(siteL3(h), in, owned, NetOwned{}, m); !slices.Contains(s, want) {
			t.Fatalf("summary lacks the note: %q", s)
		}
	})
	t.Run("mixed addresses fail", func(t *testing.T) {
		cur := cloneModel(base)
		cur.Interfaces = append(cur.Interfaces, handDummy("dummy-amf", amf, "203.0.113.9/32"))
		_, _, err := addCore(cur, in, h)
		if err == nil || !strings.Contains(err.Error(), "remove it there first") {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("non-dummy name clash fails", func(t *testing.T) {
		cur := cloneModel(base)
		cur.Interfaces = append(cur.Interfaces, network.Interface{Name: "dummy-amf", Kind: network.KindEthernet, Enabled: true,
			Addresses: []string{"198.51.100.5/24"}})
		_, _, err := addCore(cur, in, h)
		if err == nil || !strings.Contains(err.Error(), "remove it there first") {
			t.Fatalf("err %v", err)
		}
	})
}

// The summary says FRR goes off only when no routing is left: routing the
// admin added (a BGP loopback's OSPF advertisement) keeps FRR running.
func TestNetSummaryFRROff(t *testing.T) {
	const off = "Turn dynamic routing (FRR) off"
	prev, owned := NetOwned{Routing: true}, NetOwned{}
	kept := network.Model{Routing: &network.Routing{Advertise: []network.Advertised{{Prefix: "192.0.2.127/32", Kind: network.AdvServiceAddress, Interface: "dummy-bgp", Via: []string{network.ProtoOSPF}}}}}
	if s := netSummary(core.Site{}, core.NetIntent{}, owned, prev, kept); slices.Contains(s, off) {
		t.Errorf("FRR reported off while the admin's routing stays: %q", s)
	}
	if s := netSummary(core.Site{}, core.NetIntent{}, owned, prev, network.Model{}); !slices.Contains(s, off) {
		t.Errorf("FRR not reported off when no routing is left: %q", s)
	}
}
