package subscribers

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// fullInput sets every field Open5GS reads.
func fullInput(imsi string) SubscriberInput {
	return SubscriberInput{
		IMSI: imsi, MSISDN: []string{"15550000041", "15550000042"}, IMEISV: ptr("3534900698733201"),
		K: testK, OPc: testOPc, AMF: "9001", SQN: ptr(int64(0x1234)),
		AMBR:             &AMBR{Uplink: Bitrate{2, unitGbps}, Downlink: Bitrate{750, unitMbps}},
		SubscriberStatus: ptr(1), NetworkAccessMode: ptr(2), OperatorDeterminedBarring: ptr(0b101),
		SubscribedRAUTAUTimer: ptr(54), AccessRestrictionData: ptr(0),
		Slices: []SubscriberSliceInput{
			{SST: 1, Default: true, Sessions: []SubscriberSessionInput{{
				DNN: "internet", Type: SessionIPv4, QCI: 8, ARPPriority: 3, ARPCapability: PreEmptionEnabled, ARPVulnerability: PreEmptionEnabled,
				AMBR:       &AMBR{Uplink: Bitrate{512, unitKbps}, Downlink: Bitrate{1, unitTbps}},
				StaticIPv4: "10.45.0.41", StaticIPv6: ptr("2001:db8::41"), SMFIPv4: ptr("10.10.50.100"), SMFIPv6: ptr("2001:db8:50::100"),
				IPv4FramedRoutes: []string{"192.168.41.0/24"}, IPv6FramedRoutes: []string{"2001:db8:41::/48"},
				LBORoamingAllowed: ptr(true),
				PCCRules: []PCCRule{{
					Flows: []PCCFlow{{FlowDownlink, "permit out udp from any 1-65535 to 10.45.0.41"}, {FlowUplink, "permit out udp from 10.45.0.41 to any 1-65535"}},
					QCI:   1, ARPPriority: 2, ARPCapability: PreEmptionEnabled, ARPVulnerability: PreEmptionDisabled,
					MBR: AMBR{Uplink: Bitrate{128, unitKbps}, Downlink: Bitrate{128, unitKbps}},
					GBR: AMBR{Uplink: Bitrate{64, unitKbps}, Downlink: Bitrate{64, unitKbps}},
				}},
			}, {DNN: "ims", QCI: 5, ARPPriority: 1, Type: SessionIPv4v6}}},
			{SST: 2, SD: "0000AB", Sessions: []SubscriberSessionInput{{DNN: "iot", AMBRULMbps: 0.5, AMBRDLMbps: 2}}},
		},
	}
}

