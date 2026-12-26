package api

// The EasyDNS servers this core owns (easydns-ha-integration §4): the
// operator pastes each EasyDNS node's owner code (one on a single core, two
// on a core pair), the core claims the nodes and drives them over the
// EasyDNS API, in a background job: node a's L3 network, the EasyDNS pair,
// the core as an EasyDNS source, the DNS plan and a verification. The
// state machine is internal/easydns; this file wires it to the core and
// serves /easydns/*.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyCore-HA/hanode"
	"github.com/Easy5GCore/EasyCore-HA/ownerclaim"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/easydns"
	"github.com/Easy5GCore/EasyOpen5GS/internal/haendpoint"
	"github.com/Easy5GCore/EasyOpen5GS/internal/link"
	"github.com/Easy5GCore/EasyOpen5GS/internal/version"
)

var easydnsTags = []string{"easydns"}

// NewEasyDNS builds the EasyDNS ownership service. nil without a database,
// a secret store, a job runner or the link.
func NewEasyDNS(d Deps) *easydns.Service {
	if d.DB == nil || d.Secrets == nil || d.Jobs == nil || d.Link == nil || d.Core == nil {
		return nil
	}
	ed := easydns.Deps{Store: easydns.SQLStore{DB: d.DB}, Secrets: d.Secrets, Core: &easydnsCore{d: d}, Link: easydnsLink{l: d.Link}, Jobs: d.Jobs, Log: d.Log}
	ed.Plan = easydnsPlan{core: d.Core, jobs: d.Jobs, names: easydnsLink{l: d.Link}.Names, ha: d.HA.Mode}
	ed.ResolveFrom = resolveFrom
	if d.Endpoints != nil {
		ed.PeerResolve = d.Endpoints.peerResolve
	}
	if d.Audit != nil {
		al := d.Audit
		ed.Audit = func(ctx context.Context, action, actor string, details map[string]any, err error) {
			e := audit.Entry{Actor: audit.Actor{Type: "system", Name: actor}, Action: action, TargetType: "easydns", Details: details, Result: resultOf(err), Error: errText(err)}
			if a := actorOf(ctx); a.Name != "" {
				e.Actor = a
			}
			_ = al.Write(ctx, e)
		}
	}
	svc := easydns.New(ed)
	d.Link.SetOnDNSRevision(func(ctx context.Context, rev int64, changed []link.ChangedRecord) {
		names := make([]easydns.LookupName, 0, len(changed))
		for _, c := range changed {
			names = append(names, easydns.LookupName{Name: c.Name, Type: c.Type, Data: c.RData})
		}
		svc.SyncCheck(ctx, rev, names)
	})
	d.Link.SetEasyDNS(func(ctx context.Context) *link.EasyDNSInfo {
		o := svc.Owned(ctx)
		if o == nil {
			return nil
		}
		return &link.EasyDNSInfo{Owned: true, Servers: o.Servers, Names: o.Names, Auth: o.Auth, Recursive: o.Recursive}
	})
	return svc
}

// easydnsCore is what the adoption needs of the core.
type easydnsCore struct{ d Deps }

func addrOK(a netip.Addr) bool {
	return a.IsValid() && !a.IsLoopback() && !a.IsUnspecified() && !a.IsLinkLocalUnicast()
}

// hostAddr is the address part of an address or CIDR ("" when neither).
func hostAddr(s string) string {
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Addr().String()
	}
	if a, err := netip.ParseAddr(s); err == nil {
		return a.String()
	}
	return ""
}

func (c *easydnsCore) listenPort() string {
	_, port, err := net.SplitHostPort(c.d.Config.HTTP.Listen)
	if err != nil || port == "" {
		return "8443"
	}
	return port
}

