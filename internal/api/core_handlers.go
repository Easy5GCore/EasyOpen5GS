package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/provision"
)

// The core setup wizard's API: the host, the plan (draft and in force),
// address allocation, the deployment preview and the deployment job.

// CoreAllocateRequest asks for /32s from a service block.
type CoreAllocateRequest struct {
	Block    string            `json:"block" example:"203.0.113.0/27" doc:"Service block (CIDR), e.g. 203.0.113.0/27"`
	CoreType string            `json:"core_type" enum:"4g,5g,both" example:"both"`
	Keep     map[string]string `json:"keep,omitempty" required:"false" doc:"NF -> IPv4 addresses to keep (user overrides)"`
	Start    string            `json:"start,omitempty" required:"false" example:"10.10.51.30" doc:"L2 per-NF plan: allocate from this address of the block (the planner never assumes .1) and report BIND's address after the functions'. Empty: from the block's first host (L3)"`
	DNS      string            `json:"dns_address,omitempty" required:"false" doc:"BIND's address the plan has: kept when it is a free host of the block"`
	NTP      string            `json:"ntp_address,omitempty" required:"false" doc:"The NTP service address the plan has: kept when it is a free host of the block"`
}

// CoreAllocation is one /32 per enabled NF.
type CoreAllocation struct {
	Addresses map[string]string `json:"addresses" doc:"NF -> IPv4 address" example:"{\"amf\":\"203.0.113.1\",\"smf\":\"203.0.113.4\"}"`
	// DNSAddress is BIND's /32: the first free address after the NFs'.
	DNSAddress string `json:"dns_address" doc:"BIND's service address (/32), the first free address of the block after the NFs' (network.l3.dns_address gets it when empty); \"\" when the block has no room left"`
	// NTPAddress is the NTP service address the planner proposes.
	NTPAddress string         `json:"ntp_address" doc:"The NTP service address the planner proposes: the first free address of the block after the NFs' and BIND's; \"\" when the block has no room left"`
	Problems   []core.Problem `json:"problems"`
}

// CoreDeployRequest starts a deployment of the saved draft, or of an
// explicit site.
type CoreDeployRequest struct {
	AcknowledgeRisks []string   `json:"acknowledge_risks" doc:"IDs of the preview's network risks that were shown and accepted"`
	Overwrite        []string   `json:"overwrite,omitempty" required:"false" doc:"Files whose conflicting hand edits the rendering replaces (the preview's files with edits=conflict)"`
	Site             *core.Site `json:"site,omitempty" required:"false" doc:"Deploy this plan instead of the saved draft; the draft is kept untouched (API clients and automation)"`
	Expect           string     `json:"expect,omitempty" required:"false" example:"2f6d0c4e9a1b7c33" doc:"The preview's expect: deploy only if the plan is still exactly what was previewed (409 core.stale otherwise)"`
}

// CorePreviewRequest asks what deploying the draft (or a site) would do.
type CorePreviewRequest struct {
	Overwrite []string   `json:"overwrite,omitempty" required:"false" doc:"Files whose conflicting hand edits the rendering would replace"`
	Site      *core.Site `json:"site,omitempty" required:"false" doc:"Preview this plan instead of the saved draft (nothing is saved)"`
}

// CoreRestartMobilityRequest restarts the MME and AMF.
type CoreRestartMobilityRequest struct {
	Reason string `json:"reason,omitempty" required:"false" maxLength:"200" example:"APN list of 001010000000001 changed" doc:"Why (shown on the job), e.g. the subscriber whose APN/DNN changed"`
}

// CoreDeployResult is the deployment job.
type CoreDeployResult struct {
	JobID  uint64 `json:"job_id" example:"187" doc:"The job: GET /jobs/{id} (?wait=N long-polls until it finishes)"`
	Status string `json:"status" enum:"pending,running" example:"running" doc:"The job's status when the answer was sent"`
}

// coreJobOut is the uniform 202 answer of a job-starting operation.
type coreJobOut struct {
	Location string `header:"Location" doc:"The job: /api/v1/jobs/{id}"`
	Status   int
	Body     CoreDeployResult
}

