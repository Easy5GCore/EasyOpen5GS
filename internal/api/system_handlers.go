package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/configengine"
	"github.com/Easy5GCore/EasyOpen5GS/internal/jobs"
	"github.com/Easy5GCore/EasyOpen5GS/internal/version"
	"github.com/Easy5GCore/EasyOpen5GS/internal/ws"
)

func versionString() string {
	if version.Commit != "" && version.Commit != "unknown" {
		return version.Version + " (" + version.Commit + ")"
	}
	return version.Version
}

// SystemInfo is the dashboard's system summary.
type SystemInfo struct {
	Version  string             `json:"version"`
	Host     *agentapi.HostInfo `json:"host,omitempty"`
	AgentErr string             `json:"agent_error,omitempty"`
	DBOK     bool               `json:"db_ok"`
}

func (s *Server) registerSystem() {
	s.registerSystemVersions()
	s.registerCPUMap()
	huma.Register(s.api, huma.Operation{OperationID: "getSystem", Method: http.MethodGet, Path: "/system", Summary: "Version, host and health summary", Tags: []string{"system"}},
		func(ctx context.Context, _ *struct{}) (*struct{ Body SystemInfo }, error) {
			if _, err := require(ctx, auth.PermSystemRead); err != nil {
				return nil, err
			}
			out := SystemInfo{Version: versionString(), DBOK: s.d.DB != nil && s.d.DB.PingContext(ctx) == nil}
			if h, err := s.d.Agent.Host(ctx); err != nil {
				out.AgentErr = err.Error()
			} else {
				out.Host = h
			}
			return &struct{ Body SystemInfo }{Body: out}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "listSecrets", Method: http.MethodGet, Path: "/secrets", Summary: "List stored secrets (names only)", Tags: []string{"system"}},
		func(ctx context.Context, _ *struct{}) (*struct{ Body any }, error) {
			if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			ms, err := s.d.Secrets.List(ctx)
			if err != nil {
				return nil, s.internal(err)
			}
			return &struct{ Body any }{Body: ms}, nil
		})

	type setSecretInput struct {
		Name string `path:"name" pattern:"^[A-Za-z0-9_.\\-]+$" maxLength:"128"`
		Body struct {
			Value       string `json:"value" minLength:"1" maxLength:"4096"`
			Description string `json:"description,omitempty" maxLength:"255"`
		}
	}
	huma.Register(s.api, huma.Operation{OperationID: "setSecret", Method: http.MethodPut, Path: "/secrets/{name}",
		Summary: "Set a secret's value (takes effect at the next apply of a file that uses it)", Tags: []string{"system"}, DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *setSecretInput) (*struct{}, error) {
			if _, err := require(ctx, auth.PermConfigAdvanced); err != nil {
				return nil, err
			}
			if configengine.ReservedSecret(in.Name) {
				return nil, huma.Error422UnprocessableEntity(in.Name + " belongs to EasyOpen5GS; change it where it is set up (log shipping, Open5GS import, Network → Dynamic routing)")
			}
			changed, err := s.d.Secrets.Put(ctx, in.Name, in.Body.Value, in.Body.Description)
			if err != nil {
				return nil, s.internal(err)
			}
			s.auditWrite(ctx, audit.Entry{Action: "secret.set", TargetType: "secret", TargetID: in.Name, Details: map[string]any{"changed": changed}})
			return nil, nil
		})
}

// ServiceInfo is a managed unit with its component.
type ServiceInfo struct {
	agentapi.UnitStatus
	Component string `json:"component"`
	Title     string `json:"title"`
	Group     string `json:"group"`
}

// extraUnits are the managed units no settings component owns: the
// appliance's own and FRR (dynamic routing, set up on the Network page)
// with its exporter.
var extraUnits = map[string][3]string{
	"easyopen5gs-api.service":         {"easyopen5gs", "EasyOpen5GS", "management"},
	"easyopen5gs-agent.service":       {"easyopen5gs", "EasyOpen5GS", "management"},
	"frr.service":                     {"network", "FRR", "host"},
	"prometheus-frr-exporter.service": {"network", "FRR", "host"},
}

func (s *Server) knownUnits() map[string][3]string {
	out := map[string][3]string{}
	comps := configengine.DefaultComponents()
	if s.d.Config2 != nil {
		comps = s.d.Config2.Components()
	}
	for _, c := range comps {
		for _, u := range c.Units {
			out[u] = [3]string{c.Name, c.Title, c.Group}
		}
	}
	for u, k := range extraUnits {
		out[u] = k
	}
	return out
}

