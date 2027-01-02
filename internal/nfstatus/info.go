package nfstatus

// The live RAN picture from the Open5GS JSON info API. EasyCore-gOpen5GS 2.8 serves
// it on each NF's metrics server (the same listener as /metrics):
//
//	MME  /enb-info  eNodeBs: ID, name, PLMN, SCTP peer, S1 Setup, TAs, UEs
//	MME  /ue-info   4G UEs: IMSI, ECM/EMM state, eNB and cell, TAI, PDNs
//	AMF  /gnb-info  gNodeBs: ID, name, PLMN, SCTP peer, NG Setup, TAs+slices, UEs
//	AMF  /ue-info   5G UEs: SUPI, PEI, CM/MM state, gNB and cell, ciphering, PDU sessions
//	SMF  /pdu-info  sessions of both: IMSI, DNN/APN, UE IPv4/IPv6, slice, QoS
//
// Each list is paged (?page=N&page_size<=100, a "next" link while more
// follow). The API process reads them host-locally, as it reads /metrics.
// Nothing here writes anything.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/ranblock"
)

// RANState is the live RAN: radios, UEs with their sessions, and the
// sessions per data network.
type RANState struct {
	Deployed  bool         `json:"deployed"`
	CheckedAt string       `json:"checked_at" doc:"RFC 3339 time the info API was read"`
	Sources   []InfoSource `json:"sources" doc:"Each info API list read, and whether it answered"`
	Radios    []RANRadio   `json:"radios"`
	// UEsHidden is true when the caller may not see subscriber data: UEs
	// and DNN UE counts are then left out.
	UEsHidden bool     `json:"ues_hidden" doc:"The caller lacks subscribers.read: ues is empty"`
	UEs       []RANUE  `json:"ues"`
	DNNs      []RANDNN `json:"dnns" doc:"Sessions per data network, from the SMF"`
	// Block is the radio block (PUT /core/ran/block); filled by the API.
	Block *ranblock.BlockState `json:"block,omitempty" doc:"The radio block: per RAT whether the radios' link to the MME (4G) / AMF (5G) is being dropped, since when and by whom. Absent when the agent could not be asked"`
}

// InfoSource is one info API list.
type InfoSource struct {
	NF    string `json:"nf" doc:"mme, amf or smf"`
	Path  string `json:"path" doc:"/enb-info, /gnb-info, /ue-info or /pdu-info"`
	OK    bool   `json:"ok"`
	Error string `json:"error" doc:"Why it didn't answer; empty when ok"`
	Items int    `json:"items"`
}

// RANRadio is an eNodeB (on the MME) or gNodeB (on the AMF).
type RANRadio struct {
	RAT         string  `json:"rat" enum:"4g,5g"`
	ID          uint32  `json:"id" doc:"eNB ID (20 or 28 bits) or gNB ID (22 to 32 bits) from the Global RAN node ID"`
	Name        string  `json:"name" doc:"The name the radio gave in its S1/NG Setup Request; empty when it sent none"`
	PLMN        string  `json:"plmn" doc:"PLMN of the Global RAN node ID, MCC then MNC (00101)"`
	Address     string  `json:"address" doc:"The radio's SCTP address"`
	Port        int     `json:"port" doc:"The radio's SCTP port"`
	SetupOK     bool    `json:"setup_ok" doc:"The S1 Setup / NG Setup completed"`
	Streams     int     `json:"streams" doc:"SCTP outbound streams the association negotiated"`
	Core        string  `json:"core" doc:"The MME/AMF name the core gave in its S1/NG Setup Response"`
	TAs         []RANTA `json:"tas" doc:"Tracking areas the radio serves (Supported TAs of its setup)"`
	UEs         int     `json:"ues" doc:"UEs with a signalling connection through it now"`
	Since       string  `json:"since" doc:"RFC 3339 time the radio connected; empty when unknown"`
	SinceSource string  `json:"since_source" enum:"log,observed,nf_start," doc:"log: the MME/AMF journal's accept line; observed: first seen by EasyOpen5GS (polls every 10 s); nf_start: not in the journal, so only bounded by the MME/AMF start"`
}

// RANTA is a tracking area a radio serves.
type RANTA struct {
	TAC   uint32    `json:"tac" doc:"Tracking area code (16 bits in 4G, 24 bits in 5G)"`
	PLMNs []RANPLMN `json:"plmns" doc:"Broadcast PLMNs, with the slices each supports (5G)"`
}

// RANPLMN is a PLMN broadcast in a tracking area.
type RANPLMN struct {
	PLMN   string     `json:"plmn"`
	Slices []RANSlice `json:"slices"`
}

// RANSlice is an S-NSSAI.
type RANSlice struct {
	SST int    `json:"sst"`
	SD  string `json:"sd" doc:"Slice differentiator, 6 hex digits; empty or ffffff when none"`
}

