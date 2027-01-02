package easydns

// Operating the EasyDNS servers after the adoption, from the core's DNS
// page: their network (the model EasyDNS keeps, read, previewed and applied
// through EasyDNS's own preview/apply/confirm API with the owner token) and
// lookups at their name servers. Everything goes to the active node of a
// pair, which holds the pair's one network model: node b's network is never
// pushed (its own identity, transit address and loopback come from the pair
// and EasyDNS renders the replicated model with them).

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/jobs"
)

// ------------------------------------------------------------- network

// NetNode is one EasyDNS node's identity on the network page.
type NetNode struct {
	Node       string `json:"node" enum:"a,b"`
	Role       string `json:"role" doc:"active, standby, single, promoting, demoting, fault or unknown"`
	Answering  bool   `json:"answering" doc:"Its public role endpoint answered just now"`
	Management string `json:"management" doc:"Its management address (web UI and API)"`
	Transit    string `json:"transit,omitempty" required:"false" doc:"Its transit address with the prefix length (its OSPF router ID)"`
	Loopback   string `json:"loopback,omitempty" required:"false" doc:"Its node loopback /32: the name server it answers on"`
	Link       string `json:"link,omitempty" required:"false" doc:"Its pair-link (ha0) address; never announced"`
	NSName     string `json:"ns_name,omitempty" required:"false" doc:"The name server it serves (ns1 on node a, ns2 on node b)"`
}

// NetIface is one interface of the model.
type NetIface struct {
	Name        string   `json:"name"`
	Kind        string   `json:"kind" doc:"ethernet, dummy, vlan, bond or bridge"`
	Enabled     bool     `json:"enabled"`
	DHCP4       bool     `json:"dhcp4"`
	Addresses   []string `json:"addresses" doc:"Static addresses with their prefix length"`
	Gateway4    string   `json:"gateway4,omitempty" required:"false"`
	MTU         int      `json:"mtu,omitempty" required:"false"`
	Description string   `json:"description,omitempty" required:"false"`
}

// NetTransit is OSPF on one transit link.
type NetTransit struct {
	Interface string `json:"interface"`
	OSPF      bool   `json:"ospf" doc:"OSPF runs on the link"`
	Area      string `json:"area,omitempty" required:"false"`
	Network   string `json:"network,omitempty" required:"false" doc:"broadcast or point-to-point"`
	Cost      int    `json:"cost" doc:"0: FRR's default"`
	Priority  int    `json:"priority" doc:"The DR election priority (0: never DR, as a pair needs)"`
	Hello     int    `json:"hello" doc:"Seconds; 0: the default"`
	Dead      int    `json:"dead" doc:"Seconds; 0: the default"`
	Auth      string `json:"auth,omitempty" required:"false" doc:"none, md5 or hmac-sha256"`
	BFD       bool   `json:"bfd"`
	MTUIgnore bool   `json:"mtu_ignore"`
}

// NetAdvert is one announced prefix.
type NetAdvert struct {
	Prefix      string   `json:"prefix"`
	Kind        string   `json:"kind,omitempty" required:"false"`
	Interface   string   `json:"interface,omitempty" required:"false"`
	Via         []string `json:"via" doc:"ospf, bgp or both"`
	Description string   `json:"description,omitempty" required:"false"`
}

// NetNeighbor is one BGP neighbor.
type NetNeighbor struct {
	Address      string `json:"address"`
	RemoteASN    int    `json:"remote_asn"`
	UpdateSource string `json:"update_source,omitempty" required:"false"`
	Description  string `json:"description,omitempty" required:"false"`
	BFD          bool   `json:"bfd"`
	Shutdown     bool   `json:"shutdown"`
}

// NetRoute is one static route.
type NetRoute struct {
	Destination string `json:"destination"`
	Gateway     string `json:"gateway,omitempty" required:"false"`
	Interface   string `json:"interface,omitempty" required:"false"`
	Metric      int    `json:"metric,omitempty" required:"false"`
	Description string `json:"description,omitempty" required:"false"`
}

