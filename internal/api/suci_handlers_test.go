package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/provision"
	"github.com/Easy5GCore/EasyOpen5GS/internal/suci"
)

// fakeSUCI records calls; key 1 exists, key 9 doesn't.
type fakeSUCI struct {
	calls   []string
	private string
}

func (f *fakeSUCI) state() *provision.SUCIState {
	return &provision.SUCIState{Keys: []provision.SUCIKeyView{{SUCIKey: core.SUCIKey{ID: 1, Scheme: 1, PublicKey: strings.Repeat("ab", 32)}, Status: "active"}}}
}

func (f *fakeSUCI) SUCI(context.Context) (*provision.SUCIState, error) { return f.state(), nil }
func (f *fakeSUCI) GenerateSUCIKey(_ context.Context, scheme, id int, label string) (*provision.SUCIState, int, error) {
	f.calls = append(f.calls, "generate")
	if id == 1 {
		return nil, 0, &provision.SUCIError{Status: 409, Msg: "Key ID 1 is in use"}
	}
	return f.state(), 2, nil
}
func (f *fakeSUCI) ImportSUCIKey(_ context.Context, scheme, id int, label, private string) (*provision.SUCIState, int, error) {
	f.calls = append(f.calls, "import")
	f.private = private
	if _, err := suci.ParseImport(suci.Scheme(scheme), private); err != nil {
		return nil, 0, &provision.SUCIError{Status: 422, Msg: err.Error()}
	}
	return f.state(), 3, nil
}
func (f *fakeSUCI) RetireSUCIKey(_ context.Context, id int) (*provision.SUCIState, error) {
	f.calls = append(f.calls, "retire")
	return f.state(), nil
}
func (f *fakeSUCI) ReinstateSUCIKey(_ context.Context, id int) (*provision.SUCIState, error) {
	f.calls = append(f.calls, "reinstate")
	return f.state(), nil
}
func (f *fakeSUCI) LabelSUCIKey(_ context.Context, id int, label string) (*provision.SUCIState, error) {
	f.calls = append(f.calls, "label")
	return f.state(), nil
}
func (f *fakeSUCI) DeleteSUCIKey(_ context.Context, id int) (*provision.SUCIState, error) {
	f.calls = append(f.calls, "delete")
	if id == 9 {
		return nil, &provision.SUCIError{Status: 404, Msg: "Key 9 is not in the plan."}
	}
	return f.state(), nil
}
func (f *fakeSUCI) DiscardSUCI(context.Context) (*provision.SUCIState, error) {
	f.calls = append(f.calls, "discard")
	return f.state(), nil
}
func (f *fakeSUCI) EnsureSUCIKeys(context.Context) (*provision.SUCIState, error) {
	f.calls = append(f.calls, "defaults")
	return f.state(), nil
}
func (f *fakeSUCI) SIMData(_ context.Context, id int) (*provision.SUCISIMData, error) {
	f.calls = append(f.calls, "simdata")
	k, _ := suci.Generate(suci.ProfileB, nil)
	ci := suci.NewCalcInfo([]suci.KeyRef{{ID: 2, Key: k.Public()}})
	u := suci.NewUERANSIM(2, k.Public())
	return &provision.SUCISIMData{Keys: []provision.SUCIKeyView{}, EFSUCICalcInfo: ci, UERANSIM: &u, Warnings: []string{}}, nil
}

func suciTestAPI(t *testing.T, f *fakeSUCI, perms ...auth.Permission) humatest.TestAPI {
	t.Helper()
	_, api := humatest.New(t)
	p := &auth.Principal{UserID: 1, Username: "t", Permissions: map[auth.Permission]bool{}}
	for _, x := range perms {
		p.Permissions[x] = true
	}
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		next(huma.WithValue(ctx, principalKey, p))
	})
	s := &Server{api: api, d: Deps{Log: slog.New(slog.DiscardHandler)}}
	s.registerSUCIWith(f)
	return api
}

