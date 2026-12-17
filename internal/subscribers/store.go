package subscribers

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/paulmataruso/easyopen5gs/internal/open5gs"
)

// Collection is what the store needs from the subscribers collection.
// Documents are raw (bson.D), so unknown fields survive a rewrite.
type Collection interface {
	// Get returns the document of imsi, or ErrNotFound.
	Get(ctx context.Context, imsi string) (bson.D, error)
	// List returns documents (without security) that match f, sorted by
	// IMSI, and the match count.
	List(ctx context.Context, f ListFilter, offset, limit int) ([]bson.D, int, error)
	// Facets counts the subscribers per DNN, slice and status.
	Facets(ctx context.Context) (*SubscriberFacets, error)
	// Insert adds a document, or returns ErrExists.
	Insert(ctx context.Context, doc bson.D) error
	// Replace rewrites the document of imsi, or returns ErrNotFound.
	Replace(ctx context.Context, imsi string, doc bson.D) error
	// Delete removes the document of imsi, or returns ErrNotFound.
	Delete(ctx context.Context, imsi string) error
}

// Store reads and writes subscribers.
type Store struct {
	mu   sync.Mutex // serializes read-modify-write
	cmu  sync.Mutex
	coll Collection
	open func(ctx context.Context) (Collection, error)
	// purposes maps the core's DNNs to their purposes (defaults.go).
	purposes func(ctx context.Context) map[string]string
}

// New returns a store on the MongoDB at uri ("" = open5gs.DefaultURI). It
// connects on first use and reconnects after a failure.
func New(uri string) *Store {
	if uri == "" {
		uri = open5gs.DefaultURI
	}
	return &Store{open: func(ctx context.Context) (Collection, error) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		c, db, err := open5gs.Connect(ctx, uri)
		if err != nil {
			return nil, fmt.Errorf("%w: %s", ErrUnavailable, redactText(err.Error()))
		}
		return NewMongoCollection(c.Database(db).Collection("subscribers")), nil
	}}
}

// NewWithCollection returns a store on c (tests, other backends).
func NewWithCollection(c Collection) *Store { return &Store{coll: c} }

func (s *Store) collection(ctx context.Context) (Collection, error) {
	s.cmu.Lock()
	defer s.cmu.Unlock()
	if s.coll != nil {
		return s.coll, nil
	}
	c, err := s.open(ctx)
	if err != nil {
		return nil, err
	}
	s.coll = c
	return c, nil
}

// ListFilter selects subscribers. Empty fields match everything.
type ListFilter struct {
	// Prefix is an IMSI or MSISDN prefix (digits).
	Prefix string
	// DNN is a session name (case-sensitive, as stored).
	DNN string
	// Slice is "1" (SST 1 without SD) or "1:000001"; SliceSet tells an
	// empty filter from SST-only.
	SST      int
	SD       string
	SliceSet bool
	// Status is "granted" (service granted), "barred" (operator
	// determined barring) or "" (any).
	Status string
}

// ParseSlice reads a slice filter "1" or "1:000001".
func ParseSlice(v string) (sst int, sd string, ok bool) {
	v = strings.TrimSpace(v)
	a, b, has := strings.Cut(v, ":")
	n, err := strconv.Atoi(a)
	if err != nil || n < 1 || n > 255 {
		return 0, "", false
	}
	if has {
		b = strings.ToLower(b)
		if !isHex(b, 6) {
			return 0, "", false
		}
	}
	return n, b, true
}

// matches reports whether a document matches f (the in-memory filter;
// MongoDB gets the same as a query).
func (f ListFilter) matches(d bson.D) bool {
	if f.Prefix != "" && !strings.HasPrefix(str(d, "imsi"), f.Prefix) {
		hit := false
		for _, m := range strList(mustGet(d, "msisdn")) {
			hit = hit || strings.HasPrefix(m, f.Prefix)
		}
		if !hit {
			return false
		}
	}
	if st := intOr(d, "subscriber_status", 0); (f.Status == "granted" && st != StatusServiceGranted) ||
		(f.Status == "barred" && st != StatusOperatorDeterminedBarring) {
		return false
	}
	if f.DNN == "" && !f.SliceSet {
		return true
	}
	for _, x := range asArray(mustGet(d, "slice")) {
		sd := asDoc(x)
		if f.SliceSet && (intOr(sd, "sst", 0) != f.SST || str(sd, "sd") != f.SD) {
			continue
		}
		if f.DNN == "" {
			return true
		}
		for _, y := range asArray(mustGet(sd, "session")) {
			if str(asDoc(y), "name") == f.DNN {
				return true
			}
		}
	}
	return false
}

