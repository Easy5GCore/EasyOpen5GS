// Command easyopen5gs-api serves the EasyOpen5GS web UI and REST API. It runs as
// the unprivileged easyopen5gs user; privileged operations go through
// easyopen5gs-agent.
package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"database/sql"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	_ "github.com/Easy5GCore/EasyOpen5GS/internal/haprod" // the HA module's product names, before anything reads them
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Easy5GCore/EasyCore-HA/diag"
	"github.com/Easy5GCore/EasyCore-HA/hactl"
	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/api"
	"github.com/Easy5GCore/EasyOpen5GS/internal/appconfig"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/configengine"
	"github.com/Easy5GCore/EasyOpen5GS/internal/db"
	"github.com/Easy5GCore/EasyOpen5GS/internal/iperflog"
	"github.com/Easy5GCore/EasyOpen5GS/internal/jobs"
	"github.com/Easy5GCore/EasyOpen5GS/internal/link"
	"github.com/Easy5GCore/EasyOpen5GS/internal/listenfollow"
	"github.com/Easy5GCore/EasyOpen5GS/internal/logging"
	"github.com/Easy5GCore/EasyOpen5GS/internal/logs"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
	"github.com/Easy5GCore/EasyOpen5GS/internal/nfstatus"
	"github.com/Easy5GCore/EasyOpen5GS/internal/observability"
	"github.com/Easy5GCore/EasyOpen5GS/internal/open5gs"
	"github.com/Easy5GCore/EasyOpen5GS/internal/osnode"
	"github.com/Easy5GCore/EasyOpen5GS/internal/owner"
	"github.com/Easy5GCore/EasyOpen5GS/internal/provision"
	"github.com/Easy5GCore/EasyOpen5GS/internal/relenv"
	"github.com/Easy5GCore/EasyOpen5GS/internal/relnode"
	"github.com/Easy5GCore/EasyOpen5GS/internal/secrets"
	"github.com/Easy5GCore/EasyOpen5GS/internal/secretstore"
	"github.com/Easy5GCore/EasyOpen5GS/internal/speedlog"
	"github.com/Easy5GCore/EasyOpen5GS/internal/tlsutil"
	"github.com/Easy5GCore/EasyOpen5GS/internal/version"
	"github.com/Easy5GCore/EasyOpen5GS/internal/ws"
)

// exitModeChange is the exit status of an API that stops because its HA mode
// changed (standby to active or back): the unit restarts it on that status
// (RestartForceExitStatus) without counting a failure (SuccessExitStatus).
const exitModeChange = 75

var errModeChange = errors.New("high-availability role changed; restarting in the other mode")

// frrExporterPort is prometheus-frr-exporter's port (L3 mode).
const frrExporterPort = 9342

