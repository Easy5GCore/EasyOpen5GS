package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyCore-HA/ownerclaim"
	"github.com/Easy5GCore/EasyOpen5GS/internal/appconfig"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/owner"
	"github.com/Easy5GCore/EasyOpen5GS/internal/secrets"
	"github.com/Easy5GCore/EasyOpen5GS/internal/testdb"
	"github.com/Easy5GCore/EasyOpen5GS/internal/tlsutil"
)

func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }

// ownerEnv is the API over HTTPS with a real database, the real auth and
// owner services and an administrator's token; the fake EasyManager is
// ownerclaim.EasyOpen5GS's Claimer running the real proof.
type ownerEnv struct {
	t        *testing.T
	ts       *httptest.Server
	db       *sql.DB
	admin    string
	ownerSvc *owner.Service
	fp       string
	http     *http.Client
}

func newOwnerEnv(t *testing.T) *ownerEnv {
	t.Helper()
	d := testdb.New(t)
	ctx := context.Background()
	kek := make([]byte, 32)
	_, _ = rand.Read(kek)
	box, err := secrets.New(kek)
	if err != nil {
		t.Fatal(err)
	}
	as := auth.NewService(d, box, appconfig.Auth{SessionTTL: time.Hour, SessionIdle: time.Hour})
	if err := as.SeedBuiltinRoles(ctx); err != nil {
		t.Fatal(err)
	}
	u, err := as.CreateUser(ctx, "admin", "", "correct-horse-battery", []string{"admin"})
	if err != nil {
		t.Fatal(err)
	}
	tok, err := as.CreateToken(ctx, u.ID, "test", auth.TokenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if _, err := tlsutil.EnsureSelfSigned(cert, key, []net.IP{net.IPv4(127, 0, 0, 1)}); err != nil {
		t.Fatal(err)
	}
	store, err := tlsutil.NewStore(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	ci, _ := store.Info()
	log := slog.New(slog.DiscardHandler)
	al := audit.New(d)
	ow := owner.New(owner.Options{DB: d, Box: box, Accounts: as, Audit: al, Version: "test", Log: log})
	e := &ownerEnv{t: t, db: d, admin: tok.Token, fp: ci.Fingerprint, ownerSvc: ow}
	cfg := appconfig.Defaults()
	h := New(Deps{Config: cfg, DB: d, Auth: as, Audit: al, TLS: store, Owner: ow, Log: log})
	e.ts = httptest.NewUnstartedServer(h)
	kp, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	e.ts.TLS = &tls.Config{Certificates: []tls.Certificate{kp}}
	e.ts.StartTLS()
	t.Cleanup(e.ts.Close)
	e.http = &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} //nolint:gosec // test server
	return e
}

func (e *ownerEnv) do(method, path, token string, body any, hdr map[string]string) (*http.Response, map[string]any) {
	e.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.ts.URL+path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := e.http.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	if out == nil {
		out = map[string]any{}
	}
	out["_raw"] = string(b)
	return resp, out
}

func (e *ownerEnv) call(method, path, token string, body any) (int, map[string]any) {
	e.t.Helper()
	resp, out := e.do(method, "/api/v1"+path, token, body, nil)
	return resp.StatusCode, out
}

func (e *ownerEnv) claim() *ownerclaim.Result {
	e.t.Helper()
	st, out := e.call("POST", "/owner/code", e.admin, map[string]any{"address": "127.0.0.1"})
	if st != http.StatusCreated {
		e.t.Fatalf("code: %d %v", st, out["_raw"])
	}
	c, err := ownerclaim.EasyOpen5GS.NewClient(out["code"].(string), 10*time.Second)
	if err != nil {
		e.t.Fatal(err)
	}
	res, err := c.Claim(context.Background(), ownerclaim.CoreInfo{InstanceID: "mgr-1", Name: "manager-west", Product: "easymanager", Version: "0.1.0"},
		ownerclaim.Owner{InstanceID: "mgr-1", Name: "manager-west", Product: "easymanager", Version: "0.1.0",
			Nodes:           []ownerclaim.OwnerNode{{Name: "a", URL: "https://198.51.100.5", Fingerprint: e.fp}},
			CallerAddresses: []string{"127.0.0.1"}})
	if err != nil {
		e.t.Fatal(err)
	}
	return res
}

func pcode(out map[string]any) string { s, _ := out["code"].(string); return s }

func TestOwnedEndToEnd(t *testing.T) {
	e := newOwnerEnv(t)

	// Standalone: an owned operation is not refused for being owned (it may
	// fail for other reasons here: there are no services behind this API).
	if st, out := e.call("PUT", "/backup/settings", e.admin, settingsBody); st == 409 && pcode(out) == "managed_by_easymanager" {
		t.Fatalf("standalone core refused a write as owned: %v", out["_raw"])
	}

	res := e.claim()
	if res.Account != owner.AccountName || !strings.HasPrefix(res.Token, "eo5g_") {
		t.Fatalf("claim result: %+v", res)
	}

	// The owner tells the core its URL and addresses.
	st, out := e.call("PUT", "/owner", res.Token, map[string]any{"name": "manager-west", "version": "0.1.0", "url": "https://manager.example.com",
		"management": "192.0.2.50", "transit": "198.51.100.50", "address": "203.0.113.50",
		"nodes": []any{map[string]any{"name": "a", "url": "https://198.51.100.5", "fingerprint": e.fp}}, "caller_addresses": []string{"127.0.0.1"}})
	if st != 200 || out["url"] != "https://manager.example.com" || out["product"] != "easymanager" {
		t.Fatalf("PUT /owner: %d %v", st, out["_raw"])
	}
	// A normal administrator cannot.
	st, out = e.call("PUT", "/owner", e.admin, map[string]any{"name": "x", "nodes": []any{map[string]any{"url": "https://198.51.100.5", "fingerprint": e.fp}}, "caller_addresses": []string{}})
	if st != 409 || pcode(out) != "managed_by_easymanager" {
		t.Fatalf("admin PUT /owner: %d %v", st, out["_raw"])
	}

	// An owned write by a normal admin token: 409 with the manager's URL.
	st, out = e.call("PUT", "/backup/settings", e.admin, settingsBody)
	if st != 409 || pcode(out) != "managed_by_easymanager" || out["manager_url"] != "https://manager.example.com" ||
		!strings.Contains(out["detail"].(string), "manager-west") {
		t.Fatalf("owned write: %d %v", st, out["_raw"])
	}
	if out["type"] != "urn:easyopen5gs:problem:managed_by_easymanager" {
		t.Errorf("type: %v", out["type"])
	}
	// The owner token passes the check (the handler may fail on its own).
	if st, out = e.call("PUT", "/backup/settings", res.Token, settingsBody); st == 409 || st == 401 || st == 403 {
		t.Fatalf("owner write: %d %v", st, out["_raw"])
	}
	// Not owned: creating a user and reading are untouched.
	if st, out = e.call("POST", "/users", e.admin, map[string]any{"username": "bob", "password": "another-long-password", "roles": []string{"viewer"}}); st >= 400 {
		t.Fatalf("not owned write refused: %d %v", st, out["_raw"])
	}
	// The owner's service account is protected while it owns the core.
	var accID uint64
	if err := e.db.QueryRow(`SELECT id FROM users WHERE username = ?`, owner.AccountName).Scan(&accID); err != nil {
		t.Fatal(err)
	}
	if st, out = e.call("DELETE", "/service-accounts/"+strconv.FormatUint(accID, 10), e.admin, nil); st != 409 || pcode(out) != "managed_by_easymanager" {
		t.Fatalf("delete owner account: %d %v", st, out["_raw"])
	}

	// A caller without the permission still gets the 403, not the 409.
	bobTok := e.tokenFor("bob", "another-long-password")
	if st, out = e.call("PUT", "/backup/settings", bobTok, settingsBody); st != 403 {
		t.Fatalf("viewer: %d %v", st, out["_raw"])
	}

	// GET /ha/cluster carries the manager.
	st, out = e.call("GET", "/ha/cluster", e.admin, nil)
	m, _ := out["manager"].(map[string]any)
	if st != 200 || m == nil || m["name"] != "manager-west" || m["url"] != "https://manager.example.com" || m["address"] != "203.0.113.50" || m["health"] != "ok" {
		t.Fatalf("cluster manager: %d %v", st, out["_raw"])
	}

	// SSO: owner token only; the ticket works once.
	st, out = e.call("POST", "/owner/sso", e.admin, map[string]any{"user": "alice", "role": "admin"})
	if st != 409 {
		t.Fatalf("admin sso: %d %v", st, out["_raw"])
	}
	for _, bad := range []map[string]any{
		{"user": "alice", "role": "admin", "return_to": "//evil.example.com"},
		{"user": "alice", "role": "admin", "return_to": "https://evil.example.com/"},
		{"user": "alice", "role": "easymanager-owner"},
		{"user": "alice", "role": "nope"},
	} {
		if st, out = e.call("POST", "/owner/sso", res.Token, bad); st != 422 {
			t.Fatalf("sso %v: %d %v", bad, st, out["_raw"])
		}
	}
	st, out = e.call("POST", "/owner/sso", res.Token, map[string]any{"user": "alice", "display_name": "Alice", "role": "admin", "return_to": "/network"})
	if st != 201 || !strings.HasPrefix(out["url"].(string), "/sso?ticket=") {
		t.Fatalf("sso: %d %v", st, out["_raw"])
	}
	link := out["url"].(string)
	resp, _ := e.do("GET", link, "", nil, nil)
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/network" {
		t.Fatalf("redeem: %d %v", resp.StatusCode, resp.Header)
	}
	var cookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == SessionCookie {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("no session cookie")
	}
	if resp, _ = e.do("GET", link, "", nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("second use: %d", resp.StatusCode)
	}
	// The session: via owner, the role's permissions, the SSO name.
	_, me := e.do("GET", "/api/v1/auth/me", "", nil, map[string]string{"Cookie": cookie.String()})
	if me["via_owner"] != true || me["username"] != "alice via EasyManager" || me["display_name"] != "Alice" {
		t.Fatalf("me: %v", me["_raw"])
	}
	csrf := me["csrf_token"].(string)
	resp, out = e.do("PUT", "/api/v1/backup/settings", "", settingsBody, map[string]string{"Cookie": cookie.String(), "X-CSRF-Token": csrf})
	if resp.StatusCode == 409 || resp.StatusCode == 401 || resp.StatusCode == 403 {
		t.Fatalf("sso session owned write: %d %v", resp.StatusCode, out["_raw"])
	}
	// No password, tokens or MFA for an SSO session.
	resp, out = e.do("POST", "/api/v1/tokens", "", map[string]any{"name": "x"}, map[string]string{"Cookie": cookie.String(), "X-CSRF-Token": csrf})
	if resp.StatusCode != 403 || pcode(out) != "sso.personal_scope" {
		t.Fatalf("sso token: %d %v", resp.StatusCode, out["_raw"])
	}
	// The audit log says who.
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'owner.sso_login' AND actor_name = 'alice via EasyManager'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("sso audit: %d %v", n, err)
	}
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'config.settings_change' OR actor_name = 'alice via EasyManager'`).Scan(&n); err != nil || n < 1 {
		t.Fatalf("audit actor: %d %v", n, err)
	}

	// Rotate: the new token works, the old stops.
	st, out = e.call("POST", "/owner/rotate", res.Token, map[string]any{})
	if st != 201 || out["token"] == "" {
		t.Fatalf("rotate: %d %v", st, out["_raw"])
	}
	newTok := out["token"].(string)
	if st, _ = e.call("GET", "/owner", res.Token, nil); st != 401 {
		t.Fatalf("old token after rotate: %d", st)
	}

	// Release by a local administrator: audited, config intact, the SSO
	// session ends, writes are normal again.
	st, out = e.call("POST", "/owner/release", e.admin, nil)
	if st != 200 || out["name"] != "manager-west" {
		t.Fatalf("release: %d %v", st, out["_raw"])
	}
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'owner.release' AND actor_name = 'admin'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("release audit: %d %v", n, err)
	}
	if st, _ = e.call("GET", "/owner", newTok, nil); st != 401 {
		t.Fatalf("owner token after release: %d", st)
	}
	if resp, _ = e.do("GET", "/api/v1/auth/me", "", nil, map[string]string{"Cookie": cookie.String()}); resp.StatusCode != 401 {
		t.Fatalf("sso session after release: %d", resp.StatusCode)
	}
	if st, out = e.call("PUT", "/backup/settings", e.admin, settingsBody); st == 409 && pcode(out) == "managed_by_easymanager" {
		t.Fatalf("still owned after release: %v", out["_raw"])
	}
	st, out = e.call("GET", "/owner", e.admin, nil)
	if st != 200 || out["owned"] != false {
		t.Fatalf("status after release: %d %v", st, out["_raw"])
	}
	// And the core can be claimed again.
	e.claim()
}

// tokenFor makes an API token for a local user.
func (e *ownerEnv) tokenFor(user, password string) string {
	e.t.Helper()
	resp, out := e.do("POST", "/api/v1/auth/login", "", map[string]any{"username": user, "password": password}, nil)
	if resp.StatusCode != 200 {
		e.t.Fatalf("login: %v", out["_raw"])
	}
	var cookie string
	for _, c := range resp.Cookies() {
		if c.Name == SessionCookie {
			cookie = c.String()
		}
	}
	me, _ := out["me"].(map[string]any)
	resp, out = e.do("POST", "/api/v1/tokens", "", map[string]any{"name": "t"}, map[string]string{"Cookie": cookie, "X-CSRF-Token": me["csrf_token"].(string)})
	if resp.StatusCode >= 300 {
		e.t.Fatalf("token: %v", out["_raw"])
	}
	return out["token"].(string)
}

var settingsBody = map[string]any{"keep_full": 3, "upload_limit_mb": 100}

func TestOwnerNodesAndRelays(t *testing.T) {
	e := newOwnerEnv(t)
	res := e.claim()

	// Not for a normal administrator.
	if st, out := e.call("GET", "/owner/nodes", e.admin, nil); st != 409 || pcode(out) != "managed_by_easymanager" {
		t.Fatalf("admin nodes: %d %v", st, out["_raw"])
	}
	// The owner token reads this node's row (colon-hex uppercase pin of its own certificate).
	st, out := e.call("GET", "/owner/nodes", res.Token, nil)
	nodes, _ := out["nodes"].([]any)
	if st != 200 || len(nodes) != 1 {
		t.Fatalf("nodes: %d %v", st, out["_raw"])
	}
	n := nodes[0].(map[string]any)
	if n["letter"] != "a" || n["url"] != "https://127.0.0.1:8443" || n["fingerprint"] != e.fp || !regexp.MustCompile(`^([0-9A-F]{2}:){31}[0-9A-F]{2}$`).MatchString(n["fingerprint"].(string)) {
		t.Fatalf("this node's row: %v", out["_raw"])
	}
	// The other node's row, as the active node writes it, is served by either node.
	owner2 := e.ownerSvc
	if _, err := owner2.PutNode(context.Background(), owner.NodePin{Letter: "b", Name: "core-b", URL: "https://127.0.0.2:8443", Fingerprint: n["fingerprint"].(string)}); err != nil {
		t.Fatal(err)
	}
	st, out = e.call("GET", "/owner/nodes", res.Token, nil)
	if nodes, _ = out["nodes"].([]any); st != 200 || len(nodes) != 2 || nodes[1].(map[string]any)["letter"] != "b" {
		t.Fatalf("two nodes: %d %v", st, out["_raw"])
	}

	// The DNS relay is for the owner token only; this core owns no EasyDNS here.
	body := map[string]any{"user": "alice", "role": "admin"}
	if st, out = e.call("POST", "/owner/dns/sso", e.admin, body); st != 409 || pcode(out) != "managed_by_easymanager" {
		t.Fatalf("admin dns sso: %d %v", st, out["_raw"])
	}
	if st, out = e.call("POST", "/owner/dns/sso", res.Token, map[string]any{"user": "alice", "role": "admin", "node": "c"}); st != 422 {
		t.Fatalf("bad node: %d %v", st, out["_raw"])
	}
	if st, out = e.call("POST", "/owner/dns/sso", res.Token, body); st != 503 {
		t.Fatalf("no easydns: %d %v", st, out["_raw"])
	}
	// The DNS transfer (EasyManager takes EasyDNS over) is for the owner token too.
	if st, out = e.call("POST", "/owner/dns/transfer", e.admin, nil); st != 409 || pcode(out) != "managed_by_easymanager" {
		t.Fatalf("admin dns transfer: %d %v", st, out["_raw"])
	}
	if st, out = e.call("POST", "/owner/dns/transfer", res.Token, nil); st != 503 {
		t.Fatalf("no easydns: %d %v", st, out["_raw"])
	}

	// The nav manifest follows the caller's permissions: an SSO viewer sees no Administration.
	st, out = e.call("POST", "/owner/sso", res.Token, map[string]any{"user": "vera", "role": "viewer"})
	if st != 201 {
		t.Fatalf("sso: %d %v", st, out["_raw"])
	}
	resp, _ := e.do("GET", out["url"].(string), "", nil, nil)
	var cookie string
	for _, c := range resp.Cookies() {
		if c.Name == SessionCookie {
			cookie = c.String()
		}
	}
	_, nav := e.do("GET", "/api/v1/ui/nav", "", nil, map[string]string{"Cookie": cookie})
	raw := nav["_raw"].(string)
	if !strings.Contains(raw, `"/health"`) || strings.Contains(raw, `"/users"`) || strings.Contains(raw, `"/owner"`) {
		t.Fatalf("viewer nav: %s", raw)
	}
	_, adminNav := e.do("GET", "/api/v1/ui/nav", e.admin, nil, nil)
	if !strings.Contains(adminNav["_raw"].(string), `"/users"`) {
		t.Fatalf("admin nav: %v", adminNav["_raw"])
	}
}

// A sign-in EasyManager opened is the role it names: an administrator does
// everything a local administrator does (users, full backups, Advanced
// configuration), except act on the owner's own account.
func TestViaOwnerAdminIsFullAdminButNotOnTheOwnerAccount(t *testing.T) {
	e := newOwnerEnv(t)
	res := e.claim()
	st, out := e.call("POST", "/owner/sso", res.Token, map[string]any{"user": "alice", "role": "admin"})
	if st != 201 {
		t.Fatalf("sso: %d %v", st, out["_raw"])
	}
	resp, _ := e.do("GET", out["url"].(string), "", nil, nil)
	var cookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == SessionCookie {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("no session cookie")
	}
	_, me := e.do("GET", "/api/v1/auth/me", "", nil, map[string]string{"Cookie": cookie.String()})
	h := map[string]string{"Cookie": cookie.String(), "X-CSRF-Token": me["csrf_token"].(string)}
	via := func(method, path string, body any) (int, map[string]any) {
		r, o := e.do(method, "/api/v1"+path, "", body, h)
		return r.StatusCode, o
	}
	allowed := func(what string, st int, o map[string]any) {
		t.Helper()
		if st == 401 || st == 403 || (st == 409 && pcode(o) == "managed_by_easymanager") {
			t.Errorf("%s refused to a via-owner administrator: %d %v", what, st, o["_raw"])
		}
	}

	// A users write, a full backup, an Advanced configuration write.
	st, o := via("POST", "/users", map[string]any{"username": "bob", "display_name": "Bob", "password": "correct horse battery 42", "roles": []string{"viewer"}})
	if st != 201 {
		t.Errorf("create user: %d %v", st, o["_raw"])
	}
	st, o = via("POST", "/backups/full", map[string]any{})
	allowed("full backup", st, o)
	st, o = via("PUT", "/config/components/amf/draft/file", map[string]any{"path": "amf.yaml", "content": "x: 1\n"})
	allowed("Advanced config write", st, o)

	// The owner account: refused, with its own code, in every way.
	_, accts := e.do("GET", "/api/v1/service-accounts", "", nil, h)
	var id string
	var list []map[string]any
	_ = json.Unmarshal([]byte(accts["_raw"].(string)), &list)
	for _, m := range list {
		if m["name"] == "easymanager-owner" {
			id = fmt.Sprint(uint64(m["id"].(float64)))
		}
	}
	if id == "" {
		t.Fatalf("owner account not listed: %v", accts["_raw"])
	}
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"POST", "/service-accounts/" + id + "/tokens", map[string]any{"name": "x"}},
		{"PATCH", "/service-accounts/" + id, map[string]any{"disabled": true}},
		{"PATCH", "/service-accounts/" + id, map[string]any{"roles": []string{"viewer"}}},
		{"DELETE", "/service-accounts/" + id, nil},
	} {
		if st, o = via(c.method, c.path, c.body); st != 403 || pcode(o) != "owner.sso_session" {
			t.Errorf("%s %s: %d %v", c.method, c.path, st, o["_raw"])
		}
	}
	// Other service accounts stay manageable; a local admin gets the usual answer for the owner account.
	if st, o = via("POST", "/service-accounts", map[string]any{"name": "ci", "roles": []string{"viewer"}}); st != 201 {
		t.Errorf("other service account: %d %v", st, o["_raw"])
	}
	if st, o = e.call("DELETE", "/service-accounts/"+id, e.admin, nil); st != 409 || pcode(o) != "managed_by_easymanager" {
		t.Errorf("local admin on the owner account: %d %v", st, o["_raw"])
	}
}
