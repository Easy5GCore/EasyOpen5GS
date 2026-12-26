package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"

	"github.com/Easy5GCore/EasyCore-HA/hostjob"

	"github.com/Easy5GCore/EasyOpen5GS/internal/appconfig"
	"github.com/Easy5GCore/EasyOpen5GS/internal/relenv"
)

// hostjobCmd is "easyopen5gsctl hostjob ...": the root job runner. The
// transient unit of a detached job (release.install) runs "hostjob run ID",
// so the job outlives the restart of the API and the agent it causes.
func hostjobCmd(cfgPath string, args []string) error {
	if os.Geteuid() != 0 {
		return errors.New("hostjob runs as root")
	}
	cfg, err := appconfig.Load(cfgPath)
	if err != nil {
		cfg = appconfig.Defaults() // listener validation errors do not matter here
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if code := hostjob.RunCLI(ctx, relenv.Executor(cfg), args, os.Stdout); code != 0 {
		os.Exit(code)
	}
	return nil
}
