// Package subscribers reads and writes Open5GS subscribers in MongoDB
// (database open5gs, collection subscribers) in the Open5GS 2.8 document
// shape (webui/server/models/subscriber.js, lib/dbi/subscription.c and
// session.c). Every field Open5GS reads is in the API model; updates are
// read-modify-write of the raw document, so fields other tools wrote (the
// WebUI's _ids, a nickname, security.rand...) are kept. Keys (K, OPc, OP)
// are never logged and never appear in errors.
package subscribers

import (
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"strconv"
	"strings"

	"github.com/paulmataruso/easyopen5gs/internal/milenage"
)

// Defaults.
const (
	DefaultAMF      = "8000"
	DefaultAMBRMbps = 1000
	DefaultQCI      = 9
	DefaultARP      = 8
	DefaultDNN      = "internet"
	// RestartHint is set on a Subscriber after a change to its slices or
	// DNNs: attached UEs keep the old subscription until re-attach.
	RestartHint = "Restart MME and AMF so attached UEs pick up the change"
	maxMbps     = 1_000_000 // 1 Tbps
)

// Open5GS limits (lib/proto/types.h).
const (
	MaxMSISDN       = 2 // OGS_MAX_NUM_OF_MSISDN
	MaxSlices       = 8 // OGS_MAX_NUM_OF_SLICE
	MaxSessions     = 4 // OGS_MAX_NUM_OF_SESS, per slice
	MaxPCCRules     = 8 // OGS_MAX_NUM_OF_PCC_RULE
	MaxFlows        = 8 // OGS_MAX_NUM_OF_FLOW_IN_PCC_RULE
	MaxFramedRoutes = 8 // OGS_MAX_NUM_OF_FRAMED_ROUTES_IN_PDI
	maxSQN          = 1<<48 - 1
	maxInt32        = math.MaxInt32
	// maxRAUTAUMinutes keeps the HSS's minutes*60 within an int32.
	maxRAUTAUMinutes = maxInt32 / 60
)

// Values of the subscription fields (lib/proto/types.h).
const (
	StatusServiceGranted            = 0 // OGS_SUBSCRIBER_STATUS_SERVICE_GRANTED
	StatusOperatorDeterminedBarring = 1
	AccessModePacketAndCircuit      = 0 // OGS_NETWORK_ACCESS_MODE_PACKET_AND_CIRCUIT
	AccessModeOnlyPacket            = 2 // (1 is reserved)
	SessionIPv4                     = 1 // OGS_PDU_SESSION_TYPE_IPV4
	SessionIPv6                     = 2
	SessionIPv4v6                   = 3
	PreEmptionDisabled              = 1 // OGS_5GC_PRE_EMPTION_DISABLED (what the document stores)
	PreEmptionEnabled               = 2
	FlowDownlink                    = 1 // OGS_FLOW_DOWNLINK_ONLY
	FlowUplink                      = 2
	DefaultRAUTAUTimer              = 12 // minutes, the WebUI default
	DefaultAccessRestriction        = 32 // HO-To-Non-3GPP-Access Not Allowed (TS 29.272 7.3.31 bit 5)
)

// Errors.
var (
	ErrNotFound    = errors.New("subscriber not found")
	ErrExists      = errors.New("a subscriber with this IMSI already exists")
	ErrUnavailable = errors.New("MongoDB is not reachable")
)

// Bitrate is an Open5GS bit rate as the document stores it: a 32-bit
// integer value in a unit.
type Bitrate struct {
	Value int `json:"value" minimum:"0" maximum:"2147483647" doc:"The rate, in Unit (Open5GS stores a 32-bit integer)"`
	Unit  int `json:"unit" minimum:"0" maximum:"4" doc:"0 bps, 1 Kbps, 2 Mbps, 3 Gbps, 4 Tbps (powers of 1000)"`
}

// Mbps is the rate in Mbit/s.
func (b Bitrate) Mbps() float64 {
	if b.Unit < unitBps || b.Unit > unitTbps {
		return 0
	}
	return float64(b.Value) * math.Pow(1000, float64(b.Unit-unitMbps))
}

// AMBR is an aggregate maximum bit rate (also an MBR or GBR).
type AMBR struct {
	Uplink   Bitrate `json:"uplink" doc:"UE to network"`
	Downlink Bitrate `json:"downlink" doc:"Network to UE"`
}

func (a AMBR) zero() bool { return a.Uplink.Value == 0 && a.Downlink.Value == 0 }

// PCCFlow is one packet filter of a PCC rule.
type PCCFlow struct {
	Direction   int    `json:"direction" minimum:"1" maximum:"2" doc:"1 downlink, 2 uplink"`
	Description string `json:"description" doc:"IPFilterRule (RFC 6733 4.3): permit out <proto> from <src> [ports] to <dst> [ports]"`
}

