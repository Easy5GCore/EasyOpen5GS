package api

import (
	"crypto/sha256"
	"encoding/base64"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/appconfig"
)

// The UI serves at / and behind EasyManager's /p/<node> proxy: index.html
// carries <base href> and window.__EASY__, the CSP allows exactly that
// inline script, and the page may be framed by its own origin only.
func TestIndexCarriesTheBasePathAndEmbedMode(t *testing.T) {
	dir := t.TempDir()
	const idx = `<!doctype html><html><head><meta charset="UTF-8" /><link rel="icon" href="./favicon.svg" /><script type="module" src="./assets/a.js"></script><link rel="modulepreload" href="./assets/r.js"></head><body><div id="root"></div></body></html>`
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(idx), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := appconfig.Defaults()
	cfg.WebDir = dir
	h := New(Deps{Config: cfg, Log: slog.New(slog.DiscardHandler)})

	get := func(path string, hdr map[string]string) (*httptest.ResponseRecorder, string) {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w, w.Body.String()
	}
	scriptRe := regexp.MustCompile(`<script>(window\.__EASY__=[^<]*)</script>`)
	hashOf := func(script string) string {
		sum := sha256.Sum256([]byte(script))
		return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	}

	// Standalone: base "/", embed false.
	w, body := get("/", nil)
	m := scriptRe.FindStringSubmatch(body)
	if w.Code != 200 || strings.Contains(body, "<base") || !strings.Contains(body, `src="/assets/a.js"`) || m == nil || m[1] != `window.__EASY__={"base":"","embed":false};` {
		t.Fatalf("standalone: %d %s", w.Code, body)
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, hashOf(m[1])) || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("csp: %s", csp)
	}
	if w.Header().Get("X-Frame-Options") != "DENY" {
		t.Errorf("X-Frame-Options: %q", w.Header().Get("X-Frame-Options"))
	}

	// Behind the proxy, embedded, on a deep client route.
	w, body = get("/config/amf", map[string]string{"X-Forwarded-Prefix": "/p/core-a", "X-Easy-Embed": "1"})
	m = scriptRe.FindStringSubmatch(body)
	if strings.Contains(body, "<base") || !strings.Contains(body, `src="/p/core-a/assets/a.js"`) || !strings.Contains(body, `href="/p/core-a/favicon.svg"`) || !strings.Contains(body, `href="/p/core-a/assets/r.js"`) || strings.Contains(body, `"./`) || m == nil || m[1] != `window.__EASY__={"base":"/p/core-a","embed":true};` {
		t.Fatalf("embedded: %s", body)
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'self'") || w.Header().Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Errorf("embedded may be framed by its own origin: %s %q", csp, w.Header().Get("X-Frame-Options"))
	}
	if !strings.Contains(w.Header().Get("Content-Security-Policy"), hashOf(m[1])) {
		t.Errorf("csp does not allow the injected script: %s", w.Header().Get("Content-Security-Policy"))
	}

	// A prefix that is not a plain path is ignored (nothing of it reaches the page).
	for _, bad := range []string{"p/core", "//evil.example.com", "/a b", `/x"><script>alert(1)</script>`, "/a/../b/" + strings.Repeat("x", 80), "/"} {
		_, body = get("/", map[string]string{"X-Forwarded-Prefix": bad})
		if !strings.Contains(body, `src="/assets/a.js"`) || strings.Contains(body, "alert(1)") || strings.Contains(body, "evil") {
			t.Errorf("prefix %q reached the page: %s", bad, body)
		}
	}
	// A trailing slash is fine.
	_, body = get("/", map[string]string{"X-Forwarded-Prefix": "/p/ims-b/"})
	if !strings.Contains(body, `src="/p/ims-b/assets/a.js"`) {
		t.Errorf("trailing slash: %s", body)
	}
}

// Behind the proxy prefix a redirect's Location carries the prefix; the
// /sso redirect and the /api/v1/docs redirect are two of them.
func TestRedirectsCarryTheProxyPrefix(t *testing.T) {
	h := New(Deps{Config: appconfig.Defaults(), Log: slog.New(slog.DiscardHandler)})
	for _, tc := range []struct{ prefix, want string }{{"/p/core-a", "/p/core-a/docs/api"}, {"", "/docs/api"}, {"/p/core-a/", "/p/core-a/docs/api"}} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/docs", nil)
		if tc.prefix != "" {
			req.Header.Set("X-Forwarded-Prefix", tc.prefix)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if got := w.Header().Get("Location"); w.Code != http.StatusFound || got != tc.want {
			t.Errorf("prefix %q: %d Location %q, want %q", tc.prefix, w.Code, got, tc.want)
		}
	}
}
