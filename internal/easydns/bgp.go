package easydns

// BGP between the core and the EasyDNS servers it owns. Phones ask ns1 and
// ns2 by their own addresses (the UE pools are not NATed toward EasyDNS),
// and only BGP from the core tells EasyDNS where those pools live. So the
// adoption's bgp step peers every core node with every EasyDNS node,
// loopback to loopback (multihop 2, BFD), the same way the core peers with
// EasyIMS: the core announces the UE pools and accepts nothing; EasyDNS
// accepts those pools alone (a custom import policy, after its guard) and
// announces nothing over BGP (its /32s stay in OSPF).
//
// The core changes both sides: EasyDNS's network model with the owner token
// (preview, apply, confirm, standby sync), then the core plan in force
// (dns.bgp), and waits until EasyDNS has the sessions up and a route to
// every pool. Re-running the adoption re-runs the step.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// StepBGP is the adoption's BGP step.
const StepBGP = "bgp"

// DefaultEasyDNSASN is EasyDNS's AS when its network runs no BGP yet (the
// core is 65030, EasyIMS 65010).
const DefaultEasyDNSASN = 65020

// coreNeighborPrefix starts the description of the neighbors the core adds
// to EasyDNS's model (the step owns them: it replaces them on a re-run).
const coreNeighborPrefix = "EasyOpen5GS core"

// CoreBGP is the core's side of the peering.
type CoreBGP struct {
	// ASN is the core's local AS.
	ASN uint32 `json:"asn" doc:"The core's local AS"`
	// Speakers are the core nodes' BGP loopbacks (their update sources).
	Speakers []BGPSpeaker `json:"speakers" doc:"The core nodes' BGP loopbacks: each peers with every EasyDNS node from it"`
	// Pools are the UE pools the core announces to EasyDNS.
	Pools []string `json:"pools" doc:"The UE pools announced to EasyDNS: the announced ones and every pool whose phones get the core's DNS or EasyDNS's"`
	// Peers are the EasyDNS neighbors in the plan in force (dns.bgp).
	Peers []BGPPeer `json:"peers" doc:"The EasyDNS nodes in the core plan in force (dns.bgp)"`
	// Why says why there is no speaker ("" when there is one).
	Why string `json:"why,omitempty" required:"false" doc:"Why the core cannot peer (no BGP loopback)"`
}

// BGPSpeaker is a core node's BGP loopback.
type BGPSpeaker struct {
	Node    string `json:"node" doc:"The core node: a or b (empty on a single core)"`
	Address string `json:"address" doc:"Its BGP loopback"`
}

// BGPPeer is an EasyDNS node as the core's BGP neighbor.
type BGPPeer struct {
	Node         string `json:"node" enum:"a,b"`
	Address      string `json:"address" doc:"The EasyDNS node's loopback (its name server address)"`
	ASN          uint32 `json:"asn" doc:"EasyDNS's AS"`
	UpdateSource string `json:"update_source" doc:"The core's BGP loopback (each core node uses its own)"`
	BFD          bool   `json:"bfd"`
	Multihop     int    `json:"multihop"`
}

// wantPeers are the EasyDNS nodes as the core's neighbors.
func wantPeers(rec *Record, c CoreBGP, asn uint32) []BGPPeer {
	var out []BGPPeer
	src := ""
	if len(c.Speakers) > 0 {
		src = c.Speakers[0].Address
	}
	for _, ns := range nameServers(rec) {
		out = append(out, BGPPeer{Node: ns.Node, Address: ns.Address, ASN: asn, UpdateSource: src, BFD: true, Multihop: 2})
	}
	return out
}

func samePeers(a, b []BGPPeer) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		x.Node, y.Node = "", ""
		if x != y {
			return false
		}
	}
	return true
}

