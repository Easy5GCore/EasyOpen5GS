package subscribers

import (
	"context"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// 3GPP TS 35.208 test set 1 (public test vectors).
const (
	testK   = "465B5CE8B199B49FAA5F0A2EE238A6BC"
	testOP  = "CDC202D5123E20F62B6D676AC72CB318"
	testOPc = "CD63CB71954A9F4E48A5994E37A02BAF"
	otherK  = "000102030405060708090A0B0C0D0E0F"
	otherOP = "00112233445566778899AABBCCDDEEFF"
)

func golden(t *testing.T, name string, d bson.D) {
	t.Helper()
	got, err := bson.MarshalExtJSONIndent(d, true, false, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != string(got) {
		t.Errorf("%s differs from the golden file (go test ./internal/subscribers -update to accept)", name)
	}
}

func newTestStore() (*Store, *Memory) {
	m := NewMemory()
	return NewWithCollection(m), m
}

func basicInput(imsi string) SubscriberInput {
	return SubscriberInput{IMSI: imsi, K: testK, OPc: testOPc,
		Slices: []SubscriberSliceInput{{SST: 1, Sessions: []SubscriberSessionInput{{DNN: "internet"}}}}}
}

func TestCreateDocumentShape(t *testing.T) {
	s, m := newTestStore()
	ctx := context.Background()
	in := SubscriberInput{
		IMSI: "001010000000001", MSISDN: []string{"+15551230001", "15551230001"}, K: strings.ToLower(testK), OP: testOP,
		AMBRULMbps: 50, AMBRDLMbps: 150.5,
		Slices: []SubscriberSliceInput{
			{SST: 1, Sessions: []SubscriberSessionInput{{DNN: "internet"}, {DNN: "ims", QCI: 5, ARPPriority: 1, AMBRULMbps: 2, AMBRDLMbps: 2, StaticIPv4: "10.46.0.7"}}},
			{SST: 1, SD: "00000A", Sessions: []SubscriberSessionInput{{DNN: "internet"}}},
		},
	}
	got, err := s.Create(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if got.K != "" || got.OPc != "" || got.OP != "" || !got.HasK || !got.HasOPc || got.HasOP {
		t.Errorf("keys not masked: %+v", got)
	}
	if got.RestartHint != "" {
		t.Error("create should not ask for a restart")
	}
	d, _ := m.Raw(in.IMSI)
	golden(t, "create.golden.json", d)
	sec := sub(d, "security")
	if str(sec, "opc") != testOPc {
		t.Error("OPc was not derived from OP")
	}
	if v, ok := get(sec, "op"); !ok || v != nil {
		t.Error("op should be stored as null")
	}
	if v, _ := get(sec, "sqn"); v != int64(1) {
		t.Errorf("sqn = %#v, want Int64 1", v)
	}
	if _, ok := get(d, "imeisv"); ok {
		t.Error("imeisv should be absent")
	}
	k, err := s.Keys(ctx, in.IMSI)
	if err != nil || k.K != testK || k.OPc != testOPc || k.OP != "" || k.AMF != "8000" {
		t.Errorf("keys = %+v, %v", k, err)
	}
	if _, err := s.Create(ctx, basicInput(in.IMSI)); !errors.Is(err, ErrExists) {
		t.Errorf("duplicate create: %v", err)
	}
	// Round trip: the API view reads back what was written.
	if got.AMBRDLMbps != 150.5 || got.Slices[0].Sessions[1].StaticIPv4 != "10.46.0.7" || got.Slices[1].SD != "00000a" ||
		!got.Slices[0].Default || got.Slices[1].Default || len(got.MSISDN) != 1 {
		t.Errorf("round trip: %+v", got)
	}
}

var fixedID, _ = bson.ObjectIDFromHex("65a000000000000000000001")

// foreignDoc is a subscriber another tool (the WebUI, the HSS) wrote.
func foreignDoc() bson.D {
	return bson.D{
		{Key: "_id", Value: fixedID},
		{Key: "schema_version", Value: int32(1)},
		{Key: "imsi", Value: "001010000000002"},
		{Key: "msisdn", Value: bson.A{"15550000002"}},
		{Key: "imeisv", Value: bson.A{"3534900698733201"}},
		{Key: "mme_host", Value: bson.A{"mme.localdomain"}},
		{Key: "purge_flag", Value: bson.A{false}},
		{Key: "security", Value: bson.D{{Key: "k", Value: otherK}, {Key: "op", Value: otherOP}, {Key: "opc", Value: nil},
			{Key: "amf", Value: "9001"}, {Key: "sqn", Value: int64(4321)}, {Key: "rand", Value: "R"}}},
		{Key: "ambr", Value: bson.D{{Key: "downlink", Value: bson.D{{Key: "value", Value: int32(1)}, {Key: "unit", Value: int32(3)}}},
			{Key: "uplink", Value: bson.D{{Key: "value", Value: 500.0}, {Key: "unit", Value: int32(1)}}}}},
		{Key: "slice", Value: bson.A{bson.D{
			{Key: "sst", Value: int32(1)}, {Key: "sd", Value: "000001"}, {Key: "default_indicator", Value: true},
			{Key: "_id", Value: "slice-id"},
			{Key: "session", Value: bson.A{
				bson.D{{Key: "name", Value: "internet"}, {Key: "type", Value: int32(1)},
					{Key: "qos", Value: bson.D{{Key: "index", Value: int32(8)}, {Key: "arp", Value: bson.D{{Key: "priority_level", Value: int32(7)},
						{Key: "pre_emption_capability", Value: int32(2)}, {Key: "pre_emption_vulnerability", Value: int32(2)}}}}},
					{Key: "ambr", Value: bson.D{{Key: "downlink", Value: bson.D{{Key: "value", Value: int32(2)}, {Key: "unit", Value: int32(3)}}},
						{Key: "uplink", Value: bson.D{{Key: "value", Value: int32(2)}, {Key: "unit", Value: int32(3)}}}}},
					{Key: "ue", Value: bson.D{{Key: "ipv4", Value: "10.45.0.9"}, {Key: "ipv6", Value: "2001:db8::9"}}},
					{Key: "smf", Value: bson.D{{Key: "ipv4", Value: "127.0.0.4"}}},
					{Key: "pcc_rule", Value: bson.A{bson.D{{Key: "flow", Value: bson.A{}}, {Key: "qos", Value: bson.D{{Key: "index", Value: int32(1)}}}}}},
				},
			}},
		}}},
		{Key: "access_restriction_data", Value: int32(32)},
		{Key: "subscriber_status", Value: int32(1)},
		{Key: "network_access_mode", Value: int32(2)},
		{Key: "nickname", Value: "lab phone"},
		{Key: "__v", Value: int32(0)},
	}
}

func TestReadForeignDocument(t *testing.T) {
	s, m := newTestStore()
	_ = m.Put(foreignDoc())
	got, err := s.Get(context.Background(), "001010000000002")
	if err != nil {
		t.Fatal(err)
	}
	if got.AMBRDLMbps != 1000 || got.AMBRULMbps != 0.5 || !got.HasK || got.HasOPc || !got.HasOP || got.AMF != "9001" {
		t.Errorf("read: %+v", got)
	}
	ss := got.Slices[0].Sessions[0]
	if ss.QCI != 8 || ss.ARPPriority != 7 || ss.AMBRULMbps != 2000 || ss.StaticIPv4 != "10.45.0.9" {
		t.Errorf("session: %+v", ss)
	}
}

func TestUpdatePreservesUnknownFields(t *testing.T) {
	s, m := newTestStore()
	ctx := context.Background()
	_ = m.Put(foreignDoc())
	prev, _ := s.Get(ctx, "001010000000002")
	in := prev.input()
	in.MSISDN = []string{"15550000099"}
	in.Slices[0].Sessions[0].StaticIPv4 = ""
	in.Slices[0].Sessions = append(in.Slices[0].Sessions, SubscriberSessionInput{DNN: "ims"})
	got, err := s.Update(ctx, "001010000000002", in)
	if err != nil {
		t.Fatal(err)
	}
	if got.RestartHint != RestartHint {
		t.Error("a DNN change should carry the restart hint")
	}
	d, _ := m.Raw("001010000000002")
	golden(t, "update-foreign.golden.json", d)
	for _, k := range []string{"_id", "imeisv", "mme_host", "purge_flag", "nickname"} {
		if _, ok := get(d, k); !ok {
			t.Errorf("%s was dropped", k)
		}
	}
	if v, _ := num(d, "subscriber_status"); v != 1 {
		t.Error("subscriber_status was reset")
	}
	if v, _ := num(d, "operator_determined_barring"); v != 0 {
		t.Error("missing operator_determined_barring was not defaulted")
	}
	sec := sub(d, "security")
	if str(sec, "op") != otherOP || str(sec, "k") != otherK || str(sec, "rand") != "R" || str(sec, "amf") != "9001" {
		t.Error("security fields changed without new keys")
	}
	if v, _ := get(sec, "sqn"); v != int64(4321) {
		t.Errorf("sqn = %#v, want the stored 4321", v)
	}
	sl := asDoc(asArray(mustGet(d, "slice"))[0])
	if str(sl, "_id") != "slice-id" {
		t.Error("slice _id dropped")
	}
	inet := asDoc(asArray(mustGet(sl, "session"))[0])
	if str(sub(inet, "smf"), "ipv4") != "127.0.0.4" || len(asArray(mustGet(inet, "pcc_rule"))) != 1 {
		t.Error("session smf/pcc_rule dropped")
	}
	if ue := sub(inet, "ue"); str(ue, "ipv4") != "" || str(ue, "ipv6") != "2001:db8::9" {
		t.Errorf("ue = %v, want only ipv6 left", ue)
	}
	if v, _ := num(inet, "type"); v != 1 {
		t.Error("session type changed")
	}
	// New OPc replaces OP; an unchanged layout needs no restart.
	in.OPc = testOPc
	got, err = s.Update(ctx, "001010000000002", in)
	if err != nil {
		t.Fatal(err)
	}
	if got.RestartHint != "" || !got.HasOPc || got.HasOP {
		t.Errorf("update keys: %+v", got)
	}
	// OP-only update derives OPc with the stored K.
	in.OPc, in.OP = "", otherOP
	if _, err := s.Update(ctx, "001010000000002", in); err != nil {
		t.Fatal(err)
	}
	k, _ := s.Keys(ctx, "001010000000002")
	want, _ := deriveOPc(otherK, otherOP)
	if k.OPc != want || k.OP != "" {
		t.Error("OP-only update did not store the derived OPc")
	}
}

func TestValidation(t *testing.T) {
	s, _ := newTestStore()
	ctx := context.Background()
	cases := map[string]func(*SubscriberInput){
		"short imsi":      func(in *SubscriberInput) { in.IMSI = "12345" },
		"letters imsi":    func(in *SubscriberInput) { in.IMSI = "00101000000000a" },
		"short k":         func(in *SubscriberInput) { in.K = "ABC" },
		"no keys":         func(in *SubscriberInput) { in.OPc = "" },
		"both opc and op": func(in *SubscriberInput) { in.OP = testOP },
		"bad amf":         func(in *SubscriberInput) { in.AMF = "80000" },
		"msisdn letters":  func(in *SubscriberInput) { in.MSISDN = []string{"12ab"} },
		"no slices":       func(in *SubscriberInput) { in.Slices = nil },
		"no sessions":     func(in *SubscriberInput) { in.Slices[0].Sessions = nil },
		"empty dnn":       func(in *SubscriberInput) { in.Slices[0].Sessions[0].DNN = " " },
		"dup dnn": func(in *SubscriberInput) {
			in.Slices[0].Sessions = append(in.Slices[0].Sessions, SubscriberSessionInput{DNN: "Internet"})
		},
		"dup slice":  func(in *SubscriberInput) { in.Slices = append(in.Slices, in.Slices[0]) },
		"bad sd":     func(in *SubscriberInput) { in.Slices[0].SD = "xyz" },
		"bad sst":    func(in *SubscriberInput) { in.Slices[0].SST = 300 },
		"bad static": func(in *SubscriberInput) { in.Slices[0].Sessions[0].StaticIPv4 = "2001:db8::1" },
		"bad arp":    func(in *SubscriberInput) { in.Slices[0].Sessions[0].ARPPriority = 16 },
		"neg ambr":   func(in *SubscriberInput) { in.AMBRULMbps = -1 },
	}
	for name, mod := range cases {
		in := basicInput("001010000000003")
		mod(&in)
		_, err := s.Create(ctx, in)
		var v ValidationError
		if !errors.As(err, &v) {
			t.Errorf("%s: err = %v, want a validation error", name, err)
			continue
		}
		if strings.Contains(strings.ToUpper(v.Error()), testK) || strings.Contains(strings.ToUpper(v.Error()), testOPc) {
			t.Errorf("%s: the error quotes a key", name)
		}
	}
	if _, err := s.Create(ctx, basicInput("001010000000003")); err != nil {
		t.Fatalf("valid input refused: %v", err)
	}
	in := basicInput("001010000000004")
	if _, err := s.Update(ctx, "001010000000003", in); err == nil {
		t.Error("update changed the IMSI")
	}
	if _, err := s.Update(ctx, "001010000000099", basicInput("")); !errors.Is(err, ErrNotFound) {
		t.Errorf("update of a missing subscriber: %v", err)
	}
}

func TestListAndDelete(t *testing.T) {
	s, _ := newTestStore()
	ctx := context.Background()
	for _, imsi := range []string{"001010000000011", "001010000000012", "999700000000001"} {
		in := basicInput(imsi)
		in.MSISDN = []string{"4470" + imsi[len(imsi)-4:]}
		if _, err := s.Create(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	items, total, err := s.List(ctx, ListFilter{Prefix: "00101"}, 0, 1)
	if err != nil || total != 2 || len(items) != 1 || items[0].IMSI != "001010000000011" {
		t.Fatalf("list = %+v %d %v", items, total, err)
	}
	if items[0].DNNs[0] != "internet" || items[0].Slices[0] != "1" || items[0].AMBRDLMbps != 1000 {
		t.Errorf("summary = %+v", items[0])
	}
	if items, total, _ := s.List(ctx, ListFilter{Prefix: "+44700001"}, 0, 10); total != 1 || items[0].IMSI != "999700000000001" {
		t.Errorf("msisdn search = %+v", items)
	}
	if _, total, _ := s.List(ctx, ListFilter{Prefix: "abc"}, 0, 10); total != 0 {
		t.Error("non-digit search matched")
	}
	if err := s.Delete(ctx, "001010000000011"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, "001010000000011"); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
	if _, total, _ := s.List(ctx, ListFilter{}, 0, 10); total != 2 {
		t.Errorf("total after delete = %d", total)
	}
}

func TestImport(t *testing.T) {
	s, m := newTestStore()
	ctx := context.Background()
	_ = m.Put(foreignDoc())
	csv := strings.Join([]string{
		"IMSI,k,opc,msisdn,dnns,sst,sd",
		"001010000000021," + testK + "," + testOPc + ",15550000021,internet;ims,1,",
		"# a comment",
		"001010000000022," + testK + ",,,,,",                  // no OPc
		"001010000000002,,,15550000002,internet;ims,1,000001", // update the foreign one
		"001010000000023," + testK + "," + testOPc + ",,,2,zz",
		"12," + testK + "," + testOPc + ",,,,",
		"001010000000024," + strings.ToLower(testK) + "," + testOPc + ",,,,",
	}, "\n")
	res, err := s.Import(ctx, csv)
	if err != nil {
		t.Fatal(err)
	}
	if res.Created != 2 || res.Updated != 1 || len(res.Errors) != 3 {
		t.Fatalf("import = %+v", res)
	}
	wantLines := []int{4, 6, 7}
	for i, e := range res.Errors {
		if e.Line != wantLines[i] {
			t.Errorf("error %d on line %d, want %d (%s)", i, e.Line, wantLines[i], e.Message)
		}
		if strings.Contains(strings.ToUpper(e.Message), testK) {
			t.Error("an import error quotes a key")
		}
	}
	got, _ := s.Get(ctx, "001010000000002")
	if len(got.Slices) != 1 || len(got.Slices[0].Sessions) != 2 || got.Slices[0].Sessions[0].QCI != 8 || got.Slices[0].Sessions[1].DNN != "ims" {
		t.Errorf("import update: %+v", got.Slices)
	}
	d, _ := m.Raw("001010000000002")
	if str(sub(d, "security"), "op") != otherOP {
		t.Error("import replaced keys it was not given")
	}
	if got, _ := s.Get(ctx, "001010000000021"); len(got.Slices[0].Sessions) != 2 || got.MSISDN[0] != "15550000021" {
		t.Errorf("import create: %+v", got)
	}
	for _, bad := range []string{"", "imsi,ki\n1,2", "k,opc\n1,2"} {
		res, err := s.Import(ctx, bad)
		if err != nil || len(res.Errors) != 1 || res.Errors[0].Line != 1 || res.Created+res.Updated != 0 {
			t.Errorf("header %q: %+v %v", bad, res, err)
		}
	}
}

func TestRedact(t *testing.T) {
	err := redact(errors.New("E11000 dup key: { k: \"" + testK + "\" }"))
	if strings.Contains(err.Error(), testK) {
		t.Error("key not redacted")
	}
	if redact(ErrNotFound) != ErrNotFound {
		t.Error("sentinel changed")
	}
}

func TestAMBRUnits(t *testing.T) {
	for _, c := range []struct {
		value float64
		unit  int32
		mbps  float64
	}{{1, 3, 1000}, {1000, 2, 1000}, {512, 1, 0.512}, {2_000_000, 0, 2}, {1, 4, 1_000_000}} {
		d := bson.D{{Key: "value", Value: c.value}, {Key: "unit", Value: c.unit}}
		if got := rateMbps(d); got != c.mbps {
			t.Errorf("%v unit %d = %v Mbps, want %v", c.value, c.unit, got, c.mbps)
		}
	}
	if d := rateDoc(mbpsRate(0.25)); intOr(d, "value", 0) != 250 || intOr(d, "unit", 0) != unitKbps {
		t.Errorf("0.25 Mbps = %v", d)
	}
	// A fractional value another tool wrote moves to a smaller unit.
	if b := readRate(bson.D{{Key: "value", Value: 1.5}, {Key: "unit", Value: int32(3)}}); b != (Bitrate{1500, unitMbps}) {
		t.Errorf("1.5 Gbps = %+v", b)
	}
}
