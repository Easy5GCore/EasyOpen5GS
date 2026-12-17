// Package nfstatus builds the core's live status: each enabled NF's systemd
// state and listeners, RAN counters from the NFs' Prometheus metrics
// (127.0.9.<n>:9090, host-local) and the OSPF state in L3 mode. Everything
// is read-only and best effort: a source that doesn't answer shows as
// "unknown" or -1, never as an error.
package nfstatus

import (
	"context"
	"math"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/paulmataruso/easyopen5gs/internal/agentapi"
	"github.com/paulmataruso/easyopen5gs/internal/core"
	"github.com/paulmataruso/easyopen5gs/internal/network"
)

// SiteSource gives the core plan in force (the provisioner satisfies it).
type SiteSource interface {
	Applied() (*core.Site, bool)
}

// Agent is the part of the agent client the status reads.
type Agent interface {
	Units(ctx context.Context, names []string) ([]agentapi.UnitStatus, error)
	Listeners(ctx context.Context, units []string) ([]agentapi.UnitListeners, error)
}

// Routing gives FRR's routing status (network.Service; cached, so a status
// poll doesn't run vtysh each time).
type Routing interface {
	CachedRoutingStatus(ctx context.Context, maxAge time.Duration) (*network.RoutingStatus, error)
}

// CoreStatus is the core's live status.
type CoreStatus struct {
	Deployed bool           `json:"deployed"`
	Mode     string         `json:"mode" enum:"l2,l3," doc:"Networking mode of the deployed plan; empty when nothing is deployed"`
	NFs      []CoreNFStatus `json:"nfs"`
	RAN      CoreRAN        `json:"ran"`
	Diameter CoreDiameter   `json:"diameter" doc:"The HSS's and PCRF's counters (4G)"`
	OSPF     CoreOSPF       `json:"ospf"`
	BGP      CoreBGPStatus  `json:"bgp"`
}

// CoreNFStatus is one network function.
type CoreNFStatus struct {
	NF          string               `json:"nf"`
	Title       string               `json:"title"`
	Unit        string               `json:"unit"`
	Enabled     bool                 `json:"enabled" doc:"The unit starts at boot"`
	ActiveState string               `json:"active_state" doc:"systemd ActiveState; unknown when the agent didn't answer"`
	SubState    string               `json:"sub_state"`
	Since       string               `json:"since" doc:"RFC 3339 time the unit became active; empty when not active"`
	Addresses   []string             `json:"addresses" doc:"The addresses the NF serves on (metrics excluded)"`
	Listeners   []CoreListenerStatus `json:"listeners"`
}

// CoreListenerStatus is one socket an NF should have.
type CoreListenerStatus struct {
	Role      string `json:"role" doc:"sbi, gtpc, gtpu, pfcp, s1ap, ngap, diameter or metrics"`
	Proto     string `json:"proto" enum:"tcp,udp,sctp"`
	Port      int    `json:"port"`
	Address   string `json:"address"`
	Listening bool   `json:"listening" doc:"The socket is bound (TCP listening, UDP bound, SCTP endpoint)"`
}

// CoreRAN is what the RAN side looks like, from the NFs' metrics. -1 =
// unknown (NF not enabled, not running or its metrics unreachable).
type CoreRAN struct {
	ENBs     int `json:"enbs" doc:"eNodeBs connected to the MME"`
	GNBs     int `json:"gnbs" doc:"gNodeBs connected to the AMF"`
	UEs4G    int `json:"ues_4g" doc:"UEs known to the MME (enb_ue)"`
	UEs5G    int `json:"ues_5g" doc:"UEs known to the AMF (ran_ue)"`
	Sessions int `json:"sessions" doc:"Active sessions (SMF pfcp_sessions_active, else UPF session count)"`
	// Registered5G is the AMF's registered-state subscribers (all slices).
	Registered5G int `json:"registered_5g" doc:"UEs in RM-REGISTERED state at the AMF (fivegs_amffunction_rm_registeredsubnbr, all slices)"`
	Sessions4G   int `json:"sessions_4g" doc:"Sessions the MME holds (mme_session)"`
	Sessions5G   int `json:"sessions_5g" doc:"PDU sessions the AMF holds (amf_session)"`
	UPFSessions  int `json:"upf_sessions" doc:"Sessions the UPF forwards (fivegs_upffunction_upf_sessionnbr)"`
	DataUEs      int `json:"data_ues" doc:"UEs with at least one session at the SMF (ues_active)"`
	Bearers      int `json:"bearers" doc:"EPS bearers and QoS flows the SMF holds (bearers_active)"`
	PolicySess   int `json:"policy_sessions" doc:"SM policy associations at the PCF (fivegs_pcffunction_pa_sessionnbr)"`
}

