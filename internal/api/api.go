// Package api exposes the EasyOpen5GS REST API (OpenAPI 3.1 via huma), the
// WebSocket endpoint and the static UI.
package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/Easy5GCore/EasyCore-HA/diag"
	"github.com/Easy5GCore/EasyCore-HA/hactl"
	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/appconfig"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/configengine"
	"github.com/Easy5GCore/EasyOpen5GS/internal/easydns"
	"github.com/Easy5GCore/EasyOpen5GS/internal/haendpoint"
	"github.com/Easy5GCore/EasyOpen5GS/internal/iperflog"
	"github.com/Easy5GCore/EasyOpen5GS/internal/iperfrun"
	"github.com/Easy5GCore/EasyOpen5GS/internal/jobs"
	"github.com/Easy5GCore/EasyOpen5GS/internal/link"
	"github.com/Easy5GCore/EasyOpen5GS/internal/live"
	"github.com/Easy5GCore/EasyOpen5GS/internal/logs"
	"github.com/Easy5GCore/EasyOpen5GS/internal/netmon"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
	"github.com/Easy5GCore/EasyOpen5GS/internal/observability"
	"github.com/Easy5GCore/EasyOpen5GS/internal/osnode"
	"github.com/Easy5GCore/EasyOpen5GS/internal/owner"
	"github.com/Easy5GCore/EasyOpen5GS/internal/provision"
	"github.com/Easy5GCore/EasyOpen5GS/internal/relnode"
	"github.com/Easy5GCore/EasyOpen5GS/internal/secretstore"
	"github.com/Easy5GCore/EasyOpen5GS/internal/speedlog"
	"github.com/Easy5GCore/EasyOpen5GS/internal/tlsutil"
	"github.com/Easy5GCore/EasyOpen5GS/internal/version"
	"github.com/Easy5GCore/EasyOpen5GS/internal/ws"
)

// SessionCookie is the session cookie name.
const SessionCookie = "easyopen5gs_session"

// Deps are the services the API uses.
type Deps struct {
	Config appconfig.Config
	DB     *sql.DB
	Auth   *auth.Service
	Audit  *audit.Logger
	Agent  *agentapi.Client
	Jobs   *jobs.Runner
	Hub    *ws.Hub
	// Live serves the status:* WebSocket topics (nil: none; see live.go).
	Live    *live.Manager
	Config2 *configengine.Engine
	Secrets *secretstore.Store
	Network *network.Service
	TLS     *tlsutil.Store
	Logs    *logs.Service // central logging and log shipping
	// Core is the core provisioner (setup wizard, review, deploy).
	Core *provision.Provisioner
	// StandbyCore builds, on first use, the provisioner of a standby node
	// over the read-only replica (it only renders and reads; nothing writes).
	StandbyCore func(context.Context) (*provision.Provisioner, error)
	// CoreSites is the deployed core plan's history; NewServer derives it
	// from Core when unset.
	CoreSites CoreSites
	// SubsStatus serves /subscribers (MongoDB) and GET /core/status.
	SubsStatus SubsStatusDeps
	// Rotator rotates generated secrets the deployed core uses. The core
	// generates none (the OSPF key is entered), so it stays nil.
	Rotator SecretRotator
	Log     *slog.Logger
	// SetupToken is non-empty while no administrator exists.
	SetupToken func() string
	// SetupDone is called after the first administrator is created.
	SetupDone func()
	// Link is the EasyIMS link (nil: the /link API answers 503).
	Link *link.Service
	// SpeedLog keeps the speed-test results (nil: /speedtests answers 503).
	SpeedLog *speedlog.Service
	// HostFeed holds the metrics of cluster hosts EasyManager pushes
	// (PUT /observability/hosts/{host}); nil: the endpoints answer 503.
	HostFeed *observability.HostFeed
	// IPerfLog keeps the iperf3 server's tests (nil: /iperf answers 503).
	IPerfLog *iperflog.Service
	// IPerfRun runs the core's own iperf3 client toward a phone (nil: the run endpoints answer 503).
	IPerfRun *iperfrun.Manager
	// NetMon runs the continuous network monitor toward a phone (nil: the /netmon endpoints answer 503).
	NetMon *netmon.Manager
	// HA reaches this node's high-availability controller (the zero value
	// uses the default paths; a single node has none and answers paired=false).
	HA hactl.Control
	// Endpoints is this node's API endpoint record and its HA peer's
	// (the link manifest's api_nodes, GET /ha/endpoint); nil: none.
	Endpoints *Endpoints
	// StandbyAuth checks an administrator's credentials, or an API token, on a standby node
	// (its Leave the pair dialog and node scope; nil: the standby cannot check any).
	StandbyAuth StandbyVerifier
	// EasyDNS is the EasyDNS servers this core owns (nil: /easydns answers 503).
	EasyDNS *easydns.Service
	// Owner is the EasyManager that owns this core, if any (nil: /owner
	// answers 503 and nothing is owned).
	Owner *owner.Service
	// Releases is the release-push upgrade (nil: /system/releases and /system/upgrade answer 503).
	Releases *relnode.Manager
	// OSNode is the node's OS settings beyond the host and time pages: swap,
	// sysctl, SSH access, storage, the OS update run, shutdown (nil: those
	// answer 503).
	OSNode *osnode.Manager
	// Diag is the diagnostics toolbox (ping, traceroute, dig, capture, support bundle); nil: /diag answers 503.
	Diag *diag.Manager
}

