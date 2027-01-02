// Command easyopen5gs-agent is the small privileged helper for easyopen5gs-api. It
// runs as root, listens on a Unix socket that only the easyopen5gs group can
// open, checks each peer's UID, and performs only allow-listed operations.
package main

import (
	"context"
	"flag"
	"fmt"
	_ "github.com/Easy5GCore/EasyOpen5GS/internal/haprod" // the HA module's product names, before anything reads them
	"os"
	"os/signal"
	"os/user"
	"strconv"
	"syscall"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agent"
	"github.com/Easy5GCore/EasyOpen5GS/internal/appconfig"
	"github.com/Easy5GCore/EasyOpen5GS/internal/backup"
	"github.com/Easy5GCore/EasyOpen5GS/internal/iperfsrv"
	"github.com/Easy5GCore/EasyOpen5GS/internal/logging"
	"github.com/Easy5GCore/EasyOpen5GS/internal/relenv"
	"github.com/Easy5GCore/EasyOpen5GS/internal/speedtest"
	"github.com/Easy5GCore/EasyOpen5GS/internal/version"
)

func main() {
	cfgPath := flag.String("config", "", "configuration file (default /etc/easyopen5gs/easyopen5gs.yaml or $EASYOPEN5GS_CONFIG)")
	serviceUser := flag.String("user", "easyopen5gs", "the user easyopen5gs-api runs as; it and root may connect")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	// Subcommands run by systemd units for the network transaction engine.
	switch flag.Arg(0) {
	case "net-rollback":
		exitOn(agent.NetRollbackCommand(flag.Arg(1)))
		return
	case "net-guard":
		exitOn(agent.NetGuardCommand())
		return
	case "speedtest":
		// The speed-test service (easyopen5gs-speedtest.service): runs as
		// an unprivileged user, apart from the agent's socket and files.
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()
		exitOn(speedtest.Command(ctx, flag.Args()[1:]))
		return
	case "iperf3":
		// The iperf3 servers (easyopen5gs-iperf3.service): a supervisor of
		// iperf3 processes, as an unprivileged user.
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()
		exitOn(iperfsrv.Command(ctx, flag.Args()[1:]))
		return
	case "ha":
		// The high-availability controller (easyopen5gs-ha.service): root,
		// on a node of a pair; exits at once on a single node.
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()
		exitOn(haCommand(ctx, flag.Args()[1:]))
		return
	}
	if *showVersion {
		fmt.Println(version.Version, version.Commit)
		return
	}
	if err := run(*cfgPath, *serviceUser); err != nil {
		fmt.Fprintln(os.Stderr, "easyopen5gs-agent:", err)
		os.Exit(1)
	}
}

func run(cfgPath, serviceUser string) error {
	cfg, err := appconfig.Load(cfgPath)
	if err != nil {
		// The agent only needs the socket path; don't refuse to start over
		// listener settings that concern easyopen5gs-api.
		cfg = appconfig.Defaults()
	}
	log := logging.New(logging.Options{Level: logging.ParseLevel(cfg.Log.Level), JSON: cfg.Log.JSON})
	if os.Geteuid() != 0 {
		log.Warn("not running as root: privileged operations will fail")
	}
	uids := append([]uint32{}, cfg.Agent.AllowedUIDs...)
	gid := -1
	if u, err := user.Lookup(serviceUser); err == nil {
		if n, err := strconv.ParseUint(u.Uid, 10, 32); err == nil {
			uids = append(uids, uint32(n))
		}
		if g, err := strconv.Atoi(u.Gid); err == nil {
			gid = g
		}
	} else {
		log.Warn("service user not found; only root may connect", "user", serviceUser)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log.Info("starting", "version", version.Version, "socket", cfg.Agent.Socket, "allowed_uids", uids)
	srv := agent.New(log, uids)
	agent.HAPairEnv = haPairEnv(cfg, log)
	agent.HAGUIPort = guiPort(cfg.HTTP.Listen)
	// Typed host jobs: the release-push upgrade (release.stage, release.install ...).
	if err := relenv.PrepareDirs(relenv.New(cfg), gid); err != nil {
		log.Warn("host jobs unavailable", "err", err)
	} else {
		if err := relenv.Diag(cfg, gid).PrepareDirs(); err != nil {
			log.Warn("diagnostics output directories", "err", err)
		}
		srv.SetHostjobs(relenv.Executor(cfg))
		srv.SetOSNode(relenv.OSNode(cfg))
	}
	// Full backups and restores (ADR-0032).
	eng := backup.NewEngine(cfg, version.Version, log)
	if err := eng.Init(); err != nil {
		log.Warn("backups unavailable", "dir", eng.Dir, "err", err)
	} else {
		srv.SetBackup(eng)
		go eng.RunSweeper(ctx, time.Minute)
	}
	return srv.Serve(ctx, cfg.Agent.Socket, gid)
}

func exitOn(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "easyopen5gs-agent:", err)
		os.Exit(1)
	}
}
