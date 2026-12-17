package nfstatus

import (
	"context"
	"math"
	"sort"
	"time"
)

// CoreOverview is the Overview page: the live status, the figures of the
// last 24 hours per access, the user plane, and trends. A figure of -1 is
// unknown: its NF isn't part of the core, wasn't running, or hasn't been
// sampled yet.
type CoreOverview struct {
	Status         *CoreStatus       `json:"status"`
	CheckedAt      string            `json:"checked_at" doc:"RFC 3339"`
	WindowSeconds  int               `json:"window_seconds" doc:"How far back the 24-hour figures reach"`
	CoveredSeconds int               `json:"covered_seconds" doc:"How much of the window has samples: EasyOpen5GS samples every minute from its start, so this is less than the window for a day after the first start"`
	StepSeconds    int               `json:"step_seconds"`
	EPC            OverviewEPC       `json:"epc"`
	SA             OverviewSA        `json:"sa"`
	UserPlane      OverviewUserPlane `json:"user_plane"`
	Trends         []OverviewTrend   `json:"trends"`
}

// OverviewEPC is 4G over the window.
type OverviewEPC struct {
	LogsAvailable   bool `json:"logs_available" doc:"The MME's journal could be read (the MME exports no attach counters, so attaches are counted from its log)"`
	AttachRequests  int  `json:"attach_requests" doc:"Attach requests the MME received"`
	AttachComplete  int  `json:"attach_complete" doc:"Attaches that completed"`
	AttachRejects   int  `json:"attach_rejects" doc:"Attach rejects the MME sent"`
	AuthFailures    int  `json:"auth_failures" doc:"Authentication failures: UEs that rejected the network's challenge (MAC or synch failure) and refusals from the HSS"`
	TAURequests     int  `json:"tau_requests" doc:"Tracking area update requests"`
	SessionRequests int  `json:"session_requests" doc:"GTPv2 Create Session Requests the SMF (as PGW-C) received: 4G PDN connections"`
}

// OverviewSA is 5G SA over the window.
type OverviewSA struct {
	RegRequests    int `json:"reg_requests" doc:"Initial registration requests the AMF received"`
	RegSuccess     int `json:"reg_success" doc:"Initial registrations that succeeded"`
	RegFailures    int `json:"reg_failures" doc:"Initial registrations that failed"`
	MobRequests    int `json:"mob_requests" doc:"Mobility registration updates"`
	AuthRequests   int `json:"auth_requests" doc:"Authentication requests the AMF sent"`
	AuthFailures   int `json:"auth_failures" doc:"Authentication failures UEs reported"`
	AuthRejects    int `json:"auth_rejects" doc:"Authentication rejects the AMF sent"`
	PagingRequests int `json:"paging_requests" doc:"5G paging procedures the AMF started"`
	PagingSuccess  int `json:"paging_success" doc:"Paging procedures that reached the UE"`
	PDURequests    int `json:"pdu_requests" doc:"PDU sessions the SMF was asked to create"`
	PDUSuccess     int `json:"pdu_success" doc:"PDU sessions created"`
	PDUFailures    int `json:"pdu_failures" doc:"PDU session creations that failed"`
}

// OverviewUserPlane is the UPF.
type OverviewUserPlane struct {
	ULBytesPerSec  float64 `json:"ul_bytes_per_sec" doc:"Uplink (from the RAN) over the last minute; -1 unknown"`
	DLBytesPerSec  float64 `json:"dl_bytes_per_sec" doc:"Downlink (towards the RAN) over the last minute; -1 unknown"`
	ULPktsPerSec   float64 `json:"ul_pkts_per_sec"`
	DLPktsPerSec   float64 `json:"dl_pkts_per_sec"`
	ULBytes        float64 `json:"ul_bytes" doc:"Uplink bytes over the window"`
	DLBytes        float64 `json:"dl_bytes" doc:"Downlink bytes over the window"`
	ULPackets      int     `json:"ul_packets"`
	DLPackets      int     `json:"dl_packets"`
	N4Failures     int     `json:"n4_failures" doc:"N4 (PFCP) session establishments that failed, as the SMF saw them"`
	GTPParseErrors int     `json:"gtp_parse_errors" doc:"GTP-C messages the SMF discarded because they didn't parse"`
}

// OverviewTrend is a series over the window, in buckets.
type OverviewTrend struct {
	Series string          `json:"series" doc:"ues_4g, ues_5g, sessions, ul_bps, dl_bps, attach (4G attach requests), reg (5G registration requests), errors"`
	Kind   string          `json:"kind" enum:"level,count,rate" doc:"level: average per bucket; count: sum per bucket; rate: per second"`
	Step   int             `json:"step" doc:"Bucket width, seconds"`
	Points []OverviewPoint `json:"points"`
}

// trendStep is the width of a trend bucket (96 over 24 hours).
const trendStep = 15 * time.Minute