func TestSUCIEndpoints(t *testing.T) {
	f := &fakeSUCI{}
	api := suciTestAPI(t, f, auth.PermConfigRead, auth.PermSUCIKeys)
	if r := api.Get("/core/suci"); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"status":"active"`) {
		t.Fatalf("get: %d %s", r.Code, r.Body)
	}
	if r := api.Post("/core/suci/keys", map[string]any{"scheme": 2, "label": "batch 7"}); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"key_id":2`) {
		t.Fatalf("generate: %d %s", r.Code, r.Body)
	}
	if r := api.Post("/core/suci/keys", map[string]any{"scheme": 1, "id": 1}); r.Code != http.StatusConflict {
		t.Fatalf("generate on a used ID: %d %s", r.Code, r.Body)
	}
	if r := api.Post("/core/suci/keys", map[string]any{"scheme": 3}); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("scheme 3: %d", r.Code)
	}
	if r := api.Post("/core/suci/keys", map[string]any{"scheme": 1, "id": 255}); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("id 255: %d", r.Code)
	}
	k, _ := suci.Generate(suci.ProfileA, nil)
	pem, _ := k.MarshalOpen5GS()
	r := api.Post("/core/suci/keys/import", map[string]any{"private_key": string(pem), "id": 7})
	if r.Code != http.StatusOK || strings.Contains(r.Body.String(), "PRIVATE KEY") {
		t.Fatalf("import: %d %s", r.Code, r.Body)
	}
	if r := api.Post("/core/suci/keys/import", map[string]any{"private_key": "nonsense", "scheme": 1}); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad import: %d %s", r.Code, r.Body)
	}
	if r := api.Post("/core/suci/keys/1/retire", map[string]any{"acknowledge": false}); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("retire without acknowledge: %d", r.Code)
	}
	if r := api.Post("/core/suci/keys/1/retire", map[string]any{"acknowledge": true}); r.Code != http.StatusOK {
		t.Fatalf("retire: %d %s", r.Code, r.Body)
	}
	if r := api.Post("/core/suci/keys/1/reinstate"); r.Code != http.StatusOK {
		t.Fatalf("reinstate: %d %s", r.Code, r.Body)
	}
	if r := api.Put("/core/suci/keys/1", map[string]any{"label": "x"}); r.Code != http.StatusOK {
		t.Fatalf("label: %d %s", r.Code, r.Body)
	}
	if r := api.Delete("/core/suci/keys/9"); r.Code != http.StatusNotFound {
		t.Fatalf("delete unknown: %d", r.Code)
	}
	if r := api.Delete("/core/suci/keys/1"); r.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", r.Code, r.Body)
	}
	if r := api.Post("/core/suci/discard"); r.Code != http.StatusOK {
		t.Fatalf("discard: %d", r.Code)
	}
	if r := api.Post("/core/suci/keys/defaults"); r.Code != http.StatusOK {
		t.Fatalf("defaults: %d", r.Code)
	}
	r = api.Get("/core/suci/keys/2/sim-data")
	if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"prot_scheme_id_list"`) || !strings.Contains(r.Body.String(), `"homeNetworkPublicKeyId":2`) {
		t.Fatalf("sim data: %d %s", r.Code, r.Body)
	}
	if r := api.Get("/core/suci/sim-data"); r.Code != http.StatusOK {
		t.Fatalf("all sim data: %d", r.Code)
	}
	if r := api.Get("/core/suci/keys/0/sim-data"); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("id 0 path: %d", r.Code)
	}
}

// Viewers read the public data and touch nothing.
func TestSUCIPermissions(t *testing.T) {
	f := &fakeSUCI{}
	api := suciTestAPI(t, f, auth.PermConfigRead, auth.PermConfigWrite)
	if r := api.Get("/core/suci"); r.Code != http.StatusOK {
		t.Fatalf("read: %d", r.Code)
	}
	if r := api.Get("/core/suci/keys/1/sim-data"); r.Code != http.StatusOK {
		t.Fatalf("sim data: %d", r.Code)
	}
	for _, r := range []*httptestResponse{
		wrap(api.Post("/core/suci/keys", map[string]any{"scheme": 1})),
		wrap(api.Post("/core/suci/keys/import", map[string]any{"private_key": "x"})),
		wrap(api.Post("/core/suci/keys/1/retire", map[string]any{"acknowledge": true})),
		wrap(api.Post("/core/suci/keys/1/reinstate")),
		wrap(api.Put("/core/suci/keys/1", map[string]any{"label": "x"})),
		wrap(api.Delete("/core/suci/keys/1")),
		wrap(api.Post("/core/suci/discard")),
		wrap(api.Post("/core/suci/keys/defaults")),
	} {
		if r.code != http.StatusForbidden {
			t.Errorf("write without suci.keys: %d", r.code)
		}
	}
	if len(f.calls) != 1 || f.calls[0] != "simdata" {
		t.Fatalf("calls reached the provisioner: %v", f.calls)
	}
	none := suciTestAPI(t, &fakeSUCI{})
	if r := none.Get("/core/suci"); r.Code != http.StatusForbidden {
		t.Fatalf("read without config.read: %d", r.Code)
	}
	// Built-in roles for people: operators manage keys, viewers don't (the
	// machine roles never get them).
	for _, role := range auth.BuiltinRoles {
		if role.Name == "automation-readonly" || role.Name == "provisioning" || role.Name == auth.RoleIMSLink || role.Name == auth.RoleDNSLink {
			continue
		}
		has := false
		for _, p := range role.Permissions {
			has = has || p == auth.PermSUCIKeys
		}
		if want := role.Name != "viewer"; has != want {
			t.Errorf("role %s: suci.keys %v", role.Name, has)
		}
	}
}

func TestSUCIUnavailable(t *testing.T) {
	_, api := humatest.New(t)
	p := &auth.Principal{UserID: 1, Permissions: map[auth.Permission]bool{auth.PermConfigRead: true, auth.PermSUCIKeys: true}}
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) { next(huma.WithValue(ctx, principalKey, p)) })
	s := &Server{api: api, d: Deps{Log: slog.New(slog.DiscardHandler)}}
	s.registerSUCI()
	if r := api.Get("/core/suci"); r.Code != http.StatusServiceUnavailable {
		t.Fatalf("no provisioner: %d", r.Code)
	}
}

type httptestResponse struct{ code int }

func wrap(r interface{ Result() *http.Response }) *httptestResponse {
	return &httptestResponse{code: r.Result().StatusCode}
}
