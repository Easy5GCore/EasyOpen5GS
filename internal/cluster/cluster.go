// Package cluster is the EasyCore cluster model: every high-availability
// pair of the stack (the packet core, EasyIMS, the ePDG, EasyDNS and, when
// the stack has one, the Wi-Fi gateway EasyAGW), each in the same shape, so one diagram draws any pair the same way. The core
// builds it (GET /ha/cluster) and publishes it to its peers in the link
// manifests (GET /link/manifest for EasyIMS, GET /link/dns for EasyDNS),
// where it is status, never content: it stays out of their content hashes
// and ETags.
package cluster

import "time"

// Schema names the model's version.
const Schema = "easycore.cluster/v1"

// Pair kinds, in the order the model lists them.
const (
	KindCore = "core"
	KindIMS  = "ims"
	KindEPDG = "epdg"
	KindDNS  = "dns"
	// KindAGW is the Wi-Fi gateway (EasyAGW, trusted Wi-Fi over S2a): listed
	// after the four, and only when the stack has one.
	KindAGW = "agw"
)

// Kinds is every pair kind the model always lists, in its order. The Wi-Fi
// gateway (KindAGW) is not among them: it follows them only when the stack
// has one, so a reader that fills in the pairs it could not read fills in
// these four.
var Kinds = []string{KindCore, KindIMS, KindEPDG, KindDNS}

// Model is the whole cluster as one core node sees it.
type Model struct {
	SchemaID string `json:"schema" example:"easycore.cluster/v1" doc:"The model's version"`
	// At is when the reporting node built the model.
	At time.Time `json:"at" doc:"When the reporting core node built the model"`
	// Reporter is the core node that built it.
	Reporter string `json:"reporter" example:"a" doc:"The core node that built the model: a or b; empty on a single core"`
	Pairs    []Pair `json:"pairs" doc:"Every pair of the stack, always in this order: core, ims, epdg, dns (one entry per kind, also when it is not set up), then agw (the Wi-Fi gateway) only when the stack has one"`
	// BGP is every BGP session of the core nodes with the other pairs'
	// nodes (empty, never nil, once Normalized).
	// Manager is the cluster's EasyManager, present only while it owns this core.
	Manager *Manager     `json:"manager,omitempty" required:"false" doc:"The cluster's EasyManager, present while it owns this core (from the owner record, PUT /owner, and its last call): the diagram draws it as one node on the management and transit tubes"`
	BGP     []BGPSession `json:"bgp" required:"false" doc:"Every BGP session of the core nodes with the other pairs' nodes (each core node with each node of a pair that takes the UE pools, loopback to loopback), as each core node's FRR reads it; empty when there are none (an older core leaves it out)"`
}

// Manager is the EasyManager that owns the core: one VM, or an active/standby pair (Nodes).
type Manager struct {
	Name       string     `json:"name" doc:"EasyManager's display name"`
	Version    string     `json:"version,omitempty" required:"false"`
	Management string     `json:"management,omitempty" required:"false" doc:"Its management address"`
	Transit    string     `json:"transit,omitempty" required:"false" doc:"Its transit address"`
	Address    string     `json:"address,omitempty" required:"false" doc:"Its service /32"`
	URL        string     `json:"url,omitempty" required:"false" doc:"Where to open EasyManager"`
	Health     string     `json:"health" enum:"ok,failing,unknown" doc:"ok: the owner token was used in the last 2 minutes; unknown: longer ago; failing: more than 10 minutes ago"`
	SeenAt     *time.Time `json:"seen_at" nullable:"true" doc:"When EasyManager last called with its owner token"`
	// Nodes are the manager's nodes when it runs as an active/standby pair (two, a then b); empty for the single VM.
	Nodes []ManagerNode `json:"nodes,omitempty" required:"false" doc:"EasyManager's nodes when it runs as an active/standby pair (two entries, a then b; the Address above is then the floating service /32, held by the active node); absent for a single EasyManager. The core knows each node's name, URL and where it reaches it, not its role (role is unknown there); EasyManager fills the role in its own view"`
}

// NormalizeBGP gives the sessions their empty form.
func (m *Model) NormalizeBGP() {
	if m.BGP == nil {
		m.BGP = []BGPSession{}
	}
}

