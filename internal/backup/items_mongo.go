package backup

import (
	"bufio"
	"compress/gzip"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// This file reads the archive mongodump --archive --gzip writes (the format
// of mongo-tools' archive package) and renders its documents as text. The
// archive is only parsed, never restored.
//
// Layout: the magic number 0x8199e26d (little endian); a BSON header
// document; the collection metadata documents, ended by a terminator
// (a 4-byte -1); then, per collection segment, a BSON namespace header
// {db, collection, EOF, CRC}, its documents, and a terminator. Segments of
// different collections may interleave.

const mongoArchiveMagic = 0x8199e26d

type mongoDoc struct {
	db, coll string
	raw      bson.Raw
}

// readMongoArchive calls visit for every document of every collection.
func readMongoArchive(r io.Reader, visit func(mongoDoc) error) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("not a gzipped mongodump archive: %w", err)
	}
	defer gz.Close()
	br := bufio.NewReaderSize(gz, 1<<20)
	var magic [4]byte
	if _, err := io.ReadFull(br, magic[:]); err != nil {
		return err
	}
	if binary.LittleEndian.Uint32(magic[:]) != mongoArchiveMagic {
		return errors.New("not a mongodump archive (bad magic number)")
	}
	readDoc := func() (raw bson.Raw, terminator bool, err error) {
		var l [4]byte
		if _, err := io.ReadFull(br, l[:]); err != nil {
			return nil, false, err
		}
		n := int32(binary.LittleEndian.Uint32(l[:]))
		if n == -1 {
			return nil, true, nil
		}
		if n < 5 || n > 64<<20 {
			return nil, false, fmt.Errorf("bad document length %d in the archive", n)
		}
		b := make([]byte, n)
		copy(b, l[:])
		if _, err := io.ReadFull(br, b[4:]); err != nil {
			return nil, false, err
		}
		return bson.Raw(b), false, nil
	}
	// The header document, then the collection metadata up to a terminator.
	if _, term, err := readDoc(); err != nil || term {
		return fmt.Errorf("the archive has no header: %v", err)
	}
	for {
		_, term, err := readDoc()
		if err != nil {
			return err
		}
		if term {
			break
		}
	}
	var db, coll string
	var have bool
	for {
		hdr, term, err := readDoc()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if term {
			continue
		}
		var h struct {
			DB   string `bson:"db"`
			Coll string `bson:"collection"`
			EOF  bool   `bson:"EOF"`
		}
		if err := bson.Unmarshal(hdr, &h); err != nil {
			return fmt.Errorf("a bad segment header: %w", err)
		}
		db, coll, have = h.DB, h.Coll, !h.EOF
		for {
			doc, term, err := readDoc()
			if err != nil {
				return err
			}
			if term {
				break
			}
			if have {
				if err := visit(mongoDoc{db: db, coll: coll, raw: doc}); err != nil {
					return err
				}
			}
		}
	}
}

// writeBSON writes v as indented JSON. A field whose name is secret is
// replaced by its stand-in, whatever it holds.
func writeBSON(b *strings.Builder, m *masker, name string, v any, ind int) {
	pad := strings.Repeat("  ", ind)
	switch x := v.(type) {
	case bson.D:
		if len(x) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{\n")
		for i, e := range x {
			b.WriteString(pad + "  " + strconv.Quote(e.Key) + ": ")
			writeBSON(b, m, e.Key, e.Value, ind+1)
			if i < len(x)-1 {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		b.WriteString(pad + "}")
	case bson.A:
		if len(x) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteString("[\n")
		for i, e := range x {
			b.WriteString(pad + "  ")
			writeBSON(b, m, name, e, ind+1)
			if i < len(x)-1 {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		b.WriteString(pad + "]")
	case nil:
		b.WriteString("null")
	default:
		if secretName(name) {
			b.WriteString(strconv.Quote(m.mask(scalarText(v))))
			return
		}
		switch y := v.(type) {
		case string:
			if strings.Contains(y, "-----BEGIN ") {
				y = m.maskPEM(y)
			}
			b.WriteString(strconv.Quote(y))
		case bool, int32, int64:
			fmt.Fprint(b, y)
		case float64:
			b.WriteString(strconv.FormatFloat(y, 'g', -1, 64))
		default:
			b.WriteString(strconv.Quote(scalarText(v)))
		}
	}
}

func scalarText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bson.ObjectID:
		return x.Hex()
	case bson.DateTime:
		return x.Time().UTC().Format("2006-01-02T15:04:05.000Z")
	case bson.Binary:
		return hex.EncodeToString(x.Data)
	case []byte:
		return hex.EncodeToString(x)
	}
	return fmt.Sprint(v)
}

// mongoRecord renders one document: its sort key (the IMSI of a
// subscriber, else the _id) and its text.
func mongoRecord(m *masker, coll string, raw bson.Raw) record {
	var d bson.D
	if err := bson.Unmarshal(raw, &d); err != nil {
		return newRecord("?"+hex.EncodeToString(raw[:min(8, len(raw))]), "(unreadable document: "+err.Error()+")")
	}
	key := ""
	for _, e := range d {
		if e.Key == "imsi" && coll == "subscribers" {
			key = scalarText(e.Value)
			break
		}
		if e.Key == "_id" && key == "" {
			key = scalarText(e.Value)
		}
	}
	var b strings.Builder
	writeBSON(&b, m, "", d, 0)
	return newRecord(key, b.String())
}
