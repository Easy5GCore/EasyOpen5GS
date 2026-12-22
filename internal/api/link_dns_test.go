package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/link"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
	"github.com/Easy5GCore/EasyOpen5GS/internal/provision"
)

// linkDNSCore is a deployed L3 core (documentation addresses).
type linkDNSCore struct {
	mu      sync.Mutex
	applied core.Site
}

func linkDNSHost() core.HostFacts {
	return core.HostFacts{Interfaces: []core.HostIf{{Name: "ens18", Kind: "ethernet", Addresses: []string{"198.51.100.20/24"}, Up: true}},
		DefaultInterface: "ens18", MgmtAddress: "198.51.100.20"}
}

func newLinkDNSCore() *linkDNSCore {
	h := linkDNSHost()
	s := core.Defaults(h)
	s.Identity.MCC, s.Identity.MNC = "001", "01"
	s.Network.Mode = core.ModeL3
	s.Network.L3.TransitAddress = "192.0.2.20/24"
	s.Network.L3.Block = "203.0.113.0/27"
	s.DNNs = []core.DNN{{Name: "internet", Subnet: "10.45.0.0/24", DNS: []string{"198.51.100.53"}, MTU: 1400, NAT: true}}
	core.Resolve(&s, h)
	return &linkDNSCore{applied: s}
}

func (f *linkDNSCore) Plans(context.Context) (*provision.Plans, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.applied.Clone()
	return &provision.Plans{Draft: a.Clone(), Applied: &a, Deployed: true}, nil
}
func (f *linkDNSCore) HostFacts(context.Context) (core.HostFacts, error) { return linkDNSHost(), nil }
func (f *linkDNSCore) PlanSite(context.Context, core.Site, network.Admin) (*provision.Preview, error) {
	return &provision.Preview{}, nil
}
func (f *linkDNSCore) DeploySite(context.Context, provision.SiteDeploy) (uint64, error) {
	return 0, nil
}
func (f *linkDNSCore) RebaseDraftIMS(context.Context, core.Site) (string, string, error) {
	return "not_needed", "", nil
}
func (f *linkDNSCore) RestartMobility(context.Context, uint64, string) (uint64, error) { return 0, nil }
func (f *linkDNSCore) JobVersion(context.Context, uint64) uint64                       { return 0 }
func (f *linkDNSCore) Running() uint64                                                 { return 0 }
func (f *linkDNSCore) NetworkPending(context.Context) (bool, error)                    { return false, nil }

// linkDNSPrincipals keeps service accounts and tokens in memory.
type linkDNSPrincipals struct {
	mu   sync.Mutex
	next uint64
	accs []auth.ServiceAccount
}

func (p *linkDNSPrincipals) CreateServiceAccount(_ context.Context, name, desc string, roles []string) (uint64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.next++
	p.accs = append(p.accs, auth.ServiceAccount{ID: p.next, Name: name, Description: desc, Roles: roles})
	return p.next, nil
}
func (p *linkDNSPrincipals) ServiceAccounts(context.Context) ([]auth.ServiceAccount, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]auth.ServiceAccount{}, p.accs...), nil
}
func (p *linkDNSPrincipals) CreateToken(_ context.Context, _ uint64, _ string, _ auth.TokenOptions) (*auth.CreatedToken, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.next++
	pfx := fmt.Sprintf("%08x", p.next)
	return &auth.CreatedToken{ID: p.next, Token: "eo5g_" + pfx + "_secret", Prefix: pfx}, nil
}
func (p *linkDNSPrincipals) RevokeAPIToken(context.Context, uint64, uint64) error    { return nil }
func (p *linkDNSPrincipals) SetTokenSources(context.Context, uint64, []string) error { return nil }
func (p *linkDNSPrincipals) SetTokenExpiry(context.Context, uint64, time.Time) error { return nil }
func (p *linkDNSPrincipals) DisableServiceAccount(context.Context, uint64) error     { return nil }
func (p *linkDNSPrincipals) EnableServiceAccount(context.Context, uint64) error      { return nil }

func linkDNSCA(t *testing.T) []byte {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"}, NotBefore: time.Now(),
		NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

type linkDNSRig struct {
	api  humatest.TestAPI
	svc  *link.Service
	core *linkDNSCore
	mu   sync.Mutex
	who  *auth.Principal
}

func (r *linkDNSRig) as(p *auth.Principal) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.who = p
}

