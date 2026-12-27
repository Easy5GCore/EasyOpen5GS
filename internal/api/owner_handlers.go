package api

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyCore-HA/ownerclaim"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/owner"
)

// Ownership by EasyManager (/owner): the node's owner code, the claim that
// makes an EasyManager its owner (public: the proof is the authentication),
// the owner's own operations (owner token only), the SSO tickets, and the
// release. The areas only the owner changes are enforced centrally
// (owned.go). The contract for EasyManager is
// docs/guides/easymanager-ownership.md.

// managedProblem is the 409 an owned write answers.
func managedProblem(rec *owner.Record, what string) *ProblemDetails {
	p := problem(http.StatusConflict, "managed_by_easymanager",
		fmt.Sprintf("This core is managed by EasyManager %s: %s", rec.Name, what))
	p.ManagerURL = rec.ManagerURL()
	return p
}

// ownerAccountGuard refuses changing the owner's service account (or its
// tokens) while the node is owned.
func (s *Server) ownerAccountGuard(ctx context.Context, userID uint64) error {
	if s.d.Owner == nil {
		return nil
	}
	rec, err := s.d.Owner.Current(ctx)
	if err != nil {
		return s.internal(err)
	}
	if rec == nil || rec.AccountID != userID {
		return nil
	}
	if p := principalFrom(ctx); p != nil && p.ViaOwner {
		return problem(http.StatusForbidden, "owner.sso_session", "a sign-in EasyManager opened cannot act on the easymanager-owner account (its tokens, role or existence); only a local administrator can, by releasing the ownership")
	}
	return managedProblem(rec, "its service account belongs to the ownership (release the ownership under Administration → Owner first)")
}

func (s *Server) ownerReady() error {
	if _, ok := s.d.StandbyAuth.(StandbyOwner); ok && s.standby {
		return nil // a standby reads the owner record from the replica
	}
	if s.d.Owner == nil {
		return problem(http.StatusServiceUnavailable, "owner.unavailable", "ownership is not available on this node")
	}
	return nil
}

func (s *Server) ownerErr(err error) error {
	var pe *ownerclaim.Error
	var se huma.StatusError
	switch {
	case errors.As(err, &se):
		return err
	case errors.As(err, &pe):
		return problem(pe.Status, pe.Code, err.Error())
	case errors.Is(err, owner.ErrOwned):
		return problem(http.StatusConflict, "owner.already_owned", err.Error())
	case errors.Is(err, owner.ErrNotOwned):
		return problem(http.StatusNotFound, "owner.not_owned", err.Error())
	case errors.Is(err, owner.ErrNoTLS):
		return problem(http.StatusConflict, "owner.no_tls", err.Error())
	case errors.Is(err, owner.ErrAddress):
		return problem(http.StatusUnprocessableEntity, "owner.address_needed", err.Error(), &huma.ErrorDetail{Location: "body.address", Message: err.Error()})
	case errors.Is(err, owner.ErrInvalid), errors.Is(err, owner.ErrSSOInput):
		return problem(http.StatusUnprocessableEntity, "owner.invalid", err.Error())
	case errors.Is(err, owner.ErrAccount):
		return problem(http.StatusConflict, "owner.account_exists", err.Error())
	}
	return s.internal(err)
}

// ownerOnly returns the owner record when the caller is the owner's token;
// 404 owner.not_owned or 409 managed_by_easymanager otherwise.
func (s *Server) ownerOnly(ctx context.Context, what string) (*owner.Record, error) {
	var rec *owner.Record
	var err error
	if so, ok := s.d.StandbyAuth.(StandbyOwner); ok && s.standby {
		rec, err = so.OwnerRecord(ctx)
	} else {
		rec, err = s.d.Owner.Current(ctx)
	}
	if err != nil {
		return nil, s.internal(err)
	}
	if rec == nil {
		return nil, problem(http.StatusNotFound, "owner.not_owned", owner.ErrNotOwned.Error())
	}
	if !owner.IsOwner(rec, principalFrom(ctx)) {
		return nil, managedProblem(rec, "only its owner token can "+what)
	}
	return rec, nil
}