// NetSummary is the model in the words of the page.
type NetSummary struct {
	RouterID   string        `json:"router_id,omitempty" required:"false" doc:"The OSPF/BGP router ID; on a pair each node uses its own transit address"`
	Interfaces []NetIface    `json:"interfaces"`
	Transits   []NetTransit  `json:"transits"`
	Advertise  []NetAdvert   `json:"advertise"`
	Import     string        `json:"import,omitempty" required:"false" doc:"The routes accepted from the network: all, default-only or none (and the accept/reject lists)"`
	ASN        int           `json:"asn,omitempty" required:"false" doc:"The BGP AS number; 0: no BGP"`
	Neighbors  []NetNeighbor `json:"neighbors"`
	Routes     []NetRoute    `json:"routes"`
}

// NetChangeRec is the last network change the core made after the
// adoption (POST /easydns/network/apply).
type NetChangeRec struct {
	JobID   uint64     `json:"job_id,omitempty" required:"false"`
	By      string     `json:"by,omitempty" required:"false"`
	At      *time.Time `json:"at,omitempty" required:"false"`
	Node    string     `json:"node,omitempty" required:"false" doc:"The node that applied it (the active node)"`
	TxID    string     `json:"tx_id,omitempty" required:"false" doc:"EasyDNS's network transaction"`
	Outcome string     `json:"outcome,omitempty" required:"false" enum:",running,unchanged,applied,failed" doc:"running; unchanged (nothing to apply); applied (confirmed and kept); failed (EasyDNS reverted it or refused it: error says why)"`
	Standby string     `json:"standby,omitempty" required:"false" doc:"On a pair: the standby's render after the change (done, or why not)"`
	Error   string     `json:"error,omitempty" required:"false"`
}

// NetworkView is GET /easydns/network.
type NetworkView struct {
	Adopted bool      `json:"adopted" doc:"This core owns EasyDNS servers"`
	Pair    bool      `json:"pair" doc:"The EasyDNS servers are a formed pair: one network model, kept on the active node and rendered by each node with its own identity"`
	From    string    `json:"from,omitempty" required:"false" enum:",a,b" doc:"The node that answered (the active node of a pair)"`
	Nodes   []NetNode `json:"nodes" doc:"Each node's identity: role, management, transit, loopback (its name server) and pair link"`
	// Model is the network model as EasyDNS keeps it, every field.
	Model    map[string]any `json:"model,omitempty" required:"false" doc:"The network model exactly as EasyDNS keeps it (every field; POST /easydns/network/preview and /apply take it back)"`
	Summary  NetSummary     `json:"summary"`
	Live     []LiveLink     `json:"live" doc:"The answering node's interfaces as they are now"`
	Pending  *NetworkTx     `json:"pending,omitempty" required:"false" doc:"A change on EasyDNS waiting for its confirmation"`
	Warnings []string       `json:"warnings" doc:"EasyDNS's own warnings about its network"`
	Last     *NetChangeRec  `json:"last,omitempty" required:"false" doc:"The last network change the core made"`
	Error    string         `json:"error,omitempty" required:"false" doc:"Why the model could not be read"`
}

func (s *Service) adopted(ctx context.Context) (*Record, error) {
	rec, err := s.d.Store.Load(ctx)
	if err != nil {
		return nil, err
	}
	if rec == nil || rec.State == StateReleased || rec.node("a") == nil || !rec.node("a").Claimed {
		return nil, errf(404, "easydns.not_adopted", "this core owns no EasyDNS server")
	}
	return rec, nil
}

// ownPair is the pair client on the active node (one node until a pair is
// formed).
func (s *Service) ownPair(ctx context.Context, rec *Record) (*Pair, error) {
	p, err := s.pairClient(ctx, rec)
	if err != nil {
		return nil, err
	}
	if rec.Pairing.Formed {
		p.FindActive(ctx)
	}
	return p, nil
}