// CoreDiameter is what the HSS and PCRF export: counters since the NF
// started, and the HSS's gauge. -1 = unknown (NF not enabled, not running
// or its metrics unreachable).
type CoreDiameter struct {
	HSSIMSIs     int `json:"hss_imsis" doc:"Subscribers the HSS holds a 4G context for: attached through an MME (hss_imsi)"`
	S6aAIR       int `json:"s6a_air" doc:"Authentication-Information-Requests the HSS received from the MME (s6a_rx_air): one per attach that needs fresh vectors"`
	S6aAIRErrors int `json:"s6a_air_errors" doc:"Of those, answered with an error, such as an unknown IMSI (s6a_rx_air_error)"`
	S6aULR       int `json:"s6a_ulr" doc:"Update-Location-Requests from the MME (s6a_rx_ulr): the MME fetching a subscriber's profile"`
	S6aULRErrors int `json:"s6a_ulr_errors" doc:"Of those, answered with an error (s6a_rx_ulr_error)"`
	S6aCLR       int `json:"s6a_clr" doc:"Cancel-Location-Requests the HSS sent (s6a_tx_clr): subscriber removed or moved"`
	CxRequests   int `json:"cx_requests" doc:"Cx MAR, SAR, UAR and LIR from an IMS (cx_rx_*): EasyIMS uses its own HSS, so normally 0"`
	GxCCR        int `json:"gx_ccr" doc:"Credit-Control-Requests the PCRF received on Gx from the SMF (gx_rx_ccr): one per 4G session start, update and end"`
	GxCCRErrors  int `json:"gx_ccr_errors" doc:"Of those, answered with an error (gx_rx_ccr_error)"`
	GxRAR        int `json:"gx_rar" doc:"Re-Auth-Requests the PCRF sent to the SMF (gx_tx_rar): policy pushed to a session, such as a voice bearer"`
	RxAAR        int `json:"rx_aar" doc:"AA-Requests from the P-CSCF on Rx (rx_rx_aar): EasyIMS asking for a voice or video bearer"`
	RxAARErrors  int `json:"rx_aar_errors" doc:"Of those, answered with an error (rx_rx_aar_error)"`
}

var unknownDiameter = CoreDiameter{HSSIMSIs: -1, S6aAIR: -1, S6aAIRErrors: -1, S6aULR: -1, S6aULRErrors: -1, S6aCLR: -1,
	CxRequests: -1, GxCCR: -1, GxCCRErrors: -1, GxRAR: -1, RxAAR: -1, RxAARErrors: -1}

// total reads counters as an int: -1 when the NF's metrics weren't read,
// 0 when they were but lack it (labelled counters appear on first use).
func total(m map[string]float64, names ...string) int {
	if m == nil {
		return -1
	}
	var v float64
	for _, n := range names {
		if x, ok := m[n]; ok && !math.IsNaN(x) && !math.IsInf(x, 0) && x > 0 {
			v += x
		}
	}
	return int(v + 0.5)
}

// unknownRAN is a CoreRAN with every figure unknown.
var unknownRAN = CoreRAN{ENBs: -1, GNBs: -1, UEs4G: -1, UEs5G: -1, Sessions: -1, Registered5G: -1, Sessions4G: -1,
	Sessions5G: -1, UPFSessions: -1, DataUEs: -1, Bearers: -1, PolicySess: -1}

// CoreBGPStatus is the BGP state: the sessions that carry the UE pools to the
// neighbouring routers (EasyIMS, the provider edge).
type CoreBGPStatus struct {
	Enabled   bool          `json:"enabled" doc:"FRR runs BGP with at least one neighbor"`
	ASN       uint32        `json:"asn"`
	Neighbors []CoreBGPPeer `json:"neighbors"`
}