// peerFingerprint is the HA peer's certificate fingerprint: both nodes'
// certificates chain to the pair's one appliance CA.
func (c *easydnsCore) peerFingerprint(ctx context.Context, mgmt netip.Addr, peerID string) (string, error) {
	base := "https://" + net.JoinHostPort(mgmt.String(), c.listenPort())
	// Each core node has its own appliance CA: the peer's is in its signed
	// endpoint record (the tracker's copy, or fetched now and checked with
	// the pair's endpoint key). This node's CA is the fallback for a pair
	// whose nodes share one.
	var rec *haendpoint.Record
	if e := c.d.Endpoints; e != nil {
		if e.Peer != nil {
			if r, ok := e.Peer.PeerRecord(); ok && r.Node == peerID && r.CAPEM != "" {
				rec = &r
			}
		}
		if rec == nil {
			if key, err := e.endpointKey(ctx); err == nil {
				if r, err := haendpoint.Fetch(ctx, base, peerID, key); err == nil {
					rec = &r
				}
			}
		}
	}
	// The record (or the CA below) is what the presented chain is checked
	// against, not the system roots.
	d := tls.Dialer{Config: &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}, NetDialer: &net.Dialer{Timeout: 4 * time.Second}} //nolint:gosec // checked below
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := d.DialContext(cctx, "tcp", net.JoinHostPort(mgmt.String(), c.listenPort()))
	if err != nil {
		return "", err
	}
	defer conn.Close()
	certs := conn.(*tls.Conn).ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return "", errors.New("no certificate")
	}
	if rec != nil {
		if err := haendpoint.Chains(*rec, certs); err != nil {
			return "", err
		}
		return ownerclaim.Fingerprint(certs[0].Raw), nil
	}
	if c.d.TLS == nil {
		return "", errors.New("no certificate store, and the peer's endpoint record cannot be read")
	}
	ca, _, err := c.d.TLS.CA()
	if err != nil {
		return "", err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return "", errors.New("the appliance CA does not parse")
	}
	inter := x509.NewCertPool()
	for _, x := range certs[1:] {
		inter.AddCert(x)
	}
	if _, err := certs[0].Verify(x509.VerifyOptions{Roots: pool, Intermediates: inter, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
		return "", fmt.Errorf("the peer's certificate chains neither to its endpoint record (unreadable) nor to this node's CA: %w", err)
	}
	return ownerclaim.Fingerprint(certs[0].Raw), nil
}

func (c *easydnsCore) applied(ctx context.Context) (*core.Site, bool) {
	if c.d.Core == nil {
		return nil, false
	}
	p, err := c.d.Core.Plans(ctx)
	if err != nil || p == nil {
		return nil, false
	}
	if p.Applied != nil && p.Deployed {
		return p.Applied, true
	}
	s := p.Draft
	return &s, false
}

