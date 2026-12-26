package auth

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
)

// RoleManager is the built-in role of the service account an EasyManager
// claim creates (internal/owner, EasyManager architecture 8.1): every
// permission, like admin. Holding the role does not make an account the
// owner: only the claim's account is (the owner record names it), and its
// token works only from the record's caller addresses.
const RoleManager = "easymanager-owner"

// ReservedRoles are the roles only a link (ims-link, dns-link) or the
// ownership claim (easymanager-owner) grants.
func ReservedRoles() []string { return append(slices.Clone(LinkRoles), RoleManager) }

func init() {
	BuiltinRoles = append(BuiltinRoles, BuiltinRole{
		Name:        RoleManager,
		Description: "EasyManager ownership (given by an owner claim): admin-equivalent, usable only from the owner's caller addresses",
		Permissions: allPerms(),
	})
}

// SSORoleOK reports whether an SSO session may take the role: any role but
// the reserved ones (the permissions of an SSO session never exceed
// admin's, which holds every permission).
func SSORoleOK(role string) bool {
	return role != "" && !slices.Contains(ReservedRoles(), role)
}

// ErrSSORole is returned for a role an SSO session can't take.
var ErrSSORole = errors.New("unknown or reserved role")

// SSOSuffix is appended to the EasyManager user's name in the audit log
// and the signed-in user's label.
const SSOSuffix = " via EasyManager"

// CreateOwnerSession opens a web session for someone EasyManager signed in:
// it belongs to the owner's service account (accountID, so releasing the
// ownership ends it), carries the user and the role, and counts as two-
// factor signed in (EasyManager authenticated the person).
func (s *Service) CreateOwnerSession(ctx context.Context, accountID uint64, user, display, role, ip, ua string) (*LoginResult, error) {
	user, display, role = strings.TrimSpace(user), strings.TrimSpace(display), strings.TrimSpace(role)
	if !SSORoleOK(role) {
		return nil, ErrSSORole
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM roles WHERE name = ?`, role).Scan(&n); err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, ErrSSORole
	}
	res, err := s.createSession(ctx, accountID, true, ip, ua)
	if err != nil {
		return nil, err
	}
	if cap := time.Now().UTC().Add(ownerSessionTTL); res.ExpiresAt.After(cap) {
		res.ExpiresAt = cap
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE sessions SET owner_user = ?, owner_display = ?, owner_role = ?, expires_at = ? WHERE id_hash = ?`,
		user, display, role, res.ExpiresAt, res.Principal.SessionHash); err != nil {
		return nil, err
	}
	res.Principal = s.asOwnerPrincipal(ctx, res.Principal, user, display, role)
	return res, nil
}

// asOwnerPrincipal turns the owner account's principal into the SSO
// user's: their name, the role's permissions, ViaOwner.
func (s *Service) asOwnerPrincipal(ctx context.Context, p *Principal, user, display, role string) *Principal {
	p.Username = user + SSOSuffix
	p.DisplayName = display
	if p.DisplayName == "" {
		p.DisplayName = user
	}
	p.Roles = []string{role}
	p.Permissions = map[Permission]bool{}
	p.ViaOwner = true
	p.MFASetupRequired = false
	rows, err := s.db.QueryContext(ctx, `SELECT rp.permission FROM roles r JOIN role_permissions rp ON rp.role_id = r.id WHERE r.name = ?`, role)
	if err != nil {
		return p
	}
	defer rows.Close()
	for rows.Next() {
		var perm sql.NullString
		if rows.Scan(&perm) == nil && perm.Valid {
			p.Permissions[Permission(perm.String)] = true
		}
	}
	return p
}

// ownerSessionTTL is how long an SSO session lasts at most: the web
// session's, capped (EasyManager signs the person in again with one click).
const ownerSessionTTL = 8 * time.Hour

// RoleExists reports whether a role of that name exists.
func (s *Service) RoleExists(ctx context.Context, role string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM roles WHERE name = ?`, role).Scan(&n)
	return n > 0, err
}
