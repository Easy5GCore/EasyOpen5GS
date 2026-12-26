// Package owner keeps the EasyManager that owns this EasyOpen5GS core
// (EasyManager architecture §8.1): the owner code the node shows, the claim
// that turns it into an owner record and an owner token (the protocol is
// EasyCore-HA's ownerclaim, Spec EasyOpen5GS), the owned areas EasyManager
// alone changes while it owns the node, the SSO tickets that open a web
// session as the owner, and the release that leaves the core standalone with
// its configuration intact.
//
// The owner record and the code live in the management database, so an HA
// pair (whose database is replicated) shares them.
package owner

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/Easy5GCore/EasyCore-HA/ownerclaim"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/secrets"
)

// AccountName names the owner's service account and its token.
const AccountName = "easymanager-owner"

// Area is a part of the configuration EasyManager alone changes.
type Area string

// The owned areas (docs/guides/easymanager-ownership.md lists what each covers).
const (
	AreaCore    Area = "core"    // the core plan and site, the deployment, SUCI keys
	AreaNetwork Area = "network" // host networking, routing
	AreaHA      Area = "ha"      // the HA pair
	AreaLinks   Area = "links"   // the EasyIMS link
	AreaDNS     Area = "dns"     // EasyDNS ownership, handover and the core's DNS
	AreaBackup  Area = "backup"  // backup settings, schedules, targets and restore
	AreaConfig  Area = "config"  // every product config page: components, chrony, secrets, history
	AreaSystem  Area = "system"  // host settings, time, TLS, log shipping
)

// Areas lists the owned areas.
var Areas = []Area{AreaCore, AreaNetwork, AreaHA, AreaLinks, AreaDNS, AreaBackup, AreaConfig, AreaSystem}

// Label words an area for messages.
func (a Area) Label() string {
	switch a {
	case AreaCore:
		return "the core plan and deployment"
	case AreaNetwork:
		return "the network settings"
	case AreaHA:
		return "high availability"
	case AreaLinks:
		return "the EasyIMS link"
	case AreaDNS:
		return "DNS and EasyDNS"
	case AreaBackup:
		return "backups"
	case AreaConfig:
		return "the product configuration"
	case AreaSystem:
		return "the host settings"
	}
	return string(a)
}

// Errors of the service (besides ownerclaim's protocol errors).
var (
	ErrOwned     = errors.New("this node already has an owner")
	ErrNotOwned  = errors.New("this node has no owner")
	ErrNoTLS     = errors.New("this node serves no HTTPS certificate: an owner code needs one (EasyManager pins it)")
	ErrAddress   = errors.New("the owner code needs the node's management address: give it (the address EasyManager reaches this node on)")
	ErrInvalid   = errors.New("invalid owner record")
	ErrRateLimit = errors.New("too many claim attempts from this address: wait and try again")
	ErrAccount   = errors.New("a service account named " + AccountName + " exists that no claim made: rename or delete it first")
)

// Record is the owner of this node. Nothing in it is secret.
type Record struct {
	InstanceID      string    `json:"instance_id" doc:"The owning EasyManager's instance ID"`
	Name            string    `json:"name" doc:"The owning EasyManager's display name"`
	Product         string    `json:"product" doc:"easymanager"`
	Version         string    `json:"version"`
	URL             string    `json:"url" doc:"EasyManager's web URL (set by PUT /owner): where Open EasyManager goes and what managed_by_easymanager answers carry as manager_url"`
	Management      string    `json:"management" doc:"EasyManager's management address (set by PUT /owner)"`
	Transit         string    `json:"transit" doc:"EasyManager's transit address (set by PUT /owner)"`
	Address         string    `json:"address" doc:"EasyManager's service /32 (set by PUT /owner)"`
	Nodes           []ManagerNode    `json:"nodes" doc:"EasyManager's nodes: API URL and certificate pin each, and for a pair each node's role, addresses and health as EasyManager last told"`
	CallerAddresses []string  `json:"caller_addresses" doc:"The addresses EasyManager calls from: the owner token works only from them (empty: from anywhere)"`
	ClaimedAt       time.Time `json:"claimed_at"`
	ClaimedFrom     string    `json:"claimed_from" doc:"The address the claim came from"`
	UpdatedAt       time.Time `json:"updated_at"`
	AccountID       uint64    `json:"account_id" doc:"The owner's service account (Administration → Service accounts)"`
	Account         string    `json:"account" example:"easymanager-owner"`
	TokenPrefix     string    `json:"token_prefix" doc:"The owner token's prefix (eo5g_<prefix>_...); never the token"`
}

