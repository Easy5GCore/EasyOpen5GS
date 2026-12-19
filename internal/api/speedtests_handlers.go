package api

// The speed-test results (internal/speedlog): every test a phone runs on the
// built-in speed test page is stored with the UE that ran it and the
// user-plane setup in force. The results arrive on a local socket from the
// speed-test service (not through this API); everything here reads, exports
// and deletes them.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/nfstatus"
	"github.com/Easy5GCore/EasyOpen5GS/internal/speedlog"
)

// speedUEs resolves a client address to its UE with the app's own lookups:
// the SMF/AMF/MME session (nfstatus), the MSISDNs of the subscriber document
// and the phone's name from the EasyIMS link.
type speedUEs struct {
	lookup     func(ctx context.Context, ip netip.Addr) (*nfstatus.UELookup, error)
	msisdn     func(ctx context.Context, imsi string) []string // nil: keep the session's
	deviceName func(ctx context.Context, imsi string) string
}

func (r speedUEs) Resolve(ctx context.Context, ip netip.Addr) (*speedlog.UE, error) {
	l, err := r.lookup(ctx, ip)
	if errors.Is(err, nfstatus.ErrNoUE) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ue := &speedlog.UE{IMSI: l.IMSI, MSISDN: append([]string{}, l.MSISDN...), DNN: l.DNN, RAT: l.RAT, SessionID: l.SessionID,
		CellID: l.CellID, TAC: l.TAC, PLMN: l.PLMN, RadioName: l.RadioName, PEI: l.PEI,
		RadioID: l.RadioID, RadioAddr: l.Radio, RadioGTP: l.RadioGTP, Connected: l.Connected, SST: l.SST, SD: l.SD, QoS: l.QoS,
		AMBRUL: l.AMBRUL, AMBRDL: l.AMBRDL}
	if r.msisdn != nil {
		if m := r.msisdn(ctx, l.IMSI); len(m) > 0 {
			ue.MSISDN = m
		}
	}
	if r.deviceName != nil {
		ue.DeviceName = r.deviceName(ctx, l.IMSI)
	}
	return ue, nil
}

// speedPlane reads the user-plane setup from what runs: the performance
// block of the live /etc/open5gs/upf.yaml and sgwu.yaml (a hand edit wins
// over the core plan, so the plan may differ), and the installed core build.
type speedPlane struct {
	readFile func(ctx context.Context, path string) (string, bool)
	stateDir string
}

// livePlane is one NF's data-plane settings from its live file's content. A
// missing performance block is the socket backend. The native-only fields
// (workers, CPU affinity) are reported for the native backend only; the
// batch sizes are kept when the file sets them.
func livePlane(nf, content string) speedlog.Plane {
	perf, err := core.ParsePerformance(nf, content)
	if err != nil {
		return speedlog.Plane{Backend: "unknown"}
	}
	p := speedlog.Plane{Backend: perf.Backend, ReceiveBatch: perf.ReceiveBatch, TransmitBatch: perf.TransmitBatch,
		ReceiveBuffer: perf.ReceiveBuffer, TransmitBuffer: perf.TransmitBuffer}
	if perf.Native() {
		p.Workers, p.CPUAffinity = perf.Workers, append([]int{}, perf.CPUAffinity...)
	} else {
		p.Backend = core.UPFSocket
		if nf != "upf" { // the SGW-U's batches are not reported for socket
			p.ReceiveBatch, p.TransmitBatch = 0, 0
		}
	}
	return p
}

func (p speedPlane) UserPlane(ctx context.Context) speedlog.UserPlane {
	u := speedlog.UserPlane{UPF: speedlog.Plane{Backend: "unknown"}, SGWU: speedlog.Plane{Backend: "unknown"}}
	if p.readFile != nil {
		if c, ok := p.readFile(ctx, "/etc/open5gs/upf.yaml"); ok {
			u.UPF = livePlane("upf", c)
		}
		if c, ok := p.readFile(ctx, "/etc/open5gs/sgwu.yaml"); ok {
			u.SGWU = livePlane("sgwu", c)
		}
	}
	if b, err := os.ReadFile(filepath.Join(p.stateDir, "open5gs-version")); err == nil {
		line, _, _ := strings.Cut(strings.TrimSpace(string(b)), "\n")
		u.CoreVersion = strings.TrimSpace(line)
		if len(u.CoreVersion) > 128 {
			u.CoreVersion = u.CoreVersion[:128]
		}
	}
	return u
}

