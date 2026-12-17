package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/paulmataruso/easyopen5gs/internal/auth"
	"github.com/paulmataruso/easyopen5gs/internal/nfstatus"
	"github.com/paulmataruso/easyopen5gs/internal/subscribers"
)

// 3GPP TS 35.208 test set 1.
const (
	apiTestK   = "465B5CE8B199B49FAA5F0A2EE238A6BC"
	apiTestOP  = "CDC202D5123E20F62B6D676AC72CB318"
	apiTestOPc = "CD63CB71954A9F4E48A5994E37A02BAF"
)

func subsTestAPI(t *testing.T, perms ...auth.Permission) humatest.TestAPI {
	t.Helper()
	_, api := humatest.New(t)
	p := &auth.Principal{UserID: 1, Username: "t", Permissions: map[auth.Permission]bool{}}
	for _, x := range perms {
		p.Permissions[x] = true
	}
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		next(huma.WithValue(ctx, principalKey, p))
	})
	s := &Server{api: api, d: Deps{Log: slog.New(slog.DiscardHandler), SubsStatus: SubsStatusDeps{
		Subscribers: subscribers.NewWithCollection(subscribers.NewMemory()),
		Status:      nfstatus.New(nil, nil, nil),
	}}}
	s.registerSubscribersAndCoreStatus()
	return api
}

func TestSubscriberEndpoints(t *testing.T) {
	api := subsTestAPI(t, auth.PermSubscribersRead, auth.PermSubscribersWrite, auth.PermSubscribersKeys, auth.PermConfigRead)
	body := map[string]any{"imsi": "001010000000001", "k": apiTestK, "op": apiTestOP, "msisdn": []string{"15550000001"},
		"slices": []map[string]any{{"sst": 1, "sessions": []map[string]any{{"dnn": "internet"}}}}}
	r := api.Post("/subscribers", body)
	if r.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", r.Code, r.Body)
	}
	if strings.Contains(strings.ToUpper(r.Body.String()), apiTestK) || !strings.Contains(r.Body.String(), `"has_opc":true`) {
		t.Errorf("create response leaks keys or lacks has_opc")
	}
	if r := api.Post("/subscribers", body); r.Code != http.StatusConflict {
		t.Errorf("duplicate: %d", r.Code)
	}
	r = api.Get("/subscribers/001010000000001/keys")
	var keys subscribers.SubscriberKeys
	_ = json.Unmarshal(r.Body.Bytes(), &keys)
	if r.Code != http.StatusOK || keys.OPc != apiTestOPc || keys.OP != "" || keys.AMF != "8000" {
		t.Errorf("keys: %d %+v", r.Code, keys)
	}
	r = api.Get("/subscribers?q=1555")
	var list struct {
		Items []subscribers.SubscriberSummary `json:"items"`
		Total int                             `json:"total"`
	}
	_ = json.Unmarshal(r.Body.Bytes(), &list)
	if r.Code != http.StatusOK || list.Total != 1 || list.Items[0].DNNs[0] != "internet" {
		t.Errorf("list: %d %s", r.Code, r.Body)
	}
	upd := map[string]any{"has_k": true, "restart_hint": "", "slices": []map[string]any{{"sst": 1, "sessions": []map[string]any{{"dnn": "internet"}, {"dnn": "ims", "qci": 5}}}}}
	r = api.Put("/subscribers/001010000000001", upd)
	if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), subscribers.RestartHint) {
		t.Errorf("update: %d %s", r.Code, r.Body)
	}
	r = api.Put("/subscribers/001010000000001", map[string]any{"slices": []map[string]any{{"sst": 1, "sessions": []map[string]any{{"dnn": "x"}, {"dnn": "x"}}}}})
	if r.Code != http.StatusUnprocessableEntity || !strings.Contains(r.Body.String(), "listed twice") {
		t.Errorf("invalid update: %d %s", r.Code, r.Body)
	}
	r = api.Post("/subscribers/import", map[string]any{"csv": "imsi,k,opc,dnns\n001010000000002," + apiTestK + "," + apiTestOPc + ",internet\n001010000000003,,,\n"})
	if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"created":1`) || !strings.Contains(r.Body.String(), `"line":3`) {
		t.Errorf("import: %d %s", r.Code, r.Body)
	}
	if r := api.Delete("/subscribers/001010000000001"); r.Code != http.StatusNoContent {
		t.Errorf("delete: %d", r.Code)
	}
	if r := api.Get("/subscribers/001010000000001"); r.Code != http.StatusNotFound {
		t.Errorf("get after delete: %d", r.Code)
	}
	if r := api.Get("/subscribers/12ab"); r.Code != http.StatusUnprocessableEntity {
		t.Errorf("bad imsi path: %d", r.Code)
	}
	r = api.Get("/core/status")
	if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"deployed":false`) || !strings.Contains(r.Body.String(), `"enbs":-1`) {
		t.Errorf("core status: %d %s", r.Code, r.Body)
	}
}

