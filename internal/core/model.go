package core

import (
	"maps"
	"slices"
)

// Core types.
const (
	Core4G   = "4g"
	Core5G   = "5g"
	CoreBoth = "both"
)

// Networking modes.
const (
	ModeL2 = "l2"
	ModeL3 = "l3"
)

// Problem severities.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
)

// Site is the whole desired state of one Open5GS host.
type Site struct {
	CoreType string     `json:"core_type"` // "4g" | "5g" | "both"
	Identity Identity   `json:"identity"`
	Network  Networking `json:"network"`
	DNNs     []DNN      `json:"dnns"`
	// BGP announces the UE pools of the DNNs marked Announce to BGP
	// neighbors (EasyIMS). nil: BGP is off. UE pools never go into OSPF.
	BGP *BGP `json:"bgp,omitempty" required:"false"`
	// IMS is how this core works next to EasyIMS (all optional).
	IMS IMS `json:"ims" required:"false"`
	// SUCI holds the 5G home-network keys' public data (see suci.go).
	SUCI SUCI `json:"suci" required:"false"`
	// UPF is the UPF's data plane (the zero value: the socket backend).
	UPF UPF `json:"upf" required:"false"`
	// SGWU is the SGW-U's data plane, the 4G relay between the eNodeBs and
	// the UPF (the zero value: the socket backend).
	SGWU SGWU `json:"sgwu" required:"false"`
	// DNS is what BIND answers beyond the core's own zones: the clients
	// (phones' Wi-Fi networks) that may ask it and local records.
	DNS CoreDNS `json:"dns" required:"false"`
	// SpeedTest serves a LibreSpeed page on the UE pools' gateways (on by
	// default; see speedtest.go).
	SpeedTest SpeedTest `json:"speedtest" required:"false"`
	// IPerf is the iperf3 server on the UE pools' gateways (off by default;
	// see iperf.go).
	IPerf IPerf `json:"iperf" required:"false"`
	// TWAG is the trusted Wi-Fi (Hotspot 2.0) side: the TWAG nodes that
	// reach the PGW over S2a and the smf.s2a options (see twag.go).
	TWAG TWAG `json:"twag" required:"false"`
}

// CoreDNS is the DNS BIND offers to phones and other networks, beyond the
// core's 3GPP zones (TS 23.003) it serves for the NFs and EasyIMS.
type CoreDNS struct {
	Clients []string    `json:"clients" required:"false" nullable:"true" doc:"IPv4 networks (CIDR) or addresses that may ask BIND and have it resolve any name (Wi-Fi networks that hand out only the core's DNS, a management network). The UE pools of the DNNs that hand out the core's DNS address are added automatically"`
	Records []DNSRecord `json:"records" required:"false" nullable:"true" doc:"Local DNS records: names BIND answers itself, outside or inside the core's zones (a carrier's Wi-Fi calling name, for example)"`
	// Mode and Servers are set by the DNS page's handover (internal/easydns).
	Mode      string   `json:"mode,omitempty" required:"false" enum:"local,easydns" doc:"Who answers the core's names: local (this core's BIND; also when empty) or easydns (the EasyDNS servers this core owns, after the DNS page's handover: they alone are authoritative, the UEs ask the servers below, and BIND is a forward-only cache of them for this host)"`
	Servers   []string `json:"servers,omitempty" required:"false" nullable:"true" doc:"In easydns mode, the EasyDNS name servers, ns1 then ns2 (their node loopbacks): BIND forwards to them, BIND forwards to them and the host resolver uses 127.0.0.1. The phones do not get them: they are per-node addresses"`
	Recursive string   `json:"recursive,omitempty" required:"false" doc:"In easydns mode, EasyDNS's floating recursive service address, set by the handover from the EasyDNS adoption. On an L2 core (no DNS /32 to move) it takes the place of the core's DNS address in every data network's DNS servers, so the phones use a floating address; on L3 it is not used, the phones keep the core's DNS /32 and EasyDNS takes it over"`
	// BGP are the EasyDNS nodes as BGP neighbors, set by the EasyDNS
	// adoption (internal/easydns): they learn the UE pools whose phones ask
	// them, so their answers find the way back.
	BGP []BGPNeighbor `json:"bgp,omitempty" required:"false" nullable:"true" doc:"The EasyDNS nodes as BGP neighbors (their loopbacks, set by the EasyDNS adoption): the core announces them the UE pools (the announced ones and every pool whose phones get the core's or EasyDNS's DNS) and accepts nothing from them"`
}

// DNSRecord is one local A record.
type DNSRecord struct {
	Name string `json:"name" doc:"Fully qualified name (lower case, no trailing dot); SRV and NAPTR names may hold underscore labels (_sip._udp.example.net)" example:"wo.example.net"`
	Type string `json:"type,omitempty" required:"false" enum:",A,AAAA,CNAME,SRV,NAPTR,TXT,MX,PTR" doc:"The record type; empty: A"`
	// Address is the A record's IPv4 address, or the AAAA record's IPv6 one.
	Address string `json:"address" required:"false" doc:"Type A: the IPv4 address the name resolves to; AAAA: the IPv6 address; empty for the other types" example:"192.0.2.60"`
	Data    string `json:"data,omitempty" required:"false" doc:"The other types' data in zone-file form: CNAME and PTR a name; MX preference and name; SRV priority, weight, port and target; NAPTR order, preference, \"flags\", \"service\", \"regexp\" and replacement; TXT the text. Target names are made absolute" example:"0 0 5060 sip.example.net."`
	TTL     int    `json:"ttl,omitempty" required:"false" minimum:"0" maximum:"86400" doc:"Seconds; 0: the zone's TTL"`
	// Override answers one of the core's own names (an A record) with
	// Address instead of the address the plan gives it.
	Override bool `json:"override,omitempty" required:"false" doc:"Type A only: the name is one of the core's own and this address replaces the one the plan gives it (the NF still listens on its own)"`
}

