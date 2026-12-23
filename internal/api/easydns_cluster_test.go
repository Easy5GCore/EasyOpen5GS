package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyCore-HA/hactl"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/cluster"
	"github.com/Easy5GCore/EasyOpen5GS/internal/easydns"
	"github.com/Easy5GCore/EasyOpen5GS/internal/link"
	"github.com/Easy5GCore/EasyOpen5GS/internal/ownerclaim"
)

// stubEasyDNSCore is a single core for the EasyDNS service's Prefill.
type stubEasyDNSCore struct{}

func (stubEasyDNSCore) Self(context.Context) (easydns.CoreSelf, error) {
	return easydns.CoreSelf{InstanceID: "core-1", Name: "core", Version: "test"}, nil
}
func (stubEasyDNSCore) Facts(context.Context) (easydns.CoreFacts, error) {
	return easydns.CoreFacts{Zones: []string{"5gc.mnc001.mcc001.3gppnetwork.org"}, UpstreamRID: "192.0.2.1"}, nil
}

func clusterRig(t *testing.T, withEasyDNS bool) (*linkDNSRig, *Server) {
	t.Helper()
	r := newLinkDNSRig(t)
	s := &Server{api: r.api, d: Deps{Link: r.svc, Log: slog.New(slog.DiscardHandler),
		HA: hactl.Control{NodePath: filepath.Join(t.TempDir(), "node.yaml"), StatusPath: filepath.Join(t.TempDir(), "status.json")}}}
	if withEasyDNS {
		s.d.EasyDNS = easydns.New(easydns.Deps{Store: &easydns.MemStore{}, Core: stubEasyDNSCore{}})
	}
	s.registerEasyDNS()
	s.registerCluster()
	return r, s
}

func viewer() *auth.Principal {
	return &auth.Principal{UserID: 2, Username: "viewer", Permissions: map[auth.Permission]bool{auth.PermHARead: true, auth.PermEasyDNSRead: true}}
}

func admin() *auth.Principal {
	pm := map[auth.Permission]bool{}
	for _, p := range auth.AllPermissions {
		pm[p.Name] = true
	}
	return &auth.Principal{UserID: 1, Username: "admin", Permissions: pm}
}

// The cluster always lists the four pairs in order; a single core is one
// node, role single; no EasyIMS link, no ePDG and no EasyDNS: absent.
func TestHAClusterFourPairs(t *testing.T) {
	r, _ := clusterRig(t, true)
	r.as(viewer())
	resp := r.api.Get("/ha/cluster")
	if resp.Code != http.StatusOK {
		t.Fatalf("GET /ha/cluster: %d %s", resp.Code, resp.Body)
	}
	var m cluster.Model
	if err := json.Unmarshal(resp.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m.SchemaID != cluster.Schema || len(m.Pairs) != 4 {
		t.Fatalf("model %+v", m)
	}
	for i, k := range cluster.Kinds {
		if m.Pairs[i].Kind != k {
			t.Fatalf("pair %d is %s, want %s", i, m.Pairs[i].Kind, k)
		}
	}
	c := m.Pairs[0]
	if c.Paired || c.State != "ok" || len(c.Nodes) != 1 || c.Nodes[0].Role != "single" || c.Nodes[0].ID != "a" || c.Active != "a" {
		t.Errorf("core %+v", c)
	}
	if m.Pairs[1].State != "absent" || m.Pairs[3].State != "absent" {
		t.Errorf("ims %+v dns %+v", m.Pairs[1], m.Pairs[3])
	}
	// No ePDG address in a core plan and no ePDG nodes set: absent.
	if m.Pairs[2].State != "absent" {
		t.Errorf("epdg %+v", m.Pairs[2])
	}
	// An EasyDNS linked by hand (not owned): unknown, from the link.
	r.pair(t, link.PeerEasyDNS, "dns.example.net", "192.0.2.53")
	resp = r.api.Get("/ha/cluster")
	_ = json.Unmarshal(resp.Body.Bytes(), &m)
	if d := m.Pairs[3]; d.State != "unknown" || d.Source != "link" || d.Name != "dns.example.net" {
		t.Errorf("linked EasyDNS %+v", d)
	}
	// A user without ha.read is refused.
	r.as(&auth.Principal{UserID: 3, Username: "nobody", Permissions: map[auth.Permission]bool{}})
	if resp := r.api.Get("/ha/cluster"); resp.Code != http.StatusForbidden {
		t.Errorf("without ha.read: %d", resp.Code)
	}
}

// The ePDG pair from its nodes' public role: node a answers (active, its
// peer b standby, which is not asked). No node answering: unknown.
func TestHAClusterEPDGPoll(t *testing.T) {
	r, s := clusterRig(t, false)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/ha/role" {
			http.NotFound(w, req)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"product": "epdg", "version": "0.2.1", "paired": true, "healthy": true,
			"floating": []string{"192.0.2.50/32", "192.0.2.80/32"}, "updated": time.Now().UTC(),
			"node": "a", "hostname": "epdg-a", "role": "active", "management": "127.0.0.1", "transit": "198.51.100.60", "loopback": "192.0.2.60", "link": "192.0.2.160",
			"peer": map[string]any{"node": "b", "hostname": "epdg-b", "role": "standby", "management": "192.0.2.255", "transit": "198.51.100.61",
				"loopback": "192.0.2.61", "link": "192.0.2.161", "lost": false, "silent_seconds": 0.4},
			"health": map[string]any{"link_up": true, "heartbeat_up": true, "last_pulse": time.Now().UTC()}})
	}))
	defer srv.Close()
	ap := netip.MustParseAddrPort(strings.TrimPrefix(srv.URL, "http://"))
	epdgPolls = epdgCache{}
	p := s.clusterEPDGFrom(context.Background(), ClusterEPDGSettings{Nodes: []string{ap.String()}})
	if !p.Paired || p.State != "ok" || p.Active != "a" || p.Source != "poll" || len(p.Nodes) != 2 || p.Name != "epdg-a" {
		t.Fatalf("epdg %+v", p)
	}
	a, b := p.Nodes[0], p.Nodes[1]
	if a.Answering == nil || !*a.Answering || a.Loopback != "192.0.2.60" || a.Link != "192.0.2.160" || b.Role != "standby" || b.Answering != nil || b.LastHeard == nil {
		t.Errorf("nodes %+v %+v", a, b)
	}
	if len(p.Floating) != 2 || p.Floating[0].Holder != "a" || p.Health == nil || p.Health.LastPulse == nil {
		t.Errorf("floating %+v health %+v", p.Floating, p.Health)
	}
	if p.Health == nil || p.Health.LinkUp == nil || !*p.Health.LinkUp || p.Health.HeartbeatUp == nil || !*p.Health.HeartbeatUp {
		t.Errorf("the ha0 link and heartbeat from the role's health: %+v", p.Health)
	}
	// None answers.
	srv.Close()
	epdgPolls = epdgCache{}
	p = s.clusterEPDGFrom(context.Background(), ClusterEPDGSettings{Nodes: []string{ap.String()}})
	if p.State != "unknown" || len(p.Nodes) != 1 || p.Nodes[0].Answering == nil || *p.Nodes[0].Answering {
		t.Errorf("no answer %+v", p)
	}
	// The settings: an address or address:port, each once.
	r.as(admin())
	if resp := r.api.Put("/ha/cluster/epdg", map[string]any{"nodes": []string{"not-an-address"}}); resp.Code != http.StatusUnprocessableEntity {
		t.Errorf("bad node: %d %s", resp.Code, resp.Body)
	}
	if resp := r.api.Put("/ha/cluster/epdg", map[string]any{"nodes": []string{"192.0.2.60", "192.0.2.60"}}); resp.Code != http.StatusUnprocessableEntity {
		t.Errorf("twice: %d %s", resp.Code, resp.Body)
	}
	r.as(viewer())
	if resp := r.api.Put("/ha/cluster/epdg", map[string]any{"nodes": []string{"192.0.2.60"}}); resp.Code != http.StatusForbidden {
		t.Errorf("viewer: %d", resp.Code)
	}
}