// Network reads the EasyDNS servers' network: every node's identity and
// role, and the model from the active node.
func (s *Service) Network(ctx context.Context) (*NetworkView, error) {
	out := &NetworkView{Nodes: []NetNode{}, Live: []LiveLink{}, Warnings: []string{}, Summary: emptySummary()}
	rec, err := s.adopted(ctx)
	if err != nil {
		return out, err
	}
	out.Adopted, out.Pair, out.Last = true, rec.Mode == "pair" && rec.Pairing.Formed, rec.NetChange
	var eps []Endpoint
	for _, n := range rec.Nodes {
		eps = append(eps, n.Endpoint())
	}
	roles := map[string]*HARole{}
	if pub, err := NewPair(s.d.Dial, eps, ""); err == nil {
		roles = pub.Roles(ctx)
	}
	ns1, ns2 := "", ""
	if rec.Mode == "pair" {
		ns1, ns2 = NSNames(rec.Addresses.Zone)
	}
	for _, n := range rec.Nodes {
		na := rec.Addresses.Node(n.Node)
		nn := NetNode{Node: n.Node, Role: "unknown", Management: n.Address, Transit: na.Transit, Loopback: na.Loopback, Link: na.Link}
		if rec.Mode == "pair" {
			nn.NSName = ns1
			if n.Node == "b" {
				nn.NSName = ns2
			}
		}
		if r := roles[n.Node]; r != nil {
			nn.Answering, nn.Role = true, r.Role
			if !r.Paired {
				nn.Role = "single"
			}
			if r.Loopback != "" {
				nn.Loopback = r.Loopback
			}
			if r.Link != "" {
				nn.Link = r.Link
			}
		}
		out.Nodes = append(out.Nodes, nn)
	}
	p, err := s.ownPair(ctx, rec)
	if err != nil {
		out.Error = err.Error()
		return out, nil
	}
	var st struct {
		NetworkState
		Warnings []string `json:"warnings"`
	}
	if err := p.Do(ctx, Call{Method: http.MethodGet, Path: "/network", Out: &st}); err != nil {
		out.Error = peerErr(err).Error()
		return out, nil
	}
	out.From = p.Current()
	if m, err := decode(st.Model); err == nil {
		out.Model = m
		out.Summary = Summarize(st.Model)
	}
	if st.Links != nil {
		out.Live = st.Links
	}
	if st.Pending != nil && st.Pending.ID != "" {
		out.Pending = st.Pending
	}
	if st.Warnings != nil {
		out.Warnings = st.Warnings
	}
	return out, nil
}

func emptySummary() NetSummary {
	return NetSummary{Interfaces: []NetIface{}, Transits: []NetTransit{}, Advertise: []NetAdvert{}, Neighbors: []NetNeighbor{}, Routes: []NetRoute{}}
}

func num(m obj, k string) int {
	switch v := m[k].(type) {
	case float64:
		return int(v)
	case int:
		return v
	}
	return 0
}

func flag(m obj, k string) bool {
	b, _ := m[k].(bool)
	return b
}

