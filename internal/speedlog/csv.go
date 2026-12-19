package speedlog

import (
	"encoding/csv"
	"io"
	"strconv"
	"strings"
	"time"
)

// CSVHeader are the export's columns.
var CSVHeader = []string{"time_utc", "client_ip", "ue_known", "imsi", "msisdn", "device", "rat_start", "rat_end", "rat_changed", "dnn", "cell_id", "tac", "plmn",
	"radio", "down_mbps", "up_mbps", "ping_ms", "jitter_ms", "duration_ms", "upf_backend", "upf_workers", "upf_receive_batch",
	"upf_transmit_batch", "sgwu_backend", "sgwu_workers", "sgwu_receive_batch", "sgwu_transmit_batch", "upf_receive_buffer", "upf_transmit_buffer", "sgwu_receive_buffer", "sgwu_transmit_buffer", "core_version", "setup",
	"server_addr", "user_agent"}

// text guards a text cell against spreadsheet formula injection.
func text(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func num(p *float64) string {
	if p == nil {
		return ""
	}
	return strconv.FormatFloat(*p, 'f', -1, 64)
}

// WriteCSV writes the results as CSV (one row each, times in UTC).
func WriteCSV(w io.Writer, rs []Result) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(CSVHeader); err != nil {
		return err
	}
	i := strconv.Itoa
	for _, r := range rs {
		known := "no"
		if r.UE.Known {
			known = "yes"
		}
		changed := "no"
		if r.Mixed() {
			changed = "yes"
		}
		cell := ""
		if r.UE.CellID != 0 {
			cell = strconv.FormatUint(r.UE.CellID, 10)
		}
		tac := ""
		if r.UE.TAC != 0 {
			tac = strconv.FormatUint(uint64(r.UE.TAC), 10)
		}
		u, s := r.UserPlane.UPF, r.UserPlane.SGWU
		if err := cw.Write([]string{r.Time.UTC().Format(time.RFC3339Nano), r.ClientIP, known, r.UE.IMSI, strings.Join(r.UE.MSISDN, ";"),
			text(r.UE.DeviceName), r.RATStart, r.UE.RAT, changed, text(r.UE.DNN), cell, tac, r.UE.PLMN, text(r.UE.RadioName),
			num(r.DownMbps), num(r.UpMbps), num(r.PingMs), num(r.JitterMs), i(r.DurationMs),
			u.Backend, i(u.Workers), i(u.ReceiveBatch), i(u.TransmitBatch), s.Backend, i(s.Workers), i(s.ReceiveBatch), i(s.TransmitBatch),
			i(u.ReceiveBuffer), i(u.TransmitBuffer), i(s.ReceiveBuffer), i(s.TransmitBuffer),
			text(r.UserPlane.CoreVersion), text(r.UserPlane.Key), text(r.ServerAddr), text(r.UserAgent)}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
