package link

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"sync"
	"time"
)

// ErrNotFound means no such link, code or change.
var ErrNotFound = errors.New("not found")

// Link states as stored; the API reports richer states (State()).
const (
	StateLinked   = "linked"
	StateUnlinked = "unlinked"
)

// Peer is the paired EasyIMS.
type Peer struct {
	Kind       string `json:"kind" enum:"easyims,easydns" example:"easyims" doc:"easyims or easydns: the pairing code's peer kind (a mismatch answers 401 link.code_invalid)"`
	InstanceID string `json:"instance_id" example:"2b7f1e0a-58e4-4f0f-8a5e-0d4b1f6c9e77"`
	Name       string `json:"name" example:"ims.example.net" doc:"The peer's name (its host name); the link's principal is link:<name> (EasyDNS: link:dns-<name>)"`
	UIURL      string `json:"ui_url" example:"https://ims.example.net:8443/"`
	Version    string `json:"version" example:"1.0.0"`
	LinkAPI    []int  `json:"link_api" example:"[1]"`
}

// Heartbeat is EasyIMS's last status report.
type Heartbeat struct {
	IMSRevision int64          `json:"ims_revision" example:"17"`
	SentAt      time.Time      `json:"sent_at"`
	Status      map[string]any `json:"status" doc:"EasyIMS's status summary (deployed, registered_ues, calls_active, rx, n5, bgp, dns_forward, checks[])"`
}

// Link is the stored link.
type Link struct {
	ID             string    `json:"id"`
	State          string    `json:"state"`
	Peer           Peer      `json:"peer"`
	Scopes         []string  `json:"scopes"`
	Policy         Policy    `json:"policy"`
	AllowedSources []string  `json:"allowed_sources"`
	PrincipalID    uint64    `json:"principal_id"`
	TokenID        uint64    `json:"token_id"`
	OldTokenID     uint64    `json:"old_token_id,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	CreatedBy      string    `json:"created_by"`

	Overridden   bool       `json:"overridden"`
	OverriddenAt *time.Time `json:"overridden_at,omitempty"`
	OverriddenBy string     `json:"overridden_by,omitempty"`

	Intent         *IMSManifest `json:"intent,omitempty"`
	IntentETag     string       `json:"intent_etag,omitempty"`
	IntentStoredAt *time.Time   `json:"intent_stored_at,omitempty"`
	Applied        *IMSManifest `json:"applied,omitempty"`
	AppliedAt      *time.Time   `json:"applied_at,omitempty"`

	DigestKey []byte `json:"digest_key,omitempty"`

	PendingRestartSince *time.Time `json:"pending_restart_since,omitempty"`
	PendingRestartIMSIs int        `json:"pending_restart_imsis,omitempty"`
	LastRestartAt       *time.Time `json:"last_restart_at,omitempty"`
	LastRestartChange   string     `json:"last_restart_change,omitempty"`

	// LastContactAt and LastContactNode: when EasyIMS last called a link
	// endpoint (manifest, heartbeat, subscribers...) and which core node of
	// a pair answered it (empty on a single node). Kept in the replicated
	// database, so a node that becomes active knows who EasyIMS last spoke to.
	LastContactAt   *time.Time `json:"last_contact_at,omitempty"`
	LastContactNode string     `json:"last_contact_node,omitempty"`
	// LastContactFrom is the address EasyIMS last called from.
	LastContactFrom string `json:"last_contact_from,omitempty"`

	LastHeartbeatAt *time.Time `json:"last_heartbeat_at,omitempty"`
	LastHeartbeat   *Heartbeat `json:"last_heartbeat,omitempty"`
	UnlinkedAt      *time.Time `json:"unlinked_at,omitempty"`
	UnlinkMode      string     `json:"unlink_mode,omitempty"`
}

// PairingCode is a minted, one-time pairing code (stored as a hash).
type PairingCode struct {
	Hash []byte `json:"-"`
	// PeerKind is the peer the code pairs: easyims ("" in codes minted
	// before peer kinds) or easydns.
	PeerKind  string     `json:"peer_kind,omitempty"`
	Scopes    []string   `json:"scopes"`
	Policy    Policy     `json:"policy"`
	ExpiresAt time.Time  `json:"expires_at"`
	CreatedAt time.Time  `json:"created_at"`
	CreatedBy string     `json:"created_by"`
	Attempts  int        `json:"attempts"`
	Burnt     bool       `json:"burnt"`
	UsedAt    *time.Time `json:"used_at,omitempty"`
	// The idempotent retry window: the link and token issued for it.
	LinkID       string `json:"link_id,omitempty"`
	PeerInstance string `json:"peer_instance,omitempty"`
	TokenSealed  []byte `json:"token_sealed,omitempty"`
}

// ChangeRec is a link change: applying an intent, a removal, or an
// MME/AMF restart.
type ChangeRec struct {
	ID             string     `json:"id"`
	LinkID         string     `json:"link_id"`
	Kind           string     `json:"kind"`
	IntentRevision int64      `json:"intent_revision"`
	Status         string     `json:"status"`
	Impact         string     `json:"impact"`
	Expect         string     `json:"expect,omitempty"`
	JobID          uint64     `json:"job_id,omitempty"`
	IdempotencyKey string     `json:"idempotency_key,omitempty"`
	Plan           *Plan      `json:"plan,omitempty"`
	Units          []string   `json:"units,omitempty"`
	Reason         string     `json:"reason,omitempty"`
	RequestedBy    string     `json:"requested_by"`
	ApprovedBy     string     `json:"approved_by,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
	Error          string     `json:"error,omitempty"`
	DraftRebase    string     `json:"draft_rebase,omitempty"`
	DraftRebaseWhy string     `json:"draft_rebase_why,omitempty"`
	CoreVersionID  uint64     `json:"core_version_id,omitempty"`
	// Target is the site the change deploys (kept for approval).
	Target json.RawMessage `json:"target,omitempty"`
}

