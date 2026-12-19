// Package speedlog keeps the results of the built-in speed test. The speed
// test service (internal/speedtest, a separate unprivileged process on the UE
// pools' gateways) forwards each finished test to the API over a local socket;
// this package validates and rate-limits it, resolves the client address to
// the UE session that held it, snapshots the user-plane setup in force, and
// stores the result with a retention limit.
package speedlog

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Errors of the ingest path (each maps to an HTTP status in IngestHandler).
var (
	ErrInvalid     = errors.New("speedlog: invalid result")
	ErrNotAllowed  = errors.New("speedlog: the client is outside the UE pools")
	ErrRateLimited = errors.New("speedlog: too many results")
	ErrAborted     = errors.New("speedlog: the test was aborted; nothing stored")
	ErrNotFound    = errors.New("speedlog: no such result")
)

// UE is the UE that held the client address when the test finished.
type UE struct {
	Known      bool     `json:"known" doc:"false: no session held the client address (the other fields are empty)"`
	IMSI       string   `json:"imsi"`
	MSISDN     []string `json:"msisdn"`
	DeviceName string   `json:"device_name" doc:"The phone's name as EasyIMS reported it over the link; empty when unknown"`
	DNN        string   `json:"dnn" doc:"Data network (APN) of the session"`
	RAT        string   `json:"rat" enum:"4g,5g,wifi," doc:"Access of the session; empty when unknown"`
	SessionID  int      `json:"session_id"`
	CellID     uint64   `json:"cell_id" doc:"Cell the UE was last located in; 0 when unknown"`
	TAC        uint32   `json:"tac" doc:"Tracking area code of that location"`
	PLMN       string   `json:"plmn"`
	RadioName  string   `json:"radio_name" doc:"The serving eNodeB or gNodeB's name"`
	PEI        string   `json:"pei" doc:"The phone's IMEI/IMEISV when the AMF learned it"`
	// What the core also knows about the serving radio and the session; the
	// speed-test page shows these (Whois), results keep them.
	RadioID   uint32 `json:"radio_id,omitempty" required:"false" doc:"eNB/gNB ID of the serving radio; 0 when unknown"`
	RadioAddr string `json:"radio_address,omitempty" required:"false" doc:"The serving radio's SCTP address"`
	RadioGTP  string `json:"radio_gtp,omitempty" required:"false" doc:"The serving radio's N3 GTP-U address (5G)"`
	Connected bool   `json:"connected,omitempty" required:"false" doc:"The UE has a signalling connection now"`
	SST       int    `json:"sst,omitempty" required:"false" doc:"Slice (5G)"`
	SD        string `json:"sd,omitempty" required:"false" doc:"Slice differentiator (5G)"`
	QoS       int    `json:"qos,omitempty" required:"false" doc:"5QI (5G) or QCI (4G) of the default flow or bearer"`
	AMBRUL    uint64 `json:"ambr_ul,omitempty" required:"false" doc:"UE-AMBR uplink in bit/s"`
	AMBRDL    uint64 `json:"ambr_dl,omitempty" required:"false" doc:"UE-AMBR downlink in bit/s"`
}

// Plane is one user-plane element's data-plane settings.
type Plane struct {
	Backend        string `json:"backend" enum:"socket,native,unknown" doc:"socket or native, as the live performance: block of the NF's file says (unknown: the file could not be read)"`
	Workers        int    `json:"workers,omitempty" required:"false" doc:"Worker threads; 0: automatic. Native backend only"`
	CPUAffinity    []int  `json:"cpu_affinity,omitempty" required:"false" doc:"CPUs the workers are pinned to; empty: none. Native backend only"`
	ReceiveBatch   int    `json:"receive_batch,omitempty" required:"false" doc:"Packets read per call; 0: the default (16)"`
	TransmitBatch  int    `json:"transmit_batch,omitempty" required:"false" doc:"Packets sent per call; 0: the default (16)"`
	ReceiveBuffer  int    `json:"receive_buffer,omitempty" required:"false" doc:"GTP-U socket receive buffer in bytes, when the live file sets it (either backend)"`
	TransmitBuffer int    `json:"transmit_buffer,omitempty" required:"false" doc:"GTP-U socket send buffer in bytes, when the live file sets it (either backend)"`
}

