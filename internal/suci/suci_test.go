package suci

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TS 33.501 Annex C.4.3 / C.4.4 test data: home network private and public keys.
const (
	vecAPriv = "c53c22208b61860b06c62e5406a7b330c2b577aa5558981510d128247d38bd1d"
	vecAPub  = "5a8d38864820197c3394b92613b20b91633cbd897119273bf8e4a6f4eec0a650"
	vecBPriv = "f1ab1074477ebcc7f554ea1c5fc368b1616730155e0041ac447d6301975fecda"
	vecBPub  = "0472da71976234ce833a6907425867b82e074d44ef907dfb4b3e21c1c2256ebcd15a7ded52fcbb097a4ed250e036c7b9c8c7004c4eedc4f068cd7bf8d3f900e3b4"
)

func pemDER(t *testing.T, b []byte) (string, []byte) {
	t.Helper()
	blk, _ := pem.Decode(b)
	if blk == nil {
		t.Fatal("no PEM block")
	}
	return blk.Type, blk.Bytes
}

func TestOpen5GSFileFormat(t *testing.T) {
	for _, tc := range []struct {
		s      Scheme
		typ    string
		size   int
		header string
	}{
		{ProfileA, "PRIVATE KEY", 48, "302e020100300506032b656e04220420"},
		{ProfileB, "EC PRIVATE KEY", 121, "30770201010420"},
	} {
		for range 20 { // different scalars, leading zero bytes included over enough runs
			k, err := Generate(tc.s, nil)
			if err != nil {
				t.Fatal(err)
			}
			file, err := k.MarshalOpen5GS()
			if err != nil {
				t.Fatal(err)
			}
			typ, der := pemDER(t, file)
			if typ != tc.typ || len(der) != tc.size || hex.EncodeToString(der[:len(tc.header)/2]) != tc.header {
				t.Fatalf("%s: type %q size %d header %x", tc.s, typ, len(der), der[:8])
			}
			back, err := ParseOpen5GS(tc.s, file)
			if err != nil {
				t.Fatalf("%s: round trip: %v", tc.s, err)
			}
			if !back.Equal(k) || !back.Public().Equal(k.Public()) {
				t.Fatalf("%s: round trip changed the key", tc.s)
			}
			// The scheme of the other profile can't load it.
			other := ProfileA
			if tc.s == ProfileA {
				other = ProfileB
			}
			if _, err := ParseOpen5GS(other, file); err == nil {
				t.Fatalf("%s file loaded as %s", tc.s, other)
			}
		}
	}
}