// Store keeps links, pairing codes and changes.
type Store interface {
	// ActiveLink is the link of a peer kind that isn't unlinked (one per
	// kind: an EasyIMS link and an EasyDNS link coexist).
	ActiveLink(ctx context.Context, kind string) (*Link, error)
	GetLink(ctx context.Context, id string) (*Link, error)
	SaveLink(ctx context.Context, l *Link) error
	PutCode(ctx context.Context, c *PairingCode) error
	GetCode(ctx context.Context, hash []byte) (*PairingCode, error)
	OpenCodes(ctx context.Context, now time.Time) ([]*PairingCode, error)
	PurgeCodes(ctx context.Context, before time.Time) error
	PutChange(ctx context.Context, c *ChangeRec) error
	GetChange(ctx context.Context, id string) (*ChangeRec, error)
	ChangeByKey(ctx context.Context, linkID, key string) (*ChangeRec, error)
	Changes(ctx context.Context, linkID string, limit int) ([]ChangeRec, error)
	// InstanceID is this core's stable instance ID (created on first use).
	InstanceID(ctx context.Context) (string, error)
	// BumpManifest records the core manifest's content hash and returns
	// its revision (increased when the hash changed).
	BumpManifest(ctx context.Context, hash string) (int64, error)
	// BumpDNSManifest does the same for the DNS manifest (GET /link/dns).
	BumpDNSManifest(ctx context.Context, hash string) (int64, error)
	// Setting and PutSetting keep one JSON value (app_settings): the IMS
	// zones EasyIMS published (link.ims_dns).
	Setting(ctx context.Context, name string) (string, bool, error)
	PutSetting(ctx context.Context, name, value string) error
}

// Peer kinds: the appliances that pair with this core.
const (
	PeerEasyIMS = "easyims"
	PeerEasyDNS = "easydns"
)

// PeerKinds are the peer kinds, in the order the core lists their links.
var PeerKinds = []string{PeerEasyIMS, PeerEasyDNS}

// peerKind is a stored kind with the default ("": easyims, from before
// peer kinds).
func peerKind(k string) string {
	if k == "" {
		return PeerEasyIMS
	}
	return k
}

// kindOf is a link's peer kind.
func kindOf(l *Link) string { return peerKind(l.Peer.Kind) }

