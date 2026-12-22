package api

import (
	"net/netip"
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
	Version    string `json:"version,omitempty" required:"false"`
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
	Node   string           `json:"node" enum:"a,b" doc:"The EasyIMS node that sent the last heartbeat (the one calling the link)"`
	At     *time.Time       `json:"at,omitempty" required:"false" doc:"When that heartbeat arrived"`
	Nodes  []HAIMSPairNode  `json:"nodes" doc:"Both EasyIMS nodes, a first"`
	Health *HAIMSPairHealth `json:"health,omitempty" required:"false"`
}

// HAIMSPeerSession is a core node's BGP session with one EasyIMS node.
type HAIMSPeerSession struct {
	IMS     string        `json:"ims" enum:"a,b" doc:"The EasyIMS node"`
	Address string        `json:"address" doc:"That node's BGP loopback"`
	Session *HAIMSSession `json:"session,omitempty" required:"false" doc:"Absent when this core node has no BGP neighbor for that address"`
}

const maxPairText = 64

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
func imsPairOf(l *link.Link) *HAIMSPair {
	if l == nil || l.LastHeartbeat == nil {
		return nil
	}
	p, ok := l.LastHeartbeat.Status["pair"].(map[string]any)
	if !ok {
		return nil
	}
	out := &HAIMSPair{Node: pairID(pairText(p, "node")), At: l.LastHeartbeatAt, Nodes: []HAIMSPairNode{}}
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
			Management: pairAddr(m, "management"), BGPAddress: pairAddr(m, "bgp_address"), Version: pairText(m, "version")})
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
	return out
}

// peerSessions are a core node's sessions with each EasyIMS node of the pair.
func peerSessions(r HAIMSReport, p *HAIMSPair) []HAIMSPeerSession {
	out := []HAIMSPeerSession{}
	for _, n := range p.Nodes {
		out = append(out, HAIMSPeerSession{IMS: n.ID, Address: n.BGPAddress, Session: sessionOf(r, n.BGPAddress)})
	}
	return out
}
