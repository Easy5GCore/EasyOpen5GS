package api

// Subscriber endpoints: Open5GS subscribers in MongoDB (internal/subscribers).
// Keys are masked except on the audited keys endpoint and are never logged.

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
	"github.com/Easy5GCore/EasyOpen5GS/internal/nfstatus"
	"github.com/Easy5GCore/EasyOpen5GS/internal/provision"
	"github.com/Easy5GCore/EasyOpen5GS/internal/subscribers"
)

// SubsStatusDeps are the subscriber store and the core-status reader.
type SubsStatusDeps struct {
	Subscribers *subscribers.Store
	Status      *nfstatus.Service
}

// NewSubsStatus builds the subscriber store (MongoDB at mongoURI, "" =
// mongodb://localhost/open5gs) and the core-status reader. sites gives the
// applied core plan (the provisioner; nil until it exists).
func NewSubsStatus(mongoURI string, agent *agentapi.Client, net *network.Service, sites nfstatus.SiteSource) SubsStatusDeps {
	var ag nfstatus.Agent
	if agent != nil {
		ag = agent
	}
	var rt nfstatus.Routing
	if net != nil {
		rt = net
	}
	st := subscribers.New(mongoURI)
	if sites != nil {
		st.SetDNNPurposes(dnnPurposes(sites))
	}
	return SubsStatusDeps{Subscribers: st, Status: nfstatus.New(ag, rt, sites)}
}

// dnnPurposes reads each DNN's purpose (core.DNN.Purpose) from the core
// plan in force, else from the draft: what subscriber sessions on it
// default to (an IMS DNN: QCI/5QI 5, ARP 1).
func dnnPurposes(sites nfstatus.SiteSource) func(ctx context.Context) map[string]string {
	type drafts interface {
		Load(ctx context.Context) (*provision.State, error)
	}
	return func(ctx context.Context) map[string]string {
		if a, ok := sites.Applied(); ok && a != nil {
			return core.DNNPurposes(*a)
		}
		if d, ok := sites.(drafts); ok {
			if st, err := d.Load(ctx); err == nil && st != nil {
				return core.DNNPurposes(st.Site)
			}
		}
		return nil
	}
}

// registerSubscribersAndCoreStatus registers the subscriber and
// core-status endpoints.
func (s *Server) registerSubscribersAndCoreStatus() {
	s.registerSubscribers()
	s.registerCoreStatus()
}

// subsErr maps store errors to HTTP errors (messages carry no keys).
func (s *Server) subsErr(err error) error {
	var v subscribers.ValidationError
	switch {
	case errors.As(err, &v):
		details := make([]error, 0, len(v))
		for _, e := range v {
			details = append(details, &huma.ErrorDetail{Location: "body." + e.Field, Message: e.Message})
		}
		return problem(http.StatusUnprocessableEntity, "subscriber.invalid", "the subscriber is not valid: "+v.Error(), details...)
	case errors.Is(err, subscribers.ErrNotFound):
		return problem(http.StatusNotFound, "subscriber.not_found", subscribers.ErrNotFound.Error())
	case errors.Is(err, subscribers.ErrExists):
		return problem(http.StatusConflict, "subscriber.exists", subscribers.ErrExists.Error())
	case errors.Is(err, subscribers.ErrPreconditionFailed):
		return problem(http.StatusPreconditionFailed, "precondition_failed", subscribers.ErrPreconditionFailed.Error())
	case errors.Is(err, subscribers.ErrUnavailable):
		s.d.Log.Warn("subscriber store unavailable", "err", err)
		return withRetryAfter(problem(http.StatusServiceUnavailable, "subscriber.store_unavailable",
			"MongoDB is not reachable (mongodb://localhost/open5gs); is mongod running?"), 10)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return withRetryAfter(problem(http.StatusServiceUnavailable, "subscriber.store_unavailable", "MongoDB did not answer in time"), 10)
	}
	return s.internal(err)
}

func (s *Server) subStore() (*subscribers.Store, error) {
	if s.d.SubsStatus.Subscribers == nil {
		return nil, huma.Error503ServiceUnavailable("the subscriber store is not configured")
	}
	return s.d.SubsStatus.Subscribers, nil
}

type subscriberPath struct {
	IMSI string `path:"imsi" pattern:"^[0-9]{6,15}$" doc:"The subscriber's IMSI"`
}

type subscriberOut struct {
	// ETag is the subscriber's entity tag: send it back as If-Match on PUT
	// or DELETE to refuse the write when someone changed it meanwhile.
	ETag string `header:"ETag" doc:"Entity tag of the subscriber as returned (keys masked); send it as If-Match on PUT/DELETE"`
	Body *subscribers.Subscriber
}

