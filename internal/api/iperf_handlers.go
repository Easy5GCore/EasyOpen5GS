package api

// The iperf3 server's tests (internal/iperflog): phones on the UE pools run
// iperf3 against the core's gateway addresses; the supervisor
// (internal/iperfsrv) reads each server's JSON stream and posts the live state
// and every finished test over a local socket (not through this API).
// Everything here reads, exports and deletes the results, shows the live
// state, and says what the plan in force serves. The server's own settings
// (enabled, data networks, ports...) are the core plan's iperf block, edited
// with PUT /core/site and deployed like the rest of the plan.

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/iperflog"
	"github.com/Easy5GCore/EasyOpen5GS/internal/provision"
)

// NewIPerfLog builds the iperf3 result service on the same UE, user-plane
// and UE-pool sources as the speed-test results.
func NewIPerfLog(d Deps) *iperflog.Service {
	sl := NewSpeedLog(d)
	return &iperflog.Service{Store: iperflog.SQLStore{DB: d.DB}, Resolver: sl.Resolver, Snap: sl.Snap, Pools: sl.Pools}
}

// IPerfFilter is the filter every list-like operation takes.
type IPerfFilter struct {
	From      string `query:"from" doc:"Only tests at or after this time (RFC 3339)"`
	To        string `query:"to" doc:"Only tests at or before this time (RFC 3339)"`
	IMSI      string `query:"imsi" pattern:"^[0-9]{0,15}$" doc:"IMSI prefix"`
	MSISDN    string `query:"msisdn" pattern:"^[0-9+]{0,20}$" doc:"Part of one of the UE's numbers"`
	RAT       string `query:"rat" enum:",4g,5g,wifi,unknown" doc:"Access; unknown: tests whose UE was not found"`
	DNN       string `query:"dnn" maxLength:"64" doc:"Data network (APN) name"`
	Setup     string `query:"setup" maxLength:"255" doc:"A user-plane setup key, as in a result's user_plane.key"`
	ClientIP  string `query:"client_ip" maxLength:"45" doc:"The phone's address"`
	Protocol  string `query:"protocol" enum:",tcp,udp" doc:"TCP or UDP"`
	Direction string `query:"direction" enum:",upload,download,bidir" doc:"From the phone's view"`
	Status    string `query:"status" enum:",ok,aborted,failed" doc:"Finished, ended early, or failed"`
	Initiator string `query:"initiated_by" enum:",phone,core" doc:"phone: the phone's client ran against the core's server; core: the core's client (Run test) ran against the phone's server"`
}

func (f IPerfFilter) parse() (iperflog.Filter, error) {
	out := iperflog.Filter{IMSI: f.IMSI, MSISDN: f.MSISDN, RAT: f.RAT, DNN: f.DNN, Setup: f.Setup, ClientIP: f.ClientIP,
		Protocol: f.Protocol, Direction: f.Direction, Status: f.Status, Initiator: f.Initiator}
	var err error
	if f.From != "" {
		if out.From, err = time.Parse(time.RFC3339, f.From); err != nil {
			return out, huma.Error422UnprocessableEntity("from is not an RFC 3339 time")
		}
	}
	if f.To != "" {
		if out.To, err = time.Parse(time.RFC3339, f.To); err != nil {
			return out, huma.Error422UnprocessableEntity("to is not an RFC 3339 time")
		}
	}
	return out, nil
}

// IPerfList is GET /iperf.
type IPerfList struct {
	Items  []iperflog.Result `json:"items" doc:"Newest first, without the raw JSON"`
	Total  int               `json:"total" doc:"Tests that match the filter"`
	Offset int               `json:"offset"`
	Limit  int               `json:"limit"`
}

// IPerfDeleteRequest is POST /iperf/delete.
type IPerfDeleteRequest struct {
	IDs []uint64 `json:"ids" minItems:"1" maxItems:"1000" doc:"Result IDs"`
}

// IPerfSummaryView is GET /iperf/summary.
type IPerfSummaryView struct {
	iperflog.Summary
	Considered int  `json:"considered" doc:"Results the summary is made of"`
	Truncated  bool `json:"truncated" doc:"More results match than were summarised (the newest are used)"`
}

