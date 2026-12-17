package subscribers

import (
	"math"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Open5GS AMBR units (lib/core/ogs-3gpp-types.h, the WebUI's unit list).
const (
	unitBps  = 0
	unitKbps = 1
	unitMbps = 2
	unitGbps = 3
	unitTbps = 4
)

// initialSQN is the SQN of a new subscriber.
const initialSQN int64 = 1

// get returns the value of key in d.
func get(d bson.D, key string) (any, bool) {
	for _, e := range d {
		if e.Key == key {
			return e.Value, true
		}
	}
	return nil, false
}

// set replaces key's value in place, or appends it.
func set(d bson.D, key string, v any) bson.D {
	for i := range d {
		if d[i].Key == key {
			d[i].Value = v
			return d
		}
	}
	return append(d, bson.E{Key: key, Value: v})
}

// setDefault sets key only when d lacks it.
func setDefault(d bson.D, key string, v any) bson.D {
	if _, ok := get(d, key); ok {
		return d
	}
	return append(d, bson.E{Key: key, Value: v})
}

func del(d bson.D, key string) bson.D {
	out := d[:0]
	for _, e := range d {
		if e.Key != key {
			out = append(out, e)
		}
	}
	return out
}

// sub returns d[key] as a document (a copy of its element list; nil when
// absent or not a document).
func sub(d bson.D, key string) bson.D {
	v, _ := get(d, key)
	return asDoc(v)
}

func asDoc(v any) bson.D {
	switch t := v.(type) {
	case bson.D:
		return append(bson.D{}, t...)
	case bson.M:
		out := bson.D{}
		for k, x := range t {
			out = append(out, bson.E{Key: k, Value: x})
		}
		return out
	}
	return nil
}

func asArray(v any) bson.A {
	switch t := v.(type) {
	case bson.A:
		return t
	case []any:
		return bson.A(t)
	}
	return nil
}

func str(d bson.D, key string) string {
	v, _ := get(d, key)
	s, _ := v.(string)
	return s
}

// num reads any BSON number (the WebUI writes int32, other tools doubles
// or int64).
func num(d bson.D, key string) (float64, bool) {
	v, _ := get(d, key)
	switch t := v.(type) {
	case int32:
		return float64(t), true
	case int64:
		return float64(t), true
	case float64:
		return t, true
	case int:
		return float64(t), true
	}
	return 0, false
}

func intOr(d bson.D, key string, def int) int {
	if f, ok := num(d, key); ok {
		return int(f)
	}
	return def
}

func boolOf(d bson.D, key string) bool {
	v, _ := get(d, key)
	b, _ := v.(bool)
	return b
}

// firstString reads a string field the WebUI stores as an array of
// strings and Open5GS's HSS/UDM as a string (imeisv, mme_host...).
func firstString(d bson.D, key string) string {
	v, _ := get(d, key)
	switch t := v.(type) {
	case string:
		return t
	case bson.A:
		for _, x := range t {
			if s, ok := x.(string); ok {
				return s
			}
		}
	}
	return ""
}

func firstBool(d bson.D, key string) bool {
	v, _ := get(d, key)
	switch t := v.(type) {
	case bool:
		return t
	case bson.A:
		for _, x := range t {
			if b, ok := x.(bool); ok {
				return b
			}
		}
	}
	return false
}

func int64Of(d bson.D, key string) (int64, bool) {
	v, _ := get(d, key)
	switch t := v.(type) {
	case int64:
		return t, true
	case int32:
		return int64(t), true
	case float64:
		return int64(t), true
	case int:
		return int64(t), true
	}
	return 0, false
}

func strList(v any) []string {
	out := []string{}
	for _, x := range asArray(v) {
		if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

// readRate reads an Open5GS bit rate {value, unit}. A fractional value
// (another tool wrote a double) moves to a smaller unit until it is whole.
func readRate(d bson.D) Bitrate {
	v, ok := num(d, "value")
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
		return Bitrate{Unit: unitMbps}
	}
	u := intOr(d, "unit", unitBps)
	if u < unitBps || u > unitTbps {
		u = unitBps
	}
	for u > unitBps && v != math.Trunc(v) {
		v *= 1000
		u--
	}
	return Bitrate{Value: int(math.Round(v)), Unit: u}
}

func readAMBR(d bson.D) AMBR {
	return AMBR{Uplink: readRate(sub(d, "uplink")), Downlink: readRate(sub(d, "downlink"))}
}

// rateDoc is a bit rate as Open5GS reads it: int32 value and unit.
func rateDoc(b Bitrate) bson.D {
	return bson.D{{Key: "value", Value: int32(b.Value)}, {Key: "unit", Value: int32(b.Unit)}}
}

func ambrDoc(a AMBR) bson.D {
	return bson.D{{Key: "downlink", Value: rateDoc(a.Downlink)}, {Key: "uplink", Value: rateDoc(a.Uplink)}}
}

// rateMbps reads an Open5GS bitrate in Mbit/s (0 when absent).
func rateMbps(d bson.D) float64 {
	if _, ok := num(d, "value"); !ok {
		return 0
	}
	return readRate(d).Mbps()
}

// readARP reads qos.arp into priority, capability, vulnerability.
func readARP(qos bson.D) (int, int, int) {
	arp := sub(qos, "arp")
	return intOr(arp, "priority_level", 0), intOr(arp, "pre_emption_capability", 0), intOr(arp, "pre_emption_vulnerability", 0)
}

func readPCC(v any) []PCCRule {
	out := []PCCRule{}
	for _, x := range asArray(v) {
		rd := asDoc(x)
		if rd == nil {
			continue
		}
		qos := sub(rd, "qos")
		r := PCCRule{Flows: []PCCFlow{}, QCI: intOr(qos, "index", 0), MBR: readAMBR(sub(qos, "mbr")), GBR: readAMBR(sub(qos, "gbr"))}
		r.ARPPriority, r.ARPCapability, r.ARPVulnerability = readARP(qos)
		if sub(qos, "mbr") == nil {
			r.MBR = AMBR{}
		}
		if sub(qos, "gbr") == nil {
			r.GBR = AMBR{}
		}
		for _, y := range asArray(mustGet(rd, "flow")) {
			fd := asDoc(y)
			if fd == nil {
				continue
			}
			r.Flows = append(r.Flows, PCCFlow{Direction: intOr(fd, "direction", 0), Description: str(fd, "description")})
		}
		out = append(out, r)
	}
	return out
}

func readSession(ss bson.D) SubscriberSession {
	qos := sub(ss, "qos")
	ue, smf := sub(ss, "ue"), sub(ss, "smf")
	s := SubscriberSession{
		DNN: str(ss, "name"), Type: intOr(ss, "type", SessionIPv4v6), QCI: intOr(qos, "index", 0),
		AMBR: readAMBR(sub(ss, "ambr")), StaticIPv4: str(ue, "ipv4"), StaticIPv6: str(ue, "ipv6"),
		SMFIPv4: str(smf, "ipv4"), SMFIPv6: str(smf, "ipv6"),
		IPv4FramedRoutes: strList(mustGet(ss, "ipv4_framed_routes")), IPv6FramedRoutes: strList(mustGet(ss, "ipv6_framed_routes")),
		LBORoamingAllowed: boolOf(ss, "lbo_roaming_allowed"), PCCRules: readPCC(mustGet(ss, "pcc_rule")),
	}
	s.ARPPriority, s.ARPCapability, s.ARPVulnerability = readARP(qos)
	s.AMBRULMbps, s.AMBRDLMbps = rateMbps(sub(sub(ss, "ambr"), "uplink")), rateMbps(sub(sub(ss, "ambr"), "downlink"))
	return s
}

// fromDoc reads a subscriber document, keys included (callers mask them).
// Fields the document lacks read as the value an update would write.
func fromDoc(d bson.D) Subscriber {
	s := Subscriber{IMSI: str(d, "imsi"), MSISDN: strList(mustGet(d, "msisdn")), IMEISV: firstString(d, "imeisv"),
		Slices: []SubscriberSlice{}}
	sec := sub(d, "security")
	s.K, s.OPc, s.OP, s.AMF = str(sec, "k"), str(sec, "opc"), str(sec, "op"), str(sec, "amf")
	s.SQN, _ = int64Of(sec, "sqn")
	s.HasK, s.HasOPc, s.HasOP = s.K != "", s.OPc != "", s.OP != ""
	ambr := sub(d, "ambr")
	s.AMBR = readAMBR(ambr)
	s.AMBRULMbps, s.AMBRDLMbps = rateMbps(sub(ambr, "uplink")), rateMbps(sub(ambr, "downlink"))
	s.SubscriberStatus = intOr(d, "subscriber_status", StatusServiceGranted)
	s.NetworkAccessMode = intOr(d, "network_access_mode", AccessModePacketAndCircuit)
	s.OperatorDeterminedBarring = intOr(d, "operator_determined_barring", 0)
	s.SubscribedRAUTAUTimer = intOr(d, "subscribed_rau_tau_timer", DefaultRAUTAUTimer)
	s.AccessRestrictionData = intOr(d, "access_restriction_data", DefaultAccessRestriction)
	s.MMEHost, s.MMERealm, s.PurgeFlag = firstString(d, "mme_host"), firstString(d, "mme_realm"), firstBool(d, "purge_flag")
	if us, ok := int64Of(d, "mme_timestamp"); ok && us > 0 {
		s.MMESeen = time.UnixMicro(us).UTC().Format(time.RFC3339)
	}
	for _, x := range asArray(mustGet(d, "slice")) {
		sd := asDoc(x)
		if sd == nil {
			continue
		}
		sl := SubscriberSlice{SST: intOr(sd, "sst", 0), SD: str(sd, "sd"), Default: boolOf(sd, "default_indicator"),
			Sessions: []SubscriberSession{}}
		for _, y := range asArray(mustGet(sd, "session")) {
			if ss := asDoc(y); ss != nil {
				sl.Sessions = append(sl.Sessions, readSession(ss))
			}
		}
		s.Slices = append(s.Slices, sl)
	}
	return s
}

func mustGet(d bson.D, key string) any {
	v, _ := get(d, key)
	return v
}

// summary is the list view of a document.
func summary(d bson.D) SubscriberSummary {
	s := fromDoc(d)
	out := SubscriberSummary{IMSI: s.IMSI, MSISDN: s.MSISDN, IMEISV: s.IMEISV, DNNs: []string{}, Slices: []string{},
		StaticIPs: []string{}, AMBR: s.AMBR, AMBRULMbps: s.AMBRULMbps, AMBRDLMbps: s.AMBRDLMbps,
		SubscriberStatus: s.SubscriberStatus, OperatorDeterminedBarring: s.OperatorDeterminedBarring,
		NetworkAccessMode: s.NetworkAccessMode}
	seen := map[string]bool{}
	for _, sl := range s.Slices {
		out.Slices = append(out.Slices, sliceKey(sl.SST, sl.SD))
		for _, ss := range sl.Sessions {
			out.Sessions++
			if ss.DNN != "" && !seen[ss.DNN] {
				seen[ss.DNN] = true
				out.DNNs = append(out.DNNs, ss.DNN)
			}
			for _, a := range []string{ss.StaticIPv4, ss.StaticIPv6} {
				if a != "" {
					out.StaticIPs = append(out.StaticIPs, a)
				}
			}
		}
	}
	return out
}

// newDoc is the skeleton of a new subscriber, in the WebUI's field order.
func newDoc(imsi string) bson.D {
	return bson.D{
		{Key: "schema_version", Value: int32(1)},
		{Key: "imsi", Value: imsi},
		{Key: "msisdn", Value: bson.A{}},
		{Key: "security", Value: bson.D{}},
		{Key: "ambr", Value: bson.D{}},
		{Key: "slice", Value: bson.A{}},
		{Key: "access_restriction_data", Value: int32(DefaultAccessRestriction)},
		{Key: "subscriber_status", Value: int32(StatusServiceGranted)},
		{Key: "operator_determined_barring", Value: int32(0)},
		{Key: "network_access_mode", Value: int32(AccessModePacketAndCircuit)},
		{Key: "subscribed_rau_tau_timer", Value: int32(DefaultRAUTAUTimer)},
		{Key: "__v", Value: int32(0)},
	}
}

// setInt sets key to *p when given.
func setInt(d bson.D, key string, p *int) bson.D {
	if p == nil {
		return d
	}
	return set(d, key, int32(*p))
}

// setAddr sets sub-document field key of d[parent] to *p when given: an
// empty value removes it, and an emptied sub-document goes away.
func setAddr(d bson.D, parent, key string, p *string) bson.D {
	if p == nil {
		return d
	}
	sd := sub(d, parent)
	if *p != "" {
		if sd == nil {
			sd = bson.D{}
		}
		return set(d, parent, set(sd, key, *p))
	}
	if sd == nil {
		return d
	}
	if sd = del(sd, key); len(sd) == 0 {
		return del(d, parent)
	}
	return set(d, parent, sd)
}

// setList sets key to the list when given; an empty list removes it.
func setList(d bson.D, key string, l []string) bson.D {
	if l == nil {
		return d
	}
	if len(l) == 0 {
		return del(d, key)
	}
	a := bson.A{}
	for _, x := range l {
		a = append(a, x)
	}
	return set(d, key, a)
}

// apply writes a normalized, validated input into base (an existing
// document, or newDoc). Fields the input doesn't describe are kept,
// including unknown fields of slices and sessions matched by SST/SD and by
// DNN, and of PCC rules and flows matched by position. in.OP must already
// be folded into in.OPc.
func apply(base bson.D, in SubscriberInput) bson.D {
	d := append(bson.D{}, base...)
	d = set(d, "imsi", in.IMSI)
	ms := bson.A{}
	for _, m := range in.MSISDN {
		ms = append(ms, m)
	}
	d = set(d, "msisdn", ms)
	if in.IMEISV != nil && *in.IMEISV != firstString(d, "imeisv") {
		if *in.IMEISV == "" {
			d = del(d, "imeisv")
		} else {
			d = set(d, "imeisv", *in.IMEISV)
		}
	}

	sec := sub(d, "security")
	if sec == nil {
		sec = bson.D{}
	}
	if in.K != "" {
		sec = set(sec, "k", in.K)
	}
	if in.OPc != "" {
		sec = set(sec, "opc", in.OPc)
		sec = set(sec, "op", nil)
	}
	switch {
	case in.AMF != "":
		sec = set(sec, "amf", in.AMF)
	case str(sec, "amf") == "":
		sec = set(sec, "amf", DefaultAMF)
	}
	if in.SQN != nil {
		sec = set(sec, "sqn", *in.SQN)
	} else if _, ok := num(sec, "sqn"); !ok {
		sec = set(sec, "sqn", initialSQN)
	}
	d = set(d, "security", sec)
	d = set(d, "ambr", ambrDoc(*in.AMBR))

	old := map[string]bson.D{}
	for _, x := range asArray(mustGet(d, "slice")) {
		if sd := asDoc(x); sd != nil {
			old[sliceKey(intOr(sd, "sst", 0), str(sd, "sd"))] = sd
		}
	}
	slices := bson.A{}
	for _, sl := range in.Slices {
		sd := old[sliceKey(sl.SST, sl.SD)]
		if sd == nil {
			sd = bson.D{}
		}
		oldSess := map[string]bson.D{}
		for _, y := range asArray(mustGet(sd, "session")) {
			if ss := asDoc(y); ss != nil {
				oldSess[str(ss, "name")] = ss
			}
		}
		sd = set(sd, "sst", int32(sl.SST))
		if sl.SD != "" {
			sd = set(sd, "sd", sl.SD)
		} else {
			sd = del(sd, "sd")
		}
		sd = set(sd, "default_indicator", sl.Default)
		sess := bson.A{}
		for _, s := range sl.Sessions {
			sess = append(sess, sessionDoc(oldSess[s.DNN], s))
		}
		sd = set(sd, "session", sess)
		slices = append(slices, sd)
	}
	d = set(d, "slice", slices)

	d = setInt(d, "access_restriction_data", in.AccessRestrictionData)
	d = setInt(d, "subscriber_status", in.SubscriberStatus)
	d = setInt(d, "operator_determined_barring", in.OperatorDeterminedBarring)
	d = setInt(d, "network_access_mode", in.NetworkAccessMode)
	d = setInt(d, "subscribed_rau_tau_timer", in.SubscribedRAUTAUTimer)
	d = setDefault(d, "access_restriction_data", int32(DefaultAccessRestriction))
	d = setDefault(d, "subscriber_status", int32(StatusServiceGranted))
	d = setDefault(d, "operator_determined_barring", int32(0))
	d = setDefault(d, "network_access_mode", int32(AccessModePacketAndCircuit))
	d = setDefault(d, "subscribed_rau_tau_timer", int32(DefaultRAUTAUTimer))
	d = setDefault(d, "schema_version", int32(1))
	d = setDefault(d, "__v", int32(0))
	return d
}

// arpDoc writes ARP values over prev: 0 keeps the stored value, and a
// missing capability/vulnerability becomes "disabled" when def is set.
func arpDoc(prev bson.D, prio, capab, vuln int, def bool) bson.D {
	arp := append(bson.D{}, prev...)
	if prio > 0 {
		arp = set(arp, "priority_level", int32(prio))
	}
	if capab > 0 {
		arp = set(arp, "pre_emption_capability", int32(capab))
	}
	if vuln > 0 {
		arp = set(arp, "pre_emption_vulnerability", int32(vuln))
	}
	if def {
		arp = setDefault(arp, "pre_emption_capability", int32(PreEmptionDisabled))
		arp = setDefault(arp, "pre_emption_vulnerability", int32(PreEmptionDisabled))
	}
	return arp
}

// sessionDoc writes a session over its previous document (nil if new).
func sessionDoc(prev bson.D, s SubscriberSessionInput) bson.D {
	ss := append(bson.D{}, prev...)
	ss = set(ss, "name", s.DNN)
	if s.Type > 0 {
		ss = set(ss, "type", int32(s.Type))
	} else if _, ok := num(ss, "type"); !ok {
		ss = set(ss, "type", int32(SessionIPv4v6))
	}
	qos := sub(ss, "qos")
	if qos == nil {
		qos = bson.D{}
	}
	qos = set(qos, "index", int32(s.QCI))
	qos = set(qos, "arp", arpDoc(sub(qos, "arp"), s.ARPPriority, s.ARPCapability, s.ARPVulnerability, true))
	ss = set(ss, "qos", qos)
	ss = set(ss, "ambr", ambrDoc(*s.AMBR))
	ss = setAddr(ss, "ue", "ipv4", &s.StaticIPv4)
	ss = setAddr(ss, "ue", "ipv6", s.StaticIPv6)
	ss = setAddr(ss, "smf", "ipv4", s.SMFIPv4)
	ss = setAddr(ss, "smf", "ipv6", s.SMFIPv6)
	ss = setList(ss, "ipv4_framed_routes", s.IPv4FramedRoutes)
	ss = setList(ss, "ipv6_framed_routes", s.IPv6FramedRoutes)
	if p := s.LBORoamingAllowed; p != nil {
		if _, had := get(ss, "lbo_roaming_allowed"); *p || had {
			ss = set(ss, "lbo_roaming_allowed", *p)
		}
	}
	if s.PCCRules != nil {
		oldRules := asArray(mustGet(ss, "pcc_rule"))
		rules := bson.A{}
		for i, r := range s.PCCRules {
			var prevRule bson.D
			if i < len(oldRules) {
				prevRule = asDoc(oldRules[i])
			}
			rules = append(rules, pccDoc(prevRule, r))
		}
		ss = set(ss, "pcc_rule", rules)
	} else if _, ok := get(ss, "pcc_rule"); !ok {
		ss = set(ss, "pcc_rule", bson.A{})
	}
	return ss
}

// pccDoc writes a PCC rule over its previous document (nil if new); flows
// are matched by position.
func pccDoc(prev bson.D, r PCCRule) bson.D {
	rd := append(bson.D{}, prev...)
	oldFlows := asArray(mustGet(rd, "flow"))
	flows := bson.A{}
	for i, f := range r.Flows {
		var fd bson.D
		if i < len(oldFlows) {
			fd = asDoc(oldFlows[i])
		}
		fd = append(bson.D{}, fd...)
		fd = set(fd, "direction", int32(f.Direction))
		fd = set(fd, "description", f.Description)
		flows = append(flows, fd)
	}
	rd = set(rd, "flow", flows)
	qos := sub(rd, "qos")
	if qos == nil {
		qos = bson.D{}
	}
	if r.QCI > 0 {
		qos = set(qos, "index", int32(r.QCI))
	}
	if arp := arpDoc(sub(qos, "arp"), r.ARPPriority, r.ARPCapability, r.ARPVulnerability, false); len(arp) > 0 {
		qos = set(qos, "arp", arp)
	}
	for _, x := range []struct {
		key string
		a   AMBR
	}{{"mbr", r.MBR}, {"gbr", r.GBR}} {
		if x.a.zero() {
			qos = del(qos, x.key)
		} else {
			qos = set(qos, x.key, ambrDoc(x.a))
		}
	}
	return set(rd, "qos", qos)
}