// Overview reads the live status and the window's figures.
func (s *Service) Overview(ctx context.Context) *CoreOverview {
	st, metrics := s.status(ctx)
	now := time.Now()
	out := &CoreOverview{Status: st, CheckedAt: now.UTC().Format(time.RFC3339),
		WindowSeconds: int(HistoryWindow.Seconds()), StepSeconds: int(HistoryStep.Seconds()), Trends: []OverviewTrend{}}
	out.EPC = OverviewEPC{AttachRequests: -1, AttachComplete: -1, AttachRejects: -1, AuthFailures: -1, TAURequests: -1,
		SessionRequests: -1}
	out.SA = OverviewSA{-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1}
	out.UserPlane = OverviewUserPlane{-1, -1, -1, -1, -1, -1, -1, -1, -1, -1}
	s.hmu.Lock()
	h := s.hist
	s.hmu.Unlock()
	if h == nil {
		return out
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	cut := now.Add(-HistoryWindow).Unix()
	if h.since > 0 {
		from := max(h.since, cut)
		out.CoveredSeconds = int(now.Unix() - from)
	}
	n := func(series string) int {
		if v, ok := h.sum(series, cut); ok {
			return int(math.Round(v))
		}
		return -1
	}
	f := func(series string) float64 {
		if v, ok := h.sum(series, cut); ok {
			return v
		}
		return -1
	}
	if hasNF(st, "mme") {
		out.EPC = OverviewEPC{LogsAvailable: h.logsOK, AttachRequests: n("epc_attach_req"), AttachComplete: n("epc_attach_ok"),
			AttachRejects: n("epc_attach_rej"), AuthFailures: n("epc_auth_fail"), TAURequests: n("epc_tau_req"),
			SessionRequests: n("epc_sess_req")}
	}
	if hasNF(st, "amf") {
		out.SA = OverviewSA{RegRequests: n("sa_reg_req"), RegSuccess: n("sa_reg_ok"), RegFailures: n("sa_reg_fail"),
			MobRequests: n("sa_mob_req"), AuthRequests: n("sa_auth_req"), AuthFailures: n("sa_auth_fail"),
			AuthRejects: n("sa_auth_rej"), PagingRequests: n("sa_paging_req"), PagingSuccess: n("sa_paging_ok"),
			PDURequests: n("pdu_req"), PDUSuccess: n("pdu_ok"), PDUFailures: n("pdu_fail")}
	}
	up := &out.UserPlane
	up.ULBytes, up.DLBytes = f("up_ul_bytes"), f("up_dl_bytes")
	up.ULPackets, up.DLPackets = n("up_ul_pkts"), n("up_dl_pkts")
	up.N4Failures, up.GTPParseErrors = n("n4_fail"), n("gtp_parse_fail")

	// Rates: the metrics just read against the last sample (up to a
	// minute old); right after a sample, against the one before it.
	if m, ok := metrics["upf"]; ok {
		cur := map[string]float64{}
		for _, c := range counters {
			if c.nf != "upf" {
				continue
			}
			for _, name := range c.metrics {
				cur[c.series] += m[name]
			}
		}
		base, bt := h.raw, h.rawT
		if now.Sub(bt) < 10*time.Second && !h.prevT.IsZero() {
			base, bt = h.prevRaw, h.prevT
		}
		if dt := now.Sub(bt).Seconds(); !bt.IsZero() && dt >= 1 {
			rate := func(series string) float64 {
				prev, ok := base[series]
				if !ok {
					return -1
				}
				return math.Round(increase(prev, cur[series])/dt*10) / 10
			}
			up.ULBytesPerSec, up.DLBytesPerSec = rate("up_ul_bytes"), rate("up_dl_bytes")
			up.ULPktsPerSec, up.DLPktsPerSec = rate("up_ul_pkts"), rate("up_dl_pkts")
		}
	}

	step := int64(trendStep.Seconds())
	nowU := now.Unix()
	addTrend := func(name, kind string, pts []OverviewPoint) {
		if len(pts) > 0 {
			out.Trends = append(out.Trends, OverviewTrend{Series: name, Kind: kind, Step: int(step), Points: pts})
		}
	}
	addTrend("ues_4g", "level", h.trend("ues_4g", cut, nowU, step, true))
	addTrend("ues_5g", "level", h.trend("ues_5g", cut, nowU, step, true))
	addTrend("sessions", "level", h.trend("sessions", cut, nowU, step, true))
	perSec := func(pts []OverviewPoint) []OverviewPoint {
		for i := range pts {
			pts[i].V = math.Round(pts[i].V/float64(step)*10) / 10
		}
		return pts
	}
	addTrend("ul_bps", "rate", perSec(h.trend("up_ul_bytes", cut, nowU, step, false)))
	addTrend("dl_bps", "rate", perSec(h.trend("up_dl_bytes", cut, nowU, step, false)))
	addTrend("attach", "count", h.trend("epc_attach_req", cut, nowU, step, false))
	addTrend("reg", "count", h.trend("sa_reg_req", cut, nowU, step, false))
	errs := map[int64]float64{}
	for _, k := range []string{"epc_attach_rej", "epc_auth_fail", "sa_reg_fail", "sa_auth_fail", "sa_auth_rej", "pdu_fail", "n4_fail", "gtp_parse_fail"} {
		for _, p := range h.trend(k, cut, nowU, step, false) {
			errs[p.T] += p.V
		}
	}
	if len(errs) > 0 {
		pts := make([]OverviewPoint, 0, len(errs))
		for t, v := range errs {
			pts = append(pts, OverviewPoint{T: t, V: v})
		}
		sort.Slice(pts, func(i, j int) bool { return pts[i].T < pts[j].T })
		addTrend("errors", "count", pts)
	}
	return out
}