// PCCRule is a predefined PCC rule of a session (a dedicated bearer / QoS
// flow the PCRF/PCF installs at session setup).
type PCCRule struct {
	Flows            []PCCFlow `json:"flows" maxItems:"8"`
	QCI              int       `json:"qci" doc:"QCI / 5QI of the bearer"`
	ARPPriority      int       `json:"arp_priority" required:"false" doc:"1 (highest) to 15; 0 = not set"`
	ARPCapability    int       `json:"arp_capability" required:"false" doc:"Pre-emption capability: 1 disabled, 2 enabled; 0 = not set"`
	ARPVulnerability int       `json:"arp_vulnerability" required:"false" doc:"Pre-emption vulnerability: 1 disabled, 2 enabled; 0 = not set"`
	MBR              AMBR      `json:"mbr" required:"false" doc:"Maximum bit rate; values 0 = not set"`
	GBR              AMBR      `json:"gbr" required:"false" doc:"Guaranteed bit rate (GBR QCIs); values 0 = not set"`
}

// SubscriberSession is one PDN/PDU session (APN/DNN) of a slice.
type SubscriberSession struct {
	DNN               string    `json:"dnn" doc:"Data network name (APN)"`
	Type              int       `json:"type" doc:"PDN/PDU session type: 1 IPv4, 2 IPv6, 3 IPv4v6"`
	QCI               int       `json:"qci" doc:"QCI (4G) / 5QI (5G)"`
	ARPPriority       int       `json:"arp_priority" doc:"ARP priority level, 1 (highest) to 15"`
	ARPCapability     int       `json:"arp_capability" doc:"ARP pre-emption capability: 1 disabled, 2 enabled"`
	ARPVulnerability  int       `json:"arp_vulnerability" doc:"ARP pre-emption vulnerability: 1 disabled, 2 enabled"`
	AMBR              AMBR      `json:"ambr" doc:"Session AMBR (APN-AMBR / session AMBR)"`
	AMBRULMbps        float64   `json:"ambr_ul_mbps" doc:"Session AMBR uplink, Mbit/s (from ambr)"`
	AMBRDLMbps        float64   `json:"ambr_dl_mbps" doc:"Session AMBR downlink, Mbit/s (from ambr)"`
	StaticIPv4        string    `json:"static_ipv4" doc:"Static UE IPv4 address; empty = from the DNN's pool"`
	StaticIPv6        string    `json:"static_ipv6" doc:"Static UE IPv6 address; empty = from the DNN's pool"`
	SMFIPv4           string    `json:"smf_ipv4" doc:"SMF/PGW-C IPv4 address for this session (4G); empty = the default"`
	SMFIPv6           string    `json:"smf_ipv6" doc:"SMF/PGW-C IPv6 address for this session (4G); empty = the default"`
	IPv4FramedRoutes  []string  `json:"ipv4_framed_routes" doc:"IPv4 networks routed to the UE (behind it)"`
	IPv6FramedRoutes  []string  `json:"ipv6_framed_routes" doc:"IPv6 networks routed to the UE (behind it)"`
	LBORoamingAllowed bool      `json:"lbo_roaming_allowed" doc:"Local breakout allowed when roaming"`
	PCCRules          []PCCRule `json:"pcc_rules"`
}

// SubscriberSlice is one S-NSSAI with its sessions.
type SubscriberSlice struct {
	SST      int                 `json:"sst"`
	SD       string              `json:"sd" doc:"Slice differentiator, 6 hex digits; empty = none"`
	Default  bool                `json:"default" doc:"A default S-NSSAI (Open5GS default_indicator)"`
	Sessions []SubscriberSession `json:"sessions"`
}

