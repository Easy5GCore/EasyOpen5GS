package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/live"
	"github.com/Easy5GCore/EasyOpen5GS/internal/ws"
)

// Live status (internal/live): every status:* topic is the JSON of one REST
// GET, produced by calling the same handler in process, so the WebSocket
// carries exactly the shape the REST endpoint returns. A client may
// subscribe to a topic only with the permissions the endpoint needs.

// LiveTopic is one status topic.
type LiveTopic struct {
	Name   string
	Path   string // the GET it serves (with its fixed query)
	Perms  []auth.Permission
	Period time.Duration
}

const (
	pRead  = auth.PermConfigRead
	period = time.Second
)

// LiveTopics lists the status topics. Pages that need a parameter of their
// own (a subscriber's IMSI, a list filter) poll their REST endpoint at 3-5 s
// or invalidate on a topic here; see web/src/lib/live.ts.
var LiveTopics = []LiveTopic{
	{"status:services", "/services", []auth.Permission{auth.PermServicesRead}, 2 * period},
	{"status:core", "/core/status", []auth.Permission{pRead}, 2 * period},
	{"status:core-ims", "/core/ims", []auth.Permission{pRead}, 3 * period},
	{"status:overview", "/core/overview", []auth.Permission{pRead}, 3 * period},
	{"status:health", "/core/health", []auth.Permission{pRead}, 3 * period},
	{"status:system", "/system", []auth.Permission{auth.PermSystemRead}, 3 * period},
	{"status:time", "/system/time", []auth.Permission{auth.PermSystemRead}, 3 * period},
	{"status:cpu", "/system/cpu", []auth.Permission{auth.PermSystemRead}, 3 * period},
	{"status:chrony", "/chrony/status", []auth.Permission{auth.PermSystemRead}, 3 * period},
	// The RAN list carries the UEs only for subscribers.read, so the topic needs it too.
	{"status:ran", "/core/ran", []auth.Permission{pRead, auth.PermSubscribersRead}, 2 * period},
	{"status:ran-block", "/core/ran/block", []auth.Permission{pRead}, 3 * period},
	{"status:ha", "/ha/status", []auth.Permission{auth.PermHARead}, 2 * period},
	{"status:ha-ims", "/ha/ims", []auth.Permission{auth.PermHARead}, 2 * period},
	{"status:ha-pairing", "/ha/pairing", []auth.Permission{auth.PermHARead}, 2 * period},
	{"status:ha-operation", "/ha/operation", []auth.Permission{auth.PermHARead}, 2 * period},
	{"status:cluster", "/ha/cluster", []auth.Permission{auth.PermHARead}, 2 * period},
	{"status:epdg", "/ha/cluster/epdg", []auth.Permission{auth.PermHARead}, 3 * period},
	{"status:agw", "/ha/cluster/agw", []auth.Permission{auth.PermHARead}, 3 * period},
	{"status:network", "/network", []auth.Permission{auth.PermNetworkRead}, 2 * period},
	{"status:addresses", "/network/addresses", []auth.Permission{auth.PermNetworkRead}, 3 * period},
	{"status:routing", "/network/routing/status", []auth.Permission{auth.PermNetworkRead}, 2 * period},
	{"status:ospf-routes", "/network/routing/ospf/routes", []auth.Permission{auth.PermNetworkRead}, 3 * period},
	{"status:jobs", "/jobs?limit=200", []auth.Permission{auth.PermJobsRead}, 2 * period},
	{"status:owner", "/owner", nil, 3 * period},
	{"status:backup", "/backup/status", []auth.Permission{auth.PermBackupFull}, 3 * period},
	{"status:observability", "/observability", []auth.Permission{auth.PermServicesRead}, 5 * period},
	{"status:iperf-live", "/iperf/live", []auth.Permission{auth.PermIPerfRead}, period},
	{"status:iperf-server", "/iperf/server", []auth.Permission{auth.PermIPerfRead}, 3 * period},
	{"status:iperf-targets", "/iperf/run/targets", []auth.Permission{auth.PermIPerfRead}, 3 * period},
	// The newest test of each list: a change makes the open list reload.
	{"status:iperf-tests", "/iperf?limit=1", []auth.Permission{auth.PermIPerfRead}, 3 * period},
	{"status:speedtests", "/speedtests?limit=1", []auth.Permission{auth.PermSpeedTestsRead}, 3 * period},
	{"status:easydns", "/easydns", []auth.Permission{auth.PermEasyDNSRead}, 3 * period},
	{"status:easydns-bgp", "/easydns/bgp", []auth.Permission{auth.PermEasyDNSRead}, 3 * period},
	{"status:easydns-network", "/easydns/network", []auth.Permission{auth.PermEasyDNSRead}, 3 * period},
	{"status:easydns-handover", "/easydns/handover", []auth.Permission{auth.PermEasyDNSRead}, 2 * period},
}

type liveInternalKey struct{}