func TestEveryFieldRoundTrip(t *testing.T) {
	s, m := newTestStore()
	ctx := context.Background()
	in := fullInput("001010000000041")
	if _, err := s.Create(ctx, in); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, in.IMSI)
	if err != nil {
		t.Fatal(err)
	}
	if got.IMEISV != "3534900698733201" || got.SQN != 0x1234 || got.AMF != "9001" || len(got.MSISDN) != 2 ||
		got.AMBR != *in.AMBR || got.AMBRULMbps != 2000 || got.AMBRDLMbps != 750 ||
		got.SubscriberStatus != 1 || got.NetworkAccessMode != 2 || got.OperatorDeterminedBarring != 5 ||
		got.SubscribedRAUTAUTimer != 54 || got.AccessRestrictionData != 0 {
		t.Errorf("subscriber fields: %+v", got)
	}
	ss := got.Slices[0].Sessions[0]
	want := SubscriberSession{DNN: "internet", Type: SessionIPv4, QCI: 8, ARPPriority: 3, ARPCapability: 2, ARPVulnerability: 2,
		AMBR: AMBR{Uplink: Bitrate{512, unitKbps}, Downlink: Bitrate{1, unitTbps}}, AMBRULMbps: 0.512, AMBRDLMbps: 1_000_000,
		StaticIPv4: "10.45.0.41", StaticIPv6: "2001:db8::41", SMFIPv4: "10.10.50.100", SMFIPv6: "2001:db8:50::100",
		IPv4FramedRoutes: []string{"192.168.41.0/24"}, IPv6FramedRoutes: []string{"2001:db8:41::/48"},
		LBORoamingAllowed: true, PCCRules: in.Slices[0].Sessions[0].PCCRules}
	if !reflect.DeepEqual(ss, want) {
		t.Errorf("session:\n got %+v\nwant %+v", ss, want)
	}
	ims := got.Slices[0].Sessions[1]
	if ims.ARPCapability != PreEmptionDisabled || ims.ARPVulnerability != PreEmptionDisabled || ims.Type != SessionIPv4v6 ||
		len(ims.PCCRules) != 0 || ims.PCCRules == nil || ims.IPv4FramedRoutes == nil {
		t.Errorf("defaults of a plain session: %+v", ims)
	}
	if iot := got.Slices[1]; iot.SD != "0000ab" || iot.Default || iot.Sessions[0].AMBR != (AMBR{Bitrate{500, unitKbps}, Bitrate{2, unitMbps}}) {
		t.Errorf("slice 2: %+v", iot)
	}

	// The stored types are the ones Open5GS reads (int32 values, int64 SQN,
	// a string IMEISV).
	d, _ := m.Raw(in.IMSI)
	if v, _ := get(d, "imeisv"); v != "3534900698733201" {
		t.Errorf("imeisv = %#v", v)
	}
	if v, _ := get(sub(d, "security"), "sqn"); v != int64(0x1234) {
		t.Errorf("sqn = %#v", v)
	}
	if v, _ := get(sub(sub(d, "ambr"), "uplink"), "value"); v != int32(2) {
		t.Errorf("ambr value = %#v", v)
	}
	golden(t, "every-field.golden.json", d)

	// Sending back what was read changes nothing.
	if _, err := s.Update(ctx, in.IMSI, got.input()); err != nil {
		t.Fatal(err)
	}
	after, _ := m.Raw(in.IMSI)
	if !reflect.DeepEqual(d, after) {
		t.Error("a read-back update changed the document")
	}
}

func TestOptionalFieldsKeepOrClear(t *testing.T) {
	s, m := newTestStore()
	ctx := context.Background()
	in := fullInput("001010000000042")
	if _, err := s.Create(ctx, in); err != nil {
		t.Fatal(err)
	}
	// An old client: only the fields of the first API version.
	old := SubscriberInput{Slices: []SubscriberSliceInput{
		{SST: 1, Sessions: []SubscriberSessionInput{{DNN: "internet", QCI: 8, ARPPriority: 3, StaticIPv4: "10.45.0.41"}, {DNN: "ims"}}},
		{SST: 2, SD: "0000ab", Sessions: []SubscriberSessionInput{{DNN: "iot"}}},
	}}
	got, err := s.Update(ctx, in.IMSI, old)
	if err != nil {
		t.Fatal(err)
	}
	ss := got.Slices[0].Sessions[0]
	if got.IMEISV == "" || got.SQN != 0x1234 || got.SubscriberStatus != 1 || got.OperatorDeterminedBarring != 5 ||
		ss.StaticIPv6 == "" || ss.SMFIPv4 == "" || len(ss.IPv4FramedRoutes) != 1 || len(ss.PCCRules) != 1 ||
		!ss.LBORoamingAllowed || ss.Type != SessionIPv4 || ss.ARPCapability != PreEmptionEnabled {
		t.Errorf("absent fields were not kept: %+v / %+v", got, ss)
	}
	if got.AMBRULMbps != DefaultAMBRMbps {
		t.Errorf("absent AMBR should default as before: %v", got.AMBRULMbps)
	}
	// Empty values clear.
	clr := got.input()
	clr.IMEISV = ptr("")
	cs := &clr.Slices[0].Sessions[0]
	cs.StaticIPv4, cs.StaticIPv6, cs.SMFIPv4, cs.SMFIPv6 = "", ptr(""), ptr(""), ptr("")
	cs.IPv4FramedRoutes, cs.IPv6FramedRoutes, cs.PCCRules = []string{}, []string{}, []PCCRule{}
	if _, err := s.Update(ctx, in.IMSI, clr); err != nil {
		t.Fatal(err)
	}
	d, _ := m.Raw(in.IMSI)
	if _, ok := get(d, "imeisv"); ok {
		t.Error("imeisv not removed")
	}
	sd := asDoc(asArray(mustGet(asDoc(asArray(mustGet(d, "slice"))[0]), "session"))[0])
	for _, k := range []string{"ue", "smf", "ipv4_framed_routes", "ipv6_framed_routes"} {
		if _, ok := get(sd, k); ok {
			t.Errorf("%s not removed", k)
		}
	}
	if len(asArray(mustGet(sd, "pcc_rule"))) != 0 {
		t.Error("pcc rules not cleared")
	}
}

