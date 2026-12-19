// Package iperflog keeps the tests run against the core's built-in iperf3
// server. The server (internal/iperfsrv, a supervisor of iperf3 processes on
// the UE pools' gateways, running as an unprivileged user without database
// access) reads each iperf3 server's --json-stream output and posts the live
// state and every finished test to the API over a local socket; this package
// parses the stream, validates what arrives, resolves the client address to
// the UE that held it, snapshots the user-plane setup in force, and stores
// the result with a retention limit. It reuses the UE, user-plane and
// resolver types of the speed-test log (internal/speedlog).
package iperflog

import (
	"errors"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/speedlog"
)

// Errors of the ingest path (each maps to an HTTP status in IngestHandler).
var (
	ErrInvalid    = errors.New("iperflog: invalid message")
	ErrNotAllowed = errors.New("iperflog: the client is outside the UE pools")
	ErrNotFound   = errors.New("iperflog: no such result")
)

// Limits of one stored test.
const (
	// MaxIntervals is how many per-interval points a result keeps; a longer
	// test is thinned evenly.
	MaxIntervals = 3600
	// MaxRaw is the size of the raw iperf3 JSON kept per result.
	MaxRaw = 256 << 10
)

// Who started a test.
const (
	// InitiatedPhone: a phone ran its iperf3 client against the core's server (the default).
	InitiatedPhone = "phone"
	// InitiatedCore: the core ran an iperf3 client against an iperf3 server on the phone (the Run test card).
	InitiatedCore = "core"
)

// Test statuses.
const (
	StatusOK      = "ok"
	StatusAborted = "aborted"
	StatusFailed  = "failed"
)

// Directions, from the phone's view.
const (
	DirUpload   = "upload"
	DirDownload = "download"
	DirBidir    = "bidir"
)

// Interval is one reporting interval of a test (iperf3 reports once a
// second unless the client asks otherwise), as the server saw it. Up is the
// phone sending (the server receives), Down the phone receiving.
type Interval struct {
	End         float64  `json:"end" doc:"Seconds since the test started, at the end of the interval"`
	Seconds     float64  `json:"seconds" doc:"Length of the interval"`
	UpBps       *float64 `json:"up_bps,omitempty" required:"false" nullable:"true" doc:"Bits per second the phone sent, as the server received them; absent in a download test"`
	DownBps     *float64 `json:"down_bps,omitempty" required:"false" nullable:"true" doc:"Bits per second the server sent to the phone; absent in an upload test"`
	RTTUs       *int     `json:"rtt_us,omitempty" required:"false" nullable:"true" doc:"TCP round-trip time in microseconds, averaged over the streams the server sends on (TCP download and bidirectional only; iperf3 reports it on the sending side)"`
	CwndBytes   *int     `json:"cwnd_bytes,omitempty" required:"false" nullable:"true" doc:"TCP congestion window in bytes, averaged over the streams the server sends on (same condition as rtt_us)"`
	Retransmits *int     `json:"retransmits,omitempty" required:"false" nullable:"true" doc:"TCP segments the server retransmitted in the interval (it sends in download and bidirectional tests)"`
	JitterMs    *float64 `json:"jitter_ms,omitempty" required:"false" nullable:"true" doc:"UDP jitter the server measured on the phone's stream (upload and bidirectional tests)"`
	LostPackets *int64   `json:"lost_packets,omitempty" required:"false" nullable:"true" doc:"UDP packets lost in the interval on the phone's stream"`
	LostPercent *float64 `json:"lost_percent,omitempty" required:"false" nullable:"true" doc:"UDP loss in the interval, percent"`
	Omitted     bool     `json:"omitted,omitempty" required:"false" doc:"The interval belongs to the omitted start-up seconds (client -O) and is not in the totals"`
}