// CodeInfo describes the node's owner code without its secret.
type CodeInfo struct {
	ID          string               `json:"id"`
	State       string               `json:"state" enum:"waiting,contacted,expired,burnt,used" doc:"waiting: not used yet; contacted: EasyManager proved it and may claim; expired; burnt (revoked, or too many wrong attempts); used (claimed)"`
	Address     string               `json:"address" doc:"The management address and port the code names" example:"192.0.2.10:443"`
	Fingerprint string               `json:"fingerprint" doc:"The HTTPS certificate fingerprint the code names"`
	CreatedAt   time.Time            `json:"created_at"`
	ExpiresAt   time.Time            `json:"expires_at"`
	CreatedBy   string               `json:"created_by"`
	Failures    int                  `json:"failures" doc:"Wrong proofs so far (the code is burnt at 5)"`
	ContactedBy *ownerclaim.CoreInfo `json:"contacted_by,omitempty" doc:"The last EasyManager that proved the code"`
	ContactedAt *time.Time           `json:"contacted_at,omitempty"`
}

// Status is who owns this node and its owner code.
type Status struct {
	Owned bool    `json:"owned"`
	Owner *Record `json:"owner,omitempty" doc:"The owning EasyManager (absent when standalone)"`
	// Areas are the owned areas (empty when standalone).
	Areas []Area    `json:"areas" doc:"The areas only the owner changes: core, network, ha, links, dns, backup, config, system"`
	Code  *CodeInfo `json:"code,omitempty" doc:"The node's owner code, without its secret (absent: none made)"`
	// InstanceID is this core's own instance ID.
	InstanceID string `json:"instance_id" doc:"This core's instance ID (both nodes of an HA pair report the same one)"`
}

// Accounts is what the service needs of auth.Service.
type Accounts interface {
	ServiceAccounts(ctx context.Context) ([]auth.ServiceAccount, error)
	CreateServiceAccount(ctx context.Context, name, description string, roles []string) (uint64, error)
	SetServiceAccountDescription(ctx context.Context, id uint64, description string) error
	DeleteServiceAccount(ctx context.Context, id uint64) error
	CreateToken(ctx context.Context, userID uint64, name string, o auth.TokenOptions) (*auth.CreatedToken, error)
	ListAPITokens(ctx context.Context, userID uint64) ([]auth.APIToken, error)
	RevokeAPIToken(ctx context.Context, id, userID uint64) error
	SetTokenSources(ctx context.Context, tokenID uint64, sources []string) error
	SetTokenExpiry(ctx context.Context, tokenID uint64, at time.Time) error
}

// Options configure the service.
type Options struct {
	DB       *sql.DB
	Box      *secrets.Box
	Accounts Accounts
	// Audit records codes, claims, updates, rotations and releases (nil:
	// not recorded).
	Audit *audit.Logger
	// Instance is this core's instance ID (nil: "").
	Instance func(ctx context.Context) (string, error)
	Version  string
	Log      *slog.Logger
	Now      func() time.Time
	// CodeTTL is how long a code is valid (0: ownerclaim.CodeTTL).
	CodeTTL time.Duration
	// ClaimRate and ClaimBurst limit the claim requests per address (0:
	// one every 10 seconds, a burst of 6).
	ClaimRate  rate.Limit
	ClaimBurst int
}

// Service keeps the owner.
type Service struct {
	o Options

	// mu serialises every change of the code and the owner record.
	mu sync.Mutex

	lmu      sync.Mutex
	limiters map[string]*limiter

	// tix are the open SSO tickets (in memory: they last 60 seconds).
	tix tickets
}

type limiter struct {
	l    *rate.Limiter
	seen time.Time
}