// UPF and SGW-U data-plane backends (EasyCore-gOpen5GS upf.performance.backend and
// sgwu.performance.backend).
const (
	UPFSocket = "socket"
	UPFNative = "native"
)

// UPF N6 steering modes of the native backend.
const (
	N6Fixed  = "fixed"
	N6Kernel = "kernel"
)

// UPF is the UPF's data plane (EasyCore-gOpen5GS upf.performance). The native
// backend runs worker threads on a multi-queue TUN: EasyOpen5GS then makes
// ogstun multi-queue and gives the UPF CAP_BPF (fixed N6 steering with
// several workers loads a socket-steering program). The other fields only
// apply to the native backend and are kept while the socket one is chosen
// (the two buffer sizes apply to both backends).
type UPF struct {
	Backend        string `json:"backend" enum:",socket,native" example:"native" doc:"socket (default): the UPF moves packets in one thread; native: worker threads on a multi-queue TUN, for more throughput (EasyCore-gOpen5GS)"`
	Workers        int    `json:"workers" minimum:"0" maximum:"32" example:"4" doc:"Native: worker threads, 1-32; 0: one per CPU in cpu_affinity, else up to four the UPF picks"`
	CPUAffinity    []int  `json:"cpu_affinity" required:"false" nullable:"true" example:"[4,5,6,7]" doc:"Native: distinct CPU numbers, one per worker (each worker is pinned to one); empty: the workers run on any CPU"`
	N6Steering     string `json:"n6_steering" enum:",fixed,kernel" example:"fixed" doc:"Native: fixed (default) keeps each downlink flow on one queue; kernel uses Linux's own mapping (for diagnostics; it can reorder a flow)"`
	ReceiveBatch   int    `json:"receive_batch" minimum:"0" maximum:"32" doc:"Native: packets read per call, 1-32; 0: 16"`
	TransmitBatch  int    `json:"transmit_batch" minimum:"0" maximum:"32" doc:"Native: packets sent per call, 1-32; 0: 16"`
	ReceiveBuffer  int    `json:"receive_buffer" minimum:"0" maximum:"16777216" example:"4194304" doc:"GTP-U socket receive buffer in bytes, either backend, 0-16777216; 0: the kernel default. Linux caps the request at net.core.rmem_max, which the deploy raises when it is lower"`
	TransmitBuffer int    `json:"transmit_buffer" minimum:"0" maximum:"16777216" example:"0" doc:"GTP-U socket send buffer in bytes, either backend, 0-16777216; 0: the kernel default. Linux caps the request at net.core.wmem_max, which the deploy raises when it is lower"`
}

// Limits and default of the GTP-U socket buffers (EasyCore-gOpen5GS receive_buffer
// and transmit_buffer, bytes).
const (
	MaxGTPUBuffer            = 16777216
	DefaultGTPUReceiveBuffer = 4194304 // a new plan's UPF and SGW-U receive buffer
)

// HasBuffers reports whether a GTP-U socket buffer is set.
func (u UPF) HasBuffers() bool { return u.ReceiveBuffer > 0 || u.TransmitBuffer > 0 }

// Native reports whether the UPF uses the native backend.
func (u UPF) Native() bool { return u.Backend == UPFNative }

// SGWU is the SGW-U's data plane (EasyCore-gOpen5GS sgwu.performance). The native
// backend relays established S1-U and S5/S8-U bearers on worker threads
// that share the SGW-U's GTP-U address; anything else (idle buffering,
// End Markers, indirect forwarding during a handover) stays on the SGW-U's
// own thread. Socket and native take the same Backend values as the UPF's.
// The other fields only apply to the native backend and are kept while the
// socket one is chosen (the two buffer sizes apply to both backends).
type SGWU struct {
	Backend        string `json:"backend" enum:",socket,native" example:"native" doc:"socket (default): the SGW-U relays 4G user data in one thread; native: relay worker threads, for more LTE throughput (EasyCore-gOpen5GS)"`
	Workers        int    `json:"workers" minimum:"0" maximum:"32" example:"2" doc:"Native: relay threads, 1-32; 0: one per CPU in cpu_affinity, else up to four the SGW-U picks"`
	CPUAffinity    []int  `json:"cpu_affinity" required:"false" nullable:"true" example:"[2,3]" doc:"Native: distinct CPU numbers, one per worker (each worker is pinned to one); empty: the workers run on any CPU"`
	ReceiveBatch   int    `json:"receive_batch" minimum:"0" maximum:"32" doc:"Native: packets read per call, 1-32; 0: 16"`
	TransmitBatch  int    `json:"transmit_batch" minimum:"0" maximum:"32" doc:"Native: packets sent per call, 1-32; 0: 16"`
	ReceiveBuffer  int    `json:"receive_buffer" minimum:"0" maximum:"16777216" example:"4194304" doc:"GTP-U socket receive buffer in bytes, either backend, 0-16777216; 0: the kernel default. Linux caps the request at net.core.rmem_max, which the deploy raises when it is lower"`
	TransmitBuffer int    `json:"transmit_buffer" minimum:"0" maximum:"16777216" example:"0" doc:"GTP-U socket send buffer in bytes, either backend, 0-16777216; 0: the kernel default. Linux caps the request at net.core.wmem_max, which the deploy raises when it is lower"`
}

