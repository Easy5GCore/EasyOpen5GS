// Package iperfrun runs the core's own iperf3 client toward a phone that runs
// an iperf3 server app ("Run test"): the UI picks a connected UE and sets the
// protocol, direction, rate, duration, streams and length, and this package
// validates the request, starts "iperf3 -c <UE address> ..." bound to the
// gateway address of the UE's data network, reads its --json-stream and stores
// the result in the iperf3 results (iperflog) as a core-initiated test.
//
// The client sets the rate (-b), so the core controls it in both directions:
// forward the core sends at -b (the phone downloads); with -R the phone's
// server sends at the core's -b (the phone uploads). Arguments are built from
// validated numbers and an address that belongs to a live UE session; no user
// text reaches the command line and no shell is involved.
package iperfrun

import (
	"errors"
	"fmt"
	"math"
	"net/netip"
	"strconv"
)

// Errors of Start (each maps to an HTTP status in the API).
var (
	// ErrInvalid: the request is outside the allowed values (a *FieldError says which).
	ErrInvalid = errors.New("iperfrun: invalid request")
	// ErrNoSession: the address is not in a UE pool or no live session holds it.
	ErrNoSession = errors.New("iperfrun: no live UE session holds that address")
	// ErrBusy: a test to that UE is already running.
	ErrBusy = errors.New("iperfrun: a test to that UE is already running")
	// ErrTooMany: the cap on concurrent tests is reached.
	ErrTooMany = errors.New("iperfrun: too many tests are running")
	// ErrUnavailable: iperf3 is not installed on this host.
	ErrUnavailable = errors.New("iperfrun: iperf3 is not installed on this host")
	// ErrNotFound: no such run.
	ErrNotFound = errors.New("iperfrun: no such run")
)

// FieldError is a rejected value.
type FieldError struct {
	Field string
	Msg   string
}

func (e *FieldError) Error() string { return e.Field + ": " + e.Msg }
func (e *FieldError) Unwrap() error { return ErrInvalid }

// Hard bounds of a request (the plan's limits can only lower them).
const (
	DefaultPort     = 5201
	DefaultDuration = 10
	MaxDurationS    = 3600
	MaxRateMbit     = 10000
	MaxStreams      = 32
	MinLength       = 64
	MaxTCPLength    = 1 << 20 // iperf3's largest block size
	MaxUDPLength    = 65507   // the largest UDP payload
	MaxConcurrent   = 8
	// ConnectTimeoutMs is how long the client waits for the phone's server.
	ConnectTimeoutMs = 5000
)

// RunLimits are what a request is checked against: the iperf3 plan's own limits
// (the server's longest test and bit rate limit, when set), else the hard
// bounds.
type RunLimits struct {
	MaxDurationS  int `json:"max_duration_s" doc:"Longest test, seconds"`
	MaxRateMbit   int `json:"max_rate_mbit" doc:"Highest rate that may be asked for, Mbit/s"`
	MaxStreams    int `json:"max_streams" doc:"Most parallel streams"`
	MaxConcurrent int `json:"max_concurrent" doc:"Most tests the core runs at once, over all UEs"`
}

// DefaultLimits are the hard bounds.
func DefaultLimits() RunLimits {
	return RunLimits{MaxDurationS: MaxDurationS, MaxRateMbit: MaxRateMbit, MaxStreams: MaxStreams, MaxConcurrent: MaxConcurrent}
}

// Normalize fills gaps and clamps to the hard bounds.
func (l RunLimits) Normalize() RunLimits {
	d := DefaultLimits()
	clamp := func(v, hard int) int {
		if v <= 0 || v > hard {
			return hard
		}
		return v
	}
	return RunLimits{MaxDurationS: clamp(l.MaxDurationS, d.MaxDurationS), MaxRateMbit: clamp(l.MaxRateMbit, d.MaxRateMbit),
		MaxStreams: clamp(l.MaxStreams, d.MaxStreams), MaxConcurrent: clamp(l.MaxConcurrent, d.MaxConcurrent)}
}

// RunRequest is what the UI asks for.
type RunRequest struct {
	IP        string  `json:"ip" maxLength:"45" doc:"The UE's IPv4 address, from the live sessions; it must be in a UE pool and held by a live session"`
	Port      int     `json:"port" required:"false" minimum:"0" maximum:"65535" doc:"The port the phone's iperf3 server listens on; 0: 5201"`
	Protocol  string  `json:"protocol" enum:"tcp,udp" doc:"TCP or UDP (-u)"`
	Direction string  `json:"direction" enum:"download,upload" doc:"download: the core sends and the phone receives (iperf3 default). upload: the phone's server sends at the rate asked for (iperf3 -R)"`
	RateMbit  float64 `json:"rate_mbit" required:"false" minimum:"0" maximum:"10000" doc:"Rate in Mbit/s (-b), the rate the sender holds: the core's when downloading, the phone's when uploading. Required for UDP; 0 for TCP: as fast as possible"`
	Duration  int     `json:"duration_s" required:"false" minimum:"0" maximum:"3600" doc:"Test length in seconds (-t); 0: 10"`
	Streams   int     `json:"streams" required:"false" minimum:"0" maximum:"32" doc:"Parallel streams (-P); 0: 1. The rate is per stream with several streams"`
	Length    int     `json:"length" required:"false" minimum:"0" maximum:"1048576" doc:"Bytes per read or write (-l); 0: iperf3's default (128 KiB TCP, 1460 UDP)"`
}