// New returns the service.
func New(o Options) *Service {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.ClaimRate == 0 {
		o.ClaimRate = rate.Every(10 * time.Second)
	}
	if o.ClaimBurst == 0 {
		o.ClaimBurst = 6
	}
	return &Service{o: o, limiters: map[string]*limiter{}}
}

func (s *Service) audit(ctx context.Context, e audit.Entry) {
	if s.o.Audit == nil {
		return
	}
	if err := s.o.Audit.Write(context.WithoutCancel(ctx), e); err != nil {
		s.o.Log.Error("audit write failed", "action", e.Action, "err", err)
	}
}

func (s *Service) instance(ctx context.Context) string {
	if s.o.Instance == nil {
		return ""
	}
	id, err := s.o.Instance(ctx)
	if err != nil {
		s.o.Log.Warn("owner: instance ID", "err", err)
	}
	return id
}

// Current is the owner (nil: standalone).
func (s *Service) Current(ctx context.Context) (*Record, error) {
	return s.loadRecord(ctx, s.o.DB)
}

// IsOwner reports whether the principal is the owner's service account
// using its token.
func IsOwner(r *Record, p *auth.Principal) bool {
	return r != nil && p != nil && p.Via == "token" && p.UserID == r.AccountID
}

// Passes reports whether the principal may change what only the owner
// changes: the owner's token, or an SSO session EasyManager opened.
func Passes(r *Record, p *auth.Principal) bool {
	return IsOwner(r, p) || (r != nil && p != nil && p.ViaOwner && p.UserID == r.AccountID)
}

// Status says who owns the node and describes its code.
func (s *Service) Status(ctx context.Context) (*Status, error) {
	rec, err := s.Current(ctx)
	if err != nil {
		return nil, err
	}
	st := &Status{Owned: rec != nil, Owner: rec, Areas: []Area{}, InstanceID: s.instance(ctx)}
	if rec != nil {
		st.Areas = slices.Clone(Areas)
	}
	o, by, err := s.loadOffer(ctx, s.o.DB)
	if err != nil {
		return nil, err
	}
	if o != nil {
		st.Code = s.codeInfo(o, by)
	}
	return st, nil
}

func (s *Service) codeInfo(o *ownerclaim.Offer, by string) *CodeInfo {
	ci := &CodeInfo{ID: o.ID, State: o.State(s.now()), Address: o.Address, Fingerprint: o.Fingerprint, CreatedAt: o.Created,
		ExpiresAt: o.Expires, CreatedBy: by, Failures: o.Failures, ContactedBy: o.HelloFrom}
	if !o.HelloAt.IsZero() {
		t := o.HelloAt
		ci.ContactedAt = &t
	}
	return ci
}

// NewCode is a fresh owner code: the pasteable string (shown once) and
// its description.
type NewCode struct {
	Code string   `json:"code" doc:"The owner code: paste it into EasyManager (shown once; one use, valid one hour)" example:"eo5gs-owner1:AQTAAAIK..."`
	Info CodeInfo `json:"info"`
}

// MakeCode makes a new owner code for the node at addr whose HTTPS
// certificate has fingerprint; it replaces the open one.
func (s *Service) MakeCode(ctx context.Context, addr netip.AddrPort, fingerprint string, actor audit.Actor) (*NewCode, error) {
	if fingerprint == "" {
		return nil, ErrNoTLS
	}
	if !addr.IsValid() || addr.Addr().IsUnspecified() || addr.Port() == 0 {
		return nil, ErrAddress
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, err := s.Current(ctx)
	if err != nil {
		return nil, err
	}
	if rec != nil {
		return nil, fmt.Errorf("%w: EasyManager %s; release it first", ErrOwned, rec.Name)
	}
	o, err := ownerclaim.EasyOpen5GS.NewOffer(netip.AddrPortFrom(addr.Addr().Unmap(), addr.Port()), fingerprint, s.now(), s.o.CodeTTL)
	if err != nil {
		return nil, err
	}
	if err := s.putOffer(ctx, o, actor.Name); err != nil {
		return nil, err
	}
	s.audit(ctx, audit.Entry{Actor: actor, Action: "owner.code_create", TargetType: "owner_code", TargetID: o.ID,
		Details: map[string]any{"address": o.Address, "fingerprint": o.Fingerprint, "expires_at": o.Expires}})
	return &NewCode{Code: o.Code(), Info: *s.codeInfo(o, actor.Name)}, nil
}

// RevokeCode deletes the owner code (ownerclaim.ErrNoCode: none).
func (s *Service) RevokeCode(ctx context.Context, actor audit.Actor) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, _, err := s.loadOffer(ctx, s.o.DB)
	if err != nil {
		return err
	}
	if o == nil {
		return ownerclaim.EasyOpen5GS.Err(ownerclaim.ErrNoCode)
	}
	if _, err := s.deleteOffer(ctx, s.o.DB); err != nil {
		return err
	}
	s.audit(ctx, audit.Entry{Actor: actor, Action: "owner.code_revoke", TargetType: "owner_code", TargetID: o.ID})
	return nil
}

