package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/appconfig"
	"github.com/Easy5GCore/EasyOpen5GS/internal/db"
	"github.com/Easy5GCore/EasyOpen5GS/internal/ha"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hactl"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hanode"
	"github.com/Easy5GCore/EasyOpen5GS/internal/jobs"
	"github.com/Easy5GCore/EasyOpen5GS/internal/logging"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
	"github.com/Easy5GCore/EasyOpen5GS/internal/provision"
	"github.com/Easy5GCore/EasyOpen5GS/internal/secrets"
	"github.com/Easy5GCore/EasyOpen5GS/internal/secretstore"
)

// runRenderStandby renders the standby HA node's files from the replicated
// data once (easyopen5gs-ha-render.service, after a join and on a timer):
// the same services as the API, read-only (no migrations, no seeding, no
// jobs, no history, no audit: the standby's database is a replica).
func runRenderStandby(cfgPath string) error {
	cfg, err := appconfig.Load(cfgPath)
	if err != nil {
		return err
	}
	log := logging.New(logging.Options{Level: logging.ParseLevel(cfg.Log.Level), JSON: cfg.Log.JSON})
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	ctl := hactl.Control{}
	// Active, or on the way to or from it: the controller owns the host
	// then (it also stops this service when it promotes the node).
	active := func() bool {
		if _, err := os.Stat(hanode.ActiveMarker); err == nil {
			return true
		}
		m, err := ctl.Mode()
		if err != nil || m.Active {
			return true
		}
		st, fresh, _ := ctl.ReadStatus()
		return fresh && (st.Role == ha.RolePromoting || st.Role == ha.RoleDemoting)
	}
	if !ctl.Paired() {
		fmt.Println("single node: nothing to render")
		return nil
	}
	if active() {
		fmt.Println("this node is active: its files come from deployments")
		return nil
	}

	kek, err := secrets.LoadKEK(cfg.Secrets.KEKCredential, cfg.Secrets.KEKFile)
	if err != nil {
		return fmt.Errorf("load key-encryption key: %w", err)
	}
	box, err := secrets.New(kek)
	clear(kek)
	if err != nil {
		return err
	}
	database, err := db.Open(ctx, cfg.Database)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer database.Close()
	agent := agentapi.NewClient(cfg.Agent.Socket)
	store := secretstore.New(database, box)
	var prov *provision.Provisioner
	netSvc := network.NewService(database, agent, nil, netServices(cfg, &prov))
	netSvc.SetSecrets(store)
	netSvc.SetFRRExporterPort(func(context.Context) int { return frrExporterPort })
	prov = provision.New(provision.Options{DB: database, Agent: agent, Traced: jobs.Trace(agent), Secrets: store, Network: netSvc,
		Log: log, StateDir: cfg.StateDir, Listen: cfg.HTTP.Listen})
	netSvc.SetCorePools(prov.CorePools)

	rep, err := prov.RenderStandby(ctx, active)
	for _, l := range rep.Lines {
		fmt.Println(l)
	}
	if errors.Is(err, provision.ErrNotStandby) {
		fmt.Println("this node is not the standby (it became active): nothing rendered")
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Println("standby files rendered from the replicated data")
	return nil
}
