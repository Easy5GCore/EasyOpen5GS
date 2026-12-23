package api

// The handover of the core's DNS to the EasyDNS servers it owns: the core
// plan the handover deploys (DNS mode easydns, and back to local), the
// other core node's lookups (a signed request on the standby, answered
// signed: the pair key authenticates both ways, so it is no open resolver)
// and the API.

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyCore-HA/hactl"
	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/easydns"
	"github.com/Easy5GCore/EasyOpen5GS/internal/haendpoint"
	"github.com/Easy5GCore/EasyOpen5GS/internal/jobs"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
	"github.com/Easy5GCore/EasyOpen5GS/internal/provision"
)

// DNSCheckPath is where the standby core node resolves names for the
// active one (POST, signed).
const DNSCheckPath = "/api/v1/ha/dns-check"

// dnsCheckMaxAge is how old a signed check request may be.
const dnsCheckMaxAge = 30 * time.Second

// easydnsPlan is the core plan as the handover changes it.
type easydnsPlan struct {
	core  *provision.Provisioner
	jobs  *jobs.Runner
	names func(context.Context) ([]easydns.LookupName, error)
	// ha is this node's HA mode (nil: a single core).
	ha func() (hactl.Mode, error)
}

func (p easydnsPlan) DNS(ctx context.Context, servers []string, recursive string) (easydns.PlanDNS, error) {
	out := easydns.PlanDNS{Mode: core.DNSModeLocal, Servers: []string{}, UE: []easydns.UEDNS{},
		Resolver: easydns.Change{Now: []string{}, After: []string{}}, SMF: easydns.SMFChange{Now: []string{}, After: []string{}, Dropped: []string{}}}
	pl, err := p.core.Plans(ctx)
	if err != nil {
		return out, err
	}
	if pl.Applied == nil {
		return out, nil
	}
	a := *pl.Applied
	out.Deployed = pl.Deployed
	out.Mode = core.DNSMode(a)
	if l := core.EasyDNSServers(a); l != nil {
		out.Servers = l
	}
	target := a
	if len(servers) > 0 && !core.EasyDNSMode(a) {
		target = core.WithEasyDNS(a, servers, recursive)
	}
	out.Address = core.DNSServiceAddress(a)
	out.Recursive = core.EasyDNSRecursive(a)
	out.BIND = strings.Join(core.BindListen(a), ", ")
	out.Resolver.Now = resolverServers(a)
	out.Resolver.After = resolverServers(target)
	for i, d := range a.DNNs {
		u := easydns.UEDNS{DNN: d.Name, Now: strsOrEmpty(core.DNNDNS(a, d)), After: strsOrEmpty(core.DNNDNS(target, target.DNNs[i]))}
		out.UE = append(out.UE, u)
	}
	out.UESources = ueSources(a)
	out.SMF.Now, out.SMF.After, out.SMF.Dropped = strsOrEmpty(core.SMFDNS(a)), strsOrEmpty(core.SMFDNS(target)), strsOrEmpty(core.SMFDNSDropped(target))
	if id := p.core.Running(); id != 0 {
		out.Busy = fmt.Sprintf("A core deployment runs (job %d)", id)
	} else if pending, err := p.core.NetworkPending(ctx); err == nil && pending {
		out.Busy = "A network change waits for confirmation on the core"
	}
	if v, err := p.core.Versions(ctx, 1); err == nil && len(v) > 0 {
		out.Version = v[0].ID
	}
	if p.names != nil {
		if n, err := p.names(ctx); err == nil {
			out.Names = n
		}
	}
	return out, nil
}

// resolverServers is the resolver drop-in's DNS= for the core's zones.
func resolverServers(s core.Site) []string {
	if l := core.EasyDNSServers(s); len(l) > 0 {
		return l
	}
	return []string{"127.0.0.1"}
}