// Allow reports whether a claim request from ip may go on, and if not how
// long to wait.
func (s *Service) Allow(ip string) (bool, time.Duration) {
	return s.allow("claim:"+ip, s.o.ClaimRate, s.o.ClaimBurst)
}

// AllowSSO is Allow for opening SSO links (a person opens several pages in
// a row: one a second, a burst of 30).
func (s *Service) AllowSSO(ip string) (bool, time.Duration) {
	return s.allow("sso:"+ip, rate.Every(time.Second), 30)
}

func (s *Service) allow(key string, r rate.Limit, burst int) (bool, time.Duration) {
	s.lmu.Lock()
	defer s.lmu.Unlock()
	now := time.Now()
	for k, l := range s.limiters {
		if now.Sub(l.seen) > 30*time.Minute {
			delete(s.limiters, k)
		}
	}
	l, ok := s.limiters[key]
	if !ok {
		l = &limiter{l: rate.NewLimiter(r, burst)}
		s.limiters[key] = l
	}
	l.seen = now
	res := l.l.ReserveN(now, 1)
	if d := res.DelayFrom(now); d > 0 {
		res.CancelAt(now)
		return false, d
	}
	return true, 0
}

// Seen is when EasyManager last called with its owner token (its claim,
// at least), and the health that says: ok within 2 minutes, unknown within
// 10, failing after.
func (s *Service) Seen(ctx context.Context, rec *Record) (time.Time, string) {
	seen := rec.ClaimedAt
	if toks, err := s.o.Accounts.ListAPITokens(ctx, rec.AccountID); err == nil {
		for _, t := range toks {
			if t.LastUsedAt != nil && t.LastUsedAt.After(seen) {
				seen = *t.LastUsedAt
			}
		}
	}
	return seen, HealthAt(seen, s.now())
}

// HealthAt is the manager's health from when it was last seen.
func HealthAt(seen, now time.Time) string {
	switch age := now.Sub(seen); {
	case age <= 2*time.Minute:
		return "ok"
	case age <= 10*time.Minute:
		return "unknown"
	}
	return "failing"
}

func (s *Service) self(ctx context.Context, o *ownerclaim.Offer) ownerclaim.NodeInfo {
	h, _ := os.Hostname()
	return ownerclaim.NodeInfo{InstanceID: s.instance(ctx), Hostname: h, Version: s.o.Version, Address: o.Address, Fingerprint: o.Fingerprint}
}

// Hello answers EasyManager's hello (the first step of a claim).
func (s *Service) Hello(ctx context.Context, ip string, h ownerclaim.Hello) (*ownerclaim.HelloReply, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, err := s.Current(ctx)
	if err != nil {
		return nil, err
	}
	if rec != nil {
		return nil, fmt.Errorf("%w: EasyManager %s", ErrOwned, rec.Name)
	}
	o, _, err := s.loadOffer(ctx, s.o.DB)
	if err != nil {
		return nil, err
	}
	if o == nil {
		return nil, ownerclaim.EasyOpen5GS.Err(ownerclaim.ErrNoCode)
	}
	if err := s.callerOK(ctx, ip, "hello", o); err != nil {
		return nil, err
	}
	r, perr := o.AcceptHello(h, s.self(ctx, o), s.now())
	if err := s.saveOfferState(ctx, s.o.DB, o); err != nil {
		return nil, err
	}
	if perr != nil {
		s.refused(ctx, ip, "hello", h.Core, o, perr)
		return nil, perr
	}
	return &r, nil
}