func main() {
	cfgPath := flag.String("config", "", "configuration file (default /etc/easyopen5gs/easyopen5gs.yaml or $EASYOPEN5GS_CONFIG)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	dumpSpec := flag.Bool("openapi", false, "print the OpenAPI document and exit")
	renderStandby := flag.Bool("ha-render-standby", false, "render this standby HA node's files from the replicated data once and exit (easyopen5gs-ha-render.service)")
	flag.Parse()
	if *showVersion {
		fmt.Println(version.Version, version.Commit)
		return
	}
	if *dumpSpec {
		b, err := api.OpenAPISpec()
		if err != nil {
			fmt.Fprintln(os.Stderr, "easyopen5gs-api:", err)
			os.Exit(1)
		}
		os.Stdout.Write(append(b, '\n'))
		return
	}
	if *renderStandby {
		if err := runRenderStandby(*cfgPath); err != nil {
			fmt.Fprintln(os.Stderr, "easyopen5gs-api:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(*cfgPath); err != nil {
		if errors.Is(err, errModeChange) {
			fmt.Fprintln(os.Stderr, "easyopen5gs-api:", err)
			os.Exit(exitModeChange)
		}
		fmt.Fprintln(os.Stderr, "easyopen5gs-api:", err)
		os.Exit(1)
	}
}

func run(cfgPath string) error {
	cfg, err := appconfig.Load(cfgPath)
	if err != nil {
		return err
	}
	log := logging.New(logging.Options{Level: logging.ParseLevel(cfg.Log.Level), JSON: cfg.Log.JSON})
	slog.SetDefault(log)
	log.Info("starting", "version", version.Version, "commit", version.Commit, "listen", cfg.HTTP.Listen)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// High availability: a paired node whose controller does not publish the
	// role "active" runs as the standby (no database access at all: its
	// MariaDB is a read-only replica). A single node (no node.yaml) is
	// unchanged.
	ctl := hactl.Control{}
	mode, err := ctl.Mode()
	if err != nil {
		return fmt.Errorf("high availability: %w", err)
	}
	if mode.Standby() {
		return runStandby(ctx, cfg, log, ctl)
	}
	var modeChanged atomic.Bool
	if mode.Paired {
		// The role watcher: a role change makes every HA status topic
		// re-read at once instead of at its next poll.
		go api.WatchHARole(ctx, ctl)
		go func() {
			if ctl.Watch(ctx, true) {
				log.Warn("this node is no longer active: restarting as the standby")
				modeChanged.Store(true)
				stop()
			}
		}()
	}

	kek, err := secrets.LoadKEK(cfg.Secrets.KEKCredential, cfg.Secrets.KEKFile)
	if err != nil {
		return fmt.Errorf("load key-encryption key: %w", err)
	}
	box, err := secrets.New(kek)
	if err != nil {
		return err
	}
	clear(kek)

	database, err := db.Open(ctx, cfg.Database)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}

	authSvc := auth.NewService(database, box, cfg.Auth)
	if err := authSvc.SeedBuiltinRoles(ctx); err != nil {
		return fmt.Errorf("seed roles: %w", err)
	}
	auditLog := audit.New(database)
	// Entries written where the audit log could not be (this node's
	// standby page, the root CLI): imported now that it can be, and every
	// 30 s while the API runs (the CLI spools on a running single node).
	importSpool := func(n int, err error) {
		if err != nil {
			log.Warn("audit spool", "imported", n, "err", err)
		} else {
			log.Info("audit spool imported", "entries", n)
		}
	}
	if n, err := auditLog.ImportSpool(ctx, audit.SpoolPath(cfg.StateDir)); n > 0 || err != nil {
		importSpool(n, err)
	}
	go audit.WatchSpool(ctx, audit.SpoolPath(cfg.StateDir), 30*time.Second, auditLog.Write, importSpool)
	// What this node, as a standby, could not send to the active node (its
	// owner-token scope's audit entries): written to its own log now.
	if n, err := auditLog.ImportSpool(ctx, audit.QueuePath(cfg.StateDir)); n > 0 || err != nil {
		importSpool(n, err)
	}
	go audit.WatchSpool(ctx, audit.QueuePath(cfg.StateDir), 30*time.Second, auditLog.Write, importSpool)
	hub := ws.NewHub(log)
	liveStatus := api.NewLive(hub) // the status:* topics (internal/live)
	runner := jobs.NewRunner(database, hub, log)
	if err := runner.RecoverInterrupted(ctx); err != nil {
		log.Warn("recover interrupted jobs", "err", err)
	}
	agent := agentapi.NewClient(cfg.Agent.Socket)
	store := secretstore.New(database, box)
	// Workflows that run as jobs use the traced agent: every privileged
	// operation they make is recorded in the job's detailed log.
	traced := jobs.Trace(agent)
	engine := configengine.New(database, traced, store, runner, auditLog, hub, log, configengine.DefaultComponents())
	// The core provisioner (internal/provision) deploys the core plan; it
	// needs the network service, whose services callback needs it.
	var prov *provision.Provisioner
	netSvc := network.NewService(database, agent, auditLog, netServices(cfg, &prov))
	prov = provision.New(provision.Options{DB: database, Agent: agent, Traced: traced, Secrets: store, Jobs: runner, Audit: auditLog,
		Engine: engine, Network: netSvc, Log: log, StateDir: cfg.StateDir, Listen: cfg.HTTP.Listen})
	// The SGW-U and UPF files and the core plan agree on the data plane.
	engine.SetObserver(prov)
	// Dynamic routing: keys and passwords in the secret store, each change
	// as a job, and the FRR exporter's port.
	netSvc.SetSecrets(store)
	netSvc.SetJobs(runner)
	netSvc.SetFRRExporterPort(func(context.Context) int { return frrExporterPort })
	// The network pages show the core plan's UE pools (edited in the core plan).
	netSvc.SetCorePools(prov.CorePools)
	// One change waits for confirmation at a time, and no network change
	// runs while a core deployment does (except the one it makes).
	netSvc.SetGuard(prov.Busy)

	known := map[string]bool{"easyopen5gs-api.service": true, "easyopen5gs-agent.service": true}
	for _, c := range engine.Components() {
		for _, u := range c.Units {
			known[u] = true
		}
	}
	logSvc := logs.NewService(database, agent, store, auditLog, engine.Components, log)
	hub.SetStreamStarter(api.LogStreamStarter(agent, func(u string) bool { return known[u] }, logSvc.StartStream))

	setup, err := newSetupToken(ctx, cfg.StateDir, authSvc, log)
	if err != nil {
		return err
	}

	tlsStore, err := setupTLS(ctx, cfg, log)
	if err != nil {
		return err
	}

	deps := api.Deps{
		Config: cfg, DB: database, Auth: authSvc, Audit: auditLog, Agent: agent, Jobs: runner, Hub: hub, Live: liveStatus, Network: netSvc, TLS: tlsStore,
		Config2: engine, Secrets: store, Log: log, SetupToken: setup.get, SetupDone: setup.done, Logs: logSvc,
		Core: prov, HA: ctl, HostFeed: &observability.HostFeed{},
	}
	deps.SubsStatus = api.NewSubsStatus("", agent, netSvc, prov)
	// An HA pair's API endpoints: this node's record, and the peer's read
	// and verified every minute, for the link manifest's api_nodes.
	deps.Endpoints = api.NewEndpoints(cfg.HTTP.Listen, tlsStore, ctl, agent)
	go deps.Endpoints.Peer.Run(ctx, log.Info)
	deps.OSNode = newOSNode(cfg, agent)
	deps.Diag = newDiag(cfg, agent)
	deps.Releases = newReleases(cfg, agent) // the release-push upgrade (/system/releases, /system/upgrade)
	deps.Link = api.NewLink(deps)           // the EasyIMS link (/link/*)
	// The EasyDNS servers this core owns (/easydns/*).
	deps.EasyDNS = api.NewEasyDNS(deps)
	// The EasyManager that owns this core (/owner): its record and code are
	// in the replicated management database, so an HA pair shares them.
	deps.Owner = owner.New(owner.Options{DB: database, Box: box, Accounts: authSvc, Audit: auditLog, Version: version.Version, Log: log,
		Instance: link.SQLStore{DB: database}.InstanceID})
	// Claim at birth: an owner preseed the installer left becomes the offer.
	takeOwnerPreseed(ctx, cfg, deps.Owner, tlsStore, log)
	// Speed-test results: the speed-test service posts them on a local
	// socket; retention runs hourly.
	deps.SpeedLog = api.NewSpeedLog(deps)
	bgSpeed := func() {
		go deps.SpeedLog.RunRetention(ctx)
		go func() {
			if err := speedlog.ServeIngest(ctx, speedlog.IngestSocket, deps.SpeedLog); err != nil {
				log.Warn("speed-test result socket", "path", speedlog.IngestSocket, "err", err)
			}
		}()
	}
	bgSpeed()
	// iperf3 tests: the iperf3 service posts live state and results on its
	// own local socket; retention runs hourly.
	deps.IPerfLog = api.NewIPerfLog(deps)
	go deps.IPerfLog.RunRetention(ctx)
	// The core's own iperf3 client (Run test) toward a phone's iperf3 server.
	deps.IPerfRun = api.NewIPerfRun(deps)
	defer deps.IPerfRun.StopAll()
	// The continuous network monitor (throughput + ping) toward a phone.
	deps.NetMon = api.NewNetMon(deps)
	defer deps.NetMon.StopAll()
	go func() {
		if err := iperflog.ServeIngest(ctx, iperflog.IngestSocket, deps.IPerfLog); err != nil {
			log.Warn("iperf3 result socket", "path", iperflog.IngestSocket, "err", err)
		}
	}()
	// MongoDB's metrics for Prometheus (job mongodb), on loopback only.
	// The same listener carries the metrics of cluster hosts EasyManager pushes
	// (job cluster_hosts, observability.HostFeed).
	if err := observability.ServeMongoMetrics(ctx, observability.MongoMetricsAddr, observability.MetricsMux(&observability.MongoMetrics{
		Source: observability.MongoURISource(open5gs.DefaultURI, open5gs.Connect), Log: log}, deps.HostFeed)); err != nil {
		log.Warn("MongoDB metrics listener", "addr", observability.MongoMetricsAddr, "err", err)
	}
	apiServer := api.NewServer(deps)
	handler := apiServer.Handler()
	// This node's row for EasyManager (GET /owner/nodes): at startup and when its certificate changes.
	go apiServer.RunOwnerNodes(ctx)

	_ = auditLog.Write(ctx, audit.Entry{Actor: audit.SystemActor, Action: "system.start", Details: map[string]any{"version": version.Version}})

	var bg sync.WaitGroup
	bg.Add(5)
	// The config-file watcher records edits made outside EasyOpen5GS. After
	// a full restore (ADR-0032) the restored core plan is redeployed first;
	// the watcher starts once that is done.
	restored := api.FinishRestore(ctx, agent, prov, runner, auditLog, log)
	go func() {
		defer bg.Done()
		select {
		case <-restored:
		case <-ctx.Done():
			return
		}
		engine.Watch(ctx, 20*time.Second)
	}()
	// High availability: the pairing commands ask for the normal
	// deployment of the plan in force (a node that joined or left a pair
	// renders differently); after a restore's redeployment, if any.
	bg.Add(1)
	go func() {
		defer bg.Done()
		select {
		case <-restored:
		case <-ctx.Done():
			return
		}
		api.FinishHARedeploy(ctx, prov, runner, log)
	}()
	// High availability, active node: the managed files without a
	// configuration component are recorded as they change (hand edits), so
	// the standby carries the edits over (the watcher above records the
	// component files). What this node's standby renderings wrote is
	// forgotten: its deployments write the files now.
	if mode.Paired {
		if err := provision.RemoveStandbyRecords(cfg.StateDir); err != nil {
			log.Warn("high availability: forgetting the standby renderings' record", "err", err)
		}
		bg.Add(1)
		go func() {
			defer bg.Done()
			select {
			case <-restored:
			case <-ctx.Done():
				return
			}
			prov.WatchLiveFiles(ctx, 20*time.Second)
		}()
	}
	// Scheduled backups (ADR-0034): starts the jobs of the Backup & restore schedule.
	bg.Add(1)
	go func() { defer bg.Done(); apiServer.RunBackupSchedule(ctx) }()
	// EasyDNS ownership: resumes a run whose runner is gone (a restart, or
	// a core failover: only the active node runs this process) and reads
	// the EasyDNS servers' roles every 15 s.
	if deps.EasyDNS != nil {
		bg.Add(1)
		go func() { defer bg.Done(); deps.EasyDNS.Run(ctx) }()
	}
	// Routing neighbor states, for the events list and the pending
	// change's job log.
	go func() { defer bg.Done(); netSvc.WatchRouting(ctx) }()
	// Re-mask secret values stored in the history under older masking
	// rules, once per rules version (counts only in the log and audit).
	go func() {
		defer bg.Done()
		rep, err := engine.ScrubHistoryOnce(ctx)
		switch {
		case err != nil:
			log.Error("history scrub failed", "err", err)
		case rep != nil:
			log.Info("history scrub done", "rules_version", rep.RulesVersion, "rows_changed", rep.RowsChanged,
				"values_masked", rep.ValuesMasked, "kept_in_store", rep.Kept, "remaining", rep.Remaining, "audit_records_flagged", rep.AuditRecords)
		}
	}()
	// Log shipping runs here, reading the journal through the agent: the
	// private keys stay in this process (decrypted from the secret store
	// only when used) and the root agent never talks to remote servers.
	go func() { defer bg.Done(); logSvc.Run(ctx) }()
	// The Overview's 24-hour figures: a sample every minute, kept in
	// overview_samples so they survive a restart.
	bg.Add(1)
	go func() {
		defer bg.Done()
		deps.SubsStatus.Status.Record(ctx, nfstatus.NewSQLHistory(database), log)
	}()
	// Radio access: when each radio and UE was first seen (info API, every 10 s).
	bg.Add(1)
	go func() { defer bg.Done(); deps.SubsStatus.Status.TrackRAN(ctx, 10*time.Second) }()
	go func() {
		defer bg.Done()
		t := time.NewTicker(10 * time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if err := authSvc.PurgeExpiredSessions(ctx); err != nil {
					log.Warn("purge sessions", "err", err)
				}
			}
		}
	}()

	srv := &http.Server{
		Addr:              cfg.HTTP.Listen,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	watchListen(ctx, log, cfg, tlsStore, func() { modeChanged.Store(true); stop() })
	errCh := make(chan error, 1)
	go func() {
		serve, err := serveFunc(srv, cfg, tlsStore, log)
		if err != nil {
			errCh <- err
			return
		}
		// The listener follows a change of the management address (listen.json).
		errCh <- listenfollow.Run(ctx, log, stateDirOf(cfg), cfg.HTTP.Listen, serve, 0)
	}()

	select {
	case <-ctx.Done():
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			stop()
			bg.Wait()
			return err
		}
	}
	log.Info("shutting down")
	shCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = srv.Shutdown(shCtx)
	bg.Wait()
	runner.Wait()
	if modeChanged.Load() {
		return errModeChange
	}
	return nil
}

// netServices is what EasyOpen5GS listens on, for the network service's
// checks and firewall: the web UI, and the core's listeners from the plan
// in force (or the plan a deployment is applying): the RAN-facing S1-MME,
// NGAP and GTP-U open to any source, everything else local to this host.
func netServices(cfg appconfig.Config, prov **provision.Provisioner) func(ctx context.Context) network.Services {
	return func(ctx context.Context) network.Services {
		out := network.Services{}
		if host, port, err := net.SplitHostPort(currentListen(cfg)); err == nil {
			out.UIListen = net.JoinHostPort(host, port)
			out.Bindings = append(out.Bindings, network.Binding{Address: host, UsedBy: "The EasyOpen5GS web UI", Proto: "tcp", Ports: port, From: network.FromMgmt})
		}
		if p := *prov; p != nil {
			out.Bindings = append(out.Bindings, p.FirewallBindings(ctx)...)
			out.CorePeers = append(out.CorePeers, p.FirewallPeers(ctx)...)
			out.EPDGPeers, out.AAAPeers = p.FirewallEPDG(ctx)
			out.TWAGPeers = p.FirewallTWAG(ctx)
			out.UEPools = append(out.UEPools, p.FirewallUEPools(ctx)...)
		}
		return out
	}
}

// standbyLogs is the standby's logging service: it reads the node's journal
// through the agent for the owner token (queryLogs, listLogFunctions) and
// nothing else. The catalog comes from the static component list, and the
// query paths never touch the database, secrets or audit log (all nil).
func standbyLogs(agent *agentapi.Client, log *slog.Logger) *logs.Service {
	comps := configengine.DefaultComponents()
	return logs.NewService(nil, agent, nil, nil, func() []configengine.Component { return comps }, log)
}

// runStandby serves the standby node's API (see api.StandbyHandler): no
// migrations, no role seeding, no database connection and no background
// writer; only the UI, /healthz, the HA role and status and this node's
// API endpoint record. It returns
// errModeChange when this node becomes active.
func runStandby(ctx context.Context, cfg appconfig.Config, log *slog.Logger, ctl hactl.Control) error {
	log.Info("high availability: this node is not active; serving the standby page only")
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	tlsStore, err := setupTLS(ctx, cfg, log)
	if err != nil {
		return err
	}
	agent := agentapi.NewClient(cfg.Agent.Socket)
	sa := &standbyAuth{cfg: cfg, log: log, agent: agent}
	// The host feed EasyManager PUTs to this node too, served to this node's Prometheus on loopback (job cluster_hosts), so the
	// standby records the cluster hosts as well and keeps their history after a switchover. Only the feed is served here: the
	// MongoDB exporter needs the database, which a standby does not open.
	feed := &observability.HostFeed{}
	if err := observability.ServeMongoMetrics(ctx, observability.MongoMetricsAddr, observability.StandbyMetricsMux(feed)); err != nil {
		log.Warn("host feed listener", "addr", observability.MongoMetricsAddr, "err", err)
	}
	apiSrv := api.NewServer(api.Deps{Config: cfg, Log: log, HA: ctl, Agent: agent, StandbyAuth: sa, StandbyCore: sa.provisioner, TLS: tlsStore, HostFeed: feed, Logs: standbyLogs(agent, log),
		Endpoints: api.NewEndpoints(cfg.HTTP.Listen, tlsStore, ctl, agent), Releases: newReleases(cfg, agent), OSNode: newOSNode(cfg, agent), Diag: newDiag(cfg, agent)})
	handler := apiSrv.StandbyHandler()
	// The owner-token scope's audit entries go to the active node.
	go apiSrv.RunStandbyAuditForwarder(ctx)
	srv := &http.Server{
		Addr:              cfg.HTTP.Listen,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	var changed atomic.Bool
	watchListen(ctx, log, cfg, tlsStore, func() { changed.Store(true); stop() })
	go func() {
		if ctl.Watch(ctx, false) {
			log.Info("this node is now active or no longer in a pair: restarting in normal mode")
			changed.Store(true)
			stop()
		}
	}()
	errCh := make(chan error, 1)
	go func() {
		serve, err := serveFunc(srv, cfg, tlsStore, log)
		if err != nil {
			errCh <- err
			return
		}
		// The listener follows a change of the management address (listen.json).
		errCh <- listenfollow.Run(ctx, log, stateDirOf(cfg), cfg.HTTP.Listen, serve, 0)
	}()
	select {
	case <-ctx.Done():
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	if changed.Load() {
		// A Leave the pair run caused the change: answer it first.
		wCtx, wCancel := context.WithTimeout(context.Background(), 3*time.Minute)
		apiSrv.WaitLeaves(wCtx)
		wCancel()
	}
	shCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shCtx)
	if changed.Load() {
		return errModeChange
	}
	return nil
}

// standbyAuth is the standby's credential check (Leave the pair): it opens
// the read-only replica and the key-encryption key on first use (the
// standby page needs neither) and again after a failure.
type standbyAuth struct {
	cfg   appconfig.Config
	log   *slog.Logger
	agent *agentapi.Client
	mu    sync.Mutex
	check *auth.StandbyCheck
	owner *owner.Service
	db    *sql.DB
	box   *secrets.Box
	prov  *provision.Provisioner
}

func (a *standbyAuth) get(ctx context.Context) (*auth.StandbyCheck, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.check != nil {
		return a.check, nil
	}
	kek, err := secrets.LoadKEK(a.cfg.Secrets.KEKCredential, a.cfg.Secrets.KEKFile)
	if err != nil {
		return nil, fmt.Errorf("load key-encryption key: %w", err)
	}
	box, err := secrets.New(kek)
	clear(kek)
	if err != nil {
		return nil, err
	}
	database, err := db.Open(ctx, a.cfg.Database)
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	a.db, a.box = database, box
	a.check = auth.NewService(database, box, a.cfg.Auth).StandbyCheck()
	a.owner = owner.New(owner.Options{DB: database, Box: box})
	return a.check, nil
}

// OwnerRecord reads the owner record from the replica (nil: no owner).
func (a *standbyAuth) OwnerRecord(ctx context.Context) (*owner.Record, error) {
	if _, err := a.get(ctx); err != nil {
		return nil, err
	}
	a.mu.Lock()
	o := a.owner
	a.mu.Unlock()
	return o.Current(ctx)
}

// OwnerNodes reads both nodes' rows from the replica.
func (a *standbyAuth) OwnerNodes(ctx context.Context) ([]owner.NodePin, error) {
	if _, err := a.get(ctx); err != nil {
		return nil, err
	}
	a.mu.Lock()
	o := a.owner
	a.mu.Unlock()
	return o.Nodes(ctx)
}

func (a *standbyAuth) Verify(ctx context.Context, username, password, code, ip string, perm auth.Permission) (*auth.Principal, error) {
	c, err := a.get(ctx)
	if err != nil {
		return nil, err
	}
	return c.Verify(ctx, username, password, code, ip, perm)
}

func (a *standbyAuth) VerifyToken(ctx context.Context, token, ip string, perm auth.Permission) (*auth.Principal, error) {
	c, err := a.get(ctx)
	if err != nil {
		return nil, err
	}
	return c.VerifyToken(ctx, token, ip, perm)
}

// setupToken guards first-run administrator creation: while no user exists
// a random token is written to <state>/setup-token (mode 0600, readable by
// whoever installed the appliance) and must be presented to the setup
// wizard. It's removed once the first administrator exists.
type setupToken struct {
	mu    sync.Mutex
	token string
	path  string
	log   *slog.Logger
}

func newSetupToken(ctx context.Context, stateDir string, a *auth.Service, log *slog.Logger) (*setupToken, error) {
	st := &setupToken{path: filepath.Join(stateDir, "setup-token"), log: log}
	n, err := a.UserCount(ctx)
	if err != nil {
		return nil, err
	}
	if n > 0 {
		_ = os.Remove(st.path)
		_ = os.Remove(st.hashPath())
		return st, nil
	}
	// A preseeded token (the installer's answers file, setup_token_sha256):
	// only its hash is on the node, and the clear token is the manager's.
	if h, ok := api.ReadSetupTokenHash(st.hashPath()); ok {
		st.token = h
		log.Warn("no administrator exists yet: create one with the preseeded setup token", "hash_file", st.hashPath())
		return st, nil
	}
	if b, err := os.ReadFile(st.path); err == nil && len(b) >= 32 {
		st.token = string(trimNL(b))
	} else {
		raw := make([]byte, 24)
		if _, err := rand.Read(raw); err != nil {
			return nil, err
		}
		st.token = hex.EncodeToString(raw)
		if err := os.MkdirAll(stateDir, 0o750); err != nil {
			return nil, err
		}
		if err := os.WriteFile(st.path, []byte(st.token+"\n"), 0o600); err != nil {
			return nil, fmt.Errorf("write setup token: %w", err)
		}
	}
	log.Warn("no administrator exists yet: open the web UI and enter the setup token", "token_file", st.path)
	return st, nil
}

// hashPath is where a preseeded token's SHA-256 is kept.
func (s *setupToken) hashPath() string { return s.path + ".sha256" }

func trimNL(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r' || b[len(b)-1] == ' ') {
		b = b[:len(b)-1]
	}
	return b
}

func (s *setupToken) get() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.token
}