// BGPEnd is one end of a BGP session.
type BGPEnd struct {
	Pair string `json:"pair" enum:"core,ims,epdg,dns,agw" doc:"The pair's kind"`
	Node string `json:"node" enum:"a,b" doc:"The pair's node"`
}

// BGPSession is one BGP session from a core node to another pair's node.
type BGPSession struct {
	From    BGPEnd `json:"from" doc:"The core node"`
	To      BGPEnd `json:"to" doc:"The other pair's node"`
	Address string `json:"address,omitempty" required:"false" doc:"The neighbor address the core node peers with (the other node's loopback)"`
	State   string `json:"state" doc:"FRR's state: Established, Active, Connect, OpenSent, OpenConfirm or Idle"`
	// UpSince is when the session came up (nil when it is not Established).
	UpSince          *time.Time `json:"up_since,omitempty" required:"false" doc:"When the session came up; absent when it is not Established"`
	PrefixesSent     *int       `json:"prefixes_sent,omitempty" required:"false" doc:"Prefixes the core node announces (the UE pools on the active core node)"`
	PrefixesReceived *int       `json:"prefixes_received,omitempty" required:"false" doc:"Prefixes the other node announces to the core node"`
}

// Pair is one product's pair (or single node).
type Pair struct {
	Kind    string `json:"kind" enum:"core,ims,epdg,dns,agw" doc:"core: the packet core (EasyOpen5GS); ims: EasyIMS; epdg: the ePDG (EasyCore-ePDG); dns: EasyDNS; agw: the Wi-Fi gateway (EasyAGW)"`
	Product string `json:"product" example:"EasyDNS" doc:"The product's name"`
	Name    string `json:"name,omitempty" required:"false" doc:"The pair's name (its first node's host name); empty when unknown"`
	// State says how much of the entry is known.
	State string `json:"state" enum:"ok,degraded,down,unknown,absent" doc:"ok: every node answers and the pair is healthy; degraded: it serves but a node or the pair's health is not right; down: no node answers; unknown: the core could not read it; absent: not part of this stack (not linked, owned or configured)"`
	// Paired: two nodes; false for a single node.
	Paired bool `json:"paired" doc:"Two nodes form a pair; false: a single node (nodes then lists one)"`
	// Active is the node that serves now.
	Active string `json:"active,omitempty" required:"false" enum:",a,b" doc:"The node that serves now (holds the floating addresses); empty when none is known"`
	// Degraded is the pair's own verdict when it gives one.
	Degraded bool   `json:"degraded" doc:"The pair reports itself degraded (the standby does not serve the version in force, a node is lost...)"`
	Reason   string `json:"reason,omitempty" required:"false" doc:"Why the pair is degraded, down or unknown, in words"`
	// Floating are the service addresses the active node holds.
	Floating []Address `json:"floating" doc:"The floating service addresses the active node announces"`
	Nodes    []Node    `json:"nodes" doc:"The nodes, a first"`
	Health   *Health   `json:"health,omitempty" required:"false" doc:"The pair's own links as it reports them; absent when it does not"`
	// Source and At say where and when the entry was read.
	Source string     `json:"source" enum:"local,link,owner,poll,none" doc:"local: this core's own HA controller; link: the peer's link heartbeat; owner: the EasyDNS API (the core owns EasyDNS); poll: the nodes' public role endpoints; none: nothing to read"`
	At     *time.Time `json:"at,omitempty" required:"false" doc:"When the entry's data was read"`
	// Owner is who owns the pair when it is not the core: EasyManager, after
	// it took the pair over.
	Owner *Owner `json:"owner,omitempty" required:"false" doc:"Who owns the pair, when it is not this core: EasyManager (product easymanager) after an owner transfer; absent while this core owns it (or the pair is not owned)"`
	// Switch says whether the host serving the model can switch the pair
	// over (every product sets its own: the path is the host's).
	Switch Switch `json:"switch" doc:"Whether the host serving this model can switch the pair over now (POST /ha/cluster/switchover with this pair's kind); each product sets it for its own path"`
	// AGW is the Wi-Fi gateway's service as its active node reports it
	// (kind agw only; nil when it does not report it).
	AGW *AGWState `json:"agw,omitempty" required:"false" doc:"The Wi-Fi gateway only (kind agw): its service as its active node reports it; absent when the gateway does not report it (the diagram then shows Not Known)"`
}

