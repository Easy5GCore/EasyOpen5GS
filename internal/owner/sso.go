package owner

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

// SSO: EasyManager's "Open" buttons. The owner token asks for a one-time
// ticket (POST /owner/sso); opening /sso?ticket= in the person's browser
// spends it and signs them in to a normal web session marked via-owner.

// SSOTTL is how long a ticket works.
const SSOTTL = 60 * time.Second

// Errors of the SSO tickets.
var (
	ErrSSOInvalid = errors.New("the SSO ticket is invalid, used or expired: open the link from EasyManager again")
	ErrSSOInput   = errors.New("invalid SSO request")
)

var ssoUserRe = regexp.MustCompile(`^[A-Za-z0-9._@+-]{1,64}$`)

// SSORequest is POST /owner/sso.
type SSORequest struct {
	User        string `json:"user" minLength:"1" maxLength:"64" pattern:"^[A-Za-z0-9._@+-]+$" doc:"The EasyManager user who opens the page (audited as \"<user> via EasyManager\")"`
	DisplayName string `json:"display_name,omitempty" required:"false" maxLength:"128" doc:"Their display name"`
	Role        string `json:"role" minLength:"1" maxLength:"64" example:"admin" doc:"The role the session takes: any role of this core but easymanager-owner, ims-link and dns-link (the permissions never exceed admin's)"`
	ReturnTo    string `json:"return_to,omitempty" required:"false" maxLength:"512" example:"/network" doc:"A path on this core to land on (same origin: it starts with a single /; absent: /)"`
}

// SSOTicket is a minted ticket.
type SSOTicket struct {
	URL       string    `json:"url" doc:"Open this path on the core (it is relative to the core's origin): /sso?ticket=... works once, for 60 seconds"`
	ExpiresAt time.Time `json:"expires_at"`
}

// SSOIdentity is who a spent ticket signs in.
type SSOIdentity struct {
	User, DisplayName, Role, ReturnTo string
}

type ticket struct {
	id  SSOIdentity
	exp time.Time
}

type tickets struct {
	mu sync.Mutex
	m  map[[32]byte]ticket
}

// checkReturnTo accepts a same-origin path only: one leading slash, no
// scheme, host, backslash or control character.
func checkReturnTo(v string) (string, error) {
	if v == "" {
		return "/", nil
	}
	bad := !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") || strings.ContainsAny(v, "\\\r\n\t") || len(v) > 512
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			bad = true
		}
	}
	if bad || strings.HasPrefix(v, "/sso") {
		return "", fmt.Errorf("%w: return_to is a path on this core (it starts with a single /)", ErrSSOInput)
	}
	return v, nil
}

// MintSSO makes a ticket for the request (the caller has checked that the
// role exists and may be taken).
func (s *Service) MintSSO(in SSORequest) (*SSOTicket, error) {
	user := strings.TrimSpace(in.User)
	if !ssoUserRe.MatchString(user) {
		return nil, fmt.Errorf("%w: user is 1-64 letters, digits or . _ @ + -", ErrSSOInput)
	}
	rt, err := checkReturnTo(in.ReturnTo)
	if err != nil {
		return nil, err
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	raw := base64.RawURLEncoding.EncodeToString(b)
	exp := s.now().Add(SSOTTL)
	t := &s.tix
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = map[[32]byte]ticket{}
	}
	for k, v := range t.m {
		if !v.exp.After(s.now()) {
			delete(t.m, k)
		}
	}
	if len(t.m) >= 256 {
		return nil, fmt.Errorf("%w: too many open tickets", ErrSSOInput)
	}
	t.m[sha256.Sum256([]byte(raw))] = ticket{id: SSOIdentity{User: user, DisplayName: strings.TrimSpace(in.DisplayName), Role: strings.TrimSpace(in.Role), ReturnTo: rt}, exp: exp}
	return &SSOTicket{URL: "/sso?ticket=" + raw, ExpiresAt: exp}, nil
}

// RedeemSSO spends a ticket (it works once).
func (s *Service) RedeemSSO(raw string) (*SSOIdentity, error) {
	t := &s.tix
	t.mu.Lock()
	defer t.mu.Unlock()
	k := sha256.Sum256([]byte(raw))
	v, ok := t.m[k]
	if !ok {
		return nil, ErrSSOInvalid
	}
	delete(t.m, k)
	if !v.exp.After(s.now()) {
		return nil, ErrSSOInvalid
	}
	return &v.id, nil
}