// List returns the subscribers that match f (an IMSI or MSISDN prefix,
// a DNN, a slice, a status).
func (s *Store) List(ctx context.Context, f ListFilter, offset, limit int) ([]SubscriberSummary, int, error) {
	f.Prefix = strings.TrimPrefix(strings.TrimSpace(f.Prefix), "+")
	f.DNN = strings.TrimSpace(f.DNN)
	out := []SubscriberSummary{}
	if f.Prefix != "" && !isDigits(f.Prefix) {
		return out, 0, nil
	}
	c, err := s.collection(ctx)
	if err != nil {
		return nil, 0, err
	}
	docs, total, err := c.List(ctx, f, offset, limit)
	if err != nil {
		return nil, 0, redact(err)
	}
	for _, d := range docs {
		out = append(out, summary(d))
	}
	return out, total, nil
}

// SubscriberFacetCount is one value of a facet and how many subscribers
// have it.
type SubscriberFacetCount struct {
	Value string `json:"value" doc:"A DNN, or a slice as 1 / 1:000001"`
	Count int    `json:"count"`
}

// SubscriberFacets are the values the list can be filtered by.
type SubscriberFacets struct {
	Total   int                    `json:"total"`
	Barred  int                    `json:"barred" doc:"Subscribers with status operator determined barring"`
	DNNs    []SubscriberFacetCount `json:"dnns"`
	Slices  []SubscriberFacetCount `json:"slices"`
	Static  int                    `json:"static" doc:"Subscribers with a static UE address"`
	WithIMS int                    `json:"with_ims" doc:"Subscribers with an ims session"`
}

// facetsOf counts docs (the in-memory and fallback implementation).
func facetsOf(docs []bson.D) *SubscriberFacets {
	out := &SubscriberFacets{DNNs: []SubscriberFacetCount{}, Slices: []SubscriberFacetCount{}}
	dnns, slices := map[string]int{}, map[string]int{}
	for _, d := range docs {
		sm := summary(d)
		out.Total++
		if sm.SubscriberStatus == StatusOperatorDeterminedBarring {
			out.Barred++
		}
		if len(sm.StaticIPs) > 0 {
			out.Static++
		}
		for _, n := range sm.DNNs {
			dnns[n]++
			if strings.EqualFold(n, "ims") {
				out.WithIMS++
			}
		}
		for _, k := range sm.Slices {
			slices[k]++
		}
	}
	for _, x := range []struct {
		m   map[string]int
		dst *[]SubscriberFacetCount
	}{{dnns, &out.DNNs}, {slices, &out.Slices}} {
		for k, n := range x.m {
			*x.dst = append(*x.dst, SubscriberFacetCount{Value: k, Count: n})
		}
		sort.Slice(*x.dst, func(i, j int) bool {
			a, b := (*x.dst)[i], (*x.dst)[j]
			return a.Count > b.Count || (a.Count == b.Count && a.Value < b.Value)
		})
	}
	return out
}

// Facets counts the subscribers per DNN, slice and status.
func (s *Store) Facets(ctx context.Context) (*SubscriberFacets, error) {
	c, err := s.collection(ctx)
	if err != nil {
		return nil, err
	}
	f, err := c.Facets(ctx)
	return f, redact(err)
}

func (s *Store) raw(ctx context.Context, imsi string) (Collection, bson.D, error) {
	if !ValidIMSI(imsi) {
		return nil, nil, ErrNotFound
	}
	c, err := s.collection(ctx)
	if err != nil {
		return nil, nil, err
	}
	d, err := c.Get(ctx, imsi)
	if err != nil {
		return nil, nil, redact(err)
	}
	return c, d, nil
}

func masked(d bson.D) *Subscriber {
	sub := fromDoc(d)
	sub.K, sub.OPc, sub.OP = "", "", ""
	return &sub
}

