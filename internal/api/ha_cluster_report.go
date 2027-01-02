package api

// The cluster view on the standby: its link and poll loops do not run, so it
// cannot build GET /ha/cluster itself. The active node signs its model for
// it (GET /ha/cluster-report, under the key both nodes derive from the pair
// key, like /ha/ims-view-report) and the standby serves the active node's
// model at its GET /ha/cluster without a sign-in, like its /ha/status, so
// its HA page draws the same diagram. When the active node's report cannot
// be read, the standby answers every pair unknown but the core's own, which
// it reads from its HA controller.

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/cluster"
	"github.com/Easy5GCore/EasyOpen5GS/internal/haendpoint"
)

// clusterReportPath is the active node's signed cluster view, for its standby.
const clusterReportPath = "/api/v1/ha/cluster-report"

// clusterReportTTL is how long either side keeps the report: HA pages poll every 3 s.
const clusterReportTTL = 3 * time.Second

// HAClusterReport is the active node's cluster view, signed for its standby.
type HAClusterReport struct {
	Node    string        `json:"node" doc:"The reporting node: a or b"`
	At      time.Time     `json:"at" doc:"When it was built"`
	Cluster cluster.Model `json:"cluster" doc:"As GET /ha/cluster"`
}

// HAClusterReportSigned is HAClusterReport with its MAC.
type HAClusterReportSigned haendpoint.Signed

// clusterReportCache keeps the signed report (active) and the peer's report (standby).
type clusterReportCache struct {
	mu      sync.Mutex
	signed  *haendpoint.Signed
	signAt  time.Time
	peer    *HAClusterReport
	peerErr error
	peerAt  time.Time
}

var clusterReports clusterReportCache

// signedCluster is the active node's signed cluster view (kept clusterReportTTL).
func (s *Server) signedCluster(ctx context.Context) (haendpoint.Signed, error) {
	e := s.d.Endpoints
	if e == nil {
		return haendpoint.Signed{}, errEndpointNotPaired
	}
	mode, err := s.d.HA.Mode()
	if err != nil || !mode.Paired {
		return haendpoint.Signed{}, errEndpointNotPaired
	}
	clusterReports.mu.Lock()
	if clusterReports.signed != nil && time.Since(clusterReports.signAt) < clusterReportTTL {
		sg := *clusterReports.signed
		clusterReports.mu.Unlock()
		return sg, nil
	}
	clusterReports.mu.Unlock()
	key, err := e.endpointKey(ctx)
	if err != nil {
		return haendpoint.Signed{}, err
	}
	sg, err := haendpoint.SignReport(key, HAClusterReport{Node: string(mode.Node.ID), At: time.Now().UTC(), Cluster: *s.clusterModel(ctx)})
	if err != nil {
		return haendpoint.Signed{}, err
	}
	clusterReports.mu.Lock()
	clusterReports.signed, clusterReports.signAt = &sg, time.Now()
	clusterReports.mu.Unlock()
	return sg, nil
}

// peerCluster reads the active node's cluster view on the standby (kept clusterReportTTL).
func (s *Server) peerCluster(ctx context.Context) (*cluster.Model, error) {
	e := s.d.Endpoints
	if e == nil {
		return nil, errEndpointNotPaired
	}
	clusterReports.mu.Lock()
	if time.Since(clusterReports.peerAt) < clusterReportTTL {
		r, err := clusterReports.peer, clusterReports.peerErr
		clusterReports.mu.Unlock()
		if r != nil {
			m := r.Cluster
			return &m, nil
		}
		return nil, err
	}
	clusterReports.mu.Unlock()
	base, node, ok := e.peerBase(ctx)
	if !ok {
		return nil, errEndpointNotPaired
	}
	key, err := e.endpointKey(ctx)
	var rep HAClusterReport
	if err == nil {
		cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		err = haendpoint.FetchReportAt(cctx, base, clusterReportPath, key, &rep)
		cancel()
	}
	if err == nil && rep.Node != node {
		err = errors.New("the answer is not the peer's")
	}
	if err == nil && time.Since(rep.At) > reportMaxAge {
		err = errors.New("the peer's report is stale")
	}
	if err == nil && rep.Cluster.SchemaID != cluster.Schema {
		err = errors.New("the peer's report is not a " + cluster.Schema + " model")
	}
	clusterReports.mu.Lock()
	defer clusterReports.mu.Unlock()
	clusterReports.peerAt, clusterReports.peerErr, clusterReports.peer = time.Now(), err, nil
	if err != nil {
		return nil, err
	}
	clusterReports.peer = &rep
	m := rep.Cluster
	return &m, nil
}

// standbyClusterModel is the standby's GET /ha/cluster: the active node's
// model, or, when it cannot be read, the core pair from this node's HA
// controller and every other pair unknown with the reason.
// The standby serves no signed-in API: no pair can be switched from it.
func (s *Server) standbyClusterModel(ctx context.Context) *cluster.Model {
	m, err := s.peerCluster(ctx)
	if err != nil {
		m = s.localOnlyCluster(ctx, "the active core node's cluster view could not be read: "+err.Error())
	}
	noSwitchHere(m, cluster.SwitchStandby)
	return m
}

// localOnlyCluster is the model of a node that reads only itself.
func (s *Server) localOnlyCluster(ctx context.Context, why string) *cluster.Model {
	m := &cluster.Model{SchemaID: cluster.Schema, At: time.Now().UTC()}
	if mode, err := s.d.HA.Mode(); err == nil && mode.Paired {
		m.Reporter = string(mode.Node.ID)
	}
	products := map[string]string{cluster.KindIMS: "EasyIMS", cluster.KindEPDG: "EasyCore-ePDG", cluster.KindDNS: "EasyDNS"}
	for _, k := range cluster.Kinds {
		if k == cluster.KindCore {
			m.Pairs = append(m.Pairs, s.clusterCore(ctx))
			continue
		}
		p := cluster.Absent(k, products[k])
		p.State, p.Reason = "unknown", why
		m.Pairs = append(m.Pairs, p)
	}
	m.NormalizeBGP()
	s.addManager(ctx, m)
	return m
}

// standbyCluster serves GET /api/v1/ha/cluster on the standby.
func (s *Server) standbyCluster(w http.ResponseWriter, req *http.Request, writeJSON func(http.ResponseWriter, any)) {
	writeJSON(w, s.standbyClusterModel(req.Context()))
}

// registerClusterReport serves the active node's GET /ha/cluster-report.
func (s *Server) registerClusterReport() {
	huma.Register(s.api, huma.Operation{OperationID: "getHAClusterReport", Method: http.MethodGet, Path: "/ha/cluster-report", Tags: []string{"high-availability"},
		Summary: "The active node's cluster view, signed for its standby (public)",
		Description: "Needs no sign-in; only the active node serves it (the standby's link and poll loops do not run). GET /ha/cluster's answer with a MAC under a key " +
			"both nodes derive from the pair key: the standby serves it at its own GET /ha/cluster (without a sign-in, like its /ha/status) so its HA page draws the " +
			"same diagram. Kept 3 s. A single node answers 404 ha.not_paired."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body HAClusterReportSigned }, error) {
			sg, err := s.signedCluster(ctx)
			if err != nil {
				status, _ := endpointProblem(err)
				return nil, huma.NewError(status, err.Error())
			}
			return &struct{ Body HAClusterReportSigned }{Body: HAClusterReportSigned(sg)}, nil
		})
}
