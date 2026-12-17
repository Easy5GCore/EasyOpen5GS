package api

// GET /core/status: the core's live state, and GET /core/overview: the
// Overview page's figures (internal/nfstatus).

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/paulmataruso/easyopen5gs/internal/audit"
	"github.com/paulmataruso/easyopen5gs/internal/auth"
	"github.com/paulmataruso/easyopen5gs/internal/nfstatus"
)

func (s *Server) registerCoreStatus() {
	s.registerRAN()
	huma.Register(s.api, huma.Operation{OperationID: "getCoreStatus", Description: "Each NF's systemd unit state and listeners, the RAN counters (eNodeBs, gNodeBs, UEs, sessions), the HSS/PCRF Diameter counters, OSPF and BGP sessions. Read-only; cheap enough to poll every few seconds.", Method: http.MethodGet, Path: "/core/status",
		Summary: "Core status: NF units and listeners, RAN counters, OSPF", Tags: []string{"core"}},
		func(ctx context.Context, _ *struct{}) (*struct{ Body *nfstatus.CoreStatus }, error) {
			if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			svc := s.d.SubsStatus.Status
			if svc == nil {
				return nil, huma.Error503ServiceUnavailable("the core status reader is not configured")
			}
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			return &struct{ Body *nfstatus.CoreStatus }{Body: svc.Status(ctx)}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getCoreOverview", Description: "The Overview page in one call: the core status plus the last 24 hours of 4G attaches, 5G registrations, sessions and user-plane throughput, with trends against the previous period.", Method: http.MethodGet, Path: "/core/overview",
		Summary: "The Overview: core status plus the last 24 hours per access (4G attaches, 5G registrations, sessions, user plane) and trends",
		Tags:    []string{"core"}},
		func(ctx context.Context, _ *struct{}) (*struct{ Body *nfstatus.CoreOverview }, error) {
			if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			svc := s.d.SubsStatus.Status
			if svc == nil {
				return nil, huma.Error503ServiceUnavailable("the core status reader is not configured")
			}
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			return &struct{ Body *nfstatus.CoreOverview }{Body: svc.Overview(ctx)}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getCoreHealth", Description: "The core status plus, per network function, the crashes systemd recorded over the last 7 days and who acknowledged them. Health warns while an unacknowledged crash exists.", Method: http.MethodGet, Path: "/core/health",
		Summary: "Health: the core status and each network function's crashes over 7 days, with their acknowledgements",
		Tags:    []string{"core"}},
		func(ctx context.Context, _ *struct{}) (*struct{ Body *nfstatus.CoreHealth }, error) {
			if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			svc := s.d.SubsStatus.Status
			if svc == nil {
				return nil, huma.Error503ServiceUnavailable("the core status reader is not configured")
			}
			ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			return &struct{ Body *nfstatus.CoreHealth }{Body: svc.Health(ctx)}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "acknowledgeCoreCrashes", Description: "Acknowledges every crash of the listed network functions at or before the given time, so Health stops warning about them. Audited with the user.", Method: http.MethodPost, Path: "/core/health/crash-ack",
		Summary: "Acknowledge network functions' crashes: crashes at or before the time no longer make Health warn (audited)",
		Tags:    []string{"core"}},
		func(ctx context.Context, in *struct{ Body nfstatus.NFCrashAckInput }) (*struct {
			Body struct {
				Acks []nfstatus.NFCrashAck `json:"acks" doc:"The acknowledgements that changed"`
			}
		}, error) {
			if _, err := require(ctx, auth.PermConfigWrite); err != nil {
				return nil, err
			}
			svc := s.d.SubsStatus.Status
			if svc == nil {
				return nil, huma.Error503ServiceUnavailable("the core status reader is not configured")
			}
			actor := actorOf(ctx)
			acks, err := svc.AcknowledgeCrashes(ctx, in.Body, actor.Name, actor.ID)
			if errors.Is(err, nfstatus.ErrCrashAckInvalid) {
				return nil, huma.Error422UnprocessableEntity(err.Error())
			}
			if err != nil {
				return nil, s.internal(err)
			}
			for _, a := range acks {
				s.auditWrite(ctx, audit.Entry{Action: "core.crash_ack", TargetType: "unit", TargetID: a.Unit,
					Details: map[string]any{"through": a.Through, "note": a.Note}})
			}
			out := &struct {
				Body struct {
					Acks []nfstatus.NFCrashAck `json:"acks" doc:"The acknowledgements that changed"`
				}
			}{}
			out.Body.Acks = acks
			if out.Body.Acks == nil {
				out.Body.Acks = []nfstatus.NFCrashAck{}
			}
			return out, nil
		})
}