func newLinkDNSRig(t *testing.T) *linkDNSRig {
	t.Helper()
	// The server's prefixes keep the link's and the core's type names apart.
	cfg := huma.DefaultConfig("test", "1")
	cfg.Components.Schemas = huma.NewMapRegistry("#/components/schemas/", func(t reflect.Type, hint string) string {
		name := huma.DefaultSchemaNamer(t, hint)
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
			t = t.Elem()
		}
		switch {
		case strings.HasSuffix(t.PkgPath(), "/internal/link") && !strings.HasPrefix(name, "Link"):
			return "Link" + name
		case strings.HasSuffix(t.PkgPath(), "/internal/core") || strings.HasSuffix(t.PkgPath(), "/internal/provision"):
			return "Core" + name
		}
		return name
	})
	_, api := humatest.New(t, cfg)
	r := &linkDNSRig{api: api, core: newLinkDNSCore()}
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		r.mu.Lock()
		p := r.who
		r.mu.Unlock()
		if p != nil {
			ctx = huma.WithValue(ctx, principalKey, p)
		}
		next(ctx)
	})
	ca := linkDNSCA(t)
	r.svc = link.New(link.Deps{Store: link.NewMemStore(), Core: r.core, Principals: &linkDNSPrincipals{}, Version: "test",
		CAPEM: func() ([]byte, error) { return ca, nil }, DNSPoll: time.Hour})
	s := &Server{api: api, d: Deps{Link: r.svc, Log: slog.New(slog.DiscardHandler)}}
	s.registerLink()
	s.registerDevices()
	return r
}