// StandbyVerifier checks credentials against a standby's read-only replica
// (auth.StandbyCheck).
type StandbyVerifier interface {
	Verify(ctx context.Context, username, password, code, ip string, perm auth.Permission) (*auth.Principal, error)
	VerifyToken(ctx context.Context, token, ip string, perm auth.Permission) (*auth.Principal, error)
}

// StandbyOwner is a StandbyVerifier that also reads the owner record from
// the replica: an owned node leaves only with the owner token.
type StandbyOwner interface {
	OwnerRecord(ctx context.Context) (*owner.Record, error)
}

// StandbyNodes is a StandbyVerifier that also reads both nodes' rows
// (GET /owner/nodes) from the replica.
type StandbyNodes interface {
	OwnerNodes(ctx context.Context) ([]owner.NodePin, error)
}

// Server holds the router and dependencies.
type Server struct {
	d   Deps
	api huma.API
	// bk is the scheduled backups' runtime state (ADR-0034).
	bk backupRuntime
	// onAudit sees every audit entry before it is written (tests).
	onAudit func(audit.Entry)
	// power replaces the HA controller for reboot and shutdown (tests);
	// switchWait and switchPoll bound and pace the wait for the peer to be
	// active, osWaitFor how long an OS job request waits for its job.
	power      powerHA
	switchWait time.Duration
	switchPoll time.Duration
	osWaitFor  time.Duration
	// leaveTokens are the standby's CSRF tokens for Leave the pair.
	leaveTokens standbyTokens
	// leaveRuns counts the Leave the pair runs in flight (WaitLeaves).
	leaveRuns sync.WaitGroup
	// peerSPKI is the HA peer API key as the last handshake showed it (GET /owner/nodes).
	peerSPKI atomic.Pointer[string]
	// clusterBGP keeps this node's BGP neighbors a few seconds for the cluster view.
	clusterBGP localBGP
	// imsSwitch holds the switchover waiting for the EasyIMS pair's active
	// node, linkNonces the nonces of the peers' switchover requests
	// (ha_cluster_switchover.go).
	imsSwitch  imsMailbox
	linkNonces nonceSet
	// secrets overrides Deps.Secrets for the ePDG switchover key (tests).
	secrets secretKV
	// standby: this server is the standby node scope's copy (see
	// standby_scope.go): it writes no database, and audits to the queue.
	standby bool
	// auditKick wakes the standby audit forwarder (nil: none).
	auditKick chan struct{}
	// peerAudit are the ids of the standby audit entries imported lately.
	peerAudit peerAuditSeen
}

func init() {
	// Responses always use [] rather than null for empty lists.
	huma.DefaultArrayNullable = false
}

type ctxKey int

const (
	principalKey ctxKey = iota
	clientIPKey
	requestInfoKey
)

