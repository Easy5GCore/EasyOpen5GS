package api

import (
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/link"
)

// HAIMSPairNode is one node of an EasyIMS high-availability pair, as the
// EasyIMS node that last called the link reported it.
type HAIMSPairNode struct {
	ID         string `json:"id" enum:"a,b" doc:"The EasyIMS node: a or b"`
	Hostname   string `json:"hostname,omitempty" required:"false"`
	Role       string `json:"role,omitempty" required:"false" doc:"active, standby, fault or another role word EasyIMS uses; empty when unknown"`
	Management string `json:"management,omitempty" required:"false" doc:"The node's management address"`
	BGPAddress string `json:"bgp_address,omitempty" required:"false" doc:"The node's own BGP loopback: the neighbor the core nodes peer with"`
	Transit    string `json:"transit,omitempty" required:"false" doc:"The node's own address on the L3 transit (its OSPF interface); empty when EasyIMS does not report it"`
	Link       string `json:"link,omitempty" required:"false" doc:"The node's address on the EasyIMS pair link (ha0); empty when EasyIMS does not report it"`
	Version    string `json:"version,omitempty" required:"false"`
	Holds      *bool  `json:"holds,omitempty" required:"false" doc:"The node announces the EasyIMS service /32s now; absent when EasyIMS cannot tell"`
}

// HAIMSPairHealth is the EasyIMS pair's own view of its link and replication.
// Every field is absent when EasyIMS did not send it.
type HAIMSPairHealth struct {
	LinkUp                *bool    `json:"link_up,omitempty" required:"false" doc:"The EasyIMS pair link (WireGuard) is up"`
	HeartbeatUp           *bool    `json:"heartbeat_up,omitempty" required:"false" doc:"The EasyIMS nodes hear each other"`
	ReplicationOK         *bool    `json:"replication_ok,omitempty" required:"false" doc:"The standby's databases follow the active's"`
	ReplicationLagSeconds *float64 `json:"replication_lag_seconds,omitempty" required:"false"`
	ReplicationFrom       string   `json:"replication_from,omitempty" required:"false" enum:",a,b" doc:"The EasyIMS node the data is copied from"`
}

// HAIMSPair is the linked EasyIMS's high-availability pair: absent while
// EasyIMS runs as one node (or is older and does not report it).
type HAIMSPair struct {
	Node    string           `json:"node" enum:"a,b" doc:"The EasyIMS node that sent the last heartbeat (the one calling the link)"`
	At      *time.Time       `json:"at,omitempty" required:"false" doc:"When that heartbeat arrived"`
	Nodes   []HAIMSPairNode  `json:"nodes" doc:"Both EasyIMS nodes, a first"`
	Health  *HAIMSPairHealth `json:"health,omitempty" required:"false"`
	Service []string         `json:"service,omitempty" required:"false" doc:"The EasyIMS pair's service /32s: the floating addresses its active node announces"`
}

// HAIMSPeerSession is a core node's BGP session with one EasyIMS node.
type HAIMSPeerSession struct {
	IMS     string        `json:"ims" enum:"a,b" doc:"The EasyIMS node"`
	Address string        `json:"address" doc:"That node's BGP loopback"`
	Session *HAIMSSession `json:"session,omitempty" required:"false" doc:"Absent when this core node has no BGP neighbor for that address"`
}

const maxPairText = 64

// maxPairService caps the service addresses read from one report.
const maxPairService = 64

// pairText reads a short string field: trimmed, capped, "" when absent or not a string.
func pairText(m map[string]any, k string) string {
	v, _ := m[k].(string)
	v = strings.TrimSpace(v)
	if r := []rune(v); len(r) > maxPairText {
		v = string(r[:maxPairText])
	}
	return v
}

// pairAddr reads an IP address field: its canonical text, "" when it is not one.
func pairAddr(m map[string]any, k string) string {
	a, err := netip.ParseAddr(pairText(m, k))
	if err != nil {
		return ""
	}
	return a.Unmap().String()
}

func pairBool(m map[string]any, k string) *bool {
	if b, ok := m[k].(bool); ok {
		return &b
	}
	return nil
}

func pairID(v string) string {
	if v = strings.ToLower(v); v == "a" || v == "b" {
		return v
	}
	return ""
}

