package speedlog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

// SQLStore keeps results in the management database (table
// speedtest_results, retention in app_settings "speedtest.results").
type SQLStore struct{ DB *sql.DB }

const settingsName = "speedtest.results"

const cols = `id, tested_at, client_ip, server_addr, user_agent, down_mbps, up_mbps, ping_ms, jitter_ms, duration_ms,
 down_phase_ms, up_phase_ms, ping_phase_ms, %s ue_known, imsi, msisdn, device_name, dnn, rat, rat_start, session_id, cell_id, tac, plmn,
 radio_name, pei, upf_backend, upf_workers, upf_cpu_affinity, upf_recv_batch, upf_xmit_batch, sgwu_backend, sgwu_workers,
 sgwu_cpu_affinity, sgwu_recv_batch, sgwu_xmit_batch, upf_recv_buffer, upf_xmit_buffer, sgwu_recv_buffer, sgwu_xmit_buffer,
 core_version, setup_key`

func joinInts(v []int) string {
	s := make([]string, len(v))
	for i, n := range v {
		s[i] = strconv.Itoa(n)
	}
	return strings.Join(s, ",")
}

func splitInts(s string) []int {
	out := []int{}
	for _, p := range strings.Split(s, ",") {
		if n, err := strconv.Atoi(p); err == nil {
			out = append(out, n)
		}
	}
	return out
}

func nullInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullFloat(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func (s SQLStore) Insert(ctx context.Context, r Result) (uint64, error) {
	res, err := s.DB.ExecContext(ctx, `INSERT INTO speedtest_results (tested_at, client_ip, server_addr, user_agent, down_mbps, up_mbps,
 ping_ms, jitter_ms, duration_ms, down_phase_ms, up_phase_ms, ping_phase_ms, raw_log, ue_known, imsi, msisdn, device_name, dnn, rat, rat_start,
 session_id, cell_id, tac, plmn, radio_name, pei, upf_backend, upf_workers, upf_cpu_affinity, upf_recv_batch, upf_xmit_batch,
 sgwu_backend, sgwu_workers, sgwu_cpu_affinity, sgwu_recv_batch, sgwu_xmit_batch, upf_recv_buffer, upf_xmit_buffer,
 sgwu_recv_buffer, sgwu_xmit_buffer, core_version, setup_key)
 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.Time.UTC(), r.ClientIP, r.ServerAddr, r.UserAgent, nullFloat(r.DownMbps), nullFloat(r.UpMbps), nullFloat(r.PingMs),
		nullFloat(r.JitterMs), r.DurationMs, nullInt(r.DownPhase), nullInt(r.UpPhase), nullInt(r.PingPhase), r.RawLog,
		r.UE.Known, r.UE.IMSI, strings.Join(r.UE.MSISDN, ","), r.UE.DeviceName, r.UE.DNN, r.UE.RAT, r.RATStart, r.UE.SessionID, r.UE.CellID,
		r.UE.TAC, r.UE.PLMN, r.UE.RadioName, r.UE.PEI,
		r.UserPlane.UPF.Backend, r.UserPlane.UPF.Workers, joinInts(r.UserPlane.UPF.CPUAffinity), r.UserPlane.UPF.ReceiveBatch,
		r.UserPlane.UPF.TransmitBatch, r.UserPlane.SGWU.Backend, r.UserPlane.SGWU.Workers, joinInts(r.UserPlane.SGWU.CPUAffinity),
		r.UserPlane.SGWU.ReceiveBatch, r.UserPlane.SGWU.TransmitBatch, r.UserPlane.UPF.ReceiveBuffer, r.UserPlane.UPF.TransmitBuffer,
		r.UserPlane.SGWU.ReceiveBuffer, r.UserPlane.SGWU.TransmitBuffer, r.UserPlane.CoreVersion, r.UserPlane.Key)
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
	case "mixed":
		c = append(c, "(rat_start <> '' AND rat <> '' AND rat_start <> rat)")
	default:
		c, a = append(c, "(rat = ? OR rat_start = ?)"), append(a, f.RAT, f.RAT)
	}
	if f.DNN != "" {
		c, a = append(c, "dnn = ?"), append(a, f.DNN)
	}
	if f.Setup != "" {
		c, a = append(c, "setup_key = ?"), append(a, f.Setup)
	}
	if f.ClientIP != "" {
		c, a = append(c, "client_ip = ?"), append(a, f.ClientIP)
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

func scanResult(sc scanner, withLog bool) (Result, error) {
	var r Result
	var down, up, ping, jit sql.NullFloat64
	var dp, up2, pp sql.NullInt64
	var raw sql.NullString
	var msisdn, upfAff, sgwAff string
	var dur int64
	dst := []any{&r.ID, &r.Time, &r.ClientIP, &r.ServerAddr, &r.UserAgent, &down, &up, &ping, &jit, &dur, &dp, &up2, &pp}
	if withLog {
		dst = append(dst, &raw)
	}
	dst = append(dst, &r.UE.Known, &r.UE.IMSI, &msisdn, &r.UE.DeviceName, &r.UE.DNN, &r.UE.RAT, &r.RATStart, &r.UE.SessionID, &r.UE.CellID,
		&r.UE.TAC, &r.UE.PLMN, &r.UE.RadioName, &r.UE.PEI, &r.UserPlane.UPF.Backend, &r.UserPlane.UPF.Workers, &upfAff,
		&r.UserPlane.UPF.ReceiveBatch, &r.UserPlane.UPF.TransmitBatch, &r.UserPlane.SGWU.Backend, &r.UserPlane.SGWU.Workers,
		&sgwAff, &r.UserPlane.SGWU.ReceiveBatch, &r.UserPlane.SGWU.TransmitBatch, &r.UserPlane.UPF.ReceiveBuffer,
		&r.UserPlane.UPF.TransmitBuffer, &r.UserPlane.SGWU.ReceiveBuffer, &r.UserPlane.SGWU.TransmitBuffer, &r.UserPlane.CoreVersion, &r.UserPlane.Key)
	if err := sc.Scan(dst...); err != nil {
		return r, err
	}
	r.Time = r.Time.UTC()
	r.DurationMs = int(dur)
	fp := func(n sql.NullFloat64) *float64 {
		if !n.Valid {
			return nil
		}
		v := n.Float64
		return &v
	}
	ip := func(n sql.NullInt64) *int {
		if !n.Valid {
			return nil
		}
		v := int(n.Int64)
		return &v
	}
	r.DownMbps, r.UpMbps, r.PingMs, r.JitterMs = fp(down), fp(up), fp(ping), fp(jit)
	r.DownPhase, r.UpPhase, r.PingPhase = ip(dp), ip(up2), ip(pp)
	r.RawLog = raw.String
	r.UE.MSISDN = []string{}
	if msisdn != "" {
		r.UE.MSISDN = strings.Split(msisdn, ",")
	}
	r.UserPlane.UPF.CPUAffinity, r.UserPlane.SGWU.CPUAffinity = splitInts(upfAff), splitInts(sgwAff)
	return r, nil
}

func (s SQLStore) List(ctx context.Context, f Filter, offset, limit int) ([]Result, int, error) {
	w, args := where(f)
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM speedtest_results`+w, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT ` + strings.Replace(cols, "%s", "", 1) + ` FROM speedtest_results` + w + ` ORDER BY tested_at DESC, id DESC`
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
	r, err := scanResult(s.DB.QueryRowContext(ctx,
		`SELECT `+strings.Replace(cols, "%s", "raw_log,", 1)+` FROM speedtest_results WHERE id = ?`, id), true)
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
		res, err := s.DB.ExecContext(ctx, `DELETE FROM speedtest_results WHERE id = ?`, id)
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
		res, err := s.DB.ExecContext(ctx, `DELETE FROM speedtest_results WHERE tested_at < ?`, cutoff.UTC())
		if err != nil {
			return 0, err
		}
		c, _ := res.RowsAffected()
		n += int(c)
	}
	if maxCount > 0 {
		// The newest maxCount rows stay: find the oldest ID among them.
		var edge sql.NullInt64
		err := s.DB.QueryRowContext(ctx, `SELECT id FROM speedtest_results ORDER BY tested_at DESC, id DESC LIMIT 1 OFFSET ?`, maxCount-1).Scan(&edge)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return n, err
		}
		if err == nil {
			var cut time.Time
			if err := s.DB.QueryRowContext(ctx, `SELECT tested_at FROM speedtest_results WHERE id = ?`, edge.Int64).Scan(&cut); err != nil {
				return n, err
			}
			res, err := s.DB.ExecContext(ctx, `DELETE FROM speedtest_results WHERE tested_at < ? OR (tested_at = ? AND id < ?)`, cut, cut, edge.Int64)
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