// CoreBGPPeer is one BGP session.
type CoreBGPPeer struct {
	Address     string `json:"address"`
	Description string `json:"description"`
	RemoteAS    uint32 `json:"remote_as"`
	State       string `json:"state" doc:"Established, Active, Connect, OpenSent, OpenConfirm or Idle"`
	UpMs        int64  `json:"up_ms"`
	Received    int    `json:"received" doc:"Prefixes received"`
	Accepted    int    `json:"accepted" doc:"Prefixes accepted by the import policy"`
	Sent        int    `json:"sent" doc:"Prefixes advertised to the neighbor"`
}

// CoreOSPF is the OSPF state (L3 mode).
type CoreOSPF struct {
	Enabled    bool               `json:"enabled"`
	RouterID   string             `json:"router_id"`
	Neighbors  []CoreOSPFNeighbor `json:"neighbors"`
	Advertised []string           `json:"advertised" doc:"Prefixes the plan advertises (the NF /32s)"`
}

// CoreOSPFNeighbor is one OSPF neighbor.
type CoreOSPFNeighbor struct {
	ID      string `json:"id"`
	Address string `json:"address"`
	// State is FRR's "state/role" form when the role is known, so the
	// Overview tells 2-Way between two DROthers (normal) from 2-Way toward
	// the DR (not up yet).
	State     string `json:"state" doc:"The neighbor state with its role on the link when known, as FRR shows it: Full/DR, 2-Way/DROther, ExStart/Backup; Full and 2-Way/DROther are up"`
	Interface string `json:"interface"`
}

// titles are the NFs' display names.
var titles = map[string]string{
	"mme": "MME", "sgwc": "SGW-C", "sgwu": "SGW-U", "smf": "SMF", "upf": "UPF", "hss": "HSS", "pcrf": "PCRF",
	"amf": "AMF", "nrf": "NRF", "scp": "SCP", "ausf": "AUSF", "udm": "UDM", "udr": "UDR", "pcf": "PCF",
	"nssf": "NSSF", "bsf": "BSF",
}

// Title is an NF's display name.
func Title(nf string) string {
	if t, ok := titles[nf]; ok {
		return t
	}
	return strings.ToUpper(nf)
}

// Service reads the status.
type Service struct {
	agent   Agent
	routing Routing
	sites   SiteSource
	scrape  func(ctx context.Context, url string) ([]byte, error)
	// RoutingMaxAge is how old a cached routing status may be (the network
	// service refreshes it every 10 s while OSPF runs).
	RoutingMaxAge time.Duration

	hmu  sync.Mutex
	hist *history // the Overview's samples (Record)
	acks AckStore // crash acknowledgements
	cc   crashCache

	ic    infoCache    // the last info API read (RAN)
	since sinceTracker // when radios and UEs were first seen
}

// New returns a status reader; any source may be nil.
func New(agent Agent, routing Routing, sites SiteSource) *Service {
	return &Service{agent: agent, routing: routing, sites: sites, scrape: httpScrape, RoutingMaxAge: 30 * time.Second}
}

// SetSites sets the plan source (the provisioner, once it exists).
func (s *Service) SetSites(src SiteSource) { s.sites = src }

// Status reads the live status.
func (s *Service) Status(ctx context.Context) *CoreStatus {
	st, _ := s.status(ctx)
	return st
}

