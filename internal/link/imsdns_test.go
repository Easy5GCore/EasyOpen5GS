package link

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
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
