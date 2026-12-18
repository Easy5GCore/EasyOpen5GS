package api

// Radio access, live: GET /core/ran (radios, UEs, sessions per DNN),
// GET /core/ran/ues/{imsi} (one subscriber's live state) and
// GET /core/ue-lookup?ip= (the UE holding an address: EasyIMS maps a SIP
// REGISTER's source on the IMS DNN to its IMSI). All read the Open5GS info
// API (internal/nfstatus/info.go); nothing is written.

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/paulmataruso/easyopen5gs/internal/agentapi"
	"github.com/paulmataruso/easyopen5gs/internal/audit"
	"github.com/paulmataruso/easyopen5gs/internal/auth"
	"github.com/paulmataruso/easyopen5gs/internal/nfstatus"
	"github.com/paulmataruso/easyopen5gs/internal/ranblock"
)

// RANUEState is one subscriber's live state.
type RANUEState struct {
	IMSI      string                `json:"imsi"`
	CheckedAt string                `json:"checked_at"`
	Deployed  bool                  `json:"deployed"`
	Sources   []nfstatus.InfoSource `json:"sources"`
	// UEs are the contexts the MME and/or AMF hold for the IMSI (a UE on
	// 4G and 5G at once is two entries); empty when not attached.
	UEs []nfstatus.RANUE `json:"ues" doc:"The MME's and/or AMF's contexts for this IMSI; empty: neither holds one (not attached or registered)"`
	// Radios are the radios those contexts name.
	Radios []nfstatus.RANRadio `json:"radios" doc:"The radios serving it"`
}

func (s *Server) registerRAN() {
	s.registerRANBlockWith(lazyBlocker{s})
	huma.Register(s.api, huma.Operation{OperationID: "getCoreRAN", Method: http.MethodGet, Path: "/core/ran",
		Summary: "Radio access, live: connected eNodeBs and gNodeBs, attached UEs with their sessions, sessions per data network",
		Description: "Read from the Open5GS info API on the MME (/enb-info, /ue-info), AMF (/gnb-info, /ue-info) and SMF (/pdu-info), " +
			"at most 2 s old. sources says which lists answered. UEs need subscribers.read; without it ues is empty and ues_hidden true.",
		Tags: []string{"core"}},
		func(ctx context.Context, _ *struct{}) (*struct{ Body *nfstatus.RANState }, error) {
			p, err := require(ctx, auth.PermConfigRead)
			if err != nil {
				return nil, err
			}
			svc := s.d.SubsStatus.Status
			if svc == nil {
				return nil, huma.Error503ServiceUnavailable("the core status reader is not configured")
			}
			ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			st := svc.RAN(ctx, p.Can(auth.PermSubscribersRead))
			if s.d.Agent != nil {
				if b, err := s.d.Agent.RANBlock(ctx); err == nil {
					st.Block = b
				}
			}
			return &struct{ Body *nfstatus.RANState }{Body: st}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getCoreRANUE", Description: "One subscriber's live state from the MME and AMF: attached (4G) or registered (5G), the serving eNodeB/gNodeB and cell, and each session's DNN and UE address. 404 when the core doesn't know the IMSI.", Method: http.MethodGet, Path: "/core/ran/ues/{imsi}",
		Summary: "One subscriber's live state: attached (4G) / registered (5G), serving radio and cell, and each session's DNN and IP",
		Tags:    []string{"core"}},
		func(ctx context.Context, in *struct {
			IMSI string `path:"imsi" pattern:"^[0-9]{5,15}$" doc:"IMSI, digits only"`
		}) (*struct{ Body RANUEState }, error) {
			if _, err := require(ctx, auth.PermSubscribersRead); err != nil {
				return nil, err
			}
			svc := s.d.SubsStatus.Status
			if svc == nil {
				return nil, huma.Error503ServiceUnavailable("the core status reader is not configured")
			}
			ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			st := svc.RAN(ctx, true)
			out := RANUEState{IMSI: in.IMSI, CheckedAt: st.CheckedAt, Deployed: st.Deployed, Sources: st.Sources,
				UEs: []nfstatus.RANUE{}, Radios: []nfstatus.RANRadio{}}
			used := map[string]bool{}
			for _, u := range st.UEs {
				if u.IMSI != in.IMSI {
					continue
				}
				out.UEs = append(out.UEs, u)
				for _, r := range st.Radios {
					k := r.RAT + "/" + r.Address
					if r.RAT == u.RAT && r.ID == u.RadioID && u.RadioID != 0 && !used[k] {
						used[k] = true
						out.Radios = append(out.Radios, r)
					}
				}
			}
			return &struct{ Body RANUEState }{Body: out}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "lookupCoreUE", Method: http.MethodGet, Path: "/core/ue-lookup",
		Summary: "The UE holding an IP address: IMSI, MSISDN, access (4G/5G), data network, serving radio and cell",
		Description: "For EasyIMS: the source address of a SIP REGISTER on the IMS data network names the subscriber. " +
			"Matches a session's IPv4 address, or an IPv6 address inside its /64. 404 when no session holds the address. " +
			"MSISDNs come from the subscriber's MongoDB document (else the AMF).",
		Tags: []string{"core"}},
		func(ctx context.Context, in *struct {
			IP string `query:"ip" required:"true" doc:"The UE's IPv4 or IPv6 address"`
		}) (*struct{ Body nfstatus.UELookup }, error) {
			if _, err := require(ctx, auth.PermSubscribersRead); err != nil {
				return nil, err
			}
			l, err := s.ueLookup(ctx, in.IP)
			if err != nil {
				return nil, err
			}
			return &struct{ Body nfstatus.UELookup }{Body: *l}, nil
		})
}