// RANUE is a UE the MME or AMF holds a context for.
type RANUE struct {
	IMSI        string       `json:"imsi"`
	RAT         string       `json:"rat" enum:"4g,5g,wifi" doc:"4g: attached through an eNodeB (MME); 5g: registered through a gNodeB (AMF); wifi: Wi-Fi Calling through the ePDG over S2b, no radio and no MME/AMF context"`
	MMState     string       `json:"mm_state" doc:"EMM/5GMM state: registered, deregistered, authentication, security_mode, initial_context_setup, ue_context_will_remove, exception or initial; unknown when only the SMF knows the UE"`
	Connected   bool         `json:"connected" doc:"ECM/CM-CONNECTED: a signalling connection through a radio now (false: idle, reachable by paging)"`
	PEI         string       `json:"pei" doc:"Permanent equipment identifier (IMEI/IMEISV) the AMF learned; empty in 4G"`
	MSISDN      []string     `json:"msisdn" doc:"MSISDNs the AMF holds (5G)"`
	GUTI        string       `json:"guti" doc:"5G-GUTI the AMF assigned (5G)"`
	RadioID     uint32       `json:"radio_id" doc:"eNB/gNB ID of the serving radio; 0 when unknown"`
	CellID      uint64       `json:"cell_id" doc:"E-UTRAN cell ID (28 bits) or NR cell ID (36 bits) of the last location"`
	PLMN        string       `json:"plmn" doc:"PLMN of the last tracking area"`
	TAC         uint32       `json:"tac" doc:"Last tracking area code"`
	LocatedAt   string       `json:"located_at" doc:"RFC 3339 time of the last location report; empty when unknown"`
	Ciphering   string       `json:"ciphering" doc:"NAS ciphering algorithm (nea0 to nea3; 5G only). nea0 = no ciphering"`
	Integrity   string       `json:"integrity" doc:"NAS integrity algorithm (nia0 to nia3; 5G only)"`
	AMBRUL      uint64       `json:"ambr_ul" doc:"UE-AMBR uplink in bit/s"`
	AMBRDL      uint64       `json:"ambr_dl" doc:"UE-AMBR downlink in bit/s"`
	Slices      []RANSlice   `json:"slices" doc:"Allowed NSSAI (5G)"`
	Sessions    []RANSession `json:"sessions"`
	Activity    string       `json:"activity" doc:"The SMF's view of the UE's user plane: active, idle or unknown; empty without sessions"`
	Since       string       `json:"since" doc:"RFC 3339 time the UE attached (4G) or registered (5G); empty when unknown"`
	SinceSource string       `json:"since_source" enum:"log,observed,nf_start," doc:"As for radios"`
	// EPDG and WifiSource describe a Wi-Fi (VoWiFi) UE (rat wifi).
	EPDG       string   `json:"epdg,omitempty" doc:"rat wifi: the ePDG's address from the core plan (ims.epdg); empty when the plan has none"`
	EPDGAll    []string `json:"epdg_all,omitempty" doc:"rat wifi: every SWu address the ePDG name answers with (ims.epdg and ims.epdg_swu); absent while the plan sets none besides ims.epdg"`
	WifiSource string   `json:"wifi_source,omitempty" enum:"smf,inferred," doc:"rat wifi: how the session was recognised. smf: the SMF reported RAT type WLAN. inferred: the SMF holds a 4G-style PDN connection that the MME has no bearer for, which is how an S2b session from the ePDG looks (a core too old to report the RAT type)"`
}

// RANSession is a PDN connection (4G) or PDU session (5G) at the SMF.
type RANSession struct {
	DNN      string `json:"dnn" doc:"Data network (APN in 4G)"`
	ID       int    `json:"id" doc:"PDU session ID (5G) or default bearer EBI (4G)"`
	IPv4     string `json:"ipv4"`
	IPv6     string `json:"ipv6"`
	SST      int    `json:"sst" doc:"Slice (5G); 0 in 4G"`
	SD       string `json:"sd"`
	QoS      int    `json:"qos" doc:"5QI (5G) or QCI (4G) of the default QoS flow or bearer"`
	Flows    int    `json:"flows" doc:"QoS flows (5G) or bearers (4G) of the session"`
	State    string `json:"state" doc:"active, inactive or unknown (user-plane state at the SMF)"`
	RadioGTP string `json:"radio_gtp" doc:"The radio's N3 GTP-U address for the session (5G)"`
}

// RANDNN is one data network's sessions now.
type RANDNN struct {
	DNN        string `json:"dnn"`
	Sessions   int    `json:"sessions"`
	Sessions4G int    `json:"sessions_4g"`
	Sessions5G int    `json:"sessions_5g"`
	// SessionsWifi are the sessions that came in over S2b (the ePDG); they are counted in Sessions, not in Sessions4G.
	SessionsWifi int `json:"sessions_wifi" doc:"Of Sessions, those from the ePDG over S2b (VoWiFi); not counted in sessions_4g"`
	IPv4         int `json:"ipv4" doc:"Sessions holding an IPv4 address from the pool"`
	IPv6         int `json:"ipv6" doc:"Sessions holding an IPv6 prefix"`
}

// UELookup is the UE holding an IP address (EasyIMS maps a SIP REGISTER's
// source address on the IMS DNN to its subscriber with it).
type UELookup struct {
	IP        string   `json:"ip"`
	IMSI      string   `json:"imsi"`
	MSISDN    []string `json:"msisdn" doc:"From the subscriber's MongoDB document (else the AMF)"`
	RAT       string   `json:"rat" enum:"4g,5g,wifi" doc:"wifi: the session came in through the ePDG (S2b): no radio, no MME/AMF context"`
	DNN       string   `json:"dnn"`
	SessionID int      `json:"session_id" doc:"PDU session ID (5G) or default bearer EBI (4G)"`
	SST       int      `json:"sst"`
	SD        string   `json:"sd"`
	QoS       int      `json:"qos" doc:"5QI/QCI of the session's default flow or bearer"`
	MMState   string   `json:"mm_state"`
	Connected bool     `json:"connected"`
	RadioID   uint32   `json:"radio_id"`
	RadioName string   `json:"radio_name"`
	Radio     string   `json:"radio_address" doc:"The serving radio's SCTP address"`
	CellID    uint64   `json:"cell_id"`
	PLMN      string   `json:"plmn"`
	TAC       uint32   `json:"tac"`
	PEI       string   `json:"pei"`
	Since     string   `json:"since"`
	CheckedAt string   `json:"checked_at"`
	AMBRUL    uint64   `json:"ambr_ul" doc:"UE-AMBR uplink in bit/s; 0 when the core reports none"`
	AMBRDL    uint64   `json:"ambr_dl" doc:"UE-AMBR downlink in bit/s; 0 when the core reports none"`
	RadioGTP  string   `json:"radio_gtp" doc:"The serving radio's user-plane (N3 GTP-U) address for the session (5G); empty when unknown"`
	RadioPort int      `json:"radio_port" doc:"The serving radio's SCTP port"`
}

// ErrNoUE is returned by LookupIP when no session holds the address.
var ErrNoUE = errors.New("no session holds this address")

// --- the info API's JSON ----------------------------------------------------

type infoPage struct {
	Items json.RawMessage `json:"items"`
	Pager struct {
		Next string `json:"next"`
	} `json:"pager"`
}

type infoSCTP struct {
	Peer    string `json:"peer"`
	Streams int    `json:"max_out_streams"`
}