// Get returns a subscriber with its keys masked.
func (s *Store) Get(ctx context.Context, imsi string) (*Subscriber, error) {
	_, d, err := s.raw(ctx, imsi)
	if err != nil {
		return nil, err
	}
	return masked(d), nil
}

// Keys returns a subscriber's keys.
func (s *Store) Keys(ctx context.Context, imsi string) (*SubscriberKeys, error) {
	_, d, err := s.raw(ctx, imsi)
	if err != nil {
		return nil, err
	}
	sub := fromDoc(d)
	return &SubscriberKeys{K: sub.K, OPc: sub.OPc, OP: sub.OP, AMF: sub.AMF}, nil
}

// prepare normalizes and validates an input; for OP-only input it
// derives OPc from K (the input's or, on update, the stored one).
func prepare(in SubscriberInput, create bool, storedK string) (SubscriberInput, error) {
	normalize(&in)
	if v := validate(in, create); len(v) > 0 {
		return in, v
	}
	if in.OP != "" {
		k := in.K
		if k == "" {
			k = strings.ToUpper(storedK)
		}
		if !isHex(k, 32) {
			return in, ValidationError{{"op", "OPc can't be derived: the subscriber has no K; give K too"}}
		}
		opc, err := deriveOPc(k, in.OP)
		if err != nil {
			return in, ValidationError{{"op", err.Error()}}
		}
		in.OPc, in.OP = opc, ""
	}
	return in, nil
}

// Create adds a subscriber.
func (s *Store) Create(ctx context.Context, in SubscriberInput) (*Subscriber, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.create(ctx, in)
}

