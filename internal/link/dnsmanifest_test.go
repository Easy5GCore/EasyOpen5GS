package link

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

// siteDNSClients is the core's l3-dns-clients golden plan (internal/core
// fixtures_test.go): L3, 4G and 5G next to EasyIMS, with DNS clients, an
// ePDG and two local records.
func siteDNSClients() (core.Site, core.HostFacts) {
	h := testHost()
	h.Interfaces[0].Addresses = []string{"127.0.0.1/8", "::1/128"}
	h.Interfaces[1].MAC, h.Interfaces[2].MAC = "02:00:00:00:00:21", "02:00:00:00:00:22"
	s := core.Defaults(h)
	s.UPF.ReceiveBuffer, s.SGWU.ReceiveBuffer = 0, 0
	s.Identity.MCC, s.Identity.MNC = "001", "01"
	s.Network.Mode = core.ModeL3
	s.Network.L3.TransitAddress = "203.0.113.20/24"
	s.Network.L3.Block = "192.0.2.96/27"
	s.DNNs = []core.DNN{{Name: "internet", Subnet: "10.60.0.0/24", DNS: []string{"8.8.8.8"}, MTU: 1400, NAT: true}}
	ims := core.IMSDefaults(s)
	ims.PCSCF = []string{"192.0.2.70"}
	ims.PCSCFAddress, ims.DNS = "192.0.2.74", "192.0.2.72"
	ims.N5, ims.XCAP = true, true
	ims.BGP.Address = "203.0.113.10"
	ims.SMSOverIMS = "sip:smsc.ims.mnc001.mcc001.3gppnetwork.org:7090;transport=tcp"
	ims.AAAPeers = []core.AAAPeer{{Identity: "aaa.epc.mnc001.mcc001.3gppnetwork.org", Address: "192.0.2.80", Port: 3869}}
	ims.ShareMetrics = true
	ims.Sources = []string{"192.0.2.70", "192.0.2.72", "192.0.2.74", "203.0.113.10"}
	ims.Networks = []string{"192.0.2.64/27"}
	core.ApplyIMS(&s, ims)
	core.Resolve(&s, h)
	s.IMS.EPDG = "192.0.2.50"
	s.DNS = core.CoreDNS{
		Clients: []string{"198.51.100.128/25", "203.0.113.64/26"},
		Records: []core.DNSRecord{
			{Name: "wo.example.net", Address: "192.0.2.60"},
			{Name: "Portal.epc.mnc001.mcc001.pub.3gppnetwork.org.", Address: "192.0.2.61"},
		},
	}
	s.DNNs[0].DNS = []string{core.DNSServiceAddress(s), "8.8.8.8"}
	core.Resolve(&s, h)
	return s, h
}

// zoneRecords reads a zone file's records as "name type rdata" with
// absolute names (the SOA aside).
func zoneRecords(zone, content string) []string {
	abs := func(n string) string {
		if n == "@" {
			return zone + "."
		}
		return n + "." + zone + "."
	}
	var out []string
	for _, line := range strings.Split(content, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || f[1] != "IN" || f[2] == "SOA" || strings.HasPrefix(line, ";") {
			continue
		}
		data := f[3]
		if f[2] == "NS" {
			data = abs(data)
		}
		out = append(out, fmt.Sprintf("%s %s %s", abs(f[0]), f[2], data))
	}
	return out
}