// refused audits a wrong proof (each counts toward burning the code).
func (s *Service) refused(ctx context.Context, ip, step string, core ownerclaim.CoreInfo, o *ownerclaim.Offer, err error) {
	var pe *ownerclaim.Error
	if !errors.As(err, &pe) || pe.Code != ownerclaim.ErrBadProof.Code {
		return
	}
	s.audit(ctx, audit.Entry{Actor: audit.Actor{Type: "anonymous", IP: ip}, Action: "owner.claim", TargetType: "owner_code", TargetID: o.ID,
		Result: audit.ResultDenied, Error: pe.Code, Details: map[string]any{"step": step, "core": core.Name, "core_instance_id": core.InstanceID,
			"failures": o.Failures, "burnt": o.Burnt}})
}

// Claim checks EasyManager's claim, makes the owner record, the owner's
// service account and its token, spends the code and answers with the
// token sealed.
func (s *Service) Claim(ctx context.Context, ip string, c ownerclaim.Claim) (*ownerclaim.ClaimReply, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, err := s.Current(ctx)
	if err != nil {
		return nil, err
	}
	if rec != nil {
		return nil, fmt.Errorf("%w: EasyManager %s", ErrOwned, rec.Name)
	}
	o, _, err := s.loadOffer(ctx, s.o.DB)
	if err != nil {
		return nil, err
	}
	if o == nil {
		return nil, ownerclaim.EasyOpen5GS.Err(ownerclaim.ErrNoCode)
	}
	if err := s.callerOK(ctx, ip, "claim", o); err != nil {
		return nil, err
	}
	now := s.now()
	acc, perr := o.AcceptClaim(c, now)
	if err := s.saveOfferState(ctx, s.o.DB, o); err != nil {
		return nil, err
	}
	if perr != nil {
		s.refused(ctx, ip, "claim", ownerclaim.CoreInfo{InstanceID: c.Owner.InstanceID, Name: c.Owner.Name}, o, perr)
		return nil, perr
	}
	r, err := checkOwner(c.Owner)
	if err != nil {
		return nil, err
	}
	if len(r.CallerAddresses) > 0 {
		if a, err := netip.ParseAddr(ip); err == nil && !covers(r.CallerAddresses, a) {
			return nil, fmt.Errorf("%w: the claim came from %s, which caller_addresses does not cover (the owner token would not work from there)", ErrInvalid, ip)
		}
	}
	r.ClaimedAt, r.UpdatedAt, r.ClaimedFrom = now, now, ip
	tok, err := s.makeOwner(ctx, r)
	if err != nil {
		return nil, err
	}
	o.MarkUsed(now)
	if err := s.saveOfferState(ctx, s.o.DB, o); err != nil {
		s.o.Log.Error("owner: spend the code", "err", err)
	}
	reply, err := acc.Reply(tok.Token, tok.Prefix, AccountName, s.self(ctx, o))
	if err != nil {
		return nil, err
	}
	s.audit(ctx, audit.Entry{Actor: audit.Actor{Type: "anonymous", IP: ip, Name: "EasyManager " + r.Name}, Action: "owner.claim",
		TargetType: "owner", TargetID: r.InstanceID, Details: map[string]any{"name": r.Name, "nodes": r.Nodes,
			"caller_addresses": r.CallerAddresses, "account": AccountName, "token_prefix": tok.Prefix, "code_id": o.ID}})
	s.o.Log.Info("owner: claimed", "core", r.Name, "instance_id", r.InstanceID, "from", ip, "token_prefix", tok.Prefix)
	return &reply, nil
}