// Spec is a validated request with where it goes.
type Spec struct {
	IP       netip.Addr
	Port     int
	Protocol string // tcp or udp
	Reverse  bool   // the phone sends
	RateKbit int64  // 0: none
	Duration int
	Streams  int
	Length   int
	Gateway  string // the core's address the client binds (-B)
	DNN      string
}

// Validate checks a request against the limits and returns the spec without a
// gateway (the caller adds it once the address is known to belong to a UE).
func Validate(r RunRequest, l RunLimits) (Spec, error) {
	l = l.Normalize()
	var s Spec
	ip, err := netip.ParseAddr(r.IP)
	if err != nil || ip.Zone() != "" || !ip.Unmap().Is4() {
		return s, &FieldError{"ip", "must be an IPv4 address of a UE"}
	}
	s.IP = ip.Unmap()
	switch {
	case r.Port == 0:
		s.Port = DefaultPort
	case r.Port < 1 || r.Port > 65535:
		return s, &FieldError{"port", "must be 1 to 65535"}
	default:
		s.Port = r.Port
	}
	switch r.Protocol {
	case "tcp", "udp":
		s.Protocol = r.Protocol
	default:
		return s, &FieldError{"protocol", "must be tcp or udp"}
	}
	switch r.Direction {
	case "download":
	case "upload":
		s.Reverse = true
	default:
		return s, &FieldError{"direction", "must be download or upload"}
	}
	if math.IsNaN(r.RateMbit) || math.IsInf(r.RateMbit, 0) || r.RateMbit < 0 {
		return s, &FieldError{"rate_mbit", "must be a number of Mbit/s, 0 or more"}
	}
	if r.RateMbit > float64(l.MaxRateMbit) {
		return s, &FieldError{"rate_mbit", fmt.Sprintf("is above the limit of %d Mbit/s", l.MaxRateMbit)}
	}
	s.RateKbit = int64(math.Round(r.RateMbit * 1000))
	if s.RateKbit == 0 && r.RateMbit > 0 {
		return s, &FieldError{"rate_mbit", "is below 0.001 Mbit/s"}
	}
	if s.Protocol == "udp" && s.RateKbit == 0 {
		return s, &FieldError{"rate_mbit", "is required for UDP (iperf3 would send only 1 Mbit/s by default)"}
	}
	switch {
	case r.Duration == 0:
		s.Duration = min(DefaultDuration, l.MaxDurationS)
	case r.Duration < 1:
		return s, &FieldError{"duration_s", "must be 1 second or more"}
	case r.Duration > l.MaxDurationS:
		return s, &FieldError{"duration_s", fmt.Sprintf("is above the limit of %d seconds", l.MaxDurationS)}
	default:
		s.Duration = r.Duration
	}
	switch {
	case r.Streams == 0:
		s.Streams = 1
	case r.Streams < 1 || r.Streams > l.MaxStreams:
		return s, &FieldError{"streams", fmt.Sprintf("must be 1 to %d", l.MaxStreams)}
	default:
		s.Streams = r.Streams
	}
	if r.Length != 0 {
		top := MaxTCPLength
		if s.Protocol == "udp" {
			top = MaxUDPLength
		}
		if r.Length < MinLength || r.Length > top {
			return s, &FieldError{"length", fmt.Sprintf("must be %d to %d bytes", MinLength, top)}
		}
		s.Length = r.Length
	}
	return s, nil
}

// rate formats -b: iperf3's K and M multiply by 1000.
func rate(kbit int64) string {
	if kbit%1000 == 0 {
		return strconv.FormatInt(kbit/1000, 10) + "M"
	}
	return strconv.FormatInt(kbit, 10) + "K"
}

// Args are the iperf3 arguments of the spec: numbers and addresses only.
func (s Spec) Args() []string {
	a := []string{"-c", s.IP.String(), "-p", strconv.Itoa(s.Port), "-B", s.Gateway, "-4",
		"--json-stream", "--forceflush", "-i", "1", "-t", strconv.Itoa(s.Duration),
		"--connect-timeout", strconv.Itoa(ConnectTimeoutMs)}
	if s.Protocol == "udp" {
		a = append(a, "-u")
	}
	if s.RateKbit > 0 {
		a = append(a, "-b", rate(s.RateKbit))
	}
	if s.Reverse {
		a = append(a, "-R")
	}
	if s.Streams > 1 {
		a = append(a, "-P", strconv.Itoa(s.Streams))
	}
	if s.Length > 0 {
		a = append(a, "-l", strconv.Itoa(s.Length))
	}
	return a
}
