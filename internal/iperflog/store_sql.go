package iperflog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/speedlog"
)

// SQLStore keeps results in the management database (table iperf_results,
// retention in app_settings "iperf.results").
type SQLStore struct{ DB *sql.DB }

const settingsName = "iperf.results"

// col is one column with how it is written and read.
type col struct {
	name string
	ptr  func(r *Result, x *scratch) any
	val  func(r Result) any
}

// scratch holds values that are stored in another shape than the Result has.
type scratch struct {
	intervals, ue, userPlane string
	msisdn                   string
	raw                      sql.NullString
	upBps, downBps           sql.NullFloat64
	upBytes, downBytes       sql.NullInt64
	retr, rttMean, rttMin    sql.NullInt64
	rttMax, cwnd             sql.NullInt64
	jitter, lostPct          sql.NullFloat64
	lost, pkts, ooo          sql.NullInt64
	cpuS, cpuC               sql.NullFloat64
	target                   uint64
	thinned                  bool
	timeS                    time.Time
}

func nullF(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}
func nullI(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}
func nullI64(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}
func nullU64(p *uint64) any {
	if p == nil {
		return nil
	}
	return *p
}

func jsonText(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "null"
	}
	return string(b)
}

// columns, in table order (without the id and raw_json, which List leaves out).
var columns = []col{
	{"tested_at", func(r *Result, x *scratch) any { return &x.timeS }, func(r Result) any { return r.Time.UTC() }},
	{"instance", func(r *Result, _ *scratch) any { return &r.Instance }, func(r Result) any { return r.Instance }},
	{"client_ip", func(r *Result, _ *scratch) any { return &r.ClientIP }, func(r Result) any { return r.ClientIP }},
	{"client_port", func(r *Result, _ *scratch) any { return &r.ClientPort }, func(r Result) any { return r.ClientPort }},
	{"server_addr", func(r *Result, _ *scratch) any { return &r.ServerAddr }, func(r Result) any { return r.ServerAddr }},
	{"server_port", func(r *Result, _ *scratch) any { return &r.ServerPort }, func(r Result) any { return r.ServerPort }},
	{"protocol", func(r *Result, _ *scratch) any { return &r.Protocol }, func(r Result) any { return r.Protocol }},
	{"direction", func(r *Result, _ *scratch) any { return &r.Direction }, func(r Result) any { return r.Direction }},
	{"streams", func(r *Result, _ *scratch) any { return &r.Streams }, func(r Result) any { return r.Streams }},
	{"duration_s", func(r *Result, _ *scratch) any { return &r.DurationS }, func(r Result) any { return r.DurationS }},
	{"elapsed_s", func(r *Result, _ *scratch) any { return &r.ElapsedS }, func(r Result) any { return r.ElapsedS }},
	{"block_size", func(r *Result, _ *scratch) any { return &r.BlockSize }, func(r Result) any { return r.BlockSize }},
	{"target_bps", func(r *Result, x *scratch) any { return &x.target }, func(r Result) any { return r.TargetBps }},
	{"initiated_by", func(r *Result, _ *scratch) any { return &r.InitiatedBy }, func(r Result) any { return r.initiator() }},
	{"started_by", func(r *Result, _ *scratch) any { return &r.StartedBy }, func(r Result) any { return r.StartedBy }},
	{"omit_s", func(r *Result, _ *scratch) any { return &r.OmitS }, func(r Result) any { return r.OmitS }},
	{"status", func(r *Result, _ *scratch) any { return &r.Status }, func(r Result) any { return r.Status }},
	{"reason", func(r *Result, _ *scratch) any { return &r.Reason }, func(r Result) any { return r.Reason }},
	{"up_bps", func(r *Result, x *scratch) any { return &x.upBps }, func(r Result) any { return nullF(r.UpBps) }},
	{"up_bytes", func(r *Result, x *scratch) any { return &x.upBytes }, func(r Result) any { return nullU64(r.UpBytes) }},
	{"down_bps", func(r *Result, x *scratch) any { return &x.downBps }, func(r Result) any { return nullF(r.DownBps) }},
	{"down_bytes", func(r *Result, x *scratch) any { return &x.downBytes }, func(r Result) any { return nullU64(r.DownBytes) }},
	{"retransmits", func(r *Result, x *scratch) any { return &x.retr }, func(r Result) any { return nullI(r.Retransmits) }},
	{"rtt_mean_us", func(r *Result, x *scratch) any { return &x.rttMean }, func(r Result) any { return nullI(r.RTTMeanUs) }},
	{"rtt_min_us", func(r *Result, x *scratch) any { return &x.rttMin }, func(r Result) any { return nullI(r.RTTMinUs) }},
	{"rtt_max_us", func(r *Result, x *scratch) any { return &x.rttMax }, func(r Result) any { return nullI(r.RTTMaxUs) }},
	{"cwnd_max_bytes", func(r *Result, x *scratch) any { return &x.cwnd }, func(r Result) any { return nullI(r.CwndMaxBytes) }},
	{"jitter_ms", func(r *Result, x *scratch) any { return &x.jitter }, func(r Result) any { return nullF(r.JitterMs) }},
	{"lost_packets", func(r *Result, x *scratch) any { return &x.lost }, func(r Result) any { return nullI64(r.LostPackets) }},
	{"packets", func(r *Result, x *scratch) any { return &x.pkts }, func(r Result) any { return nullI64(r.Packets) }},
	{"lost_percent", func(r *Result, x *scratch) any { return &x.lostPct }, func(r Result) any { return nullF(r.LostPercent) }},
	{"out_of_order", func(r *Result, x *scratch) any { return &x.ooo }, func(r Result) any { return nullI64(r.OutOfOrder) }},
	{"cpu_server_pct", func(r *Result, x *scratch) any { return &x.cpuS }, func(r Result) any { return nullF(r.CPUServerPct) }},
	{"cpu_client_pct", func(r *Result, x *scratch) any { return &x.cpuC }, func(r Result) any { return nullF(r.CPUClientPct) }},
	{"congestion", func(r *Result, _ *scratch) any { return &r.Congestion }, func(r Result) any { return r.Congestion }},
	{"iperf_version", func(r *Result, _ *scratch) any { return &r.IPerfVersion }, func(r Result) any { return r.IPerfVersion }},
	{"intervals", func(r *Result, x *scratch) any { return &x.intervals }, func(r Result) any { return jsonText(nonNilIv(r.Intervals)) }},
	{"intervals_thinned", func(r *Result, x *scratch) any { return &x.thinned }, func(r Result) any { return r.Truncated }},
	{"ue_known", func(r *Result, _ *scratch) any { return &r.UE.Known }, func(r Result) any { return r.UE.Known }},
	{"imsi", func(r *Result, _ *scratch) any { return &r.UE.IMSI }, func(r Result) any { return r.UE.IMSI }},
	{"msisdn", func(r *Result, x *scratch) any { return &x.msisdn }, func(r Result) any { return strings.Join(r.UE.MSISDN, ",") }},
	{"dnn", func(r *Result, _ *scratch) any { return &r.UE.DNN }, func(r Result) any { return r.UE.DNN }},
	{"rat", func(r *Result, _ *scratch) any { return &r.UE.RAT }, func(r Result) any { return r.UE.RAT }},
	{"rat_start", func(r *Result, _ *scratch) any { return &r.RATStart }, func(r Result) any { return r.RATStart }},
	{"rat_end", func(r *Result, _ *scratch) any { return &r.RATEnd }, func(r Result) any { return r.RATEnd }},
	{"ue", func(r *Result, x *scratch) any { return &x.ue }, func(r Result) any { return jsonText(r.UE) }},
	{"user_plane", func(r *Result, x *scratch) any { return &x.userPlane }, func(r Result) any { return jsonText(r.UserPlane) }},
	{"setup_key", func(r *Result, _ *scratch) any { return &r.UserPlane.Key }, func(r Result) any { return r.UserPlane.Key }},
}