func principalFrom(ctx context.Context) *auth.Principal {
	p, _ := ctx.Value(principalKey).(*auth.Principal)
	return p
}

func clientIP(ctx context.Context) string {
	s, _ := ctx.Value(clientIPKey).(string)
	return s
}

func actorOf(ctx context.Context) audit.Actor {
	p := principalFrom(ctx)
	a := audit.Actor{Type: "anonymous", IP: clientIP(ctx)}
	if p != nil {
		a.Type = "user"
		if p.Via == "token" {
			a.Type = "token"
		}
		a.ID = p.UserID
		a.Name = p.Username
	}
	return a
}

// require returns the principal if it holds perm, or a 401/403 error.
func require(ctx context.Context, perm auth.Permission) (*auth.Principal, error) {
	p := principalFrom(ctx)
	if p == nil {
		return nil, huma.Error401Unauthorized("authentication required")
	}
	if perm != "" && !p.Can(perm) {
		return nil, huma.Error403Forbidden("missing permission " + string(perm))
	}
	return p, nil
}

// opAuth is what an operation's handler checks before it runs.
type opAuth struct {
	Public      bool     // no sign-in needed
	Permissions []string // always checked; empty = any signed-in user
	Conditional []string // checked only for some inputs (e.g. secret fields)
}

// annotateOperation adds the x-permission extension (from
// permissions_gen.go) so the API reference can show what each operation
// needs: space-separated permissions that are all required ("" = any
// signed-in user), x-permission-conditional for those needed only for some
// inputs, and x-public for operations that need no sign-in.
func annotateOperation(_ *huma.OpenAPI, op *huma.Operation) {
	a, ok := operationAuth[op.OperationID]
	if !ok {
		return
	}
	if op.Extensions == nil {
		op.Extensions = map[string]any{}
	}
	if a.Public {
		op.Extensions["x-public"] = true
		return
	}
	if standbyScopeOp(op.OperationID) {
		op.Extensions["x-standby"] = true
	}
	op.Extensions["x-permission"] = strings.Join(a.Permissions, " ")
	if len(a.Conditional) > 0 {
		op.Extensions["x-permission-conditional"] = strings.Join(a.Conditional, " ")
	}
}

// OpenAPISpec returns the API's OpenAPI 3.1 document (no services needed).
func OpenAPISpec() ([]byte, error) {
	s := &Server{}
	_ = s.handler()
	return json.MarshalIndent(s.api.OpenAPI(), "", "  ")
}

// New builds the HTTP handler.
func New(d Deps) http.Handler { return NewServer(d).Handler() }

// NewServer builds the server; Handler serves it.
func NewServer(d Deps) *Server {
	if d.CoreSites == nil && d.Core != nil {
		d.CoreSites = coreSites{d.Core}
	}
	return &Server{d: d}
}

// Handler builds the HTTP handler.
func (s *Server) Handler() http.Handler {
	return s.handler()
}

