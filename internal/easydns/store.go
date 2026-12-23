package easydns

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"time"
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
	return Endpoint{Node: n.Node, Address: n.Address, Port: n.Port, Fingerprint: n.Fingerprint}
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