func nonNilIv(v []Interval) []Interval {
	if v == nil {
		return []Interval{}
	}
	return v
}

func names(withRaw bool) string {
	var n []string
	n = append(n, "id")
	for _, c := range columns {
		n = append(n, c.name)
	}
	if withRaw {
		n = append(n, "raw_json")
	}
	return strings.Join(n, ", ")
}

func (s SQLStore) Insert(ctx context.Context, r Result) (uint64, error) {
	var n []string
	var ph []string
	var args []any
	for _, c := range columns {
		n, ph, args = append(n, c.name), append(ph, "?"), append(args, c.val(r))
	}
	n, ph, args = append(n, "raw_json"), append(ph, "?"), append(args, r.Raw)
	res, err := s.DB.ExecContext(ctx, `INSERT INTO iperf_results (`+strings.Join(n, ", ")+`) VALUES (`+strings.Join(ph, ", ")+`)`, args...)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	return uint64(id), err
}

// where builds the WHERE clause of a filter.
func where(f Filter) (string, []any) {
	var c []string
	var a []any
	if !f.From.IsZero() {
		c, a = append(c, "tested_at >= ?"), append(a, f.From.UTC())
	}
	if !f.To.IsZero() {
		c, a = append(c, "tested_at <= ?"), append(a, f.To.UTC())
	}
	if f.IMSI != "" {
		c, a = append(c, "imsi LIKE ?"), append(a, escapeLike(f.IMSI)+"%")
	}
	if f.MSISDN != "" {
		c, a = append(c, "msisdn LIKE ?"), append(a, "%"+escapeLike(f.MSISDN)+"%")
	}
	switch f.RAT {
	case "":
	case "unknown":
		c = append(c, "ue_known = 0")
	default:
		c, a = append(c, "(rat_start = ? OR rat_end = ?)"), append(a, f.RAT, f.RAT)
	}
	for _, e := range []struct{ col, v string }{{"dnn", f.DNN}, {"setup_key", f.Setup}, {"client_ip", f.ClientIP},
		{"protocol", f.Protocol}, {"direction", f.Direction}, {"status", f.Status}, {"initiated_by", f.Initiator}} {
		if e.v != "" {
			c, a = append(c, e.col+" = ?"), append(a, e.v)
		}
	}
	if len(c) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(c, " AND "), a
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

type scanner interface{ Scan(...any) error }

func scanResult(sc scanner, withRaw bool) (Result, error) {
	var r Result
	var x scratch
	dst := []any{&r.ID}
	for _, c := range columns {
		dst = append(dst, c.ptr(&r, &x))
	}
	if withRaw {
		dst = append(dst, &x.raw)
	}
	if err := sc.Scan(dst...); err != nil {
		return r, err
	}
	r.Time = x.timeS.UTC()
	r.TargetBps, r.Truncated = x.target, x.thinned
	if x.upBps.Valid {
		v := x.upBps.Float64
		r.UpBps = &v
	}
	if x.downBps.Valid {
		v := x.downBps.Float64
		r.DownBps = &v
	}
	u64 := func(n sql.NullInt64) *uint64 {
		if !n.Valid {
			return nil
		}
		v := uint64(n.Int64)
		return &v
	}
	i := func(n sql.NullInt64) *int {
		if !n.Valid {
			return nil
		}
		v := int(n.Int64)
		return &v
	}
	i64 := func(n sql.NullInt64) *int64 {
		if !n.Valid {
			return nil
		}
		v := n.Int64
		return &v
	}
	f := func(n sql.NullFloat64) *float64 {
		if !n.Valid {
			return nil
		}
		v := n.Float64
		return &v
	}
	r.UpBytes, r.DownBytes = u64(x.upBytes), u64(x.downBytes)
	r.Retransmits, r.RTTMeanUs, r.RTTMinUs, r.RTTMaxUs, r.CwndMaxBytes = i(x.retr), i(x.rttMean), i(x.rttMin), i(x.rttMax), i(x.cwnd)
	r.JitterMs, r.LostPercent, r.CPUServerPct, r.CPUClientPct = f(x.jitter), f(x.lostPct), f(x.cpuS), f(x.cpuC)
	r.LostPackets, r.Packets, r.OutOfOrder = i64(x.lost), i64(x.pkts), i64(x.ooo)
	r.Raw = x.raw.String
	r.Intervals = []Interval{}
	_ = json.Unmarshal([]byte(x.intervals), &r.Intervals)
	if r.Intervals == nil {
		r.Intervals = []Interval{}
	}
	var ue speedlog.UE
	if json.Unmarshal([]byte(x.ue), &ue) == nil {
		known := r.UE.Known
		r.UE = ue
		r.UE.Known = known
	}
	if r.UE.MSISDN == nil {
		r.UE.MSISDN = []string{}
	}
	var up speedlog.UserPlane
	if json.Unmarshal([]byte(x.userPlane), &up) == nil {
		key := r.UserPlane.Key
		r.UserPlane = up
		r.UserPlane.Key = key
	}
	return r, nil
}

func (s SQLStore) List(ctx context.Context, f Filter, offset, limit int) ([]Result, int, error) {
	w, args := where(f)
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM iperf_results`+w, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT ` + names(false) + ` FROM iperf_results` + w + ` ORDER BY tested_at DESC, id DESC`
	if limit > 0 {
		q += ` LIMIT ` + strconv.Itoa(limit) + ` OFFSET ` + strconv.Itoa(max(offset, 0))
	} else if offset > 0 {
		q += ` LIMIT 18446744073709551615 OFFSET ` + strconv.Itoa(offset)
	}
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Result{}
	for rows.Next() {
		r, err := scanResult(rows, false)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	return out, total, rows.Err()
}

func (s SQLStore) Get(ctx context.Context, id uint64) (*Result, error) {
	r, err := scanResult(s.DB.QueryRowContext(ctx, `SELECT `+names(true)+` FROM iperf_results WHERE id = ?`, id), true)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (s SQLStore) Delete(ctx context.Context, ids []uint64) (int, error) {
	n := 0
	for _, id := range ids {
		res, err := s.DB.ExecContext(ctx, `DELETE FROM iperf_results WHERE id = ?`, id)
		if err != nil {
			return n, err
		}
		c, _ := res.RowsAffected()
		n += int(c)
	}
	return n, nil
}

func (s SQLStore) Prune(ctx context.Context, cutoff time.Time, maxCount int) (int, error) {
	n := 0
	if !cutoff.IsZero() {
		res, err := s.DB.ExecContext(ctx, `DELETE FROM iperf_results WHERE tested_at < ?`, cutoff.UTC())
		if err != nil {
			return 0, err
		}
		c, _ := res.RowsAffected()
		n += int(c)
	}
	if maxCount > 0 {
		// The newest maxCount rows stay: find the oldest ID among them.
		var edge sql.NullInt64
		err := s.DB.QueryRowContext(ctx, `SELECT id FROM iperf_results ORDER BY tested_at DESC, id DESC LIMIT 1 OFFSET ?`, maxCount-1).Scan(&edge)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return n, err
		}
		if err == nil {
			var cut time.Time
			if err := s.DB.QueryRowContext(ctx, `SELECT tested_at FROM iperf_results WHERE id = ?`, edge.Int64).Scan(&cut); err != nil {
				return n, err
			}
			res, err := s.DB.ExecContext(ctx, `DELETE FROM iperf_results WHERE tested_at < ? OR (tested_at = ? AND id < ?)`, cut, cut, edge.Int64)
			if err != nil {
				return n, err
			}
			c, _ := res.RowsAffected()
			n += int(c)
		}
	}
	return n, nil
}

func (s SQLStore) Settings(ctx context.Context) (Settings, error) {
	var raw []byte
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE name = ?`, settingsName).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultSettings(), nil
	}
	if err != nil {
		return Settings{}, err
	}
	set := DefaultSettings()
	if err := json.Unmarshal(raw, &set); err != nil {
		return DefaultSettings(), nil
	}
	return set, nil
}

func (s SQLStore) SetSettings(ctx context.Context, set Settings) error {
	b, _ := json.Marshal(set)
	_, err := s.DB.ExecContext(ctx, `INSERT INTO app_settings (name, value) VALUES (?, ?) ON DUPLICATE KEY UPDATE value = VALUES(value)`, settingsName, string(b))
	return err
}
