package api

// The pairs the core reads from their nodes' public role: the ePDG and the
// Wi-Fi gateway (EasyAGW). Both run the EasyCore-HA controller
// (cmd/easycore-ha, built per product), which answers a public, read-only
// GET /ha/role on plain HTTP, TCP 7846, and a signed POST /ha/switchover
// beside it (ha_cluster_epdg_switch.go). The core is told each pair's nodes'
// management addresses once (PUT /ha/cluster/epdg, PUT /ha/cluster/agw),
// polls them (2 s timeout, a 5 s cache per pair) and draws the pair from
// what they answer; a rolePairSpec holds what differs between the two.

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/cluster"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

// roleRolePort is the EasyCore-HA controller's public role port.
const roleRolePort = "7846"

// epdgRolePort is the ePDG controller's public role port.
const epdgRolePort = roleRolePort

// rolePairSpec is what differs between the pairs read from their role.
type rolePairSpec struct {
	kind, product string
	// roleProduct is the product the controller's role names ("epdg",
	// "agw"): a node whose role names another is not this pair's.
	roleProduct string
	// word and an name the pair in sentences ("an ePDG node", "a Wi-Fi
	// gateway node"); title in Title Case reasons ("ePDG Not Answering").
	word, an, title string
	// path is where its nodes are set (PUT path; the key is path +
	// "/switchover-key"); setting and keySecret where they are kept.
	path, setting, keySecret string
	// polls is its poll cache.
	polls *epdgCache
	// planned is what the core plan says of the pair: its floating
	// addresses, and whether the plan has the pair at all.
	planned func(site *core.Site) (addrs []string, on bool)
	// purpose names its floating address a (the i-th it holds).
	purpose func(site *core.Site, i int, a string) string
}

// pairRole is the controller's GET /ha/role (EasyCore-HA
// cmd/easycore-ha/role.go), for the ePDG and the Wi-Fi gateway alike.
type pairRole struct {
	Product     string    `json:"product"`
	Version     string    `json:"version"`
	Paired      bool      `json:"paired"`
	Maintenance bool      `json:"maintenance"`
	Healthy     bool      `json:"healthy"`
	Detail      string    `json:"detail"`
	Floating    []string  `json:"floating"`
	Updated     time.Time `json:"updated"`
	pairRoleNode
	Peer struct {
		pairRoleNode
		Lost          bool    `json:"lost"`
		SilentSeconds float64 `json:"silent_seconds"`
	} `json:"peer"`
	// Health is the pair's own links as the answering node hears its peer
	// (nil: an older controller that does not report it).
	Health *struct {
		LinkUp      bool       `json:"link_up"`
		HeartbeatUp bool       `json:"heartbeat_up"`
		LastPulse   *time.Time `json:"last_pulse"`
	} `json:"health"`
	// Switchover says the node serves the signed POST /ha/switchover and
	// names its key (nil: an older controller).
	Switchover *struct {
		Signed int    `json:"signed"`
		KeyID  string `json:"key_id"`
	} `json:"switchover"`
	// AGW is the Wi-Fi gateway's service as its node reports it (the
	// Wi-Fi gateway's controller only; nil when it does not report it).
	AGW *cluster.AGWState `json:"agw"`
}

type pairRoleNode struct {
	Node       string `json:"node"`
	Hostname   string `json:"hostname"`
	Role       string `json:"role"`
	Management string `json:"management"`
	Transit    string `json:"transit"`
	Loopback   string `json:"loopback"`
	Link       string `json:"link"`
}

// roleAnswer is one configured node's poll.
type roleAnswer struct {
	target string
	role   *pairRole
	err    error
}

// epdgCache keeps a pair's last poll a few seconds (the HA page and the
// manifests both ask): the ePDG's (epdgPolls) and the Wi-Fi gateway's
// (agwPolls). The zero value is empty.
type epdgCache struct {
	mu   sync.Mutex
	key  string
	at   time.Time
	last []roleAnswer
}

var epdgPolls, agwPolls epdgCache

const rolePollTTL = 5 * time.Second

// roleTarget is host:port of a configured node.
func roleTarget(s string) (string, error) {
	s = strings.TrimSpace(s)
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.String(), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return "", fmt.Errorf("%q is not an address (or address:port)", s)
	}
	return net.JoinHostPort(a.String(), roleRolePort), nil
}

// epdgTarget is roleTarget (the ePDG's name for it).
func epdgTarget(s string) (string, error) { return roleTarget(s) }

// roleTargets are the configured nodes' host:port (those that parse).
func roleTargets(nodes []string) []string {
	var targets []string
	for _, n := range nodes {
		if t, err := roleTarget(n); err == nil {
			targets = append(targets, t)
		}
	}
	return targets
}