// AGWState is the Wi-Fi gateway's service: its sessions, access modes and
// its two links, STa to the AAA and S2a to the core.
type AGWState struct {
	Sessions     *int           `json:"sessions,omitempty" required:"false" example:"12" doc:"Trusted Wi-Fi sessions now"`
	ByAccessMode *AGWModeCounts `json:"by_access_mode,omitempty" required:"false" doc:"The sessions per access mode"`
	DefaultMode  string         `json:"default_mode,omitempty" required:"false" enum:",auth_only,tunnel,vlan" doc:"The access mode new access points get: auth_only (RADIUS only, the default), tunnel (GRE) or vlan"`
	Tunnels      *int           `json:"tunnels,omitempty" required:"false" example:"3" doc:"Access point tunnels up (tunnel mode)"`
	AAA          *AGWAAA        `json:"aaa,omitempty" required:"false" doc:"STa: the Diameter connection to the AAA (the ePDG pair's AAA address in an EasyCore stack)"`
	S2a          *AGWS2a        `json:"s2a,omitempty" required:"false" doc:"S2a: the GTP path to the core's SMF and UPF"`
	RadSec       *bool          `json:"radsec,omitempty" required:"false" doc:"The access points reach RADIUS over RadSec (RADIUS over TLS)"`
}

// AGWModeCounts are the Wi-Fi gateway's sessions per access mode.
type AGWModeCounts struct {
	AuthOnly *int `json:"auth_only,omitempty" required:"false" doc:"Sessions in auth-only mode"`
	Tunnel   *int `json:"tunnel,omitempty" required:"false" doc:"Sessions in tunnel (GRE) mode"`
	VLAN     *int `json:"vlan,omitempty" required:"false" doc:"Sessions in VLAN mode"`
}

// AGWAAA is the Wi-Fi gateway's STa connection.
type AGWAAA struct {
	Address   string `json:"address,omitempty" required:"false" example:"203.0.113.11" doc:"The AAA's address"`
	Connected *bool  `json:"connected,omitempty" required:"false" doc:"The Diameter connection is open"`
}

// AGWS2a is the Wi-Fi gateway's S2a path.
type AGWS2a struct {
	Peer string `json:"peer,omitempty" required:"false" example:"198.51.100.37" doc:"The SMF's GTP-C address"`
	Echo string `json:"echo,omitempty" required:"false" example:"healthy" doc:"The GTP echo: healthy, down (or another word for down) or unknown"`
}

// Owner is the owner of a pair.
type Owner struct {
	Product string `json:"product" example:"easymanager" doc:"The owner's product: easymanager"`
	Name    string `json:"name,omitempty" required:"false" doc:"The owner's name"`
	URL     string `json:"url,omitempty" required:"false" doc:"Where the owner's web UI is"`
}

// Switch is whether the host serving the model has a working path to
// switch a pair over (POST /ha/cluster/switchover).
type Switch struct {
	Available bool   `json:"available" doc:"True when this host has a working path to switch the pair over; the pair's active node still checks the target (standby, heard, eligible, caught up) when asked"`
	Reason    string `json:"reason" example:"Single Node: Nothing To Switch" doc:"Why not, in Title Case words; empty when available"`
}

// CanSwitch is an available path.
func CanSwitch() Switch { return Switch{Available: true} }

// NoSwitch is no path, for the reason given.
func NoSwitch(reason string) Switch { return Switch{Reason: reason} }

// Switch reasons every product uses.
const (
	SwitchAbsent  = "Not Part Of This Stack"
	SwitchSingle  = "Single Node: Nothing To Switch"
	SwitchStandby = "Standby Node: Use The Active Node"
)

