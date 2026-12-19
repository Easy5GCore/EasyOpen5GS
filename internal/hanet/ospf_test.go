package hanet

import (
	"context"
	"net/netip"
	"os"
	"strings"
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/ha"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

// The samples are FRR 10.5.1's real output (`show ip ospf neighbor json`
// and `show ip ospf database router json`) from a core node, with the
// addresses replaced by documentation ranges: the node's transit address is
// 198.51.100.229, its floating addresses 192.0.2.30-47, the DR 203.0.113.201
// and the BDR 198.51.100.2.
func sample(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func floatingSample() map[netip.Addr]bool {
	out := map[netip.Addr]bool{}
	for _, a := range []string{"192.0.2.30", "192.0.2.31", "192.0.2.32", "192.0.2.33", "192.0.2.34", "192.0.2.35", "192.0.2.36", "192.0.2.37",
		"192.0.2.38", "192.0.2.39", "192.0.2.40", "192.0.2.41", "192.0.2.42", "192.0.2.43", "192.0.2.44", "192.0.2.45", "192.0.2.46"} {
		out[netip.MustParseAddr(a)] = true
	}
	return out
}

func TestFullWithDR(t *testing.T) {
	nb := sample(t, "ospf-neighbor-full-dr.json")
	transit := netip.MustParseAddr("198.51.100.229")
	if full, err := FullWithDR(nb, transit); err != nil || !full {
		t.Fatalf("Full with the DR and the BDR: %v %v", full, err)
	}
	// Only the DR left Full: still adjacent to the DR.
	onlyDR := strings.Replace(nb, `"nbrState":"Full\/Backup"`, `"nbrState":"Init\/Backup"`, 1)
	if full, _ := FullWithDR(onlyDR, transit); !full {
		t.Error("Full with the DR alone counts")
	}
	// Neither the DR nor the BDR Full (the DROthers are 2-Way by design).
	none := strings.Replace(onlyDR, `"nbrState":"Full\/DR"`, `"nbrState":"ExStart\/DR"`, 1)
	if full, _ := FullWithDR(none, transit); full {
		t.Error("an adjacency that is not Full counts")
	}
	// Another interface than the transit does not count.
	if full, _ := FullWithDR(nb, netip.MustParseAddr("198.51.100.230")); full {
		t.Error("an adjacency on another interface counts")
	}
	// Full, but with a neighbor that is neither DR nor BDR (a point-to-point
	// or a mis-elected segment): not what the rule asks.
	other := strings.ReplaceAll(strings.ReplaceAll(nb, `"role":"DR"`, `"role":"DROther"`), `"role":"Backup"`, `"role":"DROther"`)
	if full, _ := FullWithDR(other, transit); full {
		t.Error("Full with a DROther counts")
	}
	if full, err := FullWithDR(`{}`, transit); full || err != nil {
		t.Errorf("no neighbors: %v %v", full, err)
	}
	if full, err := FullWithDR("", transit); full || err != nil {
		t.Errorf("empty output: %v %v", full, err)
	}
	if _, err := FullWithDR("not json", transit); err == nil {
		t.Error("garbage accepted")
	}
}

func TestPeerStubsGone(t *testing.T) {
	db := sample(t, "ospf-database-router.json")
	fl := floatingSample()
	// The sample's router 198.51.100.229 is a core that still announces the
	// floating /32s as stub links: as the peer's, its stubs are not gone.
	if gone, err := PeerStubsGone(db, netip.MustParseAddr("198.51.100.229"), fl); err != nil || gone {
		t.Fatalf("a peer that announces the floating stubs: gone=%v %v", gone, err)
	}
	// Another router's LSA (the IMS node, with its own stubs and the
	// transit) has none of the core's floating addresses.
	if gone, err := PeerStubsGone(db, netip.MustParseAddr("198.51.100.220"), fl); err != nil || !gone {
		t.Fatalf("a peer without the stubs: gone=%v %v", gone, err)
	}
	// No LSA of the peer at all (it flushed it, or never had one).
	if gone, err := PeerStubsGone(db, netip.MustParseAddr("198.51.100.99"), fl); err != nil || !gone {
		t.Fatalf("no LSA: gone=%v %v", gone, err)
	}
	// One floating stub left among the others is enough.
	one := map[netip.Addr]bool{netip.MustParseAddr("192.0.2.47"): true}
	if gone, _ := PeerStubsGone(db, netip.MustParseAddr("198.51.100.229"), one); gone {
		t.Error("the loopback stub (192.0.2.47) is in the LSA")
	}
	// The peer's own loopback is not a floating address and may stay.
	delete(fl, netip.MustParseAddr("192.0.2.47"))
	if gone, _ := PeerStubsGone(db, netip.MustParseAddr("198.51.100.229"), map[netip.Addr]bool{netip.MustParseAddr("192.0.2.200"): true}); !gone {
		t.Error("a stub that is not floating blocks the cost reset")
	}
	if _, err := PeerStubsGone("{", netip.MustParseAddr("198.51.100.229"), fl); err == nil {
		t.Error("garbage accepted")
	}
}

func TestOSPFFromVtysh(t *testing.T) {
	h, n := newHost(t)
	n.node.Transit = netip.MustParseAddr("198.51.100.229")
	n.node.Peer.Transit = netip.MustParseAddr("198.51.100.229") // the sample's router is the "peer"
	run := &answers{h: h, out: map[string]string{
		"vtysh -c show ip ospf neighbor json":        sample(t, "ospf-neighbor-full-dr.json"),
		"vtysh -c show ip ospf database router json": sample(t, "ospf-database-router.json"),
	}}
	n.run = run
	n.src = srcFunc(func(r network.HA) network.RoleFiles {
		if r.Active {
			t.Error("the floating set is read for a standby view")
		}
		return network.RoleFiles{Floating: map[string][]string{"x.network": {"192.0.2.30/32", "192.0.2.32/32"}}}
	})
	o, err := n.OSPF(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !o.Full || o.PeerStubsGone {
		t.Fatalf("%+v", o)
	}
	var _ ha.OSPF = o
}

// answers replies to commands by their text.
type answers struct {
	h   *host
	out map[string]string
}

func (a *answers) Run(ctx context.Context, name string, args ...string) (string, error) {
	if s, ok := a.out[name+" "+strings.Join(args, " ")]; ok {
		return s, nil
	}
	return a.h.Run(ctx, name, args...)
}