// unitActionRefused is why the UI may not run action on unit ("" when it
// may): EasyOpen5GS never stops its own units, and FRR is never reloaded
// (frr-reload can drop routes; restart it instead).
func unitActionRefused(unit, action string) string {
	if (unit == "easyopen5gs-agent.service" || unit == "easyopen5gs-api.service") && (action == "stop" || action == "disable") {
		return "EasyOpen5GS can't stop its own services from the UI"
	}
	if unit == "frr.service" && action == "reload" {
		return "FRR is never reloaded (it can drop routes); restart it instead"
	}
	return ""
}

func (s *Server) registerServices() {
	tags := []string{"services"}
	huma.Register(s.api, huma.Operation{OperationID: "listServices", Method: http.MethodGet, Path: "/services", Summary: "Status of every managed service", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*struct{ Body []ServiceInfo }, error) {
			if _, err := require(ctx, auth.PermServicesRead); err != nil {
				return nil, err
			}
			known := s.knownUnits()
			names := make([]string, 0, len(known))
			for u := range known {
				names = append(names, u)
			}
			slices.Sort(names)
			us, err := s.d.Agent.Units(ctx, names)
			if err != nil {
				return nil, s.agentErr(err)
			}
			out := make([]ServiceInfo, 0, len(us))
			for _, u := range us {
				k := known[u.Name]
				out = append(out, ServiceInfo{UnitStatus: u, Component: k[0], Title: k[1], Group: k[2]})
			}
			return &struct{ Body []ServiceInfo }{Body: out}, nil
		})

	type actionInput struct {
		Unit string `path:"unit"`
		Body struct {
			Action string `json:"action" enum:"start,stop,restart,reload,enable,disable"`
			Reason string `json:"reason,omitempty" maxLength:"512"`
		}
	}
	huma.Register(s.api, huma.Operation{OperationID: "serviceAction", Method: http.MethodPost, Path: "/services/{unit}/action", Summary: "Start, stop, restart, reload, enable or disable a service", Tags: tags},
		func(ctx context.Context, in *actionInput) (*struct{ Body *agentapi.UnitActionResponse }, error) {
			if _, err := require(ctx, auth.PermServicesControl); err != nil {
				return nil, err
			}
			if _, ok := s.knownUnits()[in.Unit]; !ok {
				return nil, huma.Error404NotFound("not a managed service")
			}
			if why := unitActionRefused(in.Unit, in.Body.Action); why != "" {
				return nil, huma.Error409Conflict(why)
			}
			if why := s.standbyUnitRefused(in.Unit, in.Body.Action); why != "" {
				return nil, huma.Error409Conflict(why)
			}
			res, err := s.d.Agent.UnitAction(ctx, in.Unit, in.Body.Action)
			result := audit.ResultSuccess
			errStr := ""
			if err != nil {
				result, errStr = audit.ResultFailure, err.Error()
			} else if res.Result != "done" {
				result, errStr = audit.ResultFailure, res.Result
			}
			s.auditWrite(ctx, audit.Entry{Action: "service." + in.Body.Action, TargetType: "service", TargetID: in.Unit, Result: result, Error: errStr,
				Details: map[string]any{"reason": in.Body.Reason}})
			if err != nil {
				return nil, s.agentErr(err)
			}
			return &struct{ Body *agentapi.UnitActionResponse }{Body: res}, nil
		})

	type logsInput struct {
		Unit  string `path:"unit"`
		Lines int    `query:"lines" default:"200" minimum:"1" maximum:"5000"`
		Grep  string `query:"grep" maxLength:"128"`
	}
	huma.Register(s.api, huma.Operation{OperationID: "serviceLogs", Method: http.MethodGet, Path: "/services/{unit}/logs",
		Summary: "Recent log lines for a service (secrets redacted). Follow live over the WebSocket topic logs:<unit>.", Tags: tags},
		func(ctx context.Context, in *logsInput) (*struct{ Body []agentapi.JournalEntry }, error) {
			if _, err := require(ctx, auth.PermLogsRead); err != nil {
				return nil, err
			}
			if _, ok := s.knownUnits()[in.Unit]; !ok {
				return nil, huma.Error404NotFound("not a managed service")
			}
			out := []agentapi.JournalEntry{}
			g := strings.ToLower(in.Grep)
			err := s.d.Agent.Journal(ctx, in.Unit, in.Lines, false, func(e agentapi.JournalEntry) {
				if g == "" || strings.Contains(strings.ToLower(e.Message), g) {
					out = append(out, e)
				}
			})
			if err != nil {
				return nil, s.agentErr(err)
			}
			return &struct{ Body []agentapi.JournalEntry }{Body: out}, nil
		})
}