// Test is what iperf3 told the server about one test, parsed. Everything is
// from the server's side; up is the phone sending, down the phone receiving.
type Test struct {
	Time         time.Time  `json:"time" doc:"When the test started (UTC)"`
	Instance     int        `json:"instance" doc:"The server instance (1 is the base port) that served the test"`
	ClientIP     string     `json:"client_ip" doc:"The phone's address"`
	ClientPort   int        `json:"client_port" doc:"The phone's control-connection port"`
	ServerAddr   string     `json:"server_addr" doc:"The gateway address the phone connected to"`
	ServerPort   int        `json:"server_port" doc:"The instance's port"`
	Protocol     string     `json:"protocol" enum:"tcp,udp" doc:"TCP or UDP"`
	Direction    string     `json:"direction" enum:"upload,download,bidir" doc:"From the phone's view: upload (the phone sends, the default), download (iperf3 -R: the server sends) or bidir (--bidir: both)"`
	Streams      int        `json:"streams" doc:"Parallel streams (-P)"`
	DurationS    float64    `json:"duration_s" doc:"The time the phone asked for (-t); 0 when it asked for a byte or block count"`
	ElapsedS     float64    `json:"elapsed_s" doc:"How long the test really ran"`
	BlockSize    int        `json:"block_size" doc:"Bytes per read or write (-l)"`
	TargetBps    uint64     `json:"target_bps" doc:"The bit rate the phone asked for (-b); 0: unlimited (TCP) or iperf3's 1 Mbit/s default is shown as given"`
	OmitS        int        `json:"omit_s" doc:"Seconds omitted from the totals at the start (-O)"`
	Status       string     `json:"status" enum:"ok,aborted,failed" doc:"ok: finished; aborted: the phone or the path ended it early; failed: iperf3 reported an error"`
	Reason       string     `json:"reason" doc:"iperf3's error text or why the test ended early; empty when ok"`
	UpBps        *float64   `json:"up_bps" nullable:"true" doc:"Average bits per second the phone sent, as the server received them (null in a download test)"`
	UpBytes      *uint64    `json:"up_bytes" nullable:"true" doc:"Bytes the server received from the phone"`
	DownBps      *float64   `json:"down_bps" nullable:"true" doc:"Average bits per second the server sent to the phone (null in an upload test)"`
	DownBytes    *uint64    `json:"down_bytes" nullable:"true" doc:"Bytes the server sent to the phone"`
	Retransmits  *int       `json:"retransmits" nullable:"true" doc:"TCP retransmitted segments of the server's sending side (download and bidirectional tests); the phone's own sending side is not visible to the server"`
	RTTMeanUs    *int       `json:"rtt_mean_us" nullable:"true" doc:"Mean TCP round-trip time in microseconds, over the streams the server sends on"`
	RTTMinUs     *int       `json:"rtt_min_us" nullable:"true" doc:"Smallest TCP round-trip time seen"`
	RTTMaxUs     *int       `json:"rtt_max_us" nullable:"true" doc:"Largest TCP round-trip time seen"`
	CwndMaxBytes *int       `json:"cwnd_max_bytes" nullable:"true" doc:"Largest TCP congestion window seen, in bytes"`
	JitterMs     *float64   `json:"jitter_ms" nullable:"true" doc:"UDP jitter measured by the server on the phone's stream (upload and bidirectional tests; the receiver measures it, so a UDP download shows it on the phone only)"`
	LostPackets  *int64     `json:"lost_packets" nullable:"true" doc:"UDP packets the server did not receive from the phone"`
	Packets      *int64     `json:"packets" nullable:"true" doc:"UDP packets the phone sent, as the server counted them"`
	LostPercent  *float64   `json:"lost_percent" nullable:"true" doc:"UDP loss, percent"`
	OutOfOrder   *int64     `json:"out_of_order" nullable:"true" doc:"UDP packets that arrived out of order"`
	CPUServerPct *float64   `json:"cpu_server_pct" nullable:"true" doc:"CPU the iperf3 server process used during the test, percent of one core (host_total in iperf3's report)"`
	CPUClientPct *float64   `json:"cpu_client_pct" nullable:"true" doc:"CPU the phone's iperf3 used, percent, when iperf3 reports it to the server (null when it does not)"`
	Congestion   string     `json:"congestion" doc:"TCP congestion-control algorithm iperf3 reported, such as cubic"`
	IPerfVersion string     `json:"iperf_version" doc:"The server's iperf3 version"`
	InitiatedBy  string     `json:"initiated_by" enum:"phone,core" doc:"phone: the phone's iperf3 client ran against the core's server. core: the core's iperf3 client (Run test) ran against an iperf3 server on the phone; then client_ip and client_port are the phone's address and the port its server listened on, server_addr is the core's gateway address the client bound, and target_bps is the rate the core asked for (-b)"`
	StartedBy    string     `json:"started_by" doc:"The EasyOpen5GS user who started a core-initiated test; empty for a phone-initiated one"`
	Intervals    []Interval `json:"intervals" doc:"Per-interval throughput and TCP/UDP details, for charts; thinned to at most 3600 points"`
	Truncated    bool       `json:"intervals_thinned,omitempty" required:"false" doc:"The test had more intervals than are kept, so they were thinned evenly"`
}

// Report is what the iperf3 supervisor posts for one finished test: the parsed
// test and the raw JSON events.
type Report struct {
	Test
	Raw string `json:"raw" doc:"The iperf3 server's JSON events of the test, one per line, capped"`
}

// Result is one stored test.
type Result struct {
	ID uint64 `json:"id"`
	Test
	Raw       string             `json:"raw_json,omitempty" required:"false" doc:"The iperf3 server's JSON events of the test, one per line, capped at 256 KiB (only in the single-result view)"`
	RATStart  string             `json:"rat_start" enum:"4g,5g,wifi," doc:"The access (RAT) of the UE's session when the test started, from the same client-address lookup; empty when the UE was not found"`
	RATEnd    string             `json:"rat_end" enum:"4g,5g,wifi," doc:"The access of the session when the test finished. Different from rat_start when the phone moved between 4G and 5G during the test"`
	UE        speedlog.UE        `json:"ue"`
	UserPlane speedlog.UserPlane `json:"user_plane"`
}

