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
}

// Plane is one user-plane element's data-plane settings.
type Plane struct {
	Backend       string `json:"backend" enum:"socket,native" doc:"socket or native"`
	Workers       int    `json:"workers" doc:"Worker threads; 0: automatic"`
	CPUAffinity   []int  `json:"cpu_affinity" doc:"CPUs the workers are pinned to; empty: none"`
	ReceiveBatch  int    `json:"receive_batch" doc:"Packets read per call; 0: the default (16)"`
	TransmitBatch int    `json:"transmit_batch" doc:"Packets sent per call; 0: the default (16)"`
}

// UserPlane is the user-plane setup in force when the test ran.
type UserPlane struct {
	UPF         Plane  `json:"upf"`
	SGWU        Plane  `json:"sgwu"`
	CoreVersion string `json:"core_version" doc:"The installed core build, from the open5gs-version file"`
	Key         string `json:"key" doc:"The setup as one line; results with the same key are compared in the summary"`
}

func (p Plane) label(name string) string {
	b := p.Backend
	if b == "" {
		b = "socket"
	}
	if b != "native" {
		return name + " socket"
	}
	return fmt.Sprintf("%s native w%d b%d/%d", name, p.Workers, p.ReceiveBatch, p.TransmitBatch)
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
	UE         UE        `json:"ue"`
	UserPlane  UserPlane `json:"user_plane"`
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
}

// Filter selects results. The zero value selects all.
type Filter struct {
	From, To time.Time // zero: open
	IMSI     string    // prefix
	MSISDN   string    // substring of one of the UE's numbers
	RAT      string    // 4g, 5g, wifi, or "unknown" (no UE found)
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
	default:
		if r.UE.RAT != f.RAT {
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
