package easydns

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/tlsutil"
)

// The adoption record: what the core knows of the EasyDNS servers it owns.
// It lives in the core's MariaDB (table easydns_adoption, one row), which an
// HA pair replicates, so the new active node of a core pair carries on. It
// holds no secret: the owner tokens are in the secret store (by name), and
// owner codes, join codes and pairing links are never stored.

// Record states.
const (
	StateRunning    = "running"     // a job works on it (or will resume it)
	StateNeedsInput = "needs_input" // waiting for the operator (addresses, or a new owner code)
	StateFailed     = "failed"      // a step failed: retry
	StateDone       = "done"        // adopted and verified
	StateReleasing  = "releasing"
	StateReleased   = "released"
)

// Step names, in order.
const (
	StepClaim   = "claim"
	StepInputs  = "addresses"
	StepNetwork = "network"
	StepPair    = "pair"
	StepToken   = "token"
	StepSource  = "source"
	StepDNS     = "dns"
	StepVerify  = "verify"
	StepRelease = "release"
)

// Step states.
const (
	SPending = "pending"
	SRunning = "running"
	SDone    = "done"
	SFailed  = "failed"
	SSkipped = "skipped"
	SWaiting = "waiting"
)

// Record is the stored adoption.
type Record struct {
	ID string `json:"id"`
	// Mode: standalone (one EasyDNS node, the core is a single node) or
	// pair (two EasyDNS nodes, the core is a pair).
	Mode  string `json:"mode"`
	State string `json:"state"`
	// Nodes are the EasyDNS nodes, a first.
	Nodes []NodeRec `json:"nodes"`
	// Addresses are the L3 inputs (the operator's, completed from EasyDNS).
	Addresses Addresses `json:"addresses"`
	// Confirmed: the operator confirmed the addresses (or gave them all).
	Confirmed bool      `json:"confirmed"`
	Steps     []StepRec `json:"steps"`
	Network   NetRec    `json:"network"`
	Pairing   PairRec   `json:"pairing"`
	Source    SourceRec `json:"source"`
	DNS       DNSRec    `json:"dns"`
	Verify    VerifyRec `json:"verify"`
	// NetChange is the last network change made after the adoption.
	NetChange *NetChangeRec `json:"net_change,omitempty"`
	// Handover is the core's DNS handed over to EasyDNS (§6).
	Handover HandoverRec `json:"handover"`
	// Delegate is set while EasyManager owns the EasyDNS servers (an owner
	// transfer): this core keeps its token as a scoped delegate (the DNS
	// plan, the appliances and telecom DNS) and no longer changes the
	// servers' network, HA pair or handover. It follows EasyDNS's own
	// answer (GET /owner/role), read with every live refresh.
	Delegate *DelegateRec `json:"delegate,omitempty"`
	// JobID is the core job working on it now (or last).
	JobID uint64 `json:"job_id,omitempty"`
	// Runner holds the lease of the core node running it.
	Runner    Lease      `json:"runner"`
	LastError *StepError `json:"last_error,omitempty"`
	StartedAt time.Time  `json:"started_at"`
	StartedBy string     `json:"started_by"`
	UpdatedAt time.Time  `json:"updated_at"`
	DoneAt    *time.Time `json:"done_at,omitempty"`
}

// NodeRec is one EasyDNS node.
type NodeRec struct {
	Node        string `json:"node"`
	Address     string `json:"address"`
	Port        int    `json:"port"`
	Fingerprint string `json:"fingerprint"`
	// Pin is the node's key as learned over the pinned connection (SPKI, and a staged next key).
	Pin *tlsutil.Pin `json:"pin,omitempty"`
	// Claim: the owner token (its prefix; the token is in the secret
	// store under Secret).
	Claimed     bool       `json:"claimed"`
	ClaimedAt   *time.Time `json:"claimed_at,omitempty"`
	TokenPrefix string     `json:"token_prefix,omitempty"`
	Secret      string     `json:"secret,omitempty"`
	// Merged: node b's token is gone since the join; the pair's token
	// (node a's) works on it.
	Merged     bool   `json:"merged,omitempty"`
	InstanceID string `json:"instance_id,omitempty"`
	Hostname   string `json:"hostname,omitempty"`
	Version    string `json:"version,omitempty"`
	// Interfaces are the node's interface names (for the address form).
	Interfaces []string `json:"interfaces,omitempty"`
}

