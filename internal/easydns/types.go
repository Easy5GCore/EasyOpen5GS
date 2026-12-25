package easydns

import (
	"encoding/json"
	"time"
)

// The EasyDNS API's answers, as far as the core reads them (EasyDNS
// api/openapi.json, feat/foundation). Unknown fields are ignored; models
// and plans the core changes are kept as raw JSON so no field is lost.

// HARole is GET /ha/role (public on both nodes).
type HARole struct {
	Paired            bool   `json:"paired"`
	Node              string `json:"node"`
	Role              string `json:"role"`
	Term              uint64 `json:"term"`
	PeerManagement    string `json:"peer_management"`
	Loopback          string `json:"loopback,omitempty"`
	Link              string `json:"link,omitempty"`
	PeerLoopback      string `json:"peer_loopback,omitempty"`
	PeerLink          string `json:"peer_link,omitempty"`
	PeerLost          bool   `json:"peer_lost"`
	PeerSilentSeconds *int64 `json:"peer_silent_seconds,omitempty"`
}

// OwnerStatus is GET /owner.
type OwnerStatus struct {
	Owned      bool         `json:"owned"`
	Owner      *OwnerRecord `json:"owner,omitempty"`
	InstanceID string       `json:"instance_id"`
}

// OwnerRecord is the owner as EasyDNS keeps it.
type OwnerRecord struct {
	InstanceID      string   `json:"instance_id"`
	Name            string   `json:"name"`
	Product         string   `json:"product"`
	CallerAddresses []string `json:"caller_addresses"`
	ClaimedFrom     string   `json:"claimed_from"`
	TokenPrefix     string   `json:"token_prefix"`
}

// NetworkState is GET /network (the model kept raw).
type NetworkState struct {
	Model   json.RawMessage `json:"model"`
	Pending *NetworkTx      `json:"pending,omitempty"`
	// Links are the node's interfaces as they are now (the live state).
	Links []LiveLink `json:"links"`
}

// LiveLink is one interface of GET /network's live state.
type LiveLink struct {
	Name      string     `json:"name"`
	Kind      string     `json:"kind"`
	Addresses []LiveAddr `json:"addresses"`
	Up        bool       `json:"up,omitempty" required:"false"`
	OperState string     `json:"oper_state,omitempty" required:"false"`
}

// LiveAddr is one address of a live interface.
type LiveAddr struct {
	CIDR   string `json:"cidr"`
	Family int    `json:"family"`
	Scope  string `json:"scope"`
}

// NetworkPreview is POST /network/preview.
type NetworkPreview struct {
	Changed  bool     `json:"changed"`
	Problems []string `json:"problems"`
	Warnings []string `json:"warnings"`
}

// NetworkTx is a network transaction.
type NetworkTx struct {
	ID       string   `json:"id"`
	Status   string   `json:"status"`
	Deadline string   `json:"deadline"`
	Errors   []string `json:"errors,omitempty"`
	Reason   string   `json:"reason,omitempty"`
}

// HAPrerequisites is GET /ha/prerequisites.
type HAPrerequisites struct {
	ReadyToPair bool          `json:"ready_to_pair"`
	ReadyToJoin bool          `json:"ready_to_join"`
	Paired      bool          `json:"paired"`
	Version     string        `json:"version"`
	Hostname    string        `json:"hostname"`
	Management  string        `json:"management"`
	Fingerprint string        `json:"fingerprint"`
	Network     PairNetwork   `json:"network"`
	Checks      []HAPrereq    `json:"checks"`
	Offer       *HAOffer      `json:"offer,omitempty"`
	Interfaces  []interfaceIn `json:"interfaces"`
}

type interfaceIn struct {
	Name string `json:"name"`
}

// PairNetwork is what a node's model gives a node of a pair.
type PairNetwork struct {
	TransitInterface string `json:"transit_interface"`
	TransitAddress   string `json:"transit_address"`
	Loopback         string `json:"loopback"`
	Floating         []struct {
		Interface string `json:"interface"`
		Address   string `json:"address"`
	} `json:"floating"`
	Problems []string `json:"problems"`
}