// internalPrincipal is the identity of the in-process producers: every
// permission, never reachable from a request (the context key is private).
func internalPrincipal() *auth.Principal {
	p := &auth.Principal{Username: "live-status", Via: "internal", Permissions: map[auth.Permission]bool{}}
	for _, a := range auth.AllPermissions {
		p.Permissions[a.Name] = true
	}
	return p
}

func isInternal(ctx context.Context) bool { return ctx.Value(liveInternalKey{}) != nil }

// liveTopicAllowed is the WebSocket check for status:* topics.
func liveTopicAllowed(p *auth.Principal, topic string) bool {
	for _, t := range LiveTopics {
		if t.Name != topic {
			continue
		}
		for _, perm := range t.Perms {
			if !p.Can(perm) {
				return false
			}
		}
		return true
	}
	return false
}

// liveHub adapts the hub to live.Publisher.
type liveHub struct{ h *ws.Hub }

func (l liveHub) Publish(topic, typ string, data any) {
	l.h.Publish(ws.Event{Topic: topic, Type: typ, Data: data})
}

// NewLive returns the live-status manager publishing on hub; it is also the
// package default, so live.Changed works anywhere.
func NewLive(hub *ws.Hub) *live.Manager {
	m := live.New(liveHub{hub}, nil)
	hub.SetStatusSource(m)
	live.SetDefault(m)
	return m
}

// registerLive registers the topics, each producing the response of its
// REST endpoint from the API router (ar, the /api/v1 sub-router).
func (s *Server) registerLive(ar http.Handler) {
	if s.d.Live == nil {
		return
	}
	for _, t := range LiveTopics {
		path := t.Path
		s.d.Live.Register(t.Name, t.Period, func(ctx context.Context) (any, error) {
			ctx, cancel := context.WithTimeout(context.WithValue(ctx, liveInternalKey{}, true), 10*time.Second)
			defer cancel()
			req := httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx)
			req.Header.Set("Accept", "application/json")
			rec := httptest.NewRecorder()
			ar.ServeHTTP(rec, req)
			body, _ := io.ReadAll(rec.Result().Body)
			if rec.Code >= 400 {
				var pr struct {
					Detail string `json:"detail"`
					Title  string `json:"title"`
				}
				_ = json.Unmarshal(body, &pr)
				msg := pr.Detail
				if msg == "" {
					msg = pr.Title
				}
				return nil, fmt.Errorf("%s: %d %s", strings.SplitN(path, "?", 2)[0], rec.Code, msg)
			}
			return json.RawMessage(body), nil
		})
	}
}

// liveWriteTopics maps the first path segment of a changing request to the
// topics it can change; after one succeeds they are re-read now, and again
// shortly after (a restart, a switchover or a deploy settles in seconds).
var liveWriteTopics = map[string][]string{
	"ha":          {"status:ha", "status:ha-ims", "status:ha-pairing", "status:ha-operation", "status:cluster", "status:epdg", "status:agw", "status:core", "status:overview"},
	"services":    {"status:services", "status:core", "status:health", "status:overview", "status:observability"},
	"core":        {"status:core", "status:overview", "status:health", "status:services", "status:ran", "status:ran-block", "status:jobs", "status:network", "status:routing"},
	"config":      {"status:services", "status:core", "status:jobs"},
	"network":     {"status:network", "status:addresses", "status:routing", "status:ospf-routes", "status:jobs", "status:core"},
	"link":        {"status:core", "status:cluster", "status:ha-ims", "status:jobs", "status:easydns"},
	"easydns":     {"status:easydns", "status:easydns-bgp", "status:easydns-network", "status:easydns-handover", "status:cluster", "status:jobs"},
	"backup":      {"status:backup", "status:jobs"},
	"backups":     {"status:backup", "status:jobs", "status:core", "status:services"},
	"owner":       {"status:owner", "status:cluster", "status:easydns"},
	"iperf":       {"status:iperf-live", "status:iperf-server", "status:iperf-targets", "status:iperf-tests"},
	"speedtests":  {"status:speedtests"},
	"chrony":      {"status:chrony", "status:time"},
	"system":      {"status:system", "status:time", "status:cpu", "status:services", "status:core", "status:jobs"},
	"jobs":        {"status:jobs"},
	"subscribers": {"status:ran"},
}

// liveAfterWrite re-reads the topics a successful write can change.
func liveAfterWrite(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions || isInternal(r.Context()) {
			next.ServeHTTP(w, r)
			return
		}
		ww := &statusWriter{ResponseWriter: w, code: http.StatusOK}
		next.ServeHTTP(ww, r)
		if ww.code >= 400 {
			return
		}
		seg, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/v1/"), "/")
		topics := liveWriteTopics[seg]
		for _, t := range topics {
			live.Changed(t)
		}
		if len(topics) > 0 {
			for _, d := range []time.Duration{time.Second, 3 * time.Second} {
				time.AfterFunc(d, func() {
					for _, t := range topics {
						live.Changed(t)
					}
				})
			}
		}
	})
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(c int) { w.code = c; w.ResponseWriter.WriteHeader(c) }

// Flush keeps streaming responses working through the wrapper.
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the real writer.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