// status reads the live status and returns the metrics it scraped, by NF.
func (s *Service) status(ctx context.Context) (*CoreStatus, map[string]map[string]float64) {
	out := &CoreStatus{NFs: []CoreNFStatus{}, RAN: unknownRAN, Diameter: unknownDiameter,
		OSPF: CoreOSPF{Neighbors: []CoreOSPFNeighbor{}, Advertised: []string{}},
		BGP:  CoreBGPStatus{Neighbors: []CoreBGPPeer{}}}
	var site *core.Site
	if s.sites != nil {
		if st, ok := s.sites.Applied(); ok && st != nil {
			site = st
		}
	}
	var nfs []string
	expected := map[string][]core.ListenerBinding{}
	if site != nil {
		out.Deployed, out.Mode = true, site.Network.Mode
		nfs = core.EnabledNFs(site.CoreType)
		for _, l := range core.Listeners(*site) {
			expected[l.NF] = append(expected[l.NF], l)
		}
	} else {
		nfs = core.AllNFs()
	}
	units := make([]string, len(nfs))
	for i, nf := range nfs {
		units[i] = core.Unit(nf)
	}

	var (
		wg       sync.WaitGroup
		states   map[string]agentapi.UnitStatus
		socks    map[string][]agentapi.Listener
		metrics  = map[string]map[string]float64{}
		mmu      sync.Mutex
		routing  *network.RoutingStatus
		routeErr error
	)
	if s.agent != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if us, err := s.agent.Units(ctx, units); err == nil {
				states = map[string]agentapi.UnitStatus{}
				for _, u := range us {
					states[u.Name] = u
				}
			}
		}()
		if site != nil {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if ls, err := s.agent.Listeners(ctx, units); err == nil {
					socks = map[string][]agentapi.Listener{}
					for _, u := range ls {
						socks[u.Unit] = u.Listeners
					}
				}
			}()
		}
	}
	for _, nf := range []string{"mme", "amf", "smf", "upf", "pcf", "hss", "pcrf"} {
		addr := metricsEndpoint(expected[nf])
		if addr == "" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sctx, cancel := context.WithTimeout(ctx, time.Second)
			defer cancel()
			b, err := s.scrape(sctx, "http://"+addr+"/metrics")
			if err != nil {
				return
			}
			m := ParseMetrics(b)
			mmu.Lock()
			metrics[nf] = m
			mmu.Unlock()
		}()
	}
	l3 := site != nil && site.Network.Mode == core.ModeL3
	if site != nil && s.routing != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			routing, routeErr = s.routing.CachedRoutingStatus(ctx, s.RoutingMaxAge)
		}()
	}
	wg.Wait()

	for i, nf := range nfs {
		n := CoreNFStatus{NF: nf, Title: Title(nf), Unit: units[i], ActiveState: "unknown",
			Addresses: []string{}, Listeners: []CoreListenerStatus{}}
		if states != nil {
			if u, ok := states[units[i]]; ok {
				n.ActiveState, n.SubState = u.ActiveState, u.SubState
				n.Enabled = strings.HasPrefix(u.UnitFileState, "enabled")
				if u.ActiveState == "active" && !u.ActiveSince.IsZero() {
					n.Since = u.ActiveSince.UTC().Format(time.RFC3339)
				}
			}
		}
		obs := socks[units[i]]
		seen := map[string]bool{}
		for _, l := range expected[nf] {
			if l.Role != "metrics" && l.Address != "" && !seen[l.Address] {
				seen[l.Address] = true
				n.Addresses = append(n.Addresses, l.Address)
			}
			ls := CoreListenerStatus{Role: l.Role, Proto: l.Proto, Port: l.Port, Address: l.Address}
			switch {
			case socks == nil:
				ls.Listening = false // the agent didn't answer
			default:
				ls.Listening = bound(l, obs)
			}
			n.Listeners = append(n.Listeners, ls)
		}
		out.NFs = append(out.NFs, n)
	}

	out.RAN.ENBs = gauge(metrics["mme"], "enb")
	out.RAN.UEs4G = gauge(metrics["mme"], "enb_ue")
	out.RAN.GNBs = gauge(metrics["amf"], "gnb")
	out.RAN.UEs5G = gauge(metrics["amf"], "ran_ue")
	if out.RAN.Sessions = gauge(metrics["smf"], "pfcp_sessions_active"); out.RAN.Sessions < 0 {
		out.RAN.Sessions = gauge(metrics["upf"], "fivegs_upffunction_upf_sessionnbr")
	}
	out.RAN.Registered5G = gauge(metrics["amf"], "fivegs_amffunction_rm_registeredsubnbr")
	out.RAN.Sessions4G = gauge(metrics["mme"], "mme_session")
	out.RAN.Sessions5G = gauge(metrics["amf"], "amf_session")
	out.RAN.UPFSessions = gauge(metrics["upf"], "fivegs_upffunction_upf_sessionnbr")
	out.RAN.DataUEs = gauge(metrics["smf"], "ues_active")
	out.RAN.Bearers = gauge(metrics["smf"], "bearers_active")
	out.RAN.PolicySess = gauge(metrics["pcf"], "fivegs_pcffunction_pa_sessionnbr")
	if h := metrics["hss"]; h != nil {
		out.Diameter.HSSIMSIs = gauge(h, "hss_imsi")
		out.Diameter.S6aAIR, out.Diameter.S6aAIRErrors = total(h, "s6a_rx_air"), total(h, "s6a_rx_air_error")
		out.Diameter.S6aULR, out.Diameter.S6aULRErrors = total(h, "s6a_rx_ulr"), total(h, "s6a_rx_ulr_error")
		out.Diameter.S6aCLR = total(h, "s6a_tx_clr")
		out.Diameter.CxRequests = total(h, "cx_rx_mar", "cx_rx_sar", "cx_rx_uar", "cx_rx_lir")
	}
	if p := metrics["pcrf"]; p != nil {
		out.Diameter.GxCCR, out.Diameter.GxCCRErrors = total(p, "gx_rx_ccr"), total(p, "gx_rx_ccr_error")
		out.Diameter.GxRAR = total(p, "gx_tx_rar")
		out.Diameter.RxAAR, out.Diameter.RxAARErrors = total(p, "rx_rx_aar"), total(p, "rx_rx_aar_error")
	}

	if routeErr == nil && routing != nil && routing.BGP != nil && len(routing.BGP.Neighbors) > 0 {
		out.BGP.Enabled, out.BGP.ASN = true, routing.BGP.ASN
		for _, nb := range routing.BGP.Neighbors {
			out.BGP.Neighbors = append(out.BGP.Neighbors, CoreBGPPeer{Address: nb.Address, Description: nb.Description,
				RemoteAS: nb.RemoteAS, State: nb.State, UpMs: nb.UpMs, Received: nb.Received, Accepted: nb.Accepted, Sent: nb.Sent})
		}
		sort.SliceStable(out.BGP.Neighbors, func(i, j int) bool { return out.BGP.Neighbors[i].Address < out.BGP.Neighbors[j].Address })
	}

	if l3 {
		out.OSPF.Enabled = true
		if adv := core.Network(*site).Advertise; adv != nil {
			out.OSPF.Advertised = append(out.OSPF.Advertised, adv...)
		}
		if t := core.Network(*site).Transit; t != nil {
			out.OSPF.RouterID = t.RouterID
		}
		if routeErr == nil && routing != nil {
			if routing.RouterID != "" {
				out.OSPF.RouterID = routing.RouterID
			}
			if routing.OSPF != nil {
				for _, nb := range routing.OSPF.Neighbors {
					if nb.IPv6 {
						continue
					}
					state := nb.State
					if nb.Role != "" && nb.Role != "-" && !strings.Contains(state, "/") {
						state += "/" + nb.Role
					}
					out.OSPF.Neighbors = append(out.OSPF.Neighbors, CoreOSPFNeighbor{ID: nb.RouterID, Address: nb.Address,
						State: state, Interface: nb.Interface})
				}
				sort.SliceStable(out.OSPF.Neighbors, func(i, j int) bool { return out.OSPF.Neighbors[i].ID < out.OSPF.Neighbors[j].ID })
			}
		}
	}
	return out, metrics
}

