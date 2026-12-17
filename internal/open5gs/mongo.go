// Package open5gs reads Open5GS subscribers from a MongoDB, live or from a
// mongodump, without mongo-tools. It is the read side the core's subscriber
// store builds on (the writer lives with the core provisioner).
package open5gs

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"
)

// DefaultURI is the local MongoDB the Open5GS packages use.
const DefaultURI = "mongodb://localhost/open5gs"

// ErrURI means the connection string is unusable.
var ErrURI = errors.New("invalid MongoDB URI")

// Candidate is an Open5GS subscriber as a scan shows it (no keys).
type Candidate struct {
	IMSI    string   `json:"imsi"`
	MSISDNs []string `json:"msisdns"`
	// DNNs are the session names (APNs/DNNs) of every slice.
	DNNs []string `json:"dnns"`
	// KeyType is "opc", "op" or "" (no usable key).
	KeyType string `json:"key_type"`
	// Problem says why the subscriber can't be used, if it can't.
	Problem string `json:"problem,omitempty"`
}

// Scan is the result of reading Open5GS.
type Scan struct {
	Database   string      `json:"database"`
	Candidates []Candidate `json:"candidates"`
}

// RedactURI hides the password in a MongoDB URI.
func RedactURI(uri string) string {
	u, err := url.Parse(uri)
	if err != nil {
		return "mongodb://…"
	}
	if u.User != nil {
		if _, ok := u.User.Password(); ok {
			u.User = url.UserPassword(u.User.Username(), "xxxxx")
		}
	}
	return u.String()
}

// subDoc is the part of an Open5GS subscriber document a scan reads.
type subDoc struct {
	IMSI     string   `bson:"imsi"`
	MSISDN   []string `bson:"msisdn"`
	Security struct {
		K   string `bson:"k"`
		OPc string `bson:"opc"`
		OP  string `bson:"op"`
		AMF string `bson:"amf"`
	} `bson:"security"`
	Slice []struct {
		Session []struct {
			Name string `bson:"name"`
		} `bson:"session"`
	} `bson:"slice"`
}

// Connect opens and pings a MongoDB; it returns the client and the
// database the URI names ("open5gs" when it names none).
func Connect(ctx context.Context, uri string) (*mongo.Client, string, error) {
	uri = strings.TrimSpace(uri)
	if !strings.HasPrefix(uri, "mongodb://") && !strings.HasPrefix(uri, "mongodb+srv://") {
		return nil, "", fmt.Errorf("%w: it must start with mongodb:// or mongodb+srv://", ErrURI)
	}
	u, err := url.Parse(uri)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %s", ErrURI, RedactURI(uri))
	}
	db := strings.TrimPrefix(u.Path, "/")
	if db == "" {
		db = "open5gs"
	}
	opts := options.Client().ApplyURI(uri).SetServerSelectionTimeout(8 * time.Second).SetConnectTimeout(8 * time.Second).
		SetReadPreference(readpref.PrimaryPreferred()).SetAppName("easyopen5gs")
	c, err := mongo.Connect(opts)
	if err != nil {
		return nil, "", fmt.Errorf("connect to %s: %w", RedactURI(uri), err)
	}
	if err := c.Ping(ctx, readpref.PrimaryPreferred()); err != nil {
		_ = c.Disconnect(context.WithoutCancel(ctx))
		return nil, "", fmt.Errorf("connect to %s: %w", RedactURI(uri), err)
	}
	return c, db, nil
}

func (d subDoc) candidate() Candidate {
	c := Candidate{IMSI: d.IMSI, MSISDNs: []string{}, DNNs: []string{}}
	for _, m := range d.MSISDN {
		if m = strings.TrimSpace(m); m != "" {
			c.MSISDNs = append(c.MSISDNs, m)
		}
	}
	for _, s := range d.Slice {
		for _, ss := range s.Session {
			if ss.Name != "" {
				c.DNNs = append(c.DNNs, ss.Name)
			}
		}
	}
	switch {
	case d.Security.OPc != "":
		c.KeyType = "opc"
	case d.Security.OP != "":
		c.KeyType = "op"
	}
	switch {
	case len(c.IMSI) < 6 || len(c.IMSI) > 15:
		c.Problem = "IMSI is not 6 to 15 digits"
	case d.Security.K == "" || c.KeyType == "":
		c.Problem = "no K/OPc"
	case len(c.DNNs) == 0:
		c.Problem = "no APN/DNN"
	}
	return c
}

// ScanSubscribers lists the subscribers of a live MongoDB (without keys).
func ScanSubscribers(ctx context.Context, uri string) (*Scan, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	c, db, err := Connect(ctx, uri)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Disconnect(context.WithoutCancel(ctx)) }()
	cur, err := c.Database(db).Collection("subscribers").Find(ctx, bson.D{},
		options.Find().SetProjection(bson.D{{Key: "imsi", Value: 1}, {Key: "msisdn", Value: 1}, {Key: "security", Value: 1}, {Key: "slice.session.name", Value: 1}}).SetLimit(maxSubscribers))
	if err != nil {
		return nil, fmt.Errorf("read subscribers: %w", err)
	}
	defer cur.Close(ctx)
	out := &Scan{Database: db, Candidates: []Candidate{}}
	for cur.Next(ctx) {
		var d subDoc
		if err := cur.Decode(&d); err != nil {
			continue
		}
		out.Candidates = append(out.Candidates, d.candidate())
		d.Security.K, d.Security.OPc, d.Security.OP = "", "", ""
	}
	if err := cur.Err(); err != nil {
		return nil, err
	}
	sortCandidates(out.Candidates)
	return out, nil
}

// maxSubscribers bounds what one scan or dump reads.
const maxSubscribers = 100000