type infoENB struct {
	ID      uint32 `json:"enb_id"`
	Name    string `json:"name"`
	PLMN    string `json:"plmn"`
	Network struct {
		MME string `json:"mme_name"`
	} `json:"network"`
	S1 struct {
		SCTP    infoSCTP `json:"sctp"`
		SetupOK bool     `json:"setup_success"`
	} `json:"s1"`
	TAs []struct {
		TAC  string `json:"tac"`
		PLMN string `json:"plmn"`
	} `json:"supported_ta_list"`
	UEs int `json:"num_connected_ues"`
}

type infoGNB struct {
	ID      uint32 `json:"gnb_id"`
	Name    string `json:"name"`
	PLMN    string `json:"plmn"`
	Network struct {
		AMF string `json:"amf_name"`
	} `json:"network"`
	NG struct {
		SCTP    infoSCTP `json:"sctp"`
		SetupOK bool     `json:"setup_success"`
	} `json:"ng"`
	TAs []struct {
		TAC    string `json:"tac"`
		BPLMNs []struct {
			PLMN   string      `json:"plmn"`
			SNSSAI []infoSlice `json:"snssai"`
		} `json:"bplmns"`
	} `json:"supported_ta_list"`
	UEs int `json:"num_connected_ues"`
}

type infoSlice struct {
	SST int    `json:"sst"`
	SD  string `json:"sd"`
}

type infoTAI struct {
	PLMN string `json:"plmn"`
	TAC  uint32 `json:"tac"`
}

type infoMMEUE struct {
	SUPI    string `json:"supi"`
	CMState string `json:"cm_state"`
	MMState string `json:"mm_state"`
	ENB     struct {
		ID     uint32 `json:"enb_id"`
		CellID uint64 `json:"cell_id"`
	} `json:"enb"`
	Location struct {
		TAI       infoTAI `json:"tai"`
		Timestamp float64 `json:"timestamp"` // µs; EasyCore prints it as a double (1.797e+15)
	} `json:"location"`
	AMBR infoAMBR `json:"ambr"`
	PDN  []struct {
		APN   string `json:"apn"`
		EBI   int    `json:"ebi"`
		QCI   int    `json:"qci"`
		State string `json:"pdu_state"`
	} `json:"pdn"`
}

type infoAMBR struct {
	DL uint64 `json:"downlink"`
	UL uint64 `json:"uplink"`
}

type infoAMFUE struct {
	SUPI    string          `json:"supi"`
	PEI     string          `json:"pei"`
	CMState string          `json:"cm_state"`
	MMState string          `json:"mm_state"`
	GUTI    string          `json:"guti"`
	MSISDN  json.RawMessage `json:"msisdn"`
	GNB     struct {
		ID     uint32 `json:"gnb_id"`
		CellID uint64 `json:"cell_id"`
	} `json:"gnb"`
	Location struct {
		Timestamp float64 `json:"timestamp"` // µs; EasyCore prints it as a double (1.797e+15)
		TAI       infoTAI `json:"nr_tai"`
		CGI       struct {
			NCI uint64 `json:"nci"`
		} `json:"nr_cgi"`
	} `json:"location"`
	Security struct {
		Enc string `json:"enc"`
		Int string `json:"int"`
	} `json:"security"`
	AMBR    infoAMBR    `json:"ambr"`
	Allowed []infoSlice `json:"allowed_slices"`
}

type infoPDUUE struct {
	SUPI     string `json:"supi"`
	Activity string `json:"ue_activity"`
	PDU      []struct {
		PSI    int        `json:"psi"`
		EBI    int        `json:"ebi"`
		DNN    string     `json:"dnn"`
		APN    string     `json:"apn"`
		IPv4   string     `json:"ipv4"`
		IPv6   string     `json:"ipv6"`
		SNSSAI *infoSlice `json:"snssai"`
		Flows  []struct {
			FiveQI int `json:"5qi"`
			QCI    int `json:"qci"`
		} `json:"qos_flows"`
		N3 struct {
			GNB struct {
				Addr string `json:"addr"`
			} `json:"gnb"`
		} `json:"n3"`
		State string `json:"pdu_state"`
		// RATType is the access the session came in on: for a 4G-style
		// session the RAT Type of the GTP-C Create Session Request ("WLAN"
		// from the ePDG on S2b, "EUTRAN" from the SGW on S5/S8), for a 5G
		// one the SM context's ("NR"). The positive signal; cores before
		// the EasyCore-gOpen5GS change that added it leave it out.
		RATType string `json:"rat_type"`
	} `json:"pdu"`
}

// --- reading ------------------------------------------------------------------

// infoMaxPages bounds one list (100 items a page).
const infoMaxPages = 100

// infoList reads every page of one list.
func (s *Service) infoList(ctx context.Context, addr, path string) ([]json.RawMessage, error) {
	var out []json.RawMessage
	for page := 0; page < infoMaxPages; page++ {
		b, err := s.scrape(ctx, fmt.Sprintf("http://%s%s?page=%d&page_size=100", addr, path, page))
		if err != nil {
			return out, err
		}
		var p infoPage
		if err := json.Unmarshal(b, &p); err != nil {
			return out, fmt.Errorf("%s: %w", path, err)
		}
		var items []json.RawMessage
		if len(p.Items) > 0 && string(p.Items) != "null" {
			if err := json.Unmarshal(p.Items, &items); err != nil {
				return out, fmt.Errorf("%s: %w", path, err)
			}
		}
		out = append(out, items...)
		if p.Pager.Next == "" || len(items) == 0 {
			return out, nil
		}
	}
	return out, nil
}

// infoCacheTTL is how long a RAN read is reused (several pages poll at once).
const infoCacheTTL = 2 * time.Second

// ranRaw is one read of the five lists.
type ranRaw struct {
	at       time.Time
	deployed bool
	sources  []InfoSource
	enbs     []infoENB
	gnbs     []infoGNB
	mmeUEs   []infoMMEUE
	amfUEs   []infoAMFUE
	pdus     []infoPDUUE
	ok       map[string]bool // "mme/ue-info" → answered
	units    map[string]string
	epdg     string   // the plan's ePDG address (ims.epdg), "" when none
	epdgAll  []string // ims.epdg + ims.epdg_swu, only when ims.epdg_swu is set
}