// ueLookup finds the UE holding an address (GET /core/ue-lookup and, for
// EasyIMS through the link, GET /link/ue-lookup).
func (s *Server) ueLookup(ctx context.Context, ipText string) (*nfstatus.UELookup, error) {
	ip, err := netip.ParseAddr(strings.TrimSpace(ipText))
	if err != nil || ip.Zone() != "" {
		return nil, huma.Error422UnprocessableEntity("ip is not an IP address")
	}
	svc := s.d.SubsStatus.Status
	if svc == nil {
		return nil, huma.Error503ServiceUnavailable("the core status reader is not configured")
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	l, err := svc.LookupIP(ctx, ip)
	if errors.Is(err, nfstatus.ErrNoUE) {
		return nil, huma.Error404NotFound("no session holds " + ip.String())
	}
	if err != nil {
		return nil, s.internal(err)
	}
	if st := s.d.SubsStatus.Subscribers; st != nil {
		if sub, err := st.Get(ctx, l.IMSI); err == nil && sub != nil && len(sub.MSISDN) > 0 {
			l.MSISDN = append([]string{}, sub.MSISDN...)
		}
	}
	return l, nil
}

// ranBlocker is the agent's radio block (the real one is *agentapi.Client).
type ranBlocker interface {
	RANBlock(ctx context.Context) (*ranblock.BlockState, error)
	SetRANBlock(ctx context.Context, in agentapi.RANBlockRequest) (*ranblock.BlockState, error)
}

// RANBlockInput is PUT /core/ran/block.
type RANBlockInput struct {
	G4 *bool `json:"4g,omitempty" doc:"true: block 4G (drop S1AP, SCTP 36412, to the MME and restart it once); false: unblock; omitted: unchanged"`
	G5 *bool `json:"5g,omitempty" doc:"true: block 5G (drop NGAP, SCTP 38412, to the AMF and restart it once); false: unblock; omitted: unchanged"`
}

func (s *Server) registerRANBlockWith(b ranBlocker) {
	tags := []string{"core"}
	huma.Register(s.api, huma.Operation{OperationID: "getCoreRANBlock", Method: http.MethodGet, Path: "/core/ran/block",
		Summary: "The radio block: whether the radios' link to the MME (4G) and AMF (5G) is being dropped",
		Description: "Per RAT: blocked, since, by, the SCTP port and the NF, and in_force (the drop rule is loaded in the kernel now). " +
			"The block survives restarts of the API, agent and NFs, core deployments, network applies, upgrades and reboots.",
		Tags: tags},
		func(ctx context.Context, _ *struct{}) (*struct{ Body *ranblock.BlockState }, error) {
			if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			st, err := b.RANBlock(ctx)
			if err != nil {
				return nil, s.internal(err)
			}
			return &struct{ Body *ranblock.BlockState }{Body: st}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "setCoreRANBlock", Method: http.MethodPut, Path: "/core/ran/block",
		Summary: "Block or unblock the radios per RAT so they stop transmitting: drops S1AP (4G) / NGAP (5G) at the core",
		Description: "The core cannot switch a radio's RF off: it cuts the radios' signalling link instead, and commercial radios take " +
			"the cell out of service when that link is lost. 4G: inbound SCTP 36412 to the MME; 5G: inbound SCTP 38412 to the AMF, " +
			"dropped by the nftables table inet easyopen5gs_ranblock. Blocking a RAT restarts its NF once so the existing associations " +
			"close at once; phones on that RAT lose service. Unblocking only removes the rule: the radios set the link up again on " +
			"their own retry timers. A RAT left out of the body is unchanged. Idempotent. Needs services.control.",
		Tags: tags},
		func(ctx context.Context, in *struct{ Body RANBlockInput }) (*struct{ Body *ranblock.BlockState }, error) {
			p, err := require(ctx, auth.PermServicesControl)
			if err != nil {
				return nil, err
			}
			if in.Body.G4 == nil && in.Body.G5 == nil {
				return nil, huma.Error422UnprocessableEntity("give 4g and/or 5g")
			}
			by := p.Username
			st, err := b.SetRANBlock(ctx, agentapi.RANBlockRequest{G4: in.Body.G4, G5: in.Body.G5, By: by})
			d := map[string]any{}
			if in.Body.G4 != nil {
				d["4g"] = *in.Body.G4
			}
			if in.Body.G5 != nil {
				d["5g"] = *in.Body.G5
			}
			s.auditWrite(ctx, audit.Entry{Action: "core.ran_block", TargetType: "core", Result: resultOf(err), Error: errText(err), Details: d})
			if err != nil {
				return nil, s.internal(err)
			}
			return &struct{ Body *ranblock.BlockState }{Body: st}, nil
		})
}

// lazyBlocker reaches the agent when there is one (the OpenAPI spec is built without).
type lazyBlocker struct{ s *Server }

func (l lazyBlocker) RANBlock(ctx context.Context) (*ranblock.BlockState, error) {
	if l.s.d.Agent == nil {
		return nil, errors.New("the agent is not configured")
	}
	return l.s.d.Agent.RANBlock(ctx)
}

func (l lazyBlocker) SetRANBlock(ctx context.Context, in agentapi.RANBlockRequest) (*ranblock.BlockState, error) {
	if l.s.d.Agent == nil {
		return nil, errors.New("the agent is not configured")
	}
	return l.s.d.Agent.SetRANBlock(ctx, in)
}