func TestNestedUnknownFieldsKept(t *testing.T) {
	s, m := newTestStore()
	ctx := context.Background()
	doc := foreignDoc()
	// The WebUI gives every array element an _id.
	sl := asDoc(asArray(mustGet(doc, "slice"))[0])
	sess := asDoc(asArray(mustGet(sl, "session"))[0])
	sess = set(sess, "pcc_rule", bson.A{bson.D{{Key: "_id", Value: "rule-id"},
		{Key: "flow", Value: bson.A{bson.D{{Key: "_id", Value: "flow-id"}, {Key: "direction", Value: int32(1)}, {Key: "description", Value: "permit out ip from any to any"}}}},
		{Key: "qos", Value: bson.D{{Key: "index", Value: int32(2)}}}}})
	sl = set(sl, "session", bson.A{sess})
	doc = set(doc, "slice", bson.A{sl})
	_ = m.Put(doc)
	got, err := s.Get(ctx, "001010000000002")
	if err != nil {
		t.Fatal(err)
	}
	r := got.Slices[0].Sessions[0].PCCRules
	if len(r) != 1 || r[0].QCI != 2 || r[0].ARPPriority != 0 || !r[0].MBR.zero() || r[0].Flows[0].Description != "permit out ip from any to any" {
		t.Fatalf("pcc read: %+v", r)
	}
	in := got.input()
	in.Slices[0].Sessions[0].PCCRules[0].Flows[0].Description = "permit out ip from any to 10.0.0.0/8"
	if _, err := s.Update(ctx, "001010000000002", in); err != nil {
		t.Fatal(err)
	}
	d, _ := m.Raw("001010000000002")
	rule := asDoc(asArray(mustGet(asDoc(asArray(mustGet(asDoc(asArray(mustGet(d, "slice"))[0]), "session"))[0]), "pcc_rule"))[0])
	flow := asDoc(asArray(mustGet(rule, "flow"))[0])
	if str(rule, "_id") != "rule-id" || str(flow, "_id") != "flow-id" || str(flow, "description") != "permit out ip from any to 10.0.0.0/8" {
		t.Errorf("rule = %v", rule)
	}
	if _, ok := get(sub(rule, "qos"), "arp"); ok {
		t.Error("an unset ARP was invented")
	}
	// The IMEISV array the WebUI wrote stays as it was.
	if _, ok := get(d, "imeisv"); !ok {
		t.Error("imeisv dropped")
	} else if v, _ := get(d, "imeisv"); reflect.TypeOf(v) != reflect.TypeOf(bson.A{}) {
		t.Errorf("unchanged imeisv rewritten as %T", v)
	}
	if got.MMEHost != "mme.localdomain" || got.PurgeFlag {
		t.Errorf("hss fields: %q %v", got.MMEHost, got.PurgeFlag)
	}
}

