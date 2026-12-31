package api

// The EasyCore cluster as this core sees it (internal/cluster): the core
// pair, the EasyIMS pair, the ePDG pair and the EasyDNS pair, each in the
// same shape, for the HA page's one diagram on every product. GET
// /ha/cluster serves it; the link manifests carry it to EasyIMS and EasyDNS
// (status: outside their content hashes and ETags).
//
// Where each pair comes from: the core from its own HA controller, EasyIMS
// from its link heartbeat, EasyDNS from the EasyDNS API (the core owns it)
// and the ePDG from its nodes' public read-only role (GET /ha/role, TCP
// 7846, plain HTTP and nothing secret), polled with a short timeout at the
// management addresses PUT /ha/cluster/epdg sets.

import (
	"context"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyCore-HA/hanode"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/cluster"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/link"
	"github.com/Easy5GCore/EasyOpen5GS/internal/owner"
	"github.com/Easy5GCore/EasyOpen5GS/internal/version"
)

// clusterContactStale is how old EasyIMS's last link call may be before
// its pair is shown as unknown.
const clusterContactStale = 3 * time.Minute

func addrText4(a netip.Addr) string {
	if !a.IsValid() {
		return ""
	}
	return a.String()
}

func pairOrder(n hanode.Node) (a, b hanode.Node) {
	peer := hanode.Node{ID: n.Peer.ID, Hostname: n.Peer.Hostname, Management: n.Peer.Management, Transit: n.Peer.Transit,
		Loopback: n.Peer.Loopback, Link: n.Peer.Link}
	if n.ID == hanode.B {
		return peer, n
	}
	return n, peer
}