// Summarize reads a network model into the page's summary.
func Summarize(raw json.RawMessage) NetSummary {
	out := emptySummary()
	m, err := decode(raw)
	if err != nil {
		return out
	}
	for _, e := range list(m, "interfaces") {
		f, ok := e.(obj)
		if !ok {
			continue
		}
		ad := strs(f["addresses"])
		if ad == nil {
			ad = []string{}
		}
		out.Interfaces = append(out.Interfaces, NetIface{Name: str(f, "name"), Kind: str(f, "kind"), Enabled: f["enabled"] != false, DHCP4: flag(f, "dhcp4"),
			Addresses: ad, Gateway4: str(f, "gateway4"), MTU: num(f, "mtu"), Description: str(f, "description")})
	}
	for _, e := range list(m, "routes") {
		r, ok := e.(obj)
		if !ok {
			continue
		}
		out.Routes = append(out.Routes, NetRoute{Destination: str(r, "destination"), Gateway: str(r, "gateway"), Interface: str(r, "interface"),
			Metric: num(r, "metric"), Description: str(r, "description")})
	}
	r := child(m, "routing")
	if r == nil {
		return out
	}
	out.RouterID = str(r, "router_id")
	for _, e := range list(r, "transits") {
		x, ok := e.(obj)
		if !ok {
			continue
		}
		t := NetTransit{Interface: str(x, "interface")}
		if o := child(x, "ospf"); o != nil {
			t.OSPF, t.Area, t.Network, t.Auth = true, str(o, "area"), str(o, "network"), str(o, "auth")
			t.Cost, t.Priority, t.Hello, t.Dead = num(o, "cost"), num(o, "priority"), num(o, "hello"), num(o, "dead")
			t.BFD, t.MTUIgnore = flag(o, "bfd"), flag(o, "mtu_ignore")
		}
		out.Transits = append(out.Transits, t)
	}
	for _, e := range list(r, "advertise") {
		x, ok := e.(obj)
		if !ok {
			continue
		}
		via := strs(x["via"])
		if via == nil {
			via = []string{}
		}
		out.Advertise = append(out.Advertise, NetAdvert{Prefix: str(x, "prefix"), Kind: str(x, "kind"), Interface: str(x, "interface"), Via: via, Description: str(x, "description")})
	}
	if im := child(r, "import"); im != nil {
		out.Import = str(im, "preset")
	}
	if b := child(r, "bgp"); b != nil {
		out.ASN = num(b, "asn")
		for _, e := range list(b, "neighbors") {
			x, ok := e.(obj)
			if !ok {
				continue
			}
			out.Neighbors = append(out.Neighbors, NetNeighbor{Address: str(x, "address"), RemoteASN: num(x, "remote_asn"), UpdateSource: str(x, "update_source"),
				Description: str(x, "description"), BFD: flag(x, "bfd"), Shutdown: flag(x, "shutdown")})
		}
	}
	return out
}

// NetFile is one file a network change rewrites.
type NetFile struct {
	Path   string `json:"path"`
	Status string `json:"status" doc:"new, changed, deleted or unchanged"`
	Before string `json:"before,omitempty" required:"false"`
	After  string `json:"after,omitempty" required:"false"`
}

// NetPreview is POST /easydns/network/preview.
type NetPreview struct {
	Changed  bool      `json:"changed" doc:"The model differs from what the node runs: an apply changes something"`
	Problems []string  `json:"problems" doc:"What EasyDNS refuses (and what the core refuses: a model that moves the address the core reaches the node at)"`
	Warnings []string  `json:"warnings" doc:"What EasyDNS warns about; the apply acknowledges them"`
	Files    []NetFile `json:"files" doc:"The files the change rewrites on the node"`
	Takeover bool      `json:"takeover" doc:"EasyDNS takes over files it did not write before (netplan)"`
	Node     string    `json:"node" enum:"a,b" doc:"The node that previewed it (the active node of a pair)"`
}

// netPreviewIn is EasyDNS's preview answer as the core reads it.
type netPreviewIn struct {
	NetworkPreview
	Takeover bool      `json:"takeover"`
	Files    []NetFile `json:"files"`
}

// guardManagement refuses a model that no longer holds the address the
// core reaches the node at: the core would lose the node mid-change.
func guardManagement(raw json.RawMessage, mgmt string) string {
	m, err := decode(raw)
	if err != nil {
		return "the model is not a JSON object"
	}
	ip, err := netip.ParseAddr(mgmt)
	if err != nil || ip.IsLoopback() {
		return ""
	}
	for _, e := range list(m, "interfaces") {
		f, ok := e.(obj)
		if !ok {
			continue
		}
		if flag(f, "dhcp4") && f["enabled"] != false {
			return "" // DHCP may keep the address: EasyDNS checks the rest
		}
		for _, a := range strs(f["addresses"]) {
			if p, err := netip.ParsePrefix(a); err == nil && p.Addr() == ip && f["enabled"] != false {
				return ""
			}
		}
	}
	return fmt.Sprintf("the model no longer has %s, the management address the core reaches this EasyDNS node at: the core would lose the node before it could confirm the change (EasyDNS reverts it then). Keep the address; a new management address needs new owner codes", mgmt)
}

