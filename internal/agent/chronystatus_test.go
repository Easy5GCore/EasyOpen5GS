package agent

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
)

func TestParseChronyStatus(t *testing.T) {
	ss := parseSourceStats("192.0.2.1,22,8,11629,0.010,0.023,0.001714173,0.000089710\nbad\n")
	if len(ss) != 1 || ss[0].Address != "192.0.2.1" || ss[0].Samples != 22 || ss[0].Offset != 0.001714173 {
		t.Errorf("sourcestats: %+v", ss)
	}
	// Two BBUs polling, one only seen over NTS-KE; "-" where chronyc knows nothing.
	ntp := "192.0.2.10,12,0,6,-,23,0,0,-,-\n192.0.2.11,3,1,4,4,5,0,0,-,-\n198.51.100.7,0,0,-,-,-,0,0,-,-\n"
	ke := "198.51.100.7,0,0,-,-,-,2,0,-,40\n"
	cl := parseClients(ntp, ke)
	if len(cl) != 3 || cl[0].Address != "192.0.2.10" || cl[0].NTP != 12 || cl[0].Interval == nil || *cl[0].Interval != 6 ||
		cl[0].LastNTP == nil || *cl[0].LastNTP != 23 {
		t.Fatalf("clients: %+v", cl)
	}
	if cl[1].Dropped != 1 || cl[2].NTSKE != 2 || cl[2].LastNTP != nil || cl[2].Interval != nil {
		t.Errorf("clients: %+v %+v", cl[1], cl[2])
	}
	st := parseServerStats("1598,8,19,0,0,3,0,189,43,44,120,0,1537,1590,43,0,0\n")
	if st == nil || st.NTPReceived != 1598 || st.NTSKEAccepted != 3 || st.InterleavedNTP != 43 {
		t.Errorf("serverstats: %+v", st)
	}
}

func testPair(t *testing.T, names []string, ips []net.IP, notAfter time.Time) (string, string) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "ntp"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: notAfter, DNSNames: names, IPAddresses: ips, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := x509.MarshalPKCS8PrivateKey(key)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}))
}

func TestCheckNTSPair(t *testing.T) {
	cert, key := testPair(t, []string{"ntp.example.net"}, []net.IP{net.ParseIP("192.0.2.18")}, time.Now().Add(24*time.Hour))
	other, otherKey := testPair(t, nil, []net.IP{net.ParseIP("192.0.2.18")}, time.Now().Add(24*time.Hour))
	expired, expKey := testPair(t, []string{"ntp.example.net"}, nil, time.Now().Add(-time.Minute))
	noSAN, noSANKey := testPair(t, nil, nil, time.Now().Add(24*time.Hour))
	if err := checkNTSPair(agentapi.NTSCertRequest{Name: "core", Cert: cert, Key: key}); err != nil {
		t.Errorf("good pair: %v", err)
	}
	for name, req := range map[string]agentapi.NTSCertRequest{
		"bad name":      {Name: "../x", Cert: cert, Key: key},
		"mismatch":      {Name: "core", Cert: cert, Key: otherKey},
		"expired":       {Name: "core", Cert: expired, Key: expKey},
		"no names":      {Name: "core", Cert: noSAN, Key: noSANKey},
		"extra text":    {Name: "core", Cert: cert + "\ninclude /etc/shadow\n", Key: key},
		"not PEM":       {Name: "core", Cert: "hello", Key: key},
		"key elsewhere": {Name: "core", Cert: other, Key: key},
	} {
		if err := checkNTSPair(req); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// The refusals say what is wrong in words, never in ASN.1 terms.
	for name, c := range map[string]struct {
		req  agentapi.NTSCertRequest
		want string
	}{
		"bad key":  {agentapi.NTSCertRequest{Name: "core", Cert: cert, Key: "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"}, "can't be read"},
		"mismatch": {agentapi.NTSCertRequest{Name: "core", Cert: cert, Key: otherKey}, "not the certificate's"},
		"not PEM":  {agentapi.NTSCertRequest{Name: "core", Cert: "hello", Key: key}, "not PEM"},
		"no key":   {agentapi.NTSCertRequest{Name: "core", Cert: cert, Key: "hello"}, "not PEM"},
	} {
		err := checkNTSPair(c.req)
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "asn1") {
			t.Errorf("%s: %v (want %q)", name, err, c.want)
		}
	}
}

func TestNTSCertInfo(t *testing.T) {
	dir := t.TempDir()
	old := ntsDir
	ntsDir = dir
	defer func() { ntsDir = old }()
	cert, key := testPair(t, []string{"ntp.example.net"}, []net.IP{net.ParseIP("192.0.2.18")}, time.Now().Add(24*time.Hour))
	_ = os.WriteFile(filepath.Join(dir, "core.crt"), []byte(cert), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "core.key"), []byte(key), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "README"), []byte("x"), 0o644)
	list, err := ntsCerts()
	if err != nil || len(list) != 1 || !list[0].KeyOK || list[0].DNSNames[0] != "ntp.example.net" || list[0].IPs[0] != "192.0.2.18" {
		t.Fatalf("%v %+v", err, list)
	}
}

// A write of a chrony configuration file: new lines are checked, lines
// already there (a hand edit) are left alone.
func TestCheckChronyContent(t *testing.T) {
	cur := "confdir /etc/chrony/conf.d\ndriftfile /tmp/hand-edited\n"
	if err := checkChronyContent("chrony.conf", cur+"makestep 1 3\n", cur); err != nil {
		t.Errorf("hand edit kept, valid line added: %v", err)
	}
	for _, c := range []struct{ rel, content string }{
		{"chrony.conf", cur + "include /etc/shadow\n"},
		{"conf.d/x.conf", "keyfile /root/keys\n"},
		{"conf.d/x.conf", "frobnicate\n"},
		{"sources.d/x.sources", "server 192.0.2.1 iburst\nallow\n"},
		{"conf.d/x.conf", "ntsserverkey /etc/chrony/nts/missing-name.key\n"},
	} {
		if err := checkChronyContent(c.rel, c.content, cur); err == nil || !strings.Contains(err.Error(), c.rel) {
			t.Errorf("%s %q: %v", c.rel, c.content, err)
		}
	}
}