func (s *Store) create(ctx context.Context, in SubscriberInput) (*Subscriber, error) {
	s.applySessionDefaults(ctx, &in)
	in, err := prepare(in, true, "")
	if err != nil {
		return nil, err
	}
	c, err := s.collection(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := c.Get(ctx, in.IMSI); err == nil {
		return nil, ErrExists
	} else if !errors.Is(err, ErrNotFound) {
		return nil, redact(err)
	}
	d := apply(newDoc(in.IMSI), in)
	if err := c.Insert(ctx, d); err != nil {
		return nil, redact(err)
	}
	return masked(d), nil
}

// Update replaces a subscriber's settings; empty k/opc/op/amf keep the
// stored ones. RestartHint is set when slices or DNNs changed.
func (s *Store) Update(ctx context.Context, imsi string, in SubscriberInput) (*Subscriber, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.update(ctx, imsi, in)
}

func (s *Store) update(ctx context.Context, imsi string, in SubscriberInput) (*Subscriber, error) {
	if in.IMSI = strings.TrimSpace(in.IMSI); in.IMSI != "" && in.IMSI != imsi {
		return nil, ValidationError{{"imsi", "can't be changed; create a new subscriber instead"}}
	}
	in.IMSI = imsi
	c, base, err := s.raw(ctx, imsi)
	if err != nil {
		return nil, err
	}
	prev := fromDoc(base)
	s.applySessionDefaults(ctx, &in)
	in, err = prepare(in, false, prev.K)
	if err != nil {
		return nil, err
	}
	d := apply(base, in)
	if err := c.Replace(ctx, imsi, d); err != nil {
		return nil, redact(err)
	}
	out := masked(d)
	if dnnSet(prev.Slices) != dnnSet(out.Slices) {
		out.RestartHint = RestartHint
	}
	return out, nil
}

// Delete removes a subscriber.
func (s *Store) Delete(ctx context.Context, imsi string) error {
	if !ValidIMSI(imsi) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.collection(ctx)
	if err != nil {
		return err
	}
	return redact(c.Delete(ctx, imsi))
}

// SubscriberBulkResult is what a bulk operation did.
type SubscriberBulkResult struct {
	Deleted []string `json:"deleted"`
	Missing []string `json:"missing" doc:"IMSIs that did not exist"`
}

// DeleteMany removes subscribers; unknown IMSIs are reported, not errors.
func (s *Store) DeleteMany(ctx context.Context, imsis []string) (*SubscriberBulkResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.collection(ctx)
	if err != nil {
		return nil, err
	}
	out := &SubscriberBulkResult{Deleted: []string{}, Missing: []string{}}
	seen := map[string]bool{}
	for _, imsi := range imsis {
		if seen[imsi] {
			continue
		}
		seen[imsi] = true
		if !ValidIMSI(imsi) {
			out.Missing = append(out.Missing, imsi)
			continue
		}
		switch err := c.Delete(ctx, imsi); {
		case err == nil:
			out.Deleted = append(out.Deleted, imsi)
		case errors.Is(err, ErrNotFound):
			out.Missing = append(out.Missing, imsi)
		default:
			return out, redact(err)
		}
	}
	return out, nil
}

// ExportColumns are the columns Export writes: the import's, so an
// exported file imports back.
var ExportColumns = []string{"imsi", "k", "opc", "amf", "msisdn", "dnns", "sst", "sd"}

// Export writes subscribers as CSV in the import format, one line per
// slice. Keys are included only when withKeys is set (k and opc are
// empty otherwise, which an import reads as "keep the stored keys").
// missing lists the IMSIs that were not found.
func (s *Store) Export(ctx context.Context, imsis []string, withKeys bool) (string, []string, error) {
	c, err := s.collection(ctx)
	if err != nil {
		return "", nil, err
	}
	var b strings.Builder
	w := csv.NewWriter(&b)
	_ = w.Write(ExportColumns)
	missing := []string{}
	seen := map[string]bool{}
	for _, imsi := range imsis {
		if seen[imsi] {
			continue
		}
		seen[imsi] = true
		if !ValidIMSI(imsi) {
			missing = append(missing, imsi)
			continue
		}
		d, err := c.Get(ctx, imsi)
		if errors.Is(err, ErrNotFound) {
			missing = append(missing, imsi)
			continue
		}
		if err != nil {
			return "", nil, redact(err)
		}
		sub := fromDoc(d)
		k, opc := "", ""
		if withKeys {
			k, opc = sub.K, sub.OPc
			if opc == "" && sub.OP != "" && isHex(sub.K, 32) {
				opc, _ = deriveOPc(strings.ToUpper(sub.K), strings.ToUpper(sub.OP))
			}
		}
		for _, sl := range sub.Slices {
			dnns := []string{}
			for _, ss := range sl.Sessions {
				dnns = append(dnns, ss.DNN)
			}
			_ = w.Write([]string{sub.IMSI, k, opc, sub.AMF, strings.Join(sub.MSISDN, ";"), strings.Join(dnns, ";"),
				strconv.Itoa(sl.SST), sl.SD})
		}
	}
	w.Flush()
	return b.String(), missing, w.Error()
}

// hex32 finds anything that could be a key in an error text.
var hex32 = regexp.MustCompile(`(?i)[0-9a-f]{32}`)

func redactText(s string) string { return hex32.ReplaceAllString(s, "<redacted>") }

// redactedError keeps errors.Is working while hiding key-like text.
type redactedError struct {
	msg string
	err error
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.err }

// redact hides key material that a driver error may quote.
func redact(err error) error {
	if err == nil {
		return nil
	}
	var v ValidationError
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrExists) || errors.As(err, &v) {
		return err
	}
	msg := err.Error()
	if r := redactText(msg); r != msg {
		return &redactedError{msg: r, err: errors.Unwrap(err)}
	}
	return err
}

// unreachable marks connection failures and timeouts as ErrUnavailable.
func unreachable(err error) error {
	if err != nil && (mongo.IsNetworkError(err) || mongo.IsTimeout(err) || errors.Is(err, mongo.ErrClientDisconnected)) {
		return fmt.Errorf("%w: %s", ErrUnavailable, redactText(err.Error()))
	}
	return err
}

// mongoCollection is the MongoDB Collection.
type mongoCollection struct{ c *mongo.Collection }

// NewMongoCollection wraps a MongoDB subscribers collection.
func NewMongoCollection(c *mongo.Collection) Collection { return &mongoCollection{c: c} }

func (m *mongoCollection) Get(ctx context.Context, imsi string) (bson.D, error) {
	var d bson.D
	err := m.c.FindOne(ctx, bson.D{{Key: "imsi", Value: imsi}}).Decode(&d)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	return d, unreachable(err)
}

