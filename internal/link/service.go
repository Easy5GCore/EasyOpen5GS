package link

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/cluster"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/jobs"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
	"github.com/Easy5GCore/EasyOpen5GS/internal/provision"
)

// Error is a link failure with a stable code (the API's problem type is
// urn:easyopen5gs:problem:<Code>).
type Error struct {
	Status     int
	Code       string
	Detail     string
	Errors     []FieldError
	RetryAfter int
	LinkState  string
}

func (e *Error) Error() string { return e.Detail }

func errf(status int, code, format string, a ...any) *Error {
	return &Error{Status: status, Code: code, Detail: fmt.Sprintf(format, a...)}
}

// Core is what the link needs of the core provisioner.
type Core interface {
	Plans(ctx context.Context) (*provision.Plans, error)
	HostFacts(ctx context.Context) (core.HostFacts, error)
	PlanSite(ctx context.Context, s core.Site, admin network.Admin) (*provision.Preview, error)
	DeploySite(ctx context.Context, d provision.SiteDeploy) (uint64, error)
	RebaseDraftIMS(ctx context.Context, deployed core.Site) (string, string, error)
	RestartMobility(ctx context.Context, by uint64, reason string) (uint64, error)
	JobVersion(ctx context.Context, jobID uint64) uint64
	Running() uint64
	NetworkPending(ctx context.Context) (bool, error)
}

// JobReader reads jobs.
type JobReader interface {
	Get(ctx context.Context, id uint64) (*jobs.Job, error)
}

// Principals manages the link's service principal and its tokens.
type Principals interface {
	CreateServiceAccount(ctx context.Context, name, description string, roles []string) (uint64, error)
	ServiceAccounts(ctx context.Context) ([]auth.ServiceAccount, error)
	CreateToken(ctx context.Context, userID uint64, name string, o auth.TokenOptions) (*auth.CreatedToken, error)
	RevokeAPIToken(ctx context.Context, id, userID uint64) error
	SetTokenSources(ctx context.Context, tokenID uint64, sources []string) error
	SetTokenExpiry(ctx context.Context, tokenID uint64, at time.Time) error
	DisableServiceAccount(ctx context.Context, id uint64) error
	EnableServiceAccount(ctx context.Context, id uint64) error
}

// Sealer encrypts the pairing retry window's token at rest.
type Sealer interface {
	Seal(identity string, plaintext []byte) ([]byte, error)
	Open(identity string, sealed []byte) ([]byte, error)
}

// Deps are the link service's collaborators. Optional ones may be nil.
type Deps struct {
	Store      Store
	Core       Core
	Jobs       JobReader
	Principals Principals
	Sealer     Sealer
	Subs       Subscribers
	// Devices keeps the device names EasyIMS reports (optional).
	Devices DeviceStore
	Log     *slog.Logger
	// Audit records a link action (optional).
	Audit func(ctx context.Context, action, actor string, details map[string]any, err error)
	// Version is this appliance's version.
	Version string
	// CAPEM returns the appliance CA (PEM) the UI certificate is issued
	// from; nil or an error: no pin material.
	CAPEM func() ([]byte, error)
	// BGPStates maps BGP neighbors to their session state (optional).
	BGPStates func(ctx context.Context) map[string]string
	// Pair reports this node's high-availability pair (optional; nil
	// result: a single node).
	Pair func(ctx context.Context) *PairView
	// ClientIP reports the caller's address of the request in ctx
	// (optional): recorded as the address EasyIMS last called from.
	ClientIP func(ctx context.Context) string
	// APINodes are the pair's API endpoints for the manifest (nil: none).
	APINodes func(ctx context.Context) []CoreAPINode
	// Cluster is the EasyCore cluster model for the manifests' cluster
	// field (optional; status, never content).
	Cluster func(ctx context.Context) *cluster.Model
	// Time reports the host clock (optional).
	Time func(ctx context.Context) TimeStatus
	// LiveNames are the names hand edits of the NF files need, for the DNS
	// manifest (optional).
	LiveNames func(ctx context.Context) []core.LiveName
	// CoreStatus summarises the core for the heartbeat (optional).
	CoreStatus func(ctx context.Context) CoreStatus
	// Now is the clock (tests); default time.Now.
	Now func() time.Time
	// Poll is how often a running change's job is read (default 1 s).
	Poll time.Duration
	// DNSPoll is how often a DNS manifest long poll looks again besides
	// CoreChanged (default 5 s).
	DNSPoll time.Duration
}

// Service is the core side of the link.
type Service struct {
	d  Deps
	mu sync.Mutex // serialises link writes

	lmu      sync.Mutex
	limiters map[string]*rate.Limiter

	wmu      sync.Mutex
	watching map[string]bool

	tmu     sync.Mutex // guards the last contact writes below
	touched map[string]touchMark
	cmu     sync.Mutex
	changed chan struct{} // closed by CoreChanged

	// easydns reports the EasyDNS this core owns (SetEasyDNS).
	easydns func(ctx context.Context) *EasyDNSInfo

	// dmu guards lastDNS (the DNS manifest built last on this node) and
	// onDNS (SetOnDNSRevision).
	dmu     sync.Mutex
	lastDNS *DNSManifest
	onDNS   func(ctx context.Context, rev int64, changed []ChangedRecord)

	clmu sync.Mutex // guards d.Cluster (set once the API server is built)
}

// touchMark is a link's last contact written to the database: EasyIMS and
// EasyDNS each have their own, so one's calls never hide the other's.
type touchMark struct {
	node, from string
	at         time.Time
}