// HasBuffers reports whether a GTP-U socket buffer is set.
func (g SGWU) HasBuffers() bool { return g.ReceiveBuffer > 0 || g.TransmitBuffer > 0 }

// Native reports whether the SGW-U uses the native backend.
func (g SGWU) Native() bool { return g.Backend == UPFNative }

// BGP is the core's BGP speaker: it announces the announced DNNs' UE pools
// (and nothing else) to its neighbors and accepts nothing from them.
type BGP struct {
	ASN       uint32        `json:"asn" doc:"Local AS number (private ASNs: 64512-65534, 4200000000-4294967294)"`
	Neighbors []BGPNeighbor `json:"neighbors"`
}

// BGPNeighbor is one BGP peer, typically EasyIMS.
type BGPNeighbor struct {
	Address     string `json:"address" doc:"The neighbor's IPv4 address"`
	RemoteASN   uint32 `json:"remote_asn" doc:"The neighbor's AS (EasyIMS's default is 65010)"`
	Description string `json:"description,omitempty" required:"false"`
	BFD         bool   `json:"bfd" doc:"Detect a dead neighbor in under a second with BFD (UDP 3784/3785)"`
	// Multihop 0: the neighbor shares a subnet with this host. 2-255: it is
	// that many hops away, and UpdateSource is the local address used.
	Multihop     int    `json:"multihop" doc:"0: on a connected subnet; 2-255: that many hops away (needs an update source)"`
	UpdateSource string `json:"update_source,omitempty" required:"false" doc:"Local IPv4 address the session comes from (required with multihop)"`
	// Password is write-only: a new TCP-MD5 password, moved to the secret
	// store; PasswordSet says one is stored.
	Password    string `json:"password,omitempty" required:"false" doc:"Write-only: a new TCP-MD5 password (RFC 2385); never returned"`
	PasswordSet bool   `json:"password_set" doc:"Read-only: a TCP-MD5 password is in the secret store"`
	// ClearPassword drops a stored password (MD5 off).
	ClearPassword bool `json:"clear_password,omitempty" required:"false" doc:"Write-only: remove the stored password (TCP-MD5 off)"`
}

// EPDGS2b is IMS.EPDGS2b: smf.s2b of the core build (guide "S2b Peers (ePDG
// Nodes)"). Each release it causes is local to the core: PFCP Session
// Deletion, Gx CCR-T and S6b STR, nothing on S2b.
type EPDGS2b struct {
	ReplaceCrossPeer   bool `json:"replace_cross_peer" doc:"Release the old session of a phone that attaches through another ePDG node only after the new session's Gx CCR-I succeeded. Off: the stock SMF drops the old context at once"`
	PeerRestartCleanup bool `json:"peer_restart_cleanup" doc:"Release an ePDG's sessions locally when its GTP-C Restart Counter changes (TS 23.007 17.1A.1). Needs the GTP-C restart counter, which is on"`
	PathFailureHold    int  `json:"path_failure_hold" minimum:"0" maximum:"3600" doc:"Seconds an unreachable ePDG may stay silent before its sessions are released locally; the SMF sends GTP-C Echo Requests to every ePDG with sessions. 0: no Echo Requests"`
	EchoInterval       int  `json:"echo_interval" minimum:"0" maximum:"3600" doc:"Seconds between Echo Requests while path_failure_hold is on; 0 = the default, 60. Below 60 the SMF logs a warning (TS 23.007 20.1)"`
}

// On reports whether any S2b option is enabled (echo_interval alone is not).
func (o *EPDGS2b) On() bool {
	return o != nil && (o.ReplaceCrossPeer || o.PeerRestartCleanup || o.PathFailureHold > 0)
}

