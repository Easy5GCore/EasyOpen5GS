package subscribers

import (
	"context"
	"encoding/csv"
	"errors"
	"io"
	"strconv"
	"strings"
)

// ImportColumns are the CSV columns, in the documented order.
var ImportColumns = []string{"imsi", "k", "opc", "amf", "msisdn", "dnns", "sst", "sd"}

// MaxImportLines bounds one import.
const MaxImportLines = 100000

// SubscriberImportError is one refused CSV line.
type SubscriberImportError struct {
	Line    int    `json:"line"`
	Message string `json:"message"`
}

// SubscriberImportResult is what an import did.
type SubscriberImportResult struct {
	Created int                     `json:"created"`
	Updated int                     `json:"updated"`
	Errors  []SubscriberImportError `json:"errors"`
}

// Import upserts subscribers from CSV with the header
// imsi,k,opc,amf,msisdn,dnns,sst,sd (any order; only imsi is required).
// dnns and msisdn are ;-separated (dnns default internet), sst defaults
// to 1, amf to 8000. A new subscriber
// needs k and opc. For an existing one, empty k/opc/msisdn keep the stored
// values, and the line's slice (SST/SD) is replaced or added, keeping the
// settings of DNNs it already had; other slices are kept. Each line
// succeeds or fails on its own.
func (s *Store) Import(ctx context.Context, data string) (*SubscriberImportResult, error) {
	res := &SubscriberImportResult{Errors: []SubscriberImportError{}}
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(data, "\ufeff")))
	r.FieldsPerRecord = -1
	r.TrimLeadingSpace = true
	r.Comment = '#'
	header, err := r.Read()
	if errors.Is(err, io.EOF) {
		res.Errors = append(res.Errors, SubscriberImportError{1, "empty file: the first line must be the header " + strings.Join(ImportColumns, ",")})
		return res, nil
	}
	if err != nil {
		res.Errors = append(res.Errors, SubscriberImportError{1, csvMessage(err)})
		return res, nil
	}
	col := map[string]int{}
	for i, h := range header {
		h = strings.ToLower(strings.TrimSpace(h))
		known := false
		for _, c := range ImportColumns {
			known = known || c == h
		}
		if !known {
			res.Errors = append(res.Errors, SubscriberImportError{1, "unknown column " + strconv.Quote(h) + "; the columns are " + strings.Join(ImportColumns, ",")})
			return res, nil
		}
		col[h] = i
	}
	if _, ok := col["imsi"]; !ok {
		res.Errors = append(res.Errors, SubscriberImportError{1, "the header has no imsi column"})
		return res, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.collection(ctx); err != nil {
		return nil, err
	}
	for n := 0; ; n++ {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			line := 0
			var pe *csv.ParseError
			if errors.As(err, &pe) {
				line = pe.StartLine
			}
			res.Errors = append(res.Errors, SubscriberImportError{line, csvMessage(err)})
			if line == 0 {
				break
			}
			continue
		}
		line, _ := r.FieldPos(0)
		if n >= MaxImportLines {
			res.Errors = append(res.Errors, SubscriberImportError{line, "too many lines: at most " + strconv.Itoa(MaxImportLines) + " per import"})
			break
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		field := func(name string) string {
			if i, ok := col[name]; ok && i < len(rec) {
				return strings.TrimSpace(rec[i])
			}
			return ""
		}
		created, err := s.importLine(ctx, field)
		switch {
		case err != nil:
			res.Errors = append(res.Errors, SubscriberImportError{line, lineMessage(err)})
		case created:
			res.Created++
		default:
			res.Updated++
		}
	}
	return res, nil
}

func csvMessage(err error) string {
	var pe *csv.ParseError
	if errors.As(err, &pe) {
		return "not valid CSV: " + pe.Err.Error()
	}
	return "not valid CSV"
}

func lineMessage(err error) string {
	var v ValidationError
	switch {
	case errors.As(err, &v):
		return v.Error()
	case errors.Is(err, ErrUnavailable):
		return ErrUnavailable.Error()
	}
	return redactText(err.Error())
}

// importLine creates or updates one subscriber; it reports whether it
// created one.
func (s *Store) importLine(ctx context.Context, field func(string) string) (bool, error) {
	imsi := field("imsi")
	sst := 1
	if v := field("sst"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return false, ValidationError{{"sst", "must be a number 1 to 255"}}
		}
		sst = n
	}
	sd := strings.ToLower(field("sd"))
	var dnns []string
	for _, d := range strings.Split(field("dnns"), ";") {
		if d = strings.TrimSpace(d); d != "" {
			dnns = append(dnns, d)
		}
	}
	if len(dnns) == 0 {
		dnns = []string{DefaultDNN}
	}
	var msisdn []string
	for _, m := range strings.Split(field("msisdn"), ";") {
		if m = strings.TrimSpace(m); m != "" {
			msisdn = append(msisdn, m)
		}
	}
	if !ValidIMSI(imsi) {
		return false, ValidationError{{"imsi", "must be 6 to 15 digits"}}
	}
	c, err := s.collection(ctx)
	if err != nil {
		return false, err
	}
	base, err := c.Get(ctx, imsi)
	if errors.Is(err, ErrNotFound) {
		sl := SubscriberSliceInput{SST: sst, SD: sd, Default: true}
		for _, d := range dnns {
			sl.Sessions = append(sl.Sessions, SubscriberSessionInput{DNN: d})
		}
		_, err := s.create(ctx, SubscriberInput{IMSI: imsi, MSISDN: msisdn, K: field("k"), OPc: field("opc"), AMF: field("amf"),
			Slices: []SubscriberSliceInput{sl}})
		return err == nil, err
	}
	if err != nil {
		return false, redact(err)
	}
	prev := fromDoc(base)
	in := prev.input()
	in.K, in.OPc = field("k"), field("opc")
	if a := field("amf"); a != "" {
		in.AMF = a
	}
	if msisdn != nil {
		in.MSISDN = msisdn
	}
	key := sliceKey(sst, strings.TrimSpace(sd))
	idx := -1
	for i, sl := range in.Slices {
		if sliceKey(sl.SST, sl.SD) == key {
			idx = i
		}
	}
	sl := SubscriberSliceInput{SST: sst, SD: sd, Default: idx < 0 && len(in.Slices) == 0}
	var old map[string]SubscriberSessionInput
	if idx >= 0 {
		sl.Default = in.Slices[idx].Default
		old = map[string]SubscriberSessionInput{}
		for _, ss := range in.Slices[idx].Sessions {
			old[ss.DNN] = ss
		}
	}
	for _, d := range dnns {
		if ss, ok := old[d]; ok {
			sl.Sessions = append(sl.Sessions, ss)
		} else {
			sl.Sessions = append(sl.Sessions, SubscriberSessionInput{DNN: d})
		}
	}
	if idx >= 0 {
		in.Slices[idx] = sl
	} else {
		in.Slices = append(in.Slices, sl)
	}
	_, err = s.update(ctx, imsi, in)
	return false, err
}