// NewSpeedLog builds the speed-test result service from the app's own
// session, subscriber, link and core-plan sources. Results are accepted from
// the UE pools of the plan in force only.
func NewSpeedLog(d Deps) *speedlog.Service {
	svc := &speedlog.Service{Store: speedlog.SQLStore{DB: d.DB}}
	if st := d.SubsStatus.Status; st != nil {
		ues := speedUEs{lookup: st.LookupIP}
		if sub := d.SubsStatus.Subscribers; sub != nil {
			ues.msisdn = func(ctx context.Context, imsi string) []string {
				if s, err := sub.Get(ctx, imsi); err == nil && s != nil {
					return append([]string{}, s.MSISDN...)
				}
				return nil
			}
		}
		if d.Link != nil {
			ues.deviceName = func(ctx context.Context, imsi string) string {
				if v, err := d.Link.DevicesView(ctx); err == nil {
					for _, dev := range v.Devices {
						if dev.IMSI == imsi {
							return dev.Name
						}
					}
				}
				return ""
			}
		}
		svc.Resolver = ues
	}
	sp := speedPlane{stateDir: d.Config.StateDir}
	if d.Agent != nil {
		sp.readFile = func(ctx context.Context, path string) (string, bool) {
			rc, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			fi, err := d.Agent.ReadFile(rc, path)
			if err != nil || fi == nil || !fi.Exists {
				return "", false
			}
			return fi.Content, true
		}
	}
	if d.Core != nil {
		svc.Pools = func(ctx context.Context) []netip.Prefix {
			var out []netip.Prefix
			for _, s := range d.Core.FirewallUEPools(ctx) {
				if p, err := netip.ParsePrefix(s); err == nil {
					out = append(out, p.Masked())
				}
			}
			return out
		}
	}
	svc.Snap = sp
	return svc
}

// SpeedFilter is the filter every list-like operation takes.
type SpeedFilter struct {
	From     string `query:"from" doc:"Only results at or after this time (RFC 3339)"`
	To       string `query:"to" doc:"Only results at or before this time (RFC 3339)"`
	IMSI     string `query:"imsi" pattern:"^[0-9]{0,15}$" doc:"IMSI prefix"`
	MSISDN   string `query:"msisdn" pattern:"^[0-9+]{0,20}$" doc:"Part of one of the UE's numbers"`
	RAT      string `query:"rat" enum:",4g,5g,wifi,mixed,unknown" doc:"RAT: tests that ran on it at the start or the end; mixed: tests whose RAT changed while they ran; unknown: results whose UE was not found"`
	DNN      string `query:"dnn" maxLength:"64" doc:"Data network (APN) name"`
	Setup    string `query:"setup" maxLength:"255" doc:"A user-plane setup key, as in a result's user_plane.key"`
	ClientIP string `query:"client_ip" maxLength:"45" doc:"The phone's address"`
}