// Subscriber is a subscriber as the API returns it. Get masks the keys
// ("" with has_k/has_opc/has_op); Keys returns them.
type Subscriber struct {
	IMSI                      string            `json:"imsi"`
	MSISDN                    []string          `json:"msisdn"`
	IMEISV                    string            `json:"imeisv" doc:"The phone's IMEISV, as the HSS/UDM last saw it; empty = not seen"`
	K                         string            `json:"k" doc:"Always empty; see has_k and the keys endpoint"`
	OPc                       string            `json:"opc" doc:"Always empty; see has_opc and the keys endpoint"`
	OP                        string            `json:"op" doc:"Always empty; see has_op and the keys endpoint"`
	AMF                       string            `json:"amf"`
	SQN                       int64             `json:"sqn" doc:"Authentication sequence number (48-bit)"`
	AMBR                      AMBR              `json:"ambr" doc:"UE-AMBR"`
	AMBRULMbps                float64           `json:"ambr_ul_mbps" doc:"UE AMBR uplink, Mbit/s (from ambr)"`
	AMBRDLMbps                float64           `json:"ambr_dl_mbps" doc:"UE AMBR downlink, Mbit/s (from ambr)"`
	SubscriberStatus          int               `json:"subscriber_status" doc:"TS 29.272 7.3.29: 0 service granted, 1 operator determined barring"`
	NetworkAccessMode         int               `json:"network_access_mode" doc:"TS 29.272 7.3.21: 0 packet and circuit, 2 only packet"`
	OperatorDeterminedBarring int               `json:"operator_determined_barring" doc:"TS 29.272 7.3.30 bit mask"`
	SubscribedRAUTAUTimer     int               `json:"subscribed_rau_tau_timer" doc:"Periodic RAU/TAU timer, minutes"`
	AccessRestrictionData     int               `json:"access_restriction_data" doc:"TS 29.272 7.3.31 bit mask"`
	Slices                    []SubscriberSlice `json:"slices"`
	MMEHost                   string            `json:"mme_host" doc:"The MME serving the UE, as the HSS recorded it (read-only)"`
	MMERealm                  string            `json:"mme_realm" doc:"That MME's Diameter realm (read-only)"`
	MMESeen                   string            `json:"mme_seen" doc:"RFC 3339 time the HSS recorded the MME; empty = never (read-only)"`
	PurgeFlag                 bool              `json:"purge_flag" doc:"The MME purged the UE (read-only)"`
	HasK                      bool              `json:"has_k"`
	HasOPc                    bool              `json:"has_opc"`
	HasOP                     bool              `json:"has_op"`
	RestartHint               string            `json:"restart_hint,omitempty" required:"false" doc:"Set when the change needs attached UEs to re-attach"`
}

// SubscriberSessionInput is a session in a create or update. Sessions are
// matched to the stored ones by DNN; for the optional fields, absent keeps
// what the stored session has (a new session gets the default).
type SubscriberSessionInput struct {
	DNN               string    `json:"dnn" minLength:"1" doc:"Data network name (APN)"`
	Type              int       `json:"type,omitempty" required:"false" minimum:"0" maximum:"3" doc:"1 IPv4, 2 IPv6, 3 IPv4v6; 0 keeps the stored type (new: 3)"`
	QCI               int       `json:"qci,omitempty" required:"false" doc:"QCI / 5QI (default 9)"`
	ARPPriority       int       `json:"arp_priority,omitempty" required:"false" doc:"ARP priority level 1-15 (default 8)"`
	ARPCapability     int       `json:"arp_capability,omitempty" required:"false" minimum:"0" maximum:"2" doc:"1 disabled, 2 enabled; 0 keeps (new: 1)"`
	ARPVulnerability  int       `json:"arp_vulnerability,omitempty" required:"false" minimum:"0" maximum:"2" doc:"1 disabled, 2 enabled; 0 keeps (new: 1)"`
	AMBR              *AMBR     `json:"ambr,omitempty" required:"false" doc:"Session AMBR; when absent, ambr_ul_mbps/ambr_dl_mbps"`
	AMBRULMbps        float64   `json:"ambr_ul_mbps,omitempty" required:"false" doc:"Mbit/s (default 1000); used when ambr is absent"`
	AMBRDLMbps        float64   `json:"ambr_dl_mbps,omitempty" required:"false" doc:"Mbit/s (default 1000); used when ambr is absent"`
	StaticIPv4        string    `json:"static_ipv4,omitempty" required:"false" doc:"Static UE IPv4 address; empty = from the DNN's pool"`
	StaticIPv6        *string   `json:"static_ipv6,omitempty" required:"false" doc:"Static UE IPv6 address; empty removes it, absent keeps it"`
	SMFIPv4           *string   `json:"smf_ipv4,omitempty" required:"false" doc:"SMF IPv4 address; empty removes it, absent keeps it"`
	SMFIPv6           *string   `json:"smf_ipv6,omitempty" required:"false" doc:"SMF IPv6 address; empty removes it, absent keeps it"`
	IPv4FramedRoutes  []string  `json:"ipv4_framed_routes,omitempty" required:"false" doc:"Absent keeps; [] removes"`
	IPv6FramedRoutes  []string  `json:"ipv6_framed_routes,omitempty" required:"false" doc:"Absent keeps; [] removes"`
	LBORoamingAllowed *bool     `json:"lbo_roaming_allowed,omitempty" required:"false" doc:"Absent keeps"`
	PCCRules          []PCCRule `json:"pcc_rules,omitempty" required:"false" doc:"Absent keeps the stored rules; [] removes them"`
	// Output-only fields of SubscriberSession, accepted and ignored.
}

// SubscriberSliceInput is a slice in a create or update.
type SubscriberSliceInput struct {
	SST      int                      `json:"sst" minimum:"1" maximum:"255"`
	SD       string                   `json:"sd,omitempty" required:"false" doc:"6 hex digits; empty = none"`
	Default  bool                     `json:"default,omitempty" required:"false" doc:"Default S-NSSAI (the first slice when none is)"`
	Sessions []SubscriberSessionInput `json:"sessions"`
}

