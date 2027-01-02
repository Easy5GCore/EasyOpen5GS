package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyCore-HA/oscfg"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
)

// rebootDelaySeconds is how long after the answer the host goes down (the
// agent's transient unit waits this long, so the audit write and the HTTP
// answer finish first).
const rebootDelaySeconds = 5

// hostRebooter is the agent's reboot (the real one is *agentapi.Client).
type hostRebooter interface {
	Reboot(ctx context.Context, req agentapi.RebootRequest) (*agentapi.RebootResult, error)
}

// HostRebootInput is POST /system/reboot.
type HostRebootInput struct {
	Acknowledge bool   `json:"acknowledge" doc:"Must be true: confirms you know every phone loses its data sessions and calls, every eNB and gNB reconnects, and the web UI is unavailable until the host is back."`
	Reason      string `json:"reason,omitempty" doc:"Recorded in the audit log." maxLength:"200"`
	SwitchFirst bool   `json:"switch_first,omitempty" doc:"On the ACTIVE node of a pair: switch over first, wait until the peer is active, then reboot. A single node has no peer to hand over to (409 power.no_peer)."`
	Force       bool   `json:"force,omitempty" doc:"On the ACTIVE node of a pair, reboot without switching over first: the service is down until the standby takes over. Ignored with switch_first."`
}

// HostRebootResult is the answer: the reboot is scheduled, not done.
type HostRebootResult struct {
	ScheduledAt     time.Time `json:"scheduled_at" doc:"When the reboot was scheduled (UTC)."`
	SwitchedFirst   bool      `json:"switched_first" doc:"The pair was switched over before the reboot."`
	RebootInSeconds int       `json:"reboot_in_seconds" doc:"The host goes down this many seconds after the request."`
}

// lazyRebooter reaches the agent when there is one (the OpenAPI spec is built without).
type lazyRebooter struct{ s *Server }

func (l lazyRebooter) Reboot(ctx context.Context, req agentapi.RebootRequest) (*agentapi.RebootResult, error) {
	if l.s.d.Agent == nil {
		return nil, errors.New("the agent is not configured")
	}
	return l.s.d.Agent.Reboot(ctx, req)
}

func (s *Server) registerHostReboot() { s.registerHostRebootWith(lazyRebooter{s}) }

func (s *Server) registerHostRebootWith(b hostRebooter) {
	type out struct{ Body HostRebootResult }
	huma.Register(s.api, huma.Operation{OperationID: "rebootHost", Method: http.MethodPost, Path: "/system/reboot",
		Summary: "Reboot the host (scheduled five seconds out)",
		Description: "Schedules a reboot of the whole host with a transient systemd unit (easyopen5gs-reboot) that runs `systemctl reboot` " +
			"five seconds later, so the audit entry and this answer are written first. Every phone loses its data sessions and calls, " +
			"every eNB and gNB reconnects, and the web UI is unavailable until the host is back, usually one to two minutes. " +
			"acknowledge must be true. A second request while one is pending is answered with success and schedules nothing more. " +
			"On the ACTIVE node of a pair the call is refused (409 power.active_node) unless switch_first (switch over, wait until the peer is active, then reboot) or force is set. " +
			"Audited as os.reboot with the reason and whether a reboot was pending. Needs system.power (admin role only); works on a standby with the owner token.",
		Tags: []string{"system"}},
		func(ctx context.Context, in *struct{ Body HostRebootInput }) (*out, error) {
			if _, err := require(ctx, auth.PermSystemPower); err != nil {
				return nil, err
			}
			if !in.Body.Acknowledge {
				return nil, huma.Error422UnprocessableEntity("acknowledge must be true: a reboot drops every phone and the web UI until the host is back")
			}
			d := map[string]any{"reason": in.Body.Reason, "switch_first": in.Body.SwitchFirst, "force": in.Body.Force}
			dec, perr := s.prepPower(ctx, oscfg.Reboot, PowerBody{Acknowledge: true, Reason: in.Body.Reason, SwitchFirst: in.Body.SwitchFirst, Force: in.Body.Force})
			if perr != nil {
				s.auditWrite(ctx, audit.Entry{Action: "os.reboot", TargetType: "host", Result: audit.ResultDenied, Error: perr.Error(), Details: d})
				return nil, perr
			}
			res, err := b.Reboot(ctx, agentapi.RebootRequest{Reason: in.Body.Reason})
			if res != nil {
				d["reboot_required"] = res.RebootRequired
				d["already_pending"] = res.AlreadyPending
			}
			s.auditWrite(ctx, audit.Entry{Action: "os.reboot", TargetType: "host", Result: resultOf(err), Error: errText(err), Details: d})
			if err != nil {
				return nil, s.internal(err)
			}
			o := &out{}
			o.Body.ScheduledAt, o.Body.RebootInSeconds, o.Body.SwitchedFirst = res.ScheduledAt, rebootDelaySeconds, dec.SwitchOverFirst
			return o, nil
		})
}
