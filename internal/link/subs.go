package link

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/paulmataruso/easyopen5gs/internal/audit"
	"github.com/paulmataruso/easyopen5gs/internal/core"
	"github.com/paulmataruso/easyopen5gs/internal/subscribers"
)

// Subscribers is what the link needs of the subscriber store.
type Subscribers interface {
	EnsureIMSAccess(ctx context.Context, imsi string, o subscribers.IMSAccessOptions) subscribers.IMSAccessResult
	List(ctx context.Context, f subscribers.ListFilter, offset, limit int) ([]subscribers.SubscriberSummary, int, error)
	Keys(ctx context.Context, imsi string) (*subscribers.SubscriberKeys, error)
}

func cidrContains(cidr, a string) bool {
	p, err := netip.ParsePrefix(cidr)
	ip, err2 := netip.ParseAddr(a)
	return err == nil && err2 == nil && p.Contains(ip)
}

func validIMSI(s string) bool {
	if len(s) < 6 || len(s) > 15 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func (s *Service) subs() (Subscribers, *Error) {
	if s.d.Subs == nil {
		return nil, &Error{Status: 503, Code: "link.subscribers_unavailable", Detail: "the subscriber store (MongoDB) isn't available", RetryAfter: 30}
	}
	return s.d.Subs, nil
}

// ---------------------------------------------------------------- ims-access

// IMSAccessRequest is the body of POST /link/subscribers/ims-access.
type IMSAccessRequest struct {
	IMSIs []string `json:"imsis" minItems:"1" maxItems:"500" example:"[\"001010000000001\"]" doc:"Subscribers to give IMS access (at most 500)"`
	DNNs  []string `json:"dnns,omitempty" required:"false" example:"[\"ims\",\"xcap\"]" doc:"Narrow the sessions ensured; default: the IMS DNN and, when the core has it, xcap (iPhones open Ut over xcap)"`
}

// IMSAccessResult answers POST /link/subscribers/ims-access.
type IMSAccessResult struct {
	Items           []subscribers.IMSAccessResult `json:"items"`
	Added           int                           `json:"added" doc:"Subscribers with at least one session added"`
	Already         int                           `json:"already"`
	Failed          int                           `json:"failed"`
	RestartRequired bool                          `json:"restart_required" doc:"Subscriber DNN lists changed (now or earlier) and the MME/AMF haven't been restarted since: POST /link/core/restart-mobility"`
	PendingSince    *time.Time                    `json:"pending_since" nullable:"true"`
}

// IMSAccess ensures the ims (and xcap) sessions of every IMSI.
func (s *Service) IMSAccess(ctx context.Context, l *Link, in IMSAccessRequest, actor audit.Actor) (*IMSAccessResult, error) {
	st, e := s.subs()
	if e != nil {
		return nil, e
	}
	if l.Overridden {
		return nil, s.overridden(l)
	}
	if len(in.IMSIs) == 0 || len(in.IMSIs) > 500 {
		return nil, &Error{Status: 422, Code: "link.invalid", Detail: "give 1 to 500 IMSIs", Errors: []FieldError{{Location: "body.imsis", Message: "1-500 IMSIs"}}}
	}
	var ferr []FieldError
	seen := map[string]bool{}
	var imsis []string
	for i, x := range in.IMSIs {
		x = strings.TrimSpace(x)
		if !validIMSI(x) {
			ferr = append(ferr, FieldError{Location: fmt.Sprintf("body.imsis[%d]", i), Message: "6-15 digits", Value: x})
			continue
		}
		if !seen[x] {
			seen[x] = true
			imsis = append(imsis, x)
		}
	}
	plans, err := s.d.Core.Plans(ctx)
	if err != nil {
		return nil, err
	}
	site := plans.Draft
	if plans.Applied != nil {
		site = *plans.Applied
	}
	core.Normalize(&site)
	imsDNN := site.IMS.DNN
	if imsDNN == "" {
		imsDNN = core.DefaultIMSDNN
	}
	var have []string
	for _, d := range site.DNNs {
		have = append(have, d.Name)
	}
	if !slices.ContainsFunc(have, func(n string) bool { return strings.EqualFold(n, imsDNN) }) {
		return nil, errf(409, "link.no_ims_dnn", "the core has no %s DNN yet: apply the link first", imsDNN)
	}
	dnns := []string{imsDNN}
	if slices.ContainsFunc(have, func(n string) bool { return strings.EqualFold(n, core.XCAPDNN) }) {
		dnns = append(dnns, core.XCAPDNN)
	}
	if in.DNNs != nil {
		for i, d := range in.DNNs {
			if !slices.ContainsFunc(dnns, func(n string) bool { return strings.EqualFold(n, d) }) {
				ferr = append(ferr, FieldError{Location: fmt.Sprintf("body.dnns[%d]", i), Message: "one of " + strings.Join(dnns, ", "), Value: d})
			}
		}
		dnns = in.DNNs
	}
	if len(ferr) > 0 {
		return nil, &Error{Status: 422, Code: "link.invalid", Detail: "invalid IMS access request", Errors: ferr}
	}
	intent := l.Applied
	if intent == nil {
		intent = l.Intent
	}
	opts := subscribers.IMSAccessOptions{IMSDNN: imsDNN, DNNs: dnns, VoiceQCI: VoiceQCI(intent)}
	out := &IMSAccessResult{Items: []subscribers.IMSAccessResult{}}
	for _, imsi := range imsis {
		r := st.EnsureIMSAccess(ctx, imsi, opts)
		out.Items = append(out.Items, r)
		switch r.Result {
		case subscribers.IMSAccessAdded:
			out.Added++
		case subscribers.IMSAccessAlready:
			out.Already++
		default:
			out.Failed++
		}
	}
	s.mu.Lock()
	cur, err := s.d.Store.GetLink(ctx, l.ID)
	if err == nil && out.Added > 0 {
		if cur.PendingRestartSince == nil {
			now := s.now()
			cur.PendingRestartSince = &now
		}
		cur.PendingRestartIMSIs += out.Added
		err = s.d.Store.SaveLink(ctx, cur)
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	out.RestartRequired, out.PendingSince = cur.PendingRestartSince != nil, cur.PendingRestartSince
	s.audit(ctx, "link.subscribers.ims_access", requestedBy(l, actor), map[string]any{"imsis": len(imsis), "added": out.Added,
		"already": out.Already, "failed": out.Failed, "dnns": dnns}, nil)
	return out, nil
}

// ---------------------------------------------------------------- restart

// RestartRequest asks for the MME/AMF restart.
type RestartRequest struct {
	Reason            string `json:"reason,omitempty" required:"false" maxLength:"200" example:"12 IMS subscribers provisioned" doc:"Shown in the job's title and the audit log"`
	AcknowledgeImpact string `json:"acknowledge_impact,omitempty" required:"false" enum:",disruptive" example:"disruptive" doc:"Must be disruptive (409 link.impact_not_acknowledged otherwise): every attached phone is detached for seconds and calls in progress drop"`
	Force             bool   `json:"force,omitempty" required:"false" doc:"Restart even when no link subscriber change waits"`
}

// RestartResult answers POST /link/core/restart-mobility.
type RestartResult struct {
	ChangeID  string   `json:"change_id,omitempty" required:"false" example:"lc_01JFX4R2N8"`
	JobID     *uint64  `json:"job_id" nullable:"true" example:"812" doc:"null: nothing was pending (force=false)"`
	Units     []string `json:"units" example:"[\"open5gs-mmed\",\"open5gs-amfd\"]"`
	Impact    string   `json:"impact" enum:"none,disruptive"`
	Coalesced bool     `json:"coalesced" doc:"A restart that started less than 60 s ago is returned instead of a new one"`
	Detail    string   `json:"detail,omitempty" required:"false" example:"nothing pending"`
}

// restartUnits are the units the restart job restarts on this core.
func restartUnits(coreType string) []string {
	var u []string
	if core.Has4G(coreType) {
		u = append(u, "open5gs-mmed")
	}
	if core.Has5G(coreType) {
		u = append(u, "open5gs-amfd")
	}
	return u
}

// RestartMobility restarts the MME and AMF for the link.
func (s *Service) RestartMobility(ctx context.Context, l *Link, in RestartRequest, key string, actor audit.Actor) (*RestartResult, bool, error) {
	res := func(c *ChangeRec, coalesced bool) *RestartResult {
		r := &RestartResult{ChangeID: c.ID, Units: c.Units, Impact: ImpactDisruptive, Coalesced: coalesced}
		if c.JobID != 0 {
			id := c.JobID
			r.JobID = &id
		}
		return r
	}
	if c, ok := s.existingChange(ctx, l, key); ok && c.Kind == KindRestart {
		return res(c, false), false, nil
	}
	if in.AcknowledgeImpact != ImpactDisruptive {
		return nil, false, errf(409, "link.impact_not_acknowledged", "restarting the MME/AMF is disruptive: send acknowledge_impact=disruptive after a person confirmed it")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	l, err := s.d.Store.GetLink(ctx, l.ID)
	if err != nil {
		return nil, false, err
	}
	if l.Overridden {
		return nil, false, s.overridden(l)
	}
	now := s.now()
	// Coalesce with a restart that started less than 60 s ago and runs.
	if list, err := s.d.Store.Changes(ctx, l.ID, 20); err == nil {
		for i := range list {
			c := list[i]
			if c.Kind == KindRestart && c.Status == ChangeRunning && now.Sub(c.CreatedAt) < 60*time.Second {
				return res(&c, true), false, nil
			}
		}
	}
	if l.LastRestartAt != nil {
		if wait := 5*time.Minute - now.Sub(*l.LastRestartAt); wait > 0 {
			secs := int(wait.Seconds()) + 1
			return nil, false, &Error{Status: 429, Code: "link.restart_throttled", RetryAfter: secs,
				Detail: fmt.Sprintf("the MME/AMF restarted less than 5 minutes ago: retry in %d s", secs)}
		}
	}
	if !in.Force && l.PendingRestartSince == nil {
		return &RestartResult{Units: []string{}, Impact: ImpactNone, Detail: "nothing pending"}, true, nil
	}
	plans, err := s.d.Core.Plans(ctx)
	if err != nil {
		return nil, false, err
	}
	if !plans.Deployed || plans.Applied == nil {
		return nil, false, errf(409, "link.core_not_deployed", "the core hasn't been deployed yet")
	}
	if e := s.busy(ctx); e != nil {
		return nil, false, e
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		reason = "EasyIMS link: subscriber changes"
	} else {
		reason = "EasyIMS link: " + reason
	}
	jobID, err := s.d.Core.RestartMobility(ctx, 0, reason)
	if err != nil {
		if strings.Contains(err.Error(), "running") || strings.Contains(err.Error(), "busy") {
			return nil, false, &Error{Status: 409, Code: "link.busy", Detail: err.Error(), RetryAfter: 30}
		}
		return nil, false, err
	}
	c := s.newChange(l, KindRestart, ImpactDisruptive, requestedBy(l, actor))
	c.JobID, c.Status, c.IdempotencyKey, c.Reason, c.Units = jobID, ChangeRunning, key, reason, restartUnits(plans.Applied.CoreType)
	if err := s.d.Store.PutChange(ctx, c); err != nil {
		return nil, false, err
	}
	l.LastRestartAt, l.LastRestartChange = &now, c.ID
	if err := s.d.Store.SaveLink(ctx, l); err != nil {
		return nil, false, err
	}
	s.audit(ctx, "link.restart_mobility", c.RequestedBy, map[string]any{"change_id": c.ID, "job_id": jobID, "reason": reason}, nil)
	if s.d.Jobs != nil {
		s.watch(c.ID, jobID)
	}
	return res(c, false), false, nil
}

// ---------------------------------------------------------------- list, keys

// SubscriberItem is one subscriber in the link's list.
type SubscriberItem struct {
	IMSI    string   `json:"imsi" example:"001010000000001"`
	MSISDN  []string `json:"msisdn" example:"[\"15550100001\"]"`
	DNNs    []string `json:"dnns" example:"[\"internet\",\"ims\"]"`
	KeyType string   `json:"key_type" enum:"opc,op,unknown" example:"opc"`
	Digest  string   `json:"digest" example:"hm1:9f2c..." doc:"HMAC (per-link secret) over IMSI, MSISDN, key hash, AMF and DNNs: changes when the subscriber does, never reveals keys"`
}

// SubscriberPage is a page of GET /link/subscribers.
type SubscriberPage struct {
	Items      []SubscriberItem `json:"items"`
	NextCursor string           `json:"next_cursor" doc:"Pass as cursor for the next page; empty at the end"`
	Total      int              `json:"total" doc:"Subscribers matching dnn (has_msisdn is applied per page)"`
}

// SubscriberQuery filters GET /link/subscribers.
type SubscriberQuery struct {
	DNN       string
	HasMSISDN bool
	Cursor    string
	Limit     int
}

// Subscribers lists the core's subscribers for EasyIMS's import and sync.
func (s *Service) Subscribers(ctx context.Context, l *Link, q SubscriberQuery) (*SubscriberPage, error) {
	st, e := s.subs()
	if e != nil {
		return nil, e
	}
	if q.Limit <= 0 || q.Limit > 500 {
		q.Limit = 500
	}
	offset := 0
	if q.Cursor != "" {
		b, err := base64.RawURLEncoding.DecodeString(q.Cursor)
		n, err2 := strconv.Atoi(strings.TrimPrefix(string(b), "o:"))
		if err != nil || err2 != nil || n < 0 {
			return nil, &Error{Status: 422, Code: "link.invalid", Detail: "bad cursor", Errors: []FieldError{{Location: "query.cursor", Message: "a next_cursor"}}}
		}
		offset = n
	}
	list, total, err := st.List(ctx, subscribers.ListFilter{DNN: q.DNN}, offset, q.Limit)
	if err != nil {
		return nil, &Error{Status: 503, Code: "link.subscribers_unavailable", Detail: err.Error(), RetryAfter: 30}
	}
	out := &SubscriberPage{Items: []SubscriberItem{}, Total: total}
	for _, sub := range list {
		if q.HasMSISDN && len(sub.MSISDN) == 0 {
			continue
		}
		it := SubscriberItem{IMSI: sub.IMSI, MSISDN: sub.MSISDN, DNNs: sub.DNNs, KeyType: "unknown"}
		if it.MSISDN == nil {
			it.MSISDN = []string{}
		}
		if it.DNNs == nil {
			it.DNNs = []string{}
		}
		keyHash, amf := "", ""
		if k, err := st.Keys(ctx, sub.IMSI); err == nil && k != nil {
			switch {
			case k.OPc != "":
				it.KeyType = "opc"
			case k.OP != "":
				it.KeyType = "op"
			}
			h := sha256.Sum256([]byte(k.K + "|" + k.OPc + "|" + k.OP))
			keyHash, amf = hex.EncodeToString(h[:]), k.AMF
		}
		mac := hmac.New(sha256.New, l.DigestKey)
		fmt.Fprintf(mac, "%s\n%s\n%s\n%s\n%s", sub.IMSI, strings.Join(sub.MSISDN, ","), keyHash, amf, strings.Join(sub.DNNs, ","))
		it.Digest = "hm1:" + hex.EncodeToString(mac.Sum(nil))[:32]
		out.Items = append(out.Items, it)
	}
	if offset+len(list) < total {
		out.NextCursor = base64.RawURLEncoding.EncodeToString([]byte("o:" + strconv.Itoa(offset+len(list))))
	}
	return out, nil
}

// KeysRequest asks for SIM keys.
type KeysRequest struct {
	IMSIs []string `json:"imsis" minItems:"1" maxItems:"100" example:"[\"001010000000001\"]" doc:"At most 100 IMSIs; each one is audited"`
}

// KeyItem is one subscriber's keys.
type KeyItem struct {
	IMSI string `json:"imsi" example:"001010000000001"`
	K    string `json:"k" example:"465B5CE8B199B49FAA5F0A2EE238A6BC"`
	OPc  string `json:"opc" example:"E8ED289DEBA952E4283B54E88E6183CA"`
	OP   string `json:"op" example:""`
	AMF  string `json:"amf" example:"8000"`
}

// KeysResult answers POST /link/subscribers/keys.
type KeysResult struct {
	Items   []KeyItem `json:"items"`
	Missing []string  `json:"missing" doc:"IMSIs the core doesn't have"`
}

// Keys returns SIM keys for EasyIMS's HSS import (audited per IMSI).
func (s *Service) Keys(ctx context.Context, l *Link, in KeysRequest, actor audit.Actor) (*KeysResult, error) {
	st, e := s.subs()
	if e != nil {
		return nil, e
	}
	if len(in.IMSIs) == 0 || len(in.IMSIs) > 100 {
		return nil, &Error{Status: 422, Code: "link.invalid", Detail: "give 1 to 100 IMSIs", Errors: []FieldError{{Location: "body.imsis", Message: "1-100 IMSIs"}}}
	}
	out := &KeysResult{Items: []KeyItem{}, Missing: []string{}}
	for i, imsi := range in.IMSIs {
		if !validIMSI(imsi) {
			return nil, &Error{Status: 422, Code: "link.invalid", Detail: "invalid IMSI", Errors: []FieldError{{Location: fmt.Sprintf("body.imsis[%d]", i), Message: "6-15 digits", Value: imsi}}}
		}
		k, err := st.Keys(ctx, imsi)
		if err != nil || k == nil {
			if err != nil && !strings.Contains(strings.ToLower(err.Error()), "not found") && !strings.Contains(err.Error(), "no such") {
				return nil, &Error{Status: 503, Code: "link.subscribers_unavailable", Detail: err.Error(), RetryAfter: 30}
			}
			out.Missing = append(out.Missing, imsi)
			continue
		}
		out.Items = append(out.Items, KeyItem{IMSI: imsi, K: k.K, OPc: k.OPc, OP: k.OP, AMF: k.AMF})
		s.audit(ctx, "link.subscribers.keys", requestedBy(l, actor), map[string]any{"imsi": imsi}, nil)
	}
	return out, nil
}
