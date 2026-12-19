package agent

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The reboot command is pinned: anything else is a change to what the agent,
// which runs as root, is allowed to run on an operator's request.
func TestRebootCommandPinned(t *testing.T) {
	want := []string{"systemd-run", "--unit=easyopen5gs-reboot", "--description=EasyOpen5GS operator reboot",
		"--on-active=5s", "/usr/bin/systemctl", "reboot"}
	if !reflect.DeepEqual(rebootCommand, want) {
		t.Fatalf("reboot command changed: %q", rebootCommand)
	}
	if rebootDelay != 5 {
		t.Fatalf("delay %d does not match --on-active=5s", rebootDelay)
	}
}

type fakeRun struct {
	calls   [][]string
	active  bool
	runErr  error
	raceErr bool
}

func (f *fakeRun) run(_ context.Context, name string, args ...string) (string, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	if name == "systemctl" {
		if f.active {
			return "active\n", nil
		}
		return "inactive\n", errors.New("exit 3")
	}
	if f.raceErr {
		f.active = true
	}
	return "", f.runErr
}

func (f *fakeRun) rebooter(required bool) rebooter {
	return rebooter{run: f.run, rebootRequired: func() bool { return required },
		now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }}
}

func scheduled(f *fakeRun) int {
	n := 0
	for _, c := range f.calls {
		if c[0] == "systemd-run" {
			n++
			if !reflect.DeepEqual(c, rebootCommand) {
				return -100
			}
		}
	}
	return n
}

func TestRebootSchedulesOnce(t *testing.T) {
	f := &fakeRun{}
	res, err := f.rebooter(true).schedule(context.Background())
	if err != nil || res.AlreadyPending || !res.RebootRequired || res.DelaySeconds != 5 || scheduled(f) != 1 {
		t.Fatalf("%+v %v %v", res, err, f.calls)
	}
	// A second request while the timer waits schedules nothing.
	f = &fakeRun{active: true}
	res, err = f.rebooter(false).schedule(context.Background())
	if err != nil || !res.AlreadyPending || scheduled(f) != 0 {
		t.Fatalf("%+v %v %v", res, err, f.calls)
	}
}

func TestRebootRaceAndFailure(t *testing.T) {
	f := &fakeRun{runErr: errors.New("already exists"), raceErr: true}
	res, err := f.rebooter(false).schedule(context.Background())
	if err != nil || !res.AlreadyPending {
		t.Fatalf("race: %+v %v", res, err)
	}
	f = &fakeRun{runErr: errors.New("boom")}
	if _, err := f.rebooter(false).schedule(context.Background()); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("failure: %v", err)
	}
}
