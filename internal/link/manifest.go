// Package link is the core side of the EasyIMS ⇄ EasyOpen5GS link: pairing,
// the two manifests, the link plan (the plan in force plus the IMS
// sub-document the IMS manifest asks for), applying it through the core's
// own preview → job → history pipeline, the heartbeat and checks, the
// subscriber actions (ims-access, the MME/AMF restart) and unlinking.
//
// Only EasyIMS calls; EasyOpen5GS never holds credentials for EasyIMS. The
// link writes only the core plan's ims sub-document (and the DNNs it
// ensures), never the rest of the site, and never the operator's draft
// except by rebasing its ims part after a link deployment.
package link

import (
	"github.com/Easy5GCore/EasyOpen5GS/internal/cluster"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

// SchemaVersion is the manifest schema this core speaks; APIVersions the
// link API versions.
const SchemaVersion = 1

// APIVersions are the link API versions this core speaks.
var APIVersions = []int{1}

// PLMN is a mobile country and network code.
type PLMN struct {
	MCC string `json:"mcc" example:"001" doc:"Mobile country code (3 digits)"`
	MNC string `json:"mnc" example:"01" doc:"Mobile network code (2 or 3 digits, leading zeros kept)"`
}

// Product identifies an appliance.
type Product struct {
	Name    string `json:"name" example:"EasyIMS"`
	Version string `json:"version" example:"1.0.0"`
	LinkAPI []int  `json:"link_api" doc:"Link API versions the appliance speaks" example:"[1]"`
}

// ---------------------------------------------------------------- IMS manifest

// IMSManifest is what EasyIMS has and needs from the core (the body of
// PUT /link/ims). Unknown fields are ignored; fields are only added within
// a schema version.
type IMSManifest struct {
	_          struct{} `json:"-" additionalProperties:"true"`
	SchemaVer  int      `json:"schema" example:"1" doc:"Manifest schema version; this core speaks 1"`
	Kind       string   `json:"kind" example:"easyims.ims" doc:"Always easyims.ims"`
	InstanceID string   `json:"instance_id" example:"2b7f1e0a-58e4-4f0f-8a5e-0d4b1f6c9e77" doc:"EasyIMS's instance ID (stable across restarts)"`
	Revision   int64    `json:"revision" example:"17" doc:"Increases whenever the manifest's content changes"`
	Product    Product  `json:"product"`
	UIURL      string   `json:"ui_url" required:"false" example:"https://ims.example.net:8443/" doc:"EasyIMS's web UI (shown as Open EasyIMS)"`
	PLMN       PLMN     `json:"plmn" doc:"Must equal the core's PLMN (link.plmn_mismatch otherwise)"`
	IMSDomain  string   `json:"ims_domain" example:"ims.mnc001.mcc001.3gppnetwork.org" doc:"The IMS home domain; v1 supports ims.mnc<MNC>.mcc<MCC>.3gppnetwork.org only (another value is a warning)"`
	Access     struct {
		_      struct{} `json:"-" additionalProperties:"true"`
		VoLTE  bool     `json:"volte"`
		VoNR   bool     `json:"vonr"`
		VoWiFi bool     `json:"vowifi"`
	} `json:"access" required:"false" doc:"Which accesses EasyIMS serves (informative)"`
	PCSCF struct {
		_        struct{} `json:"-" additionalProperties:"true"`
		IPv4     []string `json:"ipv4" minItems:"1" maxItems:"4" example:"[\"192.0.2.70\"]" doc:"P-CSCF addresses handed to UEs on the ims DNN (PCO/ePCO, APCO)"`
		IPv6     []string `json:"ipv6" required:"false" doc:"IPv6 P-CSCF addresses: not rendered in v1 (a warning)"`
		Identity string   `json:"identity" example:"pcscf.ims.mnc001.mcc001.3gppnetwork.org" doc:"The P-CSCF's Diameter identity: the PCRF's Rx peer"`
	} `json:"pcscf"`
	Rx  IMSRx  `json:"rx" doc:"Rx (VoLTE): where the PCRF connects to the P-CSCF"`
	N5  IMSN5  `json:"n5" doc:"N5 (VoNR): the P-CSCF reaches the PCF through the SCP"`
	DNS IMSDNS `json:"dns" doc:"EasyIMS's DNS: the core delegates the IMS zones to it"`
	// N5QoSProfiles are the qosReference values EasyIMS's P-CSCF sends.
	N5QoSProfiles []QoSProfile `json:"n5_qos_profiles" required:"false" doc:"The N5 qosReference values EasyIMS sends and the 5QI each stands for; v1 renders qosVoNR → 5QI 1 (others warn link.qos_profile_unsupported)"`
	SMSC          *IMSSMSC     `json:"smsc" required:"false" nullref:"true" doc:"SMS over IMS: the HSS's sms_over_ims. null or enabled=false clears it"`
	EPDG          *IMSEPDG     `json:"epdg" required:"false" nullref:"true" doc:"VoWiFi: the ePDG's AAA server (the HSS and SMF peer with it); null: none"`
	BGP           IMSBGP       `json:"bgp" doc:"EasyIMS's BGP speaker: the core adds it as a neighbor and announces its UE pools to it"`
	DNNsRequested []DNNRequest `json:"dnns_requested" doc:"DNNs EasyIMS needs: purpose ims (signalling, no NAT, MTU 1380) and ut (XCAP)"`
	Networks      []string     `json:"networks" required:"false" maxItems:"8" example:"[\"192.0.2.0/27\",\"192.0.2.64/27\"]" doc:"EasyIMS's IPv4 prefixes, reached from every DNN without NAT"`
	ReceivePools  string       `json:"receive_pools" required:"false" enum:"all,ims_only" example:"all" doc:"all (default): every DNN pool is announced to EasyIMS; ims_only: the pools of the requested DNNs"`
	Metrics       struct {
		_      struct{} `json:"-" additionalProperties:"true"`
		Wanted bool     `json:"wanted" doc:"Ask the core to share its NF metrics with EasyIMS (the core's administrator may refuse)"`
	} `json:"metrics" required:"false"`
	Sources []string `json:"sources" example:"[\"192.0.2.10\",\"192.0.2.70\",\"192.0.2.72\",\"192.0.2.74\"]" doc:"Every IPv4 address EasyIMS sends from; the core fills in any address above that is missing and warns"`
	OCS     *IMSOCS  `json:"ocs" required:"false" nullref:"true" doc:"EasyIMS's OCS (informative: shown as a suggestion for the SMF's Gy)"`
}

// IMSRx is the P-CSCF's Rx endpoint.
type IMSRx struct {
	_       struct{} `json:"-" additionalProperties:"true"`
	Enabled bool     `json:"enabled" doc:"Rx on (VoLTE)"`
	Address string   `json:"address" required:"false" example:"192.0.2.74" doc:"The P-CSCF's Rx (Diameter) address"`
	Port    int      `json:"port" required:"false" example:"3871" doc:"The P-CSCF's Diameter port"`
	Realm   string   `json:"realm" required:"false" example:"ims.mnc001.mcc001.3gppnetwork.org"`
}

// IMSN5 is the P-CSCF's N5 side.
type IMSN5 struct {
	_             struct{} `json:"-" additionalProperties:"true"`
	Enabled       bool     `json:"enabled" doc:"N5 on (VoNR)"`
	NotifyAddress string   `json:"notify_address" required:"false" example:"192.0.2.74" doc:"Where the PCF sends its notifications"`
	NotifyPort    int      `json:"notify_port" required:"false" example:"7777"`
}

// IMSDNS is EasyIMS's DNS.
type IMSDNS struct {
	_          struct{} `json:"-" additionalProperties:"true"`
	Servers    []string `json:"servers" example:"[\"192.0.2.72\"]" doc:"EasyIMS's DNS servers (v1 delegates to the first)"`
	Zones      []string `json:"zones" required:"false" doc:"The zones EasyIMS serves (the IMS domain and the public IMS zone)"`
	UEResolver string   `json:"ue_resolver" required:"false" example:"192.0.2.72" doc:"The DNS the ims and xcap DNNs hand to UEs; default servers[0]"`
	Delegation string   `json:"delegation" required:"false" enum:"ns,forward" example:"ns" doc:"ns (v1): the core delegates the IMS zones by NS records with glue"`
}

// QoSProfile is one N5 qosReference.
type QoSProfile struct {
	Reference string `json:"reference" example:"qosVoNR" doc:"The qosReference the P-CSCF sends"`
	QoSIndex  int    `json:"qos_index" example:"1" doc:"The 5QI it stands for"`
}

// IMSSMSC is EasyIMS's SMSC.
type IMSSMSC struct {
	Enabled bool   `json:"enabled"`
	SIPURI  string `json:"sip_uri" example:"sip:smsc.ims.mnc001.mcc001.3gppnetwork.org:7090;transport=tcp" doc:"Where the S-CSCF routes SIP MESSAGE for SMS over IMS"`
}

// IMSEPDG is the ePDG next to EasyIMS (VoWiFi).
type IMSEPDG struct {
	AAA        []IMSAAA `json:"aaa" maxItems:"4" doc:"The AAA servers the HSS (SWx) and SMF (S6b) peer with"`
	SWuAddress string   `json:"swu_address" required:"false" doc:"The ePDG's public address (not published by the core in v1; a warning)"`
	S2bSources []string `json:"s2b_sources" required:"false" doc:"The ePDG's S2b sources (added to the core's EasyIMS sources)"`
}

// IMSAAA is one AAA server.
type IMSAAA struct {
	Identity string `json:"identity" example:"aaa.epc.mnc001.mcc001.3gppnetwork.org"`
	Address  string `json:"address" example:"192.0.2.80"`
	Port     int    `json:"port" required:"false" example:"3868" doc:"0 or absent: 3868"`
}

// IMSBGP is EasyIMS's BGP speaker.
type IMSBGP struct {
	_            struct{} `json:"-" additionalProperties:"true"`
	ASN          uint32   `json:"asn" example:"64512" doc:"EasyIMS's AS (not the core's: no iBGP in v1)"`
	Address      string   `json:"address" example:"192.0.2.10" doc:"EasyIMS's BGP address"`
	BFD          bool     `json:"bfd" doc:"Run BFD on the session"`
	Multihop     int      `json:"multihop" required:"false" doc:"0: on a connected subnet; 2-255: that many hops away (needs update_source on the core's side)"`
	UpdateSource string   `json:"update_source" required:"false" doc:"The core's local address for a multihop session"`
}

// DNNRequest is a DNN EasyIMS needs.
type DNNRequest struct {
	Name       string      `json:"name" example:"ims" pattern:"^[a-z0-9]([a-z0-9.-]{0,61}[a-z0-9])?$"`
	Purpose    string      `json:"purpose" enum:"ims,ut" example:"ims" doc:"ims: IMS signalling (own pool, no NAT, MTU 1380, QCI 5); ut: XCAP (own pool, NAT toward the internet only)"`
	IPv6       bool        `json:"ipv6" required:"false" doc:"IPv6 pool wanted (not in v1: a warning)"`
	MTU        int         `json:"mtu" required:"false" example:"1380" doc:"MTU handed to UEs, 1280-1500 (the SMF has one MTU for every DNN: the smallest wins)"`
	DefaultQoS *DefaultQoS `json:"default_qos" required:"false" nullref:"true" doc:"The default bearer QoS of this DNN's subscriber sessions"`
	VoiceQCI   []int       `json:"voice_qci" required:"false" example:"[1,2]" doc:"PCC rule templates added to the ims session by ims-access (QCI 1 voice, 2 video)"`
}

// DefaultQoS is a default bearer's QoS.
type DefaultQoS struct {
	QCI         int `json:"qci" example:"5"`
	ARPPriority int `json:"arp_priority" example:"1"`
}

// IMSOCS is EasyIMS's OCS.
type IMSOCS struct {
	Identity string `json:"identity"`
	Address  string `json:"address"`
}

// ---------------------------------------------------------------- core manifest

// CoreManifest is what the core has and will have (GET /link/manifest).
// It never contains secrets, subscriber data or file contents.
type CoreManifest struct {
	SchemaVer   int            `json:"schema" example:"1"`
	Kind        string         `json:"kind" example:"easyopen5gs.core"`
	InstanceID  string         `json:"instance_id" example:"8d0c5a8e-3c1e-4a8e-9a43-1f0d6f5b2c11"`
	Revision    int64          `json:"revision" example:"42" doc:"Increases whenever the content changes (generated_at, pending and time are not content)"`
	GeneratedAt string         `json:"generated_at" example:"2026-12-17T08:00:00Z"`
	Product     CoreProduct    `json:"product"`
	UIURL       string         `json:"ui_url" example:"https://core.example.net:8443/"`
	Deployed    bool           `json:"deployed" doc:"A plan is in force; false: the manifest describes the draft"`
	CoreType    string         `json:"core_type" enum:"4g,5g,both"`
	Mode        string         `json:"mode" enum:"l2,l3"`
	PLMN        PLMN           `json:"plmn"`
	Domains     CoreDomains    `json:"domains"`
	DNS         CoreDNS        `json:"dns"`
	Rx          CoreRx         `json:"rx"`
	N5          CoreN5         `json:"n5"`
	HSS         CoreHSS        `json:"hss"`
	DNNs        []CoreDNN      `json:"dnns"`
	BGP         CoreBGP        `json:"bgp"`
	UERouting   CoreUERouting  `json:"ue_routing"`
	Egress      []string       `json:"egress_sources" doc:"Source addresses the core's traffic to EasyIMS can have (PCRF, PCF, BIND, BGP)"`
	Caps        Capabilities   `json:"capabilities"`
	S2b         CoreS2b        `json:"s2b"`
	Metrics     []MetricsURL   `json:"metrics" doc:"Prometheus endpoints EasyIMS may scrape (open to EasyIMS's sources only); empty when not shared"`
	Pending     Pending        `json:"pending"`
	Time        TimeStatus     `json:"time"`
	NTP         CoreNTP        `json:"ntp" doc:"The core's NTP service: EasyIMS's hosts take their time from it"`
	Dashboards  []Dashboard    `json:"dashboards"`
	Warnings    []ManifestNote `json:"warnings" doc:"Why something EasyIMS asked for is not offered (metrics in L2, ...)"`
	// APINodes are the API endpoints of a high-availability pair's nodes.
	APINodes []CoreAPINode `json:"api_nodes" doc:"A high-availability pair's nodes: where each node's API answers and the CA its certificate chains to, so the link can follow the active node (only the active one serves the link API; the standby answers 503 ha.standby). Empty on a single node, and the peer is listed once this node has read and verified its record."`
	// Pair is the high-availability pair's state for EasyIMS's HA page.
	Pair *PairReport `json:"pair,omitempty" required:"false" doc:"A high-availability pair: both nodes' roles, the pair's link, heartbeat and replication, and its service /32s with the node that announces them (status: not part of the content hash). Absent on a single node."`
	// Cluster is the whole stack's pairs for every product's HA page.
	Cluster *cluster.Model `json:"cluster,omitempty" required:"false" doc:"The EasyCore cluster as this core sees it: the core, EasyIMS, ePDG and EasyDNS pairs with their nodes, roles and floating addresses, for every product's HA page (status: not part of the content hash or the ETag)"`
}

// CoreAPINode is one node of a high-availability pair as the link client
// reaches it.
type CoreAPINode struct {
	Node     string `json:"node" enum:"a,b"`
	Hostname string `json:"hostname,omitempty" required:"false"`
	URL      string `json:"url" doc:"https://host:port of the node's API"`
	CAPEM    string `json:"ca_pem" doc:"The node's appliance CA certificate (PEM): pin it for this URL"`
	Role     string `json:"role" enum:"active,standby,promoting,demoting,fault,unknown" doc:"The node's role when the manifest was built (status: not part of the content hash)"`
}

// CoreProduct names this appliance and the core it runs.
type CoreProduct struct {
	Name      string         `json:"name" example:"EasyOpen5GS"`
	Version   string         `json:"version" example:"1.0.0"`
	LinkAPI   []int          `json:"link_api" example:"[1]"`
	CoreBuild core.BuildInfo `json:"core_build"`
}

// CoreDomains are the core's 3GPP domains.
type CoreDomains struct {
	EPC    string `json:"epc" example:"epc.mnc001.mcc001.3gppnetwork.org"`
	FiveGC string `json:"5gc" example:"5gc.mnc001.mcc001.3gppnetwork.org"`
	IMS    string `json:"ims" example:"ims.mnc001.mcc001.3gppnetwork.org"`
}

// CoreDNS is the core's DNS.
type CoreDNS struct {
	Mode        string       `json:"mode" enum:"local,easydns" doc:"The core's own DNS mode: local (its BIND serves the zones) or easydns (handed over: EasyDNS alone serves them, BIND is a forward-only cache)"`
	EasyDNS     *EasyDNSInfo `json:"easydns,omitempty" required:"false" doc:"The EasyDNS this core owns (absent: none)"`
	Servers     []string     `json:"servers" doc:"Where EasyIMS forwards the epc/5gc zones: the IMS-facing address in L2, BIND's own /32 (network.l3.dns_address, advertised into OSPF) in L3; empty: the core's DNS answers only itself (EasyIMS keeps its own copies with this manifest's addresses)"`
	Zones       []string     `json:"zones"`
	Delegations []Delegation `json:"delegations"`
}

// Delegation is an NS delegation of an IMS zone to EasyIMS's DNS.
type Delegation struct {
	Zone   string   `json:"zone" example:"ims.mnc001.mcc001.3gppnetwork.org"`
	Parent string   `json:"parent" example:"mnc001.mcc001.3gppnetwork.org"`
	NS     []NSGlue `json:"ns"`
	Method string   `json:"method" example:"ns"`
}

// NSGlue is a name server with its glue address.
type NSGlue struct {
	Name    string `json:"name" example:"ns.ims.mnc001.mcc001.3gppnetwork.org"`
	Address string `json:"address" example:"192.0.2.72"`
}

// CoreRx is the PCRF's Rx side.
type CoreRx struct {
	Available      bool   `json:"available" doc:"The core has a PCRF (4G)"`
	PCRFIdentity   string `json:"pcrf_identity" example:"pcrf.epc.mnc001.mcc001.3gppnetwork.org"`
	Realm          string `json:"realm" example:"epc.mnc001.mcc001.3gppnetwork.org"`
	Address        string `json:"address" example:"192.0.2.100"`
	Port           int    `json:"port" example:"3868"`
	Transport      string `json:"transport" example:"tcp"`
	Reachable      bool   `json:"reachable" doc:"false: the PCRF listens on loopback only (L2 without an IMS-facing address); it still connects out to the P-CSCF"`
	PeerConfigured string `json:"peer_configured" doc:"The P-CSCF identity the PCRF peers with (in force)"`
}

// CoreN5 is the N5 side (SCP and PCF).
type CoreN5 struct {
	Available     bool     `json:"available" doc:"The core has 5G and EasyIMS can reach its SCP"`
	SCP           SBIPeer  `json:"scp"`
	PCF           SBIPeer  `json:"pcf"`
	NRF           SBIPeer  `json:"nrf"`
	QoSReferences []string `json:"qos_references" example:"[\"qosVoNR\"]" doc:"qosReference values the PCF knows"`
}

// SBIPeer is an SBI endpoint.
type SBIPeer struct {
	Name    string `json:"name" example:"scp.5gc.mnc001.mcc001.3gppnetwork.org"`
	Address string `json:"address,omitempty" example:"192.0.2.101"`
	Port    int    `json:"port,omitempty" example:"7777"`
	Scheme  string `json:"scheme,omitempty" example:"http"`
}

// CoreHSS is what the HSS offers EasyIMS.
type CoreHSS struct {
	SMSOverIMS string         `json:"sms_over_ims" doc:"The HSS's sms_over_ims (in force)"`
	AAAPeers   []core.AAAPeer `json:"aaa_peers"`
}

// CoreDNN is one DNN of the core.
type CoreDNN struct {
	Name       string      `json:"name" example:"ims"`
	IPv4Pool   string      `json:"ipv4_pool" example:"203.0.113.128/26"`
	IPv6Pool   string      `json:"ipv6_pool" example:""`
	NAT        bool        `json:"nat"`
	NATExempt  []string    `json:"nat_exempt" doc:"Destinations the masquerade rule skips (every EasyIMS address)"`
	Announced  bool        `json:"announced" doc:"The pool is announced to EasyIMS over BGP"`
	Purpose    string      `json:"purpose" enum:",ims,ut"`
	PCSCF      []string    `json:"pcscf"`
	UEDNS      []string    `json:"ue_dns"`
	MTU        int         `json:"mtu" example:"1380"`
	DefaultQoS *DefaultQoS `json:"default_qos,omitempty" required:"false"`
}

// CoreUERouting says how the UE pools are reached from EasyIMS: the pools and
// the core address that is their next hop. EasyIMS proposes static routes
// from it when the core does not announce the pools itself.
type CoreUERouting struct {
	AnnouncesBGP bool     `json:"announces_bgp" doc:"The core announces its UE pools to EasyIMS over BGP (EasyIMS learns them; no static route is needed)"`
	NextHop      string   `json:"next_hop" example:"203.0.113.101" doc:"The UPF's address: the next hop for every UE pool. Empty when the core has no address of its own for it"`
	Pools        []string `json:"pools" doc:"Every DNN's IPv4 UE pool, in the DNN order"`
	// NextHopFloating: an HA pair's NF addresses float to the active node.
	NextHopFloating bool `json:"next_hop_floating" doc:"The core is a high-availability pair: next_hop is a floating address that only the active node holds and announces (OSPF). A fallback route to the pools must reach it through the routing table (resolved recursively), never through one node's own address. False on a single node"`
}

// CoreBGP is the core's BGP speaker.
type CoreBGP struct {
	LocalASN         uint32        `json:"local_asn" example:"64513"`
	RouterID         string        `json:"router_id" example:"192.0.2.20"`
	PeeringAddresses []string      `json:"peering_addresses" example:"[\"192.0.2.20\"]" doc:"The core's addresses EasyIMS peers with: one per node (nodes has the details), node a's first"`
	Announced        []string      `json:"announced" doc:"The UE pools announced to EasyIMS"`
	BFD              bool          `json:"bfd"`
	Neighbors        []CoreBGPPeer `json:"neighbors"`
	Nodes            []CoreBGPNode `json:"nodes" doc:"The core's BGP speakers EasyIMS peers with, one per node: both nodes of a high-availability pair (each sources its session from its own address, and only the active node announces the UE pools), or the single node. EasyIMS adds a neighbor for each. Empty when the core has no BGP session to EasyIMS"`
}

// CoreBGPNode is one node's BGP speaker toward EasyIMS.
type CoreBGPNode struct {
	Node     string `json:"node" enum:",a,b" example:"a" doc:"The node's id in a high-availability pair; empty on a single node (and for a floating source address)"`
	Hostname string `json:"hostname,omitempty" required:"false" example:"core-a" doc:"The node's host name (pairs only)"`
	Address  string `json:"address" example:"192.0.2.20" doc:"The address this node's session with EasyIMS comes from (its update source): EasyIMS's neighbor address for this node"`
	ASN      uint32 `json:"asn" example:"64513" doc:"The node's AS: the core's (both nodes of a pair share it)"`
	Role     string `json:"role" enum:"single,floating,active,standby,promoting,demoting,fault,unknown" example:"active" doc:"single: not a pair. floating: the address floats to the active node (one session, whichever node is active). Otherwise the node's high-availability role as the answering node knows it now; unknown when its status is stale or the peer is not heard. Status, not content: a change does not raise the revision"`
}

// CoreBGPPeer is one neighbor with its session state.
type CoreBGPPeer struct {
	Address   string `json:"address" example:"192.0.2.10"`
	RemoteASN uint32 `json:"remote_asn" example:"64512"`
	State     string `json:"state" example:"Established"`
	Link      bool   `json:"link" doc:"This neighbor is EasyIMS (from the link)"`
}

// Capabilities are what the core can do for the IMS.
type Capabilities struct {
	Rx                bool     `json:"rx"`
	N5                bool     `json:"n5"`
	IMSVoPS4G         bool     `json:"ims_vops_4g"`
	IMSVoPS5G         bool     `json:"ims_vops_5g"`
	S2b               bool     `json:"s2b"`
	SWxPeers          []string `json:"swx_peers"`
	S6bPeers          []string `json:"s6b_peers"`
	EPDGNamePublished bool     `json:"epdg_name_published"`
	QoSProfiles       bool     `json:"qos_profiles"`
	SMSOverIMS        bool     `json:"sms_over_ims"`
	RestartMobility   bool     `json:"restart_mobility"`
	UELookup          bool     `json:"ue_lookup" doc:"GET /link/ue-lookup?ip= names the UE behind an address (needs subscribers.read)"`
	Gy                bool     `json:"gy"`
	Emergency         bool     `json:"emergency"`
	N26               bool     `json:"n26"`
	IMSFacing         bool     `json:"ims_facing" doc:"EasyIMS can reach the PCRF, SCP and DNS (L3, or L2 with an IMS-facing address)"`
}

// CoreS2b are the S2b endpoints (VoWiFi).
type CoreS2b struct {
	SMFGTPCAddress string `json:"smf_gtpc_address"`
	UPFGTPUAddress string `json:"upf_gtpu_address"`
}

// MetricsURL is one NF's Prometheus endpoint.
type MetricsURL struct {
	NF  string `json:"nf" example:"smf"`
	URL string `json:"url" example:"http://192.0.2.104:9090/metrics"`
}

// Pending are actions waiting on the core.
type Pending struct {
	RestartMobility bool   `json:"restart_mobility" doc:"Subscriber DNN changes made through the link wait for the MME/AMF restart"`
	Since           string `json:"since,omitempty" required:"false"`
}

// TimeStatus is the core's clock.
// CoreNTP is where the core serves NTP (chrony on its NTP service
// address): EasyIMS's hosts take their time from it, so the core and the
// IMS stamp calls, charging records and traces from one clock.
type CoreNTP struct {
	Servers []string `json:"servers" doc:"The NTP service addresses; empty when the plan has none"`
}

type TimeStatus struct {
	Synchronised bool     `json:"synchronised"`
	OffsetMs     float64  `json:"offset_ms"`
	Sources      []string `json:"sources"`
}

// Dashboard is a Grafana dashboard.
type Dashboard struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// ManifestNote explains a refusal or limitation.
type ManifestNote struct {
	Code    string `json:"code" example:"link.metrics_unavailable"`
	Message string `json:"message"`
}
