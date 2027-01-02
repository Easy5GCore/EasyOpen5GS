package api

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/Easy5GCore/EasyOpen5GS/web"
)

// staticHandler serves the built UI: from Config.WebDir when set (useful
// in development), otherwise from the copy embedded at build time. Unknown
// paths fall back to index.html for client-side routing.
func (s *Server) staticHandler() http.Handler {
	var root fs.FS
	if s.d.Config.WebDir != "" {
		root = os.DirFS(s.d.Config.WebDir)
	} else {
		sub, err := fs.Sub(web.Dist, "dist")
		if err != nil {
			return http.NotFoundHandler()
		}
		root = sub
	}
	files := http.FileServerFS(root)
	index := func(w http.ResponseWriter, r *http.Request) bool {
		b, err := fs.ReadFile(root, "index.html")
		if err != nil {
			return false
		}
		prefix, embed := appBase(r)
		page, hash := injectApp(b, prefix, embed)
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Cache-Control", "no-cache")
		if embed {
			h.Set("X-Frame-Options", "SAMEORIGIN")
		}
		h.Set("Content-Security-Policy", contentSecurityPolicy("'sha256-"+hash+"'", embed))
		_, _ = w.Write(page)
		return true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p == "" {
			p = "index.html"
		}
		if p == "index.html" && index(w, r) {
			return
		}
		if st, err := fs.Stat(root, p); err != nil || st.IsDir() {
			if _, err := fs.Stat(root, "index.html"); err != nil {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte("The EasyOpen5GS web UI was not included in this build. The API is described at /api/v1/openapi.json.\n"))
				return
			}
			if index(w, r) {
				return
			}
			r = r.Clone(r.Context())
			r.URL.Path = "/"
			w.Header().Set("Cache-Control", "no-cache")
		} else if strings.HasPrefix(p, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		files.ServeHTTP(w, r)
	})
}

// prefixRe is what X-Forwarded-Prefix may be: a path of at most 64 letters,
// digits, / _ - (EasyManager's /p/<node>).
var relURLRe = regexp.MustCompile(`\b(href|src)="\./`)

var prefixRe = regexp.MustCompile(`^/[A-Za-z0-9/_-]{1,64}$`)

// appBase is the path prefix the UI is served under (X-Forwarded-Prefix,
// validated; "" otherwise, with no trailing slash) and whether
// EasyManager's console frames the page (X-Easy-Embed: 1).
func appBase(r *http.Request) (prefix string, embed bool) {
	if v := strings.TrimRight(r.Header.Get("X-Forwarded-Prefix"), "/"); prefixRe.MatchString(v) && !strings.Contains(v, "//") {
		prefix = v
	}
	return prefix, r.Header.Get("X-Easy-Embed") == "1"
}

// injectApp puts window.__EASY__ = {base, embed} into
// index.html and returns the page with the inline script's CSP hash
// (base64 SHA-256). The build uses relative URLs, so the prefix is put in front of them, and the
// same files work at / and under a proxy prefix.
func injectApp(index []byte, prefix string, embed bool) ([]byte, string) {
	cfg, _ := json.Marshal(struct {
		Base  string `json:"base"`
		Embed bool   `json:"embed"`
	}{prefix, embed})
	script := "window.__EASY__=" + string(cfg) + ";"
	sum := sha256.Sum256([]byte(script))
	tag := []byte(`<script>` + script + `</script>`)
	// The build's URLs are relative (./assets/...): make them absolute under the prefix.
	// No <base>: it would break SVG url(#id) references and #anchors.
	index = relURLRe.ReplaceAll(index, []byte(`${1}="`+prefix+`/`))
	i := bytes.Index(index, []byte("<head>"))
	if i < 0 {
		return append(tag, index...), base64.StdEncoding.EncodeToString(sum[:])
	}
	i += len("<head>")
	out := append(append(append([]byte{}, index[:i]...), tag...), index[i:]...)
	return out, base64.StdEncoding.EncodeToString(sum[:])
}

// prefixWriter adds the proxy prefix to an absolute-path Location, so a
// redirect stays inside EasyManager's /p/<node> (the proxy does not
// rewrite headers). It passes hijacking (websockets) and flushing through.
type prefixWriter struct {
	http.ResponseWriter
	prefix string
	done   bool
}

func (w *prefixWriter) WriteHeader(code int) {
	if !w.done {
		w.done = true
		h := w.Header()
		if loc := h.Get("Location"); strings.HasPrefix(loc, "/") && !strings.HasPrefix(loc, "//") && !strings.HasPrefix(loc, w.prefix+"/") && loc != w.prefix {
			h.Set("Location", w.prefix+loc)
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *prefixWriter) Write(b []byte) (int, error) {
	if !w.done {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the real writer (Hijack, Flush).
func (w *prefixWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *prefixWriter) Flush() { _ = http.NewResponseController(w.ResponseWriter).Flush() }

func (w *prefixWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

// withPrefix is the middleware: behind a proxy prefix (X-Forwarded-Prefix),
// absolute redirects carry it.
func (s *Server) withPrefix(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if prefix, _ := appBase(r); prefix != "" {
			w = &prefixWriter{ResponseWriter: w, prefix: prefix}
		}
		next.ServeHTTP(w, r)
	})
}