// PeerCore puts the core's BGP neighbors on EasyDNS's model: one per core
// node loopback (multihop 2 from EasyDNS's loopback src, BFD), importing
// the pools alone. The neighbors the core added before are replaced; BGP is
// turned on as defaultASN when off. It returns the model and EasyDNS's AS.
func PeerCore(raw json.RawMessage, c CoreBGP, src string, defaultASN uint32) (json.RawMessage, uint32, error) {
	m, err := decode(raw)
	if err != nil {
		return nil, 0, err
	}
	// The model is the active node's: the update source must be an address
	// of that node (EasyDNS rewrites it to each node's own loopback), so it
	// is the loopback the model carries, not necessarily node a's.
	if own := modelLoopback(m); own != "" {
		src = own
	}
	if !validIPv4(src) {
		return nil, 0, fmt.Errorf("EasyDNS's loopback %q: an IPv4 address", src)
	}
	r := child(m, "routing")
	if r == nil {
		return nil, 0, fmt.Errorf("EasyDNS's network runs no dynamic routing: its OSPF must be set up first")
	}
	b := child(r, "bgp")
	if b == nil {
		b = obj{"asn": defaultASN, "graceful_restart": "helper", "neighbors": []any{}}
		r["bgp"] = b
	}
	asn := uint32(num(b, "asn"))
	if asn == 0 {
		asn = defaultASN
		b["asn"] = asn
	}
	if asn == c.ASN {
		return nil, 0, fmt.Errorf("EasyDNS runs BGP as AS %d, the core's own AS: the peering is eBGP, give EasyDNS another AS", asn)
	}
	var accept []any
	for _, p := range c.Pools {
		accept = append(accept, p+" le 32")
	}
	if accept == nil {
		accept = []any{}
	}
	speakers := map[string]bool{}
	for _, sp := range c.Speakers {
		speakers[sp.Address] = true
	}
	nbs := []any{}
	for _, e := range list(b, "neighbors") {
		n, ok := e.(obj)
		if ok && (speakers[str(n, "address")] || strings.HasPrefix(str(n, "description"), coreNeighborPrefix)) {
			continue
		}
		nbs = append(nbs, e)
	}
	for _, sp := range c.Speakers {
		desc := coreNeighborPrefix
		if sp.Node != "" {
			desc += " node " + strings.ToUpper(sp.Node)
		}
		nbs = append(nbs, obj{
			"address": sp.Address, "remote_asn": c.ASN, "description": desc + ": announces its UE pools",
			"auth": "none", "password_set": false, "keepalive": 0, "hold": 0, "bfd": true, "bfd_strict": false,
			"multihop": 2, "update_source": src,
			"max_prefix": 100, "max_prefix_mode": "restart", "max_prefix_retry": 15, "shutdown": false,
			"import": obj{"preset": "custom", "accept": accept, "prefer_learned_default": false},
		})
	}
	b["neighbors"] = nbs
	out, err := json.Marshal(m)
	return out, asn, err
}

// modelLoopback is the IPv4 /32 on the model's dummy-loopback ("" without).
func modelLoopback(m obj) string {
	for _, e := range list(m, "interfaces") {
		f, ok := e.(obj)
		if !ok || str(f, "name") != loopbackLink {
			continue
		}
		for _, a := range list(f, "addresses") {
			if s, ok := a.(string); ok {
				if p, err := netip.ParsePrefix(s); err == nil && p.Addr().Is4() {
					return p.Addr().String()
				}
			}
		}
	}
	return ""
}

// UnpeerCore takes the core's neighbors off EasyDNS's model.
func UnpeerCore(raw json.RawMessage) (json.RawMessage, error) {
	m, err := decode(raw)
	if err != nil {
		return nil, err
	}
	if b := child(child(m, "routing"), "bgp"); b != nil {
		nbs := []any{}
		for _, e := range list(b, "neighbors") {
			if n, ok := e.(obj); ok && strings.HasPrefix(str(n, "description"), coreNeighborPrefix) {
				continue
			}
			nbs = append(nbs, e)
		}
		b["neighbors"] = nbs
	}
	return json.Marshal(m)
}

// routingStatus is EasyDNS's GET /network/routing/status, as the core reads it.
type routingStatus struct {
	BGP *struct {
		ASN       uint32        `json:"asn"`
		Neighbors []BGPNeighbor `json:"neighbors"`
	} `json:"bgp"`
	BFD []struct {
		Peer   string `json:"peer"`
		Status string `json:"status"`
	} `json:"bfd"`
}

