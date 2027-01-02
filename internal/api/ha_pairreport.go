package api

import (
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyCore-HA/ha"
	"github.com/Easy5GCore/EasyCore-HA/hanode"
	"github.com/Easy5GCore/EasyOpen5GS/internal/link"
	"github.com/Easy5GCore/EasyOpen5GS/internal/version"
)

// pairHeard is how recent a heartbeat must be for its path to count as up
// (the controller declares the peer lost after 3 s on both paths).
const pairHeard = 5 * time.Second

// pairReport is the pair as the manifest reports it to EasyIMS: both nodes
// with their roles and management addresses, this node's version, and,
// from a fresh controller status, the pair's link health and the service
// /32s with the node that announces them. The manifest fills each node's
// BGP address from its speakers. EasyIMS sends the same shape in its
// heartbeat.
func pairReport(n hanode.Node, role, peerRole string, st ha.Status, fresh bool, now time.Time) *link.PairReport {
	self := link.PairReportNode{ID: string(n.ID), Hostname: n.Hostname, Role: role, Management: addrText(n.Management), Version: version.Version}
	peer := link.PairReportNode{ID: string(n.Peer.ID), Hostname: n.Peer.Hostname, Role: peerRole, Management: addrText(n.Peer.Management)}
	r := &link.PairReport{Node: self.ID}
	if fresh {
		if st.Routing.Known {
			own, other := st.Routing.OwnCost > 0, st.Routing.PeerHolds
			self.Holds, peer.Holds = &own, &other
		}
		r.Health = pairHealth(st, now)
		r.Service = serviceAddrs(st.Routing.Floating)
	}
	r.Nodes = []link.PairReportNode{self, peer}
	slices.SortFunc(r.Nodes, func(a, b link.PairReportNode) int { return strings.Compare(a.ID, b.ID) })
	return r
}

// pairHealth words the controller's status: each heartbeat path up when
// heard within pairHeard, and the replication from the active node to the
// standby in step (the standby caught up or at the same MariaDB and
// MongoDB positions, and no re-seed pending). The lag is not measured:
// left out.
func pairHealth(st ha.Status, now time.Time) *link.PairReportHealth {
	heard := func(t time.Time) *bool {
		up := !t.IsZero() && now.Sub(t) < pairHeard
		return &up
	}
	h := &link.PairReportHealth{LinkUp: heard(st.Peer.SeenLink), HeartbeatUp: heard(st.Peer.SeenMgmt)}
	var standby ha.Role
	switch {
	case st.Role == ha.RoleActive:
		h.ReplicationFrom, standby = st.Node, st.Peer.Role
	case st.Peer.Role == ha.RoleActive:
		h.ReplicationFrom, standby = st.Peer.Node, st.Role
	default:
		return h
	}
	if st.Peer.Lost {
		return h
	}
	ok := standby == ha.RoleStandby && st.Peer.NeedReseed == 0 && st.NeedReseed == 0 && !st.Unseeded && !st.Peer.Unseeded
	if ok && st.Role == ha.RoleActive {
		same := st.Position.MariaDB != "" && st.Position.MariaDB == st.Peer.Position.MariaDB && st.Position.Mongo.Equal(st.Peer.Position.Mongo)
		ok = st.Peer.CaughtUp || same
	}
	h.ReplicationOK = &ok
	return h
}

// serviceAddrs are the floating addresses as plain, sorted addresses (an
// entry that does not parse is left out); nil when there are none.
func serviceAddrs(fl []string) []string {
	var as []netip.Addr
	for _, f := range fl {
		if p, err := netip.ParsePrefix(f); err == nil {
			as = append(as, p.Addr().Unmap())
		} else if a, err := netip.ParseAddr(f); err == nil {
			as = append(as, a.Unmap())
		}
	}
	slices.SortFunc(as, func(x, y netip.Addr) int { return x.Compare(y) })
	as = slices.Compact(as)
	if len(as) == 0 {
		return nil
	}
	out := make([]string, len(as))
	for i, a := range as {
		out[i] = a.String()
	}
	return out
}

func addrText(a netip.Addr) string {
	if !a.IsValid() {
		return ""
	}
	return a.String()
}
