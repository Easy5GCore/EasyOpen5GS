package core

import (
	"fmt"
	"strings"
)

// Additional PLMNs (identity.extra_plmns). The core serves them next to the
// primary PLMN on the same network functions, user plane, UE pools and
// slices. What EasyCore-gOpen5GS needs for each PLMN, read from its sources:
//
//   - MME (src/mme/mme-context.c): one gummei entry whose plmn_id lists every
//     PLMN (the MME has one identity, MMEGI and MMEC, for all of them) and
//     a tai entry per PLMN (a tai entry holds one PLMN). The GUTI carries
//     the PLMN of the phone's cell when the gummei lists it (EasyCore-gOpen5GS
//     mme_ue_guti_plmn_id). The MME sends S6a to its own realm, so the local HSS
//     answers any IMSI (no hss_map), and the HSS derives KASME from the
//     Visited-PLMN-Id the MME sends: the PLMN of the phone's cell (EPS AKA
//     works for any served PLMN).
//   - AMF (src/amf/context.c): a guami entry (the same AMF ID), a tai entry
//     and a plmn_support entry (the same slices). The serving network name
//     of 5G AKA comes from the phone's TAI, and the 5G-GUTI from the guami
//     of that TAI's PLMN (EasyCore-gOpen5GS amf_find_served_guami_by_plmn_id).
//   - NRF (lib/app/ogs-config.c, lib/sbi/nnrf-handler.c): a serving entry.
//     Every NF learns the serving PLMNs from the NRF when it registers, and
//     the AMF, SMF, PCF and SCP treat a SUPI outside them as roaming (the
//     AMF then looks for the AUSF and UDM in the home PLMN): 5G SIMs of a
//     PLMN missing there cannot register.
//
// No other NF configuration depends on the PLMN (the UDR ignores the
// serving PLMN; the SMF has no smf.info TAI filter).
//
// IMS on an additional PLMN (ims, with the IMS DNN and xcap among its
// dnns) needs no NF configuration of its own either: EasyIMS serves the
// PLMN's IMS home domain (ims.mnc<MNC>.mcc<MCC>.3gppnetwork.org) as an
// additional home domain, and the core only takes that domain's DNS zones
// from it (link.ExtraIMSZones). From the EasyCore-gOpen5GS sources:
//
//   - SMF (src/smf/context.c, smf_pco_build): one P-CSCF list for every
//     session; a phone gets it when its PCO asks for a P-CSCF, whatever its
//     PLMN or DNN.
//   - PCRF (src/pcrf/pcrf-rx-path.c): an Rx AAR finds its Gx session by the
//     phone's address; the P-CSCF and its Rx realm are the same for every
//     home domain. The PCF (N5) likewise finds the session by address.
//   - MME and AMF (src/mme/emm-build.c, src/amf/gmm-build.c): "IMS voice
//     over PS session supported" goes to every phone unless no_ims is set,
//     which the core never sets; it is not per TAI or PLMN.
//
// The subscriber's own profile still decides whether a SIM may open the IMS
// DNN; ims and dnns here say what the PLMN offers and gate the IMS zones.
//
// Every TAI goes into the one tai list. EasyCore-gOpen5GS reads each repeated tai
// key as a separate served TAI list, but YAML parsers (the deploy's check,
// the Advanced editor) refuse a repeated key, so the core uses the other
// documented form: one list naming every PLMN's TAIs. EasyCore-gOpen5GS sends a
// phone only the TAIs of that list on its own PLMN, the PLMN of its cell
// (mme_ue_served_tai_list, amf_ue_served_tai_list): a phone takes TAIs of
// another PLMN only from an equivalent PLMN, and the core sends no
// equivalent PLMN list (TS 24.301 5.5.1.2.4, TS 24.501 4.6.1). The one
// served list still holds every PLMN's TAIs, so the core keeps them to 16
// in all, the most a tracking area list holds (TS 24.301 9.9.3.33, TS
// 24.501 9.11.3.9). Paging reaches every base station serving one of the
// phone's TAIs and, while it is connected, the phone's last one.

// PLMN limits of EasyCore-gOpen5GS (lib/proto/types.h).
const (
	// MaxPLMNsMME is OGS_MAX_NUM_OF_PLMN_PER_MME: the PLMNs of the MME's
	// one gummei entry.
	MaxPLMNsMME = 32
	// MaxPLMNsAMF is OGS_MAX_NUM_OF_PLMN: the AMF's plmn_support and the
	// NRF's serving list.
	MaxPLMNsAMF = 12
	// MaxTACsPerPLMN is OGS_MAX_NUM_OF_TAI: the TACs of one tai entry.
	MaxTACsPerPLMN = 16
	// MaxTAIs is the most TAIs one tracking area list holds (TS 24.301
	// 9.9.3.33): the core keeps every PLMN's TAIs, in its one served
	// list, to that many.
	MaxTAIs = 16
)