// poll reads the role of every target (from the cache while it is fresh).
func (sp rolePairSpec) poll(ctx context.Context, targets []string) []roleAnswer {
	c := sp.polls
	key := strings.Join(targets, ",")
	c.mu.Lock()
	if c.key == key && time.Since(c.at) < rolePollTTL {
		out := c.last
		c.mu.Unlock()
		return out
	}
	c.mu.Unlock()
	hc := &http.Client{Timeout: 2 * time.Second}
	out := make([]roleAnswer, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i].target = t
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+t+"/ha/role", nil)
			if err != nil {
				out[i].err = err
				return
			}
			resp, err := hc.Do(req)
			if err != nil {
				out[i].err = err
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				out[i].err = fmt.Errorf("HTTP %d", resp.StatusCode)
				return
			}
			var r pairRole
			if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 64<<10)).Decode(&r); err != nil {
				out[i].err = err
				return
			}
			if r.Product != "" && r.Product != sp.roleProduct {
				// Another product's controller at this address (the
				// ePDG's nodes set as the Wi-Fi gateway's, say).
				out[i].err = fmt.Errorf("it is the %s controller, not the %s's", r.Product, sp.word)
				return
			}
			out[i].role = &r
		}()
	}
	wg.Wait()
	c.mu.Lock()
	c.key, c.at, c.last = key, time.Now(), out
	c.mu.Unlock()
	return out
}