// Filter selects results. The zero value selects all.
type Filter struct {
	From, To  time.Time // zero: open
	IMSI      string    // prefix
	MSISDN    string    // substring of one of the UE's numbers
	RAT       string    // 4g, 5g, wifi, or "unknown" (no UE found)
	DNN       string
	Setup     string // exact setup key
	ClientIP  string
	Protocol  string // tcp or udp
	Direction string // upload, download or bidir
	Status    string // ok, aborted or failed
	Initiator string // phone or core
}

// Match reports whether r passes the filter.
func (f Filter) Match(r Result) bool {
	if !f.From.IsZero() && r.Time.Before(f.From) {
		return false
	}
	if !f.To.IsZero() && r.Time.After(f.To) {
		return false
	}
	if f.IMSI != "" && !strings.HasPrefix(r.UE.IMSI, f.IMSI) {
		return false
	}
	if f.MSISDN != "" {
		ok := false
		for _, m := range r.UE.MSISDN {
			if strings.Contains(m, f.MSISDN) {
				ok = true
			}
		}
		if !ok {
			return false
		}
	}
	switch f.RAT {
	case "":
	case "unknown":
		if r.UE.Known {
			return false
		}
	default:
		if r.RATStart != f.RAT && r.RATEnd != f.RAT {
			return false
		}
	}
	if f.DNN != "" && r.UE.DNN != f.DNN {
		return false
	}
	if f.Setup != "" && r.UserPlane.Key != f.Setup {
		return false
	}
	if f.ClientIP != "" && r.ClientIP != f.ClientIP {
		return false
	}
	if f.Protocol != "" && r.Protocol != f.Protocol {
		return false
	}
	if f.Direction != "" && r.Direction != f.Direction {
		return false
	}
	if f.Status != "" && r.Status != f.Status {
		return false
	}
	if f.Initiator != "" && r.initiator() != f.Initiator {
		return false
	}
	return true
}

// initiator is who started the result's test; results stored before the
// field existed are phone-initiated.
func (r Result) initiator() string {
	if r.InitiatedBy == "" {
		return InitiatedPhone
	}
	return r.InitiatedBy
}

// Settings are the retention limits.
type Settings struct {
	MaxResults int `json:"max_results" minimum:"0" maximum:"1000000" example:"10000" doc:"Keep at most this many results, oldest deleted first; 0: no limit by count"`
	MaxAgeDays int `json:"max_age_days" minimum:"0" maximum:"3650" example:"90" doc:"Delete results older than this many days; 0: no limit by age"`
}

// DefaultSettings keeps 10000 results for 90 days.
func DefaultSettings() Settings { return Settings{MaxResults: 10000, MaxAgeDays: 90} }

// Running is a test in progress, as the live view shows it.
type Running struct {
	Instance    int         `json:"instance"`
	ServerAddr  string      `json:"server_addr"`
	ServerPort  int         `json:"server_port"`
	ClientIP    string      `json:"client_ip"`
	ClientPort  int         `json:"client_port"`
	Protocol    string      `json:"protocol" enum:"tcp,udp"`
	Direction   string      `json:"direction" enum:"upload,download,bidir"`
	Streams     int         `json:"streams"`
	DurationS   float64     `json:"duration_s" doc:"The time the phone asked for; 0 when it asked for bytes or blocks"`
	RunID       string      `json:"run_id,omitempty" required:"false" doc:"Set for a test the core started (Run test): the run's ID, which Stop takes"`
	InitiatedBy string      `json:"initiated_by" enum:"phone,core" doc:"Who started the test"`
	TargetBps   uint64      `json:"target_bps" doc:"The rate asked for (-b); 0: none"`
	StartedAt   time.Time   `json:"started_at"`
	ElapsedS    float64     `json:"elapsed_s" doc:"Seconds into the test at the latest interval"`
	Last        *Interval   `json:"last,omitempty" required:"false" doc:"The latest interval; absent before the first"`
	History     []Interval  `json:"history" doc:"The intervals so far (the newest 300), for the live chart"`
	RATStart    string      `json:"rat_start" doc:"The access when the test started, once the UE was found"`
	UE          speedlog.UE `json:"ue" doc:"The UE that holds the phone's address now"`
	Updated     time.Time   `json:"updated" doc:"When the server last reported on the test"`
}

// InstanceState is one server instance's state, as the supervisor reports it.
type InstanceState struct {
	ServerAddr string    `json:"server_addr"`
	ServerPort int       `json:"server_port"`
	State      string    `json:"state" enum:"listening,busy,waiting,stopped" doc:"listening: ready for a test; busy: serving one; waiting: its address does not exist yet or it is restarting; stopped: the supervisor is shutting down"`
	Message    string    `json:"message,omitempty" required:"false" doc:"Why it is waiting, when known"`
	Since      time.Time `json:"since"`
}

// Message is what the supervisor posts to the API's socket.
type Message struct {
	Kind     string         `json:"kind" enum:"live,end,instance"`
	Running  *Running       `json:"running,omitempty"`
	Report   *Report        `json:"report,omitempty"`
	Instance *InstanceState `json:"instance,omitempty"`
}