func (s *Server) handler() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(s.withPrefix)
	r.Use(s.securityHeaders)
	r.Use(s.withClientIP)
	r.Use(s.requestLog)

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("ok\n"))
	})

	r.Route("/api/v1", func(ar chi.Router) {
		ar.Use(s.authenticate)
		ar.Use(s.csrf)
		ar.Use(liveAfterWrite)
		ar.Use(compressConfig)
		ar.Get("/ws", s.serveWS)
		// huma's own docs page loads its renderer from a CDN, which an
		// offline appliance can't reach; the web UI has the API reference.
		ar.Get("/docs", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/docs/api", http.StatusFound)
		})

		cfg := humaConfig()
		s.api = humachi.New(ar, cfg)
		s.api.OpenAPI().OnAddOperation = append(s.api.OpenAPI().OnAddOperation, annotateOperation, s.guardOwned)

		s.registerSetup()
		s.registerAuth()
		s.registerMFA()
		s.registerUsers()
		s.registerSystem()
		s.registerOSUpdates()
		s.registerAlerts()
		s.registerHostReboot()
		s.registerReleases()
		s.registerOSNode()
		s.registerDiag()
		s.registerSecrets()
		s.registerServices()
		s.registerJobs()
		s.registerConfig()
		s.registerRendered()
		s.registerNetwork()
		s.registerRouting()
		s.registerIPInfo()
		s.registerHANodeReport()
		s.registerHost()
		s.registerChrony()
		s.registerLogs()
		s.registerHistory()
		s.registerCore()
		s.registerSUCI()
		s.registerSubscribersAndCoreStatus()
		s.registerObservability()
		s.registerClusterMetrics()
		s.registerBackup()
		s.registerBackupSchedule()
		s.registerLink()
		s.registerDevices()
		s.registerSpeedTests()
		s.registerIPerf()
		s.registerNetMon()
		s.registerServiceAccounts()
		s.registerHA()
		s.registerHAEndpoint()
		s.registerHAIMS()
		s.registerLinkHA()
		s.registerLinkPair()
		s.registerEasyDNS()
		s.registerCluster()
		s.registerClusterSwitchover()
		s.registerHAPeerAudit()
		s.registerOwner()
		s.registerOwnerNodes()
		s.registerUINav()
		if h, ok := ar.(http.Handler); ok {
			s.registerLive(h)
		}
	})

	// The SSO link EasyManager's Open buttons use: spends the ticket and
	// signs the person in (owner_handlers.go).
	r.Get("/sso", s.ssoRedeem)

	// Grafana: the EasyOpen5GS session, no CSRF token (Grafana's frontend
	// doesn't send one; the SameSite=Strict cookie and the proxy's Origin
	// check stand in for it).
	gp := s.grafanaProxy()
	r.With(s.authenticate).Handle("/grafana", gp)
	r.With(s.authenticate).Handle("/grafana/*", gp)

	r.NotFound(s.staticHandler().ServeHTTP)
	return r
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		// Only EasyManager's console (X-Easy-Embed: 1, through its proxy) may frame the pages, and only same-origin.
		_, embed := appBase(r)
		if embed {
			h.Set("X-Frame-Options", "SAMEORIGIN")
		} else {
			h.Set("X-Frame-Options", "DENY")
		}
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if r.URL.Path == "/grafana" || strings.HasPrefix(r.URL.Path, "/grafana/") {
			// Grafana runs inline scripts; only EasyOpen5GS may frame it.
			h.Set("X-Frame-Options", "SAMEORIGIN")
			h.Set("Content-Security-Policy", "frame-ancestors 'self'")
		} else {
			// Monaco needs blob: workers and inline styles; the Dashboards
			// page frames /grafana/ (frame-src 'self').
			h.Set("Content-Security-Policy", contentSecurityPolicy("", embed))
		}
		if r.TLS != nil {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withClientIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			host = r.RemoteAddr
		}
		ctx := context.WithValue(r.Context(), clientIPKey, host)
		ctx = context.WithValue(ctx, requestInfoKey, requestInfo{host: r.Host, tls: r.TLS != nil, ua: r.UserAgent()})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// quietRequest is a request that is not logged: a successful read of the
// log itself. EasyManager reads GET /api/v1/logs every second, and a log
// line per read would fill the journal it is reading with its own reads.
func quietRequest(r *http.Request, status int) bool {
	return r.Method == http.MethodGet && r.URL.Path == "/api/v1/logs" && status == http.StatusOK
}

func (s *Server) requestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)
		if quietRequest(r, ww.Status()) {
			return
		}
		if r.URL.Path == "/healthz" || !strings.HasPrefix(r.URL.Path, "/api/") {
			return
		}
		s.d.Log.Info("http", "method", r.Method, "path", r.URL.Path, "status", ww.Status(),
			"duration_ms", time.Since(start).Milliseconds(), "ip", clientIP(r.Context()))
	})
}