// UserPlane is the user-plane setup in force when the test ran.
type UserPlane struct {
	UPF         Plane  `json:"upf"`
	SGWU        Plane  `json:"sgwu"`
	CoreVersion string `json:"core_version" doc:"The installed core build, from the open5gs-version file"`
	Key         string `json:"key" doc:"The setup as one line; results with the same key are compared in the summary"`
}

func (p Plane) label(name string) string {
	var l string
	switch p.Backend {
	case "native":
		l = fmt.Sprintf("%s native w%d b%d/%d", name, p.Workers, p.ReceiveBatch, p.TransmitBatch)
	case "", "unknown":
		return name + " unknown"
	default:
		l = name + " socket"
	}
	if p.ReceiveBuffer > 0 {
		l += " rbuf " + sizeLabel(p.ReceiveBuffer)
	}
	if p.TransmitBuffer > 0 {
		l += " tbuf " + sizeLabel(p.TransmitBuffer)
	}
	return l
}

// MakeKey sets the setup's one-line key.
func (u *UserPlane) MakeKey() {
	k := u.UPF.label("UPF") + ", " + u.SGWU.label("SGW-U")
	if u.CoreVersion != "" {
		k += ", core " + u.CoreVersion
	}
	u.Key = k
}

// Result is one stored speed test.
type Result struct {
	ID         uint64    `json:"id"`
	Time       time.Time `json:"time" doc:"When the result was received (UTC)"`
	ClientIP   string    `json:"client_ip"`
	ServerAddr string    `json:"server_addr" doc:"The speed-test address the phone used"`
	UserAgent  string    `json:"user_agent"`
	DownMbps   *float64  `json:"down_mbps" nullable:"true"`
	UpMbps     *float64  `json:"up_mbps" nullable:"true"`
	PingMs     *float64  `json:"ping_ms" nullable:"true"`
	JitterMs   *float64  `json:"jitter_ms" nullable:"true"`
	DurationMs int       `json:"duration_ms" doc:"Test duration: the phases' time summed"`
	DownPhase  *int      `json:"down_phase_ms" nullable:"true" doc:"Time the download phase took"`
	UpPhase    *int      `json:"up_phase_ms" nullable:"true" doc:"Time the upload phase took"`
	PingPhase  *int      `json:"ping_phase_ms" nullable:"true" doc:"Time the ping phase took"`
	RawLog     string    `json:"raw_log,omitempty" required:"false" doc:"The page's timing log (only in the single-result view)"`
	RATStart   string    `json:"rat_start" enum:"4g,5g,wifi," doc:"Access of the UE when the test began (the speed-test page's first request); empty when it could not be looked up. The UE's rat is the access when the test ended"`
	UE         UE        `json:"ue"`
	UserPlane  UserPlane `json:"user_plane"`
}

// Mixed reports whether the UE's access changed during the test (for example
// 4G to 5G): both ends are known and differ.
func (r Result) Mixed() bool { return r.RATStart != "" && r.UE.RAT != "" && r.RATStart != r.UE.RAT }

// RATLabel is an access as people say it: "4G (LTE)", "5G (NR)", "Wi-Fi"; ""
// for an unknown or empty one.
func RATLabel(rat string) string {
	switch rat {
	case "4g":
		return "4G (LTE)"
	case "5g":
		return "5G (NR)"
	case "wifi":
		return "Wi-Fi"
	}
	return ""
}

// validRAT keeps only the accesses the core reports.
func validRAT(rat string) string {
	if RATLabel(rat) != "" {
		return rat
	}
	return ""
}