// pair pairs a peer of kind and returns its principal as the API sees it.
func (r *linkDNSRig) pair(t *testing.T, kind, name, src string, perms ...auth.Permission) *auth.Principal {
	t.Helper()
	ctx := context.Background()
	mint, err := r.svc.Mint(ctx, link.MintRequest{PeerKind: kind}, "core.example.net:8443", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Pair(ctx, link.PairRequest{Code: mint.Code, Peer: link.Peer{Kind: kind, InstanceID: name, Name: name, LinkAPI: []int{1}}}, src); err != nil {
		t.Fatal(err)
	}
	l, err := r.svc.ActiveLink(ctx, kind)
	if err != nil {
		t.Fatal(err)
	}
	pm := map[auth.Permission]bool{}
	for _, p := range perms {
		pm[p] = true
	}
	return &auth.Principal{UserID: l.PrincipalID, Username: "link:" + name, Kind: auth.KindService, Via: "token", Permissions: pm}
}

func problemCode(body []byte) string {
	var p struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(body, &p)
	return p.Code
}

// The EasyDNS link's token calls hello, heartbeat, status, token rotate,
// unpair, manifest and dns; every EasyIMS operation answers 403
// link.scope_missing. The EasyIMS link's token can't read the DNS manifest.
func TestLinkDNSPrincipalScope(t *testing.T) {
	r := newLinkDNSRig(t)
	ims := r.pair(t, link.PeerEasyIMS, "ims.example.net", "192.0.2.10", auth.PermLinkPeer, auth.PermSubscribersRead,
		auth.PermSubscribersIMSAccess, auth.PermCoreRestartMobility)
	dns := r.pair(t, link.PeerEasyDNS, "dns.example.net", "192.0.2.53", auth.PermLinkPeer, auth.PermDNSRead)
	manifest, err := os.ReadFile("../link/testdata/ims-manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var imsManifest map[string]any
	_ = json.Unmarshal(manifest, &imsManifest)

	r.as(dns)
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/link/dns", nil},
		{http.MethodGet, "/link/manifest", nil},
		{http.MethodGet, "/link/status", nil},
		{http.MethodPost, "/link/heartbeat", map[string]any{"sent_at": time.Now().UTC().Format(time.RFC3339)}},
		{http.MethodPost, "/link/token/rotate", nil},
	} {
		resp := r.api.Do(c.method, c.path, bodyArgs(c.body)...)
		if resp.Code != http.StatusOK {
			t.Errorf("easydns %s %s: %d %s", c.method, c.path, resp.Code, resp.Body)
		}
		if c.path == "/link/status" && !strings.Contains(resp.Body.String(), `"peer_kind":"easydns"`) {
			t.Errorf("easydns status: %s", resp.Body)
		}
	}
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/link/ims", nil},
		{http.MethodPut, "/link/ims", imsManifest},
		{http.MethodPost, "/link/ims/preview", imsManifest},
		{http.MethodPost, "/link/ims/apply", map[string]any{"expect": ""}},
		{http.MethodGet, "/link/changes", nil},
		{http.MethodGet, "/link/changes/lc_01JFX3Q7KM", nil},
		{http.MethodPost, "/link/checks/run", nil},
		{http.MethodGet, "/link/subscribers", nil},
		{http.MethodGet, "/link/ue-lookup?ip=10.45.0.2", nil},
		{http.MethodPost, "/link/subscribers/keys", map[string]any{"imsis": []string{"001010000000001"}}},
		{http.MethodPost, "/link/subscribers/ims-access", map[string]any{"imsis": []string{"001010000000001"}}},
		{http.MethodPost, "/link/core/restart-mobility", map[string]any{"acknowledge_impact": "disruptive"}},
		{http.MethodPost, "/link/devices", map[string]any{"devices": []any{}}},
	} {
		resp := r.api.Do(c.method, c.path, bodyArgs(c.body)...)
		if resp.Code != http.StatusForbidden || problemCode(resp.Body.Bytes()) != "link.scope_missing" {
			t.Errorf("easydns %s %s: %d %s", c.method, c.path, resp.Code, resp.Body)
		}
	}
	// Core-admin operations need link.manage, which no link holds.
	if resp := r.api.Post("/link/pairing-codes", map[string]any{}); resp.Code != http.StatusForbidden {
		t.Errorf("easydns mints a pairing code: %d", resp.Code)
	}

	r.as(ims)
	if resp := r.api.Get("/link/dns"); resp.Code != http.StatusForbidden || problemCode(resp.Body.Bytes()) != "link.scope_missing" {
		t.Errorf("easyims GET /link/dns: %d %s", resp.Code, resp.Body)
	}
	if resp := r.api.Get("/link/status"); resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), `"peer_kind":"easyims"`) {
		t.Errorf("easyims status: %d %s", resp.Code, resp.Body)
	}

	// The core's administrator sees each link on its own.
	r.as(&auth.Principal{UserID: 1, Username: "admin", Via: "session",
		Permissions: map[auth.Permission]bool{auth.PermConfigRead: true, auth.PermLinkManage: true}})
	for kind, peer := range map[string]string{"": "ims.example.net", "?kind=easyims": "ims.example.net", "?kind=easydns": "dns.example.net"} {
		resp := r.api.Get("/link" + kind)
		if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), `"name":"`+peer+`"`) {
			t.Errorf("GET /link%s: %d %s", kind, resp.Code, resp.Body)
		}
	}
	if resp := r.api.Get("/link/status?kind=easydns"); resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), `"dns_revision":`) {
		t.Errorf("GET /link/status?kind=easydns: %d %s", resp.Code, resp.Body)
	}

	// EasyDNS unlinks itself; its token then gets 401, EasyIMS's still works.
	r.as(dns)
	if resp := r.api.Post("/link/unpair", map[string]any{"mode": "detach"}); resp.Code != http.StatusOK {
		t.Fatalf("easydns unpair: %d %s", resp.Code, resp.Body)
	}
	if resp := r.api.Get("/link/dns"); resp.Code != http.StatusUnauthorized || problemCode(resp.Body.Bytes()) != "link.token_revoked" {
		t.Errorf("unlinked easydns: %d %s", resp.Code, resp.Body)
	}
	r.as(ims)
	if resp := r.api.Get("/link/manifest"); resp.Code != http.StatusOK {
		t.Errorf("easyims after the easydns unlink: %d", resp.Code)
	}
}

func bodyArgs(b any) []any {
	if b == nil {
		return nil
	}
	return []any{b}
}