// BGPNeighbor is one BGP session as EasyDNS's active node sees it.
type BGPNeighbor struct {
	Address     string `json:"address"`
	Description string `json:"description"`
	RemoteAS    uint32 `json:"remote_as"`
	State       string `json:"state" doc:"Established, Active, Connect, OpenSent, OpenConfirm or Idle"`
	UpMs        int64  `json:"up_ms" doc:"How long the session has been up (ms)"`
	Received    int    `json:"received" doc:"Routes received, before the import policy"`
	Accepted    int    `json:"accepted" doc:"Routes accepted"`
	Sent        int    `json:"sent"`
	BFD         string `json:"bfd,omitempty" required:"false" doc:"The BFD session's state; empty when BFD is off"`
}

// ribRoute is one route of EasyDNS's GET /network/routing/rib.
type ribRoute struct {
	Prefix    string   `json:"prefix"`
	Protocol  string   `json:"protocol"`
	Selected  bool     `json:"selected"`
	Installed bool     `json:"installed"`
	NextHops  []string `json:"next_hops"`
}

// PoolRoute is whether EasyDNS routes a UE pool back to the core.
type PoolRoute struct {
	Pool     string   `json:"pool"`
	OK       bool     `json:"ok" doc:"A BGP route to the pool is installed on EasyDNS's active node"`
	NextHops []string `json:"next_hops" doc:"Where the route goes (the core nodes' loopbacks, through the router)"`
}

// BGPView is the peering as EasyDNS's active node sees it.
type BGPView struct {
	Core     CoreBGP       `json:"core"`
	ASN      uint32        `json:"asn" doc:"EasyDNS's AS (0: it runs no BGP)"`
	Node     string        `json:"node" doc:"The EasyDNS node read (the active one)"`
	Sessions []BGPNeighbor `json:"sessions" doc:"Its sessions with the core nodes"`
	Routes   []PoolRoute   `json:"routes" doc:"Its routes to the UE pools the core announces"`
	Error    string        `json:"error,omitempty" required:"false" doc:"Why EasyDNS could not be read"`
}

// readBGP reads EasyDNS's sessions with the core and its routes to the pools.
func (s *Service) readBGP(ctx context.Context, p *Pair, c CoreBGP) (*BGPView, error) {
	v := &BGPView{Core: c, Node: p.Current(), Sessions: []BGPNeighbor{}, Routes: []PoolRoute{}}
	var st routingStatus
	if err := p.Do(ctx, Call{Method: http.MethodGet, Path: "/network/routing/status", Out: &st}); err != nil {
		return v, err
	}
	speakers := map[string]bool{}
	for _, sp := range c.Speakers {
		speakers[sp.Address] = true
	}
	if st.BGP != nil {
		v.ASN = st.BGP.ASN
		for _, n := range st.BGP.Neighbors {
			if speakers[n.Address] || strings.HasPrefix(n.Description, coreNeighborPrefix) {
				v.Sessions = append(v.Sessions, n)
			}
		}
	}
	var rib []ribRoute
	if err := p.Do(ctx, Call{Method: http.MethodGet, Path: "/network/routing/rib", Query: map[string][]string{"protocol": {"bgp"}}, Out: &rib}); err != nil {
		return v, err
	}
	for _, pool := range c.Pools {
		pr := PoolRoute{Pool: pool, NextHops: []string{}}
		want, err := netip.ParsePrefix(pool)
		for _, r := range rib {
			got, e := netip.ParsePrefix(r.Prefix)
			if err == nil && e == nil && r.Installed && got.Masked() == want.Masked() {
				pr.OK, pr.NextHops = true, r.NextHops
			}
		}
		v.Routes = append(v.Routes, pr)
	}
	return v, nil
}

