package subscribers

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/paulmataruso/easyopen5gs/internal/open5gs"
)

// TestMongoIntegration runs the store against a real MongoDB when
// EASYOPEN5GS_TEST_MONGO is a URI (e.g. mongodb://localhost). It works in a
// throw-away database and drops it afterwards; open5gs data is not touched.
func TestMongoIntegration(t *testing.T) {
	uri := os.Getenv("EASYOPEN5GS_TEST_MONGO")
	if uri == "" {
		t.Skip("EASYOPEN5GS_TEST_MONGO is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c, _, err := open5gs.Connect(ctx, uri)
	if err != nil {
		t.Fatal(redact(err))
	}
	defer func() { _ = c.Disconnect(context.Background()) }()
	db := c.Database("easyopen5gs_test_" + strconv.FormatInt(time.Now().UnixNano(), 36))
	defer func() { _ = db.Drop(context.Background()) }()
	coll := db.Collection("subscribers")
	s := NewWithCollection(NewMongoCollection(coll))

	in := basicInput("001010000000031")
	in.MSISDN = []string{"15550000031"}
	if _, err := s.Create(ctx, in); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, in); err != ErrExists {
		t.Errorf("duplicate create: %v", err)
	}
	if _, err := coll.InsertOne(ctx, foreignDoc()); err != nil {
		t.Fatal(err)
	}
	items, total, err := s.List(ctx, ListFilter{Prefix: "1555000003"}, 0, 10)
	if err != nil || total != 1 || items[0].IMSI != "001010000000031" {
		t.Fatalf("list = %+v %d %v", items, total, err)
	}
	prev, err := s.Get(ctx, "001010000000002")
	if err != nil {
		t.Fatal(err)
	}
	up := prev.input()
	up.Slices[0].Sessions = append(up.Slices[0].Sessions, SubscriberSessionInput{DNN: "ims"})
	if _, err := s.Update(ctx, "001010000000002", up); err != nil {
		t.Fatal(err)
	}
	var raw bson.D
	if err := coll.FindOne(ctx, bson.D{{Key: "imsi", Value: "001010000000002"}}).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := get(raw, "nickname"); !ok || str(sub(raw, "security"), "rand") != "R" {
		t.Error("update dropped fields other tools wrote")
	}
	if v, _ := get(sub(raw, "security"), "sqn"); v != int64(4321) {
		t.Errorf("sqn = %#v", v)
	}
	res, err := s.Import(ctx, "imsi,k,opc\n001010000000032,"+testK+","+testOPc+"\n")
	if err != nil || res.Created != 1 {
		t.Errorf("import = %+v %v", res, err)
	}
	if err := s.Delete(ctx, "001010000000031"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, "001010000000031"); err != ErrNotFound {
		t.Errorf("get after delete: %v", err)
	}

	// Every field, the list filters (as a Mongo query), facets, export and
	// bulk delete against a real server, in a collection of their own.
	s = NewWithCollection(NewMongoCollection(db.Collection("subscribers_fields")))
	full := fullInput("001010000000041")
	got, err := s.Create(ctx, full)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.Update(ctx, got.IMSI, got.input())
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(again) != fmt.Sprint(got) {
		t.Errorf("read-back update changed the subscriber:\n%v\n%v", got, again)
	}
	if _, err := s.Create(ctx, basicInput("001010000000042")); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		f    ListFilter
		want int
	}{
		{ListFilter{}, 2},
		{ListFilter{DNN: "ims"}, 1},
		{ListFilter{DNN: "internet"}, 2},
		{ListFilter{SST: 2, SD: "0000ab", SliceSet: true}, 1},
		{ListFilter{SST: 1, SliceSet: true}, 2},
		{ListFilter{Status: "barred"}, 1},
		{ListFilter{Status: "granted"}, 1},
		{ListFilter{Prefix: "15550000041"}, 1},
		{ListFilter{Status: "granted", DNN: "ims"}, 0},
	} {
		if _, total, err := s.List(ctx, c.f, 0, 10); err != nil || total != c.want {
			t.Errorf("List(%+v) = %d, %v; want %d", c.f, total, err, c.want)
		}
	}
	fc, err := s.Facets(ctx)
	if err != nil || fc.Total != 2 || fc.Barred != 1 || fc.WithIMS != 1 || fc.Static != 1 {
		t.Errorf("facets = %+v, %v", fc, err)
	}
	csv, missing, err := s.Export(ctx, []string{"001010000000041", "001010000000099"}, true)
	if err != nil || len(missing) != 1 || !strings.Contains(strings.ToLower(csv), strings.ToLower(testK)) {
		t.Errorf("export: missing %v, err %v", missing, err)
	}
	res2, err := s.DeleteMany(ctx, []string{"001010000000041", "001010000000042", "001010000000099"})
	if err != nil || len(res2.Deleted) != 2 || len(res2.Missing) != 1 {
		t.Errorf("delete many = %+v, %v", res2, err)
	}
}