func latestOf(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func (s *Server) appliedSite(ctx context.Context) *core.Site {
	if s.d.Core == nil {
		return nil
	}
	p, err := s.d.Core.Plans(ctx)
	if err != nil || p == nil || p.Applied == nil {
		return nil
	}
	return p.Applied
}

// peerVersion is the other core node's version from its signed node report
// (cached a few seconds; "" when it cannot be read or the peer is older).
func (s *Server) peerVersion(ctx context.Context) string {
	if s.d.Endpoints == nil {
		return ""
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	r, err := s.d.Endpoints.PeerNodeReport(cctx)
	if err != nil {
		return ""
	}
	return r.Version
}

// clusterCore is the core pair, from this node's HA controller.
func (s *Server) clusterCore(ctx context.Context) cluster.Pair {
	now := time.Now().UTC()
	p := cluster.Pair{Kind: cluster.KindCore, Product: "EasyOpen5GS", Source: "local", At: &now}
	mode, err := s.d.HA.Mode()
	if err != nil || !mode.Paired {
		host, _ := os.Hostname()
		n := cluster.Node{ID: "a", Hostname: host, Role: "single", Answering: cluster.Bool(true), Version: version.Version}
		if s.d.Core != nil {
			if h, err := s.d.Core.HostFacts(ctx); err == nil {
				n.Management = hostAddr(h.MgmtAddress)
			}
		}
		if site := s.appliedSite(ctx); site != nil {
			if nw := core.Network(*site); nw.Transit != nil {
				n.Transit = hostAddr(nw.Transit.Address)
			}
		}
		// The loopback (the BGP source) and the service /32s the node announces,
		// as the core plan has them: a single node holds them all.
		if site := s.appliedSite(ctx); site != nil {
			nw := core.Network(*site)
			if nw.Transit != nil {
				n.Loopback = nw.Transit.SourceAddress
			}
			for _, a := range nw.Advertise {
				p.Floating = append(p.Floating, cluster.Address{Address: hostAddr(a), Purpose: "core-nf", Holder: "a"})
			}
		}
		p.Name, p.Active, p.State, p.Nodes = host, "a", "ok", []cluster.Node{n}
		p.Normalize()
		return p
	}
	pv := pairView(s.d.HA)
	st, fresh, serr := s.d.HA.ReadStatus()
	fresh = fresh && serr == nil
	self := mode.Node
	a, b := pairOrder(self)
	p.Paired, p.Name = true, a.Hostname
	holds := map[string]bool{}
	for _, x := range []hanode.Node{a, b} {
		cn := cluster.Node{ID: string(x.ID), Hostname: x.Hostname, Management: addrText4(x.Management), Transit: addrText4(x.Transit),
			Loopback: addrText4(x.Loopback), Link: addrText4(x.Link), Role: "unknown"}
		if pv != nil {
			if x.ID == self.ID {
				cn.Role = pv.Role
			} else {
				cn.Role = pv.PeerRole
			}
			if pv.Report != nil {
				for _, rn := range pv.Report.Nodes {
					if rn.ID == cn.ID && rn.Holds != nil {
						holds[cn.ID] = *rn.Holds
					}
				}
			}
		}
		if x.ID == self.ID {
			cn.Answering, cn.Version = cluster.Bool(true), version.Version
		} else {
			if fresh {
				cn.Answering = cluster.Bool(!st.Peer.Lost)
				if seen := latestOf(st.Peer.SeenLink, st.Peer.SeenMgmt); !seen.IsZero() {
					seen = seen.UTC()
					cn.LastHeard = &seen
				}
			}
			cn.Version = s.peerVersion(ctx)
		}
		if cn.Role == "active" {
			p.Active = cn.ID
		}
		p.Nodes = append(p.Nodes, cn)
	}
	holder := p.Active
	for id, h := range holds {
		if h {
			holder = id
		}
	}
	if pv != nil && pv.Report != nil {
		for _, a := range pv.Report.Service {
			p.Floating = append(p.Floating, cluster.Address{Address: a, Purpose: "core-nf", Holder: holder})
		}
		if h := pv.Report.Health; h != nil {
			p.Health = &cluster.Health{LinkUp: h.LinkUp, HeartbeatUp: h.HeartbeatUp, ReplicationOK: h.ReplicationOK, ReplicationLagSeconds: h.ReplicationLagSeconds}
		}
	}
	if fresh {
		if seen := latestOf(st.Peer.SeenLink, st.Peer.SeenMgmt); !seen.IsZero() && p.Health != nil {
			seen = seen.UTC()
			p.Health.LastPulse = &seen
		}
	}
	switch {
	case !fresh:
		p.State, p.Reason = "unknown", "the HA controller's status is stale or missing"
	case st.Peer.Lost:
		p.State, p.Degraded, p.Reason = "degraded", true, "the other core node is not heard"
	case p.Active == "":
		p.State, p.Degraded, p.Reason = "degraded", true, "no core node is active"
	case p.Health != nil && p.Health.ReplicationOK != nil && !*p.Health.ReplicationOK:
		p.State, p.Degraded, p.Reason = "degraded", true, "the standby's databases do not follow the active node's"
	default:
		p.State = "ok"
	}
	p.Normalize()
	return p
}

// clusterIMS is the EasyIMS pair, from its link heartbeat.
func (s *Server) clusterIMS(ctx context.Context) cluster.Pair {
	if s.d.Link == nil {
		return cluster.Absent(cluster.KindIMS, "EasyIMS")
	}
	l, err := s.d.Link.ActiveLink(ctx, link.PeerEasyIMS)
	if err != nil || l == nil {
		return cluster.Absent(cluster.KindIMS, "EasyIMS")
	}
	li := linkOf(l, s.appliedSite(ctx))
	p := cluster.Pair{Kind: cluster.KindIMS, Product: "EasyIMS", Name: li.Name, Source: "link", At: li.LastContactAt}
	stale := li.LastContactAt == nil || time.Since(*li.LastContactAt) > clusterContactStale
	if li.Pair == nil {
		n := cluster.Node{ID: "a", Hostname: li.Name, Loopback: li.BGPAddress, Role: "single", Version: li.Version, LastHeard: li.LastContactAt}
		// A single EasyIMS sends its identity in its heartbeat (status.single):
		// its management, transit and loopback addresses and its service /32s.
		if one := imsSingleOf(l); one != nil {
			if one.Hostname != "" {
				n.Hostname = one.Hostname
			}
			n.Management, n.Transit = one.Management, one.Transit
			if one.BGPAddress != "" {
				n.Loopback = one.BGPAddress
			}
			for _, a := range one.Service {
				p.Floating = append(p.Floating, cluster.Address{Address: a, Purpose: "ims", Holder: "a"})
			}
		}
		p.Active, p.Nodes = "a", []cluster.Node{n}
		p.State = "ok"
		if stale {
			p.State, p.Reason = "unknown", "EasyIMS has not called the link for over 3 minutes"
		}
		p.Normalize()
		return p
	}
	pr := li.Pair
	p.Paired = true
	if pr.At != nil {
		p.At = pr.At
	}
	holder := ""
	for _, n := range pr.Nodes {
		cn := cluster.Node{ID: n.ID, Hostname: n.Hostname, Management: n.Management, Transit: n.Transit, Loopback: n.BGPAddress, Link: n.Link, Role: n.Role, Version: n.Version}
		if cn.Role == "" {
			cn.Role = "unknown"
		}
		if cn.Role == "active" {
			p.Active = cn.ID
		}
		if n.Holds != nil && *n.Holds {
			holder = cn.ID
		}
		if n.ID == pr.Node {
			cn.LastHeard = pr.At
		}
		p.Nodes = append(p.Nodes, cn)
	}
	if holder == "" {
		holder = p.Active
	}
	for _, a := range pr.Service {
		p.Floating = append(p.Floating, cluster.Address{Address: a, Purpose: "ims", Holder: holder})
	}
	if h := pr.Health; h != nil {
		p.Health = &cluster.Health{LinkUp: h.LinkUp, HeartbeatUp: h.HeartbeatUp, ReplicationOK: h.ReplicationOK, ReplicationLagSeconds: h.ReplicationLagSeconds, LastPulse: pr.At}
	}
	switch {
	case stale:
		p.State, p.Reason = "unknown", "EasyIMS has not called the link for over 3 minutes"
	case p.Active == "":
		p.State, p.Degraded, p.Reason = "degraded", true, "no EasyIMS node reports itself active"
	case p.Health != nil && ((p.Health.HeartbeatUp != nil && !*p.Health.HeartbeatUp) || (p.Health.ReplicationOK != nil && !*p.Health.ReplicationOK)):
		p.State, p.Degraded, p.Reason = "degraded", true, "the EasyIMS nodes do not hear each other, or its standby does not follow"
	default:
		p.State = "ok"
	}
	p.Normalize()
	return p
}

// ------------------------------------------------------------- the ePDG

// epdgSettingName keeps the ePDG nodes' management addresses (app_settings).
const epdgSettingName = "cluster.epdg"

// ClusterEPDGSettings is where the core reads the ePDG pair from.
type ClusterEPDGSettings struct {
	Nodes []string `json:"nodes" maxItems:"2" example:"[\"198.51.100.60\",\"198.51.100.61\"]" doc:"The ePDG nodes' management addresses (address, or address:port when the role listens elsewhere than TCP 7846): the core reads each node's public role at http://<address>:7846/ha/role. Empty: the ePDG pair is not read (shown unknown when the core has an ePDG address, absent otherwise)"`
}

// epdgSpec is the ePDG pair as the core reads it from its role.
var epdgSpec = rolePairSpec{
	kind: cluster.KindEPDG, product: "EasyCore-ePDG", roleProduct: "epdg",
	word: "ePDG", an: "an", title: "ePDG",
	path: "/ha/cluster/epdg", setting: epdgSettingName, keySecret: epdgKeySecret,
	polls:   &epdgPolls,
	planned: epdgPlanned,
	purpose: func(site *core.Site, _ int, a string) string { return epdgPurpose(site, a) },
}

func (s *Server) epdgSettings(ctx context.Context) ClusterEPDGSettings {
	return ClusterEPDGSettings{Nodes: s.nodeSettings(ctx, epdgSettingName)}
}

// epdgPlanned is the ePDG's addresses in the core plan: its SWu addresses
// and the AAA peers. The plan has an ePDG when it names any.
func epdgPlanned(site *core.Site) ([]string, bool) {
	planned := []string{}
	if site != nil {
		if a := hostAddr(site.IMS.EPDG); a != "" {
			planned = append(planned, a)
		}
		for _, x := range site.IMS.EPDGSWu {
			if a := hostAddr(x); a != "" && !slices.Contains(planned, a) {
				planned = append(planned, a)
			}
		}
		for _, p := range site.IMS.AAAPeers {
			if a := hostAddr(p.Address); a != "" && !slices.Contains(planned, a) {
				planned = append(planned, a)
			}
		}
	}
	return planned, len(planned) > 0
}

// epdgPurpose names an ePDG floating address from the core plan: the
// ePDG's SWu address (epdg), an AAA peer (aaa), anything else (epdg-service).
func epdgPurpose(site *core.Site, a string) string {
	if site == nil {
		return "epdg-service"
	}
	if hostAddr(site.IMS.EPDG) == a || slices.ContainsFunc(site.IMS.EPDGSWu, func(x string) bool { return hostAddr(x) == a }) {
		return "epdg"
	}
	for _, p := range site.IMS.AAAPeers {
		if hostAddr(p.Address) == a {
			return "aaa"
		}
	}
	return "epdg-service"
}

// clusterEPDG is the ePDG pair, from its nodes' public role.
func (s *Server) clusterEPDG(ctx context.Context) cluster.Pair {
	return s.clusterEPDGFrom(ctx, s.epdgSettings(ctx))
}

// clusterEPDGFrom reads the ePDG pair at the nodes cfg names.
func (s *Server) clusterEPDGFrom(ctx context.Context, cfg ClusterEPDGSettings) cluster.Pair {
	return epdgSpec.pair(ctx, s.appliedSite(ctx), cfg.Nodes)
}

// ------------------------------------------------------------- EasyDNS

// clusterDNS is the EasyDNS pair: from the EasyDNS API when the core owns
// it, else only what its link says.
func (s *Server) clusterDNS(ctx context.Context) cluster.Pair {
	if s.d.EasyDNS != nil {
		if p := s.d.EasyDNS.ClusterPair(ctx); p.State != "absent" {
			return p
		}
	}
	if s.d.Link != nil {
		if l, err := s.d.Link.ActiveLink(ctx, link.PeerEasyDNS); err == nil && l != nil {
			p := cluster.Pair{Kind: cluster.KindDNS, Product: "EasyDNS", Name: l.Peer.Name, Source: "link", At: l.LastContactAt,
				State: "unknown", Reason: "linked but not owned by this core: adopt it with its owner codes to read its nodes"}
			p.Normalize()
			return p
		}
	}
	return cluster.Absent(cluster.KindDNS, "EasyDNS")
}

// clusterModel is the whole cluster as this node sees it.
func (s *Server) clusterModel(ctx context.Context) *cluster.Model {
	m := &cluster.Model{SchemaID: cluster.Schema, At: time.Now().UTC()}
	if mode, err := s.d.HA.Mode(); err == nil && mode.Paired {
		m.Reporter = string(mode.Node.ID)
	}
	m.Pairs = []cluster.Pair{s.clusterCore(ctx), s.clusterIMS(ctx), s.clusterEPDG(ctx), s.clusterDNS(ctx)}
	// The Wi-Fi gateway follows the four only when the stack has one.
	if agw := s.clusterAGW(ctx); agw.State != "absent" {
		m.Pairs = append(m.Pairs, agw)
	}
	m.BGP = clusterSessions(s.bgpReadings(ctx), m.Pairs)
	s.annotateSwitch(ctx, m)
	s.addManager(ctx, m)
	return m
}

// addManager adds the EasyManager that owns this core (the owner record and
// the owner token's last use) to the model.
func (s *Server) addManager(ctx context.Context, m *cluster.Model) {
	if s.d.Owner == nil {
		return
	}
	rec, err := s.d.Owner.Current(ctx)
	if err != nil || rec == nil {
		return
	}
	seen, health := s.d.Owner.Seen(ctx, rec)
	m.Manager = &cluster.Manager{Name: rec.Name, Version: rec.Version, Management: rec.Management, Transit: rec.Transit, Address: rec.Address,
		URL: rec.ManagerURL(), Health: health, SeenAt: &seen, Nodes: managerNodes(rec.Nodes, rec.UpdatedAt, time.Now())}
}

// managerNodes is the EasyManager pair's nodes as the owner record names them
// (PUT /owner nodes[]: name, API URL, pin; the first is node a, the second
// node b) with what EasyManager told about each: role (active or standby),
// management, transit and loopback address and health. It gives none for
// fewer than two: a single EasyManager is drawn as one node. A record older
// than owner.StaleAfter (three resend intervals) says nothing about roles and
// health any more: both are "unknown", so a stopped EasyManager is not drawn
// as if its roles still held. A node the record does not describe (an older
// EasyManager) is "unknown" too. A node's management address is its own, else
// the host its URL names.
func managerNodes(in []owner.ManagerNode, updated, now time.Time) []cluster.ManagerNode {
	if len(in) < 2 {
		return nil
	}
	stale := now.Sub(updated) > owner.StaleAfter
	out := make([]cluster.ManagerNode, 0, 2)
	for i, n := range in[:2] {
		id := string(rune('a' + i))
		name := n.Name
		if name == "" {
			name = "Node " + strings.ToUpper(id)
		}
		mn := cluster.ManagerNode{ID: id, Name: name, Role: "unknown", Health: "unknown", URL: n.URL,
			Management: n.Management, Transit: n.Transit, Loopback: n.Loopback}
		if !stale {
			if n.Role == "active" || n.Role == "standby" {
				mn.Role = n.Role
			}
			if n.Health == "ok" || n.Health == "failing" {
				mn.Health = n.Health
			}
		}
		if mn.Management == "" {
			if u, err := url.Parse(n.URL); err == nil {
				mn.Management = u.Hostname()
			}
		}
		out = append(out, mn)
	}
	return out
}

// ClusterEPDGInput is PUT /ha/cluster/epdg.
type ClusterEPDGInput struct {
	Body ClusterEPDGSettings
}

func (s *Server) registerCluster() {
	if s.d.Link != nil {
		s.d.Link.SetCluster(s.clusterModel)
	}
	s.registerClusterReport()
	s.registerClusterEPDGKey()
	s.registerClusterAGW()
	huma.Register(s.api, huma.Operation{OperationID: "getHACluster", Method: http.MethodGet, Path: "/ha/cluster", Tags: []string{"high-availability"},
		Summary: "The whole EasyCore cluster: the core, EasyIMS, ePDG, EasyDNS and Wi-Fi gateway pairs",
		Description: "Every pair of the stack in one shape (schema easycore.cluster/v1), always in the order core, ims, epdg, dns, then agw (the Wi-Fi " +
			"gateway, EasyAGW) when the stack has one: per node its " +
			"addresses (management, transit, loopback, pair link), role and whether it answers; per pair the active node, the floating addresses, " +
			"health and state (ok, degraded, down, unknown, absent). The core reads itself from its HA controller, EasyIMS from its link, EasyDNS " +
			"from the EasyDNS API, the ePDG and the Wi-Fi gateway from their nodes' public role (PUT /ha/cluster/epdg, PUT /ha/cluster/agw; the Wi-Fi " +
			"gateway's active node may add its service: the agw block). Per pair, switch says whether this core can switch " +
			"it over now (POST /ha/cluster/switchover) and, when not, why. EasyIMS and EasyDNS get the same model in their " +
			"link manifests (each sets switch for its own path). Needs ha.read. The standby serves it without a sign-in (like its /ha/status): the active node's model from its signed " +
			"GET /ha/cluster-report, or, when that cannot be read, the core pair from its own HA controller and every other pair unknown."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body cluster.Model }, error) {
			if _, err := require(ctx, auth.PermHARead); err != nil {
				return nil, err
			}
			return &struct{ Body cluster.Model }{Body: *s.clusterModel(ctx)}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "getHAClusterEPDG", Method: http.MethodGet, Path: "/ha/cluster/epdg", Tags: []string{"high-availability"},
		Summary: "Where the core reads the ePDG pair from",
		Description: "The ePDG nodes' management addresses the cluster view polls (GET http://<address>:7846/ha/role, 2 s timeout), and whether the core " +
			"holds the ePDG pair's switchover key (its key ID, never the key; PUT /ha/cluster/epdg/switchover-key). Needs ha.read."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body ClusterEPDGView }, error) {
			if _, err := require(ctx, auth.PermHARead); err != nil {
				return nil, err
			}
			return &struct{ Body ClusterEPDGView }{Body: s.epdgView(ctx)}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "putHAClusterEPDG", Method: http.MethodPut, Path: "/ha/cluster/epdg", Tags: []string{"high-availability"},
		Summary: "Set the ePDG nodes' management addresses for the cluster view",
		Description: "One or two addresses (address, or address:port); empty turns the poll off. Nothing is sent to the ePDG: its role is public " +
			"and read-only (a switchover is the one signed call, under the switchover key). Needs ha.write."},
		func(ctx context.Context, in *ClusterEPDGInput) (*struct{ Body ClusterEPDGSettings }, error) {
			if _, err := require(ctx, auth.PermHAWrite); err != nil {
				return nil, err
			}
			nodes, err := checkNodes(in.Body.Nodes)
			if err != nil {
				return nil, err
			}
			out := ClusterEPDGSettings{Nodes: nodes}
			if s.d.DB == nil {
				return nil, problem(http.StatusServiceUnavailable, "", "no database")
			}
			if err := s.putSetting(ctx, epdgSettingName, out); err != nil {
				return nil, s.internal(err)
			}
			s.auditWrite(ctx, audit.Entry{Action: "ha.cluster.epdg", TargetType: "ha", Details: map[string]any{"nodes": out.Nodes}, Result: audit.ResultSuccess})
			return &struct{ Body ClusterEPDGSettings }{Body: out}, nil
		})
}
