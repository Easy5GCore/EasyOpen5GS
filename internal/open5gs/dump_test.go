package open5gs

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func randHex(t *testing.T) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// fixture builds Open5GS-shaped subscriber documents with fake keys.
func fixture(t *testing.T) (docs [][]byte, keys map[string]string) {
	t.Helper()
	keys = map[string]string{}
	for i, s := range []struct {
		imsi   string
		msisdn []string
		ims    bool
		opc    bool
	}{
		{"001010000000001", []string{"15550000001"}, true, true},
		{"001010000000002", []string{"15550000002", "15550000012"}, true, false},
		{"001010000000003", nil, true, true},                      // no MSISDN
		{"001010000000004", []string{"15550000004"}, false, true}, // no ims APN
	} {
		k := randHex(t)
		keys[s.imsi] = k
		sec := bson.D{{Key: "k", Value: k}, {Key: "amf", Value: "8000"}, {Key: "sqn", Value: int64(i * 32)}}
		if s.opc {
			sec = append(sec, bson.E{Key: "opc", Value: randHex(t)}, bson.E{Key: "op", Value: nil})
		} else {
			sec = append(sec, bson.E{Key: "op", Value: randHex(t)}, bson.E{Key: "opc", Value: nil})
		}
		sessions := bson.A{bson.D{{Key: "name", Value: "internet"}}}
		if s.ims {
			sessions = append(sessions, bson.D{{Key: "name", Value: "ims"}})
		}
		msisdn := bson.A{}
		for _, m := range s.msisdn {
			msisdn = append(msisdn, m)
		}
		b, err := bson.Marshal(bson.D{{Key: "_id", Value: bson.NewObjectID()}, {Key: "imsi", Value: s.imsi}, {Key: "msisdn", Value: msisdn},
			{Key: "security", Value: sec}, {Key: "slice", Value: bson.A{bson.D{{Key: "sst", Value: 1}, {Key: "session", Value: sessions}}}},
			{Key: "__v", Value: 0}})
		if err != nil {
			t.Fatal(err)
		}
		docs = append(docs, b)
	}
	return docs, keys
}

func le32(v uint32) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, v)
	return b
}

func mustBSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := bson.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// archive writes the mongo-tools archive format: magic, prelude (header,
// metadata, terminator), then blocks (namespace header, documents,
// terminator), interleaving two collections like a concurrent dump.
func archive(t *testing.T, docs [][]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	b.Write(le32(archiveMagic))
	b.Write(mustBSON(t, bson.D{{Key: "concurrent_collections", Value: int32(4)}, {Key: "version", Value: "0.1"},
		{Key: "server_version", Value: "6.0.0"}, {Key: "tool_version", Value: "100.9.0"}}))
	for _, c := range []string{"subscribers", "profiles"} {
		b.Write(mustBSON(t, bson.D{{Key: "db", Value: "open5gs"}, {Key: "collection", Value: c}, {Key: "metadata", Value: "{}"},
			{Key: "size", Value: int32(0)}, {Key: "type", Value: "collection"}}))
	}
	b.Write(le32(terminator))
	ns := func(coll string, eof bool) {
		b.Write(mustBSON(t, bson.D{{Key: "db", Value: "open5gs"}, {Key: "collection", Value: coll}, {Key: "EOF", Value: eof}, {Key: "CRC", Value: int64(0)}}))
	}
	ns("subscribers", false)
	b.Write(docs[0])
	b.Write(docs[1])
	b.Write(le32(terminator))
	ns("profiles", false)
	b.Write(mustBSON(t, bson.D{{Key: "title", Value: "p"}}))
	b.Write(le32(terminator))
	ns("subscribers", false)
	for _, d := range docs[2:] {
		b.Write(d)
	}
	b.Write(le32(terminator))
	ns("subscribers", true)
	b.Write(le32(terminator))
	ns("profiles", true)
	b.Write(le32(terminator))
	return b.Bytes()
}

func gz(b []byte) []byte {
	var o bytes.Buffer
	w := gzip.NewWriter(&o)
	_, _ = w.Write(b)
	_ = w.Close()
	return o.Bytes()
}