func (s *setupToken) done() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = ""
	for _, p := range []string{s.path, s.hashPath()} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.log.Warn("remove setup token", "err", err)
		}
	}
}

// setupTLS creates (first start), renews and serves the UI certificate; nil
// when the API serves plain HTTP (development).
func setupTLS(ctx context.Context, cfg appconfig.Config, log *slog.Logger) (*tlsutil.Store, error) {
	var tlsStore *tlsutil.Store
	if !cfg.HTTP.Insecure {
		host, _, _ := net.SplitHostPort(cfg.HTTP.Listen)
		var ips []net.IP
		if ip := net.ParseIP(host); ip != nil && !ip.IsLoopback() && !ip.IsUnspecified() {
			ips = append(ips, ip)
		}
		created, err := tlsutil.EnsureSelfSigned(cfg.HTTP.TLSCert, cfg.HTTP.TLSKey, ips)
		if err != nil {
			return nil, fmt.Errorf("tls: %w", err)
		}
		if tlsStore, err = tlsutil.NewStore(cfg.HTTP.TLSCert, cfg.HTTP.TLSKey); err != nil {
			return nil, fmt.Errorf("tls: %w", err)
		}
		if created {
			// A fresh install: serve a certificate from the appliance CA right
			// away, so trusting the downloadable CA once is enough.
			if _, err := tlsStore.Issue(tlsutil.HostNames(), append(ips, net.IPv4(127, 0, 0, 1))); err != nil {
				log.Warn("issuing the first UI certificate from the appliance CA failed; serving a self-signed one", "err", err)
			} else {
				log.Info("issued the UI certificate from the appliance CA", "cert", cfg.HTTP.TLSCert)
			}
		}
		if renewed, err := tlsStore.RenewIfDue(); err != nil {
			log.Warn("renewing the UI certificate failed", "err", err)
		} else if renewed {
			log.Info("renewed the UI certificate from the appliance CA")
		}
		go func() {
			t := time.NewTicker(24 * time.Hour)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					if renewed, err := tlsStore.RenewIfDue(); err != nil {
						log.Warn("renewing the UI certificate failed", "err", err)
					} else if renewed {
						log.Info("renewed the UI certificate from the appliance CA")
					}
				}
			}
		}()
	}
	return tlsStore, nil
}