// Endpoint is the node's pinned endpoint.
func (n NodeRec) Endpoint() Endpoint {
	return Endpoint{Node: n.Node, Address: n.Address, Port: n.Port, Fingerprint: n.Fingerprint, Pin: n.Pin}
}

// Addresses are the L3 inputs of the adoption.
type Addresses struct {
	// Zone names the pair's name servers: ns1.<zone>. and ns2.<zone>.
	Zone string `json:"zone"`
	// UpstreamRID is the OSPF router ID of the upstream router (the DR
	// both EasyDNS nodes attach to).
	UpstreamRID string `json:"upstream_rid"`
	// Auth and Recursive are the floating DNS /32s.
	Auth      string        `json:"auth"`
	Recursive string        `json:"recursive"`
	Nodes     []NodeAddress `json:"nodes"`
}

// NodeAddress is one node's addresses.
type NodeAddress struct {
	Node             string `json:"node"`
	Management       string `json:"management"`
	TransitInterface string `json:"transit_interface"`
	Transit          string `json:"transit"`
	Loopback         string `json:"loopback"`
	Link             string `json:"link"`
}

// Node is a node's addresses ("a" or "b"); the zero value when absent.
func (a Addresses) Node(id string) NodeAddress {
	for _, n := range a.Nodes {
		if n.Node == id {
			return n
		}
	}
	return NodeAddress{Node: id}
}

func (a *Addresses) set(n NodeAddress) {
	for i := range a.Nodes {
		if a.Nodes[i].Node == n.Node {
			a.Nodes[i] = n
			return
		}
	}
	a.Nodes = append(a.Nodes, n)
}

// StepRec is one step's state, for the UI.
type StepRec struct {
	Name     string     `json:"name"`
	State    string     `json:"state"`
	Detail   string     `json:"detail,omitempty"`
	Started  *time.Time `json:"started,omitempty"`
	Finished *time.Time `json:"finished,omitempty"`
}

// NetRec is step b's outcome.
type NetRec struct {
	Outcome string `json:"outcome,omitempty"` // unchanged, applied
	TxID    string `json:"tx_id,omitempty"`
	// Floating: the dummies the floating addresses are on.
	AuthInterface      string `json:"auth_interface,omitempty"`
	RecursiveInterface string `json:"recursive_interface,omitempty"`
}

// PairRec is step c's progress (mirrors GET /ha/pairing on node a).
type PairRec struct {
	Phase   string         `json:"phase,omitempty"`
	Stage   string         `json:"stage,omitempty"`
	Retries int            `json:"retries,omitempty"`
	Local   []ProgressStep `json:"local,omitempty"`
	Remote  []ProgressStep `json:"remote,omitempty"`
	Checks  []HACheck      `json:"checks,omitempty"`
	Error   string         `json:"error,omitempty"`
	Formed  bool           `json:"formed,omitempty"`
}

// SourceRec is step d's outcome.
type SourceRec struct {
	ID    string `json:"id,omitempty"`
	State string `json:"state,omitempty"`
	// AllowedSources are the core link token's allowed sources after the
	// step widened them.
	AllowedSources []string `json:"allowed_sources,omitempty"`
}

// DNSRec is step e's deploy.
type DNSRec struct {
	JobID   int64  `json:"job_id,omitempty"`
	Status  string `json:"status,omitempty"`
	Changed bool   `json:"changed,omitempty"`
}