// PreviewNetwork asks the active node to preview a model (no side
// effects).
func (s *Service) PreviewNetwork(ctx context.Context, model json.RawMessage) (*NetPreview, error) {
	rec, err := s.adopted(ctx)
	if err != nil {
		return nil, err
	}
	p, err := s.ownPair(ctx, rec)
	if err != nil {
		return nil, err
	}
	return s.previewOn(ctx, rec, p, model)
}

func (s *Service) previewOn(ctx context.Context, rec *Record, p *Pair, model json.RawMessage) (*NetPreview, error) {
	if _, err := decode(model); err != nil {
		return nil, errf(422, "easydns.invalid", "the network model: %v", err)
	}
	q := url.Values{}
	if rec.Mode == "pair" {
		q.Set("pair", "true")
	}
	var pv netPreviewIn
	if err := p.Do(ctx, Call{Method: http.MethodPost, Path: "/network/preview", Query: q, In: model, Out: &pv}); err != nil {
		return nil, peerErr(err)
	}
	out := &NetPreview{Changed: pv.Changed, Problems: orStrs(pv.Problems), Warnings: orStrs(pv.Warnings), Files: pv.Files, Takeover: pv.Takeover, Node: p.Current()}
	if out.Files == nil {
		out.Files = []NetFile{}
	}
	if n := rec.node(p.Current()); n != nil {
		if g := guardManagement(model, n.Address); g != "" {
			out.Problems = append(out.Problems, g)
		}
	}
	return out, nil
}