// IMS is how the core works next to EasyIMS: one sub-document an
// external client (EasyIMS itself) can read and set on its own
// (GET/PUT /core/ims). Nothing in it is used while Enabled is off; it is
// kept for when it is turned back on.
type IMS struct {
	Enabled bool `json:"enabled" doc:"Work next to EasyIMS: every setting below applies only when this is on"`
	// DNN is the data network of the IMS (its UEs get the P-CSCFs).
	DNN string `json:"dnn" doc:"The IMS data network (APN); default ims. It must be one of the site's DNNs (PUT /core/ims adds it when missing)"`
	// PCSCF are the P-CSCF addresses handed to UEs on DNN (PCO / NAS);
	// they replace that DNN's own list while Enabled is on.
	PCSCF []string `json:"pcscf" required:"false" nullable:"true" doc:"P-CSCF addresses the SMF hands to UEs on the IMS DNN"`
	// PCSCFIdentity is the P-CSCF's Diameter identity: the PCRF peers with
	// it on Rx. "" means no Rx peer.
	PCSCFIdentity string `json:"pcscf_identity" doc:"The P-CSCF's Diameter identity (EasyIMS: pcscf.ims.mnc<MNC>.mcc<MCC>.3gppnetwork.org); empty: no Rx peer"`
	// PCSCFAddress is where the PCRF connects to it; "" resolves the
	// identity through DNS (the EasyIMS DNS forwarder).
	PCSCFAddress string `json:"pcscf_address" doc:"The P-CSCF's Rx address; empty: resolve the identity (needs the EasyIMS DNS)"`
	PCSCFPort    int    `json:"pcscf_port" doc:"The P-CSCF's Diameter port (EasyIMS: 3871)"`
	// N5 opens the SCP and PCF SBI to the P-CSCF (5G QoS for voice: the
	// P-CSCF reaches the PCF through the SCP, the PCF notifies it back).
	N5 bool `json:"n5" doc:"Let EasyIMS's P-CSCF reach the PCF through the SCP (N5, 5G voice QoS): opens their SBI to the P-CSCF addresses"`
	// XCAP adds the xcap DNN (Ut: phones, iPhones above all, open an xcap
	// session for supplementary services and drop off without it).
	XCAP bool `json:"xcap" doc:"Add the xcap APN/DNN for Ut (supplementary services); iPhones need it"`
	// SMSOverIMS is the SIP URI the HSS gives the S-CSCF for SMS over IMS
	// (its sms_over_ims); empty: not set.
	SMSOverIMS string `json:"sms_over_ims" doc:"SIP URI of EasyIMS's SMSC for SMS over IMS: the HSS's sms_over_ims (returned to the S-CSCF as an application server). Empty: not offered" example:"sip:smsc.ims.mnc001.mcc001.3gppnetwork.org:7090;transport=tcp"`
	// AAAPeers are the ePDG's AAA servers (VoWiFi, SWx/S6b): the HSS and
	// SMF peer with each over Diameter.
	AAAPeers []AAAPeer `json:"aaa_peers" required:"false" nullable:"true" maxItems:"4" doc:"The ePDG's AAA servers (VoWiFi): the HSS (SWx) and SMF (S6b) peer with each over Diameter. Empty: no VoWiFi peers"`
	// EPDG is the ePDG's SWu address for VoWiFi: BIND answers the ePDG name
	// (TS 23.003 §19.4.2.9) with it.
	EPDG string `json:"epdg,omitempty" required:"false" doc:"The ePDG's SWu address for VoWiFi: BIND answers epdg.epc.mnc<MNC>.mcc<MCC>.pub.3gppnetwork.org with it (while the EasyIMS settings are on). Empty: no ePDG name" example:"192.0.2.50"`
	// EPDGNodes are the ePDG nodes' own addresses (an ePDG pair running
	// active-active): each sends S2b GTP-C and GTP-U (and asks DNS) from its
	// own address, next to ims.epdg. Empty: the ePDG uses ims.epdg only.
	EPDGNodes []string `json:"epdg_nodes,omitempty" required:"false" maxItems:"8" doc:"Advanced. The ePDG nodes' own IPv4 addresses (several ePDG nodes): each sends S2b GTP-C and GTP-U and asks DNS from its own address. The firewall's ePDG set and BIND's clients hold them next to the ePDG address. Empty: only the ePDG address is used" example:"[\"192.0.2.51\",\"192.0.2.52\"]"`
	// EPDGSWu are extra SWu addresses the ePDG name answers with, next to
	// ims.epdg (the operator sets them once the ePDG serves them).
	EPDGSWu []string `json:"epdg_swu,omitempty" required:"false" maxItems:"16" doc:"Advanced. Extra SWu IPv4 addresses the ePDG name also answers with (one A record each, next to the ePDG address). Set them only once the ePDG serves them. Empty: the name answers with the ePDG address only" example:"[\"192.0.2.53\"]"`
	// EPDGS2b are the SMF's S2b peer options for several ePDG nodes (the
	// fork's smf.s2b: replace across nodes, cleanup on an ePDG restart, Echo
	// path management). Nil or all off: smf.yaml has no s2b key at all.
	EPDGS2b *EPDGS2b `json:"epdg_s2b,omitempty" required:"false" doc:"Advanced. The SMF's S2b peer handling for several ePDG nodes, all off by default. Omitted or all off: smf.yaml has no s2b section and the SMF behaves as stock"`
	// ShareMetrics opens the MME, AMF, SMF, UPF and PCF metrics to EasyIMS
	// (its packet core status), on their service addresses (L3 only).
	ShareMetrics bool `json:"share_metrics" doc:"Share the MME, AMF, SMF, UPF and PCF metrics with EasyIMS (its packet core status card). L3: each NF's metrics listen on its own /32, opened to EasyIMS only"`
	// Sources are EasyIMS's own addresses (the link's manifest sends them
	// all): the firewall lets them in and UE traffic to them is not NATed.
	Sources []string `json:"sources" required:"false" nullable:"true" doc:"Every IPv4 address EasyIMS sends from (P-CSCF, Rx, DNS, BGP, monitoring): let in by the firewall to the IMS-facing services and never NATed toward"`
	// ManagedBy says who owns this sub-document: "" or "local" (the core's
	// administrator), "link:<id>" (EasyIMS through the core link). It is
	// read-only: the core fills it in, writes ignore it.
	ManagedBy string `json:"managed_by" required:"false" readOnly:"true" doc:"Read-only. Who sets these values: empty or local = this core's administrator; link:<id> = EasyIMS through the core link (PUT /core/ims then answers 409 link.managed)"`
	// Networks are EasyIMS's own prefixes: UE traffic to them is never
	// NATed (its addresses above are exempt anyway).
	Networks []string `json:"networks" required:"false" nullable:"true" doc:"EasyIMS's prefixes UE traffic reaches without NAT (its P-CSCF, DNS and Rx addresses are always exempt)"`
	// DNS is EasyIMS's DNS server: the local BIND forwards the IMS domain
	// (ims.mnc<MNC>.mcc<MCC>.3gppnetwork.org) to it. "" means none.
	DNS string `json:"dns" doc:"EasyIMS's DNS server; BIND forwards the IMS domain to it. Empty: no forwarder"`
	// BGP is EasyIMS as a BGP neighbor: it learns the announced UE pools.
	// It joins the site's BGP neighbors (site.bgp, or a BGP speaker with
	// the default local AS when site.bgp is off).
	BGP *BGPNeighbor `json:"bgp,omitempty" required:"false" doc:"EasyIMS as a BGP neighbor (it learns the announced UE pools); absent: none"`
}

