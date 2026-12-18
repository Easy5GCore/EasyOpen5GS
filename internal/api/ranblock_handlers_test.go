package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/paulmataruso/easyopen5gs/internal/agentapi"
	"github.com/paulmataruso/easyopen5gs/internal/audit"
	"github.com/paulmataruso/easyopen5gs/internal/auth"
	"github.com/paulmataruso/easyopen5gs/internal/ranblock"
)

type fakeBlocker struct {
	st   ranblock.BlockState
	reqs []agentapi.RANBlockRequest
	fail error
}

func (f *fakeBlocker) RANBlock(context.Context) (*ranblock.BlockState, error) { return &f.st, nil }
func (f *fakeBlocker) SetRANBlock(_ context.Context, in agentapi.RANBlockRequest) (*ranblock.BlockState, error) {
	f.reqs = append(f.reqs, in)
	if f.fail != nil {
		return nil, f.fail
	}
	if in.G4 != nil {
		f.st.G4.Blocked, f.st.G4.By = *in.G4, in.By
	}
	if in.G5 != nil {
		f.st.G5.Blocked, f.st.G5.By = *in.G5, in.By
	}
	return &f.st, nil
}

func blockAPI(t *testing.T, f *fakeBlocker, audits *[]audit.Entry, perms ...auth.Permission) humatest.TestAPI {
	t.Helper()
	_, api := humatest.New(t)
	p := &auth.Principal{UserID: 1, Username: "pat", Permissions: map[auth.Permission]bool{}}
	for _, x := range perms {
		p.Permissions[x] = true
	}
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) { next(huma.WithValue(ctx, principalKey, p)) })
	s := &Server{api: api, d: Deps{Log: slog.New(slog.DiscardHandler)}, onAudit: func(e audit.Entry) { *audits = append(*audits, e) }}
	s.registerRANBlockWith(f)
	return api
}

func TestRANBlockPermissionsAndAudit(t *testing.T) {
	f := &fakeBlocker{}
	var au []audit.Entry
	// A viewer reads the state but cannot change it.
	v := blockAPI(t, f, &au, auth.PermConfigRead)
	if r := v.Get("/core/ran/block"); r.Code != http.StatusOK {
		t.Fatalf("viewer get: %d %s", r.Code, r.Body)
	}
	if r := v.Put("/core/ran/block", map[string]any{"4g": true}); r.Code != http.StatusForbidden {
		t.Fatalf("viewer put: %d", r.Code)
	}
	if len(f.reqs) != 0 || len(au) != 0 {
		t.Fatalf("a refused change reached the agent or the audit: %v %v", f.reqs, au)
	}
	// Anyone without config.read cannot even read it.
	if r := blockAPI(t, f, &au).Get("/core/ran/block"); r.Code != http.StatusForbidden {
		t.Fatalf("no perms get: %d", r.Code)
	}
	// An operator blocks 4G: the agent is asked, the actor recorded, the change audited.
	o := blockAPI(t, f, &au, auth.PermConfigRead, auth.PermServicesControl)
	r := o.Put("/core/ran/block", map[string]any{"4g": true})
	if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"blocked":true`) {
		t.Fatalf("block: %d %s", r.Code, r.Body)
	}
	if len(f.reqs) != 1 || f.reqs[0].G4 == nil || !*f.reqs[0].G4 || f.reqs[0].G5 != nil || f.reqs[0].By != "pat" {
		t.Fatalf("agent request: %+v", f.reqs)
	}
	if len(au) != 1 || au[0].Action != "core.ran_block" || au[0].Result != audit.ResultSuccess || au[0].Details["4g"] != true {
		t.Fatalf("audit: %+v", au)
	}
	if _, has := au[0].Details["5g"]; has {
		t.Fatalf("audit names a RAT that was not asked for: %+v", au[0].Details)
	}
	// Nothing asked is a 422; a failing agent is audited as a failure.
	if r := o.Put("/core/ran/block", map[string]any{}); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty: %d", r.Code)
	}
	f.fail = errors.New("nft failed")
	if r := o.Put("/core/ran/block", map[string]any{"5g": false}); r.Code < 500 {
		t.Fatalf("agent failure: %d", r.Code)
	}
	if last := au[len(au)-1]; last.Result != audit.ResultFailure || last.Error == "" {
		t.Fatalf("failure audit: %+v", last)
	}
}