// Self is the core as EasyDNS registers its owner: the replicated link
// instance ID (the same on both nodes), node a's host name, both nodes'
// API URLs and certificate pins, and every address it may call from.
func (c *easydnsCore) Self(ctx context.Context) (easydns.CoreSelf, error) {
	id, err := link.SQLStore{DB: c.d.DB}.InstanceID(ctx)
	if err != nil {
		return easydns.CoreSelf{}, err
	}
	out := easydns.CoreSelf{InstanceID: id, Version: version.Version}
	ownFP := ""
	if c.d.TLS != nil {
		if ci, err := c.d.TLS.Info(); err == nil {
			ownFP = ci.Fingerprint
		}
	}
	add := func(a netip.Addr) {
		if addrOK(a) && !slices.Contains(out.CallerAddresses, a.String()) && len(out.CallerAddresses) < 16 {
			out.CallerAddresses = append(out.CallerAddresses, a.String())
		}
	}
	mode, merr := c.d.HA.Mode()
	if merr == nil && mode.Paired {
		n := mode.Node
		out.Paired, out.Node = true, string(n.ID)
		a, b := n, hanode.Node{ID: n.Peer.ID, Hostname: n.Peer.Hostname, Management: n.Peer.Management, Transit: n.Peer.Transit, Loopback: n.Peer.Loopback}
		if n.ID == hanode.B {
			a, b = b, a
		}
		out.Name = a.Hostname
		for _, x := range []hanode.Node{a, b} {
			url := "https://" + net.JoinHostPort(x.Management.String(), c.listenPort())
			fp := ownFP
			if x.ID != n.ID {
				if fp, err = c.peerFingerprint(ctx, x.Management, string(x.ID)); err != nil {
					// Paired and Node stay set: the dialog still asks for two codes.
					return out, &easydns.Error{Status: http.StatusBadGateway, Code: "easydns.core_peer",
						Detail: "the other core node (" + string(x.ID) + ") does not answer on its API, so its certificate cannot be registered with EasyDNS: " + err.Error()}
				}
			}
			out.Nodes = append(out.Nodes, ownerclaim.OwnerNode{Name: string(x.ID), URL: url, Fingerprint: fp})
		}
		for _, x := range []hanode.Node{a, b} {
			add(x.Management)
			add(x.Transit)
			add(x.Loopback)
		}
		return out, nil
	}
	out.Name, _ = os.Hostname()
	var h core.HostFacts
	if c.d.Core != nil {
		h, _ = c.d.Core.HostFacts(ctx)
	}
	mgmt, _ := netip.ParseAddr(hostAddr(h.MgmtAddress))
	host := c.d.Config.HTTP.Listen
	if hh, _, err := net.SplitHostPort(host); err == nil {
		if a, err := netip.ParseAddr(hh); err == nil && !a.IsUnspecified() {
			mgmt = a
		}
	}
	if !mgmt.IsValid() {
		return easydns.CoreSelf{}, &easydns.Error{Status: http.StatusConflict, Code: "easydns.core_address", Detail: "this core has no management address to register with EasyDNS"}
	}
	out.Nodes = []ownerclaim.OwnerNode{{URL: "https://" + net.JoinHostPort(mgmt.String(), c.listenPort()), Fingerprint: ownFP}}
	add(mgmt)
	if s, _ := c.applied(ctx); s != nil {
		if n := core.Network(*s); n.Transit != nil {
			if a, err := netip.ParseAddr(hostAddr(n.Transit.Address)); err == nil {
				add(a)
			}
		}
		if b := core.EffectiveBGP(*s); b != nil {
			for _, nb := range b.Neighbors {
				if a, err := netip.ParseAddr(hostAddr(nb.UpdateSource)); err == nil {
					add(a)
				}
			}
		}
	}
	for _, hi := range h.Interfaces {
		for _, x := range hi.Addresses {
			if a, err := netip.ParseAddr(hostAddr(x)); err == nil && a.Is4() {
				add(a)
			}
		}
	}
	return out, nil
}

// Facts are the UE pools, the core's own addresses (its DNS clients), its
// zones, its upstream OSPF router and where EasyDNS reaches its API.
func (c *easydnsCore) Facts(ctx context.Context) (easydns.CoreFacts, error) {
	out := easydns.CoreFacts{}
	s, _ := c.applied(ctx)
	if s != nil {
		for _, d := range s.DNNs {
			if d.Subnet != "" {
				out.UEPools = append(out.UEPools, d.Subnet)
			}
		}
		out.Zones = core.Zones(*s)
	}
	if c.d.Link != nil {
		if m, _, err := c.d.Link.DNSManifest(ctx); err == nil {
			out.Addresses = append(out.Addresses, m.ClientAddresses...)
		}
	}
	if self, err := c.Self(ctx); err == nil {
		for _, a := range self.CallerAddresses {
			if !slices.Contains(out.Addresses, a) {
				out.Addresses = append(out.Addresses, a)
			}
		}
		for _, n := range self.Nodes {
			if n.Name == self.Node || self.Node == "" {
				out.LinkHost = strings.TrimPrefix(n.URL, "https://")
			}
		}
	}
	if mode, err := c.d.HA.Mode(); err == nil && mode.Paired && mode.Node.UpstreamRID.IsValid() {
		out.UpstreamRID = mode.Node.UpstreamRID.String()
	} else if c.d.Network != nil {
		if st, err := c.d.Network.CachedRoutingStatus(ctx, 1500*time.Millisecond); err == nil && st.OSPF != nil {
			for _, nb := range st.OSPF.Neighbors {
				if nb.Role == "DR" && strings.HasPrefix(nb.State, "Full") && !nb.IPv6 {
					out.UpstreamRID = nb.RouterID
					break
				}
			}
		}
	}
	return out, nil
}