// AAAPeer is one AAA server of an ePDG (VoWiFi): a Diameter peer of the
// HSS (SWx) and the SMF (S6b).
type AAAPeer struct {
	Identity string `json:"identity" doc:"The AAA server's Diameter identity (a host name)" example:"aaa.epc.mnc001.mcc001.3gppnetwork.org"`
	Address  string `json:"address" doc:"Its IPv4 address (freeDiameter ConnectTo)" example:"192.0.2.80"`
	Port     int    `json:"port" required:"false" minimum:"0" maximum:"65535" doc:"Its Diameter port; 0 = 3868"`
}

// Identity is the PLMN, tracking areas and node identities.
type Identity struct {
	MCC          string  `json:"mcc"` // 3 digits
	MNC          string  `json:"mnc"` // 2 or 3 digits, leading zeros kept
	TACs         []int   `json:"tacs"`
	NetworkFull  string  `json:"network_full"`
	NetworkShort string  `json:"network_short"`
	MMEGID       int     `json:"mme_gid"`
	MMECode      int     `json:"mme_code"`
	AMFRegion    int     `json:"amf_region"`
	AMFSet       int     `json:"amf_set"`
	AMFPointer   int     `json:"amf_pointer"`
	Slices       []Slice `json:"slices"`
	// ExtraPLMNs are the PLMNs this core serves next to the primary one
	// (MCC/MNC above), on the same network functions, user plane, UE pools
	// and slices (see plmn.go). One with IMS on is also an IMS home domain
	// of EasyIMS (its additional home domains).
	ExtraPLMNs []ExtraPLMN `json:"extra_plmns,omitempty" required:"false" nullable:"true" maxItems:"31" doc:"Additional PLMNs served next to the primary one (mcc/mnc), on the same network functions, user plane, UE pools and slices: the MME and AMF announce them to the base stations and accept their SIMs. One may carry IMS too (ims, next to EasyIMS, whose Additional Home Domains then serve its IMS domain). At most 31 with the 4G core only (the MME's one GUMMEI lists 32 PLMNs), 11 once 5G is on (the AMF's and NRF's 12 PLMNs). Empty: the primary PLMN only"`
	// EPSOnlyCombinedAttach makes the MME accept a combined EPS/IMSI attach
	// or TAU for EPS only, with EMM cause #18 (CS domain not available),
	// since this core has no SGs link to an MSC/VLR: mme.yaml then sets
	// combined_attach_without_sgsap: eps_only (EasyCore-gOpen5GS). Off: the stock
	// combined accept, which phones read as CS being there.
	EPSOnlyCombinedAttach bool `json:"eps_only_combined_attach,omitempty" required:"false" doc:"4G: answer a phone's combined attach or tracking area update (EPS and CS together) as EPS only, with EMM cause #18 (CS domain not available): the core has no SGs link to an MSC/VLR, so circuit-switched calls and SMS (CS fallback) cannot work. The phone then stops asking for CS on this network until it is switched off and uses IMS for voice and SMS; a voice-centric phone without IMS voice instead turns LTE off to look for 2G or 3G, so turn this on only once phones get IMS voice (a warning says so while no IMS is set up). Off (default): the MME accepts the combined request as combined, as stock Open5GS does, and phones may still try CS fallback, which fails. Writes combined_attach_without_sgsap: eps_only into mme.yaml only when on"`
}

// ExtraPLMN is one additional PLMN of the core.
type ExtraPLMN struct {
	MCC string `json:"mcc" example:"315" doc:"Mobile Country Code, 3 digits"`
	MNC string `json:"mnc" example:"010" doc:"Mobile Network Code, 2 or 3 digits (leading zeros count: 01 and 001 differ)"`
	// TACs empty: the primary PLMN's tracking areas (PLMNs then follow it).
	TACs []int `json:"tacs" required:"false" nullable:"true" maxItems:"16" example:"[1]" doc:"Tracking area codes the base stations broadcast for this PLMN. Empty: the primary PLMN's"`
	// IMS offers EasyIMS on this PLMN: it needs the EasyIMS settings on
	// and the IMS DNN in DNNs. EasyIMS serves the PLMN's IMS domain as an
	// additional home domain, and the core takes that domain's DNS zones
	// from it (link.ExtraIMSZones). No NF file changes with it (plmn.go).
	IMS bool `json:"ims" required:"false" doc:"IMS (VoLTE, VoNR, VoWiFi, SMS over IMS) on this PLMN, next to EasyIMS: needs the EasyIMS settings on and the IMS DNN (and xcap, when the EasyIMS settings add it) among dnns. EasyIMS serves the PLMN's IMS domain, ims.mnc<MNC>.mcc<MCC>.3gppnetwork.org, as one of its Additional Home Domains, and the core takes that domain's DNS zones from EasyIMS only while this is on. Off: no IMS for this PLMN's SIMs"`
	// DNNs name the site's DNNs offered on this PLMN (the IMS and XCAP ones
	// only with IMS on).
	DNNs []string `json:"dnns" nullable:"true" example:"[\"internet\"]" doc:"The data networks (APNs) of this PLMN, by name: each one of the site's DNNs; the IMS and XCAP ones only with ims on (the IMS one is then required). The subscriber's own profile still decides which of them a SIM may use"`
}