// metricsEndpoint is host:port of an NF's metrics listener ("" if none).
func metricsEndpoint(ls []core.ListenerBinding) string {
	for _, l := range ls {
		if l.Role == "metrics" && l.Address != "" && l.Port > 0 {
			// The plan's own metrics address (127.0.9.<n> today; any
			// address the plan gives, should the metrics move).
			a, err := netip.ParseAddr(l.Address)
			if err != nil || a.IsUnspecified() {
				return ""
			}
			return netip.AddrPortFrom(a, uint16(l.Port)).String()
		}
	}
	return ""
}

// bound reports whether an expected listener is among the unit's sockets
// (on its address or a wildcard).
func bound(l core.ListenerBinding, obs []agentapi.Listener) bool {
	want, _ := netip.ParseAddr(l.Address)
	for _, o := range obs {
		if o.Proto != l.Proto || int(o.Port) != l.Port {
			continue
		}
		got, err := netip.ParseAddr(o.Addr)
		if err != nil || got.IsUnspecified() {
			return true
		}
		if got.Unmap() == want.Unmap() {
			return true
		}
	}
	return false
}

// gauge reads a metric as an int, -1 when unknown.
func gauge(m map[string]float64, name string) int {
	v, ok := m[name]
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return -1
	}
	return int(v + 0.5)
}