func jobAccepted(id uint64) *coreJobOut {
	return &coreJobOut{Location: fmt.Sprintf("/api/v1/jobs/%d", id), Status: http.StatusAccepted, Body: CoreDeployResult{JobID: id, Status: "running"}}
}

// etagOf is a strong ETag of a JSON value.
func etagOf(v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return `"` + hex.EncodeToString(h[:8]) + `"`
}

// checkIfMatch: a stale If-Match is 412 (optional: without one the write
// is unconditional).
func checkIfMatch(ifMatch, current string) error {
	if ifMatch != "" && ifMatch != "*" && ifMatch != current {
		return problem(http.StatusPreconditionFailed, "precondition_failed", "the resource changed since you read it (ETag "+current+"): read it again and retry")
	}
	return nil
}

func (s *Server) coreUnavailable() error {
	return problem(http.StatusServiceUnavailable, "core.unavailable", "the core provisioner is not available")
}

// coreErr maps provisioner errors to problems with stable codes.
func (s *Server) coreErr(err error) error {
	var pe *provision.ProblemsError
	var re *provision.RisksError
	switch {
	case errors.As(err, &pe):
		var det []error
		for _, p := range pe.Problems {
			if p.Severity == core.SeverityError {
				det = append(det, &huma.ErrorDetail{Location: p.Field, Message: p.Message})
			}
		}
		return problem(http.StatusConflict, "core.plan_errors", "the core plan has errors; fix them and review again", det...)
	case errors.As(err, &re):
		var det []error
		for _, r := range re.Risks {
			det = append(det, &huma.ErrorDetail{Location: "body.acknowledge_risks", Message: r.Message, Value: r.ID})
		}
		return problem(http.StatusConflict, "core.risks_unacknowledged", "the network change has risks that must be acknowledged (acknowledge_risks)", det...)
	case errors.Is(err, provision.ErrBusy):
		return withRetryAfter(problem(http.StatusConflict, "core.busy", err.Error()), 30)
	case errors.Is(err, provision.ErrNetworkPending):
		return problem(http.StatusConflict, "core.network_pending", err.Error())
	case errors.Is(err, provision.ErrStale):
		return problem(http.StatusConflict, "core.stale", "the core plan or the host changed since the preview: preview again")
	case errors.Is(err, provision.ErrVersionNotFound):
		return problem(http.StatusNotFound, "core.version_not_found", err.Error())
	case strings.Contains(err.Error(), "a configuration change is already running"):
		return withRetryAfter(problem(http.StatusConflict, "core.busy", err.Error()), 30)
	case strings.Contains(err.Error(), "draft holds undeployed settings"):
		return problem(http.StatusConflict, "core.draft_pending", err.Error())
	}
	return s.agentErr(err)
}