// Slice is one S-NSSAI.
type Slice struct {
	SST int    `json:"sst"`
	SD  string `json:"sd"` // "" or 6 hex digits
}

// Networking selects L2 or L3 and holds both sub-plans, so the wizard can
// flip modes without losing input. Only the one named by Mode is used.
type Networking struct {
	Mode string `json:"mode"` // "l2" | "l3"
	L2   *L2    `json:"l2,omitempty"`
	L3   *L3    `json:"l3,omitempty"`
	// NATInterface is the UE NAT egress. "" means the default-route
	// interface; Resolve fills it from HostFacts.
	NATInterface string `json:"nat_interface"`
}

// Binding is an address on a host interface.
type Binding struct {
	Interface string `json:"interface"`
	Address   string `json:"address"` // CIDR, e.g. 192.0.2.10/24
}

// L2 holds the four RAN-facing bindings. A binding is nil when the core
// type does not use it (Normalize clears them).
type L2 struct {
	S1MME *Binding `json:"s1mme,omitempty"`
	S1U   *Binding `json:"s1u,omitempty"`
	N2    *Binding `json:"n2,omitempty"`
	N3    *Binding `json:"n3,omitempty"`
	// IMSFacing is the address EasyIMS reaches this core on in L2 mode,
	// where every NF listens on a host-local 127.0.0.x address: the PCRF's
	// Diameter (Rx), the SCP's SBI (N5; the PCF is reached through it) and
	// BIND (the epc/5gc zones) also listen here, opened to EasyIMS only.
	// nil: none (EasyIMS can't reach them). Used only while site.ims is on.
	// PerNF gives every network function its own address on one host
	// interface, the same plan as L3 (one address per NF, BIND's own) but as
	// plain host addresses of one subnet: no dummy interfaces, no OSPF. The
	// S1-MME, S1-U, N2, N3 and IMS-facing bindings are then not used (each is
	// its NF's own address). nil: the older plan, NFs on 127.0.0.x and the
	// bindings above.
	PerNF     *L2PerNF `json:"per_nf,omitempty" required:"false" doc:"L2 with an address per network function (the same addresses as in L3, as host addresses of one subnet on one interface: no OSPF, no dummy interfaces; the router routes the subnet and the UE pools via the UPF's address). Replaces the S1-MME/S1-U/N2/N3/IMS-facing bindings. Absent: the older plan (functions on 127.0.0.x, only the bindings on the host)"`
	IMSFacing *Binding `json:"ims_facing,omitempty" required:"false" doc:"L2 only, while the EasyIMS settings are on: an address on this host (interface + CIDR, e.g. ens18 192.0.2.230/24; the management address may be reused) that the PCRF's Diameter (Rx, TCP/SCTP 3868), the SCP's SBI (N5, TCP 7777) and BIND (DNS 53 for the epc/5gc zones) also listen on, so EasyIMS can reach them. The firewall opens them to EasyIMS's addresses only. Absent: they answer this host only"`
}

// L2PerNF is the L2 plan with an address per network function.
type L2PerNF struct {
	Interface string `json:"interface" doc:"The host interface (NIC or VLAN) that carries every function's address and faces the RAN, EasyIMS, the ePDG and the router"`
	Subnet    string `json:"subnet" doc:"The subnet the addresses sit in, with its prefix length (e.g. 10.10.51.0/24). Each function's address is added to the interface with this prefix"`
	Start     string `json:"start" doc:"The first address handed to a function (never assumed to be .1: the router and other hosts use that). Functions get consecutive free addresses from here, in the order of the table" example:"10.10.51.30"`
	// NFAddresses maps NF name to its IPv4 address (no prefix).
	NFAddresses map[string]string `json:"nf_addresses" doc:"Each function's own address (no prefix), allocated from start; editable"`
	DNSAddress  string            `json:"dns_address,omitempty" required:"false" doc:"BIND's own address (no prefix) on the interface: EasyIMS, the ePDG and DNS clients ask it. Empty: the next free address after the functions'"`
	NTPAddress  string            `json:"ntp_address,omitempty" required:"false" example:"198.51.100.48" doc:"The NTP service address (no prefix) on the interface: chrony serves the time there to the RAN's base stations (BBUs), and the firewall opens UDP 123 on it. Empty: no NTP service address (the planner proposes the next free address after BIND's)"`
}