// subOut answers with a subscriber and its entity tag.
func subOut(sub *subscribers.Subscriber) *subscriberOut {
	return &subscriberOut{ETag: subscribers.ETag(sub), Body: sub}
}

// SubscriberSessionDefault is what a new session gets for the fields left
// out.
type SubscriberSessionDefault struct {
	Type             int              `json:"type" doc:"1 IPv4, 2 IPv6, 3 IPv4v6" example:"3"`
	QCI              int              `json:"qci" doc:"QCI / 5QI" example:"5"`
	ARPPriority      int              `json:"arp_priority" doc:"ARP priority level, 1 (highest) to 15" example:"1"`
	ARPCapability    int              `json:"arp_capability" doc:"Pre-emption capability: 1 disabled, 2 enabled" example:"1"`
	ARPVulnerability int              `json:"arp_vulnerability" doc:"Pre-emption vulnerability: 1 disabled, 2 enabled" example:"1"`
	AMBR             subscribers.AMBR `json:"ambr" doc:"Session AMBR"`
	AMBRULMbps       float64          `json:"ambr_ul_mbps" doc:"Session AMBR uplink, Mbit/s" example:"10"`
	AMBRDLMbps       float64          `json:"ambr_dl_mbps" doc:"Session AMBR downlink, Mbit/s" example:"10"`
}

// SubscriberDNNDefaults is one DNN of the core plan with its purpose and
// session defaults.
type SubscriberDNNDefaults struct {
	Purpose string                   `json:"purpose" enum:",ims,ut,wifi" doc:"What the DNN is for: empty = data; ims = IMS signalling; ut = XCAP/Ut; wifi = the trusted Wi-Fi (TWAG, S2a) pool" example:"ims"`
	Session SubscriberSessionDefault `json:"session"`
}

// SubscriberSessionDefaults are the session defaults of every DNN.
type SubscriberSessionDefaults struct {
	Default SubscriberSessionDefault         `json:"default" doc:"A session on a DNN not listed in dnns (a DNN named ims counts as the IMS one)"`
	DNNs    map[string]SubscriberDNNDefaults `json:"dnns" doc:"The core plan's DNNs (the plan in force, else the draft), by name"`
}

func sessionDefaultOf(d subscribers.SubscriberSessionInput) SubscriberSessionDefault {
	return SubscriberSessionDefault{Type: d.Type, QCI: d.QCI, ARPPriority: d.ARPPriority, ARPCapability: d.ARPCapability,
		ARPVulnerability: d.ARPVulnerability, AMBR: *d.AMBR, AMBRULMbps: d.AMBRULMbps, AMBRDLMbps: d.AMBRDLMbps}
}

