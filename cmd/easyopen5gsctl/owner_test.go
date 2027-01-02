package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Easy5GCore/EasyCore-HA/ownerclaim"
	"github.com/Easy5GCore/EasyOpen5GS/internal/appconfig"
	"github.com/Easy5GCore/EasyOpen5GS/internal/secrets"
	"github.com/Easy5GCore/EasyOpen5GS/internal/testdb"
	"github.com/Easy5GCore/EasyOpen5GS/internal/tlsutil"
)

func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }

func TestOwnerCodeJSON(t *testing.T) {
	d := testdb.New(t)
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if _, err := tlsutil.EnsureSelfSigned(cert, key, []net.IP{net.IPv4(192, 0, 2, 10)}); err != nil {
		t.Fatal(err)
	}
	kek, err := secrets.GenerateKEK()
	if err != nil {
		t.Fatal(err)
	}
	kekFile := filepath.Join(dir, "kek")
	if err := os.WriteFile(kekFile, []byte(kek), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := appconfig.Defaults()
	cfg.HTTP.Listen = "192.0.2.10:8443"
	cfg.HTTP.TLSCert, cfg.HTTP.TLSKey = cert, key
	cfg.Secrets.KEKFile = kekFile

	var out bytes.Buffer
	if err := ownerCmd(context.Background(), cfg, d, []string{"code", "--json"}, &out); err != nil {
		t.Fatal(err)
	}
	var got codeJSON
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("not JSON: %q", out.String())
	}
	c, err := ownerclaim.EasyOpen5GS.ParseCode(got.Code)
	if err != nil {
		t.Fatal(err)
	}
	if c.Address.String() != "192.0.2.10:8443" || c.Fingerprint != got.Fingerprint || got.Address != "192.0.2.10:8443" || got.Expires.IsZero() {
		t.Fatalf("code %+v, reply %+v", c, got)
	}
	// --address names another address; the plain form prints the code.
	out.Reset()
	if err := ownerCmd(context.Background(), cfg, d, []string{"code", "--address", "192.0.2.77"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "eo5gs-owner1:") {
		t.Fatalf("plain output: %q", out.String())
	}
	for _, bad := range [][]string{nil, {"nope"}, {"code", "--x"}, {"code", "--address", "no"}} {
		if err := ownerCmd(context.Background(), cfg, d, bad, &out); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