// The EasyDNS endpoints: the codes are parsed only; a viewer reads the
// status but cannot adopt.
func TestEasyDNSEndpoints(t *testing.T) {
	r, _ := clusterRig(t, true)
	o, err := ownerclaim.NewOffer(netip.MustParseAddrPort("198.51.100.30:443"), ownerclaim.Fingerprint([]byte("easydns a")), time.Now(), 0)
	if err != nil {
		t.Fatal(err)
	}
	r.as(admin())
	resp := r.api.Post("/easydns/codes/inspect", map[string]any{"codes": map[string]string{"a": o.Code(), "b": "edns-owner1:nope"}})
	if resp.Code != http.StatusOK {
		t.Fatalf("inspect: %d %s", resp.Code, resp.Body)
	}
	var ib EasyDNSInspectBody
	_ = json.Unmarshal(resp.Body.Bytes(), &ib)
	if len(ib.Codes) != 2 || !ib.Codes[0].Valid || ib.Codes[0].Address != "198.51.100.30" || ib.Codes[0].Port != 443 || ib.Codes[1].Valid || ib.Prefill.Zone == "" {
		t.Fatalf("inspect body %+v", ib)
	}
	if strings.Contains(resp.Body.String(), o.Code()) {
		t.Fatal("the inspect answer echoes the code")
	}
	r.as(viewer())
	resp = r.api.Get("/easydns")
	var st easydns.Status
	if resp.Code != http.StatusOK || json.Unmarshal(resp.Body.Bytes(), &st) != nil || st.State != "none" || st.Adopted {
		t.Fatalf("status: %d %s", resp.Code, resp.Body)
	}
	codes := map[string]any{"codes": map[string]string{}}
	for path, body := range map[string]any{"/easydns/adopt": codes, "/easydns/retry": codes, "/easydns/codes/inspect": codes,
		"/easydns/release": map[string]any{}, "/easydns/switchover": nil} {
		var resp *httptest.ResponseRecorder
		if body == nil {
			resp = r.api.Post(path)
		} else {
			resp = r.api.Post(path, body)
		}
		if resp.Code != http.StatusForbidden {
			t.Errorf("viewer %s: %d", path, resp.Code)
		}
	}
	r.as(admin())
	if resp := r.api.Post("/easydns/retry", map[string]any{}); resp.Code != http.StatusNotFound || problemCode(resp.Body.Bytes()) != "easydns.not_adopted" {
		t.Errorf("retry without adoption: %d %s", resp.Code, resp.Body)
	}
	if resp := r.api.Post("/easydns/switchover", map[string]any{}); resp.Code != http.StatusNotFound {
		t.Errorf("switchover without adoption: %d %s", resp.Code, resp.Body)
	}
}

// Without the service the EasyDNS endpoints answer 503.
func TestEasyDNSUnavailable(t *testing.T) {
	r, _ := clusterRig(t, false)
	r.as(viewer())
	if resp := r.api.Get("/easydns"); resp.Code != http.StatusServiceUnavailable || problemCode(resp.Body.Bytes()) != "easydns.unavailable" {
		t.Errorf("GET /easydns: %d %s", resp.Code, resp.Body)
	}
}