type infoCache struct {
	mu  sync.Mutex
	raw *ranRaw
}

// readRAN reads the lists, or reuses a read younger than infoCacheTTL.
func (s *Service) readRAN(ctx context.Context) *ranRaw {
	s.ic.mu.Lock()
	defer s.ic.mu.Unlock()
	if r := s.ic.raw; r != nil && time.Since(r.at) < infoCacheTTL {
		return r
	}
	r := s.readRANNow(ctx)
	s.ic.raw = r
	s.since.update(ctx, s, r)
	return r
}

func (s *Service) readRANNow(ctx context.Context) *ranRaw {
	r := &ranRaw{at: time.Now(), ok: map[string]bool{}, units: map[string]string{}}
	var site *core.Site
	if s.sites != nil {
		if st, ok := s.sites.Applied(); ok && st != nil {
			site = st
		}
	}
	if site == nil {
		return r
	}
	r.deployed = true
	r.epdg = site.IMS.EPDG
	if len(site.IMS.EPDGSWu) > 0 {
		r.epdgAll = core.EPDGSWuAddresses(*site)
	}
	enabled := map[string]bool{}
	for _, nf := range core.EnabledNFs(site.CoreType) {
		enabled[nf] = true
		r.units[nf] = core.Unit(nf)
	}
	expected := map[string][]core.ListenerBinding{}
	for _, l := range core.Listeners(*site) {
		expected[l.NF] = append(expected[l.NF], l)
	}
	type job struct{ nf, path string }
	var jobs []job
	if enabled["mme"] {
		jobs = append(jobs, job{"mme", "/enb-info"}, job{"mme", "/ue-info"})
	}
	if enabled["amf"] {
		jobs = append(jobs, job{"amf", "/gnb-info"}, job{"amf", "/ue-info"})
	}
	if enabled["smf"] {
		jobs = append(jobs, job{"smf", "/pdu-info"})
	}
	results := make([][]json.RawMessage, len(jobs))
	r.sources = make([]InfoSource, len(jobs))
	var wg sync.WaitGroup
	for i, j := range jobs {
		r.sources[i] = InfoSource{NF: j.nf, Path: j.path}
		addr := metricsEndpoint(expected[j.nf])
		if addr == "" {
			r.sources[i].Error = "no metrics listener in the plan"
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			lctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			items, err := s.infoList(lctx, addr, j.path)
			if err != nil {
				r.sources[i].Error = err.Error()
				return
			}
			results[i] = items
			r.sources[i].OK, r.sources[i].Items = true, len(items)
		}()
	}
	wg.Wait()
	for i, j := range jobs {
		src := &r.sources[i]
		if !src.OK {
			continue
		}
		var bad int
		for _, raw := range results[i] {
			var err error
			switch j.nf + j.path {
			case "mme/enb-info":
				var v infoENB
				if err = json.Unmarshal(raw, &v); err == nil {
					r.enbs = append(r.enbs, v)
				}
			case "mme/ue-info":
				var v infoMMEUE
				if err = json.Unmarshal(raw, &v); err == nil {
					r.mmeUEs = append(r.mmeUEs, v)
				}
			case "amf/gnb-info":
				var v infoGNB
				if err = json.Unmarshal(raw, &v); err == nil {
					r.gnbs = append(r.gnbs, v)
				}
			case "amf/ue-info":
				var v infoAMFUE
				if err = json.Unmarshal(raw, &v); err == nil {
					r.amfUEs = append(r.amfUEs, v)
				}
			case "smf/pdu-info":
				var v infoPDUUE
				if err = json.Unmarshal(raw, &v); err == nil {
					r.pdus = append(r.pdus, v)
				}
			}
			if err != nil {
				bad++
			}
		}
		if bad > 0 {
			src.Error = fmt.Sprintf("%d item(s) could not be read", bad)
		}
		r.ok[j.nf+j.path] = true
	}
	return r
}

// RAN returns the live RAN; withUEs false leaves the UEs out (callers
// without subscribers.read).
func (s *Service) RAN(ctx context.Context, withUEs bool) *RANState {
	r := s.readRAN(ctx)
	out := assemble(r, s.since.snapshot())
	if !withUEs {
		out.UEs, out.UEsHidden = []RANUE{}, true
	}
	return out
}

// UE returns the live state of one IMSI (nil when the core holds no
// context for it).
func (s *Service) UE(ctx context.Context, imsi string) (*RANUE, *RANState) {
	st := s.RAN(ctx, true)
	for i := range st.UEs {
		if st.UEs[i].IMSI == imsi {
			return &st.UEs[i], st
		}
	}
	return nil, st
}

// LookupIP finds the UE whose session holds ip (IPv4, or an address inside
// the session's IPv6 prefix).
func (s *Service) LookupIP(ctx context.Context, ip netip.Addr) (*UELookup, error) {
	st := s.RAN(ctx, true)
	return lookupIP(st, ip)
}

func lookupIP(st *RANState, ip netip.Addr) (*UELookup, error) {
	ip = ip.Unmap()
	radios := map[string]RANRadio{}
	for _, r := range st.Radios {
		radios[r.RAT+"/"+strconv.FormatUint(uint64(r.ID), 10)] = r
	}
	// After a move (4G to 5G or back) the old access's context can stay
	// listed (the MME keeps it until detach) with the same addresses: pick
	// the entry that holds the session now, not the first one listed.
	var best *RANUE
	var bestSess RANSession
	for i := range st.UEs {
		u := &st.UEs[i]
		for _, x := range u.Sessions {
			if sessionHolds(x, ip) && (best == nil || holdsNow(u, x, best, bestSess)) {
				best, bestSess = u, x
			}
		}
	}
	if best != nil {
		u, x := best, bestSess
		l := &UELookup{IP: ip.String(), IMSI: u.IMSI, MSISDN: append([]string{}, u.MSISDN...), RAT: u.RAT,
			DNN: x.DNN, SessionID: x.ID, SST: x.SST, SD: x.SD, QoS: x.QoS, MMState: u.MMState,
			Connected: u.Connected, RadioID: u.RadioID, CellID: u.CellID, PLMN: u.PLMN, TAC: u.TAC,
			PEI: u.PEI, Since: u.Since, CheckedAt: st.CheckedAt, AMBRUL: u.AMBRUL, AMBRDL: u.AMBRDL, RadioGTP: x.RadioGTP}
		if r, ok := radios[u.RAT+"/"+strconv.FormatUint(uint64(u.RadioID), 10)]; ok && u.RadioID != 0 {
			l.RadioName, l.Radio, l.RadioPort = r.Name, r.Address, r.Port
		}
		return l, nil
	}
	return nil, ErrNoUE
}

