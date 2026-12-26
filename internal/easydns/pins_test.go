package easydns

import (
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/tlsutil"
)

func pinServer(t *testing.T) (*tlsutil.Store, *httptest.Server, Endpoint) {
	t.Helper()
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "c.pem"), filepath.Join(dir, "k.pem")
	if _, err := tlsutil.EnsureSelfSigned(cert, key, nil); err != nil {
		t.Fatal(err)
	}
	st, err := tlsutil.NewStore(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Issue([]string{"dns.example"}, []net.IP{net.ParseIP("127.0.0.1")}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	srv.Listener = tls.NewListener(srv.Listener, &tls.Config{GetCertificate: st.GetCertificate, MinVersion: tls.VersionTLS12})
	srv.Start()
	t.Cleanup(srv.Close)
	info, _ := st.Info()
	host, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	p, _ := strconv.Atoi(port)
	return st, srv, Endpoint{Node: "a", Address: host, Port: p, Fingerprint: info.Fingerprint}
}

func get(t *testing.T, ep Endpoint) error {
	t.Helper()
	hc, err := PinnedDialer(ep, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	hc.Transport.(*http.Transport).DisableKeepAlives = true
	resp, err := hc.Get("https://" + net.JoinHostPort(ep.Address, itoa(ep.Port)) + "/")
	if err == nil {
		resp.Body.Close()
	}
	return err
}

func itoa(n int) string { return strconv.Itoa(n) }

// The pin migrates from the certificate fingerprint to the key on the first
// connection, then a forced renewal (same key, new certificate) keeps the
// connection; a pin that never migrated does not survive it.
func TestPinnedDialerMigratesAndSurvivesRenewal(t *testing.T) {
	st, _, ep := pinServer(t)
	learned := make(chan tlsutil.Pin, 4)
	f := func(_ string, p tlsutil.Pin) { learned <- p }
	pinSink.Store(&f)
	t.Cleanup(func() { pinSink.Store(nil) })

	legacy := ep // the fingerprint of the owner code only
	if err := get(t, ep); err != nil {
		t.Fatal(err)
	}
	var p tlsutil.Pin
	select {
	case p = <-learned:
	case <-time.After(2 * time.Second):
		t.Fatal("the SPKI was not learned")
	}
	if p.SPKI == "" {
		t.Fatalf("%+v", p)
	}
	if ok, err := st.Renew(); !ok || err != nil {
		t.Fatal(ok, err)
	}
	migrated := ep
	migrated.Pin = &p
	if err := get(t, migrated); err != nil {
		t.Fatal("the migrated pin broke on the renewal:", err)
	}
	if err := get(t, legacy); err == nil {
		t.Fatal("a pin that never saw the key survived a renewal")
	}
}

// A staged key is accepted next to the old one and promoted when served; the
// old key is refused afterwards.
func TestPinnedDialerStageActivate(t *testing.T) {
	st, _, ep := pinServer(t)
	info, _ := st.Info()
	old := tlsutil.Pin{Fingerprint: info.Fingerprint, SPKI: info.SPKI}
	staged, err := st.StageIssue(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	withNext := old
	withNext.SetNext(staged.SPKI, staged.Fingerprint, time.Now())
	ep.Pin = &withNext
	if err := get(t, ep); err != nil {
		t.Fatal("the old key was refused while only staged:", err)
	}
	// Activation waits for the owner's ack, unless forced.
	if _, _, err := st.Activate(staged.SPKI, false, []string{"owner"}); err == nil {
		t.Fatal("activated without the ack")
	}
	if _, err := st.Ack(staged.SPKI, "owner"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Activate(staged.SPKI, false, []string{"owner"}); err != nil {
		t.Fatal(err)
	}
	if err := get(t, ep); err != nil {
		t.Fatal("the next key was refused after the switch:", err)
	}
	// The pin that has not heard of the next key refuses the new one.
	ep.Pin = &old
	if err := get(t, ep); err == nil {
		t.Fatal("a pin without the next key accepted the new key")
	}
}