func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if isInternal(ctx) { // a status:* producer (live.go), never a network request
			next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, principalKey, internalPrincipal())))
			return
		}
		if r.URL.Path == haendpoint.PeerAuditPath {
			// The standby's audit batch carries a MAC under the pair key,
			// not an API token: checked by the handler (takePeerAudit).
			next.ServeHTTP(w, r)
			return
		}
		var p *auth.Principal
		if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
			if pp, err := s.d.Auth.AuthenticateAPITokenFrom(ctx, strings.TrimPrefix(h, "Bearer "), clientIP(ctx)); err == nil {
				p = pp
			} else if te := (*auth.TokenError)(nil); errors.As(err, &te) {
				// A bearer token that doesn't work is a 401 with a code.
				writeProblem(w, tokenProblem(te))
				return
			} else if !errors.Is(err, auth.ErrUnauthenticated) {
				s.d.Log.Error("token auth failed", "err", err)
			}
		} else if c, err := r.Cookie(SessionCookie); err == nil {
			if pp, err := s.d.Auth.Authenticate(ctx, c.Value); err == nil {
				p = pp
			} else if !errors.Is(err, auth.ErrUnauthenticated) {
				s.d.Log.Error("session auth failed", "err", err)
			}
		}
		if p != nil && p.MFASetupRequired && !enrolAllowed(r) {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"title":"Forbidden","status":403,"detail":"` + auth.ErrSetupNeeded.Error() + `"}`))
			return
		}
		// A link's token (EasyIMS or EasyDNS) reaches /link/* only.
		if p != nil && isLinkPrincipal(p) && !strings.HasPrefix(r.URL.Path, "/api/v1/link") {
			writeProblem(w, problem(http.StatusForbidden, "link.scope_missing", "a link's token works on /api/v1/link/* only"))
			return
		}
		if p != nil && p.ViaOwner && personalPath(r.URL.Path) {
			writeProblem(w, problem(http.StatusForbidden, "sso.personal_scope", "a session EasyManager opened has no password, second factor, passkeys or API tokens of its own: sign in to this core directly for those"))
			return
		}
		if p != nil {
			ctx = context.WithValue(ctx, principalKey, p)
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// enrolAllowed lists what a session may do while the sign-in policy
// requires it to set up two-factor sign-in first.
func enrolAllowed(r *http.Request) bool {
	p := strings.TrimPrefix(r.URL.Path, "/api/v1")
	if strings.HasPrefix(p, "/auth/login") || strings.HasPrefix(p, "/auth/passkey-signin") {
		return true
	}
	switch r.Method + " " + p {
	case "GET /auth/me", "POST /auth/logout", "GET /auth/security", "GET /auth/sign-in-options", "GET /setup/status",
		"POST /auth/totp/begin", "POST /auth/totp/confirm", "POST /auth/passkeys/options", "POST /auth/passkeys":
		return true
	}
	return false
}

// csrfExempt endpoints are reachable without a session.
var csrfExempt = map[string]bool{
	"/api/v1/auth/login":                  true,
	"/api/v1/auth/login/totp":             true,
	"/api/v1/auth/login/passkey/options":  true,
	"/api/v1/auth/login/passkey":          true,
	"/api/v1/auth/passkey-signin/options": true,
	"/api/v1/auth/passkey-signin":         true,
	"/api/v1/setup/admin":                 true,
	"/api/v1/link/hello":                  true,
	"/api/v1/link/pair":                   true,
}

func (s *Server) csrf(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if !csrfExempt[r.URL.Path] {
				if p := principalFrom(r.Context()); p != nil && !auth.CheckCSRF(p, r.Header.Get("X-CSRF-Token")) {
					w.Header().Set("Content-Type", "application/problem+json")
					w.WriteHeader(http.StatusForbidden)
					_, _ = w.Write([]byte(`{"title":"Forbidden","status":403,"detail":"missing or invalid CSRF token"}`))
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) sessionCookie(token string, expires time.Time) http.Cookie {
	return http.Cookie{
		Name: SessionCookie, Value: token, Path: "/", Expires: expires,
		HttpOnly: true, Secure: s.d.Config.Auth.CookieSecure, SameSite: http.SameSiteStrictMode,
	}
}

func (s *Server) auditWrite(ctx context.Context, e audit.Entry) {
	if s.standby {
		if e.Actor.Type == "" {
			e.Actor = actorOf(ctx)
		}
		s.standbyQueueAudit(ctx, e)
		return
	}
	if s.onAudit != nil {
		s.onAudit(e)
	}
	if s.d.Audit == nil {
		return
	}
	if e.Actor.Type == "" {
		e.Actor = actorOf(ctx)
	}
	if err := s.d.Audit.Write(context.WithoutCancel(ctx), e); err != nil {
		s.d.Log.Error("audit write failed", "action", e.Action, "err", err)
	}
}

// isLinkPrincipal: a link's service principal (EasyIMS or EasyDNS).
func isLinkPrincipal(p *auth.Principal) bool {
	return p.Kind == auth.KindService && p.Can(auth.PermLinkPeer)
}

// tokenProblem is the 401 for a bearer token that doesn't work.
func tokenProblem(te *auth.TokenError) *ProblemDetails {
	isLink := strings.HasPrefix(te.Username, "link:")
	switch te.Reason {
	case "expired":
		return problem(http.StatusUnauthorized, "auth.token_expired", te.Error())
	case "revoked":
		if isLink {
			p := problem(http.StatusUnauthorized, "link.token_revoked", "this EasyIMS or EasyDNS is no longer linked to the core (the link token was revoked)")
			p.LinkState = "unlinked"
			return p
		}
		return problem(http.StatusUnauthorized, "auth.token_revoked", te.Error())
	case "source_not_allowed":
		if isLink {
			return problem(http.StatusUnauthorized, "link.source_not_allowed", "the link token works only from the address the peer paired from (change it on the core's IMS page)")
		}
		return problem(http.StatusUnauthorized, "auth.source_not_allowed", te.Error())
	}
	return problem(http.StatusUnauthorized, "auth.token_invalid", te.Error())
}

// internal maps unexpected errors to a 500 without leaking details.
func (s *Server) internal(err error) error {
	s.d.Log.Error("internal error", "err", err)
	return huma.Error500InternalServerError("internal error; see the easyopen5gs-api log")
}

// agentErr maps agent errors to HTTP errors.
func (s *Server) agentErr(err error) error {
	var re *agentapi.RemoteError
	if errors.As(err, &re) {
		switch re.Code {
		case "forbidden":
			return huma.Error403Forbidden(re.Msg)
		case "not_found":
			return huma.Error404NotFound(re.Msg)
		case "conflict":
			return huma.Error409Conflict(re.Msg)
		case "invalid":
			return huma.Error422UnprocessableEntity(re.Msg)
		}
		return huma.Error502BadGateway(re.Msg)
	}
	if strings.Contains(err.Error(), "agent unavailable") {
		return huma.Error503ServiceUnavailable("the EasyOpen5GS agent is not running (easyopen5gs-agent.service)")
	}
	return s.internal(err)
}

// compressConfig gzips the configuration API's JSON responses: file views
// and the settings catalog are large and compress well.
func compressConfig(next http.Handler) http.Handler {
	gz := middleware.Compress(5, "application/json")(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1/config/") {
			gz.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// contentSecurityPolicy is the UI's policy; extraScript (a 'sha256-...'
// source) allows the one inline script index.html carries.
func contentSecurityPolicy(extraScript string, embed bool) string {
	ancestors := "'none'"
	if embed {
		ancestors = "'self'"
	}
	script := "'self'"
	if extraScript != "" {
		script += " " + extraScript
	}
	// Monaco needs blob: workers and inline styles; the Dashboards page frames /grafana/ (frame-src 'self').
	return "default-src 'self'; script-src " + script + "; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; worker-src 'self' blob:; frame-src 'self'; frame-ancestors " + ancestors + "; base-uri 'self'; form-action 'self'"
}

// humaConfig is the API's huma configuration: the main API's and the
// standby scope's alike, so both name the schemas the same way.
func humaConfig() huma.Config {
	cfg := huma.DefaultConfig("EasyOpen5GS API", version.Version)
	cfg.Info.Description = "Management API for EasyOpen5GS, the wizard-driven Open5GS 4G/5G core appliance. The web UI uses only this API."
	cfg.Servers = []*huma.Server{{URL: "/api/v1"}}
	cfg.OpenAPIPath = "/openapi"
	cfg.DocsPath = "" // see the /docs redirect above
	cfg.SchemasPath = "/schemas"
	cfg.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"session":  {Type: "apiKey", In: "cookie", Name: SessionCookie},
		"bearer":   {Type: "http", Scheme: "bearer", Description: "API token (eo5g_...)"},
		"pair-mac": {Type: "http", Scheme: "bearer", Description: "No header: the body is signed with a MAC under the pair's endpoint key (the standby's audit batch)"},
	}
	cfg.Security = []map[string][]string{{"session": {}}, {"bearer": {}}}
	// Types from the network package get a "Network" prefix so their
	// short names (Model, Preview, State...) don't clash with others.
	cfg.Components.Schemas = huma.NewMapRegistry("#/components/schemas/", func(t reflect.Type, hint string) string {
		name := huma.DefaultSchemaNamer(t, hint)
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
			t = t.Elem()
		}
		if strings.HasSuffix(t.PkgPath(), "/internal/network") {
			return "Network" + name
		}
		if strings.HasSuffix(t.PkgPath(), "/internal/logs") && !strings.HasPrefix(name, "Log") {
			return "Log" + name
		}
		// The core plan (internal/core) and its provisioner: CoreSite,
		// CoreProblem, CorePreview, CoreState...
		if (strings.HasSuffix(t.PkgPath(), "/internal/core") || strings.HasSuffix(t.PkgPath(), "/internal/provision")) && !strings.HasPrefix(name, "Core") {
			return "Core" + name
		}
		// The EasyIMS link: LinkPlan, LinkPolicy, LinkCoreManifest...
		if strings.HasSuffix(t.PkgPath(), "/internal/link") && !strings.HasPrefix(name, "Link") {
			return "Link" + name
		}
		// The speed-test results: SpeedTestResult, SpeedTestUE, SpeedTestPlane...
		if strings.HasSuffix(t.PkgPath(), "/internal/speedlog") && !strings.HasPrefix(name, "SpeedTest") {
			return "SpeedTest" + name
		}
		// The iperf3 tests: IPerfResult, IPerfTest, IPerfInterval...
		if strings.HasSuffix(t.PkgPath(), "/internal/iperflog") && !strings.HasPrefix(name, "IPerf") {
			return "IPerf" + name
		}
		// The core's iperf3 client: IPerfRunRequest...
		if strings.HasSuffix(t.PkgPath(), "/internal/iperfrun") && !strings.HasPrefix(name, "IPerf") {
			return "IPerf" + name
		}
		// The high-availability pair: HAStatus, HAHealth, HAOSPF...
		if strings.HasSuffix(t.PkgPath(), "/EasyCore-HA/ha") && !strings.HasPrefix(name, "HA") {
			return "HA" + name
		}
		// Backups (ADR-0032/0034): BackupManifest, SshHostKeyInfo...
		if strings.HasSuffix(t.PkgPath(), "/internal/sshkeys") {
			return "Ssh" + name
		}
		if strings.HasSuffix(t.PkgPath(), "/internal/backupfmt") && !strings.HasPrefix(name, "Backup") {
			return "Backup" + name
		}
		// The EasyDNS servers the core owns: EasyDNSStatus, EasyDNSNodeStatus...
		if strings.HasSuffix(t.PkgPath(), "/internal/easydns") && !strings.HasPrefix(name, "EasyDNS") {
			return "EasyDNS" + name
		}
		// The EasyManager that owns the core: OwnerStatus, OwnerRecord, OwnerCodeInfo...
		if (strings.HasSuffix(t.PkgPath(), "/internal/owner") || strings.HasSuffix(t.PkgPath(), "/EasyCore-HA/ownerclaim")) && !strings.HasPrefix(name, "Owner") {
			return "Owner" + name
		}
		// The cluster model: ClusterModel, ClusterPair, ClusterNode...
		if strings.HasSuffix(t.PkgPath(), "/internal/cluster") && !strings.HasPrefix(name, "Cluster") {
			return "Cluster" + name
		}
		// The CPU & NUMA view: CpuTopology, CpuNode, CpuThread...
		if strings.HasSuffix(t.PkgPath(), "/internal/cputopo") && !strings.HasPrefix(name, "CPU") {
			return "Cpu" + name
		}
		return name
	})
	return cfg
}
