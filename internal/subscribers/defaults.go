package subscribers

import (
	"context"
	"strings"
)

// Session defaults by DNN purpose. The core plan says what each DNN is for
// (core.DNN.Purpose): a session on the IMS DNN carries IMS signalling and
// defaults to QCI/5QI 5 with ARP priority 1 (TS 23.203 table 6.1.7: IMS
// signalling), a 10 Mbit/s session AMBR, pre-emption off both ways. Every
// other DNN keeps the Open5GS defaults (QCI 9, ARP 8, the UE's 1 Gbit/s).
// The web form, the API and the CSV import all get these from here: the
// form reads them from GET /subscribers/session-defaults.

// DNN purposes (core.DNNPurposeIMS / DNNPurposeUt; repeated here so the
// subscriber store needs no core import).
const (
	PurposeData = ""
	PurposeIMS  = "ims"
	PurposeUt   = "ut"
	// PurposeWifi is the trusted Wi-Fi (TWAG, S2a) data network: plain data
	// defaults (QCI 9, ARP 8), a data network of its own.
	PurposeWifi = "wifi"
)

// IMS signalling session defaults.
const (
	IMSQCI         = 5
	IMSARP         = 1
	IMSSessionMbps = 10
)

// SessionDefaults is what a new session on a DNN of purpose gets for the
// fields the input leaves out: QCI, ARP and the session AMBR. Type 3
// (IPv4v6) and pre-emption capability/vulnerability 1 (disabled) are the
// same for every purpose.
func SessionDefaults(purpose string) SubscriberSessionInput {
	d := SubscriberSessionInput{Type: SessionIPv4v6, QCI: DefaultQCI, ARPPriority: DefaultARP,
		ARPCapability: PreEmptionDisabled, ARPVulnerability: PreEmptionDisabled,
		AMBR: ptr(mbpsAMBR(DefaultAMBRMbps, DefaultAMBRMbps)), AMBRULMbps: DefaultAMBRMbps, AMBRDLMbps: DefaultAMBRMbps}
	if purpose == PurposeIMS {
		d.QCI, d.ARPPriority = IMSQCI, IMSARP
		d.AMBR = ptr(mbpsAMBR(IMSSessionMbps, IMSSessionMbps))
		d.AMBRULMbps, d.AMBRDLMbps = IMSSessionMbps, IMSSessionMbps
	}
	return d
}

// SetDNNPurposes sets where the store learns each DNN's purpose (the core
// plan): DNN name -> "", "ims" or "ut". Without it, or for a DNN the map
// doesn't name, a DNN called "ims" is the IMS one.
func (s *Store) SetDNNPurposes(fn func(ctx context.Context) map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.purposes = fn
}

// Purposes returns the DNN purposes the store applies (empty without a
// hook).
func (s *Store) Purposes(ctx context.Context) map[string]string {
	if s.purposes == nil {
		return map[string]string{}
	}
	m := s.purposes(ctx)
	if m == nil {
		m = map[string]string{}
	}
	return m
}

// PurposeOf is the purpose of dnn in purposes (case-insensitive), with the
// "ims" name fallback.
func PurposeOf(purposes map[string]string, dnn string) string {
	for n, p := range purposes {
		if strings.EqualFold(n, dnn) {
			return p
		}
	}
	if strings.EqualFold(dnn, "ims") {
		return PurposeIMS
	}
	return PurposeData
}

// applySessionDefaults fills the purpose defaults into the fields a
// session input left at zero (before normalize fills the generic ones).
// Only IMS sessions differ from the generic defaults.
func (s *Store) applySessionDefaults(ctx context.Context, in *SubscriberInput) {
	var purposes map[string]string
	for i := range in.Slices {
		for j := range in.Slices[i].Sessions {
			ss := &in.Slices[i].Sessions[j]
			if purposes == nil {
				purposes = s.Purposes(ctx)
			}
			fillSession(ss, SessionDefaults(PurposeOf(purposes, strings.TrimSpace(ss.DNN))))
		}
	}
}

// fillSession copies d's QCI, ARP priority and AMBR into the fields ss
// left out. Pre-emption capability and vulnerability are the same for
// every purpose; 0 keeps the stored value (new: 1), as before.
func fillSession(ss *SubscriberSessionInput, d SubscriberSessionInput) {
	if ss.QCI == 0 {
		ss.QCI = d.QCI
	}
	if ss.ARPPriority == 0 {
		ss.ARPPriority = d.ARPPriority
	}
	if ss.AMBR == nil && ss.AMBRULMbps == 0 && ss.AMBRDLMbps == 0 {
		a := *d.AMBR
		ss.AMBR = &a
	}
}
