// Package suci handles the 5G home-network keys the UDM uses to de-conceal
// SUCIs (TS 33.501 §6.12, Annex C): it generates ECIES profile A (X25519)
// and profile B (secp256r1) key pairs, writes and reads them in exactly the
// file format Open5GS's UDM loads, validates keys an operator imports, and
// exports the public half in the forms SIM programmers ask for.
//
// The private key never leaves this package except as the PEM file the UDM
// reads (MarshalOpen5GS); everything else works on PublicKey.
//
// The Open5GS loader (lib/crypt/ogs-base64.c, ogs_pem_decode_curve25519_key
// and ogs_pem_decode_secp256r1_key, called from lib/sbi/context.c
// ogs_sbi_context_parse_hnet_config) is strict:
//
//   - profile A: a "PRIVATE KEY" PEM block (PKCS#8) of exactly 48 bytes that
//     starts with 302e020100300506032b656e04220420 (the X25519 OID); the key
//     is the last 32 bytes;
//   - profile B: an "EC PRIVATE KEY" PEM block (SEC 1) of exactly 121 bytes
//     that starts with 30770201010420; the key is the next 32 bytes (the
//     curve OID and the uncompressed public key follow);
//   - key IDs 1 to 254 (OGS_HOME_NETWORK_PKI_VALUE_MIN/MAX); scheme 1 or 2.
//
// Anything else fails when the UDM starts, so ParseOpen5GS applies the same
// checks and the tests round-trip every key through them.
package suci

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Scheme is a SUCI protection scheme identifier (TS 24.501 §9.11.3.4,
// TS 33.501 Annex C).
type Scheme int

const (
	// Null sends the SUPI in clear; it needs no key.
	Null Scheme = 0
	// ProfileA is ECIES with Curve25519 (X25519).
	ProfileA Scheme = 1
	// ProfileB is ECIES with secp256r1 (NIST P-256).
	ProfileB Scheme = 2
)

// Key identifier range Open5GS accepts (the home network public key
// identifier of TS 23.003 §2.2B is 0-255; 0 means no key and Open5GS keeps
// 255 out).
const (
	MinID = 1
	MaxID = 254
)

// Dir is where EasyOpen5GS keeps the UDM's home-network keys.
const Dir = "/etc/open5gs/hnet"

// Valid reports whether s is profile A or B (a key-bearing scheme).
func (s Scheme) Valid() bool { return s == ProfileA || s == ProfileB }

// Letter is "A" or "B" ("" for anything else).
func (s Scheme) Letter() string {
	switch s {
	case ProfileA:
		return "A"
	case ProfileB:
		return "B"
	}
	return ""
}

// Curve names the scheme's curve.
func (s Scheme) Curve() string {
	switch s {
	case ProfileA:
		return "X25519"
	case ProfileB:
		return "secp256r1"
	}
	return ""
}

func (s Scheme) String() string {
	if s.Valid() {
		return fmt.Sprintf("profile %s (%s)", s.Letter(), s.Curve())
	}
	if s == Null {
		return "null scheme"
	}
	return fmt.Sprintf("scheme %d", int(s))
}

func (s Scheme) curve() ecdh.Curve {
	if s == ProfileA {
		return ecdh.X25519()
	}
	return ecdh.P256()
}

// ValidID reports whether id is a key identifier Open5GS accepts.
func ValidID(id int) bool { return id >= MinID && id <= MaxID }

// FilePath is the key file of key id. The names never collide with the
// sample keys the Open5GS packages and sources ship (curve25519-N.key,
// secp256r1-N.key), so a package upgrade can't replace a key of ours.
func FilePath(id int, s Scheme) string {
	if !ValidID(id) || !s.Valid() {
		return ""
	}
	name := "x25519"
	if s == ProfileB {
		name = "secp256r1"
	}
	return fmt.Sprintf("%s/eo5gs-hnet-%d-%s.key", Dir, id, name)
}

// PrivateKey is a home-network private key.
type PrivateKey struct {
	scheme Scheme
	key    *ecdh.PrivateKey
}

// Scheme is the key's protection scheme.
func (k *PrivateKey) Scheme() Scheme { return k.scheme }

// Generate makes a new key pair (rand nil: crypto/rand).
func Generate(s Scheme, r io.Reader) (*PrivateKey, error) {
	if !s.Valid() {
		return nil, fmt.Errorf("scheme %d has no keys: use 1 (profile A) or 2 (profile B)", int(s))
	}
	if r == nil {
		r = rand.Reader
	}
	k, err := s.curve().GenerateKey(r)
	if err != nil {
		return nil, err
	}
	return &PrivateKey{scheme: s, key: k}, nil
}

// fromRaw builds a key from its 32-byte scalar.
func fromRaw(s Scheme, raw []byte) (*PrivateKey, error) {
	if len(raw) != 32 {
		return nil, fmt.Errorf("a %s private key is 32 bytes, got %d", s.Curve(), len(raw))
	}
	k, err := s.curve().NewPrivateKey(raw)
	if err != nil {
		return nil, fmt.Errorf("not a valid %s private key: %w", s.Curve(), err)
	}
	return &PrivateKey{scheme: s, key: k}, nil
}

// Public is the key's public half.
func (k *PrivateKey) Public() PublicKey {
	return PublicKey{scheme: k.scheme, raw: k.key.PublicKey().Bytes()}
}

// Equal reports whether two keys are the same key.
func (k *PrivateKey) Equal(o *PrivateKey) bool {
	return o != nil && k.scheme == o.scheme && k.key.Equal(o.key)
}

// Headers and sizes the Open5GS loader checks (lib/crypt/ogs-base64.c).
var (
	x25519Header    = mustHex("302e020100300506032b656e04220420")
	secp256r1Header = mustHex("30770201010420")
)

const (
	x25519DERLen    = 48
	secp256r1DERLen = 121
	pemTypeA        = "PRIVATE KEY"
	pemTypeB        = "EC PRIVATE KEY"
)

// MarshalOpen5GS is the key file the UDM loads: PKCS#8 for profile A (what
// `openssl genpkey -algorithm X25519` writes), SEC 1 with the uncompressed
// public key for profile B (what `openssl ecparam -genkey` writes).
func (k *PrivateKey) MarshalOpen5GS() ([]byte, error) {
	var (
		der []byte
		err error
		typ string
	)
	switch k.scheme {
	case ProfileA:
		typ = pemTypeA
		der, err = x509.MarshalPKCS8PrivateKey(k.key)
	case ProfileB:
		typ = pemTypeB
		var ek *ecdsa.PrivateKey
		ek, err = ecdsa.ParseRawPrivateKey(elliptic.P256(), k.key.Bytes())
		if err == nil {
			der, err = x509.MarshalECPrivateKey(ek)
		}
	default:
		return nil, errors.New("unknown scheme")
	}
	if err != nil {
		return nil, err
	}
	if err := checkDER(k.scheme, der); err != nil {
		return nil, fmt.Errorf("internal: the encoded key would not load in Open5GS: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), nil
}

// checkDER applies the Open5GS loader's size and header checks.
func checkDER(s Scheme, der []byte) error {
	want, hdr := x25519DERLen, x25519Header
	if s == ProfileB {
		want, hdr = secp256r1DERLen, secp256r1Header
	}
	if len(der) != want {
		return fmt.Errorf("Open5GS needs a %d-byte %s key, this one is %d bytes", want, s.Curve(), len(der))
	}
	if !bytes.HasPrefix(der, hdr) {
		return fmt.Errorf("the key does not start with the header Open5GS expects for %s", s.Curve())
	}
	return nil
}

// ParseOpen5GS reads a key file the way the UDM does: it fails exactly
// where Open5GS would.
func ParseOpen5GS(s Scheme, data []byte) (*PrivateKey, error) {
	if !s.Valid() {
		return nil, fmt.Errorf("scheme %d has no keys", int(s))
	}
	typ := pemTypeA
	if s == ProfileB {
		typ = pemTypeB
	}
	der, ok := findPEM(data, typ)
	if !ok {
		return nil, fmt.Errorf("no %q PEM block", typ)
	}
	if err := checkDER(s, der); err != nil {
		return nil, err
	}
	off := len(x25519Header)
	if s == ProfileB {
		off = len(secp256r1Header)
	}
	return fromRaw(s, der[off:off+32])
}

// findPEM returns the first PEM block of type typ.
func findPEM(data []byte, typ string) ([]byte, bool) {
	rest := data
	for {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			return nil, false
		}
		if b.Type == typ {
			return b.Bytes, true
		}
	}
}

// ParseImport reads a private key an operator pastes: a PEM "PRIVATE KEY"
// (PKCS#8, X25519 or P-256), a PEM "EC PRIVATE KEY" (SEC 1, P-256; an "EC
// PARAMETERS" block before it is fine), or the raw 32-byte scalar in hex
// (then s says the curve). s may be Null for a PEM key: the curve says the
// scheme. A key whose curve doesn't match s is refused, and so are the
// published sample keys (PublishedKey).
func ParseImport(s Scheme, text string) (*PrivateKey, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("paste the private key")
	}
	if s != Null && !s.Valid() {
		return nil, fmt.Errorf("scheme %d has no keys: use 1 (profile A) or 2 (profile B)", int(s))
	}
	var k *PrivateKey
	var err error
	if strings.Contains(text, "-----BEGIN") {
		k, err = parsePEMImport(text)
	} else {
		if s == Null {
			return nil, errors.New("a raw hex key needs its scheme: 1 (profile A, X25519) or 2 (profile B, secp256r1)")
		}
		h := strings.NewReplacer(" ", "", ":", "", "\n", "", "\r", "", "\t", "").Replace(text)
		h = strings.TrimPrefix(strings.TrimPrefix(h, "0x"), "0X")
		raw, herr := hex.DecodeString(h)
		if herr != nil {
			return nil, errors.New("not PEM and not hex: paste a PEM private key or the 32-byte key as 64 hex digits")
		}
		k, err = fromRaw(s, raw)
	}
	if err != nil {
		return nil, err
	}
	if s != Null && k.scheme != s {
		return nil, fmt.Errorf("this is a %s key, not a %s key", k.scheme, s)
	}
	if name, ok := PublishedKey(k.Public()); ok {
		return nil, fmt.Errorf("this is %s: its private key is public, so anyone could de-conceal your SUCIs; generate a key instead", name)
	}
	return k, nil
}

func parsePEMImport(text string) (*PrivateKey, error) {
	rest := []byte(text)
	for {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			return nil, errors.New("no private key in the PEM text (expected PRIVATE KEY or EC PRIVATE KEY)")
		}
		switch b.Type {
		case "EC PARAMETERS", "PUBLIC KEY":
			if b.Type == "PUBLIC KEY" && len(bytes.TrimSpace(rest)) == 0 {
				return nil, errors.New("this is a public key: the UDM needs the private key")
			}
			continue
		case "ENCRYPTED PRIVATE KEY":
			return nil, errors.New("the key is encrypted: export it without a passphrase (openssl pkey -in key.pem -out plain.pem)")
		case pemTypeB:
			ek, err := x509.ParseECPrivateKey(b.Bytes)
			if err != nil {
				return nil, fmt.Errorf("EC PRIVATE KEY: %w", err)
			}
			return fromECDSA(ek)
		case pemTypeA:
			pk, err := x509.ParsePKCS8PrivateKey(b.Bytes)
			if err != nil {
				return nil, fmt.Errorf("PRIVATE KEY: %w", err)
			}
			switch v := pk.(type) {
			case *ecdh.PrivateKey:
				if v.Curve() != ecdh.X25519() {
					return nil, errors.New("only X25519 (profile A) and secp256r1 (profile B) keys can be used")
				}
				return &PrivateKey{scheme: ProfileA, key: v}, nil
			case *ecdsa.PrivateKey:
				return fromECDSA(v)
			default:
				return nil, fmt.Errorf("a %T key can't conceal SUCIs: use X25519 (profile A) or secp256r1 (profile B)", pk)
			}
		default:
			return nil, fmt.Errorf("unexpected PEM block %q", b.Type)
		}
	}
}