// HAPrereq is one prerequisite check.
type HAPrereq struct {
	Name      string   `json:"name"`
	OK        bool     `json:"ok"`
	Detail    string   `json:"detail"`
	NeededFor []string `json:"needed_for"`
}

// HAOffer is POST /ha/pairing/offer (code is shown once).
type HAOffer struct {
	ID          string `json:"id"`
	State       string `json:"state"`
	Code        string `json:"code,omitempty"`
	Fingerprint string `json:"fingerprint"`
	Hostname    string `json:"hostname"`
	Management  string `json:"management"`
}

// HAPairIdentity is one node's addresses in a pairing session.
type HAPairIdentity struct {
	Management string `json:"management"`
	Transit    string `json:"transit"`
	Loopback   string `json:"loopback"`
	Link       string `json:"link"`
}

// HAPairStart is POST /ha/pairing/session.
type HAPairStart struct {
	Mode        string          `json:"mode"`
	PeerAddress string          `json:"peer_address"`
	Fingerprint string          `json:"fingerprint"`
	Code        string          `json:"code"`
	UpstreamRID string          `json:"upstream_rid,omitempty"`
	Own         *HAPairIdentity `json:"own,omitempty"`
	Peer        *HAPairIdentity `json:"peer,omitempty"`
}

// HAPairSession is a pairing session on node a.
type HAPairSession struct {
	ID     string     `json:"id"`
	Mode   string     `json:"mode"`
	Phase  string     `json:"phase"`
	Stage  string     `json:"stage,omitempty"`
	Error  string     `json:"error,omitempty"`
	Checks []HACheck  `json:"checks"`
	Local  *Progress  `json:"local,omitempty"`
	Remote *Progress  `json:"remote,omitempty"`
	Peer   *ClaimNode `json:"peer,omitempty"`
}

// ClaimNode is a node as a session describes it.
type ClaimNode struct {
	Hostname string `json:"hostname"`
}