// makeOwner creates the service account, its token and the owner record.
func (s *Service) makeOwner(ctx context.Context, r *Record) (*auth.CreatedToken, error) {
	accts, err := s.o.Accounts.ServiceAccounts(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range accts {
		if a.Name != AccountName {
			continue
		}
		// One left by an earlier claim (its record gone): replace it.
		if !slices.Contains(a.Roles, auth.RoleManager) {
			return nil, ErrAccount
		}
		if err := s.o.Accounts.DeleteServiceAccount(ctx, a.ID); err != nil {
			return nil, err
		}
	}
	id, err := s.o.Accounts.CreateServiceAccount(ctx, AccountName, describe(r), []string{auth.RoleManager})
	if err != nil {
		return nil, err
	}
	tok, err := s.o.Accounts.CreateToken(ctx, id, AccountName, auth.TokenOptions{AllowedSources: sourcesOf(r.CallerAddresses)})
	if err != nil {
		_ = s.o.Accounts.DeleteServiceAccount(ctx, id)
		return nil, err
	}
	r.AccountID, r.Account, r.TokenPrefix = id, AccountName, tok.Prefix
	if err := s.insertRecord(ctx, r); err != nil {
		_ = s.o.Accounts.DeleteServiceAccount(ctx, id)
		return nil, err
	}
	return tok, nil
}

func describe(r *Record) string {
	d := "EasyManager " + r.Name + " owns this core (instance " + r.InstanceID + "); made by its claim"
	if len(d) > 200 {
		d = d[:200]
	}
	return d
}

// sourcesOf is a token's allowed sources: nil (anywhere) for none.
func sourcesOf(cidrs []string) []string {
	if len(cidrs) == 0 {
		return nil
	}
	return cidrs
}

func covers(cidrs []string, a netip.Addr) bool {
	for _, c := range cidrs {
		if p, err := netip.ParsePrefix(c); err == nil && p.Contains(a.Unmap()) {
			return true
		}
	}
	return false
}

// checkURL validates EasyManager's web URL ("": none): https (http only to
// a loopback or private lab address is not special-cased), a host, no
// credentials, query or fragment.
func checkURL(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%w: url is an http(s) URL without credentials, query or fragment", ErrInvalid)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// ManagerURL is where EasyManager's web UI is: the record's url, else its
// first node's URL.
func (r *Record) ManagerURL() string {
	if r.URL != "" {
		return r.URL
	}
	if len(r.Nodes) > 0 {
		return r.Nodes[0].URL
	}
	return ""
}

// checkOwner validates and normalises what EasyManager registers.
func checkOwner(o ownerclaim.Owner) (*Record, error) {
	bad := func(f string, a ...any) error { return fmt.Errorf("%w: "+f, append([]any{ErrInvalid}, a...)...) }
	r := &Record{InstanceID: strings.TrimSpace(o.InstanceID), Name: strings.TrimSpace(o.Name), Product: strings.TrimSpace(o.Product),
		Version: strings.TrimSpace(o.Version)}
	if r.Product == "" {
		r.Product = "easymanager"
	}
	switch {
	case r.InstanceID == "" || len(r.InstanceID) > 64:
		return nil, bad("instance_id is 1-64 characters")
	case r.Name == "" || len(r.Name) > 128:
		return nil, bad("name is 1-128 characters")
	case len(r.Product) > 64 || len(r.Version) > 64:
		return nil, bad("product and version are at most 64 characters")
	case len(o.Nodes) == 0 || len(o.Nodes) > 4:
		return nil, bad("nodes lists EasyManager's 1-4 nodes")
	case len(o.CallerAddresses) > 16:
		return nil, bad("caller_addresses has at most 16 entries")
	}
	var nodes []ownerclaim.OwnerNode
	for i, n := range o.Nodes {
		u, err := url.Parse(strings.TrimSpace(n.URL))
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return nil, bad("nodes[%d].url is an https URL", i)
		}
		fp, err := ownerclaim.NormFingerprint(n.Fingerprint)
		if err != nil {
			return nil, bad("nodes[%d].fingerprint: %v", i, err)
		}
		nodes = append(nodes, ownerclaim.OwnerNode{Name: strings.TrimSpace(n.Name), URL: strings.TrimRight(u.String(), "/"), Fingerprint: fp})
	}
	calls, err := auth.NormalizeSources(o.CallerAddresses)
	if err != nil {
		return nil, bad("caller_addresses: %v", err)
	}
	r.CallerAddresses = calls
	r.Nodes = []ManagerNode{}
	for _, n := range nodes {
		r.Nodes = append(r.Nodes, ManagerNode{Name: n.Name, URL: n.URL, Fingerprint: n.Fingerprint})
	}
	return r, nil
}

// Update is what the owner changes in its record later (its name, its
// addresses and web URL, new certificates, other caller addresses).
type Update struct {
	Name            string   `json:"name" minLength:"1" maxLength:"128"`
	Product         string   `json:"product,omitempty" required:"false" maxLength:"64"`
	Version         string   `json:"version,omitempty" required:"false" maxLength:"64"`
	URL             string   `json:"url,omitempty" required:"false" maxLength:"256" doc:"EasyManager's web URL (https, no path needed): Open EasyManager and manager_url use it"`
	Management      string   `json:"management,omitempty" required:"false" maxLength:"64" doc:"EasyManager's management address"`
	Transit         string   `json:"transit,omitempty" required:"false" maxLength:"64" doc:"EasyManager's transit address"`
	Address         string   `json:"address,omitempty" required:"false" maxLength:"64" doc:"EasyManager's service /32"`
	Nodes           []ManagerNode   `json:"nodes" minItems:"1" maxItems:"4"`
	CallerAddresses []string `json:"caller_addresses" maxItems:"16" doc:"The owner token's allowed sources are replaced with these (empty: from anywhere)"`
}

// UpdateRecord replaces the owner's name, nodes and caller addresses; the
// owner token's allowed sources follow the caller addresses.
func (s *Service) UpdateRecord(ctx context.Context, u Update, actor audit.Actor) (*Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, err := s.Current(ctx)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, ErrNotOwned
	}
	n, err := checkUpdate(rec.InstanceID, u)
	if err != nil {
		return nil, err
	}
	web, err := checkURL(u.URL)
	if err != nil {
		return nil, err
	}
	for f, v := range map[string]string{"management": u.Management, "transit": u.Transit, "address": u.Address} {
		if v != "" {
			if _, err := netip.ParseAddr(strings.TrimSpace(v)); err != nil {
				return nil, fmt.Errorf("%w: %s is an IP address", ErrInvalid, f)
			}
		}
	}
	rec.URL, rec.Management, rec.Transit, rec.Address = web, strings.TrimSpace(u.Management), strings.TrimSpace(u.Transit), strings.TrimSpace(u.Address)
	toks, err := s.activeTokens(ctx, rec)
	if err != nil {
		return nil, err
	}
	for _, t := range toks {
		if err := s.o.Accounts.SetTokenSources(ctx, t.ID, sourcesOf(n.CallerAddresses)); err != nil {
			return nil, err
		}
	}
	rec.Name, rec.Product, rec.Version, rec.Nodes, rec.CallerAddresses, rec.UpdatedAt = n.Name, n.Product, n.Version, n.Nodes, n.CallerAddresses, s.now()
	if err := s.updateRecord(ctx, rec); err != nil {
		return nil, err
	}
	_ = s.o.Accounts.SetServiceAccountDescription(ctx, rec.AccountID, describe(rec))
	s.audit(ctx, audit.Entry{Actor: actor, Action: "owner.update", TargetType: "owner", TargetID: rec.InstanceID,
		Details: map[string]any{"name": rec.Name, "nodes": rec.Nodes, "caller_addresses": rec.CallerAddresses}})
	return rec, nil
}

