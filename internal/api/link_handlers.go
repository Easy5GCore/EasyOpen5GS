package api

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/link"
	"github.com/Easy5GCore/EasyOpen5GS/internal/nfstatus"
)

// The link API (/link/*): EasyIMS pairs with the core, sends its IMS
// manifest (the intent), reads the core manifest and applies the plan
// through the core's normal preview → job → history pipeline. EasyDNS
// pairs the same way, beside it (one link per peer kind), and only reads:
// the core and DNS manifests. The core's administrator mints the pairing
// links and may approve, override or unlink. Every response is
// Cache-Control: no-store.

var linkTags = []string{"link"}

// linkErr maps link errors to problems.
func (s *Server) linkErr(err error) error {
	var le *link.Error
	if errors.As(err, &le) {
		p := problem(le.Status, le.Code, le.Detail)
		for _, e := range le.Errors {
			p.Errors = append(p.Errors, &huma.ErrorDetail{Location: e.Location, Message: e.Message, Value: e.Value})
		}
		p.LinkState = le.LinkState
		if le.RetryAfter > 0 {
			withRetryAfter(p, le.RetryAfter)
		}
		return p
	}
	return s.internal(err)
}

func (s *Server) linkSvc() (*link.Service, error) {
	if s.d.Link == nil {
		return nil, problem(http.StatusServiceUnavailable, "link.unavailable", "the EasyIMS link isn't available on this core")
	}
	return s.d.Link, nil
}

// linkPeer requires a link's token (EasyIMS or EasyDNS) and returns the
// link it belongs to.
func (s *Server) linkPeer(ctx context.Context) (*link.Link, error) {
	p, err := require(ctx, auth.PermLinkPeer)
	if err != nil {
		return nil, err
	}
	svc, err := s.linkSvc()
	if err != nil {
		return nil, err
	}
	l, err := svc.LinkFor(ctx, p.UserID)
	if err != nil {
		return nil, s.linkErr(err)
	}
	return l, nil
}

// imsPeer requires the EasyIMS link's token: an EasyDNS link's gets 403
// link.scope_missing (it may call hello, heartbeat, status, token rotate,
// unpair, manifest, dns and cluster-switchover only).
func (s *Server) imsPeer(ctx context.Context) (*link.Link, error) {
	l, err := s.linkPeer(ctx)
	if err != nil {
		return nil, err
	}
	if l.Peer.Kind == link.PeerEasyDNS {
		return nil, errNotForDNS
	}
	return l, nil
}

var errNotForDNS = problem(http.StatusForbidden, "link.scope_missing",
	"an EasyIMS operation: the EasyDNS link's token may call hello, heartbeat, status, token rotate, unpair, manifest, dns and cluster-switchover only")

// scopeMissing is the 403 for a link token without a scope.
func scopeMissing(err error, scope auth.Permission) error {
	var pd *ProblemDetails
	if errors.As(err, &pd) && pd.Status == http.StatusForbidden {
		return problem(http.StatusForbidden, "link.scope_missing", "the link token lacks the scope "+string(scope)+" (grant it with a new pairing link)")
	}
	return err
}

// linkOrRead: the link's token, or a session with config.read. l is nil
// for a session.
func (s *Server) linkOrRead(ctx context.Context) (*link.Link, error) {
	if _, err := s.linkSvc(); err != nil {
		return nil, err
	}
	if p := principalFrom(ctx); p != nil && isLinkPrincipal(p) {
		return s.linkPeer(ctx)
	} else if _, err := require(ctx, auth.PermConfigRead); err != nil {
		return nil, err
	}
	return nil, nil
}

// imsOrRead: the EasyIMS link's token, or a session with config.read.
func (s *Server) imsOrRead(ctx context.Context) (*link.Link, error) {
	l, err := s.linkOrRead(ctx)
	if err == nil && l != nil && l.Peer.Kind == link.PeerEasyDNS {
		return nil, errNotForDNS
	}
	return l, err
}

// activeLink is a peer kind's active link for a core-side caller ("":
// EasyIMS; 404 link.not_linked when none).
func (s *Server) activeLink(ctx context.Context, svc *link.Service, kind string) (*link.Link, error) {
	l, err := svc.ActiveLink(ctx, kind)
	if err != nil {
		return nil, s.linkErr(err)
	}
	return l, nil
}

// KindQuery picks the peer kind a core-side call is about (exported: huma
// reads the query parameters of embedded structs only when exported).
type KindQuery struct {
	Kind string `query:"kind" enum:"easyims,easydns" default:"easyims" doc:"The link's peer kind: easyims (the default) or easydns"`
}

// requestHost is the host[:port] the request came to.
func requestHost(ctx context.Context) string {
	ri, _ := ctx.Value(requestInfoKey).(requestInfo)
	return ri.host
}

type noStore struct {
	CacheControl string `header:"Cache-Control" doc:"Always no-store"`
}

var linkNoStore = noStore{CacheControl: "no-store"}

var checksRun = struct {
	sync.Mutex
	last time.Time
}{}