// pair is the pair at the nodes given, from their role.
func (sp rolePairSpec) pair(ctx context.Context, site *core.Site, nodes []string) cluster.Pair {
	planned, on := sp.planned(site)
	p := cluster.Pair{Kind: sp.kind, Product: sp.product, Source: "poll"}
	floating := func(addrs []string, holder string) {
		p.Floating = nil
		for _, a := range addrs {
			if a = hostAddr(a); a != "" && !slices.ContainsFunc(p.Floating, func(x cluster.Address) bool { return x.Address == a }) {
				p.Floating = append(p.Floating, cluster.Address{Address: a, Purpose: sp.purpose(site, len(p.Floating), a), Holder: holder})
			}
		}
	}
	targets := roleTargets(nodes)
	if len(targets) == 0 {
		if !on {
			return cluster.Absent(sp.kind, sp.product)
		}
		p.Source, p.State, p.Reason = "none", "unknown", fmt.Sprintf("the %s nodes' management addresses are not set (PUT %s): its pair cannot be read", sp.word, sp.path)
		floating(planned, "")
		p.Normalize()
		return p
	}
	now := time.Now().UTC()
	p.At = &now
	answers := sp.poll(ctx, targets)
	byID := map[string]*cluster.Node{}
	var why []string
	var roles []*pairRole
	ids := map[*pairRole]string{}
	for i, a := range answers {
		if a.role == nil {
			why = append(why, a.target+": "+a.err.Error())
			continue
		}
		r := a.role
		roles = append(roles, r)
		id := r.Node
		if id == "" {
			id = string(rune('a' + i))
		}
		ids[r] = id
		byID[id] = &cluster.Node{ID: id, Hostname: r.Hostname, Management: r.Management, Transit: r.Transit, Loopback: r.Loopback, Link: r.Link,
			Role: orUnknown(r.Role), Answering: cluster.Bool(true), Version: r.Version}
	}
	if len(roles) == 0 {
		p.State, p.Reason = "unknown", fmt.Sprintf("no %s node answers its role: ", sp.word)+strings.Join(why, "; ")
		for i, t := range targets {
			host, _, _ := net.SplitHostPort(t)
			id := string(rune('a' + i))
			p.Nodes = append(p.Nodes, cluster.Node{ID: id, Management: host, Role: "unknown", Answering: cluster.Bool(false), Detail: answers[i].err.Error()})
		}
		floating(planned, "")
		p.Normalize()
		return p
	}
	var fl []string
	for _, r := range roles {
		p.Paired = p.Paired || r.Paired
		fl = append(fl, r.Floating...)
		if pr := r.Peer; r.Paired && pr.Node != "" && byID[pr.Node] == nil {
			cn := &cluster.Node{ID: pr.Node, Hostname: pr.Hostname, Management: pr.Management, Transit: pr.Transit, Loopback: pr.Loopback, Link: pr.Link,
				Role: orUnknown(pr.Role)}
			for i, t := range targets {
				if host, _, _ := net.SplitHostPort(t); host == pr.Management && answers[i].err != nil {
					cn.Answering, cn.Detail = cluster.Bool(false), answers[i].err.Error()
				}
			}
			byID[pr.Node] = cn
		}
	}
	var lost, unhealthy, maint bool
	var pulse *time.Time
	for _, r := range roles {
		if r.Peer.Lost {
			lost = true
		}
		if !r.Healthy {
			unhealthy = true
			if r.Detail != "" {
				why = append(why, r.Detail)
			}
		}
		maint = maint || r.Maintenance
		if r.Paired && !r.Peer.Lost && !r.Updated.IsZero() {
			t := r.Updated.Add(-time.Duration(r.Peer.SilentSeconds * float64(time.Second))).UTC()
			if peer := byID[r.Peer.Node]; peer != nil {
				peer.LastHeard = &t
			}
			if r.Role == "active" {
				pulse = &t
			}
		}
	}
	for _, id := range []string{"a", "b"} {
		if n := byID[id]; n != nil {
			if n.Role == "active" {
				p.Active = id
			}
			p.Nodes = append(p.Nodes, *n)
		}
	}
	if len(fl) == 0 {
		fl = planned
	}
	floating(fl, p.Active)
	p.Name = ""
	if len(p.Nodes) > 0 {
		p.Name = p.Nodes[0].Hostname
	}
	if p.Paired {
		p.Health = &cluster.Health{HeartbeatUp: cluster.Bool(!lost), LastPulse: pulse}
		// The ha0 link and the heartbeat as the controllers report them: the
		// active node's word first, down when any answering node hears it down.
		slices.SortStableFunc(roles, func(x, y *pairRole) int { return boolRank(x.Role != "active") - boolRank(y.Role != "active") })
		for _, r := range roles {
			h := r.Health
			if h == nil {
				continue
			}
			if p.Health.LinkUp == nil || !h.LinkUp {
				p.Health.LinkUp = cluster.Bool(h.LinkUp)
			}
			if !h.HeartbeatUp {
				p.Health.HeartbeatUp = cluster.Bool(false)
			}
			if p.Health.LastPulse == nil && h.LastPulse != nil && !h.LastPulse.IsZero() {
				t := h.LastPulse.UTC()
				p.Health.LastPulse = &t
			}
		}
	} else if len(p.Nodes) == 1 {
		p.Nodes[0].Role = "single"
		p.Active = p.Nodes[0].ID
		floating(fl, p.Active)
	}
	// The Wi-Fi gateway's service, as the serving node reports it (the
	// standby runs no gateway).
	if sp.kind == cluster.KindAGW {
		for _, r := range roles {
			if r.AGW != nil && p.Active != "" && ids[r] == p.Active {
				p.AGW = r.AGW
			}
		}
	}
	switch {
	case p.Paired && lost:
		p.State, p.Degraded, p.Reason = "degraded", true, fmt.Sprintf("the %s nodes do not hear each other", sp.word)
	case p.Active == "":
		p.State, p.Degraded, p.Reason = "degraded", true, fmt.Sprintf("no %s node is active", sp.word)
	case unhealthy:
		p.State, p.Degraded, p.Reason = "degraded", true, fmt.Sprintf("the %s reports itself unhealthy: ", sp.word)+strings.Join(why, "; ")
	case len(why) > 0:
		p.State, p.Reason = "degraded", fmt.Sprintf("%s %s node does not answer its role: ", sp.an, sp.word)+strings.Join(why, "; ")
	case maint:
		p.State, p.Reason = "ok", "maintenance mode is on"
	default:
		p.State = "ok"
	}
	p.Normalize()
	return p
}

// nodeSettings reads a pair's nodes setting ({"nodes": [...]}).
func (s *Server) nodeSettings(ctx context.Context, name string) []string {
	var out struct {
		Nodes []string `json:"nodes"`
	}
	if _, err := s.getSetting(ctx, name, &out); err != nil || out.Nodes == nil {
		return []string{}
	}
	return out.Nodes
}

// checkNodes checks a PUT of a pair's nodes: each an address (or
// address:port), each once. It gives the list trimmed.
func checkNodes(in []string) ([]string, error) {
	out := []string{}
	for i, n := range in {
		if _, err := roleTarget(n); err != nil {
			return nil, problem(http.StatusUnprocessableEntity, "invalid", err.Error(),
				&huma.ErrorDetail{Location: fmt.Sprintf("body.nodes[%d]", i), Message: err.Error(), Value: n})
		}
		if slices.Contains(out, strings.TrimSpace(n)) {
			return nil, problem(http.StatusUnprocessableEntity, "invalid", "each node once",
				&huma.ErrorDetail{Location: fmt.Sprintf("body.nodes[%d]", i), Message: "listed twice", Value: n})
		}
		out = append(out, strings.TrimSpace(n))
	}
	return out, nil
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

func orUnknown(r string) string {
	if r == "" {
		return "unknown"
	}
	return r
}
