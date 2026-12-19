package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
)

type fakeRebooter struct {
	reqs []agentapi.RebootRequest
	fail error
}

func (f *fakeRebooter) Reboot(_ context.Context, in agentapi.RebootRequest) (*agentapi.RebootResult, error) {
	f.reqs = append(f.reqs, in)
	if f.fail != nil {
		return nil, f.fail
	}
	return &agentapi.RebootResult{RebootRequired: true, ScheduledAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), DelaySeconds: 5}, nil
}

func rebootAPI(t *testing.T, f *fakeRebooter, audits *[]audit.Entry, perms ...auth.Permission) humatest.TestAPI {
	t.Helper()
	_, api := humatest.New(t)
	p := &auth.Principal{UserID: 1, Username: "pat", Permissions: map[auth.Permission]bool{}}
	for _, x := range perms {
		p.Permissions[x] = true
	}
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) { next(huma.WithValue(ctx, principalKey, p)) })
	s := &Server{api: api, d: Deps{Log: slog.New(slog.DiscardHandler)}, onAudit: func(e audit.Entry) { *audits = append(*audits, e) }}
	s.registerHostRebootWith(f)
	return api
}

func TestHostRebootGates(t *testing.T) {
	f := &fakeRebooter{}
	var au []audit.Entry
	// Without system.power (even with services.control) nothing reaches the agent.
	api := rebootAPI(t, f, &au, auth.PermSystemRead, auth.PermServicesControl, auth.PermSystemWrite)
	if r := api.Post("/system/reboot", map[string]any{"acknowledge": true}); r.Code != http.StatusForbidden {
		t.Fatalf("no permission: %d", r.Code)
	}
	adm := rebootAPI(t, f, &au, auth.PermSystemPower)
	if r := adm.Post("/system/reboot", map[string]any{"reason": "x"}); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("no acknowledge: %d", r.Code)
	}
	if r := adm.Post("/system/reboot", map[string]any{"acknowledge": true, "reason": strings.Repeat("a", 201)}); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("long reason: %d", r.Code)
	}
	if len(f.reqs) != 0 || len(au) != 0 {
		t.Fatalf("a refused request reached the agent or the audit: %v %v", f.reqs, au)
	}
}

func TestHostRebootAuditsAndCallsAgentOnce(t *testing.T) {
	f := &fakeRebooter{}
	var au []audit.Entry
	adm := rebootAPI(t, f, &au, auth.PermSystemPower)
	r := adm.Post("/system/reboot", map[string]any{"acknowledge": true, "reason": "new kernel"})
	if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"reboot_in_seconds":5`) || !strings.Contains(r.Body.String(), `"scheduled_at":"2026-01-02T03:04:05Z"`) {
		t.Fatalf("reboot: %d %s", r.Code, r.Body)
	}
	if len(f.reqs) != 1 || f.reqs[0].Reason != "new kernel" {
		t.Fatalf("agent requests: %+v", f.reqs)
	}
	if len(au) != 1 || au[0].Action != "os.reboot" || au[0].Result != audit.ResultSuccess ||
		au[0].Details["reason"] != "new kernel" || au[0].Details["reboot_required"] != true {
		t.Fatalf("audit: %+v", au)
	}
	// An agent failure is audited as a failure and answered with an error.
	f.fail = errors.New("systemd-run failed")
	if r := adm.Post("/system/reboot", map[string]any{"acknowledge": true}); r.Code < 500 {
		t.Fatalf("agent failure: %d", r.Code)
	}
	if last := au[len(au)-1]; last.Result != audit.ResultFailure || last.Error == "" {
		t.Fatalf("failure audit: %+v", last)
	}
}