// easydnsLink is the core's EasyDNS link as the adoption uses it.
type easydnsLink struct{ l *link.Service }

func actorNamed(by string) audit.Actor {
	return audit.Actor{Type: "system", Name: by}
}

func (e easydnsLink) Mint(ctx context.Context, host, by string) (string, error) {
	m, err := e.l.Mint(ctx, link.MintRequest{PeerKind: link.PeerEasyDNS}, host, by)
	if err != nil {
		return "", err
	}
	return m.PairingLink, nil
}

func (e easydnsLink) active(ctx context.Context) (*link.Link, error) {
	l, err := e.l.ActiveLink(ctx, link.PeerEasyDNS)
	var le *link.Error
	if errors.As(err, &le) && le.Status == http.StatusNotFound {
		return nil, nil
	}
	return l, err
}

func (e easydnsLink) Active(ctx context.Context) (bool, error) {
	l, err := e.active(ctx)
	return l != nil, err
}

func (e easydnsLink) AllowedSources(ctx context.Context) ([]string, error) {
	l, err := e.active(ctx)
	if err != nil || l == nil {
		return nil, err
	}
	return slices.Clone(l.AllowedSources), nil
}

func (e easydnsLink) SetAllowedSources(ctx context.Context, sources []string, by string) error {
	_, err := e.l.UpdateSettings(ctx, link.PeerEasyDNS, link.Settings{AllowedSources: sources}, actorNamed(by))
	return err
}

func (e easydnsLink) Unlink(ctx context.Context, by string) error {
	l, err := e.active(ctx)
	if err != nil || l == nil {
		return err
	}
	_, err = e.l.Unpair(ctx, l, link.UnpairRequest{Mode: "detach"}, actorNamed(by), true)
	return err
}

// Names are the core's NF address records (global A records), for the
// verification's lookups.
func (e easydnsLink) Names(ctx context.Context) ([]easydns.LookupName, error) {
	m, _, err := e.l.DNSManifest(ctx)
	if err != nil {
		return nil, err
	}
	var out []easydns.LookupName
	for _, rule := range []string{"nf.address", ""} {
		for _, z := range m.Zones {
			for _, r := range z.Records {
				if r.Type == "A" && r.Scope == "global" && (rule == "" || r.Rule == rule) {
					out = append(out, easydns.LookupName{Name: r.Name, Type: r.Type, Data: r.RData})
				}
			}
		}
		if len(out) > 0 {
			break
		}
	}
	return out, nil
}

// ------------------------------------------------------------- handlers

func (s *Server) easydnsSvc() (*easydns.Service, error) {
	if s.d.EasyDNS == nil {
		return nil, problem(http.StatusServiceUnavailable, "easydns.unavailable", "EasyDNS ownership isn't available on this core")
	}
	return s.d.EasyDNS, nil
}

// easydnsErr maps the adoption's refusals to problems (a node's code error
// points at body.codes.<node>).
func (s *Server) easydnsErr(err error) error {
	var e *easydns.Error
	if errors.As(err, &e) {
		p := problem(e.Status, e.Code, e.Detail)
		p.ManagerURL = e.ManagerURL
		if e.Node != "" {
			p.Errors = append(p.Errors, &huma.ErrorDetail{Location: "body.codes." + e.Node, Message: e.Detail})
		}
		return p
	}
	var ep *easydns.Problem
	if errors.As(err, &ep) {
		st := ep.Status
		if st < 400 || st > 599 {
			st = http.StatusBadGateway
		}
		p := problem(st, ep.Code, ep.Error())
		p.ManagerURL = ep.ManagerURL
		for _, d := range ep.Errors {
			p.Errors = append(p.Errors, &huma.ErrorDetail{Location: d.Location, Message: d.Message})
		}
		return p
	}
	var le *link.Error
	if errors.As(err, &le) {
		return s.linkErr(err)
	}
	return s.internal(err)
}

