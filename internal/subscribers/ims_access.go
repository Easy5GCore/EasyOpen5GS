package subscribers

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
)

// IMS access: EasyIMS (through the core link) gives the subscribers it
// provisions the sessions IMS needs on this core: the IMS DNN (signalling,
// QCI/5QI 5, ARP 1, with the voice PCC templates) and, when the core has
// it, xcap (Ut for supplementary services; iPhones open it). Existing
// sessions are never changed.

// IMSAccessOptions says which sessions EnsureIMSAccess ensures.
type IMSAccessOptions struct {
	// IMSDNN is the IMS signalling DNN among DNNs: its session gets the IMS
	// defaults and one PCC template per VoiceQCI.
	IMSDNN string
	// DNNs are the sessions to ensure, e.g. ["ims", "xcap"].
	DNNs []string
	// VoiceQCI are the QCIs of the PCC templates on the IMS session
	// (1 voice, 2 video), without flows: the PCRF/PCF fills them from Rx/N5.
	VoiceQCI []int
}

// IMSAccessResult is what EnsureIMSAccess did for one subscriber.
type IMSAccessResult struct {
	IMSI      string   `json:"imsi" doc:"The subscriber" example:"001010000000001"`
	Result    string   `json:"result" enum:"added,already,failed" doc:"added: at least one session was added; already: every session was there (nothing changed); failed: see detail" example:"added"`
	DNNsAdded []string `json:"dnns_added" doc:"The DNNs whose sessions were added" example:"[\"ims\",\"xcap\"]"`
	Detail    string   `json:"detail" doc:"Why it failed, or what was added" example:"added ims (QCI 5, ARP 1, PCC QCI 1) and xcap"`
}

// IMS access results.
const (
	IMSAccessAdded   = "added"
	IMSAccessAlready = "already"
	IMSAccessFailed  = "failed"
)

// voicePCC is the PCC template of a voice (QCI 1) or video (QCI 2) bearer
// on the IMS session, as the web form's defaults: ARP 2, may pre-empt, not
// pre-emptable; MBR = GBR = 128 Kbps (voice) or 1024 Kbps (video); no
// flows (the PCRF/PCF installs them from the P-CSCF's Rx/N5 request).
func voicePCC(qci int) PCCRule {
	kbps := 128
	if qci == 2 {
		kbps = 1024
	}
	r := Bitrate{Value: kbps, Unit: unitKbps}
	return PCCRule{Flows: []PCCFlow{}, QCI: qci, ARPPriority: 2, ARPCapability: PreEmptionEnabled, ARPVulnerability: PreEmptionDisabled,
		MBR: AMBR{Uplink: r, Downlink: r}, GBR: AMBR{Uplink: r, Downlink: r}}
}

// EnsureIMSAccess adds the sessions of o.DNNs the subscriber lacks (in any
// slice) to its default slice (the first when none is default), through
// the same validation and write as Update. It never creates a slice and
// never changes an existing session.
func (s *Store) EnsureIMSAccess(ctx context.Context, imsi string, o IMSAccessOptions) IMSAccessResult {
	res := IMSAccessResult{IMSI: imsi, DNNsAdded: []string{}}
	fail := func(detail string) IMSAccessResult {
		res.Result, res.Detail, res.DNNsAdded = IMSAccessFailed, detail, []string{}
		return res
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, base, err := s.raw(ctx, imsi)
	switch {
	case errors.Is(err, ErrNotFound):
		return fail("not on this core")
	case errors.Is(err, ErrUnavailable):
		return fail("the subscriber store (MongoDB) is not reachable")
	case err != nil:
		return fail("the subscriber could not be read: " + err.Error())
	}
	sub := fromDoc(base)
	in := sub.input()
	if len(in.Slices) == 0 {
		return fail("the subscriber has no slice to add the sessions to")
	}
	target := 0
	for i, sl := range in.Slices {
		if sl.Default {
			target = i
			break
		}
	}
	has := func(dnn string) bool {
		for _, sl := range in.Slices {
			if slices.ContainsFunc(sl.Sessions, func(ss SubscriberSessionInput) bool { return strings.EqualFold(ss.DNN, dnn) }) {
				return true
			}
		}
		return false
	}
	purposes := s.Purposes(ctx)
	var added []string
	var what []string
	for _, dnn := range o.DNNs {
		dnn = strings.TrimSpace(dnn)
		if dnn == "" || has(dnn) || slices.ContainsFunc(added, func(a string) bool { return strings.EqualFold(a, dnn) }) {
			continue
		}
		sl := &in.Slices[target]
		if len(sl.Sessions) >= MaxSessions {
			return fail("the default slice already has " + strconv.Itoa(MaxSessions) + " sessions (the Open5GS limit): " + dnn + " was not added")
		}
		var ss SubscriberSessionInput
		if strings.EqualFold(dnn, o.IMSDNN) {
			ss = SessionDefaults(PurposeIMS)
			for _, q := range o.VoiceQCI {
				if q > 0 && !slices.ContainsFunc(ss.PCCRules, func(r PCCRule) bool { return r.QCI == q }) {
					ss.PCCRules = append(ss.PCCRules, voicePCC(q))
				}
			}
			d := dnn + " (QCI " + strconv.Itoa(ss.QCI) + ", ARP " + strconv.Itoa(ss.ARPPriority)
			for _, r := range ss.PCCRules {
				d += ", PCC QCI " + strconv.Itoa(r.QCI)
			}
			what = append(what, d+")")
		} else {
			ss = SessionDefaults(PurposeOf(purposes, dnn))
			what = append(what, dnn+" (QCI "+strconv.Itoa(ss.QCI)+", ARP "+strconv.Itoa(ss.ARPPriority)+")")
		}
		ss.DNN = dnn
		sl.Sessions = append(sl.Sessions, ss)
		added = append(added, dnn)
	}
	if len(added) == 0 {
		res.Result, res.Detail = IMSAccessAlready, "every session was already there"
		return res
	}
	if _, err := s.update(ctx, imsi, in); err != nil {
		var v ValidationError
		if errors.As(err, &v) {
			return fail("refused: " + v.Error())
		}
		if errors.Is(err, ErrUnavailable) {
			return fail("the subscriber store (MongoDB) is not reachable")
		}
		return fail("the subscriber could not be written: " + err.Error())
	}
	res.Result, res.DNNsAdded, res.Detail = IMSAccessAdded, added, "added "+strings.Join(what, " and ")
	return res
}