// imsPairOf reads the pair EasyIMS put in its last heartbeat (status.pair):
// nil when there is none or it does not hold two distinct nodes a and b.
// Strings are capped and addresses must parse: the heartbeat is EasyIMS's
// word, shown as is, never acted on.
// The pair EasyIMS posted since (POST /link/pair-state, every few seconds) wins
// over the heartbeat's when it is newer and fresh.
func imsPairOf(l *link.Link) *HAIMSPair {
	if l == nil {
		return nil
	}
	if p, at, ok := livePairs.get(l.ID); ok && (l.LastHeartbeatAt == nil || at.After(*l.LastHeartbeatAt)) {
		if out := imsPairFrom(p, &at); out != nil {
			return out
		}
	}
	if l.LastHeartbeat == nil {
		return nil
	}
	p, ok := l.LastHeartbeat.Status["pair"].(map[string]any)
	if !ok {
		return nil
	}
	return imsPairFrom(p, l.LastHeartbeatAt)
}

// imsPairFrom reads a status.pair object received at at.
func imsPairFrom(p map[string]any, at *time.Time) *HAIMSPair {
	out := &HAIMSPair{Node: pairID(pairText(p, "node")), At: at, Nodes: []HAIMSPairNode{}}
	raw, _ := p["nodes"].([]any)
	seen := map[string]bool{}
	for _, e := range raw {
		m, ok := e.(map[string]any)
		if !ok {
			continue
		}
		id := pairID(pairText(m, "id"))
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out.Nodes = append(out.Nodes, HAIMSPairNode{ID: id, Hostname: pairText(m, "hostname"), Role: strings.ToLower(pairText(m, "role")),
			Management: pairAddr(m, "management"), BGPAddress: pairAddr(m, "bgp_address"), Transit: pairAddr(m, "transit"), Link: pairAddr(m, "link"),
			Version: pairText(m, "version"), Holds: pairBool(m, "holds")})
	}
	if !seen["a"] || !seen["b"] || out.Node == "" {
		return nil
	}
	if out.Nodes[0].ID != "a" {
		out.Nodes[0], out.Nodes[1] = out.Nodes[1], out.Nodes[0]
	}
	if h, ok := p["health"].(map[string]any); ok {
		hv := &HAIMSPairHealth{LinkUp: pairBool(h, "link_up"), HeartbeatUp: pairBool(h, "heartbeat_up"), ReplicationOK: pairBool(h, "replication_ok"),
			ReplicationFrom: pairID(pairText(h, "replication_from"))}
		if f, ok := h["replication_lag_seconds"].(float64); ok && f >= 0 {
			hv.ReplicationLagSeconds = &f
		}
		if hv.LinkUp != nil || hv.HeartbeatUp != nil || hv.ReplicationOK != nil || hv.ReplicationLagSeconds != nil || hv.ReplicationFrom != "" {
			out.Health = hv
		}
	}
	out.Service = pairService(p["service"])
	return out
}

// pairService reads the service addresses: each must parse, duplicates
// dropped, sorted, at most maxPairService.
func pairService(v any) []string {
	raw, _ := v.([]any)
	seen := map[netip.Addr]bool{}
	var out []netip.Addr
	for _, e := range raw {
		s, _ := e.(string)
		a, err := netip.ParseAddr(strings.TrimSpace(s))
		if err != nil || seen[a.Unmap()] {
			continue
		}
		seen[a.Unmap()] = true
		out = append(out, a.Unmap())
		if len(out) == maxPairService {
			break
		}
	}
	slices.SortFunc(out, func(x, y netip.Addr) int { return x.Compare(y) })
	txt := make([]string, len(out))
	for i, a := range out {
		txt[i] = a.String()
	}
	if len(txt) == 0 {
		return nil
	}
	return txt
}

// peerSessions are a core node's sessions with each EasyIMS node of the pair.
func peerSessions(r HAIMSReport, p *HAIMSPair) []HAIMSPeerSession {
	out := []HAIMSPeerSession{}
	for _, n := range p.Nodes {
		out = append(out, HAIMSPeerSession{IMS: n.ID, Address: n.BGPAddress, Session: sessionOf(r, n.BGPAddress)})
	}
	return out
}
