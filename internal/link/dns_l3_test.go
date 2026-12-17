package link

import (
	"slices"
	"testing"
	"time"

	"github.com/paulmataruso/easyopen5gs/internal/core"
)

// L3: the core manifest names BIND's own /32 (advertised into OSPF) as the
// DNS server EasyIMS forwards the epc/5gc zones to, with no
// link.dns_local_only warning; the IMS view (GET /core/ims) agrees.
func TestCoreManifestL3DNS(t *testing.T) {
	s := TargetSite(testSite(), testManifest(t), DefaultPolicy)
	core.Normalize(&s)
	want := core.DNSServiceAddress(s)
	if want == "" || core.IMSViewOf(s).DNSAddress != want {
		t.Fatalf("dns address %q, view %q", want, core.IMSViewOf(s).DNSAddress)
	}
	m := BuildCoreManifest(ManifestInput{Site: s, Deployed: true, Host: testHost(), Now: time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)})
	if !slices.Equal(m.DNS.Servers, []string{want}) {
		t.Errorf("dns.servers %v, want [%s]", m.DNS.Servers, want)
	}
	for _, w := range m.Warnings {
		if w.Code == "link.dns_local_only" {
			t.Errorf("warning %s in L3 with BIND's /32", w.Code)
		}
	}
}

// A plan in force deployed before network.l3.dns_address existed: Normalize
// allocates the address, but it is not on the interface yet, so the
// manifest leaves dns.servers empty and says link.dns_pending.
func TestCoreManifestL3DNSPending(t *testing.T) {
	s := TargetSite(testSite(), testManifest(t), DefaultPolicy)
	core.Normalize(&s)
	addr := core.DNSServiceAddress(s)
	old := s.Clone()
	old.Network.L3.DNSAddress = ""
	m := BuildCoreManifest(ManifestInput{Site: old, Deployed: true, Host: testHost(), Now: time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)})
	if len(m.DNS.Servers) != 0 {
		t.Errorf("dns.servers %v before the address is deployed", m.DNS.Servers)
	}
	if slices.Contains(m.Egress, addr) {
		t.Errorf("egress lists the undeployed DNS address %s", addr)
	}
	found := false
	for _, w := range m.Warnings {
		found = found || w.Code == "link.dns_pending"
	}
	if !found {
		t.Errorf("no link.dns_pending warning: %+v", m.Warnings)
	}
}
