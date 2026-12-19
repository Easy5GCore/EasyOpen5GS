package iperflog

import (
	"encoding/csv"
	"io"
	"strconv"
	"strings"
	"time"
)

// CSVHeader are the export's columns.
var CSVHeader = []string{"time_utc", "status", "reason", "client_ip", "client_port", "server_addr", "server_port", "instance", "protocol",
	"direction", "streams", "duration_s", "elapsed_s", "block_size", "target_bps", "up_mbps", "up_bytes", "down_mbps", "down_bytes",
	"retransmits", "rtt_mean_ms", "rtt_min_ms", "rtt_max_ms", "cwnd_max_bytes", "jitter_ms", "lost_packets", "packets", "lost_percent",
	"out_of_order", "cpu_server_pct", "cpu_client_pct", "congestion", "iperf_version", "ue_known", "imsi", "msisdn", "device", "rat_start", "rat_end", "rat_change",
	"dnn", "cell_id", "tac", "plmn", "radio", "core_version", "setup", "initiated_by", "started_by"}

// text guards a text cell against spreadsheet formula injection.
func text(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func f(p *float64, div float64) string {
	if p == nil {
		return ""
	}
	return strconv.FormatFloat(*p/div, 'f', -1, 64)
}

func i(p *int) string {
	if p == nil {
		return ""
	}
	return strconv.Itoa(*p)
}

func i64(p *int64) string {
	if p == nil {
		return ""
	}
	return strconv.FormatInt(*p, 10)
}

func u64(p *uint64) string {
	if p == nil {
		return ""
	}
	return strconv.FormatUint(*p, 10)
}

func us(p *int) string {
	if p == nil {
		return ""
	}
	return strconv.FormatFloat(float64(*p)/1000, 'f', -1, 64)
}

// WriteCSV writes the results as CSV (one row each, times in UTC).
func WriteCSV(w io.Writer, rs []Result) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(CSVHeader); err != nil {
		return err
	}
	n := strconv.Itoa
	for _, r := range rs {
		known := "no"
		if r.UE.Known {
			known = "yes"
		}
		cell, tac := "", ""
		if r.UE.CellID != 0 {
			cell = strconv.FormatUint(r.UE.CellID, 10)
		}
		if r.UE.TAC != 0 {
			tac = strconv.FormatUint(uint64(r.UE.TAC), 10)
		}
		if err := cw.Write([]string{r.Time.UTC().Format(time.RFC3339Nano), r.Status, text(r.Reason), r.ClientIP, n(r.ClientPort), r.ServerAddr,
			n(r.ServerPort), n(r.Instance), r.Protocol, r.Direction, n(r.Streams),
			strconv.FormatFloat(r.DurationS, 'f', -1, 64), strconv.FormatFloat(r.ElapsedS, 'f', -1, 64), n(r.BlockSize),
			strconv.FormatUint(r.TargetBps, 10), f(r.UpBps, 1e6), u64(r.UpBytes), f(r.DownBps, 1e6), u64(r.DownBytes),
			i(r.Retransmits), us(r.RTTMeanUs), us(r.RTTMinUs), us(r.RTTMaxUs), i(r.CwndMaxBytes), f(r.JitterMs, 1), i64(r.LostPackets),
			i64(r.Packets), f(r.LostPercent, 1), i64(r.OutOfOrder), f(r.CPUServerPct, 1), f(r.CPUClientPct, 1), text(r.Congestion),
			text(r.IPerfVersion), known, r.UE.IMSI, strings.Join(r.UE.MSISDN, ";"), text(r.UE.DeviceName), r.RATStart, r.RATEnd, RATLabel(r.RATStart, r.RATEnd), text(r.UE.DNN), cell, tac,
			r.UE.PLMN, text(r.UE.RadioName), text(r.UserPlane.CoreVersion), text(r.UserPlane.Key), r.initiator(), text(r.StartedBy)}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