func (s *Server) registerCore() {
	tags := []string{"core"}
	p := s.d.Core

	huma.Register(s.api, huma.Operation{OperationID: "getCoreHost", Method: http.MethodGet, Path: "/core/host",
		Summary: "This host's interfaces, installed software and Open5GS version, for the core setup wizard", Tags: tags,
		Description: "Interfaces with addresses, the default route, prerequisites, the installed Open5GS version and core_build: the " +
			"installed core's name, upstream version, build version and source commit (from the build stamp)."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body provision.Host }, error) {
			if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			if p == nil {
				return nil, s.coreUnavailable()
			}
			h, err := p.Host(ctx)
			if err != nil {
				return nil, s.coreErr(err)
			}
			return &struct{ Body provision.Host }{Body: *h}, nil
		})

	type cpuSuggestIn struct {
		Avoid       string `query:"avoid" doc:"CPUs the other function's workers are pinned to, comma separated (for example the UPF's list when asking for the SGW-U)" example:"4,5,6,7"`
		NF          string `query:"nf" enum:"upf,sgwu" doc:"The function asked for: its NIC's NUMA node comes first (default upf)"`
		Workers     int    `query:"workers" minimum:"0" maximum:"32" doc:"Workers wanted for nf; 0: up to four"`
		UPFWorkers  int    `query:"upf_workers" minimum:"0" maximum:"32" doc:"Workers wanted for the UPF in layout; 0: up to four"`
		SGWUWorkers int    `query:"sgwu_workers" minimum:"0" maximum:"32" doc:"Workers wanted for the SGW-U in layout; 0: up to four"`
	}
	huma.Register(s.api, huma.Operation{OperationID: "getCoreCPUSuggestion", Method: http.MethodGet, Path: "/core/cpu-suggestion",
		Summary: "A worker count and CPU list for a native SGW-U or UPF on this host", Tags: tags,
		Description: "Uses this host's physical cores and NUMA nodes (from /sys): one worker per physical core, on the NUMA node " +
			"of the function's NIC first. It leaves out the cores kept for the control plane (CPU 0's core and the next ones, " +
			"about a quarter of the CPUs on large hosts, CPU 0-1 on small ones), the CPUs the control plane is pinned to, and " +
			"the cores holding a CPU in avoid, and proposes up to four workers on neighbouring cores. For example, 12 CPUs " +
			"without SMT and the UPF on 4-7: the SGW-U gets 8-11. layout places both functions from scratch (Use suggested " +
			"layout on the System page). When the topology can't be read, the CPU count alone is used (topology false)."},
		func(ctx context.Context, in *cpuSuggestIn) (*struct{ Body provision.CPUSuggestion }, error) {
			if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			if p == nil {
				return nil, s.coreUnavailable()
			}
			var avoid []int
			for _, f := range strings.Split(in.Avoid, ",") {
				if f = strings.TrimSpace(f); f == "" {
					continue
				}
				n, err := strconv.Atoi(f)
				if err != nil || n < 0 || n > 1023 {
					return nil, huma.Error422UnprocessableEntity("avoid is a comma separated list of CPU numbers")
				}
				avoid = append(avoid, n)
			}
			snap, ifs := s.cpuSnapshot(ctx)
			var facts *provision.CPUFacts
			if f := provision.CPUFactsFrom(snap, ifs); len(f.Cores) > 0 {
				facts = &f
			}
			sug, err := p.SuggestCPUs(ctx, provision.CPUSuggestRequest{Avoid: avoid, NF: in.NF, Workers: in.Workers,
				UPFWorkers: in.UPFWorkers, SGWUWorkers: in.SGWUWorkers}, facts)
			if err != nil {
				return nil, s.coreErr(err)
			}
			return &struct{ Body provision.CPUSuggestion }{Body: *sug}, nil
		})

	type siteOut struct {
		ETag string `header:"ETag" doc:"The draft's ETag: send it as If-Match on PUT /core/site"`
		Body provision.State
	}
	huma.Register(s.api, huma.Operation{OperationID: "getCoreSite", Method: http.MethodGet, Path: "/core/site",
		Summary: "The core plan: the draft, the plan in force, the draft's problems and this host's defaults", Tags: tags,
		Description: "site is the draft (what the next deployment writes), applied the plan in force (null before the first " +
			"deployment). site.ims.managed_by says who owns the EasyIMS settings (link:<id> while EasyIMS's link manages them)."},
		func(ctx context.Context, _ *struct{}) (*siteOut, error) {
			if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			if p == nil {
				return nil, s.coreUnavailable()
			}
			st, err := p.Load(ctx)
			if err != nil {
				return nil, s.coreErr(err)
			}
			return &siteOut{ETag: etagOf(st.Site), Body: withEmptyLists(*st)}, nil
		})

	type putSiteIn struct {
		IfMatch string `header:"If-Match" doc:"The ETag of GET /core/site: 412 precondition_failed when the draft changed."`
		Body    core.Site
	}
	huma.Register(s.api, huma.Operation{OperationID: "putCoreSite", Method: http.MethodPut, Path: "/core/site",
		Summary: "Save the core plan draft (never applied; the answer lists its problems)", Tags: tags,
		Description: "Replaces the draft. While EasyIMS's link manages the EasyIMS settings, the stored site.ims is kept whatever is " +
			"sent. In L2 mode an N3 address left out is this host's single candidate, if there is exactly one. Answers the new " +
			"state with its problems; 412 precondition_failed on a stale If-Match (send the ETag of GET /core/site so concurrent edits are never lost)."},
		func(ctx context.Context, in *putSiteIn) (*siteOut, error) {
			if _, err := require(ctx, auth.PermConfigWrite); err != nil {
				return nil, err
			}
			if p == nil {
				return nil, s.coreUnavailable()
			}
			cur, err := p.Load(ctx)
			if err != nil {
				return nil, s.coreErr(err)
			}
			if err := checkIfMatch(in.IfMatch, etagOf(cur.Site)); err != nil {
				return nil, err
			}
			st, err := p.SaveDraft(ctx, in.Body)
			s.auditWrite(ctx, audit.Entry{Action: "core.site.save", TargetType: "core", Result: resultOf(err), Error: errText(err),
				Details: map[string]any{"core_type": in.Body.CoreType, "mode": in.Body.Network.Mode}})
			if err != nil {
				return nil, s.coreErr(err)
			}
			return &siteOut{ETag: etagOf(st.Site), Body: withEmptyLists(*st)}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "allocateCoreAddresses", Method: http.MethodPost, Path: "/core/allocate",
		Summary: "Assign one /32 per enabled NF from a service block (L3)", Tags: tags,
		Description: "Pure: nothing is saved. keep pins addresses the user chose; the answer lists problems (block too small, overlaps)."},
		func(ctx context.Context, in *struct{ Body CoreAllocateRequest }) (*struct{ Body CoreAllocation }, error) {
			if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			a, probs := provision.Allocate(in.Body.Block, in.Body.CoreType, in.Body.Keep)
			if in.Body.Start != "" && len(probs) == 0 {
				var err error
				if a, err = core.AllocateFrom(in.Body.Block, in.Body.Start, core.EnabledNFs(in.Body.CoreType), in.Body.Keep); err != nil {
					a, probs = map[string]string{}, []core.Problem{{Field: "network.l2.per_nf.start", Message: err.Error(), Severity: core.SeverityError}}
				}
			}
			dns, ntp := "", ""
			if len(a) > 0 {
				dns = core.DNSAllocateFrom(in.Body.Block, in.Body.Start, a, in.Body.DNS)
				// The NTP address also skips what the host's interfaces hold
				// besides the plan (a BGP loopback, an HA link address).
				taken := maps.Clone(a)
				if s.d.Core != nil {
					if h, err := s.d.Core.HostFacts(ctx); err == nil {
						for _, hi := range h.Interfaces {
							for i, cidr := range hi.Addresses {
								// The plan's own NTP address (deployed, so on dummy-ntp) stays its.
								if ip, _, ok := strings.Cut(cidr, "/"); ok && ip != strings.TrimSpace(in.Body.NTP) {
									taken[fmt.Sprintf("\x00%s/%d", hi.Name, i)] = ip
								}
							}
						}
					}
				}
				ntp = core.NTPAllocate(in.Body.Block, in.Body.Start, taken, dns, in.Body.NTP)
			}
			return &struct{ Body CoreAllocation }{Body: CoreAllocation{Addresses: a, DNSAddress: dns, NTPAddress: ntp, Problems: probs}}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "previewCore", Method: http.MethodPost, Path: "/core/preview",
		Summary: "What deploying the saved draft (or a given site) would do: files, services, the host network and its risks", Tags: tags,
		Description: "Renders the draft, or site when sent (nothing is saved), against the live files: each file's status and hand-edit " +
			"merge, the unit actions with reasons, the host network plan with its risks, the listeners and the problems. expect " +
			"identifies exactly this preview: pass it to POST /core/deploy so the deployment runs only if nothing changed since."},
		func(ctx context.Context, in *struct{ Body CorePreviewRequest }) (*struct{ Body provision.Preview }, error) {
			if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			if p == nil {
				return nil, s.coreUnavailable()
			}
			var pv *provision.Preview
			var err error
			if in.Body.Site != nil {
				pv, err = p.PlanSite(ctx, *in.Body.Site, adminOf(ctx))
			} else {
				pv, err = p.Preview(ctx, adminOf(ctx), in.Body.Overwrite...)
			}
			if err != nil {
				return nil, s.coreErr(err)
			}
			if s.d.Config2 != nil {
				// The review warns about component drafts this deployment
				// makes stale (best effort: the preview stands without).
				if drafts, err := s.d.Config2.OpenDrafts(ctx); err == nil {
					pv.NoteDrafts(drafts)
				}
			}
			return &struct{ Body provision.Preview }{Body: *pv}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "deployCore", Method: http.MethodPost, Path: "/core/deploy",
		Summary: "Deploy the saved draft (or a given site) as a job", Tags: tags,
		Description: "202 with the job and Location: /api/v1/jobs/{id} (GET it with ?wait=N to long-poll). With site, that plan is " +
			"deployed and the saved draft is kept. With expect (from POST /core/preview), the deployment runs only if the plan is " +
			"still exactly the preview. Errors: 409 core.plan_errors (errors[]), core.risks_unacknowledged (errors[] lists the " +
			"risk IDs), core.busy (Retry-After), core.network_pending, core.stale, core.draft_pending.",
		DefaultStatus: http.StatusAccepted},
		func(ctx context.Context, in *struct{ Body CoreDeployRequest }) (*coreJobOut, error) {
			if _, err := require(ctx, auth.PermConfigWrite); err != nil {
				return nil, err
			}
			if p == nil {
				return nil, s.coreUnavailable()
			}
			req := provision.DeployRequest{AcknowledgeRisks: in.Body.AcknowledgeRisks, Overwrite: in.Body.Overwrite, Actor: actorOf(ctx), Admin: adminOf(ctx), Expect: in.Body.Expect}
			var job uint64
			var err error
			if in.Body.Site != nil {
				job, err = p.DeploySite(ctx, provision.SiteDeploy{Site: *in.Body.Site, Expect: in.Body.Expect, AcknowledgeRisks: in.Body.AcknowledgeRisks,
					Overwrite: in.Body.Overwrite, Req: req})
			} else {
				job, err = p.Deploy(ctx, req)
			}
			if err != nil {
				s.auditWrite(ctx, audit.Entry{Action: "core.deploy", TargetType: "core", Result: audit.ResultFailure, Error: err.Error(),
					Details: map[string]any{"acknowledged_risks": in.Body.AcknowledgeRisks, "started": false, "explicit_site": in.Body.Site != nil}})
				return nil, s.coreErr(err)
			}
			return jobAccepted(job), nil
		})

	// Next to EasyIMS: the IMS sub-document on its own, so that EasyIMS
	// (or any client) sets this core's side without sending the site.
	type imsOut struct {
		ETag string `header:"ETag" doc:"The draft ims sub-document's ETag: send it as If-Match on PUT /core/ims"`
		Body provision.IMSState
	}
	huma.Register(s.api, huma.Operation{OperationID: "getCoreIMS", Method: http.MethodGet, Path: "/core/ims",
		Summary: "The EasyIMS settings of the core plan (draft and in force), their defaults, and what EasyIMS configures on its side",
		Description: "defaults is what a client starts from; dnn_default is the DNN a save adds when the draft lacks the IMS DNN; " +
			"view gives the core's realm, PCRF (Rx) and SCP/PCF (N5) names and addresses, its BGP AS and announced UE pools, and the address EasyIMS's BGP session reaches. " +
			"problems are the whole draft's (the IMS ones have fields starting with ims.). ims.managed_by is link:<id> while EasyIMS's link manages them.", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*imsOut, error) {
			if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			if p == nil {
				return nil, s.coreUnavailable()
			}
			st, err := p.IMS(ctx)
			if err != nil {
				return nil, s.coreErr(err)
			}
			return &imsOut{ETag: etagOf(st.IMS), Body: *st}, nil
		})

	type putIMSIn struct {
		IfMatch string `header:"If-Match" doc:"The ETag of GET /core/ims: 412 when the settings changed."`
		Body    core.IMS
	}
	huma.Register(s.api, huma.Operation{OperationID: "putCoreIMS", Method: http.MethodPut, Path: "/core/ims",
		Summary: "Save the EasyIMS settings into the core plan draft (never applied; the answer lists the problems)",
		Description: "Replaces the draft's ims sub-document and keeps the rest of the draft. Turning it on adds the IMS DNN (and the xcap DNN with xcap) when the draft lacks them; " +
			"linking EasyIMS (on, with a BGP neighbor) announces every DNN's pool to it. A BGP password not re-sent is kept. Deploy with POST /core/preview and /core/deploy. " +
			"409 link.managed while EasyIMS's link manages the settings (override on the link first); 412 as for PUT /core/site.", Tags: tags},
		func(ctx context.Context, in *putIMSIn) (*imsOut, error) {
			if _, err := require(ctx, auth.PermConfigWrite); err != nil {
				return nil, err
			}
			if p == nil {
				return nil, s.coreUnavailable()
			}
			cur, err := p.IMS(ctx)
			if err != nil {
				return nil, s.coreErr(err)
			}
			if strings.HasPrefix(cur.IMS.ManagedBy, "link:") {
				return nil, problem(http.StatusConflict, "link.managed", "EasyIMS's link manages the EasyIMS settings: change them on EasyIMS, or override the link on the IMS page")
			}
			if err := checkIfMatch(in.IfMatch, etagOf(cur.IMS)); err != nil {
				return nil, err
			}
			st, err := p.SaveIMS(ctx, in.Body)
			s.auditWrite(ctx, audit.Entry{Action: "core.ims.save", TargetType: "core", Result: resultOf(err), Error: errText(err),
				Details: map[string]any{"enabled": in.Body.Enabled, "dnn": in.Body.DNN, "bgp": in.Body.BGP != nil}})
			if err != nil {
				return nil, s.coreErr(err)
			}
			return &imsOut{ETag: etagOf(st.IMS), Body: *st}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "restartCoreMobility", Method: http.MethodPost, Path: "/core/restart-mobility",
		Summary: "Restart the MME and AMF as a job (they cache subscriber profiles: needed after a subscriber's APN/DNN changes)", Tags: tags,
		Description: "202 with the job and Location. Every attached phone is detached for seconds and re-attaches; calls in progress " +
			"drop. 409 core.busy during a deployment.",
		DefaultStatus: http.StatusAccepted},
		func(ctx context.Context, in *struct{ Body CoreRestartMobilityRequest }) (*coreJobOut, error) {
			c, err := require(ctx, auth.PermConfigWrite)
			if err != nil {
				return nil, err
			}
			if p == nil {
				return nil, s.coreUnavailable()
			}
			var by uint64
			if c != nil {
				by = c.UserID
			}
			job, err := p.RestartMobility(ctx, by, in.Body.Reason)
			s.auditWrite(ctx, audit.Entry{Action: "core.restart_mobility", TargetType: "core", Result: resultOf(err), Error: errText(err),
				Details: map[string]any{"reason": in.Body.Reason}})
			if err != nil {
				return nil, s.coreErr(err)
			}
			return jobAccepted(job), nil
		})

	// CoreState.applied and IMSState.applied are null before the first
	// deployment; huma can't mark a referenced object nullable, so the
	// schema says it here.
	if reg := s.api.OpenAPI().Components.Schemas; reg != nil {
		for _, n := range []string{"CoreState", "CoreIMSState"} {
			if st := reg.Map()[n]; st != nil {
				for _, k := range []string{"applied", "dnn"} {
					if a := st.Properties[k]; a != nil && a.Ref != "" {
						st.Properties[k] = &huma.Schema{Description: "null before the first deployment (applied) or when the draft has none (dnn)",
							AnyOf: []*huma.Schema{{Ref: a.Ref}, {Type: "null"}}}
					}
				}
			}
		}
	}
}