// New returns the link service.
func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.Poll == 0 {
		d.Poll = time.Second
	}
	if d.DNSPoll == 0 {
		d.DNSPoll = 5 * time.Second
	}
	return &Service{d: d, limiters: map[string]*rate.Limiter{}, watching: map[string]bool{}, touched: map[string]touchMark{}}
}

func (s *Service) now() time.Time { return s.d.Now().UTC() }

// SetCluster sets where the manifests' cluster field comes from (the API
// server's cluster view, set once it is built).
func (s *Service) SetCluster(f func(ctx context.Context) *cluster.Model) {
	s.clmu.Lock()
	s.d.Cluster = f
	s.clmu.Unlock()
}

// cluster is the cluster model for a manifest (nil: none).
func (s *Service) cluster(ctx context.Context) *cluster.Model {
	s.clmu.Lock()
	f := s.d.Cluster
	s.clmu.Unlock()
	if f == nil {
		return nil
	}
	return f(ctx)
}

func (s *Service) audit(ctx context.Context, action, actor string, details map[string]any, err error) {
	if s.d.Audit != nil {
		s.d.Audit(context.WithoutCancel(ctx), action, actor, details, err)
	}
}

// active returns a peer kind's active link (nil when none).
func (s *Service) active(ctx context.Context, kind string) (*Link, error) {
	l, err := s.d.Store.ActiveLink(ctx, peerKind(kind))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	return l, err
}

// ActiveLink is a peer kind's active link (404 link.not_linked when none).
func (s *Service) ActiveLink(ctx context.Context, kind string) (*Link, error) {
	if !slices.Contains(PeerKinds, peerKind(kind)) {
		return nil, &Error{Status: 422, Code: "link.invalid", Detail: "unknown peer kind",
			Errors: []FieldError{{Location: "query.kind", Message: strings.Join(PeerKinds, " or "), Value: kind}}}
	}
	l, err := s.active(ctx, kind)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, errf(404, "link.not_linked", "this core isn't linked to an %s", peerTitle(kind))
	}
	return l, nil
}

// principalName is a link's service account: link:<name> for EasyIMS,
// link:dns-<name> for EasyDNS (so the two never share an account).
func principalName(kind, name string) string {
	if peerKind(kind) == PeerEasyDNS {
		return "link:dns-" + name
	}
	return "link:" + name
}

// Owner says who owns the core's EasyIMS settings: "link:<id>" while a
// link manages them, "local" while its administrator overrides the link,
// "" without a link, or while the link has no IMS settings yet (EasyIMS
// paired only to read subscribers: the IMS section stays editable).
func (s *Service) Owner(ctx context.Context) string {
	l, err := s.active(ctx, PeerEasyIMS)
	if err != nil || l == nil {
		return ""
	}
	if l.Intent == nil && !l.Overridden {
		return ""
	}
	if l.Overridden {
		return "local"
	}
	return "link:" + l.ID
}

func randomID(prefix string, n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return prefix + strings.ToUpper(base32Crockford(b))[:min(len(base32Crockford(b)), n*8/5)]
}

const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// base32Crockford encodes b in Crockford's base32 (no padding).
func base32Crockford(b []byte) string {
	var out []byte
	var acc uint32
	bits := 0
	for _, x := range b {
		acc = acc<<8 | uint32(x)
		bits += 8
		for bits >= 5 {
			out = append(out, crockford[(acc>>(bits-5))&31])
			bits -= 5
		}
	}
	if bits > 0 {
		out = append(out, crockford[(acc<<(5-bits))&31])
	}
	return string(out)
}

// codeLen is a pairing code's length: 24 Crockford base32 characters (120
// random bits), shown in six groups of four.
const codeLen = 24

func newCode() string {
	b := make([]byte, 15)
	_, _ = rand.Read(b)
	c := base32Crockford(b)[:codeLen]
	var g []string
	for i := 0; i < codeLen; i += 4 {
		g = append(g, c[i:i+4])
	}
	return strings.Join(g, "-")
}

// normCode canonicalises a typed code (case, separators, Crockford's
// aliases I/L → 1, O → 0).
func normCode(c string) string {
	c = strings.ToUpper(c)
	r := strings.NewReplacer("-", "", " ", "", "I", "1", "L", "1", "O", "0")
	return r.Replace(c)
}

func codeHash(c string) []byte {
	h := sha256.Sum256([]byte("eo5g-pair:" + normCode(c)))
	return h[:]
}

// Pin is the pin of the appliance CA: sha256:<base64url of SHA-256 of
// its DER>.
func Pin(caPEM []byte) (string, error) {
	blk, _ := pem.Decode(caPEM)
	if blk == nil {
		return "", errors.New("no CA certificate")
	}
	if _, err := x509.ParseCertificate(blk.Bytes); err != nil {
		return "", err
	}
	h := sha256.Sum256(blk.Bytes)
	return "sha256:" + base64.RawURLEncoding.EncodeToString(h[:]), nil
}

// ---------------------------------------------------------------- hello

// Hello is the public greeting (GET /link/hello): enough to verify the
// pin before anything is sent, no version (no fingerprinting).
type Hello struct {
	Product     string   `json:"product" example:"EasyOpen5GS"`
	InstanceID  string   `json:"instance_id" example:"8d0c5a8e-3c1e-4a8e-9a43-1f0d6f5b2c11"`
	LinkAPI     []int    `json:"link_api" example:"[1]"`
	PairingOpen bool     `json:"pairing_open" doc:"An unexpired pairing code exists"`
	Linked      bool     `json:"linked" doc:"The core is linked to an EasyIMS"`
	LinkedKinds []string `json:"linked_kinds" example:"[\"easyims\"]" doc:"The peer kinds the core is linked to (easyims, easydns): one link per kind"`
	TLS         HelloTLS `json:"tls"`
}

