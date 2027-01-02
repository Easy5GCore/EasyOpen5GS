package api

// Network monitor (internal/netmon): a continuous monitor from the core toward
// one connected phone. It runs a long-running iperf3 client in one direction
// for throughput and a ping for round-trip time, jitter and loss, and streams
// per-second samples into a live snapshot the UI polls. Unlike Run test
// (internal/iperfrun, which it reuses for request validation and the iperf3
// command) it stores nothing: a continuous monitor is a live view only, and it
// runs until the user stops it or a safety cap is reached.

import (
	"context"
	"errors"
	"net/http"
	"net/netip"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/iperfrun"
	"github.com/Easy5GCore/EasyOpen5GS/internal/netmon"
)

// NewNetMon builds the monitor on the iperf3 result service (for the UE-pool
// and session lookups) and the plan in force (gateway addresses and limits).
func NewNetMon(d Deps) *netmon.Manager {
	c := netmon.Config{Log: d.Log}
	if d.IPerfLog != nil {
		c.InPools = d.IPerfLog.InPools
		c.Resolve = d.IPerfLog.Resolve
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
	return netmon.New(c)
}

// NetMonView is GET /netmon.
type NetMonView struct {
	Available bool               `json:"available" doc:"iperf3 is installed on this host"`
	Limits    iperfrun.RunLimits `json:"limits"`
	Targets   []IPerfTarget      `json:"targets" doc:"Sessions whose IPv4 address is in a UE pool of the plan in force"`
	Monitors  []netmon.Live      `json:"monitors" doc:"Monitors running now and the last finished ones, newest first"`
	Defaults  map[string]int     `json:"defaults" doc:"Values the form starts with: duration_s is the safety cap a monitor runs to when none is asked for"`
}

// netmonTargets lists the connected UEs a monitor can run toward; busy reflects
// a running monitor (not a Run test). It mirrors iperfTargets.
func (s *Server) netmonTargets(ctx context.Context, m *netmon.Manager) []IPerfTarget {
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

func (s *Server) registerNetMon() {
	tags := []string{"netmon"}
	mgr := func() (*netmon.Manager, error) {
		if s.d.NetMon == nil {
			return nil, huma.Error503ServiceUnavailable("the network monitor is not configured")
		}
		return s.d.NetMon, nil
	}

	huma.Register(s.api, huma.Operation{OperationID: "getNetMon", Method: http.MethodGet, Path: "/netmon", Tags: tags,
		Summary: "Connected UEs a network monitor can run toward, the limits, and the monitors running now",
		Description: "The network monitor runs a continuous one-way iperf3 throughput test and a ping (for round-trip time, jitter and loss) " +
			"toward a connected phone, and streams per-second samples for a live chart. The phone must run an iperf3 server app. Poll GET /netmon/{id} " +
			"about once a second while a monitor runs. Limits are the iperf3 plan's longest test and bit rate limit when set, else the built-in bounds."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body NetMonView }, error) {
			if _, err := require(ctx, auth.PermNetMonRead); err != nil {
				return nil, err
			}
			m, err := mgr()
			if err != nil {
				return nil, err
			}
			return &struct{ Body NetMonView }{Body: NetMonView{Available: m.Available(), Limits: m.Limits(ctx), Targets: s.netmonTargets(ctx, m),
				Monitors: m.List(), Defaults: map[string]int{"duration_s": m.Cap(ctx)}}}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "startNetMon", Method: http.MethodPost, Path: "/netmon/start", Tags: tags,
		Summary: "Start a continuous network monitor from the core toward a connected phone",
		Description: "Runs iperf3 -c <UE address> in one direction (download: the core sends; upload: the phone's server sends, iperf3 -R) and a ping, " +
			"both bound to the gateway address of the UE's data network. The target must be an IPv4 address inside a UE pool that a live session holds; " +
			"one monitor per UE at a time and a cap on monitors at once. It runs until you stop it with POST /netmon/{id}/stop, or until the safety cap. " +
			"Follow it with GET /netmon/{id} for live samples; nothing is stored.",
		DefaultStatus: http.StatusAccepted},
		func(ctx context.Context, in *struct{ Body netmon.StartRequest }) (*struct{ Body netmon.Live }, error) {
			p, err := require(ctx, auth.PermNetMonRun)
			if err != nil {
				return nil, err
			}
			m, err := mgr()
			if err != nil {
				return nil, err
			}
			mon, err := m.Start(ctx, in.Body, p.Username)
			details := map[string]any{"ip": in.Body.IP, "protocol": in.Body.Protocol, "direction": in.Body.Direction,
				"rate_mbit": in.Body.RateMbit, "duration_s": in.Body.DurationS, "streams": in.Body.Streams}
			if err != nil {
				details["error"] = err.Error()
				s.auditWrite(ctx, audit.Entry{Action: "netmon.start", TargetType: "netmon", TargetID: in.Body.IP, Result: audit.ResultFailure, Details: details})
				var fe *iperfrun.FieldError
				switch {
				case errors.As(err, &fe):
					return nil, huma.Error422UnprocessableEntity(fe.Error())
				case errors.Is(err, iperfrun.ErrNoSession):
					return nil, huma.Error422UnprocessableEntity("ip: no live UE session in a UE pool holds that address")
				case errors.Is(err, iperfrun.ErrBusy):
					return nil, huma.Error409Conflict("a monitor to that UE is already running")
				case errors.Is(err, iperfrun.ErrTooMany):
					return nil, huma.Error429TooManyRequests("too many monitors are running; stop one first")
				case errors.Is(err, iperfrun.ErrUnavailable):
					return nil, huma.Error503ServiceUnavailable("iperf3 is not installed on this host")
				}
				return nil, s.internal(err)
			}
			details["id"] = mon.ID
			s.auditWrite(ctx, audit.Entry{Action: "netmon.start", TargetType: "netmon", TargetID: mon.ID, Details: details})
			return &struct{ Body netmon.Live }{Body: *mon}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "stopNetMon", Method: http.MethodPost, Path: "/netmon/{id}/stop", Tags: tags,
		Summary:     "Stop a running network monitor",
		Description: "Both commands are signalled and the monitor is marked aborted (stopped by the user)."},
		func(ctx context.Context, in *struct {
			ID string `path:"id" pattern:"^[0-9a-f]{12}$"`
		}) (*struct{ Body netmon.Live }, error) {
			p, err := require(ctx, auth.PermNetMonRun)
			if err != nil {
				return nil, err
			}
			m, err := mgr()
			if err != nil {
				return nil, err
			}
			mon, err := m.Stop(in.ID, p.Username)
			if errors.Is(err, iperfrun.ErrNotFound) {
				return nil, huma.Error404NotFound("no such monitor")
			}
			if err != nil {
				return nil, s.internal(err)
			}
			s.auditWrite(ctx, audit.Entry{Action: "netmon.stop", TargetType: "netmon", TargetID: mon.ID, Details: map[string]any{"ip": mon.IP}})
			return &struct{ Body netmon.Live }{Body: *mon}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getNetMonRun", Method: http.MethodGet, Path: "/netmon/{id}", Tags: tags,
		Summary: "One monitor: its state and the latest per-second samples"},
		func(ctx context.Context, in *struct {
			ID string `path:"id" pattern:"^[0-9a-f]{12}$"`
		}) (*struct{ Body netmon.Live }, error) {
			if _, err := require(ctx, auth.PermNetMonRead); err != nil {
				return nil, err
			}
			m, err := mgr()
			if err != nil {
				return nil, err
			}
			mon, err := m.Get(in.ID)
			if err != nil {
				return nil, huma.Error404NotFound("no such monitor")
			}
			return &struct{ Body netmon.Live }{Body: *mon}, nil
		})
}
