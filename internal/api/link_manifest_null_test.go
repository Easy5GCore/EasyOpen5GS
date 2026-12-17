package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"

	"github.com/paulmataruso/easyopen5gs/internal/link"
)

// The IMS manifest's optional blocks (smsc, epdg, ocs) and the pairing
// request's ims_manifest accept JSON null, which means absent: the schema
// says anyOf [ref, null], the request passes validation, and it is the
// same request as one without them.
func TestLinkManifestNullBlocks(t *testing.T) {
	b, err := OpenAPISpec()
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]struct {
					Ref   string           `json:"$ref"`
					AnyOf []map[string]any `json:"anyOf"`
				} `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(b, &spec); err != nil {
		t.Fatal(err)
	}
	for schema, props := range map[string][]string{"LinkIMSManifest": {"smsc", "epdg", "ocs"}, "LinkPairRequest": {"ims_manifest"}} {
		for _, p := range props {
			got := spec.Components.Schemas[schema].Properties[p]
			if got.Ref != "" || len(got.AnyOf) != 2 || got.AnyOf[0]["$ref"] == nil || got.AnyOf[1]["type"] != "null" {
				t.Errorf("%s.%s: %+v, want anyOf [$ref, null]", schema, p, got)
			}
		}
	}

	raw, err := os.ReadFile("../link/testdata/ims-manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var base map[string]any
	if err := json.Unmarshal(raw, &base); err != nil {
		t.Fatal(err)
	}
	absent := maps.Clone(base)
	delete(absent, "smsc")
	delete(absent, "epdg")
	delete(absent, "ocs")
	null := maps.Clone(absent)
	null["smsc"], null["epdg"], null["ocs"] = nil, nil, nil
	wrong := maps.Clone(absent)
	wrong["smsc"] = 5

	// Decoded, null is absent.
	var ma, mn link.IMSManifest
	ja, _ := json.Marshal(absent)
	jn, _ := json.Marshal(null)
	if err := json.Unmarshal(ja, &ma); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(jn, &mn); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ma, mn) {
		t.Error("a manifest with null blocks decodes differently from one without them")
	}

	// Through the API: validation comes before the handler (which answers
	// 401 or 503 here: no token, no link service), so a refused body is a
	// 422 and an accepted one gets the same answer as without the blocks.
	h := New(Deps{Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	do := func(method, path string, body any) (int, string) {
		t.Helper()
		jb, _ := json.Marshal(body)
		req := httptest.NewRequest(method, path, bytes.NewReader(jb))
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr.Code, rr.Body.String()
	}
	pair := func(m any) any {
		out := map[string]any{"code": "K7QF-9MZD-2WXC-HT4N-PV8R-6JLA", "peer": map[string]any{"kind": "easyims",
			"instance_id": "2b7f1e0a-58e4-4f0f-8a5e-0d4b1f6c9e77", "name": "ims.example.net", "ui_url": "https://ims.example.net:8443/",
			"version": "1.0.0", "link_api": []int{1}}}
		if m != nil {
			out["ims_manifest"] = m
		}
		return out
	}
	same := func(m any) any { return m }
	for _, op := range []struct {
		method, path string
		wrap         func(any) any
	}{
		{http.MethodPut, "/api/v1/link/ims", same},
		{http.MethodPost, "/api/v1/link/ims/preview", same},
		{http.MethodPost, "/api/v1/link/pair", pair},
	} {
		if code, body := do(op.method, op.path, op.wrap(wrong)); code != http.StatusUnprocessableEntity {
			t.Fatalf("%s %s: a wrong smsc must fail validation: %d %s", op.method, op.path, code, body)
		}
		ca, ba := do(op.method, op.path, op.wrap(absent))
		cn, bn := do(op.method, op.path, op.wrap(null))
		if cn == http.StatusUnprocessableEntity || cn != ca || bn != ba {
			t.Errorf("%s %s: null blocks %d %s; absent %d %s", op.method, op.path, cn, bn, ca, ba)
		}
	}
	// ims_manifest itself may be null in a pairing request.
	withNull := pair(nil).(map[string]any)
	withNull["ims_manifest"] = nil
	cn, bn := do(http.MethodPost, "/api/v1/link/pair", withNull)
	ca, ba := do(http.MethodPost, "/api/v1/link/pair", pair(nil))
	if cn != ca || bn != ba {
		t.Errorf("pair with ims_manifest null: %d %s; absent %d %s", cn, bn, ca, ba)
	}
}