func (f SpeedFilter) parse() (speedlog.Filter, error) {
	out := speedlog.Filter{IMSI: f.IMSI, MSISDN: f.MSISDN, RAT: f.RAT, DNN: f.DNN, Setup: f.Setup, ClientIP: f.ClientIP}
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

// SpeedTestList is GET /speedtests.
type SpeedTestList struct {
	Items  []speedlog.Result `json:"items" doc:"Newest first"`
	Total  int               `json:"total" doc:"Results that match the filter"`
	Offset int               `json:"offset"`
	Limit  int               `json:"limit"`
}

// SpeedTestDeleteRequest is POST /speedtests/delete.
type SpeedTestDeleteRequest struct {
	IDs []uint64 `json:"ids" minItems:"1" maxItems:"1000" doc:"Result IDs"`
}

// SpeedTestDeleteResult says how many results went.
type SpeedTestDeleteResult struct {
	Deleted int `json:"deleted"`
}

// SpeedTestSummaryView is GET /speedtests/summary.
type SpeedTestSummaryView struct {
	speedlog.Summary
	Considered int  `json:"considered" doc:"Results the summary is made of"`
	Truncated  bool `json:"truncated" doc:"More results match than were summarised (the newest are used)"`
}

const summaryMax = 20000

func (s *Server) registerSpeedTests() {
	tags := []string{"speedtests"}
	svc := func() (*speedlog.Service, error) {
		if s.d.SpeedLog == nil {
			return nil, huma.Error503ServiceUnavailable("the speed-test results are not configured")
		}
		return s.d.SpeedLog, nil
	}

	type listIn struct {
		SpeedFilter
		Limit  int `query:"limit" minimum:"1" maximum:"1000" default:"100"`
		Offset int `query:"offset" minimum:"0" default:"0"`
	}
	huma.Register(s.api, huma.Operation{OperationID: "listSpeedTests", Method: http.MethodGet, Path: "/speedtests", Tags: tags,
		Summary: "The speed-test results, newest first, with the UE and user-plane setup of each",
		Description: "Every test a phone ran on the built-in speed test page. Each result carries the UE that held the phone's address when the test finished " +
			"(ue.known false: none did) and the user-plane setup in force. Filters combine."},
		func(ctx context.Context, in *listIn) (*struct{ Body SpeedTestList }, error) {
			if _, err := require(ctx, auth.PermSpeedTestsRead); err != nil {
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
			return &struct{ Body SpeedTestList }{Body: SpeedTestList{Items: nonNil(rs), Total: total, Offset: in.Offset, Limit: in.Limit}}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getSpeedTestSummary", Method: http.MethodGet, Path: "/speedtests/summary", Tags: tags,
		Summary: "Median, minimum and maximum download, upload and ping per UE and per user-plane setup",
		Description: "Computed from the results the filter selects (the newest 20000 at most; truncated says so). A setup is the UPF and SGW-U backend, " +
			"workers and batch sizes plus the core build, so results of an A/B test group themselves."},
		func(ctx context.Context, in *struct{ SpeedFilter }) (*struct{ Body SpeedTestSummaryView }, error) {
			if _, err := require(ctx, auth.PermSpeedTestsRead); err != nil {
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
			return &struct{ Body SpeedTestSummaryView }{Body: SpeedTestSummaryView{Summary: speedlog.Summarize(rs), Considered: len(rs), Truncated: total > len(rs)}}, nil
		})

	type exportIn struct {
		SpeedFilter
		Limit int `query:"limit" minimum:"1" maximum:"1000000" default:"100000" doc:"Most results, newest first"`
	}
	huma.Register(s.api, huma.Operation{OperationID: "exportSpeedTests", Method: http.MethodGet, Path: "/speedtests/export", Tags: tags,
		Summary:     "Download the matching results as CSV",
		Description: "One row per result, times in UTC, with the UE, the radio and the user-plane setup."},
		func(ctx context.Context, in *exportIn) (*huma.StreamResponse, error) {
			if _, err := require(ctx, auth.PermSpeedTestsRead); err != nil {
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
			name := fmt.Sprintf("easyopen5gs-speedtests-%s.csv", time.Now().UTC().Format("20060102T150405Z"))
			return &huma.StreamResponse{Body: func(hc huma.Context) {
				hc.SetHeader("Content-Type", "text/csv; charset=utf-8")
				hc.SetHeader("Content-Disposition", `attachment; filename="`+name+`"`)
				hc.SetHeader("Cache-Control", "no-store")
				_ = speedlog.WriteCSV(hc.BodyWriter(), rs)
			}}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getSpeedTestSettings", Method: http.MethodGet, Path: "/speedtests/settings", Tags: tags,
		Summary: "How many results and how long they are kept"},
		func(ctx context.Context, _ *struct{}) (*struct{ Body speedlog.Settings }, error) {
			if _, err := require(ctx, auth.PermSpeedTestsRead); err != nil {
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
			return &struct{ Body speedlog.Settings }{Body: set}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "changeSpeedTestSettings", Method: http.MethodPut, Path: "/speedtests/settings", Tags: tags,
		Summary:     "Set the retention limits of the speed-test results",
		Description: "Results beyond either limit are deleted at once and then hourly; 0 turns a limit off."},
		func(ctx context.Context, in *struct{ Body speedlog.Settings }) (*struct{ Body speedlog.Settings }, error) {
			if _, err := require(ctx, auth.PermSpeedTestsWrite); err != nil {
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
			s.auditWrite(ctx, audit.Entry{Action: "speedtest.settings", TargetType: "speedtest",
				Details: map[string]any{"max_results": in.Body.MaxResults, "max_age_days": in.Body.MaxAgeDays, "deleted": n}})
			return &struct{ Body speedlog.Settings }{Body: in.Body}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getSpeedTest", Method: http.MethodGet, Path: "/speedtests/{id}", Tags: tags,
		Summary: "One result, with the page's timing log"},
		func(ctx context.Context, in *struct {
			ID uint64 `path:"id" minimum:"1"`
		}) (*struct{ Body speedlog.Result }, error) {
			if _, err := require(ctx, auth.PermSpeedTestsRead); err != nil {
				return nil, err
			}
			sv, err := svc()
			if err != nil {
				return nil, err
			}
			r, err := sv.Store.Get(ctx, in.ID)
			if err == speedlog.ErrNotFound {
				return nil, huma.Error404NotFound("no such result")
			}
			if err != nil {
				return nil, s.internal(err)
			}
			return &struct{ Body speedlog.Result }{Body: *r}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "deleteSpeedTest", Method: http.MethodDelete, Path: "/speedtests/{id}", Tags: tags,
		Summary: "Delete one result"},
		func(ctx context.Context, in *struct {
			ID uint64 `path:"id" minimum:"1"`
		}) (*struct{}, error) {
			if _, err := require(ctx, auth.PermSpeedTestsWrite); err != nil {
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
			s.auditWrite(ctx, audit.Entry{Action: "speedtest.delete", TargetType: "speedtest", TargetID: fmt.Sprint(in.ID)})
			return nil, nil
		})

	type delIn struct{ Body SpeedTestDeleteRequest }
	huma.Register(s.api, huma.Operation{OperationID: "deleteSpeedTests", Method: http.MethodPost, Path: "/speedtests/delete", Tags: tags,
		Summary: "Delete several results"},
		func(ctx context.Context, in *delIn) (*struct {
			Body struct {
				Deleted int `json:"deleted"`
			}
		}, error) {
			if _, err := require(ctx, auth.PermSpeedTestsWrite); err != nil {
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
			s.auditWrite(ctx, audit.Entry{Action: "speedtest.delete", TargetType: "speedtest", Details: map[string]any{"count": n}})
			out := &struct {
				Body struct {
					Deleted int `json:"deleted"`
				}
			}{}
			out.Body.Deleted = n
			return out, nil
		})
}

func nonNil(rs []speedlog.Result) []speedlog.Result {
	if rs == nil {
		return []speedlog.Result{}
	}
	return rs
}
