package backup

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// This file holds what keeps secrets out of a mock restore: every secret
// value is replaced by «secret xxxxxxxx», the start of an HMAC-SHA256 of
// the value under a key made for the stage and held only in memory (never
// a plain hash: a short password's plain hash can be brute-forced). A
// changed secret shows as changed, an unchanged one as equal, and nothing
// about either value leaves the host.

func newMaskKey() []byte {
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		panic(err)
	}
	return k
}

// masker replaces secrets for one stage and notes that it did.
type masker struct {
	key  []byte
	used bool
}

// mask is the stand-in for a secret value.
func (m *masker) mask(v string) string {
	if v == "" {
		return ""
	}
	m.used = true
	h := hmac.New(sha256.New, m.key)
	h.Write([]byte(v))
	return "«secret " + hex.EncodeToString(h.Sum(nil))[:8] + "»"
}

// secretWords are parts of a field or column name that mark a secret.
var secretWords = []string{"password", "passwd", "passphrase", "secret", "token", "hash", "psk", "private", "credential",
	"ciphertext", "apikey", "api_key", "privkey", "auth_key", "authkey", "opc", "sealed", "totp", "csrf", "kek", "salt", "nonce"}

// secretExact are short names that are secrets only as a whole.
var secretExact = map[string]bool{"k": true, "op": true, "opc": true, "key": true, "pass": true, "pw": true, "pin": true}

// secretName reports whether a field, column or setting name holds a secret.
func secretName(name string) bool {
	n := strings.ToLower(strings.Trim(name, `"' `))
	if n == "" || strings.Contains(n, "public") || strings.HasSuffix(n, "_pub") || strings.HasSuffix(n, "pubkey") || strings.HasSuffix(n, "_fp") ||
		strings.HasSuffix(n, "fingerprint") {
		return false
	}
	if secretExact[n] {
		return true
	}
	for _, w := range secretWords {
		if strings.Contains(n, w) {
			return true
		}
	}
	return strings.HasSuffix(n, "_key") || strings.HasSuffix(n, "-key")
}

// bindRe matches BIND's statements ending in a semicolon: secret "..."; and the like.
var bindRe = regexp.MustCompile(`^(\s*)([A-Za-z][A-Za-z0-9_-]*)(\s+)("[^"]*"|[^\s;{}"]+)(\s*;.*)$`)

var assignRe = regexp.MustCompile(`^(\s*(?:-\s+)?)(["']?[A-Za-z0-9_.\-]+["']?)(\s*[:=]\s*)(.*?)(\s*)$`)

// pathLike values are file names, which show as they are (a setting
// "key: /etc/open5gs/tls/amf.key" names a key; it is not one).
func pathLike(v string) bool {
	v = strings.Trim(v, `"' `)
	return strings.HasPrefix(v, "/") || strings.HasPrefix(v, "./") || strings.HasPrefix(v, "file:")
}

// maskText hides the values of secret-named assignments in configuration
// text (yaml, ini, shell, conf) and replaces PEM blocks.
func (m *masker) maskText(s string) string {
	if strings.Contains(s, "-----BEGIN ") {
		s = m.maskPEM(s)
	}
	lines := strings.Split(s, "\n")
	for i, ln := range lines {
		if strings.HasPrefix(strings.TrimSpace(ln), "#") {
			continue
		}
		if bm := bindRe.FindStringSubmatch(ln); bm != nil && secretName(bm[2]) && !pathLike(bm[4]) && !strings.HasPrefix(bm[4], "«secret ") {
			lines[i] = bm[1] + bm[2] + bm[3] + `"` + m.mask(strings.Trim(bm[4], `"`)) + `"` + bm[5]
			continue
		}
		sm := assignRe.FindStringSubmatch(ln)
		if sm == nil || !secretName(sm[2]) {
			continue
		}
		val := sm[4]
		if val == "" || pathLike(val) || strings.HasPrefix(val, "«secret ") || strings.HasPrefix(val, "|") || strings.HasPrefix(val, ">") ||
			val == "true" || val == "false" || val == "null" || val == "~" {
			continue
		}
		lines[i] = sm[1] + sm[2] + sm[3] + m.mask(strings.Trim(val, `"',`)) + sm[5]
	}
	return strings.Join(lines, "\n")
}

