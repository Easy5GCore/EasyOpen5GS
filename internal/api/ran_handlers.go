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

	"github.com/paulmataruso/easyopen5gs/internal/auth"
	"github.com/paulmataruso/easyopen5gs/internal/nfstatus"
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
			return &struct{ Body *nfstatus.RANState }{Body: svc.RAN(ctx, p.Can(auth.PermSubscribersRead))}, nil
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