// newReleases is the release-push upgrade's API side; the agent starts the
// jobs it queues.
func newReleases(cfg appconfig.Config, agent *agentapi.Client) *relnode.Manager {
	return &relnode.Manager{Env: relenv.New(cfg), Kick: agent.DispatchHostjob}
}

// newOSNode is the OS settings' API side; the agent starts the jobs it queues.
func newOSNode(cfg appconfig.Config, agent *agentapi.Client) *osnode.Manager {
	return &osnode.Manager{Env: relenv.OSNode(cfg), Kick: agent.DispatchHostjob}
}

// newDiag is the diagnostics' API side; the agent starts the jobs it queues. The API reads the
// captures and bundles through its group, so the group id is not needed here.
func newDiag(cfg appconfig.Config, agent *agentapi.Client) *diag.Manager {
	return &diag.Manager{Cfg: relenv.Diag(cfg, -1), Kick: agent.DispatchHostjob}
}

// stateDirOf is the state directory of a configuration.
func stateDirOf(cfg appconfig.Config) string {
	if cfg.StateDir != "" {
		return cfg.StateDir
	}
	return "/var/lib/easyopen5gs"
}

// serveFunc is how one listener is served: plain HTTP in development, else TLS
// with the node's certificate store.
func serveFunc(srv *http.Server, cfg appconfig.Config, tlsStore *tlsutil.Store, log *slog.Logger) (func(net.Listener) error, error) {
	if cfg.HTTP.Insecure {
		log.Warn("serving plain HTTP (http.insecure is set); use only for development")
		return srv.Serve, nil
	}
	if tlsStore == nil {
		return nil, errors.New("tls: no certificate store")
	}
	srv.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: tlsStore.GetCertificate}
	return func(ln net.Listener) error { return srv.ServeTLS(ln, "", "") }, nil
}