// L3 is the routed plan: one /32 per NF, advertised into OSPF.
type L3 struct {
	TransitInterface string `json:"transit_interface"`
	TransitAddress   string `json:"transit_address"` // CIDR
	Area             string `json:"area"`
	Block            string `json:"block"` // CIDR the /32s come from
	// NFAddresses maps NF name to its IPv4 address (no prefix).
	NFAddresses map[string]string `json:"nf_addresses"`
	// DNSAddress is BIND's own /32 (no prefix): on the dummy interface and
	// advertised into OSPF like the NF /32s, so EasyIMS can ask this core
	// for its epc/5gc zones while the IMS settings are on. Normalize gives
	// it the first free address of the block after the NFs' when it is
	// empty, outside the block or taken by an NF.
	DNSAddress string `json:"dns_address,omitempty" required:"false" example:"198.51.100.113" doc:"BIND's service address (/32 on the dummy interface, advertised into OSPF like the NF /32s): EasyIMS asks it for the core's epc/5gc zones while the IMS settings are on (only EasyIMS's addresses and this host may ask). Empty: the first free address of the block after the NFs'"`
	// NTPAddress is the NTP service /32 (no prefix): chrony serves the
	// time there to the RAN's base stations. On its own dummy interface,
	// advertised into OSPF like the NF /32s, and on an HA pair it moves
	// with the active node like them. Unlike BIND's, it is never filled in
	// by Normalize: a saved plan keeps no NTP address until one is set
	// (the planner proposes one), so an upgrade never takes an address.
	NTPAddress   string `json:"ntp_address,omitempty" required:"false" example:"198.51.100.114" doc:"The NTP service address (/32 on the dummy interface dummy-ntp, advertised into OSPF like the NF /32s): chrony serves the time there to the RAN's base stations (BBUs), and the firewall opens UDP 123 on it. On an HA pair it moves with the active node. Empty: no NTP service address (the planner proposes the first free address of the block after BIND's)"`
	OSPFPriority int    `json:"ospf_priority"`
	Hello        int    `json:"hello"`
	Dead         int    `json:"dead"`
	MTUIgnore    bool   `json:"mtu_ignore"`
	Auth         string `json:"auth"`               // "none" | "md5"
	AuthKey      string `json:"auth_key,omitempty"` // md5 key, 1-16 characters
	// SourceNF names the NF whose /32 this host's own traffic to
	// OSPF-learned destinations leaves from (FRR "set src"), so peers see a
	// service address rather than the transit one. "none" leaves it to the
	// kernel; "" is the default, the SCP.
	SourceNF string `json:"source_nf" doc:"NF whose /32 is the source of this host's traffic to OSPF-learned destinations (FRR set src); none: the transit address. Default scp"`
}

// DNN is one data network (APN) served from ogstun.
type DNN struct {
	Name    string   `json:"name"`
	Subnet  string   `json:"subnet"`  // UE pool, IPv4 CIDR
	Gateway string   `json:"gateway"` // defaults to the subnet's first host
	DNS     []string `json:"dns"`
	MTU     int      `json:"mtu"`
	NAT     bool     `json:"nat"`
	// Announce sends the UE pool to the BGP neighbors (EasyIMS), so the
	// IMS reaches the UEs without NAT. Never into OSPF.
	Announce bool     `json:"announce"`
	PCSCF    []string `json:"pcscf,omitempty"`
	// Purpose says what the DNN is for: "" (data), "ims" (IMS signalling:
	// subscriber sessions default to QCI/5QI 5, ARP 1) or "ut" (XCAP/Ut).
	// Set by the EasyIMS settings for the DNNs they add or name.
	Purpose string `json:"purpose,omitempty" required:"false" enum:",ims,ut,wifi" doc:"What the DNN is for: empty = data; ims = IMS signalling (new subscriber sessions on it default to QCI/5QI 5, ARP 1); ut = XCAP/Ut for supplementary services; wifi = the pool of trusted Wi-Fi (TWAG, S2a): a data network of its own, never in OSPF"`
}

// HostFacts is what the agent observed on the host.
type HostFacts struct {
	Interfaces       []HostIf `json:"interfaces"`
	DefaultInterface string   `json:"default_interface"`
	MgmtAddress      string   `json:"mgmt_address"` // IP or CIDR

	// CPUs is the host's CPU count (0: unknown); it checks the UPF's CPU list.
	CPUs int `json:"cpus" required:"false" doc:"The host's CPU count (0: unknown)"`
}

// HostIf is one host interface.
type HostIf struct {
	Name      string   `json:"name"`
	Kind      string   `json:"kind"` // ethernet, dummy, vlan, bridge, bond, ...
	MAC       string   `json:"mac"`
	Addresses []string `json:"addresses"` // CIDR
	Up        bool     `json:"up"`
}

// Problem is one validation finding. Field is a JSON path into Site,
// e.g. "network.l3.nf_addresses.amf" or "dnns[1].subnet".
type Problem struct {
	Field    string `json:"field"`
	Message  string `json:"message"`
	Severity string `json:"severity"` // "error" | "warning"
}

// File is one rendered file.
type File struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Mode    uint32 `json:"mode"`
	// Units are restarted when the file changes. systemd-networkd.service
	// stands for "networkctl reload"; *.service files under
	// /etc/systemd/system also need a daemon-reload.
	Units []string `json:"units"`
}

// ListenerBinding is one socket an NF must have bound once it runs.
type ListenerBinding struct {
	NF      string `json:"nf"`
	Role    string `json:"role"`  // sbi, gtpc, gtpu, pfcp, s1ap, ngap, diameter, diameter-tls, metrics
	Proto   string `json:"proto"` // tcp, udp, sctp
	Port    int    `json:"port"`
	Address string `json:"address"`
	// Name is the DNS name the rendered files use for this listener (BIND
	// resolves it to Address).
	Name string `json:"name,omitempty" required:"false"`
	// External marks the RAN-facing listeners (S1-MME, S1-U, N2, N3).
	External bool `json:"external"`
	// RAN names the RAN interface for external listeners.
	RAN string `json:"ran,omitempty"`
}

// NetIntent is what the host network must look like. The glue maps it to
// the network model (networkd + FRR).
type NetIntent struct {
	// Dummies are the L3 dummy interfaces: one per NF /32 (and BIND's).
	Dummies []DummyIntent  `json:"dummies,omitempty"` // L3
	Transit *TransitIntent `json:"transit,omitempty"` // L3
	// ExtraAddresses are the L2 bindings (deduplicated). Use Pending to
	// drop the ones the host already has.
	ExtraAddresses []Binding `json:"extra_addresses,omitempty"`
	// Advertise is the exact OSPF advertisement set (L3): the NF /32s.
	// UE pools are never in it.
	Advertise []string `json:"advertise,omitempty"`
	// BGP is the BGP speaker (both modes): the announced UE pools go to
	// its neighbors, and only there.
	BGP *BGPIntent `json:"bgp,omitempty"`
}