// HelloTLS is the pin material.
type HelloTLS struct {
	Mode  string `json:"mode" enum:"appliance_ca,none" example:"appliance_ca" doc:"appliance_ca: verify the UI certificate against ca_pem, whose SHA-256 is the pairing link's pin"`
	CAPEM string `json:"ca_pem" doc:"The appliance CA certificate (PEM) that issues the UI certificate"`
	Pin   string `json:"pin" example:"sha256:3q2-7wQ9uYdM0kW1Z1o1n7b6q6m1e9cX0kq2b3b4d5c" doc:"sha256: + base64url of the SHA-256 of the CA's DER"`
}

// Hello answers GET /link/hello.
func (s *Service) Hello(ctx context.Context) (*Hello, error) {
	id, err := s.d.Store.InstanceID(ctx)
	if err != nil {
		return nil, err
	}
	h := &Hello{Product: "EasyOpen5GS", InstanceID: id, LinkAPI: slices.Clone(APIVersions), LinkedKinds: []string{}, TLS: HelloTLS{Mode: "none"}}
	codes, err := s.d.Store.OpenCodes(ctx, s.now())
	if err != nil {
		return nil, err
	}
	for _, c := range codes {
		if c.UsedAt == nil && !c.Burnt {
			h.PairingOpen = true
		}
	}
	for _, k := range PeerKinds {
		if l, err := s.active(ctx, k); err == nil && l != nil {
			h.Linked = h.Linked || k == PeerEasyIMS
			h.LinkedKinds = append(h.LinkedKinds, k)
		}
	}
	if s.d.CAPEM != nil {
		if ca, err := s.d.CAPEM(); err == nil {
			if pin, err := Pin(ca); err == nil {
				h.TLS = HelloTLS{Mode: "appliance_ca", CAPEM: string(ca), Pin: pin}
			}
		}
	}
	return h, nil
}

// ---------------------------------------------------------------- minting

// MintRequest asks for a pairing link.
type MintRequest struct {
	PeerKind   string   `json:"peer_kind" required:"false" enum:"easyims,easydns" example:"easyims" doc:"The peer the code pairs: easyims (absent: the default) or easydns. Only that kind's POST /link/pair accepts it"`
	Scopes     []string `json:"scopes" required:"false" example:"[\"subscribers.read\",\"subscribers.ims_access\",\"core.restart_mobility\"]" doc:"Optional scopes granted on top of link.peer. EasyIMS: subscribers.read, subscribers.keys (SIM keys; off unless listed), subscribers.ims_access, core.restart_mobility; absent: the defaults (all but subscribers.keys). EasyDNS: dns.read, always granted"`
	Policy     *Policy  `json:"policy" required:"false" nullref:"true" doc:"EasyIMS only: what it may apply on its own; absent: auto_apply brief, no core approval, metrics shared. Ignored for EasyDNS (it applies nothing)"`
	TTLMinutes int      `json:"ttl_minutes" required:"false" minimum:"0" maximum:"60" example:"15" doc:"How long the code is valid (1-60; 0 or absent: 15)"`
	Host       string   `json:"host" required:"false" example:"core.example.net:8443" doc:"host[:port] the peer reaches this core at (in the pairing link); absent: the address this request came to"`
}

// Minted is a pairing link.
type Minted struct {
	PeerKind    string    `json:"peer_kind" enum:"easyims,easydns" example:"easyims" doc:"The peer the code pairs"`
	PairingLink string    `json:"pairing_link" example:"eo5glink://core.example.net:8443?v=1&code=K7QF-9MZD-2WXC-HT4N-PV8R-6JLA&pin=sha256:3q2-7wQ9uYdM0kW1Z1o1n7b6q6m1e9cX0kq2b3b4d5c&exp=2026-12-17T08:15:00Z" doc:"Paste on EasyIMS's Packet core page (EasyDNS: its core pairing; the link then ends in &kind=easydns)"`
	Code        string    `json:"code" example:"K7QF-9MZD-2WXC-HT4N-PV8R-6JLA" doc:"One-time code (shown once; stored as a hash)"`
	Pin         string    `json:"pin" example:"sha256:3q2-7wQ9uYdM0kW1Z1o1n7b6q6m1e9cX0kq2b3b4d5c"`
	URL         string    `json:"url" example:"https://core.example.net:8443"`
	ExpiresAt   time.Time `json:"expires_at"`
	Scopes      []string  `json:"scopes" doc:"Granted scopes (link.peer included)"`
	Policy      Policy    `json:"policy"`
}

// DefaultScopes are granted when a mint request names none.
var DefaultScopes = []string{string(auth.PermSubscribersRead), string(auth.PermSubscribersIMSAccess), string(auth.PermCoreRestartMobility)}

var grantable = []string{string(auth.PermSubscribersRead), string(auth.PermSubscribersKeys), string(auth.PermSubscribersIMSAccess),
	string(auth.PermCoreRestartMobility)}

// DNSScopes are an EasyDNS link's scopes on top of link.peer: always all of
// them.
var DNSScopes = []string{string(auth.PermDNSRead)}

func checkPolicy(p Policy) *Error {
	switch p.AutoApply {
	case ImpactNone, ImpactHitless, ImpactBrief:
		return nil
	case ImpactDisruptive:
		return &Error{Status: 422, Code: "link.invalid", Detail: "disruptive changes are never applied automatically",
			Errors: []FieldError{{Location: "body.policy.auto_apply", Message: "none, hitless or brief", Value: p.AutoApply}}}
	}
	return &Error{Status: 422, Code: "link.invalid", Detail: "unknown auto_apply",
		Errors: []FieldError{{Location: "body.policy.auto_apply", Message: "none, hitless or brief", Value: p.AutoApply}}}
}