// provisioner is the standby's core provisioner over the read-only replica,
// built on first use: it renders the plan in force against the live files
// (GET /config/rendered, /config/overrides) and writes nothing.
func (a *standbyAuth) provisioner(ctx context.Context) (*provision.Provisioner, error) {
	if _, err := a.get(ctx); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.prov != nil {
		return a.prov, nil
	}
	auditLog := audit.New(a.db)
	traced := jobs.Trace(a.agent)
	store := secretstore.New(a.db, a.box)
	hub := ws.NewHub(a.log)
	runner := jobs.NewRunner(a.db, hub, a.log)
	engine := configengine.New(a.db, traced, store, runner, auditLog, hub, a.log, configengine.DefaultComponents())
	var prov *provision.Provisioner
	netSvc := network.NewService(a.db, a.agent, auditLog, netServices(a.cfg, &prov))
	prov = provision.New(provision.Options{DB: a.db, Agent: a.agent, Traced: traced, Secrets: store, Jobs: runner, Audit: auditLog,
		Engine: engine, Network: netSvc, Log: a.log, StateDir: a.cfg.StateDir, Listen: a.cfg.HTTP.Listen})
	engine.SetObserver(prov)
	netSvc.SetSecrets(store)
	a.prov = prov
	return prov, nil
}