func TestSubscriberPermissions(t *testing.T) {
	api := subsTestAPI(t, auth.PermSubscribersRead)
	if r := api.Get("/subscribers"); r.Code != http.StatusOK {
		t.Errorf("read: %d", r.Code)
	}
	if r := api.Get("/subscribers/001010000000001/keys"); r.Code != http.StatusForbidden {
		t.Errorf("keys without write: %d", r.Code)
	}
	if r := api.Post("/subscribers/import", map[string]any{"csv": "imsi\n"}); r.Code != http.StatusForbidden {
		t.Errorf("import without write: %d", r.Code)
	}
	if r := api.Get("/core/status"); r.Code != http.StatusForbidden {
		t.Errorf("core status without config.read: %d", r.Code)
	}
}

func TestSubscriberFullFieldsAndBulk(t *testing.T) {
	api := subsTestAPI(t, auth.PermSubscribersRead, auth.PermSubscribersWrite, auth.PermSubscribersKeys)
	body := map[string]any{"imsi": "001010000000071", "k": apiTestK, "opc": apiTestOPc, "imeisv": "3534900698733201",
		"subscriber_status": 1, "network_access_mode": 2, "operator_determined_barring": 1, "subscribed_rau_tau_timer": 54,
		"access_restriction_data": 32, "sqn": 4097,
		"ambr": map[string]any{"uplink": map[string]any{"value": 1, "unit": 3}, "downlink": map[string]any{"value": 2, "unit": 3}},
		"slices": []map[string]any{{"sst": 1, "sd": "000001", "sessions": []map[string]any{{"dnn": "internet", "type": 1,
			"arp_capability": 2, "static_ipv6": "2001:db8::71", "ipv4_framed_routes": []string{"192.168.71.0/24"},
			"ambr": map[string]any{"uplink": map[string]any{"value": 100, "unit": 2}, "downlink": map[string]any{"value": 200, "unit": 2}},
			"pcc_rules": []map[string]any{{"qci": 1, "arp_priority": 2, "flows": []map[string]any{{"direction": 1, "description": "permit out ip from any to 10.45.0.71"}},
				"mbr": map[string]any{"uplink": map[string]any{"value": 128, "unit": 1}, "downlink": map[string]any{"value": 128, "unit": 1}},
				"gbr": map[string]any{"uplink": map[string]any{"value": 0, "unit": 1}, "downlink": map[string]any{"value": 0, "unit": 1}}}}}}}}}
	r := api.Post("/subscribers", body)
	if r.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", r.Code, r.Body)
	}
	var got subscribers.Subscriber
	_ = json.Unmarshal(r.Body.Bytes(), &got)
	ss := got.Slices[0].Sessions[0]
	if got.IMEISV != "3534900698733201" || got.SQN != 4097 || got.SubscriberStatus != 1 || got.AMBR.Downlink.Unit != 3 ||
		ss.StaticIPv6 != "2001:db8::71" || len(ss.PCCRules) != 1 || ss.PCCRules[0].MBR.Uplink.Value != 128 || ss.ARPCapability != 2 {
		t.Errorf("created = %+v", got)
	}
	// What GET returns can be sent back as is.
	r = api.Get("/subscribers/001010000000071")
	var echo map[string]any
	_ = json.Unmarshal(r.Body.Bytes(), &echo)
	if r := api.Put("/subscribers/001010000000071", echo); r.Code != http.StatusOK {
		t.Errorf("echo update: %d %s", r.Code, r.Body)
	}
	_ = api.Post("/subscribers", map[string]any{"imsi": "001010000000072", "k": apiTestK, "opc": apiTestOPc,
		"slices": []map[string]any{{"sst": 1, "sessions": []map[string]any{{"dnn": "internet"}, {"dnn": "ims"}}}}})
	for q, want := range map[string]int{"?dnn=ims": 1, "?slice=1:000001": 1, "?slice=1": 1, "?status=barred": 1, "?status=granted&dnn=internet": 1} {
		r := api.Get("/subscribers" + q)
		var list struct{ Total int }
		_ = json.Unmarshal(r.Body.Bytes(), &list)
		if r.Code != http.StatusOK || list.Total != want {
			t.Errorf("list%s: %d %s", q, r.Code, r.Body)
		}
	}
	if r := api.Get("/subscribers?slice=x"); r.Code != http.StatusUnprocessableEntity {
		t.Errorf("bad slice filter: %d", r.Code)
	}
	r = api.Get("/subscribers/facets")
	if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"barred":1`) || !strings.Contains(r.Body.String(), `"total":2`) {
		t.Errorf("facets: %d %s", r.Code, r.Body)
	}
	r = api.Post("/subscribers/export", map[string]any{"imsis": []string{"001010000000071"}})
	if r.Code != http.StatusOK || strings.Contains(strings.ToUpper(r.Body.String()), apiTestK) || !strings.Contains(r.Body.String(), "imsi,k,opc,amf") {
		t.Errorf("export: %d %s", r.Code, r.Body)
	}
	r = api.Post("/subscribers/export", map[string]any{"imsis": []string{"001010000000071"}, "keys": true})
	if r.Code != http.StatusOK || !strings.Contains(strings.ToUpper(r.Body.String()), apiTestK) {
		t.Errorf("export with keys: %d", r.Code)
	}
	r = api.Post("/subscribers/delete", map[string]any{"imsis": []string{"001010000000071", "001010000000072", "001010000000079"}})
	if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"missing":["001010000000079"]`) {
		t.Errorf("bulk delete: %d %s", r.Code, r.Body)
	}
	ro := subsTestAPI(t, auth.PermSubscribersRead)
	if r := ro.Post("/subscribers/export", map[string]any{"imsis": []string{"001010000000071"}, "keys": true}); r.Code != http.StatusForbidden {
		t.Errorf("export keys without write: %d", r.Code)
	}
	if r := ro.Post("/subscribers/delete", map[string]any{"imsis": []string{"001010000000071"}}); r.Code != http.StatusForbidden {
		t.Errorf("bulk delete without write: %d", r.Code)
	}
}