// peerTitle names a peer kind for people.
func peerTitle(kind string) string {
	if peerKind(kind) == PeerEasyDNS {
		return "EasyDNS"
	}
	return "EasyIMS"
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// ---------------------------------------------------------------- SQL

// SQLStore is the MariaDB store (migration 00014_links).
type SQLStore struct{ DB *sql.DB }

func (s SQLStore) scanLink(row *sql.Row) (*Link, error) {
	var doc []byte
	if err := row.Scan(&doc); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	l := &Link{}
	return l, json.Unmarshal(doc, l)
}

// ActiveLink is the kind's link that isn't unlinked (nil, ErrNotFound:
// none). The kind is in the document: the few active rows are read and
// filtered here.
func (s SQLStore) ActiveLink(ctx context.Context, kind string) (*Link, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT doc FROM links WHERE state <> 'unlinked' ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var doc []byte
		if err := rows.Scan(&doc); err != nil {
			return nil, err
		}
		l := &Link{}
		if err := json.Unmarshal(doc, l); err != nil {
			return nil, err
		}
		if kindOf(l) == peerKind(kind) {
			return l, nil
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return nil, ErrNotFound
}

// GetLink returns a link by ID.
func (s SQLStore) GetLink(ctx context.Context, id string) (*Link, error) {
	return s.scanLink(s.DB.QueryRowContext(ctx, `SELECT doc FROM links WHERE id = ?`, id))
}

// SaveLink inserts or updates a link.
func (s SQLStore) SaveLink(ctx context.Context, l *Link) error {
	doc, err := json.Marshal(l)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO links (id, state, doc) VALUES (?,?,?)
		ON DUPLICATE KEY UPDATE state = VALUES(state), doc = VALUES(doc)`, l.ID, l.State, string(doc))
	return err
}

// PutCode inserts or updates a pairing code.
func (s SQLStore) PutCode(ctx context.Context, c *PairingCode) error {
	doc, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO link_pairing_codes (code_hash, doc, expires_at) VALUES (?,?,?)
		ON DUPLICATE KEY UPDATE doc = VALUES(doc), expires_at = VALUES(expires_at)`, c.Hash, string(doc), c.ExpiresAt.UTC())
	return err
}

// GetCode returns a code by hash.
func (s SQLStore) GetCode(ctx context.Context, hash []byte) (*PairingCode, error) {
	var doc []byte
	err := s.DB.QueryRowContext(ctx, `SELECT doc FROM link_pairing_codes WHERE code_hash = ?`, hash).Scan(&doc)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	c := &PairingCode{Hash: hash}
	return c, json.Unmarshal(doc, c)
}

// OpenCodes are the unexpired codes.
func (s SQLStore) OpenCodes(ctx context.Context, now time.Time) ([]*PairingCode, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT code_hash, doc FROM link_pairing_codes WHERE expires_at > ?`, now.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*PairingCode
	for rows.Next() {
		var h, doc []byte
		if err := rows.Scan(&h, &doc); err != nil {
			return nil, err
		}
		c := &PairingCode{Hash: h}
		if err := json.Unmarshal(doc, c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// PurgeCodes deletes codes that expired before t.
func (s SQLStore) PurgeCodes(ctx context.Context, before time.Time) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM link_pairing_codes WHERE expires_at < ?`, before.UTC())
	return err
}