// EasyDNSInspectInput is POST /easydns/codes/inspect.
type EasyDNSInspectInput struct {
	Body struct {
		Codes easydns.Codes `json:"codes"`
	}
}

// EasyDNSInspectBody is what the codes name, and what the core proposes.
type EasyDNSInspectBody struct {
	CorePaired bool               `json:"core_paired" doc:"This core is an HA pair: it needs codes for EasyDNS A and B"`
	Codes      []easydns.CodeInfo `json:"codes" doc:"Node a, then node b: what each pasted code names (parsed here; nothing is contacted)"`
	Prefill    easydns.Prefill    `json:"prefill"`
}

// EasyDNSStartInput is POST /easydns/adopt.
type EasyDNSStartInput struct {
	Body easydns.StartRequest
}

// EasyDNSRetryInput is POST /easydns/retry.
type EasyDNSRetryInput struct {
	Body easydns.RetryRequest
}

// EasyDNSReleaseInput is POST /easydns/release.
type EasyDNSReleaseInput struct {
	Body easydns.ReleaseRequest
}

func (s *Server) registerEasyDNS() {
	s.registerEasyDNSOps()
	huma.Register(s.api, huma.Operation{OperationID: "inspectEasyDNSCodes", Method: http.MethodPost, Path: "/easydns/codes/inspect", Tags: easydnsTags,
		Summary: "What EasyDNS owner codes name (parsed only)",
		Description: "Parses the pasted owner codes (edns-owner1:...) and answers each node's management address, port and certificate fingerprint, " +
			"with what the core proposes for the addresses (its upstream OSPF router and zones). Nothing is contacted and nothing is kept: the codes are " +
			"never stored or logged. Needs easydns.manage."},
		func(ctx context.Context, in *EasyDNSInspectInput) (*struct{ Body EasyDNSInspectBody }, error) {
			if _, err := require(ctx, auth.PermEasyDNSManage); err != nil {
				return nil, err
			}
			svc, err := s.easydnsSvc()
			if err != nil {
				return nil, err
			}
			pf := svc.Prefill(ctx)
			return &struct{ Body EasyDNSInspectBody }{Body: EasyDNSInspectBody{CorePaired: pf.CorePaired, Codes: easydns.Inspect(in.Body.Codes), Prefill: pf}}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "getEasyDNS", Method: http.MethodGet, Path: "/easydns", Tags: easydnsTags,
		Summary: "The EasyDNS servers this core owns",
		Description: "The adoption's state and every step's progress, each EasyDNS node (claim, role, name server, addresses), the EasyDNS pair " +
			"(pairing progress, active node, degraded, last heartbeat), the floating DNS addresses, this core as an EasyDNS source, the DNS deploy, the " +
			"verification and the last error. Roles, the pair and the source are read live every 15 s (live_at). state none: never adopted. Needs easydns.read."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body easydns.Status }, error) {
			if _, err := require(ctx, auth.PermEasyDNSRead); err != nil {
				return nil, err
			}
			svc, err := s.easydnsSvc()
			if err != nil {
				return nil, err
			}
			st, err := svc.Status(ctx)
			if err != nil {
				return nil, s.easydnsErr(err)
			}
			return &struct{ Body easydns.Status }{Body: *st}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "adoptEasyDNS", Method: http.MethodPost, Path: "/easydns/adopt", Tags: easydnsTags,
		Summary: "Claim EasyDNS servers with their owner codes and set them up",
		Description: "Starts a background job (GET /jobs/{id}): claims each node with its owner code (one on a single core, a and b on a core pair), " +
			"reads their networks, then, with the addresses confirmed, gives node a its L3 network, forms the EasyDNS pair (core pair only), registers " +
			"this core as an EasyDNS source, sets the DNS plan's listeners, name servers and recursion, deploys and verifies. Without every address the " +
			"run stops after the claim with state needs_input: confirm them with POST /easydns/retry. 409 easydns.exists when the core already owns " +
			"EasyDNS servers. The codes are never stored or logged. Needs easydns.manage.",
		DefaultStatus: http.StatusAccepted},
		func(ctx context.Context, in *EasyDNSStartInput) (*struct{ Body easydns.StartResult }, error) {
			p, err := require(ctx, auth.PermEasyDNSManage)
			if err != nil {
				return nil, err
			}
			svc, err := s.easydnsSvc()
			if err != nil {
				return nil, err
			}
			res, err := svc.Start(ctx, in.Body, p.Username)
			if err != nil {
				return nil, s.easydnsErr(err)
			}
			return &struct{ Body easydns.StartResult }{Body: *res}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "retryEasyDNS", Method: http.MethodPost, Path: "/easydns/retry", Tags: easydnsTags,
		Summary: "Go on with the EasyDNS adoption from where it stopped",
		Description: "Runs the adoption again as a background job: every step reads EasyDNS's live state first and does only what is missing. " +
			"Give addresses (all of them) when the run waits for them, and a new owner code for a node that must be claimed again (last_error " +
			"easydns.code_needed). 404 easydns.not_adopted, 409 easydns.busy. Needs easydns.manage.",
		DefaultStatus: http.StatusAccepted},
		func(ctx context.Context, in *EasyDNSRetryInput) (*struct{ Body easydns.StartResult }, error) {
			p, err := require(ctx, auth.PermEasyDNSManage)
			if err != nil {
				return nil, err
			}
			svc, err := s.easydnsSvc()
			if err != nil {
				return nil, err
			}
			res, err := svc.Retry(ctx, in.Body, p.Username)
			if err != nil {
				return nil, s.easydnsErr(err)
			}
			return &struct{ Body easydns.StartResult }{Body: *res}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "switchoverEasyDNS", Method: http.MethodPost, Path: "/easydns/switchover", Tags: easydnsTags,
		Summary: "Switch the EasyDNS pair over",
		Description: "Asks the EasyDNS pair's active node to hand the floating DNS addresses to its standby (EasyDNS POST /ha/switchover). ns1 and ns2 " +
			"keep answering; the floating addresses pause for some seconds. 409 easydns.not_paired when the EasyDNS servers are not a formed pair. Needs easydns.manage."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body easydns.HASwitchoverResult }, error) {
			p, err := require(ctx, auth.PermEasyDNSManage)
			if err != nil {
				return nil, err
			}
			svc, err := s.easydnsSvc()
			if err != nil {
				return nil, err
			}
			res, err := svc.Switchover(ctx, p.Username)
			if err != nil {
				return nil, s.easydnsErr(err)
			}
			return &struct{ Body easydns.HASwitchoverResult }{Body: *res}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "releaseEasyDNS", Method: http.MethodPost, Path: "/easydns/release", Tags: easydnsTags,
		Summary: "Release the EasyDNS servers",
		Description: "A background job: unpairs this core as an EasyDNS source (unless keep_source), ends the core's EasyDNS link and releases the " +
			"ownership of every node. EasyDNS keeps every setting (network, pair, zones) and runs on its own. Needs easydns.manage.",
		DefaultStatus: http.StatusAccepted},
		func(ctx context.Context, in *EasyDNSReleaseInput) (*struct{ Body easydns.StartResult }, error) {
			p, err := require(ctx, auth.PermEasyDNSManage)
			if err != nil {
				return nil, err
			}
			svc, err := s.easydnsSvc()
			if err != nil {
				return nil, err
			}
			res, err := svc.Release(ctx, in.Body, p.Username)
			if err != nil {
				return nil, s.easydnsErr(err)
			}
			return &struct{ Body easydns.StartResult }{Body: *res}, nil
		})
}
