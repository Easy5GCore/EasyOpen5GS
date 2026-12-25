package api

import (
	"context"
	"sync"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/cluster"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

// clusterBGPTTL is how long this node's own FRR reading is kept: the HA
// pages poll the cluster every few seconds, FRR is asked at most this often.
const clusterBGPTTL = 3 * time.Second

// clusterBGPPeerWait bounds the wait for the other core node's report.
const clusterBGPPeerWait = 2 * time.Second

// bgpReading is one core node's BGP neighbors as its FRR read them.
type bgpReading struct {
	node string
	at   time.Time
	ns   []HAIMSNeighbor
}

// localBGP is this node's own neighbors, cached clusterBGPTTL.
type localBGP struct {
	mu  sync.Mutex
	at  time.Time
	ns  []HAIMSNeighbor
	err error
}

func (l *localBGP) read(ctx context.Context, read func(ctx context.Context) ([]network.BGPNeighbor, error)) ([]HAIMSNeighbor, time.Time, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.at.IsZero() && time.Since(l.at) < clusterBGPTTL {
		return l.ns, l.at, l.err
	}
	ns, err := read(ctx)
	l.at, l.err, l.ns = time.Now().UTC(), err, nil
	for _, n := range ns {
		l.ns = append(l.ns, HAIMSNeighbor{Address: n.Address, RemoteAS: n.RemoteAS, State: n.State, UpSeconds: n.UpMs / 1000, Sent: n.Sent, Received: n.Received})
	}
	return l.ns, l.at, l.err
}

// bgpReadings are both core nodes' BGP neighbors: this node's from its own
// FRR, the other's from its signed report (left out when it cannot be read:
// the diagram then shows its sessions Not Known).
func (s *Server) bgpReadings(ctx context.Context) []bgpReading {
	e := s.d.Endpoints
	if e == nil || e.BGP == nil {
		return nil
	}
	self := "a"
	mode, err := s.d.HA.Mode()
	paired := err == nil && mode.Paired
	if paired {
		self = string(mode.Node.ID)
	}
	var out []bgpReading
	if ns, at, err := s.clusterBGP.read(ctx, e.BGP); err == nil {
		out = append(out, bgpReading{node: self, at: at, ns: ns})
	}
	if paired {
		cctx, cancel := context.WithTimeout(ctx, clusterBGPPeerWait)
		defer cancel()
		if r, err := e.PeerReport(cctx); err == nil && r.Error == "" {
			out = append(out, bgpReading{node: r.Node, at: r.At, ns: r.Neighbors})
		}
	}
	return out
}

// clusterSessions are the core nodes' BGP sessions with the other pairs'
// nodes: a neighbor whose address is a node's loopback (else its transit
// address) is that node's session. Never nil: empty when there are none.
func clusterSessions(readings []bgpReading, pairs []cluster.Pair) []cluster.BGPSession {
	out := []cluster.BGPSession{}
	for _, r := range readings {
		for _, p := range pairs {
			if p.Kind == cluster.KindCore {
				continue
			}
			for _, n := range p.Nodes {
				nb := neighborAt(r.ns, n.Loopback)
				if nb == nil {
					nb = neighborAt(r.ns, n.Transit)
				}
				if nb == nil {
					continue
				}
				sent, recv := nb.Sent, nb.Received
				x := cluster.BGPSession{From: cluster.BGPEnd{Pair: cluster.KindCore, Node: r.node}, To: cluster.BGPEnd{Pair: p.Kind, Node: n.ID},
					Address: nb.Address, State: nb.State, PrefixesSent: &sent, PrefixesReceived: &recv}
				if nb.State == "Established" && !r.at.IsZero() {
					up := r.at.Add(-time.Duration(nb.UpSeconds) * time.Second).UTC()
					x.UpSince = &up
				}
				out = append(out, x)
			}
		}
	}
	return out
}

func neighborAt(ns []HAIMSNeighbor, address string) *HAIMSNeighbor {
	if address == "" {
		return nil
	}
	for i := range ns {
		if ns[i].Address == address {
			return &ns[i]
		}
	}
	return nil
}