// IPerfServerView is GET /iperf/server: what the plan in force serves.
type IPerfServerView struct {
	Deployed     bool                 `json:"deployed" doc:"The core has been deployed (there is a plan in force)"`
	Enabled      bool                 `json:"enabled" doc:"The plan in force runs the iperf3 server"`
	DraftEnabled bool                 `json:"draft_enabled" doc:"The draft turns it on; false while the draft turns it off"`
	Differs      bool                 `json:"draft_differs" doc:"The draft's iperf3 settings differ from the plan in force: deploy to apply them"`
	Endpoints    []core.IPerfEndpoint `json:"endpoints" doc:"Per data network: the gateway address phones connect to and the instance ports"`
	Instances    int                  `json:"instances" doc:"Server instances per address, so tests that can run at once"`
	BasePort     int                  `json:"base_port"`
	MaxDuration  int                  `json:"max_duration" doc:"Longest test the server accepts, seconds; 0: no limit"`
	BitrateLimit int                  `json:"bitrate_limit" doc:"Per-instance bit rate limit in Mbit/s; 0: none"`
}

func iperfPlanView(st *provision.State) IPerfServerView {
	v := IPerfServerView{Endpoints: []core.IPerfEndpoint{}, Instances: core.IPerfDefaultInstances, BasePort: core.IPerfDefaultPort}
	if st == nil {
		return v
	}
	v.DraftEnabled = st.Site.IPerf.Enabled
	if st.Applied != nil {
		a := st.Applied.Clone()
		core.Normalize(&a)
		v.Deployed, v.Enabled = st.Deployed, a.IPerf.Enabled
		v.Endpoints = core.IPerfEndpoints(a)
		v.Instances, v.BasePort, v.MaxDuration, v.BitrateLimit = a.IPerf.Count(), a.IPerf.Port(), a.IPerf.MaxDuration, a.IPerf.BitrateLimit
		d := st.Site.Clone()
		core.Normalize(&d)
		v.Differs = iperfKey(d) != iperfKey(a)
	} else {
		v.Differs = st.Site.IPerf.Enabled
	}
	return v
}

func iperfKey(s core.Site) string {
	c := s.IPerf
	return fmt.Sprintf("%v|%v|%d|%d|%d|%d|%d|%d", c.Enabled, core.IPerfAddresses(s), c.Port(), c.Count(), c.ReceiveTimeout, c.IdleTimeout, c.BitrateLimit, c.MaxDuration)
}