func resultOf(err error) string {
	if err != nil {
		return audit.ResultFailure
	}
	return audit.ResultSuccess
}

func errText(err error) string {
	if err != nil {
		return err.Error()
	}
	return ""
}

// coreSites is the core plan's history (site_versions) for the history
// endpoints: list, version, preview and rollback (a redeploy job).
type coreSites struct{ p *provision.Provisioner }

func (c coreSites) Versions(ctx context.Context, limit int) ([]HistoryVersion, error) {
	vs, err := c.p.Versions(ctx, limit)
	if err != nil {
		return nil, err
	}
	live, err := c.p.Live(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]HistoryVersion, 0, len(vs))
	for i, v := range vs {
		out = append(out, HistoryVersion{ID: v.ID, Created: v.Created, Source: v.Source, ActorName: v.ActorName, Summary: v.Summary,
			JobID: v.JobID, Current: i == 0 && live != nil})
	}
	return out, nil
}

func (c coreSites) Version(ctx context.Context, id uint64) (any, error) {
	_, s, err := c.p.Version(ctx, id)
	if errors.Is(err, provision.ErrVersionNotFound) {
		return nil, huma.Error404NotFound(fmt.Sprintf("version %d not found", id))
	}
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (c coreSites) Live(ctx context.Context) (any, error) {
	s, err := c.p.Live(ctx)
	if err != nil || s == nil {
		return nil, err
	}
	return s, nil
}

func (c coreSites) PreviewRollback(ctx context.Context, id uint64, pv *HistoryPreview) error {
	rp, err := c.p.PreviewRollback(ctx, id, adminOf(ctx))
	if errors.Is(err, provision.ErrVersionNotFound) {
		return huma.Error404NotFound(fmt.Sprintf("version %d not found", id))
	}
	if err != nil {
		return err
	}
	v := rp.Version
	pv.Version = HistoryVersion{ID: v.ID, Created: v.Created, Source: v.Source, ActorName: v.ActorName, Summary: v.Summary, JobID: v.JobID}
	pv.Target = prettyRedacted(rp.Target)
	cur, _ := json.Marshal(rp.Current)
	tgt, _ := json.Marshal(rp.Target)
	if rp.Current != nil {
		pv.Current = prettyRedacted(rp.Current)
		pv.Changes = append(pv.Changes, jsonChanges(cur, tgt)...)
	} else {
		pv.Changes = append(pv.Changes, "no plan is in force: the version is deployed as the first plan")
	}
	pv.Unchanged = rp.Current != nil && len(pv.Changes) == 0
	status := map[string]string{provision.StatusNew: "added", provision.StatusChanged: "changed", provision.StatusDelete: "removed"}
	for _, f := range append(append([]provision.PreviewFile{}, rp.Preview.Files...), rp.Preview.Network.Files...) {
		if st, ok := status[f.Status]; ok {
			pv.Files = append(pv.Files, HistoryFile{Path: f.Path, Status: st, Language: f.Language, Before: f.Original, After: f.Modified})
		}
	}
	for _, u := range rp.Preview.Units {
		if u.Action != provision.ActNone && u.Action != provision.ActReapply {
			pv.Effects = append(pv.Effects, fmt.Sprintf("%s %s: %s", u.Action, u.Unit, u.Reason))
		}
	}
	pv.Effects = append(pv.Effects, rp.Preview.Network.Summary...)
	for _, p := range rp.Preview.Problems {
		if p.Severity == core.SeverityError {
			pv.Problems = append(pv.Problems, strings.TrimSpace(p.Field+" "+p.Message))
		}
	}
	for _, r := range rp.Preview.Network.Risks {
		pv.Warnings = append(pv.Warnings, r.Message)
	}
	pv.Blockers = append(pv.Blockers, rp.Blockers...)
	pv.DraftDiffers = rp.DraftDiffers
	if len(rp.Preview.Network.Risks) > 0 {
		pv.Confirm, pv.TimeoutSec = true, 180
	}
	pv.Expect = rp.Expect
	return nil
}

func (c coreSites) Rollback(ctx context.Context, id uint64, in HistoryRollbackRequest, actor audit.Actor) (uint64, error) {
	job, _, err := c.p.Rollback(ctx, provision.RollbackRequest{ID: id, Expect: in.Expect, Acknowledge: in.Acknowledge, Draft: in.Draft,
		Actor: actor, Admin: adminOf(ctx)})
	if err != nil {
		var re *provision.RisksError
		var pe *provision.ProblemsError
		switch {
		case errors.Is(err, provision.ErrVersionNotFound):
			return 0, huma.Error404NotFound(err.Error())
		case errors.Is(err, provision.ErrStale):
			return 0, errHistoryStale
		case errors.As(err, &re), errors.As(err, &pe), errors.Is(err, provision.ErrBusy), errors.Is(err, provision.ErrNetworkPending),
			strings.Contains(err.Error(), "draft holds undeployed settings"):
			return 0, huma.Error409Conflict(err.Error())
		}
		return 0, err
	}
	return job, nil
}
