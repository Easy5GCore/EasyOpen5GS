package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Easy5GCore/EasyCore-HA/hactl"

	"github.com/Easy5GCore/EasyOpen5GS/internal/haendpoint"
	"github.com/Easy5GCore/EasyOpen5GS/internal/link"
	"github.com/Easy5GCore/EasyOpen5GS/internal/tlsutil"
)

func endpointFixture(t *testing.T, listen string, paired bool) (*Endpoints, []byte) {
	t.Helper()
	dir := t.TempDir()
	c := hactl.Control{NodePath: filepath.Join(dir, "node.yaml"), StatusPath: filepath.Join(dir, "status.json")}
	if paired {
		if err := os.WriteFile(c.NodePath, []byte(haNodeYAML), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cert, keyPath := filepath.Join(dir, "tls", "cert.pem"), filepath.Join(dir, "tls", "key.pem")
	if _, err := tlsutil.EnsureSelfSigned(cert, keyPath, []net.IP{net.ParseIP("192.0.2.10")}); err != nil {
		t.Fatal(err)
	}
	st, err := tlsutil.NewStore(cert, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	key := haendpoint.DeriveKey([]byte("0123456789abcdef0123456789abcdef"))
	e := NewEndpoints(listen, st, c, nil)
	e.Key = func(context.Context) ([]byte, error) { return key, nil }
	return e, key
}

func TestEndpointsOwn(t *testing.T) {
	for listen, want := range map[string]string{
		"0.0.0.0:8443":    "https://192.0.2.10:8443", // the management address
		":8443":           "https://192.0.2.10:8443",
		"192.0.2.10:9443": "https://192.0.2.10:9443",
	} {
		e, key := endpointFixture(t, listen, true)
		r, err := e.Own(context.Background())
		if err != nil {
			t.Fatalf("%s: %v", listen, err)
		}
		if r.Node != "a" || r.Hostname != "core-a" || r.URL != want || r.CAPEM == "" {
			t.Errorf("%s: %+v", listen, r)
		}
		if err := haendpoint.Verify(key, r); err != nil {
			t.Errorf("%s: %v", listen, err)
		}
	}
	e, _ := endpointFixture(t, "0.0.0.0:8443", false)
	if _, err := e.Own(context.Background()); err != errEndpointNotPaired {
		t.Errorf("single node: %v", err)
	}
	if v := e.Nodes(context.Background(), nil); v != nil {
		t.Errorf("single node nodes: %v", v)
	}
}

func TestEndpointsNodes(t *testing.T) {
	e, key := endpointFixture(t, "0.0.0.0:8443", true)
	if base, node, ok := e.peerBase(context.Background()); !ok || base != "https://192.0.2.11:8443" || node != "b" {
		t.Fatalf("peer base %q %q %v", base, node, ok)
	}
	own, _ := e.Own(context.Background())
	peer, _ := haendpoint.Sign(key, haendpoint.Record{Node: "b", Hostname: "core-b", URL: "https://192.0.2.11:8443", CAPEM: own.CAPEM})
	e.Peer.Fetch = func(context.Context, string, string, []byte) (haendpoint.Record, error) { return peer, nil }
	pv := pairView(e.HA)
	pv.Role, pv.PeerRole = "active", "standby"
	// Before the peer's record is read: only this node.
	if n := e.Nodes(context.Background(), pv); len(n) != 1 || n[0].Node != "a" || n[0].Role != "active" {
		t.Fatalf("before the poll: %+v", n)
	}
	if err := e.Peer.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	n := e.Nodes(context.Background(), pv)
	if len(n) != 2 || n[1].Node != "b" || n[1].URL != "https://192.0.2.11:8443" || n[1].Role != "standby" {
		t.Fatalf("nodes %+v", n)
	}
	// Into the manifest: node a first; roles are not content.
	m := link.BuildCoreManifest(link.ManifestInput{APINodes: []link.CoreAPINode{n[1], n[0]}})
	if len(m.APINodes) != 2 || m.APINodes[0].Node != "a" {
		t.Fatalf("manifest api_nodes %+v", m.APINodes)
	}
	h := link.ContentHash(m)
	m.APINodes[0].Role, m.APINodes[1].Role = "standby", "active"
	if link.ContentHash(m) != h {
		t.Error("a switchover changed the content hash")
	}
}

func TestStandbyServesEndpoint(t *testing.T) {
	e, key := endpointFixture(t, "0.0.0.0:8443", true)
	s := NewServer(Deps{HA: e.HA, Endpoints: e})
	rec := httptest.NewRecorder()
	s.StandbyHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/ha/endpoint", nil))
	var r haendpoint.Record
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &r) != nil || haendpoint.Verify(key, r) != nil {
		t.Fatalf("standby: %d %s", rec.Code, rec.Body)
	}
	// Other link paths still answer 503 ha.standby.
	rec = httptest.NewRecorder()
	s.StandbyHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/link/manifest", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("link manifest on the standby: %d", rec.Code)
	}
	single, _ := endpointFixture(t, "0.0.0.0:8443", false)
	rec = httptest.NewRecorder()
	NewServer(Deps{HA: single.HA, Endpoints: single}).StandbyHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/ha/endpoint", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("single node: %d", rec.Code)
	}
}