// holdsNow reports whether candidate (u, x) is more likely the access that
// holds the address now than the current best (b, bx): an active session at
// the SMF beats an inactive one, a UE with a registered context beats a
// deregistered one, a connected UE beats an idle one, and the most recent
// attach or registration beats an older one. A tie keeps the first.
func holdsNow(u *RANUE, x RANSession, b *RANUE, bx RANSession) bool {
	rank := func(u *RANUE, x RANSession) [3]int {
		var r [3]int
		if x.State == "active" {
			r[0] = 1
		}
		if u.MMState == "registered" {
			r[1] = 1
		}
		if u.Connected {
			r[2] = 1
		}
		return r
	}
	a, c := rank(u, x), rank(b, bx)
	if a != c {
		for i := range a {
			if a[i] != c[i] {
				return a[i] > c[i]
			}
		}
	}
	ta, e1 := time.Parse(time.RFC3339, u.Since)
	tb, e2 := time.Parse(time.RFC3339, b.Since)
	switch {
	case e1 == nil && e2 == nil:
		return ta.After(tb)
	case e1 == nil:
		return true
	}
	return false
}

// sessionHolds reports whether a session's IPv4 address is ip, or its IPv6
// address/prefix covers ip (the SMF reports the UE's address; a /64 is
// delegated around it).
func sessionHolds(x RANSession, ip netip.Addr) bool {
	if ip.Is4() {
		a, err := netip.ParseAddr(x.IPv4)
		return err == nil && a.Unmap() == ip
	}
	v6 := x.IPv6
	if v6 == "" {
		return false
	}
	if p, err := netip.ParsePrefix(v6); err == nil {
		if p.Bits() < 64 {
			return p.Contains(ip)
		}
		q, _ := p.Addr().Prefix(64)
		return q.Contains(ip)
	}
	a, err := netip.ParseAddr(v6)
	if err != nil {
		return false
	}
	if a == ip {
		return true
	}
	q, _ := a.Prefix(64)
	return q.Contains(ip)
}

// --- assembling -----------------------------------------------------------

// bareIMSI drops the "imsi-" SUPI prefix.
func bareIMSI(supi string) string { return strings.TrimPrefix(supi, "imsi-") }

// parsePeer splits "[192.0.2.1]:36412".
func parsePeer(s string) (string, int) {
	host, port := s, 0
	if i := strings.LastIndex(s, "]:"); strings.HasPrefix(s, "[") && i > 0 {
		host = s[1:i]
		port, _ = strconv.Atoi(s[i+2:])
	} else if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap().String(), int(ap.Port())
	}
	host = strings.Trim(host, "[]")
	if a, err := netip.ParseAddr(host); err == nil {
		host = a.Unmap().String()
	}
	return host, port
}

func hexTAC(s string) uint32 {
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0
	}
	return uint32(v)
}

// micros turns the info API's µs timestamps into RFC 3339 ("" for 0).
func micros(us float64) string {
	if us <= 0 {
		return ""
	}
	return time.UnixMicro(int64(us)).UTC().Format(time.RFC3339)
}

func slice(x infoSlice) RANSlice {
	sd := strings.ToLower(x.SD)
	if sd == "ffffff" {
		sd = ""
	}
	return RANSlice{SST: x.SST, SD: sd}
}

func msisdns(raw json.RawMessage) []string {
	out := []string{}
	if len(raw) == 0 {
		return out
	}
	var ss []string
	if json.Unmarshal(raw, &ss) == nil {
		return append(out, ss...)
	}
	var objs []map[string]any
	if json.Unmarshal(raw, &objs) == nil {
		for _, o := range objs {
			for _, v := range o {
				if s, ok := v.(string); ok && s != "" {
					out = append(out, s)
					break
				}
			}
		}
	}
	return out
}

func radioKey(rat string, id uint32, addr string) string {
	return rat + "/" + strconv.FormatUint(uint64(id), 10) + "/" + addr
}

func ueKey(rat, imsi string) string { return rat + "/" + imsi }