func fromECDSA(ek *ecdsa.PrivateKey) (*PrivateKey, error) {
	if ek.Curve != elliptic.P256() {
		return nil, fmt.Errorf("profile B uses secp256r1 (P-256), this key is on %s", ek.Curve.Params().Name)
	}
	k, err := ek.ECDH()
	if err != nil {
		return nil, err
	}
	return &PrivateKey{scheme: ProfileB, key: k}, nil
}

// PublicKey is a home-network public key: 32 bytes for profile A, the
// uncompressed 65-byte point for profile B.
type PublicKey struct {
	scheme Scheme
	raw    []byte
}

// Scheme is the key's protection scheme.
func (p PublicKey) Scheme() Scheme { return p.scheme }

// IsZero reports whether p holds no key.
func (p PublicKey) IsZero() bool { return len(p.raw) == 0 }

// ParsePublicHex reads a public key in hex: 32 bytes for profile A; for
// profile B the compressed (33 bytes, 02/03 prefix) or uncompressed (65
// bytes, 04 prefix) point.
func ParsePublicHex(s Scheme, h string) (PublicKey, error) {
	b, err := hex.DecodeString(strings.TrimSpace(h))
	if err != nil {
		return PublicKey{}, errors.New("the public key is not hex")
	}
	switch s {
	case ProfileA:
		if len(b) != 32 {
			return PublicKey{}, fmt.Errorf("a profile A public key is 32 bytes (64 hex digits), got %d bytes", len(b))
		}
		if _, err := ecdh.X25519().NewPublicKey(b); err != nil {
			return PublicKey{}, err
		}
		return PublicKey{scheme: s, raw: b}, nil
	case ProfileB:
		switch len(b) {
		case 33:
			x, y := elliptic.UnmarshalCompressed(elliptic.P256(), b)
			if x == nil {
				return PublicKey{}, errors.New("not a point on secp256r1")
			}
			u := make([]byte, 65)
			u[0] = 4
			x.FillBytes(u[1:33])
			y.FillBytes(u[33:])
			b = u
		case 65:
		default:
			return PublicKey{}, fmt.Errorf("a profile B public key is 33 bytes compressed or 65 uncompressed, got %d bytes", len(b))
		}
		if _, err := ecdh.P256().NewPublicKey(b); err != nil {
			return PublicKey{}, fmt.Errorf("not a point on secp256r1: %w", err)
		}
		return PublicKey{scheme: s, raw: b}, nil
	}
	return PublicKey{}, fmt.Errorf("scheme %d has no keys", int(s))
}