func TestOpen5GSLeadingZeroScalar(t *testing.T) {
	// A scalar with a leading zero byte must still be 32 bytes in the file
	// (Open5GS checks the exact size).
	raw := make([]byte, 32)
	raw[5] = 1
	raw[31] = 7
	for _, s := range []Scheme{ProfileA, ProfileB} {
		k, err := fromRaw(s, raw)
		if err != nil {
			t.Fatal(err)
		}
		file, err := k.MarshalOpen5GS()
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		if _, err := ParseOpen5GS(s, file); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

func TestParseOpen5GSRejects(t *testing.T) {
	k, _ := Generate(ProfileB, nil)
	ek, _ := ecdsa.ParseRawPrivateKey(elliptic.P256(), k.key.Bytes())
	p8, _ := x509.MarshalPKCS8PrivateKey(ek) // P-256 in PKCS#8: Open5GS wants SEC 1
	for name, data := range map[string][]byte{
		"empty":           nil,
		"pkcs8 for B":     pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: p8}),
		"short sec1":      pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: make([]byte, 89)}),
		"wrong header B":  pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: make([]byte, 121)}),
		"wrong header A":  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: make([]byte, 48)}),
		"public key only": pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: make([]byte, 44)}),
	} {
		s := ProfileB
		if strings.HasSuffix(name, " A") {
			s = ProfileA
		}
		if _, err := ParseOpen5GS(s, data); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestTestVectors(t *testing.T) {
	a, err := ParseImport(ProfileA, vecAPriv)
	if err == nil {
		t.Fatal("the 3GPP profile A test key must be refused on import")
	}
	ra, _ := hex.DecodeString(vecAPriv)
	ka, err := fromRaw(ProfileA, ra)
	if err != nil {
		t.Fatal(err)
	}
	if ka.Public().Hex() != vecAPub {
		t.Fatalf("profile A public %s", ka.Public().Hex())
	}
	_ = a
	rb, _ := hex.DecodeString(vecBPriv)
	kb, err := fromRaw(ProfileB, rb)
	if err != nil {
		t.Fatal(err)
	}
	if kb.Public().UncompressedHex() != vecBPub {
		t.Fatalf("profile B public %s", kb.Public().UncompressedHex())
	}
	if kb.Public().Hex() != "02"+vecBPub[2:66] {
		t.Fatalf("profile B compressed %s", kb.Public().Hex())
	}
	if _, ok := PublishedKey(kb.Public()); !ok {
		t.Fatal("the 3GPP profile B test key is not on the published list")
	}
}

func TestPublicHexRoundTrip(t *testing.T) {
	for _, s := range []Scheme{ProfileA, ProfileB} {
		k, _ := Generate(s, nil)
		p := k.Public()
		if s == ProfileA && (len(p.Hex()) != 64 || p.UncompressedHex() != "") {
			t.Fatalf("A hex %q", p.Hex())
		}
		if s == ProfileB && (len(p.Hex()) != 66 || len(p.UncompressedHex()) != 130 || (p.Hex()[:2] != "02" && p.Hex()[:2] != "03")) {
			t.Fatalf("B hex %q", p.Hex())
		}
		for _, h := range []string{p.Hex(), p.UncompressedHex()} {
			if h == "" {
				continue
			}
			q, err := ParsePublicHex(s, h)
			if err != nil || !q.Equal(p) {
				t.Fatalf("%s: %q: %v", s, h, err)
			}
		}
		if !strings.Contains(p.PEM(), "BEGIN PUBLIC KEY") {
			t.Fatalf("%s: PEM %q", s, p.PEM())
		}
		if len(p.Fingerprint()) != 16 {
			t.Fatal("fingerprint")
		}
	}
	for _, bad := range []struct {
		s Scheme
		h string
	}{{ProfileA, "zz"}, {ProfileA, strings.Repeat("00", 31)}, {ProfileB, strings.Repeat("00", 33)}, {ProfileB, "05" + strings.Repeat("11", 32)}, {Null, "00"}} {
		if _, err := ParsePublicHex(bad.s, bad.h); err == nil {
			t.Errorf("%s %q accepted", bad.s, bad.h)
		}
	}
}

func TestParseImport(t *testing.T) {
	ka, _ := Generate(ProfileA, nil)
	kb, _ := Generate(ProfileB, nil)
	fileA, _ := ka.MarshalOpen5GS()
	fileB, _ := kb.MarshalOpen5GS()
	ekb, _ := ecdsa.ParseRawPrivateKey(elliptic.P256(), kb.key.Bytes())
	p8b, _ := x509.MarshalPKCS8PrivateKey(ekb)
	pemP8B := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: p8b}))
	params := "-----BEGIN EC PARAMETERS-----\nBggqhkjOPQMBBw==\n-----END EC PARAMETERS-----\n"

	ok := []struct {
		name string
		s    Scheme
		in   string
		want *PrivateKey
	}{
		{"A pem", ProfileA, string(fileA), ka},
		{"A pem, scheme from the key", Null, string(fileA), ka},
		{"B sec1", ProfileB, string(fileB), kb},
		{"B sec1 with parameters", Null, params + string(fileB), kb},
		{"B pkcs8", ProfileB, pemP8B, kb},
		{"A hex", ProfileA, hex.EncodeToString(ka.key.Bytes()), ka},
		{"B hex upper with colons", ProfileB, strings.ToUpper(strings.Join(splitN(hex.EncodeToString(kb.key.Bytes()), 2), ":")), kb},
		{"indented", ProfileA, "  \n" + string(fileA) + "\n\n", ka},
	}
	for _, tc := range ok {
		k, err := ParseImport(tc.s, tc.in)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if !k.Equal(tc.want) {
			t.Errorf("%s: other key", tc.name)
		}
	}

	rk, _ := rsa.GenerateKey(rand.Reader, 1024)
	rsaP8, _ := x509.MarshalPKCS8PrivateKey(rk)
	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	sec384, _ := x509.MarshalECPrivateKey(p384)
	pubA := ka.Public().PEM()
	bad := []struct {
		name string
		s    Scheme
		in   string
	}{
		{"empty", ProfileA, " "},
		{"A pem as B", ProfileB, string(fileA)},
		{"B pem as A", ProfileA, string(fileB)},
		{"hex without scheme", Null, hex.EncodeToString(ka.key.Bytes())},
		{"short hex", ProfileA, "abcd"},
		{"not hex", ProfileA, "hello"},
		{"rsa", Null, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: rsaP8}))},
		{"p384", Null, string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: sec384}))},
		{"public key", Null, pubA},
		{"encrypted", Null, "-----BEGIN ENCRYPTED PRIVATE KEY-----\nAAAA\n-----END ENCRYPTED PRIVATE KEY-----\n"},
		{"3gpp test key B", ProfileB, vecBPriv},
		{"bad scheme", Scheme(3), string(fileA)},
	}
	for _, tc := range bad {
		if _, err := ParseImport(tc.s, tc.in); err == nil {
			t.Errorf("%s: accepted", tc.name)
		}
	}
}