// assemble builds the state from one read and the "since" times.
func assemble(r *ranRaw, since map[string]sinceEntry) *RANState {
	out := &RANState{Deployed: r.deployed, CheckedAt: r.at.UTC().Format(time.RFC3339),
		Sources: append([]InfoSource{}, r.sources...), Radios: []RANRadio{}, UEs: []RANUE{}, DNNs: []RANDNN{}}
	if out.Sources == nil {
		out.Sources = []InfoSource{}
	}
	setSince := func(key string, at *string, src *string) {
		if e, ok := since[key]; ok {
			*at, *src = e.at.UTC().Format(time.RFC3339), e.src
		}
	}
	for _, e := range r.enbs {
		addr, port := parsePeer(e.S1.SCTP.Peer)
		x := RANRadio{RAT: "4g", ID: e.ID, Name: e.Name, PLMN: e.PLMN, Address: addr, Port: port, SetupOK: e.S1.SetupOK,
			Streams: e.S1.SCTP.Streams, Core: e.Network.MME, TAs: []RANTA{}, UEs: e.UEs}
		for _, t := range e.TAs {
			x.TAs = append(x.TAs, RANTA{TAC: hexTAC(t.TAC), PLMNs: []RANPLMN{{PLMN: t.PLMN, Slices: []RANSlice{}}}})
		}
		setSince("radio/"+radioKey("4g", e.ID, addr), &x.Since, &x.SinceSource)
		out.Radios = append(out.Radios, x)
	}
	for _, g := range r.gnbs {
		addr, port := parsePeer(g.NG.SCTP.Peer)
		x := RANRadio{RAT: "5g", ID: g.ID, Name: g.Name, PLMN: g.PLMN, Address: addr, Port: port, SetupOK: g.NG.SetupOK,
			Streams: g.NG.SCTP.Streams, Core: g.Network.AMF, TAs: []RANTA{}, UEs: g.UEs}
		for _, t := range g.TAs {
			ta := RANTA{TAC: hexTAC(t.TAC), PLMNs: []RANPLMN{}}
			for _, b := range t.BPLMNs {
				p := RANPLMN{PLMN: b.PLMN, Slices: []RANSlice{}}
				for _, sn := range b.SNSSAI {
					p.Slices = append(p.Slices, slice(sn))
				}
				ta.PLMNs = append(ta.PLMNs, p)
			}
			x.TAs = append(x.TAs, ta)
		}
		setSince("radio/"+radioKey("5g", g.ID, addr), &x.Since, &x.SinceSource)
		out.Radios = append(out.Radios, x)
	}
	sort.SliceStable(out.Radios, func(i, j int) bool {
		a, b := out.Radios[i], out.Radios[j]
		if a.RAT != b.RAT {
			return a.RAT < b.RAT
		}
		if a.ID != b.ID {
			return a.ID < b.ID
		}
		return a.Address < b.Address
	})

	// Sessions by IMSI, from the SMF.
	type smfUE struct {
		activity string
		s4, s5   []RANSession
		// wifi: 4G-style sessions that came in over S2b (the ePDG).
		wifi    []RANSession
		wifiSrc string
	}
	mmePDNs, mmeKnown := mmePDNIndex(r)
	smf := map[string]*smfUE{}
	dnns := map[string]*RANDNN{}
	for _, p := range r.pdus {
		imsi := bareIMSI(p.SUPI)
		if imsi == "" {
			continue
		}
		u := smf[imsi]
		if u == nil {
			u = &smfUE{}
			smf[imsi] = u
		}
		u.activity = p.Activity
		for _, x := range p.PDU {
			s := RANSession{IPv4: x.IPv4, IPv6: x.IPv6, State: x.State, Flows: len(x.Flows), RadioGTP: ""}
			lte := epcSession(x.RATType, x.APN, x.DNN, x.EBI)
			src := ""
			if lte {
				src = s2bSource(x.RATType, x.APN, mmePDNs[imsi], mmeKnown)
			}
			if lte {
				s.DNN, s.ID = x.APN, x.EBI
				if len(x.Flows) > 0 {
					s.QoS = x.Flows[0].QCI
				}
			} else {
				s.DNN, s.ID = x.DNN, x.PSI
				if len(x.Flows) > 0 {
					s.QoS = x.Flows[0].FiveQI
				}
				if x.SNSSAI != nil {
					sl := slice(*x.SNSSAI)
					s.SST, s.SD = sl.SST, sl.SD
				}
				s.RadioGTP, _ = parsePeer(x.N3.GNB.Addr)
			}
			if src != "" {
				u.wifi, u.wifiSrc = append(u.wifi, s), src
			} else if lte {
				u.s4 = append(u.s4, s)
			} else {
				u.s5 = append(u.s5, s)
			}
			d := dnns[s.DNN]
			if d == nil {
				d = &RANDNN{DNN: s.DNN}
				dnns[s.DNN] = d
			}
			d.Sessions++
			if src != "" {
				d.SessionsWifi++
			} else if lte {
				d.Sessions4G++
			} else {
				d.Sessions5G++
			}
			if s.IPv4 != "" {
				d.IPv4++
			}
			if s.IPv6 != "" {
				d.IPv6++
			}
		}
	}
	for _, d := range dnns {
		out.DNNs = append(out.DNNs, *d)
	}
	sort.Slice(out.DNNs, func(i, j int) bool { return out.DNNs[i].DNN < out.DNNs[j].DNN })

	seen := map[string]bool{}
	for _, m := range r.mmeUEs {
		imsi := bareIMSI(m.SUPI)
		u := RANUE{IMSI: imsi, RAT: "4g", MMState: m.MMState, Connected: m.CMState == "connected", MSISDN: []string{},
			RadioID: m.ENB.ID, CellID: m.ENB.CellID, PLMN: m.Location.TAI.PLMN, TAC: m.Location.TAI.TAC,
			LocatedAt: micros(m.Location.Timestamp), AMBRUL: m.AMBR.UL, AMBRDL: m.AMBR.DL, Slices: []RANSlice{},
			Sessions: []RANSession{}}
		if x := smf[imsi]; x != nil {
			u.Sessions, u.Activity = append(u.Sessions, x.s4...), x.activity
		}
		// PDNs the MME has but the SMF didn't report (no IP known).
		for _, p := range m.PDN {
			if !hasDNN(u.Sessions, p.APN) {
				u.Sessions = append(u.Sessions, RANSession{DNN: p.APN, ID: p.EBI, QoS: p.QCI, State: p.State})
			}
		}
		setSince("ue/"+ueKey("4g", imsi), &u.Since, &u.SinceSource)
		seen[ueKey("4g", imsi)] = true
		out.UEs = append(out.UEs, u)
	}
	for _, a := range r.amfUEs {
		imsi := bareIMSI(a.SUPI)
		u := RANUE{IMSI: imsi, RAT: "5g", MMState: a.MMState, Connected: a.CMState == "connected", PEI: a.PEI,
			MSISDN: msisdns(a.MSISDN), GUTI: a.GUTI, RadioID: a.GNB.ID, CellID: a.GNB.CellID,
			PLMN: a.Location.TAI.PLMN, TAC: a.Location.TAI.TAC, LocatedAt: micros(a.Location.Timestamp),
			Ciphering: a.Security.Enc, Integrity: a.Security.Int, AMBRUL: a.AMBR.UL, AMBRDL: a.AMBR.DL,
			Slices: []RANSlice{}, Sessions: []RANSession{}}
		if a.Location.CGI.NCI != 0 {
			u.CellID = a.Location.CGI.NCI
		}
		for _, sn := range a.Allowed {
			u.Slices = append(u.Slices, slice(sn))
		}
		if x := smf[imsi]; x != nil {
			u.Sessions, u.Activity = append(u.Sessions, x.s5...), x.activity
		}
		setSince("ue/"+ueKey("5g", imsi), &u.Since, &u.SinceSource)
		seen[ueKey("5g", imsi)] = true
		out.UEs = append(out.UEs, u)
	}
	// UEs on Wi-Fi Calling: sessions the ePDG set up over S2b. A phone on LTE
	// and VoWiFi at once has both entries.
	for imsi, x := range smf {
		if len(x.wifi) == 0 {
			continue
		}
		u := RANUE{IMSI: imsi, RAT: "wifi", MMState: "registered", Connected: true, MSISDN: []string{},
			Slices: []RANSlice{}, Sessions: append([]RANSession{}, x.wifi...), Activity: x.activity,
			EPDG: r.epdg, EPDGAll: r.epdgAll, WifiSource: x.wifiSrc}
		setSince("ue/"+ueKey("wifi", imsi), &u.Since, &u.SinceSource)
		out.UEs = append(out.UEs, u)
	}
	// A 4G context that is detached and now holds no session is only the
	// MME's leftover of a phone that moved to Wi-Fi: the Wi-Fi entry stands for it.
	onWifi := map[string]bool{}
	for _, u := range out.UEs {
		if u.RAT == "wifi" {
			onWifi[u.IMSI] = true
		}
	}
	kept := out.UEs[:0]
	for _, u := range out.UEs {
		if u.RAT == "4g" && onWifi[u.IMSI] && len(u.Sessions) == 0 && (u.MMState == "deregistered" || u.MMState == "unknown") {
			continue
		}
		kept = append(kept, u)
	}
	out.UEs = kept
	// Sessions whose UE neither the MME nor the AMF reported (one of them
	// didn't answer): still listed, so an IP resolves to its IMSI.
	for imsi, x := range smf {
		for _, g := range []struct {
			rat string
			ss  []RANSession
		}{{"4g", x.s4}, {"5g", x.s5}} {
			if len(g.ss) == 0 || seen[ueKey(g.rat, imsi)] {
				continue
			}
			out.UEs = append(out.UEs, RANUE{IMSI: imsi, RAT: g.rat, MMState: "unknown", MSISDN: []string{},
				Slices: []RANSlice{}, Sessions: append([]RANSession{}, g.ss...), Activity: x.activity})
		}
	}
	sort.SliceStable(out.UEs, func(i, j int) bool {
		if out.UEs[i].IMSI != out.UEs[j].IMSI {
			return out.UEs[i].IMSI < out.UEs[j].IMSI
		}
		return out.UEs[i].RAT < out.UEs[j].RAT
	})
	return out
}

