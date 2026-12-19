package api

// Run test (internal/iperfrun): the core's own iperf3 client toward a phone
// that runs an iperf3 server app. The client sets the rate (-b), so the UI
// controls it in both directions. The core starts the client itself (no
// shell, validated numbers and an address of a live UE session only), reads
// its JSON stream into the live view and stores the result with
// initiated_by core.

import (
	"context"
	"errors"
	"net/http"
	"net/netip"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/iperfrun"
)

// NewIPerfRun builds the runner on the iperf3 result service: the UE pools
// and gateway addresses of the plan in force, and its iperf3 limits.
func NewIPerfRun(d Deps) *iperfrun.Manager {
	c := iperfrun.Config{Sink: d.IPerfLog, Log: d.Log}
	if d.IPerfLog == nil {
		c.Sink = nil
	}
	if d.Core != nil {
		c.Gateway = func(ctx context.Context, ip netip.Addr) (string, string, bool) {
			for _, p := range d.Core.CorePools(ctx) {
				if pf, err := netip.ParsePrefix(p.Subnet); err == nil && pf.Contains(ip) && p.Gateway != "" {
					return p.Gateway, p.DNN, true
				}
			}
			return "", "", false
		}
		c.Limits = func(ctx context.Context) iperfrun.RunLimits {
			st, err := d.Core.Load(ctx)
			if err != nil || st == nil || st.Applied == nil {
				return iperfrun.DefaultLimits()
			}
			return iperfrun.RunLimits{MaxDurationS: st.Applied.IPerf.MaxDuration, MaxRateMbit: st.Applied.IPerf.BitrateLimit}
		}
	}
	return iperfrun.New(c)
}

// IPerfTarget is a connected UE the core can run a test toward.
type IPerfTarget struct {
	IMSI       string   `json:"imsi"`
	MSISDN     []string `json:"msisdn"`
	DeviceName string   `json:"device_name" doc:"The phone's name as EasyIMS reported it over the link; empty when unknown"`
	DNN        string   `json:"dnn"`
	IP         string   `json:"ip" doc:"The session's IPv4 address, the test's target"`
	RAT        string   `json:"rat" enum:"4g,5g,wifi"`
	State      string   `json:"state" doc:"The session's user-plane state at the SMF: active, inactive (the phone is idle; the first packets page it) or unknown"`
	Gateway    string   `json:"gateway" doc:"The core's address the client binds for this data network"`
	Busy       bool     `json:"busy" doc:"A test to this UE is running"`
}

// IPerfRunTargets is GET /iperf/run/targets.
type IPerfRunTargets struct {
	Available bool               `json:"available" doc:"iperf3 is installed on this host"`
	Limits    iperfrun.RunLimits `json:"limits"`
	Targets   []IPerfTarget      `json:"targets" doc:"Sessions whose IPv4 address is in a UE pool of the plan in force"`
	Runs      []iperfrun.Run     `json:"runs" doc:"Running tests and the last finished ones, newest first"`
	Defaults  map[string]int     `json:"defaults" doc:"Values the form starts with: port, duration_s, streams"`
}

func (s *Server) iperfTargets(ctx context.Context, m *iperfrun.Manager) []IPerfTarget {
	out := []IPerfTarget{}
	if s.d.SubsStatus.Status == nil || s.d.IPerfLog == nil || m == nil {
		return out
	}
	names := map[string]string{}
	if s.d.Link != nil {
		if v, err := s.d.Link.DevicesView(ctx); err == nil && v != nil {
			for _, dev := range v.Devices {
				names[dev.IMSI] = dev.Name
			}
		}
	}
	st := s.d.SubsStatus.Status.RAN(ctx, true)
	if st == nil {
		return out
	}
	for _, u := range st.UEs {
		for _, x := range u.Sessions {
			ip, err := netip.ParseAddr(x.IPv4)
			if err != nil || !s.d.IPerfLog.InPools(ctx, ip) {
				continue
			}
			gw, _, _ := m.GatewayFor(ctx, ip.Unmap())
			if gw == "" {
				continue
			}
			ms := append([]string{}, u.MSISDN...)
			out = append(out, IPerfTarget{IMSI: u.IMSI, MSISDN: ms, DeviceName: names[u.IMSI], DNN: x.DNN, IP: ip.Unmap().String(), RAT: u.RAT,
				State: x.State, Gateway: gw, Busy: m.Busy(ip.Unmap().String())})
		}
	}
	return out
}

