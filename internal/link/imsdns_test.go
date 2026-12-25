package link

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

func imsDoc() IMSDNSDoc {
	z := "ims.mnc001.mcc001.3gppnetwork.org"
	return IMSDNSDoc{Schema: IMSDNSSchema, Mode: "local", Zones: []IMSDNSZone{{Name: z, TTL: 300, Records: []IMSDNSRecord{
		{Name: "pcscf." + z + ".", Type: "A", TTL: 300, Rdata: "192.0.2.71", Reason: "P-CSCF (pcscf.ip)"},
		{Name: z + ".", Type: "NAPTR", TTL: 300, Rdata: `10 50 "s" "SIP+D2U" "" _sip._udp.` + z + "."},
		{Name: "_sip._udp." + z + ".", Type: "SRV", TTL: 300, Rdata: "0 0 5060 icscf." + z + "."},
	}}}}
}

// EasyIMS publishes its IMS zones; once the core owns EasyDNS they are in
// the DNS manifest, the ims delegation points at EasyDNS, and the core
// manifest says so.
func TestIMSDNSPublish(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.core.mu.Lock()
	r.core.applied.IMS.Enabled, r.core.applied.IMS.DNS = true, "192.0.2.72"
	r.core.mu.Unlock()
	r.pair(t, "192.0.2.10", nil)
	l := r.link(t)

	// Foreign zones and bad records are refused.
	bad := imsDoc()
	bad.Zones[0].Name = "5gc.mnc001.mcc001.3gppnetwork.org"
	var le *Error
	if _, err := r.svc.PutIMSDNS(ctx, l, bad); !errors.As(err, &le) || le.Code != "link.dns_zone_foreign" {
		t.Fatalf("foreign zone: %v", err)
	}
	bad = imsDoc()
	bad.Zones[0].Records = append(bad.Zones[0].Records, IMSDNSRecord{Name: "x.example.net.", Type: "A", Rdata: "192.0.2.9"},
		IMSDNSRecord{Name: "ns.ims.mnc001.mcc001.3gppnetwork.org.", Type: "NS", Rdata: "a."})
	if _, err := r.svc.PutIMSDNS(ctx, l, bad); !errors.As(err, &le) || le.Code != "link.invalid" || len(le.Errors) != 2 {
		t.Fatalf("bad records: %v", err)
	}

	res, err := r.svc.PutIMSDNS(ctx, l, imsDoc())
	if err != nil || !res.Stored || res.Published || res.Records != 3 || res.ETag == "" {
		t.Fatalf("put without EasyDNS: %+v %v", res, err)
	}
	m, _, _ := r.svc.DNSManifest(ctx)
	if slices.ContainsFunc(m.Zones, func(z DNSZone) bool { return z.Purpose == "ims" }) {
		t.Fatal("IMS zones served without EasyDNS")
	}

	r.svc.SetEasyDNS(func(context.Context) *EasyDNSInfo {
		return &EasyDNSInfo{Owned: true, Servers: []string{"192.0.2.30", "192.0.2.31"}, Names: []string{"ns1.dns.example.net.", "ns2.dns.example.net."}}
	})
	again, err := r.svc.PutIMSDNS(ctx, l, imsDoc())
	if err != nil || !again.Published || again.ETag != res.ETag {
		t.Fatalf("put with EasyDNS: %+v %v", again, err)
	}
	m, _, _ = r.svc.DNSManifest(ctx)
	var ims *DNSZone
	for i, z := range m.Zones {
		if z.Purpose == "ims" {
			ims = &m.Zones[i]
		}
		for _, rr := range z.Records {
			if rr.Rule == "ims.delegation" && rr.Type == "A" && rr.RData != "127.0.0.1" {
				t.Errorf("%s still delegates to EasyIMS's DNS: %+v", z.Name, rr)
			}
		}
	}
	if ims == nil || ims.Name != "ims.mnc001.mcc001.3gppnetwork.org" || len(ims.Records) != 5 || ims.SOA.Serial != m.Revision {
		t.Fatalf("ims zone %+v", ims)
	}
	if ims.Records[0].Type != "NS" || ims.Records[2].Rule != "ims.zone" || len(m.DNS.Delegations) != 0 {
		t.Fatalf("ims records %+v, delegations %+v", ims.Records, m.DNS.Delegations)
	}
	cm, _, err := r.svc.Manifest(ctx)
	if err != nil || cm.DNS.EasyDNS == nil || !cm.DNS.EasyDNS.IMSZones || len(cm.DNS.Delegations) != 0 || cm.DNS.Mode != "local" {
		t.Fatalf("core manifest dns %+v %v", cm.DNS, err)
	}
	st, err := r.svc.IMSDNS(ctx)
	if err != nil || !st.Stored || !st.Published || st.Doc == nil || st.ETag != res.ETag {
		t.Fatalf("stored %+v %v", st, err)
	}
	if !strings.Contains(strings.Join(again.Notes, " "), "hand it over") {
		t.Errorf("notes %v", again.Notes)
	}
}