// GET /link/dns for the l3-dns-clients golden plan: the zones of
// named.conf.local in its order, each with exactly its zone file's records.
func TestDNSManifestL3DNSClients(t *testing.T) {
	s, h := siteDNSClients()
	files, err := core.Render(s)
	if err != nil {
		t.Fatal(err)
	}
	rendered := map[string]string{}
	golden := filepath.Join("..", "core", "testdata", "golden", "l3-dns-clients")
	for _, f := range files {
		if f.Path != core.BindLocalPath && !core.IsZoneFile(f.Path) {
			continue
		}
		rendered[f.Path] = f.Content
		// The plan here is the golden one: the same BIND files.
		g, err := os.ReadFile(filepath.Join(golden, strings.TrimPrefix(f.Path, "/")))
		if err != nil || string(g) != f.Content {
			t.Fatalf("%s differs from the l3-dns-clients golden file (%v)", f.Path, err)
		}
	}
	m := BuildDNSManifest(DNSManifestInput{Site: s, Deployed: true, Host: h, InstanceID: "i", Version: "test", Revision: 3,
		Now: time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)})
	if m.SchemaID != DNSSchema || !m.Deployed || m.Mode != core.ModeL3 || m.PLMN.MCC != "001" || m.Domains.FiveGC != "5gc.mnc001.mcc001.3gppnetwork.org" {
		t.Fatalf("header %+v", m)
	}
	var names []string
	for _, x := range regexp.MustCompile(`(?m)^zone "([^"]+)"`).FindAllStringSubmatch(rendered[core.BindLocalPath], -1) {
		names = append(names, x[1])
	}
	var got []string
	total := 0
	for _, z := range m.Zones {
		got = append(got, z.Name)
		var recs []string
		for _, r := range z.Records {
			recs = append(recs, fmt.Sprintf("%s %s %s", r.Name, r.Type, r.RData))
			ip, err := netip.ParseAddr(r.RData)
			if host := err == nil && ip.IsLoopback(); (r.Scope == "host-local") != host || r.TTL != 300 || r.Rule == "" || r.Reason == "" {
				t.Errorf("%s: %+v", z.Name, r)
			}
		}
		total += len(recs)
		if file := zoneRecords(z.Name, rendered[core.BindZoneDir+"/db."+z.Name]); !slices.Equal(recs, file) {
			t.Errorf("%s:\n manifest %v\n file     %v", z.Name, recs, file)
		}
		if z.SOA.Serial != 3 || z.SOA.MName != "ns."+z.Name+"." || z.TTL != 300 {
			t.Errorf("%s: soa %+v ttl %d", z.Name, z.SOA, z.TTL)
		}
	}
	if !slices.Equal(got, names) || total < 50 {
		t.Fatalf("zones %v (%d records), named.conf.local %v", got, total, names)
	}
	purposes := map[string]string{}
	for _, z := range m.Zones {
		purposes[z.Name] = z.Purpose
	}
	if purposes["5gc.mnc001.mcc001.3gppnetwork.org"] != "core-5gc" || purposes["epc.mnc001.mcc001.3gppnetwork.org"] != "core-epc" ||
		purposes["mnc001.mcc001.3gppnetwork.org"] != "plmn-parent" || purposes["mnc001.mcc001.pub.3gppnetwork.org"] != "plmn-pub-parent" ||
		purposes["wo.example.net"] != "local" {
		t.Errorf("purposes %v", purposes)
	}

	// The service and the facts.
	dnsAddr := core.DNSServiceAddress(s)
	if !slices.Equal(m.DNS.Listen, []string{dnsAddr}) || m.DNS.Mode != "local" || !m.DNS.Recursion.Enabled ||
		!slices.Equal(m.DNS.Recursion.Clients, core.DNSClients(s)) || !slices.Contains(m.DNS.Recursion.Clients, "203.0.113.64/26") {
		t.Errorf("dns %+v", m.DNS)
	}
	if len(m.DNS.Recursion.UEDNS) != len(s.DNNs) || !slices.Equal(m.DNS.Recursion.UEDNS[0].Servers, []string{dnsAddr, "8.8.8.8"}) {
		t.Errorf("ue_dns %+v", m.DNS.Recursion.UEDNS)
	}
	if len(m.DNS.Delegations) != 2 || m.DNS.Delegations[0].NS[0].Address != "192.0.2.72" {
		t.Errorf("delegations %+v", m.DNS.Delegations)
	}
	if len(m.Facts.NFs) != len(core.AllNFs()) || len(m.Facts.LocalRecords) != 2 || !m.Facts.IMS.Enabled || m.Facts.IMS.EPDG != "192.0.2.50" ||
		m.Facts.IMS.DNS != "192.0.2.72" || len(m.Facts.DNNs) != len(s.DNNs) {
		t.Errorf("facts %+v", m.Facts)
	}
	var ifaces []string
	for _, b := range m.Facts.RANBindings {
		ifaces = append(ifaces, b.Interface)
	}
	slices.Sort(ifaces)
	if !slices.Equal(ifaces, []string{"N2", "N3", "S1-MME", "S1-U"}) {
		t.Errorf("ran bindings %+v", m.Facts.RANBindings)
	}
	// client_addresses: management, transit, every NF and the DNS /32.
	want := []string{"198.51.100.20", "203.0.113.20", dnsAddr}
	for _, nf := range core.EnabledNFs(s.CoreType) {
		want = append(want, s.Network.L3.NFAddresses[nf])
	}
	for _, a := range want {
		if !slices.Contains(m.ClientAddresses, a) {
			t.Errorf("client_addresses %v lack %s", m.ClientAddresses, a)
		}
	}
	for _, a := range m.ClientAddresses {
		if ip := netip.MustParseAddr(a); ip.IsLoopback() {
			t.Errorf("client_addresses list the loopback %s", a)
		}
	}
	// Pure: the same input, the same content.
	again := BuildDNSManifest(DNSManifestInput{Site: s, Deployed: true, Host: h, InstanceID: "i", Version: "test", Revision: 4, Now: time.Now()})
	if DNSContentHash(m) != DNSContentHash(again) {
		t.Error("the revision or the clock changed the content hash")
	}
}

