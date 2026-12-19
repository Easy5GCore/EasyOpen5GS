package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
)

type fakeHostAgent struct{ tz string }

func (f *fakeHostAgent) TimeState(context.Context) (*agentapi.TimeState, error) {
	return &agentapi.TimeState{Timezone: f.tz}, nil
}
func (f *fakeHostAgent) HostSettings(_ context.Context, r agentapi.HostSettingsRequest) (*agentapi.TimeState, error) {
	if r.Timezone != "" {
		f.tz = r.Timezone
	}
	return &agentapi.TimeState{Timezone: f.tz}, nil
}

func hostSettingsAPI(t *testing.T, f *fakeHostAgent, au *[]audit.Entry) humatest.TestAPI {
	t.Helper()
	_, api := humatest.New(t)
	p := &auth.Principal{UserID: 1, Username: "pat", Permissions: map[auth.Permission]bool{auth.PermSystemWrite: true}}
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) { next(huma.WithValue(ctx, principalKey, p)) })
	s := &Server{api: api, d: Deps{Log: slog.New(slog.DiscardHandler)}, onAudit: func(e audit.Entry) { *au = append(*au, e) }}
	s.registerHostSettingsWith(f)
	return api
}

func TestHostTimezoneAdvisesMobilityRestart(t *testing.T) {
	f := &fakeHostAgent{tz: "Etc/UTC"}
	var au []audit.Entry
	api := hostSettingsAPI(t, f, &au)
	need := func(body map[string]any) bool {
		r := api.Put("/system/host", body)
		if r.Code != http.StatusOK {
			t.Fatalf("put %v: %d %s", body, r.Code, r.Body)
		}
		var out struct {
			Need bool `json:"mobility_restart_needed"`
		}
		_ = json.Unmarshal(r.Body.Bytes(), &out)
		return out.Need
	}
	if !need(map[string]any{"timezone": "America/Chicago"}) {
		t.Fatal("a real zone change must advise the MME/AMF restart")
	}
	if need(map[string]any{"timezone": "America/Chicago"}) {
		t.Fatal("the same zone must not advise a restart")
	}
	if need(map[string]any{"hostname": "core1"}) {
		t.Fatal("a hostname change must not advise a restart")
	}
	f.tz = "UTC"
	if need(map[string]any{"timezone": "Etc/UTC"}) {
		t.Fatal("UTC under another name must not advise a restart")
	}
	if !need(map[string]any{"timezone": "Europe/Paris"}) {
		t.Fatal("UTC to Paris must advise a restart")
	}
}