// mmePDNIndex lists each IMSI's PDN APNs (lower case) the MME holds, and
// whether the MME's UE list answered at all.
func mmePDNIndex(r *ranRaw) (map[string]map[string]bool, bool) {
	idx := map[string]map[string]bool{}
	for _, m := range r.mmeUEs {
		set := map[string]bool{}
		for _, p := range m.PDN {
			set[strings.ToLower(p.APN)] = true
		}
		idx[bareIMSI(m.SUPI)] = set
	}
	return idx, r.ok["mme/ue-info"]
}

// epcSession says whether an SMF session is a 4G-style PDN connection (LTE
// or S2b) rather than a 5G PDU session. An SMF rat_type of NR settles it as
// 5G; otherwise the fields decide, as they must for a core that reports no
// RAT type: an APN, or an EBI without a DNN.
func epcSession(ratType, apn, dnn string, ebi int) bool {
	if strings.EqualFold(ratType, "NR") {
		return false
	}
	return apn != "" || (dnn == "" && ebi != 0)
}

// s2bSource says why a 4G-style SMF session is a Wi-Fi Calling session. The
// SMF's RAT type is preferred: WLAN ("smf", a positive signal) is S2b from
// the ePDG, any other (EUTRAN on S5/S8) is not. Only a core that reports no
// RAT type falls back to elimination: the MME answered and holds no bearer
// for this APN of this IMSI ("inferred": an S2b session is a PDN connection
// at the SMF/PGW-C that the MME never saw). "" is an ordinary LTE session,
// also whenever the fallback has no MME list to go by.
func s2bSource(ratType, apn string, mme map[string]bool, mmeAnswered bool) string {
	if strings.EqualFold(ratType, "WLAN") {
		return "smf"
	}
	if ratType != "" || !mmeAnswered || apn == "" {
		return ""
	}
	if mme[strings.ToLower(apn)] {
		return ""
	}
	return "inferred"
}

func hasDNN(ss []RANSession, dnn string) bool {
	for _, s := range ss {
		if strings.EqualFold(s.DNN, dnn) {
			return true
		}
	}
	return false
}

// --- "since" -----------------------------------------------------------------

// The info API gives no setup or attach time. EasyOpen5GS records when it
// first sees each radio and UE (TrackRAN polls every 10 s). What is there at
// its first look gets the time from the MME/AMF journal (their accept and
// "Attach complete" / "Registration complete" lines), else the NF's start.

type sinceEntry struct {
	at  time.Time
	src string
}

type sinceTracker struct {
	mu     sync.Mutex
	primed map[string]bool // "mme" / "amf": a first read was taken
	seen   map[string]sinceEntry
}

func (t *sinceTracker) snapshot() map[string]sinceEntry {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make(map[string]sinceEntry, len(t.seen))
	for k, v := range t.seen {
		out[k] = v
	}
	return out
}