// BGPIntent is what the network module's BGP must do for the core.
type BGPIntent struct {
	ASN       uint32        `json:"asn"`
	Neighbors []BGPNeighbor `json:"neighbors"`
	// Announce are the UE pools announced (CIDR), from ogstun's connected
	// routes: withdrawn when ogstun loses them.
	Announce []string `json:"announce"`
}

// DummyIntent is the dummy interface holding one service /32 (an NF's, or
// BIND's).
type DummyIntent struct {
	Name      string   `json:"name"`      // dummy-<nf>, dummy-dns
	NF        string   `json:"nf"`        // the function, or "dns"
	Addresses []string `json:"addresses"` // one a.b.c.d/32
}

// Prefixes are the /32s of all the dummies, in order.
func (n NetIntent) Prefixes() []string {
	var out []string
	for _, d := range n.Dummies {
		out = append(out, d.Addresses...)
	}
	return out
}

// TransitIntent is the OSPF-speaking transit interface.
type TransitIntent struct {
	Interface string `json:"interface"`
	Address   string `json:"address"` // CIDR
	RouterID  string `json:"router_id"`
	Area      string `json:"area"`
	Priority  int    `json:"priority"`
	Hello     int    `json:"hello"`
	Dead      int    `json:"dead"`
	MTUIgnore bool   `json:"mtu_ignore"`
	Auth      string `json:"auth"`
	AuthKey   string `json:"auth_key,omitempty"`
	// SourceAddress is the source of this host's traffic to OSPF-learned
	// destinations ("" leaves it to the kernel).
	SourceAddress string `json:"source_address,omitempty"`
}

// Clone returns a deep copy of s.
func (s Site) Clone() Site {
	c := s
	c.Identity.TACs = append([]int(nil), s.Identity.TACs...)
	c.Identity.Slices = append([]Slice(nil), s.Identity.Slices...)
	if s.Identity.ExtraPLMNs != nil {
		c.Identity.ExtraPLMNs = make([]ExtraPLMN, len(s.Identity.ExtraPLMNs))
		for i, x := range s.Identity.ExtraPLMNs {
			x.TACs = slices.Clone(x.TACs)
			x.DNNs = slices.Clone(x.DNNs)
			c.Identity.ExtraPLMNs[i] = x
		}
	}
	if s.Network.L2 != nil {
		l2 := *s.Network.L2
		for _, b := range []**Binding{&l2.S1MME, &l2.S1U, &l2.N2, &l2.N3, &l2.IMSFacing} {
			if *b != nil {
				v := **b
				*b = &v
			}
		}
		if s.Network.L2.PerNF != nil {
			pn := *s.Network.L2.PerNF
			pn.NFAddresses = maps.Clone(pn.NFAddresses)
			l2.PerNF = &pn
		}
		c.Network.L2 = &l2
	}
	if s.Network.L3 != nil {
		l3 := *s.Network.L3
		l3.NFAddresses = maps.Clone(s.Network.L3.NFAddresses)
		c.Network.L3 = &l3
	}
	if s.BGP != nil {
		b := *s.BGP
		b.Neighbors = append([]BGPNeighbor(nil), s.BGP.Neighbors...)
		c.BGP = &b
	}
	c.IMS.PCSCF = slices.Clone(s.IMS.PCSCF)
	c.IMS.Networks = slices.Clone(s.IMS.Networks)
	c.IMS.Sources = slices.Clone(s.IMS.Sources)
	c.IMS.AAAPeers = slices.Clone(s.IMS.AAAPeers)
	c.IMS.EPDGNodes = slices.Clone(s.IMS.EPDGNodes)
	c.IMS.EPDGSWu = slices.Clone(s.IMS.EPDGSWu)
	if s.IMS.EPDGS2b != nil {
		v := *s.IMS.EPDGS2b
		c.IMS.EPDGS2b = &v
	}
	c.TWAG.Nodes = slices.Clone(s.TWAG.Nodes)
	if s.TWAG.S2a != nil {
		v := *s.TWAG.S2a
		c.TWAG.S2a = &v
	}
	c.DNS.Clients = slices.Clone(s.DNS.Clients)
	c.SpeedTest.DNNs = slices.Clone(s.SpeedTest.DNNs)
	c.IPerf.DNNs = slices.Clone(s.IPerf.DNNs)
	c.DNS.Records = slices.Clone(s.DNS.Records)
	c.DNS.Servers = slices.Clone(s.DNS.Servers)
	c.DNS.BGP = slices.Clone(s.DNS.BGP)
	if s.IMS.BGP != nil {
		n := *s.IMS.BGP
		c.IMS.BGP = &n
	}
	c.DNNs = nil
	for _, d := range s.DNNs {
		d.DNS = append([]string(nil), d.DNS...)
		d.PCSCF = append([]string(nil), d.PCSCF...)
		c.DNNs = append(c.DNNs, d)
	}
	c.SUCI.Keys = slices.Clone(s.SUCI.Keys)
	c.UPF.CPUAffinity = slices.Clone(s.UPF.CPUAffinity)
	return c
}

// HasErrors reports whether ps holds an error-severity problem.
func HasErrors(ps []Problem) bool {
	for _, p := range ps {
		if p.Severity == SeverityError {
			return true
		}
	}
	return false
}