// claimLimit applies the per-address limit of the claim endpoints.
func (s *Server) claimLimit(ctx context.Context) error {
	if ok, wait := s.d.Owner.Allow(clientIP(ctx)); !ok {
		return withRetryAfter(problem(http.StatusTooManyRequests, "owner.rate_limited", owner.ErrRateLimit.Error()), int(math.Ceil(wait.Seconds())))
	}
	return nil
}

// codeAddress is the management address and port a new code names: the
// one given, or the address and port this request reached the node on.
func (s *Server) codeAddress(ctx context.Context, given string) (netip.AddrPort, error) {
	var local netip.AddrPort
	if la, ok := ctx.Value(http.LocalAddrContextKey).(net.Addr); ok {
		local, _ = netip.ParseAddrPort(la.String())
	}
	port := local.Port()
	if port == 0 {
		if _, p, err := net.SplitHostPort(s.d.Config.HTTP.Listen); err == nil {
			n, _ := strconv.ParseUint(p, 10, 16)
			port = uint16(n)
		}
	}
	if given != "" {
		if ap, err := netip.ParseAddrPort(given); err == nil {
			return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port()), nil
		}
		a, err := netip.ParseAddr(given)
		if err != nil {
			return netip.AddrPort{}, fmt.Errorf("%w (%q is no IP address)", owner.ErrAddress, given)
		}
		return netip.AddrPortFrom(a.Unmap(), port), nil
	}
	a := local.Addr().Unmap()
	if !a.IsValid() || a.IsLoopback() || a.IsUnspecified() {
		return netip.AddrPort{}, owner.ErrAddress
	}
	return netip.AddrPortFrom(a, port), nil
}

// ownerTokenOnly marks the owner's own operations in the spec: only the
// owner token may call them.
var ownerTokenOnly = map[string]any{"x-owner-token": true}