func (s *Server) registerSubscribers() {
	tags := []string{"subscribers"}
	read := func(ctx context.Context) (*subscribers.Store, error) {
		if _, err := require(ctx, auth.PermSubscribersRead); err != nil {
			return nil, err
		}
		return s.subStore()
	}
	write := func(ctx context.Context) (*subscribers.Store, error) {
		if _, err := require(ctx, auth.PermSubscribersWrite); err != nil {
			return nil, err
		}
		return s.subStore()
	}

	type listIn struct {
		Q      string `query:"q" maxLength:"16" doc:"IMSI or MSISDN prefix (digits)"`
		DNN    string `query:"dnn" maxLength:"100" doc:"Only subscribers with a session on this DNN"`
		Slice  string `query:"slice" maxLength:"10" doc:"Only subscribers with this slice: 1 (SST 1, no SD) or 1:000001"`
		Status string `query:"status" enum:"granted,barred," doc:"granted (service granted) or barred (operator determined barring)"`
		Offset int    `query:"offset" minimum:"0" default:"0"`
		Limit  int    `query:"limit" minimum:"1" maximum:"1000" default:"100"`
	}
	type listOut struct {
		Body struct {
			Items []subscribers.SubscriberSummary `json:"items"`
			Total int                             `json:"total"`
		}
	}
	huma.Register(s.api, huma.Operation{OperationID: "listSubscribers", Method: http.MethodGet, Path: "/subscribers",
		Summary: "List subscribers (search by IMSI or MSISDN prefix; filter by DNN, slice, status)", Tags: tags},
		func(ctx context.Context, in *listIn) (*listOut, error) {
			st, err := read(ctx)
			if err != nil {
				return nil, err
			}
			f := subscribers.ListFilter{Prefix: in.Q, DNN: in.DNN, Status: in.Status}
			if in.Slice != "" {
				sst, sd, ok := subscribers.ParseSlice(in.Slice)
				if !ok {
					return nil, huma.Error422UnprocessableEntity("slice must be an SST (1-255), optionally :SD (6 hex digits)")
				}
				f.SST, f.SD, f.SliceSet = sst, sd, true
			}
			items, total, err := st.List(ctx, f, in.Offset, in.Limit)
			if err != nil {
				return nil, s.subsErr(err)
			}
			out := &listOut{}
			out.Body.Items, out.Body.Total = items, total
			return out, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getSubscriberSessionDefaults", Method: http.MethodGet, Path: "/subscribers/session-defaults",
		Summary: "What a new session gets for the QoS fields it leaves out, per DNN of the core plan",
		Description: "The server fills a session's left-out qci, arp_priority and session AMBR from its DNN's purpose (core plan dnns[].purpose): " +
			"on the IMS DNN (purpose ims) QCI/5QI 5, ARP priority 1 and 10 Mbit/s, the defaults IMS signalling needs; on every other DNN QCI 9, ARP 8 and 1 Gbit/s. " +
			"Pre-emption capability and vulnerability default to 1 (disabled) and type to 3 (IPv4v6) everywhere. " +
			"POST /subscribers, PUT /subscribers/{imsi} and the CSV import apply exactly these; the web form shows them before saving. " +
			"Example: `{\"default\":{\"type\":3,\"qci\":9,\"arp_priority\":8,...},\"dnns\":{\"internet\":{\"purpose\":\"\",...},\"ims\":{\"purpose\":\"ims\",\"session\":{\"qci\":5,\"arp_priority\":1,...}}}}`.",
		Tags: tags},
		func(ctx context.Context, _ *struct{}) (*struct{ Body SubscriberSessionDefaults }, error) {
			st, err := read(ctx)
			if err != nil {
				return nil, err
			}
			out := SubscriberSessionDefaults{Default: sessionDefaultOf(subscribers.SessionDefaults(subscribers.PurposeData)),
				DNNs: map[string]SubscriberDNNDefaults{}}
			purposes := st.Purposes(ctx)
			for name := range purposes {
				p := subscribers.PurposeOf(purposes, name)
				out.DNNs[name] = SubscriberDNNDefaults{Purpose: p, Session: sessionDefaultOf(subscribers.SessionDefaults(p))}
			}
			return &struct{ Body SubscriberSessionDefaults }{Body: out}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getSubscriberFacets", Method: http.MethodGet, Path: "/subscribers/facets",
		Summary: "Subscriber counts per DNN, slice and status (the list's filters)", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*struct{ Body *subscribers.SubscriberFacets }, error) {
			st, err := read(ctx)
			if err != nil {
				return nil, err
			}
			f, err := st.Facets(ctx)
			if err != nil {
				return nil, s.subsErr(err)
			}
			return &struct{ Body *subscribers.SubscriberFacets }{Body: f}, nil
		})

	type bulkIn struct {
		Body struct {
			IMSIs []string `json:"imsis" minItems:"1" maxItems:"10000" doc:"The subscribers' IMSIs"`
		}
	}
	huma.Register(s.api, huma.Operation{OperationID: "deleteSubscribers", Method: http.MethodPost, Path: "/subscribers/delete",
		Summary: "Delete several subscribers (unknown IMSIs are reported, not errors)", Tags: tags},
		func(ctx context.Context, in *bulkIn) (*struct {
			Body *subscribers.SubscriberBulkResult
		}, error) {
			st, err := write(ctx)
			if err != nil {
				return nil, err
			}
			res, err := st.DeleteMany(ctx, in.Body.IMSIs)
			if res != nil && len(res.Deleted) > 0 {
				s.auditWrite(ctx, audit.Entry{Action: "subscriber.delete", TargetType: "subscriber",
					Details: map[string]any{"count": len(res.Deleted), "imsis": capList(res.Deleted, 200)}})
			}
			if err != nil {
				return nil, s.subsErr(err)
			}
			return &struct {
				Body *subscribers.SubscriberBulkResult
			}{Body: res}, nil
		})

	type exportIn struct {
		Body struct {
			IMSIs []string `json:"imsis" minItems:"1" maxItems:"10000" doc:"The subscribers' IMSIs"`
			Keys  bool     `json:"keys,omitempty" required:"false" doc:"Include K and OPc (needs subscribers.keys; audited)"`
		}
	}
	type exportOut struct {
		Body struct {
			CSV     string   `json:"csv" doc:"imsi,k,opc,amf,msisdn,dnns,sst,sd: the import format, one line per slice"`
			Missing []string `json:"missing" doc:"IMSIs that were not found"`
		}
	}
	huma.Register(s.api, huma.Operation{OperationID: "exportSubscribers", Method: http.MethodPost, Path: "/subscribers/export",
		Summary:     "Export subscribers as CSV in the import format (keys only on request, audited)",
		Description: "keys: true adds K and OPc and needs the subscribers.keys permission (403 forbidden without it); every export with keys is audited (subscriber.keys.export).",
		Tags:        tags},
		func(ctx context.Context, in *exportIn) (*exportOut, error) {
			st, err := read(ctx)
			if err != nil {
				return nil, err
			}
			if in.Body.Keys {
				if _, err := require(ctx, auth.PermSubscribersKeys); err != nil {
					return nil, err
				}
			}
			text, missing, err := st.Export(ctx, in.Body.IMSIs, in.Body.Keys)
			if err != nil {
				return nil, s.subsErr(err)
			}
			if in.Body.Keys {
				s.auditWrite(ctx, audit.Entry{Action: "subscriber.keys.export", TargetType: "subscriber",
					Details: map[string]any{"count": len(in.Body.IMSIs) - len(missing), "imsis": capList(in.Body.IMSIs, 200)}})
			}
			out := &exportOut{}
			out.Body.CSV, out.Body.Missing = text, missing
			return out, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getSubscriber", Method: http.MethodGet, Path: "/subscribers/{imsi}",
		Summary: "A subscriber (keys masked; see has_k/has_opc/has_op)",
		Description: "The ETag header is the subscriber's entity tag: send it back as If-Match on PUT or DELETE /subscribers/{imsi} so the write is refused (412 precondition_failed) when someone changed the subscriber meanwhile. " +
			"404 subscriber.not_found; 503 subscriber.store_unavailable when MongoDB is down.",
		Tags: tags},
		func(ctx context.Context, in *subscriberPath) (*subscriberOut, error) {
			st, err := read(ctx)
			if err != nil {
				return nil, err
			}
			sub, err := st.Get(ctx, in.IMSI)
			if err != nil {
				return nil, s.subsErr(err)
			}
			return subOut(sub), nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getSubscriberKeys", Method: http.MethodGet, Path: "/subscribers/{imsi}/keys",
		Summary:     "A subscriber's K, OPc, OP and AMF (audited)",
		Description: "Needs the subscribers.keys permission (admin and operator have it; tokens only when granted). Every read is audited (subscriber.keys.read).",
		Tags:        tags},
		func(ctx context.Context, in *subscriberPath) (*struct{ Body *subscribers.SubscriberKeys }, error) {
			if _, err := require(ctx, auth.PermSubscribersKeys); err != nil {
				return nil, err
			}
			st, err := s.subStore()
			if err != nil {
				return nil, err
			}
			k, err := st.Keys(ctx, in.IMSI)
			if err != nil {
				return nil, s.subsErr(err)
			}
			s.auditWrite(ctx, audit.Entry{Action: "subscriber.keys.read", TargetType: "subscriber", TargetID: in.IMSI})
			return &struct{ Body *subscribers.SubscriberKeys }{Body: k}, nil
		})

	type createIn struct {
		Body subscribers.SubscriberInput
	}
	huma.Register(s.api, huma.Operation{OperationID: "createSubscriber", Method: http.MethodPost, Path: "/subscribers",
		Summary: "Add a subscriber (OP-only input is stored as the derived OPc)",
		Description: "QoS fields a session leaves out get its DNN's defaults (GET /subscribers/session-defaults): on the IMS DNN QCI/5QI 5, ARP 1 and 10 Mbit/s; elsewhere QCI 9, ARP 8 and 1 Gbit/s. " +
			"409 subscriber.exists when the IMSI is taken; 422 subscriber.invalid with errors[].location per field. The answer carries the new subscriber's ETag.",
		Tags: tags, DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *createIn) (*subscriberOut, error) {
			st, err := write(ctx)
			if err != nil {
				return nil, err
			}
			sub, err := st.Create(ctx, in.Body)
			if err != nil {
				return nil, s.subsErr(err)
			}
			s.auditWrite(ctx, audit.Entry{Action: "subscriber.create", TargetType: "subscriber", TargetID: sub.IMSI,
				Details: subscriberDetails(sub)})
			return subOut(sub), nil
		})

	type updateIn struct {
		IMSI    string `path:"imsi" pattern:"^[0-9]{6,15}$" doc:"The subscriber's IMSI"`
		IfMatch string `header:"If-Match" doc:"Optional: the ETag of GET /subscribers/{imsi}; 412 precondition_failed when the stored subscriber no longer has it; * matches any existing subscriber"`
		Body    subscribers.SubscriberInput
	}
	huma.Register(s.api, huma.Operation{OperationID: "updateSubscriber", Method: http.MethodPut, Path: "/subscribers/{imsi}",
		Summary: "Replace a subscriber's settings (empty k/opc/op keep the stored keys; other fields are kept)",
		Description: "Optional If-Match (the ETag of GET /subscribers/{imsi}): 412 precondition_failed when the stored subscriber changed since. " +
			"QoS fields a session leaves out get its DNN's defaults (GET /subscribers/session-defaults). restart_hint is set when the slices or DNNs changed: " +
			"attached phones see the change only after the MME and AMF restart (POST /core/restart-mobility). 404 subscriber.not_found; 422 subscriber.invalid. " +
			"The answer carries the new ETag.",
		Tags: tags},
		func(ctx context.Context, in *updateIn) (*subscriberOut, error) {
			st, err := write(ctx)
			if err != nil {
				return nil, err
			}
			sub, err := st.UpdateIfMatch(ctx, in.IMSI, in.IfMatch, in.Body)
			if err != nil {
				return nil, s.subsErr(err)
			}
			d := subscriberDetails(sub)
			d["keys_changed"] = in.Body.K != "" || in.Body.OPc != "" || in.Body.OP != ""
			s.auditWrite(ctx, audit.Entry{Action: "subscriber.update", TargetType: "subscriber", TargetID: sub.IMSI, Details: d})
			return subOut(sub), nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "deleteSubscriber", Method: http.MethodDelete, Path: "/subscribers/{imsi}",
		Summary:     "Delete a subscriber",
		Description: "Optional If-Match (the ETag of GET /subscribers/{imsi}): 412 precondition_failed when the stored subscriber changed since. 404 subscriber.not_found.",
		Tags:        tags, DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *struct {
			IMSI    string `path:"imsi" pattern:"^[0-9]{6,15}$" doc:"The subscriber's IMSI"`
			IfMatch string `header:"If-Match" doc:"Optional: the ETag of GET /subscribers/{imsi}; 412 precondition_failed when the stored subscriber no longer has it; * matches any existing subscriber"`
		}) (*struct{}, error) {
			st, err := write(ctx)
			if err != nil {
				return nil, err
			}
			if err := st.DeleteIfMatch(ctx, in.IMSI, in.IfMatch); err != nil {
				return nil, s.subsErr(err)
			}
			s.auditWrite(ctx, audit.Entry{Action: "subscriber.delete", TargetType: "subscriber", TargetID: in.IMSI})
			return nil, nil
		})

	type importIn struct {
		Body struct {
			CSV string `json:"csv" doc:"CSV with the header imsi,k,opc,amf,msisdn,dnns,sst,sd in any order (msisdn and dnns ;-separated; only imsi is required; new subscribers need k and opc)"`
		}
	}
	huma.Register(s.api, huma.Operation{OperationID: "importSubscribers", Method: http.MethodPost, Path: "/subscribers/import",
		Summary: "Create or update subscribers from CSV (each line on its own)", Tags: tags, MaxBodyBytes: 32 << 20},
		func(ctx context.Context, in *importIn) (*struct {
			Body *subscribers.SubscriberImportResult
		}, error) {
			st, err := write(ctx)
			if err != nil {
				return nil, err
			}
			res, err := st.Import(ctx, in.Body.CSV)
			if err != nil {
				return nil, s.subsErr(err)
			}
			s.auditWrite(ctx, audit.Entry{Action: "subscriber.import", TargetType: "subscriber",
				Details: map[string]any{"created": res.Created, "updated": res.Updated, "errors": len(res.Errors)}})
			return &struct {
				Body *subscribers.SubscriberImportResult
			}{Body: res}, nil
		})
}

// capList keeps the first n items (audit details stay small).
func capList(l []string, n int) []string {
	if len(l) <= n {
		return l
	}
	return append(append([]string{}, l[:n]...), "...")
}

// subscriberDetails is what the audit log records of a subscriber (no keys).
func subscriberDetails(sub *subscribers.Subscriber) map[string]any {
	var slices, dnns []string
	for _, sl := range sub.Slices {
		k := ""
		if sl.SD != "" {
			k = ":" + sl.SD
		}
		slices = append(slices, strconv.Itoa(sl.SST)+k)
		for _, ss := range sl.Sessions {
			dnns = append(dnns, ss.DNN)
		}
	}
	return map[string]any{"msisdn": sub.MSISDN, "slices": slices, "dnns": dnns, "status": sub.SubscriberStatus,
		"odb": sub.OperatorDeterminedBarring, "access_mode": sub.NetworkAccessMode}
}