// EasyIMS's additional home domains: the IMS zone of an Additional PLMN
// with IMS on is taken (with its pub zone when the core delegates the
// primary's); one of a PLMN the core doesn't serve, or serves with IMS off,
// is refused, and the core's own zones stay its own.
func TestIMSDNSExtraPLMNZones(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.core.mu.Lock()
	r.core.applied.IMS.Enabled, r.core.applied.IMS.DNS = true, "192.0.2.72"
	r.core.mu.Unlock()
	r.pair(t, "192.0.2.10", nil)
	l := r.link(t)
	two := func(zs ...string) IMSDNSDoc {
		d := imsDoc()
		for _, z := range zs {
			d.Zones = append(d.Zones, IMSDNSZone{Name: z, TTL: 300, Records: []IMSDNSRecord{
				{Name: "pcscf." + z + ".", Type: "A", TTL: 300, Rdata: "192.0.2.71"},
				{Name: z + ".", Type: "NAPTR", TTL: 300, Rdata: `10 50 "s" "SIP+D2U" "" _sip._udp.` + z + "."},
			}})
		}
		return d
	}
	const z2, pub2 = "ims.mnc010.mcc315.3gppnetwork.org", "ims.mnc010.mcc315.pub.3gppnetwork.org"
	var le *Error
	_, err := r.svc.PutIMSDNS(ctx, l, two(z2))
	if !errors.As(err, &le) || le.Code != "link.dns_zone_foreign" || !strings.Contains(le.Error(), "Additional PLMNs") {
		t.Fatalf("zone of a PLMN the core doesn't serve: %v", err)
	}

	r.core.mu.Lock()
	r.core.applied.Identity.ExtraPLMNs = []core.ExtraPLMN{{MCC: "315", MNC: "010", DNNs: []string{"internet"}}}
	r.core.mu.Unlock()
	_, err = r.svc.PutIMSDNS(ctx, l, two(z2))
	if !errors.As(err, &le) || le.Code != "link.dns_zone_foreign" || !strings.Contains(le.Error(), "turn IMS on for the PLMN") {
		t.Fatalf("zone of a PLMN served with IMS off: %v", err)
	}

	r.core.mu.Lock()
	r.core.applied.Identity.ExtraPLMNs = []core.ExtraPLMN{{MCC: "315", MNC: "010", IMS: true, DNNs: []string{"internet", "ims"}}}
	r.core.mu.Unlock()
	set := IMSDNSZoneSet(*r.core.applied)
	if !slices.Contains(set, z2) || !slices.Contains(set, pub2) {
		t.Fatalf("zone set %v", set)
	}
	res, err := r.svc.PutIMSDNS(ctx, l, two(z2, pub2))
	if err != nil || !res.Stored || res.Records != 7 {
		t.Fatalf("extra PLMN zones: %+v %v", res, err)
	}
	// Still not another PLMN's EPC or 5GC zone, nor one the core serves.
	for _, z := range []string{"epc.mnc010.mcc315.3gppnetwork.org", "ims.mnc020.mcc315.3gppnetwork.org", "5gc.mnc001.mcc001.3gppnetwork.org"} {
		if _, err := r.svc.PutIMSDNS(ctx, l, two(z)); !errors.As(err, &le) || le.Code != "link.dns_zone_foreign" {
			t.Errorf("%s: %v", z, err)
		}
	}

	// With EasyDNS owned, each zone is served on its own.
	r.svc.SetEasyDNS(func(context.Context) *EasyDNSInfo {
		return &EasyDNSInfo{Owned: true, Servers: []string{"192.0.2.30", "192.0.2.31"}}
	})
	if _, err := r.svc.PutIMSDNS(ctx, l, two(z2)); err != nil {
		t.Fatal(err)
	}
	m, _, _ := r.svc.DNSManifest(ctx)
	var names []string
	for _, z := range m.Zones {
		if z.Purpose == "ims" {
			names = append(names, z.Name)
		}
	}
	if !slices.Equal(names, []string{"ims.mnc001.mcc001.3gppnetwork.org", z2}) {
		t.Fatalf("ims zones in the DNS manifest: %v", names)
	}
}

// Names a hand edit of an NF file needs reach the DNS manifest, and a new
// revision tells the hook what changed.
func TestLiveNamesInDNSManifest(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	z := "5gc.mnc001.mcc001.3gppnetwork.org"
	var live []core.LiveName
	r.svc.d.LiveNames = func(context.Context) []core.LiveName { return live }
	type change struct {
		rev int64
		ch  []ChangedRecord
	}
	got := make(chan change, 4)
	r.svc.SetOnDNSRevision(func(_ context.Context, rev int64, ch []ChangedRecord) { got <- change{rev, ch} })
	m1, _, err := r.svc.DNSManifest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	live = []core.LiveName{
		{Name: "nrf-a." + z, Address: "203.0.113.10", Reason: "Hand edit of /etc/open5gs/amf.yaml: renamed"},
		{Name: "amf." + z, Address: "192.0.2.88", Reason: "Hand edit of /etc/open5gs/amf.yaml: moved"},
		{Name: "portal.example.org", Address: "192.0.2.89", Reason: "Hand edit: advertised"},
	}
	m2, _, _ := r.svc.DNSManifest(ctx)
	if m2.Revision == m1.Revision {
		t.Fatal("the revision did not move")
	}
	recs := map[string]DNSRR{}
	purpose := map[string]string{}
	for _, zz := range m2.Zones {
		for _, rr := range zz.Records {
			if rr.Rule == "nf.hand-edit" {
				recs[rr.Name] = rr
				purpose[rr.Name] = zz.Name
			}
		}
	}
	if recs["nrf-a."+z+"."].RData != "203.0.113.10" || purpose["nrf-a."+z+"."] != z {
		t.Errorf("renamed %+v in %s", recs["nrf-a."+z+"."], purpose["nrf-a."+z+"."])
	}
	if recs["amf."+z+"."].RData != "192.0.2.88" {
		t.Errorf("moved %+v", recs["amf."+z+"."])
	}
	if purpose["portal.example.org."] != "portal.example.org" {
		t.Errorf("own zone %v", purpose)
	}
	select {
	case c := <-got:
		if c.rev != m2.Revision || len(c.ch) != 3 {
			t.Fatalf("hook %+v", c)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no hook")
	}
}