func orStrs(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

// ApplyNetwork applies a model on the active node in a background job:
// preview, apply (warnings acknowledged), confirm before EasyDNS's
// deadline, then on a pair bring the standby up to date.
func (s *Service) ApplyNetwork(ctx context.Context, model json.RawMessage, actor string) (*StartResult, error) {
	rec, err := s.adopted(ctx)
	if err != nil {
		return nil, err
	}
	if err := delegated(rec, "change the EasyDNS servers' network"); err != nil {
		return nil, err
	}
	if rec.State == StateRunning || rec.State == StateReleasing {
		return nil, errf(409, "easydns.busy", "the EasyDNS setup is %s: wait for it to stop", rec.State)
	}
	if _, err := decode(model); err != nil {
		return nil, errf(422, "easydns.invalid", "the network model: %v", err)
	}
	if !s.tryLock() {
		return nil, errf(409, "easydns.busy", "an EasyDNS run is in progress")
	}
	now := s.now()
	rec.NetChange = &NetChangeRec{By: actor, At: &now, Outcome: "running"}
	if err := s.d.Store.Save(ctx, rec); err != nil {
		s.unlock()
		return nil, err
	}
	title := "Apply the EasyDNS network"
	id, err := s.d.Jobs.Start(context.WithoutCancel(ctx), jobs.Spec{Kind: "easydns", Title: title, Trigger: "applied by " + actor,
		Steps: []jobs.Step{{Name: title, Do: func(sc *jobs.StepContext) error {
			defer s.unlock()
			return s.applyNetwork(sc, model, actor)
		}}}})
	if err != nil {
		s.unlock()
		return nil, err
	}
	s.audit(ctx, "easydns.network", actor, map[string]any{"job_id": id}, nil)
	return &StartResult{JobID: id, State: "running"}, nil
}

func (s *Service) applyNetwork(sc *jobs.StepContext, model json.RawMessage, actor string) error {
	note := func(format string, a ...any) {
		if sc.Detail != nil {
			sc.Detail(fmt.Sprintf(format, a...))
		}
	}
	rec, err := s.adopted(sc)
	if err != nil {
		return err
	}
	ch := rec.NetChange
	if ch == nil {
		ch = &NetChangeRec{By: actor}
	}
	ch.JobID = sc.JobID
	finish := func(outcome string, e error) error {
		ch.Outcome = outcome
		if e != nil {
			ch.Outcome, ch.Error = "failed", e.Error()
		}
		if cur, err := s.d.Store.Load(context.WithoutCancel(sc)); err == nil && cur != nil {
			cur.NetChange = ch
			_ = s.d.Store.Save(context.WithoutCancel(sc), cur)
		}
		return e
	}
	p, err := s.ownPair(sc, rec)
	if err != nil {
		return finish("", err)
	}
	ch.Node = p.Current()
	pv, err := s.previewOn(sc, rec, p, model)
	if err != nil {
		return finish("", err)
	}
	if len(pv.Problems) > 0 {
		return finish("", &Error{Status: 422, Code: "easydns.network_problems", Detail: "EasyDNS refuses the network model: " + strings.Join(pv.Problems, "; ")})
	}
	if !pv.Changed {
		note("%s already runs this model: nothing to apply", title(ch.Node))
		return finish("unchanged", nil)
	}
	pair := rec.Mode == "pair"
	body := map[string]any{"model": model, "acknowledge": true, "timeout_sec": 180, "for_pair": pair}
	var tx NetworkTx
	if err := p.Do(sc, Call{Method: http.MethodPost, Path: "/network/apply", In: body, Out: &tx}); err != nil {
		return finish("", stepErr("easydns.network", ch.Node, "%s: network apply: %v", title(ch.Node), err))
	}
	ch.TxID = tx.ID
	note("%s: network change %s applied (%d warnings acknowledged); confirming", title(ch.Node), tx.ID, len(pv.Warnings))
	if err := s.confirmTx(sc, p.Node(ch.Node), tx.ID, tx.Deadline, ch.Node); err != nil {
		return finish("", err)
	}
	note("%s: network change %s confirmed", title(ch.Node), tx.ID)
	if pair && rec.Pairing.Formed {
		var ps HAPairState
		if err := p.Do(sc, Call{Method: http.MethodPost, Path: "/ha/standby/sync", Out: &ps}); err != nil {
			ch.Standby = "not brought up to date: " + err.Error() + " (its timer renders again within minutes)"
		} else if ps.Degraded {
			ch.Standby = "degraded: " + strings.TrimSpace(ps.ReasonCode+" "+ps.Reason)
		} else {
			ch.Standby = "done"
		}
		note("the standby: %s", ch.Standby)
	}
	return finish("applied", nil)
}

// ------------------------------------------------------------- lookup

// LookupRequest is POST /easydns/lookup.
type LookupRequest struct {
	Name    string `json:"name" minLength:"1" maxLength:"253" example:"amf.5gc.mnc001.mcc001.3gppnetwork.org" doc:"The name to look up"`
	Type    string `json:"type,omitempty" required:"false" example:"A" doc:"The record type (A, AAAA, NS, SOA, SRV, NAPTR, CNAME, TXT, PTR, ANY); default A"`
	Server  string `json:"server,omitempty" required:"false" enum:",ns1,ns2,auth,recursive,dns,address" doc:"Where to ask: ns1 (node a's loopback), ns2 (node b's), auth (the floating authoritative address), recursive (the floating recursive address), dns (the core's DNS address EasyDNS took over), address (the address given); default ns1"`
	Address string `json:"address,omitempty" required:"false" doc:"The server's IP address, with server address"`
	NoRec   bool   `json:"norec,omitempty" required:"false" doc:"Ask without recursion (what the server holds itself)"`
	TCP     bool   `json:"tcp,omitempty" required:"false" doc:"Over TCP instead of UDP"`
	DNSSEC  bool   `json:"dnssec,omitempty" required:"false" doc:"Ask for DNSSEC records (the DO bit)"`
}

// LookupRR is one record of a lookup's answer.
type LookupRR struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	TTL   int    `json:"ttl"`
	Class string `json:"class,omitempty" required:"false"`
	Data  string `json:"data"`
}

// LookupResponse is a lookup's answer.
type LookupResponse struct {
	Server     string     `json:"server" doc:"Which server was asked (ns1, ns2, auth, recursive, dns or address)"`
	Address    string     `json:"address" doc:"Its address"`
	Node       string     `json:"node" enum:"a,b" doc:"The EasyDNS node that sent the query (the active node of a pair)"`
	Status     string     `json:"status" doc:"The DNS response code: NOERROR, NXDOMAIN, SERVFAIL, REFUSED...; empty when nothing answered"`
	Flags      []string   `json:"flags" doc:"The header flags: qr (a response), aa (authoritative), rd (recursion asked), ra (recursion available), ad (DNSSEC verified), tc (truncated)"`
	Answer     []LookupRR `json:"answer"`
	Authority  []LookupRR `json:"authority"`
	Additional []LookupRR `json:"additional"`
	RTTms      int        `json:"rtt_ms" doc:"Round-trip time in milliseconds"`
	Error      string     `json:"error,omitempty" required:"false" doc:"Why nothing answered (time-out, refused connection)"`
}