// HACheck is one check of a pairing session.
type HACheck struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Warning bool   `json:"warning,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// Progress is a long operation's steps.
type Progress struct {
	Kind  string         `json:"kind"`
	State string         `json:"state"`
	Error string         `json:"error,omitempty"`
	Steps []ProgressStep `json:"steps"`
}

// ProgressStep is one step of a Progress.
type ProgressStep struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

// HAPairing is GET /ha/pairing.
type HAPairing struct {
	Session *HAPairSession `json:"session,omitempty"`
	Join    *Progress      `json:"join,omitempty"`
}

// HAStatusBody is GET /ha/status.
type HAStatusBody struct {
	Paired bool         `json:"paired"`
	Stale  bool         `json:"stale"`
	Detail string       `json:"detail,omitempty"`
	Status HAStatus     `json:"status"`
	Pair   *HAPairState `json:"pair,omitempty"`
}

// HAStatus is a node's own HA view.
type HAStatus struct {
	Node    string     `json:"node"`
	Role    string     `json:"role"`
	Term    uint64     `json:"term"`
	Health  HAHealth   `json:"health"`
	Peer    HAPeerView `json:"peer"`
	Updated time.Time  `json:"updated"` // when the node's controller wrote this status
}

// HAHealth is a node's health.
type HAHealth struct {
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// HAPeerView is what a node last heard from its peer.
type HAPeerView struct {
	Node       string    `json:"node"`
	Role       string    `json:"role"`
	Management string    `json:"management"`
	SeenLink   time.Time `json:"seen_link"`
	SeenMgmt   time.Time `json:"seen_mgmt"`
	Lost       bool      `json:"lost"`
	CaughtUp   bool      `json:"caught_up"`
	IdentityOK bool      `json:"identity_ok"`
	Eligible   bool      `json:"eligible"`
}

// HAPairState is the pair deploy's state (active node only).
type HAPairState struct {
	Degraded   bool            `json:"degraded"`
	ReasonCode string          `json:"reason_code"`
	Reason     string          `json:"reason,omitempty"`
	Version    int64           `json:"version"`
	Zones      []HAZoneSerial  `json:"zones"`
	Standby    *HARenderStatus `json:"standby,omitempty"`
}

// HAZoneSerial is a zone's serial.
type HAZoneSerial struct {
	Zone   string `json:"zone"`
	View   string `json:"view,omitempty"`
	Serial int64  `json:"serial"`
}

// HARenderStatus is the standby's last render report.
type HARenderStatus struct {
	State   string         `json:"state"`
	Version int64          `json:"version"`
	Zones   []HAZoneSerial `json:"zones"`
	Error   string         `json:"error,omitempty"`
}

// HASwitchoverResult is POST /ha/switchover.
type HASwitchoverResult struct {
	Accepted bool   `json:"accepted"`
	Reason   string `json:"reason"`
}

// SourceList is GET /sources.
type SourceList struct {
	Sources []Source `json:"sources"`
}

// Source is a source view.
type Source struct {
	ID               string       `json:"id"`
	InstanceID       string       `json:"instance_id"`
	Name             string       `json:"name"`
	State            string       `json:"state"`
	Policy           string       `json:"policy"`
	Revision         int64        `json:"revision"`
	AcceptedRevision int64        `json:"accepted_revision"`
	Held             bool         `json:"held"`
	HeldReason       string       `json:"held_reason"`
	Conflicts        int          `json:"conflicts"`
	Zones            int          `json:"zones"`
	Records          int          `json:"records"`
	LastError        string       `json:"last_error"`
	HA               bool         `json:"ha"`
	Nodes            []SourceNode `json:"nodes"`
}

// SourceNode is one core node as EasyDNS's source sees it.
type SourceNode struct {
	Node      string `json:"node"`
	URL       string `json:"url"`
	Role      string `json:"role"`
	Answering bool   `json:"answering"`
	PinState  string `json:"pin_state"`
	LastError string `json:"last_error,omitempty"`
}

// PairSource is POST /sources/pair.
type PairSource struct {
	Link   string `json:"link"`
	Policy string `json:"policy,omitempty"`
}

// DNSPlanState is GET /dns/plan (plans kept raw).
type DNSPlanState struct {
	Plan     json.RawMessage `json:"plan"`
	Applied  json.RawMessage `json:"applied"`
	Deployed bool            `json:"deployed"`
	Saved    bool            `json:"saved"`
	Pending  bool            `json:"pending"`
}

// DNSPreview is POST /dns/plan/preview.
type DNSPreview struct {
	Expect   string            `json:"expect"`
	Problems []json.RawMessage `json:"problems"`
}

// DNSDeploy is POST /dns/plan/deploy.
type DNSDeploy struct {
	JobID int64 `json:"job_id"`
}

// Job is GET /jobs/{id}.
type Job struct {
	ID     int64  `json:"id"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

// DNSStatus is GET /dns/status.
type DNSStatus struct {
	Deployed bool `json:"deployed"`
	Pending  bool `json:"pending"`
	Named    struct {
		Active bool `json:"active"`
	} `json:"named"`
	Zones []ZoneStatus `json:"zones"`
}

// ZoneStatus is one zone's load state.
type ZoneStatus struct {
	Zone       string `json:"zone"`
	View       string `json:"view,omitempty"`
	Serial     int64  `json:"serial"`
	LiveSerial int64  `json:"live_serial"`
	Loaded     bool   `json:"loaded"`
	Error      string `json:"error,omitempty"`
}

// Lookup is POST /dns/lookup.
type Lookup struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Server string `json:"server,omitempty"`
	NoRec  bool   `json:"norec,omitempty"`
}

// LookupResult is a lookup's answer.
type LookupResult struct {
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
	Answer []struct {
		Name string `json:"name"`
		Type string `json:"type"`
		Data string `json:"data"`
	} `json:"answer"`
}
