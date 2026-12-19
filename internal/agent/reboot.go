package agent

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/osupdate"
)

// rebootUnit is the transient unit the operator's reboot runs as. Its name is
// also the guard against a second request while one is pending.
const rebootUnit = "easyopen5gs-reboot"

// rebootDelay is how long after the request the host goes down: long enough
// for the API to audit and answer first.
const rebootDelay = 5

// rebootCommand is the only command the reboot endpoint runs, pinned by a test:
// systemd-run starts a transient timer that, five seconds on, runs
// /usr/bin/systemctl reboot as root. Nothing from the request is placed in it.
var rebootCommand = []string{
	"systemd-run",
	"--unit=" + rebootUnit,
	"--description=EasyOpen5GS operator reboot",
	"--on-active=5s",
	"/usr/bin/systemctl", "reboot",
}

// rebooter schedules the reboot; run, rebootRequired and now are replaced in tests.
type rebooter struct {
	run            func(ctx context.Context, name string, args ...string) (string, error)
	rebootRequired func() bool
	now            func() time.Time
}

func newRebooter() rebooter {
	return rebooter{
		run: run,
		rebootRequired: func() bool {
			_, err := os.Stat(osupdate.RebootRequiredPath)
			return err == nil
		},
		now: time.Now,
	}
}

// pending reports whether the transient reboot timer is already waiting.
func (r rebooter) pending(ctx context.Context) bool {
	out, _ := r.run(ctx, "systemctl", "is-active", rebootUnit+".timer")
	return strings.TrimSpace(out) == "active"
}

// schedule starts the reboot timer unless one is already pending.
func (r rebooter) schedule(ctx context.Context) (agentapi.RebootResult, error) {
	res := agentapi.RebootResult{RebootRequired: r.rebootRequired(), ScheduledAt: r.now().UTC(), DelaySeconds: rebootDelay}
	if r.pending(ctx) {
		res.AlreadyPending = true
		return res, nil
	}
	if _, err := r.run(ctx, rebootCommand[0], rebootCommand[1:]...); err != nil {
		// Two requests racing: the loser finds the unit already there.
		if r.pending(ctx) {
			res.AlreadyPending = true
			return res, nil
		}
		return res, err
	}
	return res, nil
}

func (s *Server) handleReboot(w http.ResponseWriter, r *http.Request) {
	var req agentapi.RebootRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	res, err := newRebooter().schedule(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed", err)
		return
	}
	s.log.Warn("agent: host reboot scheduled", "already_pending", res.AlreadyPending, "reason", req.Reason)
	writeJSON(w, res)
}