func (s *Server) registerJobs() {
	tags := []string{"jobs"}
	type listInput struct {
		Kind  string `query:"kind"`
		Limit int    `query:"limit" default:"50" maximum:"200"`
	}
	huma.Register(s.api, huma.Operation{OperationID: "listJobs", Method: http.MethodGet, Path: "/jobs", Summary: "Recent jobs", Tags: tags},
		func(ctx context.Context, in *listInput) (*struct{ Body []jobs.Job }, error) {
			if _, err := require(ctx, auth.PermJobsRead); err != nil {
				return nil, err
			}
			js, err := s.d.Jobs.List(ctx, in.Kind, in.Limit)
			if err != nil {
				return nil, s.internal(err)
			}
			return &struct{ Body []jobs.Job }{Body: js}, nil
		})
	type getJobInput struct {
		ID   uint64 `path:"id"`
		Wait int    `query:"wait" minimum:"0" maximum:"60" example:"30" doc:"Long-poll: wait up to this many seconds for the job to finish (0: answer at once)"`
	}
	huma.Register(s.api, huma.Operation{OperationID: "getJob", Method: http.MethodGet, Path: "/jobs/{id}", Summary: "A job with its steps", Tags: tags,
		Description: "status is pending, running, succeeded, failed or partial; finished_at is set once it ends. With wait=N the answer " +
			"comes when the job finishes or after N seconds, whichever is first (poll again while it runs)."},
		func(ctx context.Context, in *getJobInput) (*struct{ Body *jobs.Job }, error) {
			if _, err := require(ctx, auth.PermJobsRead); err != nil {
				return nil, err
			}
			j, err := s.d.Jobs.Get(ctx, in.ID)
			for deadline := time.Now().Add(time.Duration(in.Wait) * time.Second); err == nil && j.FinishedAt == nil && time.Now().Before(deadline); {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(500 * time.Millisecond):
				}
				j, err = s.d.Jobs.Get(ctx, in.ID)
			}
			if errors.Is(err, jobs.ErrNotFound) {
				return nil, huma.Error404NotFound("job not found")
			}
			if err != nil {
				return nil, s.internal(err)
			}
			return &struct{ Body *jobs.Job }{Body: j}, nil
		})

	type eventsInput struct {
		ID    uint64 `path:"id"`
		After uint64 `query:"after" doc:"Return events with IDs above this one"`
		Limit int    `query:"limit" default:"1000" minimum:"1" maximum:"5000"`
	}
	huma.Register(s.api, huma.Operation{OperationID: "getJobEvents", Method: http.MethodGet, Path: "/jobs/{id}/events",
		Summary: "A job's detailed event log (oldest first; page with after)", Tags: tags},
		func(ctx context.Context, in *eventsInput) (*struct{ Body *jobs.EventPage }, error) {
			if _, err := require(ctx, auth.PermJobsRead); err != nil {
				return nil, err
			}
			page, err := s.d.Jobs.Events(ctx, in.ID, in.After, in.Limit)
			if err != nil {
				return nil, s.internal(err)
			}
			return &struct{ Body *jobs.EventPage }{Body: page}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "getJobFiles", Method: http.MethodGet, Path: "/jobs/{id}/files",
		Summary: "The configuration files a job wrote, removed or left unchanged (without content)", Tags: tags},
		func(ctx context.Context, in *idPath) (*struct{ Body []jobs.ChangedFile }, error) {
			if _, err := require(ctx, auth.PermJobsRead); err != nil {
				return nil, err
			}
			fs, err := s.d.Jobs.Files(ctx, in.ID)
			if err != nil {
				return nil, s.internal(err)
			}
			return &struct{ Body []jobs.ChangedFile }{Body: fs}, nil
		})
	type fileInput struct {
		ID     uint64 `path:"id"`
		FileID uint64 `path:"file"`
	}
	huma.Register(s.api, huma.Operation{OperationID: "getJobFile", Method: http.MethodGet, Path: "/jobs/{id}/files/{file}",
		Summary: "A file a job changed, with its content before and after (secrets as placeholders)", Tags: tags},
		func(ctx context.Context, in *fileInput) (*struct{ Body *jobs.ChangedFileContent }, error) {
			// Configuration content needs the configuration permission too.
			if _, err := require(ctx, auth.PermJobsRead); err != nil {
				return nil, err
			}
			if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			f, err := s.d.Jobs.File(ctx, in.ID, in.FileID)
			if errors.Is(err, jobs.ErrNotFound) {
				return nil, huma.Error404NotFound("file change not found")
			}
			if err != nil {
				return nil, s.internal(err)
			}
			return &struct{ Body *jobs.ChangedFileContent }{Body: f}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "downloadJobLog", Method: http.MethodGet, Path: "/jobs/{id}/log",
		Summary: "Download a job's full log as text (with diffs of the files it changed for users who may read configuration)", Tags: tags},
		func(ctx context.Context, in *idPath) (*huma.StreamResponse, error) {
			p, err := require(ctx, auth.PermJobsRead)
			if err != nil {
				return nil, err
			}
			if _, err := s.d.Jobs.Get(ctx, in.ID); errors.Is(err, jobs.ErrNotFound) {
				return nil, huma.Error404NotFound("job not found")
			} else if err != nil {
				return nil, s.internal(err)
			}
			withDiffs := p.Can(auth.PermConfigRead)
			return &huma.StreamResponse{Body: func(hc huma.Context) {
				hc.SetHeader("Content-Type", "text/plain; charset=utf-8")
				hc.SetHeader("Content-Disposition", fmt.Sprintf(`attachment; filename="easyopen5gs-job-%d.log"`, in.ID))
				hc.SetHeader("Cache-Control", "no-store")
				w := hc.BodyWriter()
				if err := s.d.Jobs.WriteText(hc.Context(), w, in.ID, withDiffs); err != nil {
					_, _ = fmt.Fprintf(w, "\n# log incomplete: %s\n", err)
				}
			}}, nil
		})
}