func (s *Server) registerIPerfRun() {
	tags := []string{"iperf"}
	mgr := func() (*iperfrun.Manager, error) {
		if s.d.IPerfRun == nil || s.d.IPerfLog == nil {
			return nil, huma.Error503ServiceUnavailable("the iperf3 test runner is not configured")
		}
		return s.d.IPerfRun, nil
	}

	huma.Register(s.api, huma.Operation{OperationID: "getIPerfRunTargets", Method: http.MethodGet, Path: "/iperf/run/targets", Tags: tags,
		Summary: "Connected UEs the core can run an iperf3 test toward, the limits, and the tests running now",
		Description: "The phone must run an iperf3 server app (several Android apps have a server mode) on the port given to Run test. " +
			"Limits are the iperf3 plan's longest test and bit rate limit when set, else the built-in bounds."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body IPerfRunTargets }, error) {
			if _, err := require(ctx, auth.PermIPerfRead); err != nil {
				return nil, err
			}
			m, err := mgr()
			if err != nil {
				return nil, err
			}
			return &struct{ Body IPerfRunTargets }{Body: IPerfRunTargets{Available: m.Available(), Limits: m.Limits(ctx), Targets: s.iperfTargets(ctx, m),
				Runs: m.List(), Defaults: map[string]int{"port": iperfrun.DefaultPort, "duration_s": iperfrun.DefaultDuration, "streams": 1}}}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "startIPerfRun", Method: http.MethodPost, Path: "/iperf/run", Tags: tags,
		Summary: "Run an iperf3 test from the core toward a connected phone's iperf3 server",
		Description: "Runs iperf3 -c <UE address> bound to the gateway address of the UE's data network. download: the core sends at the rate (-b); " +
			"upload: the phone's server sends at the rate (-R). The target must be an IPv4 address inside a UE pool that a live session holds; one test per UE at a time " +
			"and a cap on tests at once. Follow it with GET /iperf/live (it carries run_id); the result is stored with initiated_by core.",
		DefaultStatus: http.StatusAccepted},
		func(ctx context.Context, in *struct{ Body iperfrun.RunRequest }) (*struct{ Body iperfrun.Run }, error) {
			p, err := require(ctx, auth.PermIPerfRun)
			if err != nil {
				return nil, err
			}
			m, err := mgr()
			if err != nil {
				return nil, err
			}
			run, err := m.Start(ctx, in.Body, p.Username)
			details := map[string]any{"ip": in.Body.IP, "port": in.Body.Port, "protocol": in.Body.Protocol, "direction": in.Body.Direction,
				"rate_mbit": in.Body.RateMbit, "duration_s": in.Body.Duration, "streams": in.Body.Streams}
			if err != nil {
				details["error"] = err.Error()
				s.auditWrite(ctx, audit.Entry{Action: "iperf.run", TargetType: "iperf", TargetID: in.Body.IP, Result: audit.ResultFailure, Details: details})
				var fe *iperfrun.FieldError
				switch {
				case errors.As(err, &fe):
					return nil, huma.Error422UnprocessableEntity(fe.Error())
				case errors.Is(err, iperfrun.ErrNoSession):
					return nil, huma.Error422UnprocessableEntity("ip: no live UE session in a UE pool holds that address")
				case errors.Is(err, iperfrun.ErrBusy):
					return nil, huma.Error409Conflict("a test to that UE is already running")
				case errors.Is(err, iperfrun.ErrTooMany):
					return nil, huma.Error429TooManyRequests("too many tests are running; wait for one to finish")
				case errors.Is(err, iperfrun.ErrUnavailable):
					return nil, huma.Error503ServiceUnavailable("iperf3 is not installed on this host")
				}
				return nil, s.internal(err)
			}
			details["run"] = run.ID
			s.auditWrite(ctx, audit.Entry{Action: "iperf.run", TargetType: "iperf", TargetID: run.ID, Details: details})
			return &struct{ Body iperfrun.Run }{Body: *run}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "stopIPerfRun", Method: http.MethodPost, Path: "/iperf/run/{id}/stop", Tags: tags,
		Summary:     "Stop a test the core is running",
		Description: "iperf3 gets an interrupt and the test is stored as aborted (stopped by the user)."},
		func(ctx context.Context, in *struct {
			ID string `path:"id" pattern:"^[0-9a-f]{12}$"`
		}) (*struct{ Body iperfrun.Run }, error) {
			p, err := require(ctx, auth.PermIPerfRun)
			if err != nil {
				return nil, err
			}
			m, err := mgr()
			if err != nil {
				return nil, err
			}
			run, err := m.Stop(in.ID, p.Username)
			if errors.Is(err, iperfrun.ErrNotFound) {
				return nil, huma.Error404NotFound("no such run")
			}
			if err != nil {
				return nil, s.internal(err)
			}
			s.auditWrite(ctx, audit.Entry{Action: "iperf.run.stop", TargetType: "iperf", TargetID: run.ID, Details: map[string]any{"ip": run.IP}})
			return &struct{ Body iperfrun.Run }{Body: *run}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getIPerfRun", Method: http.MethodGet, Path: "/iperf/run/{id}", Tags: tags,
		Summary: "One run: its state, and the stored result's ID once it is done"},
		func(ctx context.Context, in *struct {
			ID string `path:"id" pattern:"^[0-9a-f]{12}$"`
		}) (*struct{ Body iperfrun.Run }, error) {
			if _, err := require(ctx, auth.PermIPerfRead); err != nil {
				return nil, err
			}
			m, err := mgr()
			if err != nil {
				return nil, err
			}
			run, err := m.Get(in.ID)
			if err != nil {
				return nil, huma.Error404NotFound("no such run")
			}
			return &struct{ Body iperfrun.Run }{Body: *run}, nil
		})
}