func strsOrEmpty(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

// SetDNS deploys the plan in force in DNS mode easydns (local when servers
// is empty), keeping the draft. The way there refuses network risks (the
// admin never saw them); the way back accepts them (it restores a plan
// that was in force).
func (p easydnsPlan) SetDNS(ctx context.Context, servers []string, recursive, actor string) (uint64, error) {
	pl, err := p.core.Plans(ctx)
	if err != nil {
		return 0, err
	}
	if pl.Applied == nil {
		return 0, errors.New("the core plan is not deployed")
	}
	target := core.WithEasyDNS(*pl.Applied, servers, recursive)
	pv, err := p.core.PlanSite(ctx, target, network.Admin{})
	if err != nil {
		return 0, err
	}
	var bad []string
	for _, pr := range pv.Problems {
		if pr.Severity == "error" {
			bad = append(bad, pr.Field+": "+pr.Message)
		}
	}
	if len(bad) > 0 {
		return 0, fmt.Errorf("the plan does not validate: %s", strings.Join(bad, "; "))
	}
	var risks []string
	for _, r := range pv.Network.Risks {
		risks = append(risks, r.ID)
	}
	title, trigger := "Hand the core's DNS over to EasyDNS", "The EasyDNS handover, asked by "+actor
	if len(servers) == 0 {
		title, trigger = "Take the core's DNS back to its BIND", "The EasyDNS handover's rollback, asked by "+actor
	} else if len(risks) > 0 {
		var msgs []string
		for _, r := range pv.Network.Risks {
			msgs = append(msgs, r.Message)
		}
		return 0, fmt.Errorf("the change has network risks: %s", strings.Join(msgs, "; "))
	}
	return p.core.DeploySite(ctx, provision.SiteDeploy{Site: target, Expect: pv.Expect, AcknowledgeRisks: risks,
		Req: provision.DeployRequest{Actor: actorNamed(actor), Source: provision.SourceEasyDNS, Title: title, Trigger: trigger}})
}

// Wait waits for a deployment job (2 hours at most).
func (p easydnsPlan) Wait(ctx context.Context, id uint64) error {
	end := time.Now().Add(2 * time.Hour)
	for time.Now().Before(end) {
		j, err := p.jobs.Get(ctx, id)
		if err == nil && j.FinishedAt != nil {
			if j.Status == jobs.StatusSucceeded {
				return nil
			}
			msg := j.Error
			if msg == "" {
				msg = string(j.Status)
			}
			return errors.New(msg)
		}
		t := time.NewTimer(2 * time.Second)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
	return fmt.Errorf("job %d did not finish", id)
}

// ------------------------------------------------------------- the peer

// DNSCheckReply is what the other core node resolved.
type DNSCheckReply = easydns.ResolveReport

// peerResolve asks the other core node to resolve names (signed both ways).
func (e *Endpoints) peerResolve(ctx context.Context, req easydns.ResolveRequest) (*easydns.ResolveReport, error) {
	base, node, ok := e.peerBase(ctx)
	if !ok {
		return nil, errEndpointNotPaired
	}
	key, err := e.endpointKey(ctx)
	if err != nil {
		return nil, err
	}
	req.Kind, req.At = easydns.ResolveRequestKind, time.Now().UTC()
	signed, err := haendpoint.SignReport(key, req)
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(signed)
	hc := &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}}} //nolint:gosec // authenticated by the MAC
	defer hc.CloseIdleConnections()
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(base, "/")+DNSCheckPath, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	hr.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(hr)
	if err != nil {
		return nil, fmt.Errorf("the other core node: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the other core node answers HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var s haendpoint.Signed
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	if err := haendpoint.VerifyReport(key, s); err != nil {
		return nil, fmt.Errorf("the other core node's answer: %w", err)
	}
	var rep easydns.ResolveReport
	if err := json.Unmarshal(s.Report, &rep); err != nil {
		return nil, err
	}
	if rep.Node != node {
		return nil, errors.New("the answer is not the other core node's")
	}
	return &rep, nil
}

// checkDNSRequest verifies a signed request: the MAC, its kind, its age,
// at most two IPv4 servers and 16 names.
func checkDNSRequest(key []byte, s haendpoint.Signed, now time.Time) (*easydns.ResolveRequest, error) {
	if err := haendpoint.VerifyReport(key, s); err != nil {
		return nil, err
	}
	var req easydns.ResolveRequest
	if err := json.Unmarshal(s.Report, &req); err != nil {
		return nil, err
	}
	if req.Kind != easydns.ResolveRequestKind {
		return nil, errors.New("not a DNS check request")
	}
	if d := now.Sub(req.At); d > dnsCheckMaxAge || d < -dnsCheckMaxAge {
		return nil, errors.New("the request is stale")
	}
	if len(req.Servers) == 0 || len(req.Servers) > 2 || len(req.Names) == 0 || len(req.Names) > 16 {
		return nil, errors.New("one or two servers and 1 to 16 names")
	}
	for _, a := range req.Servers {
		if ip, err := netip.ParseAddr(a); err != nil || !ip.Is4() {
			return nil, fmt.Errorf("server %q: an IPv4 address", a)
		}
	}
	return &req, nil
}

// standbyDNSCheck resolves the names at the servers from this node and
// answers signed.
func (s *Server) standbyDNSCheck(w http.ResponseWriter, req *http.Request, writeJSON func(http.ResponseWriter, any)) {
	e := s.d.Endpoints
	if e == nil {
		writeProblem(w, problem(http.StatusNotFound, "ha.not_paired", errEndpointNotPaired.Error()))
		return
	}
	mode, err := e.HA.Mode()
	if err != nil || !mode.Paired {
		writeProblem(w, problem(http.StatusNotFound, "ha.not_paired", errEndpointNotPaired.Error()))
		return
	}
	key, err := e.endpointKey(req.Context())
	if err != nil {
		writeProblem(w, problem(http.StatusServiceUnavailable, "ha.endpoint", err.Error()))
		return
	}
	var in haendpoint.Signed
	if err := json.NewDecoder(io.LimitReader(req.Body, 64<<10)).Decode(&in); err != nil {
		writeProblem(w, problem(http.StatusBadRequest, "invalid", "a signed request"))
		return
	}
	r, err := checkDNSRequest(key, in, time.Now())
	if err != nil {
		writeProblem(w, problem(http.StatusForbidden, "ha.dns_check", err.Error()))
		return
	}
	rep := easydns.ResolveReport{Node: string(mode.Node.ID), At: time.Now().UTC(),
		Results: easydns.ResolveAll(req.Context(), easydns.NetResolver, r.Servers, r.Names)}
	out, err := haendpoint.SignReport(key, rep)
	if err != nil {
		writeProblem(w, problem(http.StatusInternalServerError, "internal", err.Error()))
		return
	}
	writeJSON(w, out)
}

// ------------------------------------------------------------- the API

// EasyDNSHandoverApplyInput is POST /easydns/handover/apply.
type EasyDNSHandoverApplyInput struct {
	Body struct {
		Confirm bool `json:"confirm" doc:"Must be true: the core's names move to EasyDNS and BIND on the core nodes only forwards to it"`
	}
}

func (s *Server) registerEasyDNSHandover() {
	huma.Register(s.api, huma.Operation{OperationID: "getEasyDNSHandover", Method: http.MethodGet, Path: "/easydns/handover", Tags: easydnsTags,
		Summary: "What handing the core's DNS over to EasyDNS changes, and its checks now",
		Description: "The core plan's DNS mode; the EasyDNS name servers (ns1, and ns2 on a pair); what changes on the core (resolver drop-in, each " +
			"data network's UE DNS (the phones keep their DNS address: on L3 the core's DNS /32, which EasyDNS takes over as a floating address, so the SMF's file does not change and nothing restarts; on L2 EasyDNS's floating recursive address), the SMF's two DNS slots and what they drop, the DNS /32 EasyDNS takes over, the core nodes whose BIND becomes a forward-only cache); " +
			"EasyDNS's checks and the lookups of the core's names at ns1 and ns2 from both core nodes, run now; the steps; and the last handover " +
			"with its rollback. 404 easydns.not_adopted. Needs easydns.read."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body easydns.HandoverPreview }, error) {
			if _, err := require(ctx, auth.PermEasyDNSRead); err != nil {
				return nil, err
			}
			svc, err := s.easydnsSvc()
			if err != nil {
				return nil, err
			}
			pv, err := svc.HandoverPreview(ctx)
			if err != nil {
				return nil, s.easydnsErr(err)
			}
			return &struct{ Body easydns.HandoverPreview }{Body: *pv}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "applyEasyDNSHandover", Method: http.MethodPost, Path: "/easydns/handover/apply", Tags: easydnsTags,
		Summary: "Hand the core's DNS over to EasyDNS",
		Description: "A background job (GET /jobs/{id}): EasyDNS's checks; the core's names resolved at ns1 and ns2 from this core node and the " +
			"other one; the core plan deployed in DNS mode easydns (the phones keep their DNS address: on L2 it becomes EasyDNS's floating recursive address; the resolver and BIND's forwarders use ns1/ns2, BIND on both core nodes a forward-only cache of ns1/ns2 " +
			"on 127.0.0.1 holding no zone); on L3, OSPF withdrawing the core's DNS /32, then EasyDNS taking it over (its own dummy announced into OSPF, a floating " +
			"listener, the standby brought up to date); then lookups at ns1, ns2 and the /32. Any failure rolls back in reverse until BIND answers " +
			"again. 409 easydns.handover_blocked with the reasons when it cannot run, among them an L2 core whose EasyDNS has no floating recursive address. Needs easydns.manage.",
		DefaultStatus: http.StatusAccepted},
		func(ctx context.Context, in *EasyDNSHandoverApplyInput) (*struct{ Body easydns.StartResult }, error) {
			p, err := require(ctx, auth.PermEasyDNSManage)
			if err != nil {
				return nil, err
			}
			if !in.Body.Confirm {
				return nil, problem(http.StatusUnprocessableEntity, "easydns.confirm", "confirm must be true")
			}
			svc, err := s.easydnsSvc()
			if err != nil {
				return nil, err
			}
			res, err := svc.Handover(ctx, p.Username)
			if err != nil {
				return nil, s.easydnsErr(err)
			}
			return &struct{ Body easydns.StartResult }{Body: *res}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "rollbackEasyDNSHandover", Method: http.MethodPost, Path: "/easydns/handover/rollback", Tags: easydnsTags,
		Summary: "Take the core's DNS back to its BIND",
		Description: "A background job (GET /jobs/{id}), the handover's rollback: EasyDNS drops the core's DNS /32 (listener and network), the core " +
			"plan goes back to DNS mode local (BIND started, the /32 back on the core), then BIND must answer. EasyDNS keeps serving the zones. " +
			"409 easydns.handover_not_done when BIND already answers. Needs easydns.manage.",
		DefaultStatus: http.StatusAccepted},
		func(ctx context.Context, _ *struct{}) (*struct{ Body easydns.StartResult }, error) {
			p, err := require(ctx, auth.PermEasyDNSManage)
			if err != nil {
				return nil, err
			}
			svc, err := s.easydnsSvc()
			if err != nil {
				return nil, err
			}
			res, err := svc.Revert(ctx, p.Username)
			if err != nil {
				return nil, s.easydnsErr(err)
			}
			return &struct{ Body easydns.StartResult }{Body: *res}, nil
		})
}