func TestValidationOfEveryField(t *testing.T) {
	s, _ := newTestStore()
	ctx := context.Background()
	cases := map[string]func(*SubscriberInput){
		"three msisdn":     func(in *SubscriberInput) { in.MSISDN = []string{"1", "2", "3"} },
		"imeisv letters":   func(in *SubscriberInput) { in.IMEISV = ptr("35349006987332ab") },
		"sqn too big":      func(in *SubscriberInput) { in.SQN = ptr(int64(1) << 48) },
		"status 2":         func(in *SubscriberInput) { in.SubscriberStatus = ptr(2) },
		"reserved nam":     func(in *SubscriberInput) { in.NetworkAccessMode = ptr(1) },
		"negative odb":     func(in *SubscriberInput) { in.OperatorDeterminedBarring = ptr(-1) },
		"rau overflow":     func(in *SubscriberInput) { in.SubscribedRAUTAUTimer = ptr(maxRAUTAUMinutes + 1) },
		"bad unit":         func(in *SubscriberInput) { in.AMBR = &AMBR{Bitrate{1, 5}, Bitrate{1, 2}} },
		"zero ambr":        func(in *SubscriberInput) { in.AMBR = &AMBR{Bitrate{0, 2}, Bitrate{1, 2}} },
		"session type 4":   func(in *SubscriberInput) { in.Slices[0].Sessions[0].Type = 4 },
		"arp cap 3":        func(in *SubscriberInput) { in.Slices[0].Sessions[0].ARPCapability = 3 },
		"v4 as v6":         func(in *SubscriberInput) { in.Slices[0].Sessions[0].StaticIPv6 = ptr("10.0.0.1") },
		"bad smf":          func(in *SubscriberInput) { in.Slices[0].Sessions[0].SMFIPv4 = ptr("smf.local") },
		"route host bits":  func(in *SubscriberInput) { in.Slices[0].Sessions[0].IPv4FramedRoutes = []string{"10.1.2.3/24"} },
		"v6 route as v4":   func(in *SubscriberInput) { in.Slices[0].Sessions[0].IPv4FramedRoutes = []string{"2001:db8::/32"} },
		"flow not permit":  func(in *SubscriberInput) { in.Slices[0].Sessions[0].PCCRules[0].Flows[0].Description = "deny out ip" },
		"flow direction 3": func(in *SubscriberInput) { in.Slices[0].Sessions[0].PCCRules[0].Flows[0].Direction = 3 },
		"pcc qci 0":        func(in *SubscriberInput) { in.Slices[0].Sessions[0].PCCRules[0].QCI = 0 },
		"five sessions": func(in *SubscriberInput) {
			for _, n := range []string{"a", "b", "c"} {
				in.Slices[0].Sessions = append(in.Slices[0].Sessions, SubscriberSessionInput{DNN: n})
			}
		},
		"nine slices": func(in *SubscriberInput) {
			for i := 3; i <= 9; i++ {
				in.Slices = append(in.Slices, SubscriberSliceInput{SST: i, Sessions: []SubscriberSessionInput{{DNN: "internet"}}})
			}
		},
	}
	for name, mod := range cases {
		in := fullInput("001010000000043")
		mod(&in)
		_, err := s.Create(ctx, in)
		var v ValidationError
		if !errors.As(err, &v) {
			t.Errorf("%s: err = %v, want a validation error", name, err)
		}
	}
	if _, err := s.Create(ctx, fullInput("001010000000043")); err != nil {
		t.Fatalf("valid input refused: %v", err)
	}
}