// PutChange inserts or updates a change.
func (s SQLStore) PutChange(ctx context.Context, c *ChangeRec) error {
	doc, err := json.Marshal(c)
	if err != nil {
		return err
	}
	var key any
	if c.IdempotencyKey != "" {
		key = c.IdempotencyKey
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO link_changes (id, link_id, status, idempotency_key, doc, created_at) VALUES (?,?,?,?,?,?)
		ON DUPLICATE KEY UPDATE status = VALUES(status), doc = VALUES(doc)`, c.ID, c.LinkID, c.Status, key, string(doc), c.CreatedAt.UTC())
	return err
}

func (s SQLStore) scanChange(row *sql.Row) (*ChangeRec, error) {
	var doc []byte
	if err := row.Scan(&doc); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	c := &ChangeRec{}
	return c, json.Unmarshal(doc, c)
}

// GetChange returns a change by ID.
func (s SQLStore) GetChange(ctx context.Context, id string) (*ChangeRec, error) {
	return s.scanChange(s.DB.QueryRowContext(ctx, `SELECT doc FROM link_changes WHERE id = ?`, id))
}

// ChangeByKey returns the change an idempotency key made.
func (s SQLStore) ChangeByKey(ctx context.Context, linkID, key string) (*ChangeRec, error) {
	return s.scanChange(s.DB.QueryRowContext(ctx, `SELECT doc FROM link_changes WHERE link_id = ? AND idempotency_key = ?`, linkID, key))
}

// Changes lists a link's changes, newest first ("" = every link).
func (s SQLStore) Changes(ctx context.Context, linkID string, limit int) ([]ChangeRec, error) {
	q, args := `SELECT doc FROM link_changes`, []any{}
	if linkID != "" {
		q += ` WHERE link_id = ?`
		args = append(args, linkID)
	}
	q += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChangeRec{}
	for rows.Next() {
		var doc []byte
		if err := rows.Scan(&doc); err != nil {
			return nil, err
		}
		var c ChangeRec
		if err := json.Unmarshal(doc, &c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// InstanceID implements Store (app_settings link.instance_id).
func (s SQLStore) InstanceID(ctx context.Context) (string, error) {
	var raw string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE name = 'link.instance_id'`).Scan(&raw)
	if err == nil {
		var id string
		if json.Unmarshal([]byte(raw), &id) == nil && id != "" {
			return id, nil
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	b, _ := json.Marshal(newUUID())
	if _, err := s.DB.ExecContext(ctx, `INSERT IGNORE INTO app_settings (name, value) VALUES ('link.instance_id', ?)`, string(b)); err != nil {
		return "", err
	}
	if err := s.DB.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE name = 'link.instance_id'`).Scan(&raw); err != nil {
		return "", err
	}
	var id string
	return id, json.Unmarshal([]byte(raw), &id)
}

type manifestRev struct {
	Hash     string `json:"hash"`
	Revision int64  `json:"revision"`
}

// BumpManifest implements Store (app_settings link.manifest_revision).
func (s SQLStore) BumpManifest(ctx context.Context, hash string) (int64, error) {
	return s.bump(ctx, "link.manifest_revision", hash)
}

// BumpDNSManifest implements Store (app_settings link.dns_manifest_revision).
func (s SQLStore) BumpDNSManifest(ctx context.Context, hash string) (int64, error) {
	return s.bump(ctx, "link.dns_manifest_revision", hash)
}

// bump records a content hash under an app setting and returns the
// revision (increased when the hash changed).
func (s SQLStore) bump(ctx context.Context, name, hash string) (int64, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var raw string
	var cur manifestRev
	err = tx.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE name = ? FOR UPDATE`, name).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if err == nil {
		_ = json.Unmarshal([]byte(raw), &cur)
	}
	if cur.Hash == hash {
		return cur.Revision, nil
	}
	cur.Hash = hash
	cur.Revision++
	b, _ := json.Marshal(cur)
	if _, err := tx.ExecContext(ctx, `INSERT INTO app_settings (name, value) VALUES (?, ?)
		ON DUPLICATE KEY UPDATE value = VALUES(value)`, name, string(b)); err != nil {
		return 0, err
	}
	return cur.Revision, tx.Commit()
}

// ---------------------------------------------------------------- memory

// MemStore is an in-memory Store (tests).
type MemStore struct {
	mu       sync.Mutex
	instance string
	mrev     manifestRev
	drev     manifestRev
	links    map[string]Link
	codes    []PairingCode
	changes  map[string]ChangeRec
	settings map[string]string
}

// NewMemStore returns an empty in-memory store.
func NewMemStore() *MemStore {
	return &MemStore{links: map[string]Link{}, changes: map[string]ChangeRec{}}
}

func clone[T any](v T) T {
	b, _ := json.Marshal(v)
	var out T
	_ = json.Unmarshal(b, &out)
	return out
}

// ActiveLink implements Store.
func (m *MemStore) ActiveLink(_ context.Context, kind string) (*Link, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var best *Link
	for _, l := range m.links {
		if l.State != StateUnlinked && kindOf(&l) == peerKind(kind) && (best == nil || l.CreatedAt.After(best.CreatedAt)) {
			c := clone(l)
			best = &c
		}
	}
	if best == nil {
		return nil, ErrNotFound
	}
	return best, nil
}

// GetLink implements Store.
func (m *MemStore) GetLink(_ context.Context, id string) (*Link, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.links[id]
	if !ok {
		return nil, ErrNotFound
	}
	c := clone(l)
	return &c, nil
}

// SaveLink implements Store.
func (m *MemStore) SaveLink(_ context.Context, l *Link) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.links[l.ID] = clone(*l)
	return nil
}

