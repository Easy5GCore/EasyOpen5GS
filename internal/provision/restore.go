package provision

import (
	"context"

	"github.com/paulmataruso/easyopen5gs/internal/audit"
)

// RedeployRestored deploys the core plan in force after a full restore
// (ADR-0032): the restored plan goes through the normal render, validate
// and apply path, which writes every NF's configuration again (merging the
// hand edits the restored history records), writes the SUCI home-network
// key files from the restored secret store and restarts what changed. The
// network risks are accepted (nobody is signed in to acknowledge them; a
// risky network change still waits for Keep on the Network page). It
// returns the deployment's job, or 0 when no plan was ever deployed.
func (p *Provisioner) RedeployRestored(ctx context.Context, actorName, actorIP string) (uint64, error) {
	st, err := p.Load(ctx)
	if err != nil {
		return 0, err
	}
	if !st.Deployed || st.Applied == nil {
		return 0, nil
	}
	site := st.Applied.Clone()
	return p.Deploy(ctx, DeployRequest{Site: &site, AcknowledgeAll: true, KeepDraft: true,
		Actor: audit.Actor{Type: "user", Name: actorName, IP: actorIP}, Source: SourceDeploy,
		Title: "Redeploy the restored core plan", Trigger: "Full restore (System, Backup & restore)"})
}