func TestListFiltersAndFacets(t *testing.T) {
	s, _ := newTestStore()
	ctx := context.Background()
	a := basicInput("001010000000051")
	b := fullInput("001010000000052") // barred, internet+ims on 1, iot on 2:0000ab
	c := basicInput("001010000000053")
	c.Slices[0].Sessions = append(c.Slices[0].Sessions, SubscriberSessionInput{DNN: "ims"})
	for _, in := range []SubscriberInput{a, b, c} {
		if _, err := s.Create(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	count := func(f ListFilter) int {
		_, n, err := s.List(ctx, f, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(ListFilter{DNN: "ims"}); n != 2 {
		t.Errorf("dnn ims: %d", n)
	}
	if n := count(ListFilter{SliceSet: true, SST: 2, SD: "0000ab"}); n != 1 {
		t.Errorf("slice 2:0000ab: %d", n)
	}
	if n := count(ListFilter{SliceSet: true, SST: 2, SD: "0000ab", DNN: "internet"}); n != 0 {
		t.Errorf("internet is not on slice 2: %d", n)
	}
	if n := count(ListFilter{Status: "barred"}); n != 1 {
		t.Errorf("barred: %d", n)
	}
	if n := count(ListFilter{Status: "granted", DNN: "internet"}); n != 2 {
		t.Errorf("granted internet: %d", n)
	}
	if sst, sd, ok := ParseSlice("1:0000AB"); !ok || sst != 1 || sd != "0000ab" {
		t.Error("ParseSlice")
	}
	if _, _, ok := ParseSlice("1:xyz"); ok {
		t.Error("ParseSlice accepted a bad SD")
	}
	items, _, _ := s.List(ctx, ListFilter{Prefix: "001010000000052"}, 0, 1)
	if it := items[0]; it.SubscriberStatus != 1 || it.IMEISV == "" || it.Sessions != 3 || len(it.StaticIPs) != 2 || it.AMBR.Uplink.Unit != unitGbps {
		t.Errorf("summary = %+v", it)
	}
	f, err := s.Facets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if f.Total != 3 || f.Barred != 1 || f.Static != 1 || f.WithIMS != 2 || f.DNNs[0] != (SubscriberFacetCount{"internet", 3}) || len(f.Slices) != 2 {
		t.Errorf("facets = %+v", f)
	}
}

func TestBulkDeleteAndExport(t *testing.T) {
	s, m := newTestStore()
	ctx := context.Background()
	if _, err := s.Create(ctx, fullInput("001010000000061")); err != nil {
		t.Fatal(err)
	}
	_ = m.Put(foreignDoc()) // stored with OP, no OPc
	csvText, missing, err := s.Export(ctx, []string{"001010000000061", "001010000000002", "001010000000099"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 1 || strings.Contains(strings.ToUpper(csvText), testK) {
		t.Errorf("export without keys: %v %q", missing, csvText)
	}
	lines := strings.Split(strings.TrimSpace(csvText), "\n")
	if lines[0] != strings.Join(ExportColumns, ",") || len(lines) != 4 ||
		lines[1] != "001010000000061,,,9001,15550000041;15550000042,internet;ims,1," {
		t.Errorf("export = %q", lines)
	}
	withKeys, _, _ := s.Export(ctx, []string{"001010000000002"}, true)
	opc, _ := deriveOPc(otherK, otherOP)
	if !strings.Contains(withKeys, otherK+","+opc+",9001") {
		t.Errorf("export with keys lacks the derived OPc: %q", withKeys)
	}
	// The export imports back into an empty store.
	s2, _ := newTestStore()
	full, _, _ := s.Export(ctx, []string{"001010000000061"}, true)
	res, err := s2.Import(ctx, full)
	if err != nil || res.Created != 1 || res.Updated != 1 || len(res.Errors) != 0 {
		t.Fatalf("re-import = %+v %v", res, err)
	}
	back, _ := s2.Get(ctx, "001010000000061")
	if len(back.Slices) != 2 || len(back.MSISDN) != 2 || back.AMF != "9001" || len(back.Slices[0].Sessions) != 2 {
		t.Errorf("re-imported = %+v", back)
	}
	r, err := s.DeleteMany(ctx, []string{"001010000000061", "001010000000061", "001010000000098", "x"})
	if err != nil || len(r.Deleted) != 1 || len(r.Missing) != 2 {
		t.Errorf("delete many = %+v %v", r, err)
	}
	if _, err := s.Get(ctx, "001010000000061"); !errors.Is(err, ErrNotFound) {
		t.Error("not deleted")
	}
}