// update records the radios and UEs of a read: new ones get the read's time
// (or, at the first read of an NF, the journal's). Ones gone are dropped. An
// NF whose lists didn't answer keeps its entries.
func (t *sinceTracker) update(ctx context.Context, s *Service, r *ranRaw) {
	if !r.deployed {
		return
	}
	type nfKeys struct {
		nf   string
		keys map[string]string // key → journal match token (IP or IMSI)
		ok   bool
	}
	mme := nfKeys{nf: "mme", keys: map[string]string{}, ok: r.ok["mme/enb-info"] && r.ok["mme/ue-info"]}
	amf := nfKeys{nf: "amf", keys: map[string]string{}, ok: r.ok["amf/gnb-info"] && r.ok["amf/ue-info"]}
	for _, e := range r.enbs {
		addr, _ := parsePeer(e.S1.SCTP.Peer)
		mme.keys["radio/"+radioKey("4g", e.ID, addr)] = addr
	}
	for _, u := range r.mmeUEs {
		mme.keys["ue/"+ueKey("4g", bareIMSI(u.SUPI))] = bareIMSI(u.SUPI)
	}
	for _, g := range r.gnbs {
		addr, _ := parsePeer(g.NG.SCTP.Peer)
		amf.keys["radio/"+radioKey("5g", g.ID, addr)] = addr
	}
	for _, u := range r.amfUEs {
		amf.keys["ue/"+ueKey("5g", bareIMSI(u.SUPI))] = bareIMSI(u.SUPI)
	}
	t.trackWifi(r)
	for _, g := range []nfKeys{mme, amf} {
		if !g.ok {
			continue
		}
		rat := "4g/"
		if g.nf == "amf" {
			rat = "5g/"
		}
		t.mu.Lock()
		if t.primed == nil {
			t.primed, t.seen = map[string]bool{}, map[string]sinceEntry{}
		}
		first := !t.primed[g.nf]
		var fresh []string
		for k := range g.keys {
			if _, ok := t.seen[k]; !ok {
				fresh = append(fresh, k)
			}
		}
		for k := range t.seen {
			mine := strings.HasPrefix(k, "radio/"+rat) || strings.HasPrefix(k, "ue/"+rat)
			if _, still := g.keys[k]; mine && !still {
				delete(t.seen, k)
			}
		}
		if !first {
			for _, k := range fresh {
				t.seen[k] = sinceEntry{at: r.at, src: "observed"}
			}
		}
		t.primed[g.nf] = true
		t.mu.Unlock()
		if first && len(fresh) > 0 {
			got := s.journalSince(ctx, g.nf, r.units[g.nf], g.keys, fresh)
			t.mu.Lock()
			for k, e := range got {
				if _, ok := t.seen[k]; !ok {
					t.seen[k] = e
				}
			}
			t.mu.Unlock()
		}
	}
}

// trackWifi keeps the first-seen time of Wi-Fi Calling UEs (the SMF and the
// journal don't date them, so the time is when this reads first saw them).
func (t *sinceTracker) trackWifi(r *ranRaw) {
	if !r.ok["smf/pdu-info"] {
		return
	}
	mme, answered := mmePDNIndex(r)
	now := map[string]bool{}
	for _, p := range r.pdus {
		for _, x := range p.PDU {
			if x.APN != "" || (x.DNN == "" && x.EBI != 0) {
				if s2bSource(x.RATType, x.APN, mme[bareIMSI(p.SUPI)], answered) != "" {
					now["ue/"+ueKey("wifi", bareIMSI(p.SUPI))] = true
				}
			}
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.seen == nil {
		t.primed, t.seen = map[string]bool{}, map[string]sinceEntry{}
	}
	for k := range t.seen {
		if strings.HasPrefix(k, "ue/wifi/") && !now[k] {
			delete(t.seen, k)
		}
	}
	for k := range now {
		if _, ok := t.seen[k]; !ok {
			t.seen[k] = sinceEntry{at: r.at, src: "observed"}
		}
	}
}

// journalSince finds, newest first, the journal lines that started each
// key's radio association or UE attach/registration; keys not found get the
// unit's start time.
func (s *Service) journalSince(ctx context.Context, nf, unit string, keys map[string]string, want []string) map[string]sinceEntry {
	out := map[string]sinceEntry{}
	var start time.Time
	if s.agent != nil && unit != "" {
		uctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		if us, err := s.agent.Units(uctx, []string{unit}); err == nil && len(us) == 1 {
			start = us[0].ActiveSince
		}
		cancel()
	}
	pending := map[string]string{} // token → key
	for _, k := range want {
		pending[journalToken(k, keys[k])] = k
	}
	if lr, ok := s.agent.(LogReader); ok && unit != "" {
		var match string
		if nf == "mme" {
			match = `eNB-S1 accepted\[|\] Attach complete`
		} else {
			match = `gNB-N2 accepted\[|\] Registration complete`
		}
		q := agentapi.LogQuery{Units: []string{unit}, MaxPriority: 7, Reverse: true, Match: []string{match},
			Limit: 5000, ScanLimit: 500000, TimeLimit: 3 * time.Second}
		if !start.IsZero() {
			q.Since = start
		}
		lctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, _ = lr.Logs(lctx, q, func(e agentapi.LogEntry) error {
			for _, tok := range lineTokens(e.Message) {
				if k, ok := pending[tok]; ok {
					out[k] = sinceEntry{at: e.TS, src: "log"}
					delete(pending, tok)
				}
			}
			if len(pending) == 0 {
				return errStopLogs
			}
			return nil
		})
		cancel()
	}
	if !start.IsZero() {
		for _, k := range pending {
			out[k] = sinceEntry{at: start, src: "nf_start"}
		}
	}
	return out
}

var errStopLogs = errors.New("done")

// journalToken is what a journal line names a key by: "radio:<ip>" or
// "ue:<imsi>".
func journalToken(key, val string) string {
	if strings.HasPrefix(key, "radio/") {
		return "radio:" + val
	}
	return "ue:" + val
}

var (
	reAccepted = regexp.MustCompile(`[eg]NB-(?:S1|N2) accepted\[([^\]]+)\]`)
	reUEDone   = regexp.MustCompile(`\[(?:imsi-)?(\d{5,15})\] (?:Attach|Registration) complete`)
)

// lineTokens are the keys a journal line starts.
func lineTokens(msg string) []string {
	var out []string
	if m := reAccepted.FindStringSubmatch(msg); m != nil {
		a, _ := parsePeer("[" + m[1] + "]:0")
		out = append(out, "radio:"+a)
	}
	if m := reUEDone.FindStringSubmatch(msg); m != nil {
		out = append(out, "ue:"+m[1])
	}
	return out
}

// TrackRAN polls the info API every interval so radios and UEs get their
// "since" time; it returns when ctx ends.
func (s *Service) TrackRAN(ctx context.Context, every time.Duration) {
	if every <= 0 {
		every = 10 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		rctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		s.readRAN(rctx)
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
