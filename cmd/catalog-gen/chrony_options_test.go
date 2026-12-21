package main

import (
	"strings"
	"testing"
)

// The structured options of a chrony directive: options with their value
// placeholder and default, a refclock driver's own options nested under
// it, and "{blank}" lines returning to the right level.
func TestChronyOptions(t *testing.T) {
	body := strings.Split(`There are two drivers:
+
*PPS*:::
Driver for the kernel PPS API.
+
*clear*::::
Use clear events instead.
+
{blank}:::
Examples:
+
----
refclock PPS /dev/pps0
----
+
*SHM*:::
Shared memory.
+
*perm*=_mode_::::
The permissions. The default value is 0600 (read-write access for owner only).
+
{blank}::
The directive supports the following options:
+
*poll* _poll_:::
Timestamps are averaged. The default is 4 (16 seconds).
*pps*:::
Treat as PPS.`, "\n")
	got := chronyOptions(body)
	if len(got) != 4 {
		t.Fatalf("got %d options: %+v", len(got), got)
	}
	pps, shm, poll, flag := got[0], got[1], got[2], got[3]
	if pps.Name != "PPS" || len(pps.Sub) != 1 || pps.Sub[0].Name != "clear" || !strings.Contains(pps.Description, "Examples") {
		t.Errorf("PPS: %+v", pps)
	}
	if shm.Name != "SHM" || len(shm.Sub) != 1 || shm.Sub[0].Name != "perm" || shm.Sub[0].Arg != "=mode" {
		t.Errorf("SHM: %+v", shm)
	}
	if strings.Contains(shm.Description, "following options") {
		t.Errorf("SHM took the directive's own text: %q", shm.Description)
	}
	if poll.Name != "poll" || poll.Arg != "poll" || poll.DefaultText != "4 (16 seconds)" {
		t.Errorf("poll: %+v", poll)
	}
	if flag.Name != "pps" || flag.Arg != "" || flag.Description != "Treat as PPS." {
		t.Errorf("pps: %+v", flag)
	}
}

// Items listed together share the text after the last of them.
func TestChronyOptionsShareText(t *testing.T) {
	got := chronyOptions(strings.Split("*ipv4*:::\n*ipv6*:::\nThese options force IPv4 or IPv6.\n\n{blank}:::\n", "\n"))
	if len(got) != 2 || got[0].Description != "These options force IPv4 or IPv6." || got[1].Description != got[0].Description {
		t.Fatalf("%+v", got)
	}
}