type lookupIn struct {
	Status     string     `json:"status"`
	Error      string     `json:"error"`
	Flags      []string   `json:"flags"`
	Answer     []LookupRR `json:"answer"`
	Authority  []LookupRR `json:"authority"`
	Additional []LookupRR `json:"additional"`
	RTTms      int        `json:"rtt_ms"`
}

// serverAddress is the address a lookup's server names.
func serverAddress(rec *Record, server, addr string) (string, error) {
	a := rec.Addresses
	switch server {
	case "", "ns1":
		return a.Node("a").Loopback, nil
	case "ns2":
		if rec.Mode != "pair" {
			return "", errf(422, "easydns.invalid", "ns2 is node b's name server: this core owns one EasyDNS server")
		}
		return a.Node("b").Loopback, nil
	case "auth":
		return a.Auth, nil
	case "recursive":
		return a.Recursive, nil
	case "dns":
		if rec.Handover.Adopted == "" {
			return "", errf(409, "easydns.invalid", "EasyDNS has not taken over the core's DNS address (the handover is not done)")
		}
		return rec.Handover.Adopted, nil
	case "address":
		ip, err := netip.ParseAddr(strings.TrimSpace(addr))
		if err != nil {
			return "", errf(422, "easydns.invalid", "address %q: an IPv4 or IPv6 address", addr)
		}
		return ip.String(), nil
	}
	return "", errf(422, "easydns.invalid", "server %q: ns1, ns2, auth, recursive, dns or address", server)
}

// Lookup asks an EasyDNS name server (through the active node's lookup
// tool: dig run by EasyDNS).
func (s *Service) Lookup(ctx context.Context, in LookupRequest) (*LookupResponse, error) {
	rec, err := s.adopted(ctx)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 253 || strings.ContainsAny(name, " \t\n;") {
		return nil, errf(422, "easydns.invalid", "name %q: a DNS name", in.Name)
	}
	typ := strings.ToUpper(strings.TrimSpace(in.Type))
	if typ == "" {
		typ = "A"
	}
	if !slices.Contains([]string{"A", "AAAA", "NS", "SOA", "SRV", "NAPTR", "CNAME", "TXT", "PTR", "MX", "CAA", "DS", "DNSKEY", "ANY"}, typ) {
		return nil, errf(422, "easydns.invalid", "type %q is not one the lookup asks for", in.Type)
	}
	srv := in.Server
	if srv == "" {
		srv = "ns1"
	}
	addr, err := serverAddress(rec, srv, in.Address)
	if err != nil {
		return nil, err
	}
	if addr == "" {
		return nil, errf(409, "easydns.invalid", "the EasyDNS servers have no %s address yet", srv)
	}
	p, err := s.ownPair(ctx, rec)
	if err != nil {
		return nil, err
	}
	var lr lookupIn
	body := map[string]any{"name": name, "type": typ, "server": addr, "norec": in.NoRec, "tcp": in.TCP, "dnssec": in.DNSSEC}
	if err := p.Do(ctx, Call{Method: http.MethodPost, Path: "/dns/lookup", In: body, Out: &lr}); err != nil {
		return nil, peerErr(err)
	}
	out := &LookupResponse{Server: srv, Address: addr, Node: p.Current(), Status: lr.Status, Flags: orStrs(lr.Flags), Answer: orRR(lr.Answer),
		Authority: orRR(lr.Authority), Additional: orRR(lr.Additional), RTTms: lr.RTTms, Error: lr.Error}
	return out, nil
}

func orRR(l []LookupRR) []LookupRR {
	if l == nil {
		return []LookupRR{}
	}
	return l
}