func (s *Server) registerLink() {
	// ---------------------------------------------------------------- public
	type helloOut struct {
		noStore
		Body *link.Hello
	}
	huma.Register(s.api, huma.Operation{OperationID: "linkHello", Method: http.MethodGet, Path: "/link/hello", Tags: linkTags,
		Summary: "Greet EasyIMS or EasyDNS before pairing (public)",
		Description: "Public. Product, instance ID, supported link API versions, the peer kinds linked, and the appliance CA (PEM) with its " +
			"pin, so the peer can verify the pairing link's pin before it sends the code. No version string (no unauthenticated fingerprinting).",
		Security: []map[string][]string{}},
		func(ctx context.Context, _ *struct{}) (*helloOut, error) {
			svc, err := s.linkSvc()
			if err != nil {
				return nil, err
			}
			h, err := svc.Hello(ctx)
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &helloOut{noStore: linkNoStore, Body: h}, nil
		})

	type pairIn struct {
		Body link.PairRequest
	}
	type pairOut struct {
		noStore
		Location string `header:"Location" doc:"/api/v1/link"`
		Status   int
		Body     *link.PairResult
	}
	huma.Register(s.api, huma.Operation{OperationID: "linkPair", Method: http.MethodPost, Path: "/link/pair", Tags: linkTags,
		Summary: "Exchange a pairing code for the link token (public)",
		Description: "Public; the one-time code is the credential. Answers 201 with the link token (bound to the request's source " +
			"address, scoped to /link/*), the core manifest, and, when ims_manifest is sent, the stored intent and its plan. A retry " +
			"by the same EasyIMS instance within 10 minutes returns the same answer. Errors: 401 link.code_invalid (wrong, expired, " +
			"used, burnt or minted for another peer kind: one uniform answer), 404 link.pairing_closed, 409 link.already_linked (one link " +
			"per peer kind: an EasyIMS and an EasyDNS link coexist), 422 link.invalid or link.schema_unsupported, 429 link.rate_limited " +
			"(10 per minute per address; Retry-After). Five wrong codes burn every open code. peer.kind must equal the code's peer_kind.",
		DefaultStatus: http.StatusCreated, Security: []map[string][]string{}},
		func(ctx context.Context, in *pairIn) (*pairOut, error) {
			svc, err := s.linkSvc()
			if err != nil {
				return nil, err
			}
			res, err := svc.Pair(ctx, in.Body, clientIP(ctx))
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &pairOut{noStore: linkNoStore, Location: "/api/v1/link", Status: http.StatusCreated, Body: res}, nil
		})

	// ---------------------------------------------------------------- core admin
	type mintIn struct {
		Body link.MintRequest
	}
	type mintOut struct {
		noStore
		Body *link.Minted
	}
	huma.Register(s.api, huma.Operation{OperationID: "linkMintPairingCode", Method: http.MethodPost, Path: "/link/pairing-codes", Tags: linkTags,
		Summary: "Make a pairing link for EasyIMS or EasyDNS",
		Description: "The core's administrator mints a one-time pairing link (eo5glink://host?v=1&code=…&pin=sha256:…&exp=…, EasyDNS: " +
			"…&kind=easydns) to paste on the peer. peer_kind (easyims, the default, or easydns) is the only kind it pairs. It carries " +
			"the scopes the link token gets (link.peer plus the ones listed; EasyDNS: dns.read, always) and, for EasyIMS, the policy " +
			"(what it may apply without a person). The code is shown once and stored as a hash; it expires after ttl_minutes (default " +
			"15). Errors: 409 link.no_appliance_ca, 422 link.invalid.",
		DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *mintIn) (*mintOut, error) {
			if _, err := require(ctx, auth.PermLinkManage); err != nil {
				return nil, err
			}
			svc, err := s.linkSvc()
			if err != nil {
				return nil, err
			}
			m, err := svc.Mint(ctx, in.Body, requestHost(ctx), actorOf(ctx).Name)
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &mintOut{noStore: linkNoStore, Body: m}, nil
		})

	type revokeOut struct {
		noStore
		Body *link.RevokeResult
	}
	huma.Register(s.api, huma.Operation{OperationID: "linkRevokePairingCodes", Method: http.MethodDelete, Path: "/link/pairing-codes", Tags: linkTags,
		Summary: "Revoke the open pairing links",
		Description: "Every unused, unexpired pairing code of the kind given (without kind: of every peer kind) stops working at " +
			"once (the peer then gets 401 link.code_invalid). A link already made with a code is not affected: unlink it with " +
			"DELETE /link. 200 with the number revoked (0 when none was open)."},
		func(ctx context.Context, in *struct {
			Kind string `query:"kind" enum:"easyims,easydns" doc:"Revoke only this peer kind's pairing links; absent: every kind's"`
		}) (*revokeOut, error) {
			if _, err := require(ctx, auth.PermLinkManage); err != nil {
				return nil, err
			}
			svc, err := s.linkSvc()
			if err != nil {
				return nil, err
			}
			r, err := svc.RevokeCodes(ctx, in.Kind, actorOf(ctx).Name)
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &revokeOut{noStore: linkNoStore, Body: r}, nil
		})

	type viewOut struct {
		noStore
		Body *link.LinkView
	}
	huma.Register(s.api, huma.Operation{OperationID: "getLink", Method: http.MethodGet, Path: "/link", Tags: linkTags,
		Summary: "A link as the core's IMS & voice page shows it",
		Description: "The link of a peer kind (kind=easyims, the default, or easydns): state (pairing, linked, subscribers_only, " +
			"out_of_step, unreachable, overridden, unlinked), the peer, scopes, policy, allowed sources, the stored intent, the core's " +
			"status and checks, the peer's last heartbeat and the newest changes. pairing: a code of that kind is open."},
		func(ctx context.Context, in *KindQuery) (*viewOut, error) {
			if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			svc, err := s.linkSvc()
			if err != nil {
				return nil, err
			}
			v, err := svc.View(ctx, in.Kind)
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &viewOut{noStore: linkNoStore, Body: v}, nil
		})

	type settingsIn struct {
		KindQuery
		Body link.Settings
	}
	huma.Register(s.api, huma.Operation{OperationID: "putLinkSettings", Method: http.MethodPut, Path: "/link/settings", Tags: linkTags,
		Summary: "Change the link's policy, allowed sources or ownership",
		Description: "policy: what EasyIMS may apply on its own. allowed_sources: where the link token works from. override=true: the " +
			"core's administrator takes the IMS settings over (the IMS form unlocks; link writes get 409 link.overridden); " +
			"override=false gives them back (EasyIMS's next sync plans its intent again). kind=easydns: allowed_sources only (422 " +
			"link.invalid for policy or override). 404 link.not_linked without a link of that kind."},
		func(ctx context.Context, in *settingsIn) (*viewOut, error) {
			if _, err := require(ctx, auth.PermLinkManage); err != nil {
				return nil, err
			}
			svc, err := s.linkSvc()
			if err != nil {
				return nil, err
			}
			if _, err := svc.UpdateSettings(ctx, in.Kind, in.Body, actorOf(ctx)); err != nil {
				if le := (*link.Error)(nil); errors.As(err, &le) && le.Code == "not_found" {
					return nil, problem(http.StatusNotFound, "link.not_linked", "this core isn't linked to that peer")
				}
				return nil, s.linkErr(err)
			}
			v, err := svc.View(ctx, in.Kind)
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &viewOut{noStore: linkNoStore, Body: v}, nil
		})

	type deleteIn struct {
		KindQuery
		Mode              string `query:"mode" enum:"detach,remove" default:"detach" doc:"detach: keep the IMS settings (now managed by hand); remove: turn them off (a disruptive plan; review it first without acknowledge_impact). EasyDNS: both just unlink"`
		AcknowledgeImpact string `query:"acknowledge_impact" enum:",disruptive" doc:"remove: accept the removal's impact"`
		Expect            string `query:"expect" doc:"remove: the reviewed plan's expect"`
	}
	type unpairOut struct {
		noStore
		Status int
		Body   *link.UnpairResult
	}
	unpairStatus := func(r *link.UnpairResult) int {
		if r.ChangeID != "" {
			return http.StatusAccepted
		}
		return http.StatusOK
	}
	huma.Register(s.api, huma.Operation{OperationID: "deleteLink", Method: http.MethodDelete, Path: "/link", Tags: linkTags,
		Summary: "Unlink EasyIMS or EasyDNS from the core side",
		Description: "kind=easyims (the default): detach (default): 200 {state:unlinked}; the link token is revoked at once and the IMS " +
			"settings stay as ordinary settings. remove without acknowledge_impact: 200 with the removal plan; with " +
			"acknowledge_impact=disruptive and the plan's expect: 202 with the change (the token is revoked when it finishes). " +
			"kind=easydns: 200 {state:unlinked}, the token is revoked at once. 404 link.not_linked when not linked."},
		func(ctx context.Context, in *deleteIn) (*unpairOut, error) {
			if _, err := require(ctx, auth.PermLinkManage); err != nil {
				return nil, err
			}
			svc, err := s.linkSvc()
			if err != nil {
				return nil, err
			}
			l, err := s.activeLink(ctx, svc, in.Kind)
			if err != nil {
				return nil, err
			}
			r, err := svc.Unpair(ctx, l, link.UnpairRequest{Mode: in.Mode, AcknowledgeImpact: in.AcknowledgeImpact, Expect: in.Expect}, actorOf(ctx), true)
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &unpairOut{noStore: linkNoStore, Status: unpairStatus(r), Body: r}, nil
		})

	type changeIDPath struct {
		ID string `path:"id" example:"lc_01JFX3Q7KM" doc:"The change's ID"`
	}
	type approveIn struct {
		ID   string `path:"id" example:"lc_01JFX3Q7KM"`
		Body struct {
			AcknowledgeRisks []string `json:"acknowledge_risks" required:"false" doc:"The IDs of the plan's network risks the core's administrator accepts (every one is required)"`
		}
	}
	type applyOut struct {
		noStore
		Location string `header:"Location" doc:"The change: /api/v1/link/changes/{id}"`
		Status   int
		Body     *link.ApplyResult
	}
	huma.Register(s.api, huma.Operation{OperationID: "approveLinkChange", Method: http.MethodPost, Path: "/link/changes/{id}/approve", Tags: linkTags,
		Summary: "Approve a link change that waits for the core's administrator",
		Description: "Runs a pending_approval change (network risks, or require_core_approval). 202 with the job. Errors: 409 " +
			"link.not_pending, link.stale_plan (the core changed; the change expires and EasyIMS plans again), core.risks_unacknowledged.",
		DefaultStatus: http.StatusAccepted},
		func(ctx context.Context, in *approveIn) (*applyOut, error) {
			if _, err := require(ctx, auth.PermLinkManage); err != nil {
				return nil, err
			}
			svc, err := s.linkSvc()
			if err != nil {
				return nil, err
			}
			r, err := svc.Approve(ctx, in.ID, in.Body.AcknowledgeRisks, actorOf(ctx))
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &applyOut{noStore: linkNoStore, Location: "/api/v1/link/changes/" + r.ChangeID, Status: http.StatusAccepted, Body: r}, nil
		})

	type changeOut struct {
		noStore
		Body *link.ChangeView
	}
	huma.Register(s.api, huma.Operation{OperationID: "rejectLinkChange", Method: http.MethodPost, Path: "/link/changes/{id}/reject", Tags: linkTags,
		Summary:     "Reject a link change that waits for the core's administrator",
		Description: "The change becomes rejected; EasyIMS sees it on its next status read. 409 link.not_pending otherwise."},
		func(ctx context.Context, in *changeIDPath) (*changeOut, error) {
			if _, err := require(ctx, auth.PermLinkManage); err != nil {
				return nil, err
			}
			svc, err := s.linkSvc()
			if err != nil {
				return nil, err
			}
			v, err := svc.Reject(ctx, in.ID, actorOf(ctx))
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &changeOut{noStore: linkNoStore, Body: v}, nil
		})

	// ---------------------------------------------------------------- link token or session
	type changesIn struct {
		IntentRevision int64 `query:"intent_revision" doc:"Only the changes of this intent revision (after a lost reply)"`
		Limit          int   `query:"limit" default:"50" minimum:"1" maximum:"200"`
	}
	type changesOut struct {
		noStore
		Body []link.ChangeSummary
	}
	huma.Register(s.api, huma.Operation{OperationID: "listLinkChanges", Method: http.MethodGet, Path: "/link/changes", Tags: linkTags,
		Summary:     "Link changes, newest first",
		Description: "The EasyIMS link token or a session with config.read (the EasyIMS link's changes). Filter by intent_revision to find the change a lost apply reply started."},
		func(ctx context.Context, in *changesIn) (*changesOut, error) {
			l, err := s.imsOrRead(ctx)
			if err != nil {
				return nil, err
			}
			list, err := s.d.Link.Changes(ctx, l, in.IntentRevision, in.Limit)
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &changesOut{noStore: linkNoStore, Body: list}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getLinkChange", Method: http.MethodGet, Path: "/link/changes/{id}", Tags: linkTags,
		Summary: "One link change with its job",
		Description: "status: pending_approval, running, succeeded, failed, rolled_back, partial, rejected or expired (a pending approval " +
			"expires after 24 h). core_version_id is the core version the deployment recorded (History). draft_rebase says how the " +
			"administrator's draft was brought in line (ok, not_needed, conflict). The EasyIMS link token or a session with config.read."},
		func(ctx context.Context, in *changeIDPath) (*changeOut, error) {
			l, err := s.imsOrRead(ctx)
			if err != nil {
				return nil, err
			}
			v, err := s.d.Link.Change(ctx, l, in.ID)
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &changeOut{noStore: linkNoStore, Body: v}, nil
		})

	type manifestIn struct {
		IfNoneMatch string `header:"If-None-Match" doc:"The ETag of the manifest held: 304 when unchanged"`
	}
	type manifestOut struct {
		noStore
		ETag   string `header:"ETag" doc:"\"m<revision>-<hash>\""`
		Status int
		Body   *link.CoreManifest
	}
	huma.Register(s.api, huma.Operation{OperationID: "getLinkManifest", Method: http.MethodGet, Path: "/link/manifest", Tags: linkTags,
		Summary: "The core manifest (what EasyIMS derives its half from)",
		Description: "A link token (EasyIMS or EasyDNS) or a session with config.read. Domains, DNS zones and delegations, Rx (PCRF), N5 (SCP/PCF), HSS, " +
			"DNNs with pools and NAT exemption, BGP, egress sources, capabilities, metrics URLs, core_build and pending restarts. " +
			"revision increases whenever the content changes. If-None-Match with the ETag answers 304."},
		func(ctx context.Context, in *manifestIn) (*manifestOut, error) {
			if _, err := s.linkOrRead(ctx); err != nil {
				return nil, err
			}
			m, etag, err := s.d.Link.Manifest(ctx)
			if err != nil {
				return nil, s.linkErr(err)
			}
			if in.IfNoneMatch != "" && in.IfNoneMatch == etag {
				return &manifestOut{noStore: linkNoStore, ETag: etag, Status: http.StatusNotModified}, nil
			}
			return &manifestOut{noStore: linkNoStore, ETag: etag, Status: http.StatusOK, Body: m}, nil
		})

	type intentGetIn struct {
		Include string `query:"include" enum:",diffs" doc:"diffs: add each file's original and modified text (secrets masked)"`
	}
	type intentOut struct {
		noStore
		ETag string `header:"ETag" doc:"The stored intent's ETag (send as If-Match on PUT)"`
		Body *link.IntentView
	}
	huma.Register(s.api, huma.Operation{OperationID: "getLinkIMS", Method: http.MethodGet, Path: "/link/ims", Tags: linkTags,
		Summary:     "The stored IMS manifest (intent) with its current plan",
		Description: "The EasyIMS link token or a session with config.read. plan is null when the core already matches (in_sync) or no intent is stored."},
		func(ctx context.Context, in *intentGetIn) (*intentOut, error) {
			l, err := s.imsOrRead(ctx)
			if err != nil {
				return nil, err
			}
			if l == nil {
				if l, err = s.activeLink(ctx, s.d.Link, link.PeerEasyIMS); err != nil {
					return nil, err
				}
			}
			v, err := s.d.Link.Intent(ctx, l, in.Include == "diffs")
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &intentOut{noStore: linkNoStore, ETag: v.ETag, Body: v}, nil
		})

	type statusOut struct {
		noStore
		Body *link.StatusResult
	}
	huma.Register(s.api, huma.Operation{OperationID: "getLinkStatus", Method: http.MethodGet, Path: "/link/status", Tags: linkTags,
		Summary: "The core's link status and checks",
		Description: "The heartbeat's answer without sending one: link_state, core revision and ETag, applied intent revision, pending " +
			"changes, core status, the core-side checks (§7.2), drift, pending restart and core_build. A link token gets its own " +
			"link's (EasyDNS: with dns_revision and dns_etag); a session with config.read the link of kind (easyims by default)."},
		func(ctx context.Context, in *KindQuery) (*statusOut, error) {
			l, err := s.linkOrRead(ctx)
			if err != nil {
				return nil, err
			}
			if l == nil {
				if l, err = s.activeLink(ctx, s.d.Link, in.Kind); err != nil {
					return nil, err
				}
			}
			st, err := s.d.Link.Status(ctx, l)
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &statusOut{noStore: linkNoStore, Body: st}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "runLinkChecks", Method: http.MethodPost, Path: "/link/checks/run", Tags: linkTags,
		Summary:     "Run the core-side link checks now",
		Description: "Same answer as GET /link/status, computed now. The EasyIMS link token, or a session with config.read for the link of kind (easyims by default). At most one run per 10 s (429 link.rate_limited with Retry-After)."},
		func(ctx context.Context, in *KindQuery) (*statusOut, error) {
			l, err := s.imsOrRead(ctx)
			if err != nil {
				return nil, err
			}
			checksRun.Lock()
			if wait := 10*time.Second - time.Since(checksRun.last); wait > 0 {
				checksRun.Unlock()
				return nil, withRetryAfter(problem(http.StatusTooManyRequests, "link.rate_limited", "the checks ran less than 10 s ago"), int(wait.Seconds())+1)
			}
			checksRun.last = time.Now()
			checksRun.Unlock()
			if l == nil {
				if l, err = s.activeLink(ctx, s.d.Link, in.Kind); err != nil {
					return nil, err
				}
			}
			st, err := s.d.Link.Status(ctx, l)
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &statusOut{noStore: linkNoStore, Body: st}, nil
		})

	// ---------------------------------------------------------------- link token
	type putIntentIn struct {
		IfMatch string `header:"If-Match" doc:"The stored intent's ETag: 412 when it changed"`
		Actor   string `header:"X-Link-Actor" doc:"The EasyIMS user behind the call (recorded with the change)"`
		Include string `query:"include" enum:",diffs" doc:"diffs: add each file's original and modified text (secrets masked)"`
		Body    link.IMSManifest
	}
	type putIntentOut struct {
		noStore
		ETag string `header:"ETag" doc:"The new intent ETag"`
		Body *link.IntentResult
	}
	huma.Register(s.api, huma.Operation{OperationID: "putLinkIMS", Method: http.MethodPut, Path: "/link/ims", Tags: linkTags,
		Summary: "Store EasyIMS's IMS manifest (the intent) and get its plan",
		Description: "Link token. Validates the manifest (422 link.invalid with errors[] pointing into it; 422 link.schema_unsupported; " +
			"409 link.plmn_mismatch), stores it and answers with the plan against the plan in force: impact (none, hitless, brief, " +
			"disruptive) with every unit's impact and reason, the changes in words, files, network risks, problems, warnings and " +
			"the core manifest as it will be. in_sync=true with plan=null when nothing changes. Content-idempotent. 409 " +
			"link.core_not_deployed stores the intent but plans nothing yet; 409 link.overridden while the core's administrator " +
			"manages the IMS settings."},
		func(ctx context.Context, in *putIntentIn) (*putIntentOut, error) {
			l, err := s.imsPeer(ctx)
			if err != nil {
				return nil, err
			}
			r, err := s.d.Link.PutIntent(ctx, l, in.Body, in.IfMatch, in.Include == "diffs")
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &putIntentOut{noStore: linkNoStore, ETag: r.Intent.ETag, Body: r}, nil
		})

	type previewIn struct {
		Include string `query:"include" enum:",diffs" doc:"diffs: add each file's original and modified text (secrets masked)"`
		Body    link.IMSManifest
	}
	type previewOut struct {
		noStore
		Body *link.IntentResult
	}
	huma.Register(s.api, huma.Operation{OperationID: "previewLinkIMS", Method: http.MethodPost, Path: "/link/ims/preview", Tags: linkTags,
		Summary: "Plan an IMS manifest without storing it (dry run)",
		Description: "Link token. The same plan PUT /link/ims would return, nothing stored: EasyIMS shows the core-side impact in its own " +
			"IMS setup review before deploying."},
		func(ctx context.Context, in *previewIn) (*previewOut, error) {
			l, err := s.imsPeer(ctx)
			if err != nil {
				return nil, err
			}
			r, err := s.d.Link.Preview(ctx, l, in.Body, in.Include == "diffs")
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &previewOut{noStore: linkNoStore, Body: r}, nil
		})

	type applyIn struct {
		IdempotencyKey string `header:"Idempotency-Key" doc:"Repeating a key within 24 h returns the first change"`
		Body           link.ApplyRequest
	}
	huma.Register(s.api, huma.Operation{OperationID: "applyLinkIMS", Method: http.MethodPost, Path: "/link/ims/apply", Tags: linkTags,
		Summary: "Apply the stored intent's plan",
		Description: "Link token. expect must equal the plan's expect (409 link.stale_plan otherwise). The plan's impact must be within " +
			"the policy's auto_apply, or acknowledged (acknowledge_impact); disruptive always needs acknowledge_impact=disruptive " +
			"(409 link.impact_not_acknowledged). Network risks or require_core_approval: 202 status pending_approval (job_id null) " +
			"until the core's administrator approves. Otherwise 202 running with the job: the normal core deployment (render, merge " +
			"hand edits, network transaction, version history, rollback); the administrator's draft is kept and rebased. Errors: " +
			"409 link.plan_has_errors, link.busy (Retry-After), link.no_intent, link.overridden.",
		DefaultStatus: http.StatusAccepted},
		func(ctx context.Context, in *applyIn) (*applyOut, error) {
			l, err := s.imsPeer(ctx)
			if err != nil {
				return nil, err
			}
			r, err := s.d.Link.Apply(ctx, l, in.Body, in.IdempotencyKey, actorOf(ctx))
			if err != nil {
				return nil, s.linkErr(err)
			}
			st := http.StatusAccepted
			if r.JobID == nil && r.Status == link.ChangeSucceeded {
				st = http.StatusOK
			}
			return &applyOut{noStore: linkNoStore, Location: "/api/v1/link/changes/" + r.ChangeID, Status: st, Body: r}, nil
		})

	type heartbeatIn struct {
		Body link.HeartbeatRequest
	}
	huma.Register(s.api, huma.Operation{OperationID: "linkHeartbeat", Method: http.MethodPost, Path: "/link/heartbeat", Tags: linkTags,
		Summary: "The peer's status exchange (every 60 s)",
		Description: "Link token (EasyIMS or EasyDNS). Records the peer's revision and status (shown on the core's IMS & voice page; " +
			"time.skew from sent_at) and answers with the core's status: when core_revision changed, GET /link/manifest; for EasyDNS, " +
			"when dns_revision changed, GET /link/dns."},
		func(ctx context.Context, in *heartbeatIn) (*statusOut, error) {
			l, err := s.linkPeer(ctx)
			if err != nil {
				return nil, err
			}
			st, err := s.d.Link.Heartbeat(ctx, l, in.Body)
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &statusOut{noStore: linkNoStore, Body: st}, nil
		})

	type rotateOut struct {
		noStore
		Body *link.RotateResult
	}
	huma.Register(s.api, huma.Operation{OperationID: "rotateLinkToken", Method: http.MethodPost, Path: "/link/token/rotate", Tags: linkTags,
		Summary:     "Rotate the link token",
		Description: "Link token (EasyIMS or EasyDNS). A new token with the same scopes and sources; the old one keeps working for 10 minutes."},
		func(ctx context.Context, _ *struct{}) (*rotateOut, error) {
			l, err := s.linkPeer(ctx)
			if err != nil {
				return nil, err
			}
			r, err := s.d.Link.RotateToken(ctx, l)
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &rotateOut{noStore: linkNoStore, Body: r}, nil
		})

	type unpairIn struct {
		Body link.UnpairRequest
	}
	huma.Register(s.api, huma.Operation{OperationID: "linkUnpair", Method: http.MethodPost, Path: "/link/unpair", Tags: linkTags,
		Summary: "Unlink from the peer's side (EasyIMS or EasyDNS)",
		Description: "Link token. detach: 200 {state:unlinked}, the token is revoked at once (the next call gets 401 link.token_revoked " +
			"with link_state=unlinked). remove (EasyIMS): without acknowledge_impact 200 with the removal plan; with " +
			"acknowledge_impact=disruptive and its expect 202 with the change; the token is revoked when it finishes. EasyDNS: every " +
			"mode unlinks at once."},
		func(ctx context.Context, in *unpairIn) (*unpairOut, error) {
			l, err := s.linkPeer(ctx)
			if err != nil {
				return nil, err
			}
			r, err := s.d.Link.Unpair(ctx, l, in.Body, actorOf(ctx), false)
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &unpairOut{noStore: linkNoStore, Status: unpairStatus(r), Body: r}, nil
		})

	type subsIn struct {
		DNN       string `query:"dnn" example:"ims" doc:"Only subscribers with a session on this DNN"`
		HasMSISDN bool   `query:"has_msisdn" doc:"Only subscribers with an MSISDN (applied per page)"`
		Cursor    string `query:"cursor" doc:"next_cursor of the previous page"`
		Limit     int    `query:"limit" default:"500" minimum:"1" maximum:"500"`
	}
	type subsOut struct {
		noStore
		Body *link.SubscriberPage
	}
	huma.Register(s.api, huma.Operation{OperationID: "listLinkSubscribers", Method: http.MethodGet, Path: "/link/subscribers", Tags: linkTags,
		Summary: "Subscribers for EasyIMS's import and sync",
		Description: "Link token with subscribers.read. IMSI, MSISDN, DNNs, key type and a per-link HMAC digest that changes with the " +
			"subscriber (never reveals keys). Cursor paging. 503 link.subscribers_unavailable (Retry-After) when MongoDB is down."},
		func(ctx context.Context, in *subsIn) (*subsOut, error) {
			l, err := s.imsPeer(ctx)
			if err != nil {
				return nil, err
			}
			if _, err := require(ctx, auth.PermSubscribersRead); err != nil {
				return nil, scopeMissing(err, auth.PermSubscribersRead)
			}
			p, err := s.d.Link.Subscribers(ctx, l, link.SubscriberQuery{DNN: in.DNN, HasMSISDN: in.HasMSISDN, Cursor: in.Cursor, Limit: in.Limit})
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &subsOut{noStore: linkNoStore, Body: p}, nil
		})

	type ueLookupIn struct {
		IP string `query:"ip" required:"true" example:"10.46.0.7" doc:"The UE's IPv4 or IPv6 address (the source of a SIP REGISTER on the IMS data network)"`
	}
	type ueLookupOut struct {
		noStore
		Body *nfstatus.UELookup
	}
	huma.Register(s.api, huma.Operation{OperationID: "linkUELookup", Method: http.MethodGet, Path: "/link/ue-lookup", Tags: linkTags,
		Summary: "The UE holding an IP address (IMSI, MSISDN, access, data network, radio and cell)",
		Description: "Link token with subscribers.read: EasyIMS names the subscriber behind a SIP REGISTER's source address, as " +
			"GET /core/ue-lookup does for the core's own users. Matches a session's IPv4 address, or an IPv6 address inside its /64. " +
			"404 when no session holds the address; 403 link.scope_missing without subscribers.read."},
		func(ctx context.Context, in *ueLookupIn) (*ueLookupOut, error) {
			if _, err := s.imsPeer(ctx); err != nil {
				return nil, err
			}
			if _, err := require(ctx, auth.PermSubscribersRead); err != nil {
				return nil, scopeMissing(err, auth.PermSubscribersRead)
			}
			u, err := s.ueLookup(ctx, in.IP)
			if err != nil {
				return nil, err
			}
			return &ueLookupOut{noStore: linkNoStore, Body: u}, nil
		})

	type keysIn struct {
		Body link.KeysRequest
	}
	type keysOut struct {
		noStore
		Pragma string `header:"Pragma" doc:"Always no-cache"`
		Body   *link.KeysResult
	}
	huma.Register(s.api, huma.Operation{OperationID: "linkSubscriberKeys", Method: http.MethodPost, Path: "/link/subscribers/keys", Tags: linkTags,
		Summary: "SIM keys of up to 100 subscribers (audited)",
		Description: "Link token with subscribers.keys (granted only when the pairing link lists it). K, OPc, OP and AMF per IMSI; " +
			"unknown IMSIs in missing. Every IMSI is audited."},
		func(ctx context.Context, in *keysIn) (*keysOut, error) {
			l, err := s.imsPeer(ctx)
			if err != nil {
				return nil, err
			}
			if _, err := require(ctx, auth.PermSubscribersKeys); err != nil {
				return nil, scopeMissing(err, auth.PermSubscribersKeys)
			}
			r, err := s.d.Link.Keys(ctx, l, in.Body, actorOf(ctx))
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &keysOut{noStore: linkNoStore, Pragma: "no-cache", Body: r}, nil
		})

	type imsAccessIn struct {
		Body link.IMSAccessRequest
	}
	type imsAccessOut struct {
		noStore
		Body *link.IMSAccessResult
	}
	huma.Register(s.api, huma.Operation{OperationID: "linkSubscribersIMSAccess", Method: http.MethodPost, Path: "/link/subscribers/ims-access", Tags: linkTags,
		Summary: "Give subscribers IMS access (ims and xcap sessions)",
		Description: "Link token with subscribers.ims_access. For each IMSI (at most 500) ensures the IMS DNN's session (QCI/5QI 5, " +
			"ARP 1, one PCC template per voice QCI the manifest asks for, default [1]) and, when the core has it, the xcap session " +
			"(QCI 9, ARP 8). Idempotent. Restarts nothing: restart_required stays true until POST /link/core/restart-mobility ran " +
			"(Open5GS's MME and AMF cache subscriber profiles)."},
		func(ctx context.Context, in *imsAccessIn) (*imsAccessOut, error) {
			l, err := s.imsPeer(ctx)
			if err != nil {
				return nil, err
			}
			if _, err := require(ctx, auth.PermSubscribersIMSAccess); err != nil {
				return nil, scopeMissing(err, auth.PermSubscribersIMSAccess)
			}
			r, err := s.d.Link.IMSAccess(ctx, l, in.Body, actorOf(ctx))
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &imsAccessOut{noStore: linkNoStore, Body: r}, nil
		})

	type restartIn struct {
		IdempotencyKey string `header:"Idempotency-Key" doc:"Repeating a key within 24 h returns the first restart"`
		Body           link.RestartRequest
	}
	type restartOut struct {
		noStore
		Location string `header:"Location" doc:"The change, when a restart started"`
		Status   int
		Body     *link.RestartResult
	}
	huma.Register(s.api, huma.Operation{OperationID: "linkRestartMobility", Method: http.MethodPost, Path: "/link/core/restart-mobility", Tags: linkTags,
		Summary: "Restart the MME and AMF so subscriber changes reach phones",
		Description: "Link token with core.restart_mobility; acknowledge_impact=disruptive is required (409 link.impact_not_acknowledged): " +
			"every attached phone is detached for seconds and re-attaches, calls in progress drop. 202 with the job " +
			"(core.restart_mobility, the core UI's job). 200 job_id null when nothing waits and force is false. A call within 60 s " +
			"of a running restart returns it (coalesced). 429 link.restart_throttled within 5 minutes of the last one (Retry-After). " +
			"409 link.busy during a deployment.",
		DefaultStatus: http.StatusAccepted},
		func(ctx context.Context, in *restartIn) (*restartOut, error) {
			l, err := s.imsPeer(ctx)
			if err != nil {
				return nil, err
			}
			if _, err := require(ctx, auth.PermCoreRestartMobility); err != nil {
				return nil, scopeMissing(err, auth.PermCoreRestartMobility)
			}
			r, nothing, err := s.d.Link.RestartMobility(ctx, l, in.Body, in.IdempotencyKey, actorOf(ctx))
			if err != nil {
				return nil, s.linkErr(err)
			}
			out := &restartOut{noStore: linkNoStore, Status: http.StatusAccepted, Body: r}
			if nothing || r.Coalesced {
				out.Status = http.StatusOK
			}
			if r.ChangeID != "" {
				out.Location = "/api/v1/link/changes/" + r.ChangeID
			}
			return out, nil
		})

	type dnsIn struct {
		IfNoneMatch string `header:"If-None-Match" doc:"The ETag of the DNS manifest held: 304 when unchanged (after wait, when given)"`
		Wait        int    `query:"wait" minimum:"0" maximum:"60" example:"30" doc:"Long poll: wait up to this many seconds for the revision to change (a core deployment wakes it at once); 0: answer at once"`
	}
	type dnsOut struct {
		noStore
		ETag   string `header:"ETag" doc:"\"d<revision>-<hash>\""`
		Status int
		Body   *link.DNSManifest
	}
	huma.Register(s.api, huma.Operation{OperationID: "getLinkDNS", Method: http.MethodGet, Path: "/link/dns", Tags: linkTags,
		Summary: "The DNS manifest: every zone and record the core's BIND serves (EasyDNS)",
		Description: "The EasyDNS link token (dns.read) or a session with config.read. From the plan in force (what BIND serves), never a " +
			"draft: deployed=false and no zones before the first deployment. The zones in named.conf.local's order, each with its SOA " +
			"and every record of its zone file (FQDNs absolute, the rule that made it, the plan field in reason, scope host-local for " +
			"loopback addresses), BIND's listen addresses, recursion clients, UE DNS and IMS delegations, the plan facts (NFs, RAN " +
			"bindings, DNNs, IMS, local records) and client_addresses (where the core asks from). revision (also the SOA serial) " +
			"increases whenever the content changes. If-None-Match with the ETag answers 304. wait=N (0-60 s) long-polls: the answer " +
			"comes as soon as the revision differs from If-None-Match's (or from the current one without it), else after N seconds " +
			"(304 when If-None-Match still matches). The EasyIMS link's token gets 403 link.scope_missing."},
		func(ctx context.Context, in *dnsIn) (*dnsOut, error) {
			svc, err := s.linkSvc()
			if err != nil {
				return nil, err
			}
			if p := principalFrom(ctx); p != nil && isLinkPrincipal(p) {
				if _, err := s.linkPeer(ctx); err != nil {
					return nil, err
				}
				if _, err := require(ctx, auth.PermDNSRead); err != nil {
					return nil, scopeMissing(err, auth.PermDNSRead)
				}
			} else if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			m, etag, err := svc.WaitDNSManifest(ctx, in.IfNoneMatch, time.Duration(in.Wait)*time.Second)
			if err != nil {
				return nil, s.linkErr(err)
			}
			if in.IfNoneMatch != "" && in.IfNoneMatch == etag {
				return &dnsOut{noStore: linkNoStore, ETag: etag, Status: http.StatusNotModified}, nil
			}
			return &dnsOut{noStore: linkNoStore, ETag: etag, Status: http.StatusOK, Body: m}, nil
		})

	markNullableRefs(s.api, link.StatusResult{}, link.LinkView{}, link.IMSManifest{}, link.DNNRequest{}, link.ChangeView{},
		link.IntentView{}, link.MintRequest{}, link.PairRequest{}, link.PairResult{}, link.IntentResult{})
}

// markNullableRefs: huma can't mark a referenced object nullable; fields
// tagged nullref:"true" become anyOf [ref, null], in the published schema
// and in request validation (an optional block sent as null is absent).
// The types' schemas are already registered: Schema with allowRef returns
// their $ref (without it, the schema itself, which has no Ref).
func markNullableRefs(api huma.API, types ...any) {
	reg := api.OpenAPI().Components.Schemas
	for _, v := range types {
		t := reflect.TypeOf(v)
		ref := reg.Schema(t, true, "")
		if ref == nil || ref.Ref == "" {
			continue
		}
		sch := reg.SchemaFromRef(ref.Ref)
		if sch == nil {
			continue
		}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if f.Tag.Get("nullref") != "true" {
				continue
			}
			name := strings.Split(f.Tag.Get("json"), ",")[0]
			if p := sch.Properties[name]; p != nil && p.Ref != "" {
				n := &huma.Schema{Description: f.Tag.Get("doc"), AnyOf: []*huma.Schema{{Ref: p.Ref}, {Type: "null"}}}
				n.PrecomputeMessages()
				sch.Properties[name] = n
			}
		}
	}
}
