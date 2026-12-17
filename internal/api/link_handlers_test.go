package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/paulmataruso/easyopen5gs/internal/auth"
)

// Every /core/* and /link/* operation is documented: a description, and
// the problem codes a client must handle named in it where it has any.
func TestCoreAndLinkOperationsDocumented(t *testing.T) {
	b, err := OpenAPISpec()
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
			Description string `json:"description"`
			Summary     string `json:"summary"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(b, &spec); err != nil {
		t.Fatal(err)
	}
	n := 0
	for path, ops := range spec.Paths {
		if !strings.HasPrefix(path, "/core") && !strings.HasPrefix(path, "/link") && !strings.HasPrefix(path, "/service-accounts") {
			continue
		}
		for method, op := range ops {
			n++
			if len(op.Description) < 40 || op.Summary == "" {
				t.Errorf("%s %s (%s): needs a summary and a description", strings.ToUpper(method), path, op.OperationID)
			}
		}
	}
	if n < 50 {
		t.Errorf("only %d operations under /core, /link and /service-accounts", n)
	}
	// The link's types carry examples.
	for _, want := range []string{`"lc_01JFX3Q7KM"`, `"2f6d0c4e9a1b7c33"`, `"LinkIMSManifest"`, `"LinkCoreManifest"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("spec lacks %s", want)
		}
	}
}

func TestTokenProblemCodes(t *testing.T) {
	for _, c := range []struct {
		te        auth.TokenError
		code      string
		linkState string
	}{
		{auth.TokenError{Reason: "invalid"}, "auth.token_invalid", ""},
		{auth.TokenError{Reason: "expired", Username: "bot"}, "auth.token_expired", ""},
		{auth.TokenError{Reason: "revoked", Username: "bot"}, "auth.token_revoked", ""},
		{auth.TokenError{Reason: "revoked", Username: "link:ims.example.net", Kind: auth.KindService}, "link.token_revoked", "unlinked"},
		{auth.TokenError{Reason: "source_not_allowed", Username: "link:ims.example.net"}, "link.source_not_allowed", ""},
		{auth.TokenError{Reason: "source_not_allowed", Username: "bot"}, "auth.source_not_allowed", ""},
	} {
		p := tokenProblem(&c.te)
		if p.Status != http.StatusUnauthorized || p.Code != c.code || p.LinkState != c.linkState || p.Type != ProblemTypePrefix+c.code {
			t.Errorf("%+v: %+v", c.te, p)
		}
	}
}

func TestIsLinkPrincipal(t *testing.T) {
	link := &auth.Principal{Kind: auth.KindService, Permissions: map[auth.Permission]bool{auth.PermLinkPeer: true}}
	bot := &auth.Principal{Kind: auth.KindService, Permissions: map[auth.Permission]bool{auth.PermSubscribersRead: true}}
	if !isLinkPrincipal(link) || isLinkPrincipal(bot) {
		t.Error("link principal detection")
	}
}

// Without the link service every /link operation answers 503 with a code.
func TestLinkUnavailable(t *testing.T) {
	h := New(Deps{Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/link/hello", nil))
	if rr.Code != http.StatusServiceUnavailable || !strings.Contains(rr.Body.String(), `"code":"link.unavailable"`) {
		t.Errorf("%d %s", rr.Code, rr.Body.String())
	}
}