// Before the first deployment the manifest has no zones (nothing is served).
func TestDNSManifestUndeployed(t *testing.T) {
	r := newRig(t)
	r.core.applied = nil
	m, etag, err := r.svc.DNSManifest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if m.Deployed || len(m.Zones) != 0 || len(m.ClientAddresses) != 0 || len(m.Facts.NFs) != 0 || m.PLMN.MCC != "001" || etag == "" {
		t.Errorf("undeployed manifest %+v", m)
	}
}

// The revision moves only with the content; a long poll wakes when the
// core's plans are saved, and ends with the current manifest otherwise.
func TestDNSManifestRevisionAndWait(t *testing.T) {
	r := newRig(t)
	r.svc.d.DNSPoll = time.Hour // only CoreChanged wakes the poll here
	ctx := context.Background()
	m1, e1, err := r.svc.DNSManifest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r.now = r.now.Add(time.Hour)
	if m, e, _ := r.svc.DNSManifest(ctx); m.Revision != m1.Revision || e != e1 {
		t.Fatalf("revision moved without a change: %d %s, %d %s", m1.Revision, e1, m.Revision, e)
	}
	// Nothing changes: the poll ends after the wait with the same manifest.
	start := time.Now()
	if _, e, err := r.svc.WaitDNSManifest(ctx, e1, 150*time.Millisecond); err != nil || e != e1 || time.Since(start) < 150*time.Millisecond {
		t.Fatalf("idle poll: %s %v after %s", e, err, time.Since(start))
	}
	// A stale ETag answers at once.
	if _, e, _ := r.svc.WaitDNSManifest(ctx, `"d0-00000000"`, 30*time.Second); e != e1 {
		t.Fatalf("stale etag: %s", e)
	}
	type res struct {
		m    *DNSManifest
		etag string
		err  error
	}
	done := make(chan res, 1)
	go func() {
		m, e, err := r.svc.WaitDNSManifest(ctx, e1, 30*time.Second)
		done <- res{m, e, err}
	}()
	time.Sleep(50 * time.Millisecond)
	r.core.mu.Lock()
	r.core.applied.DNS.Records = append(r.core.applied.DNS.Records, core.DNSRecord{Name: "portal.example.net", Address: "192.0.2.61"})
	r.core.mu.Unlock()
	r.svc.CoreChanged()
	select {
	case got := <-done:
		if got.err != nil || got.etag == e1 || got.m.Revision != m1.Revision+1 {
			t.Fatalf("woken poll: rev %d etag %s (%v)", got.m.Revision, got.etag, got.err)
		}
		found := false
		for _, z := range got.m.Zones {
			found = found || z.Name == "portal.example.net"
		}
		if !found {
			t.Error("the new record's zone is missing")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the long poll didn't wake on CoreChanged")
	}
}

// The manifest keeps epdg, adds epdg_all only when extra SWu addresses are
// set, and the pub zone then holds one A record per address (one name).
func TestDNSManifestEPDGAll(t *testing.T) {
	build := func(s core.Site, h core.HostFacts) DNSManifest {
		return BuildDNSManifest(DNSManifestInput{Site: s, Deployed: true, Host: h, InstanceID: "i", Version: "test", Revision: 1,
			Now: time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)})
	}
	s, h := siteDNSClients()
	if got := build(s, h).Facts.IMS; got.EPDGAll != nil {
		t.Fatalf("default: %v", got.EPDGAll)
	}
	s.IMS.EPDGSWu = []string{"192.0.2.53"}
	m := build(s, h)
	got := m.Facts.IMS
	if got.EPDG != "192.0.2.50" || !slices.Equal(got.EPDGAll, []string{"192.0.2.50", "192.0.2.53"}) {
		t.Errorf("epdg %q all %v", got.EPDG, got.EPDGAll)
	}
	n := 0
	for _, z := range m.Zones {
		for _, r := range z.Records {
			if strings.HasPrefix(r.Name, "epdg.") && r.Type == "A" {
				n++
			}
		}
	}
	if n != 2 {
		t.Errorf("ePDG A records in the manifest: %d", n)
	}
}
