package easydns

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// SwitchoverCode is the problem code of a refused cluster switchover (the
// API's ha.cluster_switchover).
const SwitchoverCode = "ha.cluster_switchover"

// SwitchOrigin is who asked for a cluster switchover and where: EasyDNS
// records it in its own audit log.
type SwitchOrigin struct {
	Product string `json:"product" doc:"The product the request started on: EasyOpen5GS, EasyIMS or EasyDNS"`
	Host    string `json:"host" doc:"Its host name"`
	User    string `json:"user" doc:"The signed-in user who asked"`
	Via     string `json:"via,omitempty" required:"false" doc:"The path the request took before this hop"`
}

// clusterSwitchIn is EasyDNS's POST /ha/cluster/switchover as its owner
// sends it.
type clusterSwitchIn struct {
	Pair   string       `json:"pair"`
	Node   string       `json:"node"`
	Origin SwitchOrigin `json:"origin"`
}

// ClusterSwitchover makes node (a or b) of the owned EasyDNS pair active:
// the target must be the standby, heard, eligible and caught up (EasyDNS's
// active node checks again). It calls EasyDNS's POST /ha/cluster/switchover
// with the owner token on the active node, so EasyDNS audits who asked;
// an older EasyDNS without it gets POST /ha/switchover. The caller audits
// the request (ha.cluster_switchover). Refusals are *Error with code
// SwitchoverCode. Once EasyManager owns the servers this core is the delegate and switches the same way: EasyDNS's delegate scope
// holds the switchover (and nothing else of high availability).
func (s *Service) ClusterSwitchover(ctx context.Context, node string, origin SwitchOrigin) (*HASwitchoverResult, error) {
	rec, err := s.d.Store.Load(ctx)
	if err != nil {
		return nil, err
	}
	if rec == nil || rec.State == StateReleased {
		return nil, errf(http.StatusNotFound, SwitchoverCode, "this core owns no EasyDNS server")
	}
	// A delegate (EasyManager owns the servers) still switches the pair over: Make Active is an operation, not
	// configuration, and EasyDNS lets its delegate do it, so it works from every host's diagram.
	if rec.Mode != "pair" || !rec.Pairing.Formed {
		return nil, errf(http.StatusConflict, SwitchoverCode, "the EasyDNS servers are not a pair: there is nothing to switch")
	}
	if rec.node(node) == nil {
		return nil, errf(http.StatusUnprocessableEntity, SwitchoverCode, "EasyDNS has no node %s", node)
	}
	if lv := s.liveView(); lv != nil {
		if r := lv.Roles[node]; r != nil && r.Role == "active" {
			return &HASwitchoverResult{Accepted: false, Reason: "already active"}, nil
		}
		if hs := lv.HA; hs != nil && hs.Status.Role == "active" && hs.Status.Node != node {
			if why := peerNotReady(hs.Status.Peer, node); why != "" {
				return nil, errf(http.StatusConflict, SwitchoverCode, "%s", why)
			}
		}
	}
	p, err := s.pairClient(ctx, rec)
	if err != nil {
		return nil, err
	}
	p.FindActive(ctx)
	var res HASwitchoverResult
	err = p.Do(ctx, Call{Method: http.MethodPost, Path: "/ha/cluster/switchover", In: clusterSwitchIn{Pair: "dns", Node: node, Origin: origin}, Out: &res})
	if IsProblem(err, http.StatusNotFound, "") || IsProblem(err, http.StatusMethodNotAllowed, "") {
		// An older EasyDNS: the plain switchover, after the checks above.
		err = p.Do(ctx, Call{Method: http.MethodPost, Path: "/ha/switchover", Out: &res})
		if err == nil && !res.Accepted {
			return nil, errf(http.StatusConflict, SwitchoverCode, "EasyDNS refused: %s", res.Reason)
		}
	}
	var pr *Problem
	switch {
	case err == nil:
		return &res, nil
	case errors.As(err, &pr) && pr.Code == SwitchoverCode && pr.Status >= 400 && pr.Status < 500:
		return nil, errf(pr.Status, SwitchoverCode, "EasyDNS refused: %s", pr.Detail)
	case errors.As(err, &pr):
		return nil, errf(http.StatusBadGateway, SwitchoverCode, "EasyDNS answered %d %s: %s", pr.Status, pr.Code, pr.Detail)
	case IsTransport(err):
		return nil, errf(http.StatusBadGateway, SwitchoverCode, "no EasyDNS node answered: %v", err)
	}
	return nil, err
}

// peerNotReady is why the peer of the active node cannot be made active
// ("" when it can), from the active node's view of it.
func peerNotReady(p HAPeerView, node string) string {
	n := "Node " + strings.ToUpper(node)
	switch {
	case p.Lost:
		return n + " is not heard by the active node: it cannot take over"
	case p.Role != "" && p.Role != "standby":
		return n + " is " + p.Role + ", not standby"
	case !p.Eligible:
		return n + " is not eligible to take over (health, routing or data)"
	case !p.CaughtUp:
		return n + " has not caught up with the active node"
	}
	return ""
}