func splitN(s string, n int) []string {
	var out []string
	for len(s) > n {
		out = append(out, s[:n])
		s = s[n:]
	}
	return append(out, s)
}

func TestFilePathAndIDs(t *testing.T) {
	if got := FilePath(1, ProfileA); got != "/etc/open5gs/hnet/eo5gs-hnet-1-x25519.key" {
		t.Fatal(got)
	}
	if got := FilePath(254, ProfileB); got != "/etc/open5gs/hnet/eo5gs-hnet-254-secp256r1.key" {
		t.Fatal(got)
	}
	for _, id := range []int{0, 255, -1} {
		if ValidID(id) || FilePath(id, ProfileA) != "" {
			t.Fatalf("id %d accepted", id)
		}
	}
	if FilePath(3, Null) != "" {
		t.Fatal("null scheme has a file")
	}
	// Never the name of a packaged sample key.
	for _, s := range []Scheme{ProfileA, ProfileB} {
		for id := MinID; id <= 6; id++ {
			b := filepath.Base(FilePath(id, s))
			if strings.HasPrefix(b, "curve25519-") || strings.HasPrefix(b, "secp256r1-") {
				t.Fatalf("%s collides with the package's names", b)
			}
		}
	}
}

func TestCalcInfoPySimVector(t *testing.T) {
	// pySim's EF_SUCI_Calc_Info encode/decode test vector.
	ci := CalcInfo{
		ProtSchemeIDList: []ProtScheme{{0, 1, 1}, {1, 0, 0}},
		HnetPubkeyList: []HnetPubkey{
			{10, "4e858c4d49d1343e6181284c47ca721730c98742cb7c6182d2e8126e08088d36"},
			{11, "d1bc365f4997d17ce4374e72181431cbfeba9e1b98d7618f79d48561b144672a"},
		},
	}
	got, err := ci.Hex()
	if err != nil {
		t.Fatal(err)
	}
	want := strings.ToLower("A00401010000A14A80010A81204E858C4D49D1343E6181284C47CA721730C98742CB7C6182D2E8126E08088D3680010B8120D1BC365F4997D17CE4374E72181431CBFEBA9E1B98D7618F79D48561B144672A")
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestNewCalcInfo(t *testing.T) {
	kb, _ := Generate(ProfileB, nil)
	ka, _ := Generate(ProfileA, nil)
	ci := NewCalcInfo([]KeyRef{{ID: 4, Key: kb.Public()}, {ID: 3, Key: ka.Public()}})
	b, _ := json.Marshal(ci)
	var back map[string][]map[string]any
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	ps := back["prot_scheme_id_list"]
	if len(ps) != 3 || ps[0]["identifier"] != 2.0 || ps[0]["key_index"] != 1.0 || ps[1]["identifier"] != 1.0 ||
		ps[1]["key_index"] != 2.0 || ps[2]["identifier"] != 0.0 || ps[2]["key_index"] != 0.0 || ps[2]["priority"] != 2.0 {
		t.Fatalf("schemes %v", ps)
	}
	hk := back["hnet_pubkey_list"]
	if len(hk) != 2 || hk[0]["hnet_pubkey_identifier"] != 4.0 || hk[0]["hnet_pubkey"] != kb.Public().Hex() || hk[1]["hnet_pubkey_identifier"] != 3.0 {
		t.Fatalf("keys %v", hk)
	}
	h, err := ci.Hex()
	if err != nil || !strings.HasPrefix(h, "a006020101020000a1") {
		t.Fatalf("hex %s %v", h, err)
	}
	// Empty: only the null scheme.
	if e := NewCalcInfo(nil); len(e.ProtSchemeIDList) != 1 || len(e.HnetPubkeyList) != 0 {
		t.Fatalf("empty %+v", e)
	}
	u := NewUERANSIM(4, kb.Public())
	if u.ProtectionScheme != 2 || u.HomeNetworkPublicKeyID != 4 || len(u.HomeNetworkPublicKey) != 66 || u.RoutingIndicator != "0000" {
		t.Fatalf("ueransim %+v", u)
	}
}

// TestOpenSSLInterop checks keys both ways against the openssl the
// Open5GS docs and installers use (skipped without openssl).
func TestOpenSSLInterop(t *testing.T) {
	bin, err := exec.LookPath("openssl")
	if err != nil {
		t.Skip("no openssl")
	}
	dir := t.TempDir()
	gen := map[Scheme][]string{
		ProfileA: {"genpkey", "-algorithm", "X25519"},
		ProfileB: {"ecparam", "-name", "prime256v1", "-genkey"},
	}
	for s, args := range gen {
		out := filepath.Join(dir, s.Letter()+".pem")
		if b, err := exec.Command(bin, append(args, "-out", out)...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", s, err, b)
		}
		data, _ := os.ReadFile(out)
		k, err := ParseOpen5GS(s, data)
		if err != nil {
			t.Fatalf("openssl %s key: %v", s, err)
		}
		// Ours, read back by openssl: same public key.
		file, _ := k.MarshalOpen5GS()
		ours := filepath.Join(dir, s.Letter()+"-ours.pem")
		if err := os.WriteFile(ours, file, 0o600); err != nil {
			t.Fatal(err)
		}
		pub, err := exec.Command(bin, "pkey", "-in", ours, "-pubout", "-outform", "DER").Output()
		if err != nil {
			t.Fatalf("openssl can't read our %s key: %v", s, err)
		}
		want := k.Public().raw
		if !bytes.HasSuffix(pub, want) {
			t.Fatalf("%s: openssl public key differs", s)
		}
	}
	_ = ecdh.X25519
}

// TestInstallerRemovesSampleKeys runs the installer's remove_hnet_samples
// (packaging/open5gs/hnet-samples.sh) on a copy of /etc/open5gs: the six
// sample key files of the Open5GS sources and packages (rebuilt byte for
// byte from their published private scalars) are the keys this package
// refuses, and they go unless a configuration names one; eo5gs-* files and
// other keys stay; a second run and a missing directory do nothing.
func TestInstallerRemovesSampleKeys(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	samples := map[string]string{
		"curve25519-1": "10c9c67e861a5625a1db8f684123896d9b3506199d3df1968e07b6c8448bb147",
		"secp256r1-2":  "74a9f918471f56f3befda5c51d738a3f94f5a52d4bc9db9799f5225fbccdde41",
		"curve25519-3": "500ad968c242307c4d4ec2397c1d20a5612868cf6be489bb239539b8df5bd84c",
		"secp256r1-4":  "0199bec38053460c1e104adf785190630f900dd779fab96f984f403eaa9dfe60",
		"curve25519-5": "787caec605f28b5b9f26fc6dcae10f50005790bd881b634e560963793993476d",
		"secp256r1-6":  "6dd52925e1ff758ad07cc290dd4381e52317b4d22e0014c8c9ff5861ecc6b677",
	}
	root := t.TempDir()
	hnet, conf := filepath.Join(root, "hnet"), root
	if err := os.Mkdir(hnet, 0o750); err != nil {
		t.Fatal(err)
	}
	var first []byte
	for name, h := range samples {
		s := ProfileA
		if strings.HasPrefix(name, "secp256r1") {
			s = ProfileB
		}
		k, err := fromRaw(s, mustHex(h))
		if err != nil {
			t.Fatal(err)
		}
		if pub, ok := PublishedKey(k.Public()); !ok || !strings.HasSuffix(pub, "sample key "+name+".key") {
			t.Fatalf("%s is not a refused sample key: %q", name, pub)
		}
		file, err := k.MarshalOpen5GS()
		if err != nil {
			t.Fatal(err)
		}
		if s == ProfileB { // openssl ecparam -genkey writes the curve first
			file = append(pem.EncodeToMemory(&pem.Block{Type: "EC PARAMETERS", Bytes: mustHex("06082a8648ce3d030107")}), file...)
		}
		if _, err := ParseOpen5GS(s, file); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(hnet, name+".key"), file, 0o640); err != nil {
			t.Fatal(err)
		}
		if name == "curve25519-1" {
			first = file
		}
	}
	own, _ := Generate(ProfileA, rand.Reader)
	ownFile, _ := own.MarshalOpen5GS()
	for name, b := range map[string][]byte{
		"eo5gs-hnet-1-x25519.key": first, // ours, whatever it holds
		"operator.key":            ownFile,
	} {
		if err := os.WriteFile(filepath.Join(hnet, name), b, 0o640); err != nil {
			t.Fatal(err)
		}
	}
	// The packages' udm.yaml still names one: it stays.
	udm := "udm:\n  hnet:\n    - id: 2\n      scheme: 2\n      key: /etc/open5gs/hnet/secp256r1-2.key\n"
	if err := os.WriteFile(filepath.Join(conf, "udm.yaml"), []byte(udm), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(dir string) string {
		t.Helper()
		out, err := exec.Command(bash, "-c", `set -euo pipefail; . "$1"; remove_hnet_samples "$2" "$3"`, "test",
			"../../packaging/open5gs/hnet-samples.sh", dir, conf).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return string(out)
	}
	if out := run(hnet); strings.Count(out, "removed") != 5 || strings.Count(out, "kept") != 1 {
		t.Errorf("first run: %s", out)
	}
	ents, _ := os.ReadDir(hnet)
	var left []string
	for _, e := range ents {
		left = append(left, e.Name())
	}
	if want := "eo5gs-hnet-1-x25519.key operator.key secp256r1-2.key"; strings.Join(left, " ") != want {
		t.Errorf("left %v, want %s", left, want)
	}
	if out := run(hnet); strings.Contains(out, "removed") {
		t.Errorf("second run: %s", out)
	}
	if out := run(filepath.Join(root, "missing")); out != "" {
		t.Errorf("missing directory: %s", out)
	}
}