// GET /link/dns: If-None-Match answers 304; wait=N long-polls until the
// revision changes (a deployment wakes it).
func TestLinkDNSETagAndLongPoll(t *testing.T) {
	r := newLinkDNSRig(t)
	r.as(&auth.Principal{UserID: 1, Username: "viewer", Via: "session", Permissions: map[auth.Permission]bool{auth.PermConfigRead: true}})
	first := r.api.Get("/link/dns")
	etag := first.Header().Get("ETag")
	var m link.DNSManifest
	if first.Code != http.StatusOK || etag == "" || json.Unmarshal(first.Body.Bytes(), &m) != nil || !m.Deployed || len(m.Zones) == 0 {
		t.Fatalf("GET /link/dns: %d etag %q %s", first.Code, etag, first.Body)
	}
	if resp := r.api.Get("/link/dns", "If-None-Match: "+etag); resp.Code != http.StatusNotModified || resp.Header().Get("ETag") != etag {
		t.Fatalf("If-None-Match: %d %q", resp.Code, resp.Header().Get("ETag"))
	}
	// Unchanged: the poll ends after wait with 304.
	start := time.Now()
	if resp := r.api.Get("/link/dns?wait=1", "If-None-Match: "+etag); resp.Code != http.StatusNotModified || time.Since(start) < time.Second {
		t.Fatalf("idle long poll: %d after %s", resp.Code, time.Since(start))
	}
	done := make(chan *http.Response, 1)
	go func() {
		resp := r.api.Get("/link/dns?wait=30", "If-None-Match: "+etag)
		done <- resp.Result()
	}()
	time.Sleep(100 * time.Millisecond)
	r.core.mu.Lock()
	r.core.applied.DNS.Records = append(r.core.applied.DNS.Records, core.DNSRecord{Name: "wo.example.net", Address: "192.0.2.60"})
	r.core.mu.Unlock()
	r.svc.CoreChanged()
	select {
	case resp := <-done:
		var m2 link.DNSManifest
		if resp.StatusCode != http.StatusOK || resp.Header.Get("ETag") == etag || json.NewDecoder(resp.Body).Decode(&m2) != nil ||
			m2.Revision != m.Revision+1 {
			t.Fatalf("woken long poll: %d %q rev %d (was %d)", resp.StatusCode, resp.Header.Get("ETag"), m2.Revision, m.Revision)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the long poll didn't wake on the core change")
	}
}

// The core's administrator manages each link through ?kind=: settings and
// unlinking reach only the link of that kind.
func TestLinkKindQuery(t *testing.T) {
	r := newLinkDNSRig(t)
	r.pair(t, link.PeerEasyIMS, "ims.example.net", "192.0.2.10", auth.PermLinkPeer)
	r.pair(t, link.PeerEasyDNS, "dns.example.net", "192.0.2.53", auth.PermLinkPeer, auth.PermDNSRead)
	r.as(&auth.Principal{UserID: 1, Username: "admin", Via: "session",
		Permissions: map[auth.Permission]bool{auth.PermConfigRead: true, auth.PermLinkManage: true}})
	view := func(kind string) link.LinkView {
		t.Helper()
		var v link.LinkView
		resp := r.api.Get("/link?kind=" + kind)
		if resp.Code != http.StatusOK || json.Unmarshal(resp.Body.Bytes(), &v) != nil {
			t.Fatalf("GET /link?kind=%s: %d %s", kind, resp.Code, resp.Body)
		}
		return v
	}
	resp := r.api.Put("/link/settings?kind=easydns", map[string]any{"allowed_sources": []string{"192.0.2.54/32"}})
	if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), `"peer_kind":"easydns"`) {
		t.Fatalf("PUT /link/settings?kind=easydns: %d %s", resp.Code, resp.Body)
	}
	if v := view("easydns"); !slices.Equal(v.AllowedSources, []string{"192.0.2.54/32"}) {
		t.Errorf("easydns sources %v", v.AllowedSources)
	}
	if v := view("easyims"); slices.Contains(v.AllowedSources, "192.0.2.54/32") {
		t.Errorf("easydns sources reached the EasyIMS link: %v", v.AllowedSources)
	}
	if resp := r.api.Put("/link/settings?kind=easydns", map[string]any{"override": true}); resp.Code != http.StatusUnprocessableEntity {
		t.Errorf("override on the EasyDNS link: %d %s", resp.Code, resp.Body)
	}
	if resp := r.api.Delete("/link?kind=easydns"); resp.Code != http.StatusOK {
		t.Fatalf("DELETE /link?kind=easydns: %d %s", resp.Code, resp.Body)
	}
	if v := view("easydns"); v.State != "unlinked" {
		t.Errorf("easydns after unlink: %s", v.State)
	}
	if v := view("easyims"); v.State == "unlinked" || v.Peer == nil || v.Peer.Name != "ims.example.net" {
		t.Errorf("easyims after the easydns unlink: %s", v.State)
	}
	if resp := r.api.Delete("/link?kind=easydns"); resp.Code != http.StatusNotFound || problemCode(resp.Body.Bytes()) != "link.not_linked" {
		t.Errorf("second DELETE /link?kind=easydns: %d %s", resp.Code, resp.Body)
	}
}