// SubscriberInput creates or replaces a subscriber. On update, empty
// k/opc/op/amf keep the stored values, and absent optional fields keep
// what is stored (a new subscriber gets the Open5GS defaults).
type SubscriberInput struct {
	IMSI                      string                 `json:"imsi,omitempty" required:"false" doc:"Required on create; on update it must match the path or be empty"`
	MSISDN                    []string               `json:"msisdn,omitempty" required:"false" maxItems:"2"`
	IMEISV                    *string                `json:"imeisv,omitempty" required:"false" doc:"14-16 digits; empty removes it, absent keeps it"`
	K                         string                 `json:"k,omitempty" required:"false" doc:"32 hex digits"`
	OPc                       string                 `json:"opc,omitempty" required:"false" doc:"32 hex digits (give OPc or OP)"`
	OP                        string                 `json:"op,omitempty" required:"false" doc:"32 hex digits; stored as the OPc derived from K and OP"`
	AMF                       string                 `json:"amf,omitempty" required:"false" doc:"4 hex digits (default 8000)"`
	SQN                       *int64                 `json:"sqn,omitempty" required:"false" minimum:"0" maximum:"281474976710655" doc:"Absent keeps the stored SQN (new: 1)"`
	AMBR                      *AMBR                  `json:"ambr,omitempty" required:"false" doc:"UE-AMBR; when absent, ambr_ul_mbps/ambr_dl_mbps"`
	AMBRULMbps                float64                `json:"ambr_ul_mbps,omitempty" required:"false" doc:"UE AMBR uplink, Mbit/s (default 1000); used when ambr is absent"`
	AMBRDLMbps                float64                `json:"ambr_dl_mbps,omitempty" required:"false" doc:"UE AMBR downlink, Mbit/s (default 1000); used when ambr is absent"`
	SubscriberStatus          *int                   `json:"subscriber_status,omitempty" required:"false" minimum:"0" maximum:"1" doc:"0 service granted, 1 operator determined barring; absent keeps (new: 0)"`
	NetworkAccessMode         *int                   `json:"network_access_mode,omitempty" required:"false" minimum:"0" maximum:"2" doc:"0 packet and circuit, 2 only packet; absent keeps (new: 0)"`
	OperatorDeterminedBarring *int                   `json:"operator_determined_barring,omitempty" required:"false" minimum:"0" maximum:"2147483647" doc:"Bit mask; absent keeps (new: 0)"`
	SubscribedRAUTAUTimer     *int                   `json:"subscribed_rau_tau_timer,omitempty" required:"false" minimum:"0" maximum:"35791394" doc:"Minutes; absent keeps (new: 12)"`
	AccessRestrictionData     *int                   `json:"access_restriction_data,omitempty" required:"false" minimum:"0" maximum:"2147483647" doc:"Bit mask; absent keeps (new: 32)"`
	Slices                    []SubscriberSliceInput `json:"slices" minItems:"1" maxItems:"8"`
	// Output-only fields of Subscriber, accepted and ignored so a client
	// can send back what it read.
	HasK        bool   `json:"has_k,omitempty" required:"false" doc:"Ignored (output only)"`
	HasOPc      bool   `json:"has_opc,omitempty" required:"false" doc:"Ignored (output only)"`
	HasOP       bool   `json:"has_op,omitempty" required:"false" doc:"Ignored (output only)"`
	RestartHint string `json:"restart_hint,omitempty" required:"false" doc:"Ignored (output only)"`
	MMEHost     string `json:"mme_host,omitempty" required:"false" doc:"Ignored (output only)"`
	MMERealm    string `json:"mme_realm,omitempty" required:"false" doc:"Ignored (output only)"`
	MMESeen     string `json:"mme_seen,omitempty" required:"false" doc:"Ignored (output only)"`
	PurgeFlag   bool   `json:"purge_flag,omitempty" required:"false" doc:"Ignored (output only)"`
}

// SubscriberSummary is a subscriber in a list.
type SubscriberSummary struct {
	IMSI                      string   `json:"imsi"`
	MSISDN                    []string `json:"msisdn"`
	IMEISV                    string   `json:"imeisv"`
	DNNs                      []string `json:"dnns"`
	Slices                    []string `json:"slices" doc:"\"1\" or \"1:000001\" (SST:SD)"`
	Sessions                  int      `json:"sessions" doc:"Sessions over all slices"`
	StaticIPs                 []string `json:"static_ips" doc:"Static UE addresses of its sessions"`
	AMBR                      AMBR     `json:"ambr"`
	AMBRULMbps                float64  `json:"ambr_ul_mbps"`
	AMBRDLMbps                float64  `json:"ambr_dl_mbps"`
	SubscriberStatus          int      `json:"subscriber_status"`
	OperatorDeterminedBarring int      `json:"operator_determined_barring"`
	NetworkAccessMode         int      `json:"network_access_mode"`
}