func TestParseDumpFormats(t *testing.T) {
	docs, keys := fixture(t)
	var coll bytes.Buffer
	for _, d := range docs {
		coll.Write(d)
	}
	tarOf := func(files map[string][]byte) []byte {
		var o bytes.Buffer
		tw := tar.NewWriter(&o)
		for n, c := range files {
			_ = tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: n, Size: int64(len(c)), Mode: 0o644})
			_, _ = tw.Write(c)
		}
		_ = tw.Close()
		return o.Bytes()
	}
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	f, _ := zw.Create("dump/open5gs/subscribers.bson")
	_, _ = f.Write(coll.Bytes())
	f, _ = zw.Create("dump/open5gs/subscribers.metadata.json")
	_, _ = f.Write([]byte("{}"))
	_ = zw.Close()

	cases := []struct {
		name, file string
		data       []byte
		format     string
	}{
		{"archive", "x.archive", archive(t, docs), "mongodump archive (--archive)"},
		{"archive gzip", "open5gs-subscribers.archive.gz", gz(archive(t, docs)), "mongodump archive (--archive), gzip-compressed"},
		{"bson", "subscribers.bson", coll.Bytes(), "collection file (subscribers.bson)"},
		{"bson gzip", "subscribers.bson.gz", gz(coll.Bytes()), "collection file (subscribers.bson), gzip-compressed"},
		{"tar.gz", "dump.tgz", gz(tarOf(map[string][]byte{"dump/open5gs/subscribers.bson": coll.Bytes(), "dump/open5gs/sessions.bson": {}})), "tar of a dump directory, gzip-compressed"},
		{"tar with gz member", "dump.tar", tarOf(map[string][]byte{"dump/open5gs/subscribers.bson.gz": gz(coll.Bytes())}), "tar of a dump directory"},
		{"zip", "dump.zip", zipBuf.Bytes(), "zip of a dump directory"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, err := ParseDump(bytes.NewReader(c.data), c.file, 64<<20)
			if err != nil {
				t.Fatal(err)
			}
			if d.Format != c.format {
				t.Errorf("format %q, want %q", d.Format, c.format)
			}
			if db := d.Default(); db != "open5gs" || d.Count(db) != 4 {
				t.Fatalf("databases %v, default %q with %d", d.Databases(), db, d.Count(db))
			}
			sc, err := d.Scan("open5gs")
			if err != nil {
				t.Fatal(err)
			}
			for _, k := range keys {
				if bytes.Contains([]byte(fmt.Sprintf("%+v", sc)), []byte(k)) {
					t.Errorf("a key leaked into the scan")
				}
			}
			got := map[string]Candidate{}
			for _, x := range sc.Candidates {
				got[x.IMSI] = x
			}
			if c1 := got["001010000000001"]; c1.Problem != "" || c1.KeyType != "opc" || len(c1.DNNs) == 0 {
				t.Errorf("candidate 1: %+v", c1)
			}
			if c2 := got["001010000000002"]; c2.KeyType != "op" || len(c2.MSISDNs) != 2 {
				t.Errorf("candidate 2: %+v", c2)
			}
			if c3 := got["001010000000003"]; c3.Problem != "" || len(c3.MSISDNs) != 0 {
				t.Errorf("candidate 3 (no MSISDN is fine): %+v", c3)
			}
			d.Clear()
			if d.Count("open5gs") != 0 {
				t.Error("clear kept documents")
			}
		})
	}
}

func TestParseDumpRejects(t *testing.T) {
	docs, _ := fixture(t)
	a := archive(t, docs)
	for name, data := range map[string][]byte{
		"text":           []byte("hello, this is not a dump at all, just text that goes on"),
		"truncated":      a[:len(a)-30],
		"no subscribers": func() []byte { b := mustBSON(t, bson.D{{Key: "title", Value: "x"}}); return b }(),
		"bad gzip":       {0x1f, 0x8b, 0, 1, 2, 3},
		"too large":      gz(bytes.Repeat(a, 50)),
	} {
		max := int64(64 << 20)
		if name == "too large" {
			max = int64(len(a) * 3)
		}
		if _, err := ParseDump(bytes.NewReader(data), "x", max); !errors.Is(err, ErrDump) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