// bgpChecks are the peering's checks: every core node's session is up on
// EasyDNS's active node, and it routes every pool back to the core.
func bgpChecks(v *BGPView, err error) []Check {
	c := Check{Name: "bgp sessions"}
	r := Check{Name: "routes to the UE pools"}
	if err != nil {
		c.Detail, r.Detail = err.Error(), err.Error()
		return []Check{c, r}
	}
	var down []string
	for _, sp := range v.Core.Speakers {
		i := slices.IndexFunc(v.Sessions, func(n BGPNeighbor) bool { return n.Address == sp.Address })
		switch {
		case i < 0:
			down = append(down, sp.Address+": not configured")
		case v.Sessions[i].State != "Established":
			down = append(down, sp.Address+": "+v.Sessions[i].State)
		}
	}
	switch {
	case len(v.Core.Speakers) == 0:
		c.Detail = "the core has no BGP loopback"
		if v.Core.Why != "" {
			c.Detail = v.Core.Why
		}
	case len(down) > 0:
		c.Detail = fmt.Sprintf("EasyDNS node %s: %s", strings.ToUpper(v.Node), strings.Join(down, "; "))
	default:
		c.OK, c.Detail = true, fmt.Sprintf("EasyDNS node %s has its session with every core node up (%s)", strings.ToUpper(v.Node), speakerText(v.Core.Speakers))
	}
	var missing []string
	for _, pr := range v.Routes {
		if !pr.OK {
			missing = append(missing, pr.Pool)
		}
	}
	switch {
	case len(v.Core.Pools) == 0:
		r.OK, r.Detail = true, "no UE pool asks the core's DNS"
	case len(missing) > 0:
		r.Detail = "EasyDNS has no route back to " + strings.Join(missing, ", ") + ": the phones' DNS answers would be lost"
	default:
		r.OK, r.Detail = true, "EasyDNS routes "+strings.Join(v.Core.Pools, ", ")+" to the core over BGP"
	}
	return []Check{c, r}
}

// BGP is GET /easydns/bgp: the peering as EasyDNS's active node sees it.
func (s *Service) BGP(ctx context.Context) (*BGPView, error) {
	rec, err := s.adopted(ctx)
	if err != nil {
		return nil, err
	}
	if s.d.Plan == nil {
		return nil, errf(503, "easydns.unavailable", "the core plan is not available")
	}
	c, err := s.d.Plan.BGP(ctx)
	if err != nil {
		return nil, err
	}
	p, err := s.ownPair(ctx, rec)
	if err != nil {
		return &BGPView{Core: c, Sessions: []BGPNeighbor{}, Routes: []PoolRoute{}, Error: err.Error()}, nil
	}
	v, err := s.readBGP(ctx, p, c)
	if err != nil {
		v.Error = err.Error()
	}
	return v, nil
}

// bgp is the adoption's BGP step.
func (r *run) bgp() error {
	if r.s.d.Plan == nil {
		r.note("skipped: this core has no plan to peer from")
		return nil
	}
	ctx := r.ctx()
	c, err := r.s.d.Plan.BGP(ctx)
	if err != nil {
		return err
	}
	if len(c.Speakers) == 0 {
		r.note("skipped: %s", orText(c.Why, "the core has no BGP loopback"))
		return nil
	}
	if len(c.Pools) == 0 {
		r.note("skipped: no UE pool asks the core's DNS")
		return nil
	}
	p, err := r.pair()
	if err != nil {
		return err
	}
	src := r.rec.Addresses.Node("a").Loopback
	var asn uint32
	if _, err := r.s.pushModel(ctx, r.rec, p, func(m json.RawMessage) (json.RawMessage, string, error) {
		out, a, err := PeerCore(m, c, src, DefaultEasyDNSASN)
		asn = a
		return out, "", err
	}, r.note); err != nil {
		return &Error{Status: 502, Code: "easydns.bgp", Detail: "EasyDNS's BGP with the core: " + err.Error()}
	}
	r.note("EasyDNS (AS %d) peers with %s, accepting %s", asn, speakerText(c.Speakers), strings.Join(c.Pools, ", "))
	want := wantPeers(r.rec, c, asn)
	if !samePeers(c.Peers, want) {
		id, err := r.s.d.Plan.SetBGP(ctx, want, r.actor)
		if err != nil {
			return &Error{Status: 409, Code: "easydns.bgp", Detail: "the core plan with the EasyDNS neighbors: " + err.Error()}
		}
		r.note("deploying the core plan with the EasyDNS nodes as BGP neighbors (job %d)", id)
		if err := r.s.d.Plan.Wait(ctx, id); err != nil {
			return &Error{Status: 409, Code: "easydns.bgp", Detail: fmt.Sprintf("the core deployment (job %d): %v", id, err)}
		}
	}
	end := r.s.now().Add(r.s.d.BGPWait)
	for {
		v, err := r.s.readBGP(ctx, p, c)
		cs := bgpChecks(v, err)
		if cs[0].OK && cs[1].OK {
			r.note("%s; %s", cs[0].Detail, cs[1].Detail)
			return nil
		}
		if r.s.now().After(end) {
			return &Error{Status: 504, Code: "easydns.bgp_down", Detail: failed(cs)}
		}
		r.note("waiting for BGP: %s", failed(cs))
		if err := sleepCtx(ctx, r.s.d.Poll); err != nil {
			return err
		}
	}
}

