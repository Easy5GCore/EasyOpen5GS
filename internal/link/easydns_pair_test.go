package link

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyCore-HA/hanode"
	"github.com/Easy5GCore/EasyOpen5GS/internal/cluster"
)

// With an EasyIMS link and an EasyDNS link, each link keeps its own
// contact throttle: alternating calls do not rewrite the contact at every
// call (one cache for both links did).
func TestLinkContactPerLink(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	m := testManifest(t)
	r.pair(t, "192.0.2.10", &m)
	r.pairDNS(t, "192.0.2.53")
	ims, dns := r.linkOf(t, PeerEasyIMS), r.linkOf(t, PeerEasyDNS)
	call := func(l *Link) {
		t.Helper()
		if _, err := r.svc.LinkFor(ctx, l.PrincipalID); err != nil {
			t.Fatal(err)
		}
	}
	call(ims)
	call(dns)
	first := r.now
	for i := 0; i < 4; i++ {
		r.now = r.now.Add(time.Second)
		call(ims)
		call(dns)
	}
	for _, kind := range []string{PeerEasyIMS, PeerEasyDNS} {
		if got := r.linkOf(t, kind); got.LastContactAt == nil || !got.LastContactAt.Equal(first) {
			t.Errorf("%s: alternating calls rewrote the contact: %v", kind, got.LastContactAt)
		}
	}
	r.now = r.now.Add(touchEvery)
	call(dns)
	if got := r.linkOf(t, PeerEasyDNS); !got.LastContactAt.Equal(r.now) {
		t.Errorf("easydns contact after the window: %v", got.LastContactAt)
	}
	if got := r.linkOf(t, PeerEasyIMS); !got.LastContactAt.Equal(first) {
		t.Errorf("an EasyDNS call moved the EasyIMS contact: %v", got.LastContactAt)
	}
}

// On a core pair the DNS manifest is the same whichever node answers: both
// nodes' addresses in one order, the same instance ID (one replicated
// database), the same content hash and revision; the API nodes (with
// their roles) and the cluster are not content.
func TestDNSManifestPairStable(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	node := hanode.A
	r.svc.d.Pair = func(context.Context) *PairView { return &PairView{Node: pairNode(node)} }
	role := map[hanode.ID]string{hanode.A: "active", hanode.B: "standby"}
	r.svc.d.APINodes = func(context.Context) []CoreAPINode {
		return []CoreAPINode{{Node: "b", URL: "https://198.51.100.21:8443", Role: role[hanode.B]}, {Node: "a", URL: "https://198.51.100.20:8443", Role: role[hanode.A]}}
	}
	pulses := 0
	r.svc.d.Cluster = func(context.Context) *cluster.Model {
		pulses++
		return &cluster.Model{SchemaID: cluster.Schema, Reporter: string(node), Pairs: []cluster.Pair{{Kind: cluster.KindCore, Active: string(node)}}}
	}
	fromA, etagA, err := r.svc.DNSManifest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"198.51.100.20", "192.0.2.20", "198.51.100.47", "192.0.2.120", "198.51.100.21", "192.0.2.21", "198.51.100.130", "192.0.2.121"}
	if len(fromA.ClientAddresses) < len(want) || !slices.Equal(fromA.ClientAddresses[:len(want)], want) {
		t.Fatalf("client addresses %v, want %v first", fromA.ClientAddresses, want)
	}
	if len(fromA.APINodes) != 2 || fromA.APINodes[0].Node != "a" || fromA.Cluster == nil || fromA.Cluster.Reporter != "a" {
		t.Fatalf("api nodes %+v cluster %+v", fromA.APINodes, fromA.Cluster)
	}
	// A failover: node b answers, with the roles swapped.
	node = hanode.B
	role[hanode.A], role[hanode.B] = "standby", "active"
	r.now = r.now.Add(time.Minute)
	fromB, etagB, err := r.svc.DNSManifest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(fromA.ClientAddresses, fromB.ClientAddresses) {
		t.Errorf("client addresses differ by node:\n a %v\n b %v", fromA.ClientAddresses, fromB.ClientAddresses)
	}
	if fromA.InstanceID == "" || fromA.InstanceID != fromB.InstanceID {
		t.Errorf("instance IDs %q %q", fromA.InstanceID, fromB.InstanceID)
	}
	if etagA != etagB || fromA.Revision != fromB.Revision || DNSContentHash(*fromA) != DNSContentHash(*fromB) {
		t.Errorf("the failover moved the manifest: %s r%d, %s r%d", etagA, fromA.Revision, etagB, fromB.Revision)
	}
	if fromB.Cluster.Reporter != "b" || fromB.APINodes[0].Role != "standby" || pulses != 2 {
		t.Errorf("status not refreshed: %+v %+v", fromB.Cluster, fromB.APINodes)
	}
	// No host interface address of the answering node leaks in.
	for _, hi := range testHost().Interfaces {
		for _, a := range hi.Addresses {
			if slices.Contains(fromB.ClientAddresses, a) && !slices.Contains(want, a) {
				t.Errorf("host address %s in a pair's client addresses", a)
			}
		}
	}
}

// The core manifest's cluster is status: not part of the content hash.
func TestCoreManifestClusterNotContent(t *testing.T) {
	s := TargetSite(testSite(), testManifest(t), DefaultPolicy)
	m := pairManifest(t, s, &PairView{Node: pairNode(hanode.A), Role: "active", PeerRole: "standby"})
	h := ContentHash(m)
	m.Cluster = &cluster.Model{SchemaID: cluster.Schema, Pairs: []cluster.Pair{cluster.Absent(cluster.KindDNS, "EasyDNS")}}
	if ContentHash(m) != h {
		t.Error("the cluster changed the core manifest's content hash")
	}
	r := newRig(t)
	r.svc.d.Cluster = func(context.Context) *cluster.Model { return &cluster.Model{SchemaID: cluster.Schema} }
	got, _, err := r.svc.Manifest(context.Background())
	if err != nil || got.Cluster == nil || got.Cluster.SchemaID != cluster.Schema {
		t.Fatalf("manifest cluster: %+v %v", got, err)
	}
}