// SubscriberKeys are a subscriber's authentication keys.
type SubscriberKeys struct {
	K   string `json:"k"`
	OPc string `json:"opc"`
	OP  string `json:"op"`
	AMF string `json:"amf"`
}

// FieldError is one validation problem.
type FieldError struct {
	Field   string
	Message string
}

// ValidationError lists why an input was refused. Messages never contain
// key material.
type ValidationError []FieldError

func (v ValidationError) Error() string {
	parts := make([]string, 0, len(v))
	for _, e := range v {
		parts = append(parts, e.Field+": "+e.Message)
	}
	return strings.Join(parts, "; ")
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func isHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// ValidIMSI reports whether s is 6 to 15 digits.
func ValidIMSI(s string) bool { return isDigits(s) && len(s) >= 6 && len(s) <= 15 }

func sliceKey(sst int, sd string) string {
	if sd == "" {
		return strconv.Itoa(sst)
	}
	return strconv.Itoa(sst) + ":" + sd
}

func validMbps(v float64) bool { return v > 0 && v <= maxMbps && !math.IsNaN(v) }

// mbpsRate is a rate in Mbit/s as Open5GS stores it: whole Mbit/s as
// Mbps, fractions in Kbps.
func mbpsRate(mbps float64) Bitrate {
	if mbps == math.Trunc(mbps) {
		return Bitrate{Value: int(mbps), Unit: unitMbps}
	}
	return Bitrate{Value: int(math.Round(mbps * 1000)), Unit: unitKbps}
}

func mbpsAMBR(ul, dl float64) AMBR { return AMBR{Uplink: mbpsRate(ul), Downlink: mbpsRate(dl)} }

func ptr[T any](v T) *T { return &v }

func trimPtr(p *string) {
	if p != nil {
		*p = strings.TrimSpace(*p)
	}
}

func cleanList(l []string) []string {
	if l == nil {
		return nil
	}
	out := []string{}
	for _, x := range l {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// normalize trims, upper/lower-cases and fills defaults. Keys stay empty
// when not given (create checks them; update keeps the stored ones).
func normalize(in *SubscriberInput) {
	in.IMSI = strings.TrimSpace(in.IMSI)
	in.K = strings.ToUpper(strings.TrimSpace(in.K))
	in.OPc = strings.ToUpper(strings.TrimSpace(in.OPc))
	in.OP = strings.ToUpper(strings.TrimSpace(in.OP))
	in.AMF = strings.ToUpper(strings.TrimSpace(in.AMF))
	trimPtr(in.IMEISV)
	ms := []string{}
	seen := map[string]bool{}
	for _, m := range in.MSISDN {
		m = strings.TrimPrefix(strings.TrimSpace(m), "+")
		if m != "" && !seen[m] {
			seen[m] = true
			ms = append(ms, m)
		}
	}
	in.MSISDN = ms
	if in.AMBR == nil {
		if in.AMBRULMbps == 0 {
			in.AMBRULMbps = DefaultAMBRMbps
		}
		if in.AMBRDLMbps == 0 {
			in.AMBRDLMbps = DefaultAMBRMbps
		}
		if validMbps(in.AMBRULMbps) && validMbps(in.AMBRDLMbps) {
			in.AMBR = ptr(mbpsAMBR(in.AMBRULMbps, in.AMBRDLMbps))
		}
	} else {
		in.AMBRULMbps, in.AMBRDLMbps = in.AMBR.Uplink.Mbps(), in.AMBR.Downlink.Mbps()
	}
	anyDefault := false
	for i := range in.Slices {
		sl := &in.Slices[i]
		sl.SD = strings.ToLower(strings.TrimSpace(sl.SD))
		anyDefault = anyDefault || sl.Default
		for j := range sl.Sessions {
			ss := &sl.Sessions[j]
			ss.DNN = strings.TrimSpace(ss.DNN)
			ss.StaticIPv4 = strings.TrimSpace(ss.StaticIPv4)
			trimPtr(ss.StaticIPv6)
			trimPtr(ss.SMFIPv4)
			trimPtr(ss.SMFIPv6)
			ss.IPv4FramedRoutes = cleanList(ss.IPv4FramedRoutes)
			ss.IPv6FramedRoutes = cleanList(ss.IPv6FramedRoutes)
			if ss.QCI == 0 {
				ss.QCI = DefaultQCI
			}
			if ss.ARPPriority == 0 {
				ss.ARPPriority = DefaultARP
			}
			if ss.AMBR == nil {
				if ss.AMBRULMbps == 0 {
					ss.AMBRULMbps = DefaultAMBRMbps
				}
				if ss.AMBRDLMbps == 0 {
					ss.AMBRDLMbps = DefaultAMBRMbps
				}
				if validMbps(ss.AMBRULMbps) && validMbps(ss.AMBRDLMbps) {
					ss.AMBR = ptr(mbpsAMBR(ss.AMBRULMbps, ss.AMBRDLMbps))
				}
			} else {
				ss.AMBRULMbps, ss.AMBRDLMbps = ss.AMBR.Uplink.Mbps(), ss.AMBR.Downlink.Mbps()
			}
			for k := range ss.PCCRules {
				r := &ss.PCCRules[k]
				if r.Flows == nil {
					r.Flows = []PCCFlow{}
				}
				for f := range r.Flows {
					r.Flows[f].Description = strings.Join(strings.Fields(r.Flows[f].Description), " ")
				}
			}
		}
	}
	if !anyDefault && len(in.Slices) > 0 {
		in.Slices[0].Default = true
	}
}

// validRate checks a bit rate; positive requires a value above 0.
func validRate(b Bitrate, positive bool) string {
	switch {
	case b.Unit < unitBps || b.Unit > unitTbps:
		return "unit must be 0 (bps) to 4 (Tbps)"
	case b.Value < 0 || b.Value > maxInt32:
		return "value must be 0 to 2147483647"
	case positive && b.Value == 0:
		return "must be more than 0"
	}
	return ""
}

func validAMBR(add func(f, m string), f string, a *AMBR, positive bool) {
	if a == nil {
		add(f, "must be more than 0 and at most 1000000 Mbit/s")
		return
	}
	if m := validRate(a.Uplink, positive); m != "" {
		add(f+".uplink", m)
	}
	if m := validRate(a.Downlink, positive); m != "" {
		add(f+".downlink", m)
	}
}

func validAddr(s string, v4 bool) bool {
	a, err := netip.ParseAddr(s)
	return err == nil && a.Is4() == v4 && a.Zone() == "" && !a.Is4In6()
}

func validRoutes(add func(f, m string), f string, routes []string, v4 bool) {
	if len(routes) > MaxFramedRoutes {
		add(f, fmt.Sprintf("at most %d routes", MaxFramedRoutes))
	}
	fam := "IPv6"
	if v4 {
		fam = "IPv4"
	}
	for i, r := range routes {
		p, err := netip.ParsePrefix(r)
		if err != nil || p.Addr().Is4() != v4 || p.Masked() != p {
			add(fmt.Sprintf("%s[%d]", f, i), fmt.Sprintf("%q must be an %s network (address/length, host bits zero)", r, fam))
		}
	}
}

func validPCC(add func(f, m string), f string, rules []PCCRule) {
	if len(rules) > MaxPCCRules {
		add(f, fmt.Sprintf("at most %d PCC rules", MaxPCCRules))
	}
	for i, r := range rules {
		rf := fmt.Sprintf("%s[%d]", f, i)
		if r.QCI < 1 || r.QCI > 255 {
			add(rf+".qci", "must be 1 to 255")
		}
		if r.ARPPriority < 0 || r.ARPPriority > 15 {
			add(rf+".arp_priority", "must be 1 to 15 (0 = not set)")
		}
		if r.ARPCapability < 0 || r.ARPCapability > 2 {
			add(rf+".arp_capability", "must be 1 (disabled) or 2 (enabled)")
		}
		if r.ARPVulnerability < 0 || r.ARPVulnerability > 2 {
			add(rf+".arp_vulnerability", "must be 1 (disabled) or 2 (enabled)")
		}
		validAMBR(add, rf+".mbr", &r.MBR, false)
		validAMBR(add, rf+".gbr", &r.GBR, false)
		if len(r.Flows) > MaxFlows {
			add(rf+".flows", fmt.Sprintf("at most %d flows", MaxFlows))
		}
		for j, fl := range r.Flows {
			ff := fmt.Sprintf("%s.flows[%d]", rf, j)
			if fl.Direction != FlowDownlink && fl.Direction != FlowUplink {
				add(ff+".direction", "must be 1 (downlink) or 2 (uplink)")
			}
			if !strings.HasPrefix(fl.Description, "permit out ") || len(fl.Description) > 512 {
				add(ff+".description", "must be an IPFilterRule starting with \"permit out\", e.g. permit out ip from any to 10.0.0.0/8")
			}
		}
	}
}

// validate checks a normalized input. Key fields are checked only when
// given; create additionally requires K and OPc or OP.
func validate(in SubscriberInput, create bool) ValidationError {
	var v ValidationError
	add := func(f, m string) { v = append(v, FieldError{f, m}) }
	if !ValidIMSI(in.IMSI) {
		add("imsi", "must be 6 to 15 digits")
	}
	if len(in.MSISDN) > MaxMSISDN {
		add("msisdn", fmt.Sprintf("at most %d numbers (Open5GS keeps two)", MaxMSISDN))
	}
	for i, m := range in.MSISDN {
		if !isDigits(m) || len(m) > 15 {
			add(fmt.Sprintf("msisdn[%d]", i), "must be up to 15 digits")
		}
	}
	if in.IMEISV != nil && *in.IMEISV != "" && (!isDigits(*in.IMEISV) || len(*in.IMEISV) < 14 || len(*in.IMEISV) > 16) {
		add("imeisv", "must be 14 to 16 digits, or empty")
	}
	if in.K != "" && !isHex(in.K, 32) {
		add("k", "must be 32 hex digits")
	}
	if in.OPc != "" && !isHex(in.OPc, 32) {
		add("opc", "must be 32 hex digits")
	}
	if in.OP != "" && !isHex(in.OP, 32) {
		add("op", "must be 32 hex digits")
	}
	if in.OPc != "" && in.OP != "" {
		add("op", "give OPc or OP, not both")
	}
	if create {
		if in.K == "" {
			add("k", "is required")
		}
		if in.OPc == "" && in.OP == "" {
			add("opc", "OPc or OP is required")
		}
	}
	if in.AMF != "" && !isHex(in.AMF, 4) {
		add("amf", "must be 4 hex digits")
	}
	if in.SQN != nil && (*in.SQN < 0 || *in.SQN > maxSQN) {
		add("sqn", "must be 0 to 281474976710655 (48 bits)")
	}
	validAMBR(add, "ambr", in.AMBR, true)
	if p := in.SubscriberStatus; p != nil && *p != StatusServiceGranted && *p != StatusOperatorDeterminedBarring {
		add("subscriber_status", "must be 0 (service granted) or 1 (operator determined barring)")
	}
	if p := in.NetworkAccessMode; p != nil && *p != AccessModePacketAndCircuit && *p != AccessModeOnlyPacket {
		add("network_access_mode", "must be 0 (packet and circuit) or 2 (only packet)")
	}
	if p := in.OperatorDeterminedBarring; p != nil && (*p < 0 || *p > maxInt32) {
		add("operator_determined_barring", "must be a bit mask from 0 to 2147483647")
	}
	if p := in.AccessRestrictionData; p != nil && (*p < 0 || *p > maxInt32) {
		add("access_restriction_data", "must be a bit mask from 0 to 2147483647")
	}
	if p := in.SubscribedRAUTAUTimer; p != nil && (*p < 0 || *p > maxRAUTAUMinutes) {
		add("subscribed_rau_tau_timer", fmt.Sprintf("must be 0 to %d minutes", maxRAUTAUMinutes))
	}
	if len(in.Slices) == 0 {
		add("slices", "at least one slice with one session is required")
	}
	if len(in.Slices) > MaxSlices {
		add("slices", fmt.Sprintf("at most %d slices", MaxSlices))
	}
	slices := map[string]bool{}
	for i, sl := range in.Slices {
		f := fmt.Sprintf("slices[%d]", i)
		if sl.SST < 1 || sl.SST > 255 {
			add(f+".sst", "must be 1 to 255")
		}
		if sl.SD != "" && !isHex(sl.SD, 6) {
			add(f+".sd", "must be 6 hex digits or empty")
		}
		k := sliceKey(sl.SST, sl.SD)
		if slices[k] {
			add(f, "slice "+k+" is listed twice")
		}
		slices[k] = true
		if len(sl.Sessions) == 0 {
			add(f+".sessions", "at least one session is required")
		}
		if len(sl.Sessions) > MaxSessions {
			add(f+".sessions", fmt.Sprintf("at most %d sessions per slice", MaxSessions))
		}
		dnns := map[string]bool{}
		for j, ss := range sl.Sessions {
			sf := fmt.Sprintf("%s.sessions[%d]", f, j)
			switch {
			case ss.DNN == "":
				add(sf+".dnn", "is required")
			case len(ss.DNN) > 100 || strings.ContainsAny(ss.DNN, " \t\r\n/\\$"):
				add(sf+".dnn", "must be a DNN name (letters, digits, '-' and '.')")
			case dnns[strings.ToLower(ss.DNN)]:
				add(sf+".dnn", "DNN "+ss.DNN+" is listed twice in this slice")
			}
			dnns[strings.ToLower(ss.DNN)] = true
			if ss.Type < 0 || ss.Type > SessionIPv4v6 {
				add(sf+".type", "must be 1 (IPv4), 2 (IPv6) or 3 (IPv4v6)")
			}
			if ss.QCI < 1 || ss.QCI > 255 {
				add(sf+".qci", "must be 1 to 255")
			}
			if ss.ARPPriority < 1 || ss.ARPPriority > 15 {
				add(sf+".arp_priority", "must be 1 to 15")
			}
			if ss.ARPCapability < 0 || ss.ARPCapability > 2 {
				add(sf+".arp_capability", "must be 1 (disabled) or 2 (enabled)")
			}
			if ss.ARPVulnerability < 0 || ss.ARPVulnerability > 2 {
				add(sf+".arp_vulnerability", "must be 1 (disabled) or 2 (enabled)")
			}
			validAMBR(add, sf+".ambr", ss.AMBR, true)
			if ss.StaticIPv4 != "" && !validAddr(ss.StaticIPv4, true) {
				add(sf+".static_ipv4", "must be an IPv4 address or empty")
			}
			if p := ss.StaticIPv6; p != nil && *p != "" && !validAddr(*p, false) {
				add(sf+".static_ipv6", "must be an IPv6 address or empty")
			}
			if p := ss.SMFIPv4; p != nil && *p != "" && !validAddr(*p, true) {
				add(sf+".smf_ipv4", "must be an IPv4 address or empty")
			}
			if p := ss.SMFIPv6; p != nil && *p != "" && !validAddr(*p, false) {
				add(sf+".smf_ipv6", "must be an IPv6 address or empty")
			}
			validRoutes(add, sf+".ipv4_framed_routes", ss.IPv4FramedRoutes, true)
			validRoutes(add, sf+".ipv6_framed_routes", ss.IPv6FramedRoutes, false)
			validPCC(add, sf+".pcc_rules", ss.PCCRules)
		}
	}
	return v
}

// deriveOPc returns OPc from hex K and OP (both validated).
func deriveOPc(k, op string) (string, error) {
	kb, err1 := hex.DecodeString(k)
	ob, err2 := hex.DecodeString(op)
	if err1 != nil || err2 != nil {
		return "", errors.New("invalid K or OP")
	}
	opc, err := milenage.OPc(kb, ob)
	if err != nil {
		return "", errors.New("cannot derive OPc")
	}
	return strings.ToUpper(hex.EncodeToString(opc)), nil
}

// dnnSet is the slice/DNN layout, to tell whether a change needs a restart.
func dnnSet(sl []SubscriberSlice) string {
	var b strings.Builder
	for _, s := range sl {
		b.WriteString(sliceKey(s.SST, s.SD))
		b.WriteString("[")
		for _, ss := range s.Sessions {
			b.WriteString(ss.DNN + "," + ss.StaticIPv4 + "," + ss.StaticIPv6 + ";")
		}
		b.WriteString("]")
	}
	return b.String()
}

// input turns a stored subscriber back into an update that changes
// nothing (keys empty = keep; SQN absent = keep).
func (sub Subscriber) input() SubscriberInput {
	in := SubscriberInput{IMSI: sub.IMSI, MSISDN: append([]string{}, sub.MSISDN...), AMF: sub.AMF,
		IMEISV: ptr(sub.IMEISV), AMBR: ptr(sub.AMBR), AMBRULMbps: sub.AMBRULMbps, AMBRDLMbps: sub.AMBRDLMbps,
		SubscriberStatus: ptr(sub.SubscriberStatus), NetworkAccessMode: ptr(sub.NetworkAccessMode),
		OperatorDeterminedBarring: ptr(sub.OperatorDeterminedBarring), SubscribedRAUTAUTimer: ptr(sub.SubscribedRAUTAUTimer),
		AccessRestrictionData: ptr(sub.AccessRestrictionData)}
	for _, sl := range sub.Slices {
		si := SubscriberSliceInput{SST: sl.SST, SD: sl.SD, Default: sl.Default}
		for _, ss := range sl.Sessions {
			si.Sessions = append(si.Sessions, ss.input())
		}
		in.Slices = append(in.Slices, si)
	}
	return in
}

// input turns a stored session into the input that keeps it as it is.
func (ss SubscriberSession) input() SubscriberSessionInput {
	return SubscriberSessionInput{DNN: ss.DNN, Type: ss.Type, QCI: ss.QCI, ARPPriority: ss.ARPPriority,
		ARPCapability: ss.ARPCapability, ARPVulnerability: ss.ARPVulnerability, AMBR: ptr(ss.AMBR),
		AMBRULMbps: ss.AMBRULMbps, AMBRDLMbps: ss.AMBRDLMbps, StaticIPv4: ss.StaticIPv4,
		StaticIPv6: ptr(ss.StaticIPv6), SMFIPv4: ptr(ss.SMFIPv4), SMFIPv6: ptr(ss.SMFIPv6),
		IPv4FramedRoutes: append([]string{}, ss.IPv4FramedRoutes...), IPv6FramedRoutes: append([]string{}, ss.IPv6FramedRoutes...),
		LBORoamingAllowed: ptr(ss.LBORoamingAllowed), PCCRules: append([]PCCRule{}, ss.PCCRules...)}
}