// Hex is the form SIM programmers and the UE use (lower case): profile A's
// 32 bytes (X25519 has no compressed form); profile B's compressed point
// 02/03‖X (33 bytes), as in TS 33.501 Annex C.3.4.2 and pySim's
// EF.SUCI_Calc_Info.
func (p PublicKey) Hex() string {
	if p.scheme == ProfileB && len(p.raw) == 65 {
		c := make([]byte, 33)
		c[0] = 2 | p.raw[64]&1
		copy(c[1:], p.raw[1:33])
		return hex.EncodeToString(c)
	}
	return hex.EncodeToString(p.raw)
}

// UncompressedHex is profile B's uncompressed point 04‖X‖Y (65 bytes);
// "" for profile A.
func (p PublicKey) UncompressedHex() string {
	if p.scheme != ProfileB {
		return ""
	}
	return hex.EncodeToString(p.raw)
}

// PEM is the public key as a PEM "PUBLIC KEY" block (SubjectPublicKeyInfo).
func (p PublicKey) PEM() string {
	var pub any
	var err error
	switch p.scheme {
	case ProfileA:
		pub, err = ecdh.X25519().NewPublicKey(p.raw)
	case ProfileB:
		pub, err = ecdsa.ParseUncompressedPublicKey(elliptic.P256(), p.raw)
	default:
		return ""
	}
	if err != nil {
		return ""
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return ""
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

// Fingerprint is a short, stable identifier of the key: the first 8 bytes
// of SHA-256 over Hex(), as 16 hex digits.
func (p PublicKey) Fingerprint() string {
	sum := sha256.Sum256([]byte(p.Hex()))
	return hex.EncodeToString(sum[:8])
}

// Equal reports whether p and o are the same key.
func (p PublicKey) Equal(o PublicKey) bool {
	return p.scheme == o.scheme && bytes.Equal(p.raw, o.raw)
}

// published are home-network keys whose private half is public: the six
// sample keys every Open5GS source tree and package ships
// (configs/open5gs/hnet, installed to /etc/open5gs/hnet by
// debian/open5gs-udm.install; EasyCore-gOpen5GS ships the same files) and the
// TS 33.501 Annex C.4 test vectors (UERANSIM's sample ue.yaml uses the
// profile A one). Public keys only, in Hex() form.
var published = map[string]string{
	"e421686f6fb2d70e3fa28d940494095686c3179fef53514667a6ed106b8a7d3d":   "the Open5GS sample key curve25519-1.key",
	"03adefcd1317d1ce8562ec25b91b4800120e1236d6e2661ea4235a84e3c85da244": "the Open5GS sample key secp256r1-2.key",
	"ff51eaebdec695c5edbda70904f76956f413c1bd7f22159e9a7db5d3fac49304":   "the Open5GS sample key curve25519-3.key",
	"027577d300663ed226d0a0ef5b7e693bf8cfe5fff0623333ba94d21410c4a3d64d": "the Open5GS sample key secp256r1-4.key",
	"3daa9ed698c92383ef1d1ecffb4e5b60cce2ee5240c16722e1e689fbc21c4352":   "the Open5GS sample key curve25519-5.key",
	"03354d626c77bba16bb89ba33c3f45e803bf1934ab5d22c260554d270a4fdce6c0": "the Open5GS sample key secp256r1-6.key",
	"5a8d38864820197c3394b92613b20b91633cbd897119273bf8e4a6f4eec0a650":   "the TS 33.501 Annex C.4 profile A test key",
	"0272da71976234ce833a6907425867b82e074d44ef907dfb4b3e21c1c2256ebcd1": "the TS 33.501 Annex C.4 profile B test key",
}

// PublishedKey reports whether p is a key whose private half is public
// (an Open5GS sample key or a 3GPP test vector), and which.
func PublishedKey(p PublicKey) (string, bool) {
	name, ok := published[p.Hex()]
	return name, ok
}

func mustHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}