func (s *Service) activeTokens(ctx context.Context, rec *Record) ([]auth.APIToken, error) {
	all, err := s.o.Accounts.ListAPITokens(ctx, rec.AccountID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	var out []auth.APIToken
	for _, t := range all {
		if !t.Revoked && (t.ExpiresAt == nil || t.ExpiresAt.After(now)) {
			out = append(out, t)
		}
	}
	return out, nil
}

// Rotated is a rotated owner token (shown once).
type Rotated struct {
	Token         string     `json:"token" doc:"The new owner token (shown once): send it as Authorization: Bearer"`
	TokenPrefix   string     `json:"token_prefix"`
	OldPrefix     string     `json:"old_prefix"`
	OldValidUntil *time.Time `json:"old_valid_until" nullable:"true" doc:"When the old token stops working (null: it was revoked at once)"`
}

// RotateToken issues a new owner token; the old one stops at once or
// after graceMinutes (0-60).
func (s *Service) RotateToken(ctx context.Context, graceMinutes int, actor audit.Actor) (*Rotated, error) {
	if graceMinutes < 0 || graceMinutes > 60 {
		return nil, fmt.Errorf("%w: grace_minutes is 0-60", ErrInvalid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, err := s.Current(ctx)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, ErrNotOwned
	}
	old, err := s.activeTokens(ctx, rec)
	if err != nil {
		return nil, err
	}
	tok, err := s.o.Accounts.CreateToken(ctx, rec.AccountID, AccountName, auth.TokenOptions{AllowedSources: sourcesOf(rec.CallerAddresses)})
	if err != nil {
		return nil, err
	}
	out := &Rotated{Token: tok.Token, TokenPrefix: tok.Prefix, OldPrefix: rec.TokenPrefix}
	until := s.now().Add(time.Duration(graceMinutes) * time.Minute)
	for _, t := range old {
		if graceMinutes == 0 {
			err = s.o.Accounts.RevokeAPIToken(ctx, t.ID, rec.AccountID)
		} else {
			err = s.o.Accounts.SetTokenExpiry(ctx, t.ID, until)
			out.OldValidUntil = &until
		}
		if err != nil {
			return nil, err
		}
	}
	rec.TokenPrefix, rec.UpdatedAt = tok.Prefix, s.now()
	if err := s.updateRecord(ctx, rec); err != nil {
		return nil, err
	}
	s.audit(ctx, audit.Entry{Actor: actor, Action: "owner.token_rotate", TargetType: "token", TargetID: tok.Prefix,
		Details: map[string]any{"account": AccountName, "old_prefix": out.OldPrefix, "grace_minutes": graceMinutes}})
	return out, nil
}

// Release ends the ownership: the owner record, the owner's service
// account (with its tokens) and the code go; every setting stays, and
// the core runs standalone. how is "local" (a local administrator, audited;
// EasyManager's own release goes through the same call with "owner").
func (s *Service) Release(ctx context.Context, how string, actor audit.Actor) (*Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, err := s.Current(ctx)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, ErrNotOwned
	}
	if err := s.deleteRecord(ctx); err != nil {
		return nil, err
	}
	if err := s.o.Accounts.DeleteServiceAccount(ctx, rec.AccountID); err != nil && !errors.Is(err, auth.ErrNotFound) {
		return nil, err
	}
	if _, err := s.deleteOffer(ctx, s.o.DB); err != nil {
		return nil, err
	}
	s.audit(ctx, audit.Entry{Actor: actor, Action: "owner.release", TargetType: "owner", TargetID: rec.InstanceID,
		Details: map[string]any{"name": rec.Name, "by": how, "account": rec.Account, "token_prefix": rec.TokenPrefix}})
	s.o.Log.Info("owner: released", "core", rec.Name, "instance_id", rec.InstanceID, "by", how)
	return rec, nil
}

// checkUpdate validates and normalises a PUT /owner body: the plain record
// (checkOwner), then each node's role, addresses and health.
func checkUpdate(instanceID string, u Update) (*Record, error) {
	plain := make([]ownerclaim.OwnerNode, 0, len(u.Nodes))
	for _, x := range u.Nodes {
		plain = append(plain, ownerclaim.OwnerNode{Name: x.Name, URL: x.URL, Fingerprint: x.Fingerprint})
	}
	n, err := checkOwner(ownerclaim.Owner{InstanceID: instanceID, Name: u.Name, Product: u.Product, Version: u.Version, Nodes: plain,
		CallerAddresses: u.CallerAddresses})
	if err != nil {
		return nil, err
	}
	for i := range n.Nodes {
		x, err := checkNodeExtras(u.Nodes[i], i)
		if err != nil {
			return nil, err
		}
		n.Nodes[i].Role, n.Nodes[i].Management, n.Nodes[i].Transit, n.Nodes[i].Loopback, n.Nodes[i].Health = x.Role, x.Management, x.Transit, x.Loopback, x.Health
	}
	return n, nil
}

// CheckUpdate is checkUpdate for tests in other packages (the round trip from
// EasyManager's record to the cluster model).
func CheckUpdate(u Update) (*Record, error) { return checkUpdate("test", u) }