func (s *Server) registerIPerf() {
	s.registerIPerfRun()
	tags := []string{"iperf"}
	svc := func() (*iperflog.Service, error) {
		if s.d.IPerfLog == nil {
			return nil, huma.Error503ServiceUnavailable("the iperf3 results are not configured")
		}
		return s.d.IPerfLog, nil
	}

	type listIn struct {
		IPerfFilter
		Limit  int `query:"limit" minimum:"1" maximum:"1000" default:"100"`
		Offset int `query:"offset" minimum:"0" default:"0"`
	}
	huma.Register(s.api, huma.Operation{OperationID: "listIPerfTests", Method: http.MethodGet, Path: "/iperf", Tags: tags,
		Summary: "The iperf3 tests, newest first, with the UE and user-plane setup of each",
		Description: "Every test a phone ran against the built-in iperf3 server, finished, aborted or failed. Each carries the UE that held the phone's " +
			"address (ue.known false: none did), the user-plane setup in force and the per-interval points. Filters combine."},
		func(ctx context.Context, in *listIn) (*struct{ Body IPerfList }, error) {
			if _, err := require(ctx, auth.PermIPerfRead); err != nil {
				return nil, err
			}
			sv, err := svc()
			if err != nil {
				return nil, err
			}
			f, err := in.parse()
			if err != nil {
				return nil, err
			}
			rs, total, err := sv.Store.List(ctx, f, in.Offset, in.Limit)
			if err != nil {
				return nil, s.internal(err)
			}
			if rs == nil {
				rs = []iperflog.Result{}
			}
			return &struct{ Body IPerfList }{Body: IPerfList{Items: rs, Total: total, Offset: in.Offset, Limit: in.Limit}}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getIPerfSummary", Method: http.MethodGet, Path: "/iperf/summary", Tags: tags,
		Summary: "Median, 10th and 90th percentile and best throughput per UE and per user-plane setup, by direction and protocol",
		Description: "Computed from the finished tests the filter selects (the newest 20000 at most; truncated says so); aborted and failed tests are only counted. " +
			"A setup is the UPF and SGW-U backend, workers and batch sizes plus the core build, so tests of an A/B comparison group themselves."},
		func(ctx context.Context, in *struct{ IPerfFilter }) (*struct{ Body IPerfSummaryView }, error) {
			if _, err := require(ctx, auth.PermIPerfRead); err != nil {
				return nil, err
			}
			sv, err := svc()
			if err != nil {
				return nil, err
			}
			f, err := in.parse()
			if err != nil {
				return nil, err
			}
			rs, total, err := sv.Store.List(ctx, f, 0, summaryMax)
			if err != nil {
				return nil, s.internal(err)
			}
			return &struct{ Body IPerfSummaryView }{Body: IPerfSummaryView{Summary: iperflog.Summarize(rs), Considered: len(rs), Truncated: total > len(rs)}}, nil
		})

	type exportIn struct {
		IPerfFilter
		Limit int `query:"limit" minimum:"1" maximum:"1000000" default:"100000" doc:"Most results, newest first"`
	}
	huma.Register(s.api, huma.Operation{OperationID: "exportIPerfTests", Method: http.MethodGet, Path: "/iperf/export", Tags: tags,
		Summary:     "Download the matching tests as CSV",
		Description: "One row per test, times in UTC, with the UE, the radio and the user-plane setup (the per-interval points and raw JSON are not included)."},
		func(ctx context.Context, in *exportIn) (*huma.StreamResponse, error) {
			if _, err := require(ctx, auth.PermIPerfRead); err != nil {
				return nil, err
			}
			sv, err := svc()
			if err != nil {
				return nil, err
			}
			f, err := in.parse()
			if err != nil {
				return nil, err
			}
			rs, _, err := sv.Store.List(ctx, f, 0, in.Limit)
			if err != nil {
				return nil, s.internal(err)
			}
			name := fmt.Sprintf("easyopen5gs-iperf-%s.csv", time.Now().UTC().Format("20060102T150405Z"))
			return &huma.StreamResponse{Body: func(hc huma.Context) {
				hc.SetHeader("Content-Type", "text/csv; charset=utf-8")
				hc.SetHeader("Content-Disposition", `attachment; filename="`+name+`"`)
				hc.SetHeader("Cache-Control", "no-store")
				_ = iperflog.WriteCSV(hc.BodyWriter(), rs)
			}}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getIPerfLive", Method: http.MethodGet, Path: "/iperf/live", Tags: tags,
		Summary: "Tests running now with their latest interval, and the server instances",
		Description: "The live state lives in memory: the iperf3 service reports every interval of a running test (about once a second) and every " +
			"instance's state (every 10 seconds). A test not reported for 15 seconds is dropped; an instance not reported for 45 seconds is unknown."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body iperflog.Live }, error) {
			if _, err := require(ctx, auth.PermIPerfRead); err != nil {
				return nil, err
			}
			sv, err := svc()
			if err != nil {
				return nil, err
			}
			return &struct{ Body iperflog.Live }{Body: sv.Live.Snapshot(time.Now().UTC())}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getIPerfServer", Method: http.MethodGet, Path: "/iperf/server", Tags: tags,
		Summary: "What the plan in force serves: the addresses and ports phones connect to",
		Description: "The server's settings are the core plan's iperf block (GET and PUT /core/site, deployed with POST /core/deploy); this is the part " +
			"of the plan in force that tells phones where to connect, and whether the draft differs."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body IPerfServerView }, error) {
			if _, err := require(ctx, auth.PermIPerfRead); err != nil {
				return nil, err
			}
			if s.d.Core == nil {
				return nil, s.coreUnavailable()
			}
			st, err := s.d.Core.Load(ctx)
			if err != nil {
				return nil, s.coreErr(err)
			}
			return &struct{ Body IPerfServerView }{Body: iperfPlanView(st)}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getIPerfSettings", Method: http.MethodGet, Path: "/iperf/settings", Tags: tags,
		Summary: "How many results and how long they are kept"},
		func(ctx context.Context, _ *struct{}) (*struct{ Body iperflog.Settings }, error) {
			if _, err := require(ctx, auth.PermIPerfRead); err != nil {
				return nil, err
			}
			sv, err := svc()
			if err != nil {
				return nil, err
			}
			set, err := sv.Store.Settings(ctx)
			if err != nil {
				return nil, s.internal(err)
			}
			return &struct{ Body iperflog.Settings }{Body: set}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "changeIPerfSettings", Method: http.MethodPut, Path: "/iperf/settings", Tags: tags,
		Summary:     "Set the retention limits of the iperf3 results",
		Description: "Results beyond either limit are deleted at once and then hourly; 0 turns a limit off."},
		func(ctx context.Context, in *struct{ Body iperflog.Settings }) (*struct{ Body iperflog.Settings }, error) {
			if _, err := require(ctx, auth.PermIPerfWrite); err != nil {
				return nil, err
			}
			sv, err := svc()
			if err != nil {
				return nil, err
			}
			if err := sv.Store.SetSettings(ctx, in.Body); err != nil {
				return nil, s.internal(err)
			}
			n, _ := sv.Retain(ctx)
			s.auditWrite(ctx, audit.Entry{Action: "iperf.settings", TargetType: "iperf",
				Details: map[string]any{"max_results": in.Body.MaxResults, "max_age_days": in.Body.MaxAgeDays, "deleted": n}})
			return &struct{ Body iperflog.Settings }{Body: in.Body}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getIPerfTest", Method: http.MethodGet, Path: "/iperf/{id}", Tags: tags,
		Summary: "One test, with its raw iperf3 JSON"},
		func(ctx context.Context, in *struct {
			ID uint64 `path:"id" minimum:"1"`
		}) (*struct{ Body iperflog.Result }, error) {
			if _, err := require(ctx, auth.PermIPerfRead); err != nil {
				return nil, err
			}
			sv, err := svc()
			if err != nil {
				return nil, err
			}
			r, err := sv.Store.Get(ctx, in.ID)
			if err == iperflog.ErrNotFound {
				return nil, huma.Error404NotFound("no such result")
			}
			if err != nil {
				return nil, s.internal(err)
			}
			return &struct{ Body iperflog.Result }{Body: *r}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "deleteIPerfTest", Method: http.MethodDelete, Path: "/iperf/{id}", Tags: tags,
		Summary: "Delete one test"},
		func(ctx context.Context, in *struct {
			ID uint64 `path:"id" minimum:"1"`
		}) (*struct{}, error) {
			if _, err := require(ctx, auth.PermIPerfWrite); err != nil {
				return nil, err
			}
			sv, err := svc()
			if err != nil {
				return nil, err
			}
			n, err := sv.Store.Delete(ctx, []uint64{in.ID})
			if err != nil {
				return nil, s.internal(err)
			}
			if n == 0 {
				return nil, huma.Error404NotFound("no such result")
			}
			s.auditWrite(ctx, audit.Entry{Action: "iperf.delete", TargetType: "iperf", TargetID: fmt.Sprint(in.ID)})
			return nil, nil
		})

	type delIn struct{ Body IPerfDeleteRequest }
	huma.Register(s.api, huma.Operation{OperationID: "deleteIPerfTests", Method: http.MethodPost, Path: "/iperf/delete", Tags: tags,
		Summary: "Delete several tests"},
		func(ctx context.Context, in *delIn) (*struct {
			Body struct {
				Deleted int `json:"deleted"`
			}
		}, error) {
			if _, err := require(ctx, auth.PermIPerfWrite); err != nil {
				return nil, err
			}
			sv, err := svc()
			if err != nil {
				return nil, err
			}
			n, err := sv.Store.Delete(ctx, in.Body.IDs)
			if err != nil {
				return nil, s.internal(err)
			}
			s.auditWrite(ctx, audit.Entry{Action: "iperf.delete", TargetType: "iperf", Details: map[string]any{"count": n}})
			out := &struct {
				Body struct {
					Deleted int `json:"deleted"`
				}
			}{}
			out.Body.Deleted = n
			return out, nil
		})
}
