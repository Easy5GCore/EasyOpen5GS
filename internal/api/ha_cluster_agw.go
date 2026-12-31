package api

// The Wi-Fi gateway (EasyAGW: trusted Wi-Fi, Hotspot 2.0, over S2a) in the
// cluster model. The core reads it the way it reads the ePDG
// (ha_cluster_rolepair.go): its nodes run the EasyCore-HA controller built
// for EasyAGW (package agw, active/standby only: the active node holds the
// floating RADIUS address, TWAG_IP, and runs the gateway; the standby runs
// none), which answers the same public GET /ha/role on TCP 7846 with product
// "agw", and the same signed POST /ha/switchover beside it. The core is told
// the nodes' management addresses (PUT /ha/cluster/agw) and the pair's
// switchover key (PUT /ha/cluster/agw/switchover-key) once, by the operator
// or by EasyManager. Its role may carry an "agw" block (sessions, access
// modes, STa and S2a); the core passes the active node's on in the pair.
//
// The pair follows the four in GET /ha/cluster only when the stack has one:
// its nodes are set, or the core plan serves trusted Wi-Fi (twag.enabled,
// then unknown until the nodes are set). Otherwise it is left out, so a
// reader that knows only the four kinds sees nothing new.

import (
	"context"
	"encoding/hex"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/cluster"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

// agwSettingName keeps the Wi-Fi gateway nodes' management addresses
// (app_settings); agwKeySecret names its switchover key in the secret store.
const (
	agwSettingName = "cluster.agw"
	agwKeySecret   = "ha.cluster.agw.switchover_key"
)

// ClusterAGWSettings is where the core reads the Wi-Fi gateway pair from.
type ClusterAGWSettings struct {
	Nodes []string `json:"nodes" maxItems:"2" example:"[\"198.51.100.70\",\"198.51.100.71\"]" doc:"The Wi-Fi gateway (EasyAGW) nodes' management addresses (address, or address:port when the role listens elsewhere than TCP 7846): the core reads each node's public role at http://<address>:7846/ha/role. Empty: the Wi-Fi gateway pair is not read (shown unknown when the core plan serves trusted Wi-Fi, left out of the cluster otherwise)"`
}

// agwSpec is the Wi-Fi gateway pair as the core reads it from its role.
var agwSpec = rolePairSpec{
	kind: cluster.KindAGW, product: "EasyAGW", roleProduct: "agw",
	word: "Wi-Fi gateway", an: "a", title: "Wi-Fi Gateway",
	path: "/ha/cluster/agw", setting: agwSettingName, keySecret: agwKeySecret,
	polls:   &agwPolls,
	planned: agwPlanned,
	purpose: agwPurpose,
}

// agwPlanned: the core plan names no Wi-Fi gateway address (its RADIUS
// address is the gateway's own), only whether the stack serves trusted
// Wi-Fi.
func agwPlanned(site *core.Site) ([]string, bool) {
	return nil, site != nil && core.TWAGOn(*site)
}

// agwPurpose names a Wi-Fi gateway floating address: the first its role
// lists is the RADIUS address the access points use (TWAG_IP), any other
// one of its service addresses.
func agwPurpose(_ *core.Site, i int, _ string) string {
	if i == 0 {
		return "agw"
	}
	return "agw-service"
}

func (s *Server) agwSettings(ctx context.Context) ClusterAGWSettings {
	return ClusterAGWSettings{Nodes: s.nodeSettings(ctx, agwSettingName)}
}

// clusterAGW is the Wi-Fi gateway pair, from its nodes' public role (absent
// when the stack has none).
func (s *Server) clusterAGW(ctx context.Context) cluster.Pair {
	return s.clusterAGWFrom(ctx, s.agwSettings(ctx))
}

// clusterAGWFrom reads the Wi-Fi gateway pair at the nodes cfg names.
func (s *Server) clusterAGWFrom(ctx context.Context, cfg ClusterAGWSettings) cluster.Pair {
	return agwSpec.pair(ctx, s.appliedSite(ctx), cfg.Nodes)
}

// agwSwitch is whether this core can switch the Wi-Fi gateway pair (p) now.
func (s *Server) agwSwitch(ctx context.Context, p cluster.Pair) cluster.Switch {
	return s.roleSwitch(ctx, agwSpec, s.agwSettings(ctx).Nodes, p)
}

// switchAGW sends the signed switchover to the active Wi-Fi gateway node.
func (s *Server) switchAGW(ctx context.Context, req switchReq) (*HASwitchoverResult, error) {
	return s.switchRole(ctx, agwSpec, s.agwSettings(ctx).Nodes, req)
}

// AGWKeyInfo says whether the core holds the Wi-Fi gateway's switchover key.
type AGWKeyInfo struct {
	Set   bool   `json:"set" doc:"The core holds the Wi-Fi gateway pair's switchover key (it can switch the pair)"`
	KeyID string `json:"key_id,omitempty" required:"false" example:"3f9a0c51d2e4b876" doc:"The key's ID: the Wi-Fi gateway's GET /ha/role shows the same switchover.key_id when the key is the pair's"`
}

// ClusterAGWView is GET /ha/cluster/agw.
type ClusterAGWView struct {
	ClusterAGWSettings
	SwitchoverKey AGWKeyInfo `json:"switchover_key" doc:"The Wi-Fi gateway switchover key (never the key itself)"`
}

// ClusterAGWInput is PUT /ha/cluster/agw.
type ClusterAGWInput struct {
	Body ClusterAGWSettings
}

// AGWSwitchoverKeyInput is PUT /ha/cluster/agw/switchover-key.
type AGWSwitchoverKeyInput struct {
	Body struct {
		Key string `json:"key" pattern:"^[0-9a-fA-F]{64}$" doc:"The Wi-Fi gateway pair's switchover key, 64 hex characters, as easycore-ha switchover-key prints it on an EasyAGW node (never the pair key)"`
	}
}

func (s *Server) agwView(ctx context.Context) ClusterAGWView {
	v := ClusterAGWView{ClusterAGWSettings: s.agwSettings(ctx)}
	if k, err := s.roleKey(ctx, agwSpec); err == nil {
		v.SwitchoverKey = AGWKeyInfo{Set: true, KeyID: epdgKeyID(k)}
	}
	return v
}

func (s *Server) registerClusterAGW() {
	type viewOut struct{ Body ClusterAGWView }
	huma.Register(s.api, huma.Operation{OperationID: "getHAClusterAGW", Method: http.MethodGet, Path: "/ha/cluster/agw", Tags: []string{"high-availability"},
		Summary: "Where the core reads the Wi-Fi gateway pair from",
		Description: "The Wi-Fi gateway (EasyAGW) nodes' management addresses the cluster view polls (GET http://<address>:7846/ha/role, 2 s timeout), and " +
			"whether the core holds the pair's switchover key (its key ID, never the key; PUT /ha/cluster/agw/switchover-key). Needs ha.read."},
		func(ctx context.Context, _ *struct{}) (*viewOut, error) {
			if _, err := require(ctx, auth.PermHARead); err != nil {
				return nil, err
			}
			return &viewOut{Body: s.agwView(ctx)}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "putHAClusterAGW", Method: http.MethodPut, Path: "/ha/cluster/agw", Tags: []string{"high-availability"},
		Summary: "Set the Wi-Fi gateway nodes' management addresses for the cluster view",
		Description: "One or two addresses (address, or address:port); empty turns the poll off and leaves the Wi-Fi gateway out of the cluster unless the core " +
			"plan serves trusted Wi-Fi. Nothing is sent to the gateway: its role is public and read-only (a switchover is the one signed call, under the " +
			"switchover key). EasyManager sets it when it owns the pair. Audited as ha.cluster.agw. Needs ha.write."},
		func(ctx context.Context, in *ClusterAGWInput) (*struct{ Body ClusterAGWSettings }, error) {
			if _, err := require(ctx, auth.PermHAWrite); err != nil {
				return nil, err
			}
			nodes, err := checkNodes(in.Body.Nodes)
			if err != nil {
				return nil, err
			}
			if s.d.DB == nil {
				return nil, problem(http.StatusServiceUnavailable, "", "no database")
			}
			out := ClusterAGWSettings{Nodes: nodes}
			if err := s.putSetting(ctx, agwSettingName, out); err != nil {
				return nil, s.internal(err)
			}
			s.auditWrite(ctx, audit.Entry{Action: "ha.cluster.agw", TargetType: "ha", Details: map[string]any{"nodes": out.Nodes}, Result: audit.ResultSuccess})
			return &struct{ Body ClusterAGWSettings }{Body: out}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "setHAAGWSwitchoverKey", Method: http.MethodPut, Path: "/ha/cluster/agw/switchover-key", Tags: []string{"high-availability"},
		Summary: "Give the core the Wi-Fi gateway pair's switchover key",
		Description: "The key the core signs the Wi-Fi gateway's POST /ha/switchover with, so the pair can be switched from any product's HA diagram. Run " +
			"`easycore-ha switchover-key` as root on either EasyAGW node (both derive the same key from their pair key) and paste the 64 hex characters; " +
			"EasyManager sends it when it owns the pair. It is kept in the core's secret store and never shown again: GET /ha/cluster/agw shows its key ID, " +
			"which the gateway's role shows too when it is the pair's key. Audited as ha.cluster.agw_key. Needs ha.write."},
		func(ctx context.Context, in *AGWSwitchoverKeyInput) (*viewOut, error) {
			if _, err := require(ctx, auth.PermHAWrite); err != nil {
				return nil, err
			}
			st := s.secretStore()
			if st == nil {
				return nil, problem(http.StatusServiceUnavailable, "", "no secret store")
			}
			k, _ := hex.DecodeString(in.Body.Key)
			if _, err := st.Put(ctx, agwKeySecret, hex.EncodeToString(k), "Wi-Fi gateway (EasyAGW) pair switchover key (signed POST /ha/switchover)"); err != nil {
				return nil, s.internal(err)
			}
			s.auditWrite(ctx, audit.Entry{Action: "ha.cluster.agw_key", TargetType: "ha", Details: map[string]any{"set": true, "key_id": epdgKeyID(k)}, Result: audit.ResultSuccess})
			return &viewOut{Body: s.agwView(ctx)}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "deleteHAAGWSwitchoverKey", Method: http.MethodDelete, Path: "/ha/cluster/agw/switchover-key", Tags: []string{"high-availability"},
		Summary:     "Forget the Wi-Fi gateway pair's switchover key",
		Description: "The core no longer signs Wi-Fi gateway switchovers (the pair is then switched on its nodes, or from EasyManager, only). Audited as ha.cluster.agw_key. Needs ha.write."},
		func(ctx context.Context, _ *struct{}) (*viewOut, error) {
			if _, err := require(ctx, auth.PermHAWrite); err != nil {
				return nil, err
			}
			st := s.secretStore()
			if st == nil {
				return nil, problem(http.StatusServiceUnavailable, "", "no secret store")
			}
			if err := st.Delete(ctx, agwKeySecret); err != nil {
				return nil, s.internal(err)
			}
			s.auditWrite(ctx, audit.Entry{Action: "ha.cluster.agw_key", TargetType: "ha", Details: map[string]any{"set": false}, Result: audit.ResultSuccess})
			return &viewOut{Body: s.agwView(ctx)}, nil
		})
}