// topicAllowed maps WebSocket topics to permissions.
func topicAllowed(p *auth.Principal, topic string) bool {
	if p == nil {
		return false
	}
	head, _, _ := strings.Cut(topic, ":")
	switch head {
	case "jobs", "job":
		return p.Can(auth.PermJobsRead)
	case "config":
		return p.Can(auth.PermConfigRead)
	case "logs", "trace":
		return p.Can(auth.PermLogsRead)
	case "services":
		return p.Can(auth.PermServicesRead)
	case "status":
		return liveTopicAllowed(p, topic)
	}
	return false
}

func (s *Server) serveWS(w http.ResponseWriter, r *http.Request) {
	p := principalFrom(r.Context())
	if p == nil {
		http.Error(w, "authentication required", http.StatusUnauthorized)
		return
	}
	if s.d.Hub == nil { // a standby node has no hub: the pages poll
		http.Error(w, "live updates are not available on this node", http.StatusServiceUnavailable)
		return
	}
	s.d.Hub.Serve(w, r, func(topic string) bool { return topicAllowed(p, topic) })
}

// LogStreamStarter streams journald for "logs:<unit>" topics and, when
// central is set, the central log for "logs:?<filter>" topics.
func LogStreamStarter(agent *agentapi.Client, allowed func(unit string) bool, central ws.StreamStarter) ws.StreamStarter {
	return func(ctx context.Context, topic string, emit func(ws.Event)) (func(), error) {
		if central != nil && strings.HasPrefix(topic, "logs:?") {
			return central(ctx, topic, emit)
		}
		unit, ok := strings.CutPrefix(topic, "logs:")
		if !ok {
			// Event topics (config:<component>, jobs, ...) are published,
			// not streamed: nothing to start.
			return nil, nil
		}
		if !allowed(unit) {
			return nil, errors.New("no stream for this topic")
		}
		ctx, cancel := context.WithCancel(ctx)
		go func() {
			_ = agent.Journal(ctx, unit, 0, true, func(e agentapi.JournalEntry) {
				emit(ws.Event{Topic: topic, Type: "log", TS: e.TS, Data: e})
			})
		}()
		return cancel, nil
	}
}
