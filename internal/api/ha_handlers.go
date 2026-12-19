package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/ha"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hactl"
)

// HARoleInfo is GET /ha/role: public, so the standby page, the links and
// other clients can find the active node without signing in.
type HARoleInfo struct {
	Paired         bool   `json:"paired" doc:"True when this host is one node of a high-availability pair (it has a node identity). A single node answers false and the rest is empty."`
	Node           string `json:"node" doc:"This node's id in the pair: a or b."`
	Role           string `json:"role" doc:"active, standby, promoting, demoting or fault; unknown when the controller's status is missing or older than five seconds (a node in that state is treated as not active)."`
	Term           uint64 `json:"term" doc:"The pair's term: raised by every promotion."`
	PeerManagement string `json:"peer_management" doc:"The other node's management address (its web UI and API), where the active node is when this one is standby."`
}

// HAStatusBody is GET /ha/status.
type HAStatusBody struct {
	Paired bool      `json:"paired" doc:"False on a single node: there is no status."`
	Stale  bool      `json:"stale" doc:"True when the controller did not answer and the status is the last one it published (or none): the figures may be old."`
	Detail string    `json:"detail,omitempty" doc:"Why the status is missing or stale."`
	Status ha.Status `json:"status" doc:"This node's own view, including what it last heard from its peer."`
}

// HASwitchoverResult is POST /ha/switchover.
type HASwitchoverResult struct {
	Accepted bool   `json:"accepted" doc:"True when the controller started the switchover. The standby takes over within seconds; follow it on GET /ha/status."`
	Reason   string `json:"reason" doc:"Why a switchover was refused (peer not caught up, maintenance, not active...), or a note when accepted."`
}

// HAMaintenanceInput is POST /ha/maintenance.
type HAMaintenanceInput struct {
	On bool `json:"on" doc:"True: no automatic failover and no promotion while you work on the pair (upgrades). False: back to normal."`
}

// HAFenceTestResult is POST /ha/fence-test.
type HAFenceTestResult struct {
	OK     bool   `json:"ok" doc:"True when the controller can read the peer VM and has the right to stop it."`
	Detail string `json:"detail" doc:"What the test found."`
}

// haStatusBody builds GET /ha/status for a node (shared with the standby API).
func haStatusBody(ctx context.Context, c hactl.Control) HAStatusBody {
	if !c.Paired() {
		return HAStatusBody{}
	}
	st, stale, err := c.Status(ctx)
	b := HAStatusBody{Paired: true, Stale: stale, Status: st}
	if err != nil {
		b.Stale, b.Detail = true, err.Error()
	} else if stale {
		b.Detail = "the controller is not publishing a status; this is the last one"
	}
	return b
}

func haRoleInfo(c hactl.Control) HARoleInfo {
	r := c.Role()
	return HARoleInfo{Paired: r.Paired, Node: r.Node, Role: r.Role, Term: r.Term, PeerManagement: r.PeerManagement}
}

// haErr maps a controller error to an HTTP error.
func haErr(err error) error {
	if errors.Is(err, hactl.ErrNoController) {
		return huma.Error503ServiceUnavailable("the HA controller is not running on this node (easyopen5gs-ha.service)")
	}
	return huma.Error502BadGateway(err.Error())
}

func (s *Server) registerHA() {
	tags := []string{"high-availability"}
	type roleOut struct{ Body HARoleInfo }
	type statusOut struct{ Body HAStatusBody }
	type swOut struct{ Body HASwitchoverResult }
	type fenceOut struct{ Body HAFenceTestResult }
	ctl := func() hactl.Control { return s.d.HA }

	huma.Register(s.api, huma.Operation{OperationID: "getHARole", Method: http.MethodGet, Path: "/ha/role", Tags: tags,
		Summary: "This node's role in its high-availability pair (public)",
		Description: "Needs no sign-in. A single node answers paired=false. On a pair the answer comes from the controller's published status; " +
			"a missing or stale status reads as role unknown (not active). The standby's web UI and API clients that store both node addresses use it to find the active node."},
		func(ctx context.Context, _ *struct{}) (*roleOut, error) {
			return &roleOut{Body: haRoleInfo(ctl())}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "getHAStatus", Method: http.MethodGet, Path: "/ha/status", Tags: tags,
		Summary: "This node's high-availability status, with its view of the peer",
		Description: "Role, term, OSPF adjacency, health and failing units, heartbeats per path, replication position, the peer VM's state, maintenance mode and the last transition with its reason. " +
			"The standby serves the same answer read-only without a sign-in (it holds no secrets). Needs ha.read."},
		func(ctx context.Context, _ *struct{}) (*statusOut, error) {
			if _, err := require(ctx, auth.PermHARead); err != nil {
				return nil, err
			}
			return &statusOut{Body: haStatusBody(ctx, ctl())}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "switchoverHA", Method: http.MethodPost, Path: "/ha/switchover", Tags: tags,
		Summary: "Switch the pair over to the other node",
		Description: "Asks the controller for a planned switchover: this active node demotes and the standby takes over, once its data is current. " +
			"Every UE re-attaches. Audited as ha.switchover. Needs ha.write (admin role only)."},
		func(ctx context.Context, _ *struct{}) (*swOut, error) {
			if _, err := require(ctx, auth.PermHAWrite); err != nil {
				return nil, err
			}
			res, err := ctl().Switchover(ctx)
			d := map[string]any{"accepted": res.Accepted, "reason": res.Reason}
			s.auditWrite(ctx, audit.Entry{Action: "ha.switchover", TargetType: "ha", Result: resultOf(err), Error: errText(err), Details: d})
			if err != nil {
				return nil, haErr(err)
			}
			return &swOut{Body: HASwitchoverResult{Accepted: res.Accepted, Reason: res.Reason}}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "setHAMaintenance", Method: http.MethodPost, Path: "/ha/maintenance", Tags: tags,
		Summary:     "Turn maintenance mode on or off",
		Description: "In maintenance mode the controller makes no automatic failover decisions (the pair is being upgraded). Audited as ha.maintenance. Needs ha.write (admin role only)."},
		func(ctx context.Context, in *struct{ Body HAMaintenanceInput }) (*statusOut, error) {
			if _, err := require(ctx, auth.PermHAWrite); err != nil {
				return nil, err
			}
			st, err := ctl().Maintenance(ctx, in.Body.On)
			s.auditWrite(ctx, audit.Entry{Action: "ha.maintenance", TargetType: "ha", Result: resultOf(err), Error: errText(err), Details: map[string]any{"on": in.Body.On}})
			if err != nil {
				return nil, haErr(err)
			}
			return &statusOut{Body: HAStatusBody{Paired: true, Status: st}}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "testHAFencing", Method: http.MethodPost, Path: "/ha/fence-test", Tags: tags,
		Summary:     "Test that this node can fence its peer",
		Description: "The controller reads the peer VM's state through the hypervisor and checks it may stop it; nothing is stopped. Audited as ha.fence_test. Needs ha.write (admin role only)."},
		func(ctx context.Context, _ *struct{}) (*fenceOut, error) {
			if _, err := require(ctx, auth.PermHAWrite); err != nil {
				return nil, err
			}
			res, err := ctl().FenceTest(ctx)
			s.auditWrite(ctx, audit.Entry{Action: "ha.fence_test", TargetType: "ha", Result: resultOf(err), Error: errText(err), Details: map[string]any{"ok": res.OK, "detail": res.Detail}})
			if err != nil {
				return nil, haErr(err)
			}
			return &fenceOut{Body: HAFenceTestResult{OK: res.OK, Detail: res.Detail}}, nil
		})
}