func speakerText(l []BGPSpeaker) string {
	var out []string
	for _, sp := range l {
		out = append(out, sp.Address)
	}
	return strings.Join(out, " and ")
}

func orText(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// The UE-source check: a recursive query from a UE pool's gateway address
// (on the UPF's TUN) reaches ns1 and ns2 and the answer comes back, which
// proves EasyDNS routes the pool back to this core.

// UESource is a UE pool and the gateway address queries are sent from.
type UESource struct {
	DNN     string `json:"dnn"`
	Pool    string `json:"pool"`
	Address string `json:"address" doc:"The pool's gateway (on the UPF's TUN)"`
}

// SourceResolver resolves name at server with RD set, from the local address src.
type SourceResolver func(ctx context.Context, server, name, src string) ([]string, error)

// ueSourceChecks look the first name up at every server from every source.
func (s *Service) ueSourceChecks(ctx context.Context, servers []NameServer, names []LookupName, sources []UESource) []Check {
	if len(sources) == 0 || len(names) == 0 || s.d.ResolveFrom == nil {
		return nil
	}
	n := names[0]
	var out []Check
	for _, src := range sources {
		c := Check{Name: "phones on " + src.DNN}
		var bad []string
		for _, ns := range servers {
			got, err := s.d.ResolveFrom(ctx, ns.Address, n.Name, src.Address)
			switch {
			case err != nil:
				bad = append(bad, fmt.Sprintf("%s: %v", ns.Name, err))
			case !slices.Contains(got, n.Data):
				bad = append(bad, fmt.Sprintf("%s answers %s, not %s", ns.Name, orNone(got), n.Data))
			}
		}
		if len(bad) > 0 {
			c.Detail = fmt.Sprintf("from %s (%s): %s", src.Address, src.Pool, strings.Join(bad, "; "))
		} else {
			c.OK, c.Detail = true, fmt.Sprintf("a query from %s (%s) is answered by %s", src.Address, src.Pool, serverNames(servers))
		}
		out = append(out, c)
	}
	return out
}

func serverNames(l []NameServer) string {
	var out []string
	for _, n := range l {
		out = append(out, n.Name)
	}
	return strings.Join(out, " and ")
}

// bgpChecksNow reads the peering and checks it (nothing when the core
// cannot tell).
func (s *Service) bgpChecksNow(ctx context.Context, rec *Record) []Check {
	if s.d.Plan == nil {
		return nil
	}
	c, err := s.d.Plan.BGP(ctx)
	if err != nil {
		return []Check{{Name: "bgp sessions", Detail: err.Error()}}
	}
	if len(c.Pools) == 0 {
		return nil
	}
	p, err := s.ownPair(ctx, rec)
	if err != nil {
		return bgpChecks(nil, err)
	}
	v, err := s.readBGP(ctx, p, c)
	return bgpChecks(v, err)
}