// query is f as a MongoDB filter.
func (f ListFilter) query() bson.D {
	and := bson.A{}
	if f.Prefix != "" { // digits only (checked by the store)
		re := bson.Regex{Pattern: "^" + regexp.QuoteMeta(f.Prefix)}
		and = append(and, bson.D{{Key: "$or", Value: bson.A{
			bson.D{{Key: "imsi", Value: re}},
			bson.D{{Key: "msisdn", Value: re}},
		}}})
	}
	switch f.Status {
	case "granted":
		and = append(and, bson.D{{Key: "subscriber_status", Value: bson.D{{Key: "$in", Value: bson.A{StatusServiceGranted, nil}}}}})
	case "barred":
		and = append(and, bson.D{{Key: "subscriber_status", Value: StatusOperatorDeterminedBarring}})
	}
	if f.SliceSet || f.DNN != "" {
		el := bson.D{}
		if f.SliceSet {
			el = append(el, bson.E{Key: "sst", Value: f.SST})
			if f.SD == "" {
				el = append(el, bson.E{Key: "sd", Value: bson.D{{Key: "$in", Value: bson.A{nil, ""}}}})
			} else {
				el = append(el, bson.E{Key: "sd", Value: f.SD})
			}
		}
		if f.DNN != "" {
			el = append(el, bson.E{Key: "session.name", Value: f.DNN})
		}
		and = append(and, bson.D{{Key: "slice", Value: bson.D{{Key: "$elemMatch", Value: el}}}})
	}
	if len(and) == 0 {
		return bson.D{}
	}
	return bson.D{{Key: "$and", Value: and}}
}

func (m *mongoCollection) List(ctx context.Context, f ListFilter, offset, limit int) ([]bson.D, int, error) {
	filter := f.query()
	total, err := m.c.CountDocuments(ctx, filter)
	if err != nil {
		return nil, 0, unreachable(err)
	}
	cur, err := m.c.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "imsi", Value: 1}}).
		SetSkip(int64(offset)).SetLimit(int64(limit)).SetProjection(bson.D{{Key: "security", Value: 0}}))
	if err != nil {
		return nil, 0, unreachable(err)
	}
	defer cur.Close(ctx)
	out := []bson.D{}
	for cur.Next(ctx) {
		var d bson.D
		if err := cur.Decode(&d); err != nil {
			return nil, 0, err
		}
		out = append(out, d)
	}
	return out, int(total), cur.Err()
}

// facetsLimit bounds the documents Facets reads.
const facetsLimit = 200000

func (m *mongoCollection) Facets(ctx context.Context) (*SubscriberFacets, error) {
	cur, err := m.c.Find(ctx, bson.D{}, options.Find().SetLimit(facetsLimit).SetProjection(bson.D{
		{Key: "imsi", Value: 1}, {Key: "subscriber_status", Value: 1}, {Key: "slice.sst", Value: 1}, {Key: "slice.sd", Value: 1},
		{Key: "slice.session.name", Value: 1}, {Key: "slice.session.ue", Value: 1}}))
	if err != nil {
		return nil, unreachable(err)
	}
	defer cur.Close(ctx)
	docs := []bson.D{}
	for cur.Next(ctx) {
		var d bson.D
		if err := cur.Decode(&d); err != nil {
			return nil, err
		}
		docs = append(docs, d)
	}
	if err := cur.Err(); err != nil {
		return nil, unreachable(err)
	}
	return facetsOf(docs), nil
}

func (m *mongoCollection) Insert(ctx context.Context, doc bson.D) error {
	_, err := m.c.InsertOne(ctx, doc)
	if mongo.IsDuplicateKeyError(err) {
		return ErrExists
	}
	return unreachable(err)
}

func (m *mongoCollection) Replace(ctx context.Context, imsi string, doc bson.D) error {
	r, err := m.c.ReplaceOne(ctx, bson.D{{Key: "imsi", Value: imsi}}, doc)
	if err != nil {
		return unreachable(err)
	}
	if r.MatchedCount == 0 {
		return ErrNotFound
	}
	return nil
}

func (m *mongoCollection) Delete(ctx context.Context, imsi string) error {
	r, err := m.c.DeleteOne(ctx, bson.D{{Key: "imsi", Value: imsi}})
	if err != nil {
		return unreachable(err)
	}
	if r.DeletedCount == 0 {
		return ErrNotFound
	}
	return nil
}