// Node is one node of a pair.
type Node struct {
	ID         string `json:"id" enum:"a,b" doc:"The node: a or b (a single node is a, with role single)"`
	Hostname   string `json:"hostname,omitempty" required:"false"`
	Management string `json:"management,omitempty" required:"false" doc:"Its management address (web UI and API)"`
	Transit    string `json:"transit,omitempty" required:"false" doc:"Its address on the OSPF transit network (its OSPF router ID)"`
	Loopback   string `json:"loopback,omitempty" required:"false" doc:"Its own loopback /32 (the core and EasyIMS: the BGP loopback; EasyDNS: its name server address)"`
	Link       string `json:"link,omitempty" required:"false" doc:"Its address inside the pair link (WireGuard ha0); never announced"`
	// NSName is EasyDNS's name server on this node.
	NSName string `json:"ns_name,omitempty" required:"false" example:"ns1.dns.example.net." doc:"EasyDNS only: the name server this node serves (ns1 on node a, ns2 on node b)"`
	Role   string `json:"role" doc:"active, standby, promoting, demoting, fault, single (a node without a pair) or unknown"`
	// Answering: the node answered the last read.
	Answering *bool      `json:"answering,omitempty" required:"false" doc:"The node answered the last read; absent when it was not asked"`
	Version   string     `json:"version,omitempty" required:"false"`
	LastHeard *time.Time `json:"last_heard,omitempty" required:"false" doc:"When the pair last heard this node (its peer's heartbeat), or the core last reached it"`
	Detail    string     `json:"detail,omitempty" required:"false" doc:"Why the node is not answering or its role is unknown"`
}

// Address is one floating service address.
type Address struct {
	Address string `json:"address" example:"192.0.2.30"`
	Purpose string `json:"purpose" example:"dns-auth" doc:"What it serves: core-nf (a service /32 of the core), ims (EasyIMS's), epdg (the ePDG's SWu address), aaa (its AAA address), epdg-service (another ePDG floating address), dns-auth, dns-recursive, agw (the Wi-Fi gateway's RADIUS address, TWAG_IP), agw-tunnel (its tunnel endpoint), agw-service (another Wi-Fi gateway floating address)"`
	Holder  string `json:"holder,omitempty" required:"false" enum:",a,b" doc:"The node that holds it now; empty when unknown"`
}

// Health is a pair's own view of its links.
type Health struct {
	LinkUp                *bool    `json:"link_up,omitempty" required:"false" doc:"The pair link (WireGuard) is up"`
	HeartbeatUp           *bool    `json:"heartbeat_up,omitempty" required:"false" doc:"The nodes hear each other"`
	ReplicationOK         *bool    `json:"replication_ok,omitempty" required:"false" doc:"The standby's data follows the active's"`
	ReplicationLagSeconds *float64 `json:"replication_lag_seconds,omitempty" required:"false"`
	// LastPulse is when the active node last heard its peer.
	LastPulse *time.Time `json:"last_pulse,omitempty" required:"false" doc:"When the active node last heard its peer's heartbeat"`
}

// Absent is the entry of a pair the stack does not have.
func Absent(kind, product string) Pair {
	return Pair{Kind: kind, Product: product, State: "absent", Source: "none", Floating: []Address{}, Nodes: []Node{}}
}

// Normalize gives a pair's lists their empty form and sorts its nodes
// (a first).
func (p *Pair) Normalize() {
	if p.Floating == nil {
		p.Floating = []Address{}
	}
	if p.Nodes == nil {
		p.Nodes = []Node{}
	}
	for i := 1; i < len(p.Nodes); i++ {
		for j := i; j > 0 && p.Nodes[j].ID < p.Nodes[j-1].ID; j-- {
			p.Nodes[j], p.Nodes[j-1] = p.Nodes[j-1], p.Nodes[j]
		}
	}
}

// Bool is a pointer to b.
func Bool(b bool) *bool { return &b }

// ManagerNode is one node of an EasyManager pair as the model carries it.
type ManagerNode struct {
	ID         string `json:"id" enum:"a,b" doc:"The node's letter: a or b"`
	Name       string `json:"name" doc:"The node's name"`
	Role       string `json:"role" enum:"active,standby,unknown" doc:"The node's role in the pair; unknown when the reporter cannot tell (an older EasyManager, or a stale owner record)"`
	Management string `json:"management,omitempty" required:"false" doc:"The node's management address"`
	Transit    string `json:"transit,omitempty" required:"false" doc:"The node's address on the transit"`
	Loopback   string `json:"loopback,omitempty" required:"false" doc:"The node's loopback"`
	Health     string `json:"health" enum:"ok,failing,unknown" doc:"The node's own health as the reporter knows it"`
	URL        string `json:"url,omitempty" required:"false" doc:"Where to open the node's own web UI"`
}