// MaxExtraPLMNs is how many additional PLMNs a core of coreType takes.
func MaxExtraPLMNs(coreType string) int {
	if has5G(coreType) {
		return MaxPLMNsAMF - 1
	}
	return MaxPLMNsMME - 1
}

// ServedPLMN is one PLMN the MME and AMF serve, with its tracking areas.
type ServedPLMN struct {
	MCC, MNC string
	TACs     []int
}

// ID is the PLMN as MCC-MNC (001-01).
func (p ServedPLMN) ID() string { return p.MCC + "-" + p.MNC }

// ServedPLMNs is the primary PLMN, then the additional ones in their
// order. An additional PLMN without TACs takes the primary's.
func ServedPLMNs(s Site) []ServedPLMN {
	id := s.Identity
	out := []ServedPLMN{{MCC: id.MCC, MNC: id.MNC, TACs: id.TACs}}
	for _, x := range id.ExtraPLMNs {
		tacs := x.TACs
		if len(tacs) == 0 {
			tacs = id.TACs
		}
		out = append(out, ServedPLMN{MCC: x.MCC, MNC: x.MNC, TACs: tacs})
	}
	return out
}

// normalizeExtraPLMNs trims the additional PLMNs' codes and DNN names.
func normalizeExtraPLMNs(id *Identity) {
	for i := range id.ExtraPLMNs {
		x := &id.ExtraPLMNs[i]
		x.MCC, x.MNC = strings.TrimSpace(x.MCC), strings.TrimSpace(x.MNC)
		for j := range x.DNNs {
			x.DNNs[j] = strings.TrimSpace(x.DNNs[j])
		}
	}
}

// imsDNNName reports whether a DNN name or purpose is the IMS or XCAP one:
// an additional PLMN offers them only with IMS on.
func imsDNNName(s Site, d DNN) bool {
	return d.Purpose != "" || strings.EqualFold(d.Name, s.IMS.DNN) ||
		strings.EqualFold(d.Name, DefaultIMSDNN) || strings.EqualFold(d.Name, XCAPDNN)
}