// VerifyRec is the verification.
type VerifyRec struct {
	At     *time.Time `json:"at,omitempty"`
	OK     bool       `json:"ok"`
	Checks []Check    `json:"checks,omitempty"`
}

// Check is one verification check.
type Check struct {
	Name   string `json:"name" doc:"source, dns_status, pair, lookup <server>"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// HandoverRec is the handover of the core's DNS to EasyDNS: the core's
// BIND retired, its resolver and UEs on ns1/ns2, its DNS /32 taken over
// by EasyDNS (handover.go).
type HandoverRec struct {
	State string    `json:"state,omitempty"`
	Steps []StepRec `json:"steps,omitempty"`
	// Servers are the name servers the core's resolver and UEs use.
	Servers []string `json:"servers,omitempty"`
	// Recursive is EasyDNS's floating recursive address the phones use on an
	// L2 core (no DNS /32 to move).
	Recursive string `json:"recursive,omitempty"`
	// Address is the core's DNS /32 EasyDNS takes over; Adopted is set
	// once EasyDNS serves it (on the dummy AdoptInterface).
	Address        string `json:"address,omitempty"`
	Adopted        string `json:"adopted,omitempty"`
	AdoptInterface string `json:"adopt_interface,omitempty"`
	// PlanBefore is the core plan version in force before the handover
	// (the rollback restores it); PlanAfter the one it deployed.
	PlanBefore uint64     `json:"plan_before,omitempty"`
	PlanAfter  uint64     `json:"plan_after,omitempty"`
	Checks     []Check    `json:"checks,omitempty"`
	JobID      uint64     `json:"job_id,omitempty"`
	DeployJob  uint64     `json:"deploy_job,omitempty"`
	By         string     `json:"by,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	DoneAt     *time.Time `json:"done_at,omitempty"`
	LastError  *StepError `json:"last_error,omitempty"`
	// Rollback is the automatic (or asked) rollback's outcome.
	Rollback *RollbackRec `json:"rollback,omitempty"`
}

// RollbackRec is a handover rollback.
type RollbackRec struct {
	Reason string     `json:"reason"`
	Steps  []StepRec  `json:"steps"`
	OK     bool       `json:"ok"`
	At     *time.Time `json:"at,omitempty"`
}

// Lease says which core node runs the record and until when.
type Lease struct {
	Node  string     `json:"node,omitempty"`
	Until *time.Time `json:"until,omitempty"`
}

// StepError is the last failure.
type StepError struct {
	Step   string    `json:"step"`
	Code   string    `json:"code"`
	Detail string    `json:"detail"`
	Node   string    `json:"node,omitempty"`
	At     time.Time `json:"at"`
}

// Store keeps the record.
type Store interface {
	Load(ctx context.Context) (*Record, error) // nil, nil: none
	Save(ctx context.Context, r *Record) error
}

// recordID is the one row's key.
const recordID = "current"

// SQLStore is the MariaDB store (table easydns_adoption).
type SQLStore struct{ DB *sql.DB }

// Load implements Store.
func (s SQLStore) Load(ctx context.Context) (*Record, error) {
	var raw []byte
	err := s.DB.QueryRowContext(ctx, `SELECT doc FROM easydns_adoption WHERE id = ?`, recordID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r Record
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// Save implements Store.
func (s SQLStore) Save(ctx context.Context, r *Record) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO easydns_adoption (id, state, doc) VALUES (?,?,?)
		ON DUPLICATE KEY UPDATE state = VALUES(state), doc = VALUES(doc)`, recordID, r.State, b)
	return err
}

// MemStore is an in-memory store (tests).
type MemStore struct {
	mu  sync.Mutex
	doc []byte
}

// Load implements Store.
func (m *MemStore) Load(context.Context) (*Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.doc == nil {
		return nil, nil
	}
	var r Record
	err := json.Unmarshal(m.doc, &r)
	return &r, err
}

// Save implements Store.
func (m *MemStore) Save(_ context.Context, r *Record) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.doc = b
	m.mu.Unlock()
	return nil
}