// PutCode implements Store.
func (m *MemStore) PutCode(_ context.Context, c *PairingCode) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cc := clone(*c)
	cc.Hash = slices.Clone(c.Hash)
	for i := range m.codes {
		if bytes.Equal(m.codes[i].Hash, c.Hash) {
			m.codes[i] = cc
			return nil
		}
	}
	m.codes = append(m.codes, cc)
	return nil
}

// GetCode implements Store.
func (m *MemStore) GetCode(_ context.Context, hash []byte) (*PairingCode, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.codes {
		if bytes.Equal(c.Hash, hash) {
			cc := clone(c)
			cc.Hash = slices.Clone(c.Hash)
			return &cc, nil
		}
	}
	return nil, ErrNotFound
}

// OpenCodes implements Store.
func (m *MemStore) OpenCodes(_ context.Context, now time.Time) ([]*PairingCode, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*PairingCode
	for _, c := range m.codes {
		if c.ExpiresAt.After(now) {
			cc := clone(c)
			cc.Hash = slices.Clone(c.Hash)
			out = append(out, &cc)
		}
	}
	return out, nil
}

// PurgeCodes implements Store.
func (m *MemStore) PurgeCodes(_ context.Context, before time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.codes = slices.DeleteFunc(m.codes, func(c PairingCode) bool { return c.ExpiresAt.Before(before) })
	return nil
}

// PutChange implements Store.
func (m *MemStore) PutChange(_ context.Context, c *ChangeRec) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c.IdempotencyKey != "" {
		for _, x := range m.changes {
			if x.ID != c.ID && x.LinkID == c.LinkID && x.IdempotencyKey == c.IdempotencyKey {
				return errors.New("duplicate idempotency key")
			}
		}
	}
	m.changes[c.ID] = clone(*c)
	return nil
}

// GetChange implements Store.
func (m *MemStore) GetChange(_ context.Context, id string) (*ChangeRec, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.changes[id]
	if !ok {
		return nil, ErrNotFound
	}
	cc := clone(c)
	return &cc, nil
}

// ChangeByKey implements Store.
func (m *MemStore) ChangeByKey(_ context.Context, linkID, key string) (*ChangeRec, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.changes {
		if c.LinkID == linkID && c.IdempotencyKey == key {
			cc := clone(c)
			return &cc, nil
		}
	}
	return nil, ErrNotFound
}

// Changes implements Store.
func (m *MemStore) Changes(_ context.Context, linkID string, limit int) ([]ChangeRec, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []ChangeRec{}
	for _, c := range m.changes {
		if linkID == "" || c.LinkID == linkID {
			out = append(out, clone(c))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt) || (out[i].CreatedAt.Equal(out[j].CreatedAt) && out[i].ID > out[j].ID)
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// InstanceID implements Store.
func (m *MemStore) InstanceID(_ context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.instance == "" {
		m.instance = newUUID()
	}
	return m.instance, nil
}

// BumpManifest implements Store.
func (m *MemStore) BumpManifest(_ context.Context, hash string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.mrev.Hash != hash {
		m.mrev.Hash = hash
		m.mrev.Revision++
	}
	return m.mrev.Revision, nil
}

// BumpDNSManifest implements Store.
func (m *MemStore) BumpDNSManifest(_ context.Context, hash string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.drev.Hash != hash {
		m.drev.Hash = hash
		m.drev.Revision++
	}
	return m.drev.Revision, nil
}