// validateExtraPLMNs checks the additional PLMNs and the TAI total.
// maxTAC is the TAC range of the core type (16 bits with 4G).
func validateExtraPLMNs(p *problems, s Site, maxTAC int) {
	id := s.Identity
	extras := id.ExtraPLMNs
	primary := id.MCC + "-" + id.MNC
	if limit := MaxExtraPLMNs(s.CoreType); len(extras) > limit {
		if has5G(s.CoreType) {
			p.err("identity.extra_plmns", "At most %d additional PLMNs with the 5G core: the AMF and the NRF take up to %d PLMNs, the primary one included (the MME alone would take %d). Remove %d.", limit, MaxPLMNsAMF, MaxPLMNsMME, len(extras)-limit)
		} else {
			p.err("identity.extra_plmns", "At most %d additional PLMNs with the 4G core: the MME's gummei lists up to %d PLMNs, the primary one included. Remove %d.", limit, MaxPLMNsMME, len(extras)-limit)
		}
	}
	seen := map[string]int{}
	for i, x := range extras {
		f := fmt.Sprintf("identity.extra_plmns[%d]", i)
		okCodes := true
		if !reMCC.MatchString(x.MCC) {
			p.err(f+".mcc", "MCC must be exactly 3 digits: the country code at the start of this PLMN's IMSIs.")
			okCodes = false
		}
		if !reMNC.MatchString(x.MNC) {
			p.err(f+".mnc", "MNC must be 2 or 3 digits, as on the SIMs: leading zeros count (01 and 001 are different networks).")
			okCodes = false
		}
		if okCodes {
			plmn := x.MCC + "-" + x.MNC
			switch j, dup := seen[plmn]; {
			case plmn == primary:
				p.err(f, "PLMN %s is the primary PLMN (MCC and MNC above): it is served already, so leave it out of the additional ones.", plmn)
			case dup:
				p.err(f, "PLMN %s is listed twice (additional PLMNs %d and %d): give each PLMN one entry.", plmn, j+1, i+1)
			default:
				seen[plmn] = i
			}
		}
		if len(x.TACs) > MaxTACsPerPLMN {
			p.err(f+".tacs", "At most %d tracking area codes per PLMN: the MME and AMF read up to %d TACs for each PLMN.", MaxTACsPerPLMN, MaxTACsPerPLMN)
		}
		seenTAC := map[int]bool{}
		for j, t := range x.TACs {
			ft := fmt.Sprintf("%s.tacs[%d]", f, j)
			if t < 1 || t > maxTAC {
				p.err(ft, "TAC %d is out of range: use 1 to %d (TACs are 16 bits with the 4G core, 24 bits for 5G only).", t, maxTAC)
			}
			if seenTAC[t] {
				p.err(ft, "TAC %d is listed twice for this PLMN: list each tracking area once.", t)
			}
			seenTAC[t] = true
		}
		imsDNN := s.IMS.DNN
		if imsDNN == "" {
			imsDNN = DefaultIMSDNN
		}
		if x.IMS && !imsOn(s) {
			p.err(f+".ims", "IMS is off for this core: an additional PLMN carries IMS only next to EasyIMS. Turn the EasyIMS settings on first (IMS & voice → Settings), or turn IMS off for PLMN %s.", plmnOr(x, i))
		}
		if x.IMS && imsOn(s) && !containsFold(x.DNNs, imsDNN) {
			p.err(f+".dnns", "With IMS on, PLMN %s needs the IMS data network %q: its phones open it to reach the P-CSCF. Pick it, or turn IMS off for this PLMN.", plmnOr(x, i), imsDNN)
		}
		if x.IMS && imsOn(s) && s.IMS.XCAP && !containsFold(x.DNNs, XCAPDNN) {
			p.warn(f+".dnns", "PLMN %s has IMS on without the %s data network: its phones then have no Ut (supplementary services), and iPhones drop off IMS without it. Pick %s too.", plmnOr(x, i), XCAPDNN, XCAPDNN)
		}
		if len(x.DNNs) == 0 {
			p.err(f+".dnns", "Pick at least one data network (APN): phones of this PLMN need one to get an address (internet is the usual one).")
		}
		seenDNN := map[string]bool{}
		for j, name := range x.DNNs {
			fd := fmt.Sprintf("%s.dnns[%d]", f, j)
			key := strings.ToLower(name)
			if seenDNN[key] {
				p.err(fd, "Data network %q is listed twice for this PLMN: list each one once.", name)
				continue
			}
			seenDNN[key] = true
			d, ok := findDNN(s, name)
			switch {
			case !ok:
				p.err(fd, "Data network %q is not one of this core's data networks: add it in the Data networks step first, or pick one listed there.", name)
			case imsDNNName(s, d) && !x.IMS:
				p.err(fd, "Data network %q is the IMS or XCAP one: an additional PLMN offers it only with IMS on. Turn IMS on for PLMN %s, or leave %q out.", name, plmnOr(x, i), name)
			}
		}
	}
	// One served TAI list: every PLMN's TAIs are in it, 16 at most.
	total := 0
	for _, sp := range ServedPLMNs(s) {
		total += len(sp.TACs)
	}
	if total > MaxTAIs {
		if len(extras) == 0 {
			p.err("identity.tacs", "At most %d tracking area codes: the MME and AMF send phones one tracking area list, which holds %d at most (TS 24.301 9.9.3.33).", MaxTAIs, MaxTAIs)
		} else {
			p.err("identity.extra_plmns", "The PLMNs together list %d tracking areas, more than %d: the MME and AMF keep every PLMN's areas in one served tracking area list, which holds %d at most like the list phones get (TS 24.301 9.9.3.33). Give the additional PLMNs fewer TACs (empty takes the primary's).", total, MaxTAIs, MaxTAIs)
		}
	}
}

// plmnOr is an additional PLMN as MCC-MNC, or "<n>" (its place in the
// list) while its codes are not typed yet.
func plmnOr(x ExtraPLMN, i int) string {
	if x.MCC == "" && x.MNC == "" {
		return fmt.Sprintf("%d", i+1)
	}
	return x.MCC + "-" + x.MNC
}

// containsFold reports whether list holds name, case ignored.
func containsFold(list []string, name string) bool {
	for _, n := range list {
		if strings.EqualFold(n, name) {
			return true
		}
	}
	return false
}

// findDNN is the site's DNN called name (case does not matter).
func findDNN(s Site, name string) (DNN, bool) {
	for _, d := range s.DNNs {
		if strings.EqualFold(d.Name, name) {
			return d, true
		}
	}
	return DNN{}, false
}