func TestSubscriberKeysPermissionETagAndDefaults(t *testing.T) {
	api := subsTestAPI(t, auth.PermSubscribersRead, auth.PermSubscribersWrite)
	body := map[string]any{"imsi": "001010000000081", "k": apiTestK, "opc": apiTestOPc,
		"slices": []map[string]any{{"sst": 1, "sessions": []map[string]any{{"dnn": "internet"}, {"dnn": "ims"}}}}}
	r := api.Post("/subscribers", body)
	if r.Code != http.StatusCreated || r.Header().Get("ETag") == "" {
		t.Fatalf("create: %d %s", r.Code, r.Body)
	}
	// An API client gets the IMS signalling defaults on the ims session.
	var got subscribers.Subscriber
	_ = json.Unmarshal(r.Body.Bytes(), &got)
	if ims := got.Slices[0].Sessions[1]; ims.DNN != "ims" || ims.QCI != 5 || ims.ARPPriority != 1 {
		t.Errorf("ims session defaults: %+v", ims)
	}
	// subscribers.write alone no longer reveals keys.
	if r := api.Get("/subscribers/001010000000081/keys"); r.Code != http.StatusForbidden || !strings.Contains(r.Body.String(), "subscribers.keys") {
		t.Errorf("keys with write only: %d %s", r.Code, r.Body)
	}
	if r := api.Post("/subscribers/export", map[string]any{"imsis": []string{"001010000000081"}, "keys": true}); r.Code != http.StatusForbidden {
		t.Errorf("export keys with write only: %d", r.Code)
	}
	// ETag / If-Match.
	r = api.Get("/subscribers/001010000000081")
	tag := r.Header().Get("ETag")
	if r.Code != http.StatusOK || !strings.HasPrefix(tag, `"`) {
		t.Fatalf("get etag: %d %q", r.Code, tag)
	}
	var echo map[string]any
	_ = json.Unmarshal(r.Body.Bytes(), &echo)
	echo["msisdn"] = []string{"15550000081"}
	if r := api.Put("/subscribers/001010000000081", echo, "If-Match: \"0000\""); r.Code != http.StatusPreconditionFailed ||
		!strings.Contains(r.Body.String(), `"code":"precondition_failed"`) {
		t.Errorf("stale if-match: %d %s", r.Code, r.Body)
	}
	r = api.Put("/subscribers/001010000000081", echo, "If-Match: "+tag)
	if r.Code != http.StatusOK || r.Header().Get("ETag") == tag || r.Header().Get("ETag") == "" {
		t.Errorf("matching if-match: %d %s", r.Code, r.Body)
	}
	if r := api.Delete("/subscribers/001010000000081", "If-Match: "+tag); r.Code != http.StatusPreconditionFailed {
		t.Errorf("delete with the old tag: %d", r.Code)
	}
	if r := api.Delete("/subscribers/001010000000081", "If-Match: *"); r.Code != http.StatusNoContent {
		t.Errorf("delete if-match *: %d %s", r.Code, r.Body)
	}
	if r := api.Get("/subscribers/001010000000081"); r.Code != http.StatusNotFound || !strings.Contains(r.Body.String(), "subscriber.not_found") {
		t.Errorf("gone: %d %s", r.Code, r.Body)
	}
	// Session defaults.
	r = api.Get("/subscribers/session-defaults")
	var d SubscriberSessionDefaults
	_ = json.Unmarshal(r.Body.Bytes(), &d)
	if r.Code != http.StatusOK || d.Default.QCI != 9 || d.Default.ARPPriority != 8 || d.Default.AMBRDLMbps != 1000 {
		t.Errorf("session defaults: %d %s", r.Code, r.Body)
	}
}