// maskPEM replaces the PEM blocks in s: a certificate by its subject, names,
// expiry and public-key pin, a private key by its type and a keyed
// fingerprint.
func (m *masker) maskPEM(s string) string {
	var out strings.Builder
	rest := []byte(s)
	for {
		b, after := pem.Decode(rest)
		if b == nil {
			// Not (or no longer) a block: keep the text, but never a
			// block that failed to decode (it may still be a key).
			out.WriteString(m.maskBrokenPEM(string(rest)))
			break
		}
		start := strings.Index(string(rest), "-----BEGIN ")
		if start > 0 {
			out.WriteString(string(rest[:start]))
		}
		out.WriteString(m.describePEM(b))
		rest = after
		if len(rest) == 0 {
			break
		}
		out.WriteString("\n")
	}
	return out.String()
}

// maskBrokenPEM hides the body of a PEM block that did not decode.
func (m *masker) maskBrokenPEM(s string) string {
	for {
		i := strings.Index(s, "-----BEGIN ")
		if i < 0 {
			return s
		}
		endMark := strings.Index(s[i:], "-----END ")
		if endMark < 0 {
			return s[:i] + "# (an unreadable PEM block: " + m.mask(s[i:]) + ")"
		}
		tail := strings.Index(s[i+endMark+9:], "-----")
		stop := len(s)
		if tail >= 0 {
			stop = i + endMark + 9 + tail + 5
		}
		s = s[:i] + "# (an unreadable PEM block: " + m.mask(s[i:stop]) + ")" + s[stop:]
	}
}

func (m *masker) describePEM(b *pem.Block) string {
	if b.Type == "CERTIFICATE" {
		if c, err := x509.ParseCertificate(b.Bytes); err == nil {
			var sans []string
			sans = append(sans, c.DNSNames...)
			for _, ip := range c.IPAddresses {
				sans = append(sans, ip.String())
			}
			sans = append(sans, c.EmailAddresses...)
			sort.Strings(sans)
			spki := sha256.Sum256(c.RawSubjectPublicKeyInfo)
			return fmt.Sprintf("# certificate\n#   subject: %s\n#   issuer: %s\n#   sans: %s\n#   not after: %s\n#   spki sha256: %s",
				c.Subject, c.Issuer, strings.Join(sans, ", "), c.NotAfter.UTC().Format("2006-01-02 15:04:05 UTC"), hex.EncodeToString(spki[:]))
		}
	}
	if strings.Contains(b.Type, "PRIVATE KEY") || strings.Contains(b.Type, "PARAMETERS") {
		return "# " + strings.ToLower(b.Type) + ": " + m.mask(string(b.Bytes))
	}
	if strings.Contains(b.Type, "PUBLIC KEY") {
		h := sha256.Sum256(b.Bytes)
		return "# " + strings.ToLower(b.Type) + " sha256: " + hex.EncodeToString(h[:])
	}
	return "# " + strings.ToLower(b.Type) + ": " + m.mask(string(b.Bytes))
}

// maskJSON masks the values of secret-named keys anywhere in a JSON
// document and returns it indented, keys sorted. ok is false when s is not
// a JSON object or array.
func (m *masker) maskJSON(s string) (string, bool) {
	t := strings.TrimSpace(s)
	if len(t) < 2 || (t[0] != '{' && t[0] != '[') {
		return s, false
	}
	var v any
	if err := json.Unmarshal([]byte(t), &v); err != nil {
		return s, false
	}
	v = m.walkJSON("", v)
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return s, false
	}
	return string(b), true
}

func (m *masker) walkJSON(name string, v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			x[k] = m.walkJSON(k, e)
		}
		return x
	case []any:
		for i, e := range x {
			x[i] = m.walkJSON(name, e)
		}
		return x
	case string:
		if secretName(name) && x != "" && !pathLike(x) {
			return m.mask(x)
		}
		if strings.Contains(x, "-----BEGIN ") {
			return m.maskPEM(x)
		}
		return x
	case float64, bool, nil:
		return v
	}
	return v
}

// textLanguage is the Monaco language of a file.
func textLanguage(p string) string {
	base := path.Base(p)
	switch strings.ToLower(path.Ext(base)) {
	case ".yaml", ".yml":
		return "yaml"
	case ".json":
		return "json"
	case ".sql":
		return "sql"
	case ".xml":
		return "xml"
	case ".sh":
		return "shell"
	case ".conf", ".ini", ".cnf", ".service", ".cfg", ".timer", ".sources", ".repo":
		return "ini"
	}
	if base == "mongod.conf" || base == "grafana.ini" {
		return map[string]string{"mongod.conf": "yaml", "grafana.ini": "ini"}[base]
	}
	if strings.HasPrefix(p, "/etc/default/") {
		return "shell"
	}
	return "text"
}

// binaryText reports whether b is not text to show.
func binaryText(b []byte) bool {
	n := min(len(b), 8192)
	for _, c := range b[:n] {
		if c == 0 {
			return true
		}
	}
	return !utf8.Valid(b[:n]) && !utf8.Valid(b)
}