// Mint makes a pairing link (POST /link/pairing-codes). host is where
// the request came to (host[:port]).
func (s *Service) Mint(ctx context.Context, in MintRequest, host, by string) (*Minted, error) {
	kind := peerKind(in.PeerKind)
	if !slices.Contains(PeerKinds, kind) {
		return nil, &Error{Status: 422, Code: "link.invalid", Detail: "unknown peer kind",
			Errors: []FieldError{{Location: "body.peer_kind", Message: strings.Join(PeerKinds, " or "), Value: in.PeerKind}}}
	}
	scopes := DefaultScopes
	if kind == PeerEasyDNS {
		for i, sc := range in.Scopes {
			if sc != string(auth.PermLinkPeer) && !slices.Contains(DNSScopes, sc) {
				return nil, &Error{Status: 422, Code: "link.invalid", Detail: "unknown scope for an EasyDNS link",
					Errors: []FieldError{{Location: fmt.Sprintf("body.scopes[%d]", i), Message: strings.Join(DNSScopes, ", "), Value: sc}}}
			}
		}
		scopes = DNSScopes
	} else if in.Scopes != nil {
		scopes = nil
		for i, sc := range in.Scopes {
			if sc == string(auth.PermLinkPeer) {
				continue
			}
			if !slices.Contains(grantable, sc) {
				return nil, &Error{Status: 422, Code: "link.invalid", Detail: "unknown scope",
					Errors: []FieldError{{Location: fmt.Sprintf("body.scopes[%d]", i), Message: strings.Join(grantable, ", "), Value: sc}}}
			}
			if !slices.Contains(scopes, sc) {
				scopes = append(scopes, sc)
			}
		}
	}
	scopes = append([]string{string(auth.PermLinkPeer)}, scopes...)
	pol := DefaultPolicy
	if in.Policy != nil && kind == PeerEasyIMS {
		pol = *in.Policy
	}
	if e := checkPolicy(pol); e != nil {
		return nil, e
	}
	ttl := in.TTLMinutes
	if ttl <= 0 {
		ttl = 15
	}
	if in.Host != "" {
		host = in.Host
	}
	if host == "" {
		return nil, errf(422, "link.invalid", "give the host the peer reaches this core at")
	}
	pin := ""
	if s.d.CAPEM != nil {
		if ca, err := s.d.CAPEM(); err == nil {
			pin, _ = Pin(ca)
		}
	}
	if pin == "" {
		return nil, errf(409, "link.no_appliance_ca", "this core has no appliance CA to pin (plain HTTP or no certificate store)")
	}
	code := newCode()
	now := s.now()
	pc := &PairingCode{Hash: codeHash(code), PeerKind: kind, Scopes: scopes, Policy: pol, ExpiresAt: now.Add(time.Duration(ttl) * time.Minute), CreatedAt: now, CreatedBy: by}
	if err := s.d.Store.PutCode(ctx, pc); err != nil {
		return nil, err
	}
	_ = s.d.Store.PurgeCodes(ctx, now.Add(-24*time.Hour))
	exp := pc.ExpiresAt.Format(time.RFC3339)
	m := &Minted{PeerKind: kind, Code: code, Pin: pin, URL: "https://" + host, ExpiresAt: pc.ExpiresAt, Scopes: scopes, Policy: pol,
		PairingLink: "eo5glink://" + host + "?v=1&code=" + code + "&pin=" + pin + "&exp=" + exp}
	if kind != PeerEasyIMS {
		// EasyIMS's links are unchanged; others name their peer.
		m.PairingLink += "&kind=" + kind
	}
	s.audit(ctx, "link.pairing_code", by, map[string]any{"peer_kind": kind, "scopes": scopes, "policy": pol, "expires_at": exp}, nil)
	return m, nil
}

// RevokeResult answers DELETE /link/pairing-codes.
type RevokeResult struct {
	Revoked int `json:"revoked" example:"1" doc:"Open (unused, unexpired) pairing codes that stopped working"`
}