func (s *Server) registerOwner() {
	tags := []string{"owner"}

	huma.Register(s.api, huma.Operation{OperationID: "getOwner", Method: http.MethodGet, Path: "/owner", Tags: tags,
		Summary: "Who owns this core (EasyManager) and its owner code",
		Description: "owned and owner: the EasyManager that owns this core (its name, URL, addresses, nodes, caller addresses, service account and token " +
			"prefix); areas: what only the owner changes; code: the owner code's state, without its secret (only for users who manage users). " +
			"Any signed-in user or token."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body *owner.Status }, error) {
			p, err := require(ctx, "")
			if err != nil {
				return nil, err
			}
			if err := s.ownerReady(); err != nil {
				return nil, err
			}
			st, err := s.d.Owner.Status(ctx)
			if err != nil {
				return nil, s.internal(err)
			}
			if !p.Can(auth.PermUsersManage) {
				st.Code = nil
			}
			return &struct{ Body *owner.Status }{Body: st}, nil
		})

	type ownerCodeIn struct {
		Body *struct {
			Address string `json:"address,omitempty" required:"false" maxLength:"64" example:"192.0.2.10" doc:"The management address EasyManager reaches this node on (IP, or IP:port); absent: the address and port this request came in on"`
		}
	}
	huma.Register(s.api, huma.Operation{OperationID: "createOwnerCode", Method: http.MethodPost, Path: "/owner/code", Tags: tags,
		Summary: "Make an owner code for EasyManager (shown once)",
		Description: "201 with the code (paste it into EasyManager) and its description. It names this node's management address and " +
			"port and its HTTPS certificate fingerprint, and holds a one-time secret: one use, valid one hour, burnt after 5 wrong " +
			"attempts; a new code replaces the open one. 409 owner.already_owned when an EasyManager owns the node, owner.no_tls without an HTTPS " +
			"certificate; 422 owner.address_needed when the request came in on a loopback address (give address).",
		DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *ownerCodeIn) (*struct{ Body *owner.NewCode }, error) {
			if _, err := require(ctx, auth.PermUsersManage); err != nil {
				return nil, err
			}
			if err := s.ownerReady(); err != nil {
				return nil, err
			}
			given := ""
			if in.Body != nil {
				given = in.Body.Address
			}
			ap, err := s.codeAddress(ctx, given)
			if err != nil {
				return nil, s.ownerErr(err)
			}
			fp := ""
			if s.d.TLS != nil {
				if ci, err := s.d.TLS.Info(); err == nil {
					fp = ci.Fingerprint
				}
			}
			nc, err := s.d.Owner.MakeCode(ctx, ap, fp, actorOf(ctx))
			if err != nil {
				return nil, s.ownerErr(err)
			}
			return &struct{ Body *owner.NewCode }{Body: nc}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "revokeOwnerCode", Method: http.MethodDelete, Path: "/owner/code", Tags: tags,
		Summary: "Revoke the owner code", Description: "204: the code stops working at once. 404 owner.no_code when there is none.",
		DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, _ *struct{}) (*struct{}, error) {
			if _, err := require(ctx, auth.PermUsersManage); err != nil {
				return nil, err
			}
			if err := s.ownerReady(); err != nil {
				return nil, err
			}
			if err := s.d.Owner.RevokeCode(ctx, actorOf(ctx)); err != nil {
				return nil, s.ownerErr(err)
			}
			return nil, nil
		})

	public := []map[string][]string{}
	huma.Register(s.api, huma.Operation{OperationID: "ownerClaimHello", Method: http.MethodPost, Path: "/owner/claim/hello", Tags: tags,
		Security: public,
		Summary:  "Claim step 1: EasyManager proves the owner code (public; the proof is the authentication)",
		Description: "EasyManager's hello, MACed with a key derived from the code; the answer proves the code back and carries a one-time " +
			"server nonce for the claim. 404 owner.no_code, 410 owner.code_expired or owner.code_burnt, 409 owner.code_used, " +
			"owner.already_owned or owner.replay, 403 owner.bad_proof (counts toward the 5 that burn the code), 422 owner.stale, " +
			"owner.version or owner.malformed, 429 owner.rate_limited (Retry-After). See docs/guides/easymanager-ownership.md."},
		func(ctx context.Context, in *struct{ Body ownerclaim.Hello }) (*struct{ Body *ownerclaim.HelloReply }, error) {
			if err := s.ownerReady(); err != nil {
				return nil, err
			}
			if err := s.claimLimit(ctx); err != nil {
				return nil, err
			}
			r, err := s.d.Owner.Hello(ctx, clientIP(ctx), in.Body)
			if err != nil {
				return nil, s.ownerErr(err)
			}
			return &struct{ Body *ownerclaim.HelloReply }{Body: r}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "ownerClaim", Method: http.MethodPost, Path: "/owner/claim", Tags: tags,
		Security: public,
		Summary:  "Claim step 2: EasyManager becomes the owner and receives the owner token, sealed (public; the proof is the authentication)",
		Description: "The claim names EasyManager (instance ID, name, nodes with their certificate pins, the addresses it calls from), bound to " +
			"the hello's nonces and MACed with a key derived from the code and both nonces. The answer carries the owner token sealed " +
			"(AES-256-GCM) under a key derived the same way. Errors as for the hello, plus 422 owner.invalid (a bad owner record, or " +
			"caller_addresses that don't cover the claim's own address) and 409 owner.account_exists."},
		func(ctx context.Context, in *struct{ Body ownerclaim.Claim }) (*struct{ Body *ownerclaim.ClaimReply }, error) {
			if err := s.ownerReady(); err != nil {
				return nil, err
			}
			if err := s.claimLimit(ctx); err != nil {
				return nil, err
			}
			r, err := s.d.Owner.Claim(ctx, clientIP(ctx), in.Body)
			if err != nil {
				return nil, s.ownerErr(err)
			}
			return &struct{ Body *ownerclaim.ClaimReply }{Body: r}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "updateOwner", Extensions: ownerTokenOnly, Method: http.MethodPut, Path: "/owner", Tags: tags,
		Summary: "The owner updates its record (owner token only)",
		Description: "Replaces EasyManager's name, version, web URL, addresses, nodes and caller addresses; the owner token's allowed sources " +
			"follow caller_addresses. The core shows the URL as Open EasyManager and draws EasyManager in GET /ha/cluster from these fields. " +
			"409 managed_by_easymanager for any other caller, 404 owner.not_owned, 422 owner.invalid."},
		func(ctx context.Context, in *struct{ Body owner.Update }) (*struct{ Body *owner.Record }, error) {
			if _, err := require(ctx, auth.PermSystemRead); err != nil {
				return nil, err
			}
			if err := s.ownerReady(); err != nil {
				return nil, err
			}
			if _, err := s.ownerOnly(ctx, "change the owner record"); err != nil {
				return nil, err
			}
			rec, err := s.d.Owner.UpdateRecord(ctx, in.Body, actorOf(ctx))
			if err != nil {
				return nil, s.ownerErr(err)
			}
			return &struct{ Body *owner.Record }{Body: rec}, nil
		})

	type ownerRotateIn struct {
		Body *struct {
			GraceMinutes int `json:"grace_minutes,omitempty" required:"false" minimum:"0" maximum:"60" doc:"How long the old token keeps working (0-60 minutes; 0 or absent: it stops at once)"`
		}
	}
	huma.Register(s.api, huma.Operation{OperationID: "rotateOwnerToken", Extensions: ownerTokenOnly, Method: http.MethodPost, Path: "/owner/rotate", Tags: tags,
		Summary: "The owner rotates its token (owner token only; the new one is shown once)",
		Description: "201 with the new token (same account, same allowed sources). The old token stops at once, or after grace_minutes. " +
			"409 managed_by_easymanager for any other caller.",
		DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *ownerRotateIn) (*struct{ Body *owner.Rotated }, error) {
			if _, err := require(ctx, auth.PermSystemRead); err != nil {
				return nil, err
			}
			if err := s.ownerReady(); err != nil {
				return nil, err
			}
			if _, err := s.ownerOnly(ctx, "rotate the owner token"); err != nil {
				return nil, err
			}
			grace := 0
			if in.Body != nil {
				grace = in.Body.GraceMinutes
			}
			r, err := s.d.Owner.RotateToken(ctx, grace, actorOf(ctx))
			if err != nil {
				return nil, s.ownerErr(err)
			}
			return &struct{ Body *owner.Rotated }{Body: r}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "createOwnerSSO", Extensions: ownerTokenOnly, Method: http.MethodPost, Path: "/owner/sso", Tags: tags,
		Summary: "The owner asks for a one-time sign-in link for one of its users (owner token only)",
		Description: "201 with url (/sso?ticket=..., relative to this core's origin) and expires_at. Opening the url within 60 seconds, once, creates a " +
			"normal web session marked via-owner with the given role (never more than admin) and redirects to return_to. The session passes the owned-write " +
			"check and is audited as \"<user> via EasyManager\". 409 managed_by_easymanager for any other caller, 422 owner.invalid (unknown or reserved role, " +
			"a return_to that is not a path on this core).",
		DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *struct{ Body owner.SSORequest }) (*struct{ Body *owner.SSOTicket }, error) {
			if _, err := require(ctx, auth.PermSystemRead); err != nil {
				return nil, err
			}
			if err := s.ownerReady(); err != nil {
				return nil, err
			}
			rec, err := s.ownerOnly(ctx, "ask for sign-in links")
			if err != nil {
				return nil, err
			}
			ok, err := s.d.Auth.RoleExists(ctx, in.Body.Role)
			if err != nil {
				return nil, s.internal(err)
			}
			if !ok || !auth.SSORoleOK(in.Body.Role) {
				return nil, problem(http.StatusUnprocessableEntity, "owner.invalid", "role is a role of this core other than easymanager-owner, ims-link and dns-link",
					&huma.ErrorDetail{Location: "body.role", Message: "unknown or reserved role", Value: in.Body.Role})
			}
			t, err := s.d.Owner.MintSSO(in.Body)
			if err != nil {
				return nil, s.ownerErr(err)
			}
			s.auditWrite(ctx, audit.Entry{Action: "owner.sso_ticket", TargetType: "owner", TargetID: rec.InstanceID,
				Details: map[string]any{"user": in.Body.User, "role": in.Body.Role, "return_to": in.Body.ReturnTo}})
			return &struct{ Body *owner.SSOTicket }{Body: t}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "releaseOwner", Method: http.MethodPost, Path: "/owner/release", Tags: tags,
		Summary: "Release this core from EasyManager (a local administrator; audited)",
		Description: "200 with the released owner record. The owner record, the owner's service account (with its tokens and SSO sessions) and the code go; " +
			"every setting stays and the core runs standalone. Needs users.manage; EasyManager's own owner token may release too."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body *owner.Record }, error) {
			if _, err := require(ctx, auth.PermUsersManage); err != nil {
				return nil, err
			}
			if err := s.ownerReady(); err != nil {
				return nil, err
			}
			how := "local"
			if rec, _ := s.d.Owner.Current(ctx); owner.IsOwner(rec, principalFrom(ctx)) {
				how = "owner"
			}
			rec, err := s.d.Owner.Release(ctx, how, actorOf(ctx))
			if err != nil {
				return nil, s.ownerErr(err)
			}
			return &struct{ Body *owner.Record }{Body: rec}, nil
		})
}