// Whois is what the speed-test page may learn about its own client address:
// the access and where the phone is. It carries no subscriber identity (no
// IMSI, no MSISDN).
type Whois struct {
	Known     bool   `json:"known" doc:"false: no session holds the address"`
	RAT       string `json:"rat" doc:"4g, 5g or wifi; empty when unknown"`
	Label     string `json:"label" doc:"The access as shown on the page, such as 5G (NR)"`
	CellID    uint64 `json:"cell_id" doc:"Cell the UE was last located in; 0 when unknown"`
	RadioName string `json:"radio_name" doc:"The serving eNodeB or gNodeB's name"`
	// The rest is what the core knows about the radio and the session; each
	// field is left out when the core does not report it.
	RadioID   uint32 `json:"radio_id,omitempty" required:"false" doc:"eNB/gNB ID of the serving radio"`
	RadioAddr string `json:"radio_address,omitempty" required:"false" doc:"The serving radio's SCTP address"`
	RadioGTP  string `json:"radio_gtp,omitempty" required:"false" doc:"The serving radio's N3 GTP-U address (5G)"`
	TAC       uint32 `json:"tac,omitempty" required:"false" doc:"Tracking area code of the last location"`
	PLMN      string `json:"plmn,omitempty" required:"false" doc:"PLMN of the last location (MCC then MNC)"`
	DNN       string `json:"dnn,omitempty" required:"false" doc:"Data network (APN in 4G) of the session"`
	SST       int    `json:"sst,omitempty" required:"false" doc:"Slice (5G)"`
	SD        string `json:"sd,omitempty" required:"false" doc:"Slice differentiator (5G)"`
	QoS       int    `json:"qos,omitempty" required:"false" doc:"5QI (5G) or QCI (4G) of the default flow or bearer"`
	AMBRUL    uint64 `json:"ambr_ul,omitempty" required:"false" doc:"UE-AMBR uplink in bit/s"`
	AMBRDL    uint64 `json:"ambr_dl,omitempty" required:"false" doc:"UE-AMBR downlink in bit/s"`
	Connected bool   `json:"connected,omitempty" required:"false" doc:"The UE has a signalling connection now (false: idle)"`
}

// Report is what the speed-test service forwards for one finished test: the
// values LibreSpeed's telemetry posted, as text, and what the server saw.
type Report struct {
	ClientIP   string `json:"client_ip"`
	ServerAddr string `json:"server_addr"`
	UserAgent  string `json:"user_agent"`
	Down       string `json:"dl"`
	Up         string `json:"ul"`
	Ping       string `json:"ping"`
	Jitter     string `json:"jitter"`
	Log        string `json:"log"`
	// What the server timed itself (nil: the phase was not seen): the span of
	// the phase's requests. It takes precedence over the page's log.
	DownPhaseMs *int `json:"down_phase_ms,omitempty"`
	UpPhaseMs   *int `json:"up_phase_ms,omitempty"`
	PingPhaseMs *int `json:"ping_phase_ms,omitempty"`
	// The UE's access when the test began, as the server looked it up on the
	// page's first request (empty: not looked up). The end access is looked up
	// when the result arrives.
	RATStart string `json:"rat_start,omitempty"`
}

// Filter selects results. The zero value selects all.
type Filter struct {
	From, To time.Time // zero: open
	IMSI     string    // prefix
	MSISDN   string    // substring of one of the UE's numbers
	RAT      string    // 4g, 5g, wifi (at the start or the end), "mixed" (changed during the test) or "unknown" (no UE found)
	DNN      string
	Setup    string // exact setup key
	ClientIP string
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
	case "mixed":
		if !r.Mixed() {
			return false
		}
	default:
		// A test that changed access belongs to both of its accesses.
		if r.UE.RAT != f.RAT && r.RATStart != f.RAT {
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
	return true
}

// Settings are the retention limits.
type Settings struct {
	MaxResults int `json:"max_results" minimum:"0" maximum:"1000000" example:"10000" doc:"Keep at most this many results, oldest deleted first; 0: no limit by count"`
	MaxAgeDays int `json:"max_age_days" minimum:"0" maximum:"3650" example:"90" doc:"Delete results older than this many days; 0: no limit by age"`
}

// DefaultSettings keeps 10000 results for 90 days.
func DefaultSettings() Settings { return Settings{MaxResults: 10000, MaxAgeDays: 90} }

// sizeLabel is a byte count as compactly as it stays exact: 4194304 is "4M",
// 524288 is "512K", 1500000 is "1500000".
func sizeLabel(n int) string {
	switch {
	case n%(1<<20) == 0:
		return fmt.Sprintf("%dM", n>>20)
	case n%(1<<10) == 0:
		return fmt.Sprintf("%dK", n>>10)
	}
	return fmt.Sprintf("%d", n)
}