// RevokeCodes burns every open pairing code of a peer kind ("": of every
// kind) (DELETE /link/pairing-codes): a pairing link shown by mistake, or
// one no longer wanted. Codes already used keep their idempotent retry
// window; the link they made stays.
func (s *Service) RevokeCodes(ctx context.Context, kind, by string) (*RevokeResult, error) {
	if kind != "" && !slices.Contains(PeerKinds, kind) {
		return nil, &Error{Status: 422, Code: "link.invalid", Detail: "unknown peer kind",
			Errors: []FieldError{{Location: "query.kind", Message: strings.Join(PeerKinds, " or "), Value: kind}}}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	codes, err := s.d.Store.OpenCodes(ctx, s.now())
	if err != nil {
		return nil, err
	}
	out := &RevokeResult{}
	for _, c := range codes {
		if c.UsedAt != nil || c.Burnt || (kind != "" && peerKind(c.PeerKind) != kind) {
			continue
		}
		c.Burnt = true
		if err := s.d.Store.PutCode(ctx, c); err != nil {
			return nil, err
		}
		out.Revoked++
	}
	s.audit(ctx, "link.pairing_code_revoke", by, map[string]any{"revoked": out.Revoked, "peer_kind": kind}, nil)
	return out, nil
}

// ---------------------------------------------------------------- pairing

// PairRequest is the body of POST /link/pair.
type PairRequest struct {
	Code        string       `json:"code" example:"K7QF-9MZD-2WXC-HT4N-PV8R-6JLA" doc:"The pairing link's code"`
	Peer        Peer         `json:"peer"`
	IMSManifest *IMSManifest `json:"ims_manifest" required:"false" nullref:"true" doc:"EasyIMS only, optional: stored as the first intent; the answer then carries its plan"`
}

// IntentRef identifies a stored intent.
type IntentRef struct {
	Revision int64     `json:"revision" example:"17"`
	ETag     string    `json:"etag" example:"\"i17-5c1d2e3f\""`
	StoredAt time.Time `json:"stored_at"`
}

// PairResult is the answer to POST /link/pair.
type PairResult struct {
	LinkID         string       `json:"link_id" example:"lnk_01JFX3M7Q2"`
	Token          string       `json:"token" example:"eo5g_1a2b3c4d_..." doc:"The link token: send as Authorization: Bearer. Shown here only (and on a retry within 10 minutes)"`
	TokenPrefix    string       `json:"token_prefix" example:"1a2b3c4d"`
	Scopes         []string     `json:"scopes"`
	Policy         Policy       `json:"policy"`
	AllowedSources []string     `json:"allowed_sources" example:"[\"198.51.100.10/32\"]" doc:"The token works only from these sources (the pair request's address)"`
	CoreManifest   CoreManifest `json:"core_manifest"`
	Intent         *IntentRef   `json:"intent" nullref:"true"`
	Plan           *Plan        `json:"plan" nullref:"true" doc:"The plan of ims_manifest (null without one, in sync, or before the core's first deployment)"`
	Warnings       []Warning    `json:"warnings"`
}

var rePeerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,58}$`)

func (s *Service) allow(src string) bool {
	s.lmu.Lock()
	defer s.lmu.Unlock()
	l, ok := s.limiters[src]
	if !ok {
		if len(s.limiters) > 1000 {
			s.limiters = map[string]*rate.Limiter{}
		}
		l = rate.NewLimiter(rate.Every(6*time.Second), 10)
		s.limiters[src] = l
	}
	return l.Allow()
}

// failAttempt counts a wrong code against every open code (five burn it).
func (s *Service) failAttempt(ctx context.Context) {
	codes, err := s.d.Store.OpenCodes(ctx, s.now())
	if err != nil {
		return
	}
	for _, c := range codes {
		if c.UsedAt != nil || c.Burnt {
			continue
		}
		c.Attempts++
		if c.Attempts >= 5 {
			c.Burnt = true
		}
		_ = s.d.Store.PutCode(ctx, c)
	}
}

var errCodeInvalid = &Error{Status: 401, Code: "link.code_invalid", Detail: "the pairing code is wrong, expired, already used or for another kind of peer: make a new pairing link on EasyOpen5GS"}

// Pair exchanges a pairing code for a link token (POST /link/pair). src is
// the request's source address: the token is bound to it.
func (s *Service) Pair(ctx context.Context, in PairRequest, src string) (*PairResult, error) {
	if !s.allow(src) {
		return nil, &Error{Status: 429, Code: "link.rate_limited", Detail: "too many pairing attempts from this address", RetryAfter: 60}
	}
	srcIP := net.ParseIP(src)
	if srcIP == nil {
		return nil, errf(400, "link.invalid", "unknown source address")
	}
	now := s.now()
	pc, err := s.d.Store.GetCode(ctx, codeHash(in.Code))
	if errors.Is(err, ErrNotFound) {
		open := false
		if codes, err := s.d.Store.OpenCodes(ctx, now); err == nil {
			for _, c := range codes {
				open = open || (c.UsedAt == nil && !c.Burnt)
			}
		}
		if !open {
			return nil, errf(404, "link.pairing_closed", "pairing isn't open on this core: make a pairing link on EasyOpen5GS (IMS & voice → Pair)")
		}
		s.failAttempt(ctx)
		return nil, errCodeInvalid
	}
	if err != nil {
		return nil, err
	}
	// A retry within 10 minutes of the same pairing gets the same answer.
	if pc.UsedAt != nil {
		if pc.PeerInstance == in.Peer.InstanceID && in.Peer.Kind == peerKind(pc.PeerKind) && now.Sub(*pc.UsedAt) < 10*time.Minute && len(pc.TokenSealed) > 0 && s.d.Sealer != nil {
			tok, err := s.d.Sealer.Open("link.pair."+pc.LinkID, pc.TokenSealed)
			if err == nil {
				l, err := s.d.Store.GetLink(ctx, pc.LinkID)
				if err == nil && l.State != StateUnlinked {
					return s.pairResult(ctx, l, string(tok), nil, nil)
				}
			}
		}
		return nil, errCodeInvalid
	}
	if pc.Burnt || now.After(pc.ExpiresAt) {
		return nil, errCodeInvalid
	}
	// The peer.
	p := in.Peer
	var ferr []FieldError
	if !slices.Contains(PeerKinds, p.Kind) {
		ferr = append(ferr, FieldError{Location: "body.peer.kind", Message: strings.Join(PeerKinds, " or "), Value: p.Kind})
	}
	if p.InstanceID == "" || len(p.InstanceID) > 64 {
		ferr = append(ferr, FieldError{Location: "body.peer.instance_id", Message: "the peer's instance ID (1-64 characters)"})
	}
	if !rePeerName.MatchString(p.Name) || len(principalName(p.Kind, p.Name)) > 64 {
		ferr = append(ferr, FieldError{Location: "body.peer.name", Message: "the peer's host name: letters, digits, '.', '_' or '-' (at most 59; EasyDNS 55)", Value: p.Name})
	}
	if p.Kind == PeerEasyDNS && in.IMSManifest != nil {
		ferr = append(ferr, FieldError{Location: "body.ims_manifest", Message: "EasyIMS only"})
	}
	if len(ferr) > 0 {
		return nil, &Error{Status: 422, Code: "link.invalid", Detail: "the peer description is invalid", Errors: ferr}
	}
	// A code pairs the kind it was minted for: any other gets the same
	// answer as a wrong code (the code stays usable by its own kind).
	if p.Kind != peerKind(pc.PeerKind) {
		return nil, errCodeInvalid
	}
	if !slices.Contains(p.LinkAPI, 1) {
		return nil, &Error{Status: 422, Code: "link.schema_unsupported", Detail: "this core speaks link API 1; the peer offers none of it"}
	}
	plans, err := s.d.Core.Plans(ctx)
	if err != nil {
		return nil, err
	}
	var warns []Warning
	if m := in.IMSManifest; m != nil {
		if e := s.checkManifest(*m, plans); e != nil {
			return nil, e
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.active(ctx, p.Kind)
	if err != nil {
		return nil, err
	}
	if cur != nil && cur.Peer.InstanceID != p.InstanceID {
		return nil, &Error{Status: 409, Code: "link.already_linked",
			Detail: fmt.Sprintf("this core is linked to another %s (%s): unlink it there first", peerTitle(p.Kind), cur.Peer.Name)}
	}
	// The service principal (reused when the same peer pairs again).
	name := principalName(p.Kind, p.Name)
	var principal uint64
	if accts, err := s.d.Principals.ServiceAccounts(ctx); err == nil {
		for _, a := range accts {
			if a.Name == name {
				principal = a.ID
				for _, t := range a.Tokens {
					if !t.Revoked {
						_ = s.d.Principals.RevokeAPIToken(ctx, t.ID, a.ID)
					}
				}
				_ = s.d.Principals.EnableServiceAccount(ctx, a.ID)
			}
		}
	}
	if principal == 0 {
		role := auth.RoleIMSLink
		if p.Kind == PeerEasyDNS {
			role = auth.RoleDNSLink
		}
		principal, err = s.d.Principals.CreateServiceAccount(ctx, name, peerTitle(p.Kind)+" link ("+p.Name+")", []string{role})
		if err != nil {
			return nil, err
		}
	}
	sources := []string{srcIP.String() + "/32"}
	if srcIP.To4() == nil {
		sources = []string{srcIP.String() + "/128"}
	}
	perms := make([]auth.Permission, 0, len(pc.Scopes))
	for _, sc := range pc.Scopes {
		perms = append(perms, auth.Permission(sc))
	}
	tok, err := s.d.Principals.CreateToken(ctx, principal, peerTitle(p.Kind)+" link", auth.TokenOptions{Perms: perms, LinkScopes: true, AllowedSources: sources})
	if err != nil {
		return nil, err
	}
	l := cur
	if l == nil {
		key := make([]byte, 32)
		_, _ = rand.Read(key)
		l = &Link{ID: randomID("lnk_", 10), State: StateLinked, CreatedAt: now, DigestKey: key}
	}
	l.Peer, l.Scopes, l.Policy, l.AllowedSources = p, pc.Scopes, pc.Policy, sources
	l.PrincipalID, l.TokenID, l.CreatedBy = principal, tok.ID, pc.CreatedBy
	if err := s.d.Store.SaveLink(ctx, l); err != nil {
		return nil, err
	}
	used := now
	pc.UsedAt, pc.LinkID, pc.PeerInstance = &used, l.ID, p.InstanceID
	if s.d.Sealer != nil {
		if sealed, err := s.d.Sealer.Seal("link.pair."+l.ID, []byte(tok.Token)); err == nil {
			pc.TokenSealed = sealed
		}
	}
	if err := s.d.Store.PutCode(ctx, pc); err != nil {
		return nil, err
	}
	var plan *Plan
	if m := in.IMSManifest; m != nil {
		ir, err := s.putIntentLocked(ctx, l, *m, "", false)
		switch {
		case err == nil:
			plan = ir.Plan
		case errorCode(err) == "link.core_not_deployed":
			warns = append(warns, Warning{Code: "link.core_not_deployed", Message: "the intent is stored; its plan comes after the core's first deployment"})
		default:
			return nil, err
		}
		l, _ = s.d.Store.GetLink(ctx, l.ID)
	}
	s.audit(ctx, "link.pair", name, map[string]any{"link_id": l.ID, "peer_kind": p.Kind, "peer": p.Name, "peer_instance": p.InstanceID, "scopes": l.Scopes,
		"allowed_sources": sources}, nil)
	return s.pairResult(ctx, l, tok.Token, plan, warns)
}

func errorCode(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func (s *Service) pairResult(ctx context.Context, l *Link, token string, plan *Plan, warns []Warning) (*PairResult, error) {
	m, _, err := s.Manifest(ctx)
	if err != nil {
		return nil, err
	}
	prefix := ""
	if parts := strings.SplitN(strings.TrimPrefix(token, "eo5g_"), "_", 2); len(parts) == 2 {
		prefix = parts[0]
	}
	out := &PairResult{LinkID: l.ID, Token: token, TokenPrefix: prefix, Scopes: l.Scopes, Policy: l.Policy, AllowedSources: l.AllowedSources,
		CoreManifest: *m, Plan: plan, Warnings: warns}
	if out.Warnings == nil {
		out.Warnings = []Warning{}
	}
	if l.Intent != nil && l.IntentStoredAt != nil {
		out.Intent = &IntentRef{Revision: l.Intent.Revision, ETag: l.IntentETag, StoredAt: *l.IntentStoredAt}
	}
	return out, nil
}

// checkManifest validates a manifest against the core: 422 link.invalid,
// 422 link.schema_unsupported, 409 link.plmn_mismatch.
func (s *Service) checkManifest(m IMSManifest, plans *provision.Plans) *Error {
	site := plans.Draft
	if plans.Applied != nil {
		site = *plans.Applied
	}
	if m.SchemaVer != SchemaVersion {
		return &Error{Status: 422, Code: "link.schema_unsupported", Detail: fmt.Sprintf("manifest schema %d; this core speaks %d", m.SchemaVer, SchemaVersion)}
	}
	if m.PLMN.MCC != site.Identity.MCC || m.PLMN.MNC != site.Identity.MNC {
		return &Error{Status: 409, Code: "link.plmn_mismatch", Detail: fmt.Sprintf("PLMN differs: EasyIMS %s/%s, core %s/%s; change one side's PLMN",
			m.PLMN.MCC, m.PLMN.MNC, site.Identity.MCC, site.Identity.MNC)}
	}
	if errs, _ := Validate(m, site); len(errs) > 0 {
		return &Error{Status: 422, Code: "link.invalid", Detail: "the IMS manifest is invalid", Errors: errs}
	}
	return nil
}

// LinkFor returns the active link of a link principal, whatever its peer
// kind (401 link.token_revoked when it has none).
func (s *Service) LinkFor(ctx context.Context, principalID uint64) (*Link, error) {
	var l *Link
	for _, k := range PeerKinds {
		cur, err := s.active(ctx, k)
		if err != nil {
			return nil, err
		}
		if cur != nil && cur.PrincipalID == principalID {
			l = cur
			break
		}
	}
	if l == nil {
		return nil, &Error{Status: 401, Code: "link.token_revoked", Detail: "this EasyIMS or EasyDNS is not linked to the core (unlinked)", LinkState: StateUnlinked}
	}
	// The pairing retry window ends at the token's first use.
	s.forgetSealed(ctx, l.ID)
	s.touch(ctx, l)
	return l, nil
}

// touchEvery bounds how often a peer's contact is written to the database.
const touchEvery = 30 * time.Second

// touch records that a peer (EasyIMS or EasyDNS) called a link endpoint
// just now, which core node answered (a pair; empty on a single node) and
// the address it called from. It writes at most every touchEvery per link,
// and at once when the answering node or the calling address changed. A
// failed write (a read-only database mid-switchover) is ignored: the contact is
// information, never a reason to refuse the call.
func (s *Service) touch(ctx context.Context, l *Link) {
	node := ""
	if s.d.Pair != nil {
		if pv := s.d.Pair(ctx); pv != nil {
			node = string(pv.Node.ID)
		}
	}
	from := ""
	if s.d.ClientIP != nil {
		from = s.d.ClientIP(ctx)
	}
	now := s.now()
	s.tmu.Lock()
	if m, ok := s.touched[l.ID]; ok && m.node == node && m.from == from && now.Sub(m.at) < touchEvery {
		s.tmu.Unlock()
		return
	}
	s.tmu.Unlock()
	s.mu.Lock()
	cur, err := s.d.Store.GetLink(ctx, l.ID)
	if err == nil {
		cur.LastContactAt, cur.LastContactNode = &now, node
		if from != "" {
			cur.LastContactFrom = from
		}
		err = s.d.Store.SaveLink(ctx, cur)
	}
	s.mu.Unlock()
	if err != nil {
		return
	}
	l.LastContactAt, l.LastContactNode = &now, node
	if from != "" {
		l.LastContactFrom = from
	}
	s.tmu.Lock()
	s.touched[l.ID] = touchMark{node: node, from: from, at: now}
	s.tmu.Unlock()
}

func (s *Service) forgetSealed(ctx context.Context, linkID string) {
	codes, err := s.d.Store.OpenCodes(ctx, s.now().Add(-24*time.Hour))
	if err != nil {
		return
	}
	for _, c := range codes {
		if c.LinkID == linkID && len(c.TokenSealed) > 0 {
			c.TokenSealed = nil
			_ = s.d.Store.PutCode(ctx, c)
		}
	}
}

// ---------------------------------------------------------------- intent

// IntentResult answers PUT /link/ims and POST /link/ims/preview.
type IntentResult struct {
	Intent IntentRef `json:"intent"`
	InSync bool      `json:"in_sync" doc:"The core already matches the manifest (plan is null)"`
	Plan   *Plan     `json:"plan" nullref:"true"`
}

func manifestETag(m IMSManifest) string {
	b, _ := json.Marshal(m)
	h := sha256.Sum256(b)
	return fmt.Sprintf("\"i%d-%s\"", m.Revision, hex.EncodeToString(h[:4]))
}

// PutIntent stores the IMS manifest as the link's intent and plans it
// (PUT /link/ims). ifMatch is the If-Match header ("" = none).
func (s *Service) PutIntent(ctx context.Context, l *Link, m IMSManifest, ifMatch string, diffs bool) (*IntentResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.d.Store.GetLink(ctx, l.ID)
	if err != nil {
		return nil, err
	}
	if ifMatch != "" && ifMatch != "*" && ifMatch != cur.IntentETag {
		return nil, errf(412, "precondition_failed", "the stored intent changed (If-Match %s, now %s): GET /link/ims and retry", ifMatch, cur.IntentETag)
	}
	return s.putIntentLocked(ctx, cur, m, ifMatch, diffs)
}

func (s *Service) putIntentLocked(ctx context.Context, l *Link, m IMSManifest, _ string, diffs bool) (*IntentResult, error) {
	if l.Overridden {
		return nil, s.overridden(l)
	}
	plans, err := s.d.Core.Plans(ctx)
	if err != nil {
		return nil, err
	}
	if e := s.checkManifest(m, plans); e != nil {
		return nil, e
	}
	etag := manifestETag(m)
	now := s.now()
	if l.IntentETag != etag {
		mm := m
		l.Intent, l.IntentETag, l.IntentStoredAt = &mm, etag, &now
		if err := s.d.Store.SaveLink(ctx, l); err != nil {
			return nil, err
		}
		s.audit(ctx, "link.intent", principalName(kindOf(l), l.Peer.Name), map[string]any{"link_id": l.ID, "revision": m.Revision}, nil)
	}
	out := &IntentResult{Intent: IntentRef{Revision: m.Revision, ETag: etag, StoredAt: *l.IntentStoredAt}}
	if !plans.Deployed || plans.Applied == nil {
		return out, &Error{Status: 409, Code: "link.core_not_deployed", Detail: "the core hasn't been deployed yet: the intent is stored and its plan comes after the first deployment"}
	}
	pl, _, err := s.plan(ctx, l, m, plans, network.Admin{}, diffs)
	if err != nil {
		return nil, err
	}
	if pl == nil {
		out.InSync = true
		return out, nil
	}
	out.Plan = pl
	return out, nil
}

// Preview plans a manifest without storing it (POST /link/ims/preview).
func (s *Service) Preview(ctx context.Context, l *Link, m IMSManifest, diffs bool) (*IntentResult, error) {
	plans, err := s.d.Core.Plans(ctx)
	if err != nil {
		return nil, err
	}
	if e := s.checkManifest(m, plans); e != nil {
		return nil, e
	}
	out := &IntentResult{Intent: IntentRef{Revision: m.Revision, ETag: manifestETag(m), StoredAt: s.now()}}
	if !plans.Deployed || plans.Applied == nil {
		return nil, &Error{Status: 409, Code: "link.core_not_deployed", Detail: "the core hasn't been deployed yet"}
	}
	pl, _, err := s.plan(ctx, l, m, plans, network.Admin{}, diffs)
	if err != nil {
		return nil, err
	}
	out.Plan, out.InSync = pl, pl == nil
	return out, nil
}

// plan computes the link plan of m (nil: the core already matches).
func (s *Service) plan(ctx context.Context, l *Link, m IMSManifest, plans *provision.Plans, admin network.Admin, diffs bool) (*Plan, *core.Site, error) {
	target := TargetSite(*plans.Applied, m, l.Policy)
	if sameSite(target, *plans.Applied) {
		return nil, &target, nil
	}
	return s.planTarget(ctx, l, target, plans, admin, diffs, &m)
}

func (s *Service) planTarget(ctx context.Context, l *Link, target core.Site, plans *provision.Plans, admin network.Admin, diffs bool, m *IMSManifest) (*Plan, *core.Site, error) {
	pv, err := s.d.Core.PlanSite(ctx, target, admin)
	if err != nil {
		return nil, nil, err
	}
	pl := planFromPreview(pv, pv.Expect, diffs)
	pl.Changes = siteChanges(plans.Applied, target)
	if m != nil {
		_, pl.Warnings = Validate(*m, *plans.Applied)
		if pl.Warnings == nil {
			pl.Warnings = []Warning{}
		}
	}
	pl.NeedsCoreApproval = len(pl.Network.Risks) > 0 || l.Policy.RequireCoreApproval
	mi, err := s.manifestInput(ctx, target, true)
	if err == nil {
		if m != nil {
			mi.MetricsWanted = m.Metrics.Wanted
		}
		after := BuildCoreManifest(mi)
		pl.ManifestAfter = &after
	}
	return pl, &target, nil
}

// sameSite compares two plans as deployed (ownership aside).
func sameSite(a, b core.Site) bool {
	x, y := a.Clone(), b.Clone()
	core.Normalize(&x)
	core.Normalize(&y)
	x.IMS.ManagedBy, y.IMS.ManagedBy = "", ""
	for _, n := range []*core.BGPNeighbor{x.IMS.BGP, y.IMS.BGP} {
		if n != nil {
			n.Password, n.ClearPassword = "", false
		}
	}
	ja, _ := json.Marshal(x)
	jb, _ := json.Marshal(y)
	return string(ja) == string(jb)
}

func (s *Service) overridden(l *Link) *Error {
	since := ""
	if l.OverriddenAt != nil {
		since = " since " + l.OverriddenAt.Format(time.RFC3339)
	}
	return &Error{Status: 409, Code: "link.overridden", Detail: "the core's administrator manages the IMS settings by hand" + since + " (link paused)"}
}

// busy reports a running deployment or a pending network confirmation.
func (s *Service) busy(ctx context.Context) *Error {
	if s.d.Core.Running() != 0 {
		return &Error{Status: 409, Code: "link.busy", Detail: "the core is busy: a deployment is running", RetryAfter: 30}
	}
	if p, err := s.d.Core.NetworkPending(ctx); err == nil && p {
		return &Error{Status: 409, Code: "link.busy", Detail: "the core is busy: a network change waits for confirmation", RetryAfter: 30}
	}
	return nil
}

// HTTPStatus is an error's HTTP status (500 for unknown errors).
func HTTPStatus(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.Status
	}
	return http.StatusInternalServerError
}