// ssoRedeem is GET /sso?ticket=: it spends the ticket, opens the web
// session and sends the browser on to return_to.
func (s *Server) ssoRedeem(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, msg string) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(msg + "\n"))
	}
	if s.d.Owner == nil || s.d.Auth == nil {
		fail(http.StatusServiceUnavailable, "ownership is not available on this node")
		return
	}
	ctx := r.Context()
	ip := clientIP(ctx)
	if ok, wait := s.d.Owner.AllowSSO(ip); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
		fail(http.StatusTooManyRequests, owner.ErrRateLimit.Error())
		return
	}
	id, err := s.d.Owner.RedeemSSO(r.URL.Query().Get("ticket"))
	if err != nil {
		fail(http.StatusUnauthorized, err.Error())
		return
	}
	rec, err := s.d.Owner.Current(ctx)
	if err != nil {
		s.d.Log.Error("sso: owner record", "err", err)
		fail(http.StatusInternalServerError, "reading the owner record failed")
		return
	}
	if rec == nil {
		fail(http.StatusUnauthorized, "this core has no owner any more")
		return
	}
	res, err := s.d.Auth.CreateOwnerSession(ctx, rec.AccountID, id.User, id.DisplayName, id.Role, ip, r.UserAgent())
	if err != nil {
		s.d.Log.Error("sso: session", "err", err)
		fail(http.StatusUnprocessableEntity, "the session could not be opened: "+err.Error())
		return
	}
	s.auditWrite(ctx, audit.Entry{Actor: audit.Actor{Type: "user", ID: rec.AccountID, Name: id.User + auth.SSOSuffix, IP: ip},
		Action: "owner.sso_login", TargetType: "owner", TargetID: rec.InstanceID, Result: audit.ResultSuccess,
		Details: map[string]any{"user": id.User, "role": id.Role, "return_to": id.ReturnTo, "manager": rec.Name}})
	c := s.sessionCookie(res.SessionToken, res.ExpiresAt)
	http.SetCookie(w, &c)
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, id.ReturnTo, http.StatusSeeOther)
}
