package hapair

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/ha"
)

// PrintStatus pretty-prints a controller status. stale: it came from an
// old status file (the controller does not answer).
func PrintStatus(w io.Writer, st ha.Status, stale bool, now time.Time) {
	p := func(format string, args ...any) { fmt.Fprintf(w, format+"\n", args...) }
	ago := func(t time.Time) string {
		if t.IsZero() {
			return "never"
		}
		return now.Sub(t).Round(100*time.Millisecond).String() + " ago"
	}
	yes := func(b bool) string {
		if b {
			return "yes"
		}
		return "no"
	}
	if stale {
		p("WARNING: the controller does not answer; this is its last published status (%s)", ago(st.Updated))
	}
	role := strings.ToUpper(string(st.Role))
	if st.Maintenance {
		role += " (maintenance mode: roles frozen)"
	}
	p("Node %s: %s, term %d", st.Node, role, st.Term)
	if st.Unseeded {
		p("  databases:   not seeded by the active node yet (this node cannot take over)")
	}
	if st.Detail != "" {
		p("  doing:       %s", st.Detail)
	}
	if st.FenceError != "" {
		p("  fencing:     %s", st.FenceError)
	}
	h := "OK"
	if !st.Health.OK {
		h = "NOT OK: " + st.Health.Detail
	}
	p("  health:      %s", h)
	if len(st.Health.Failing) > 0 {
		p("  failing:     %s", strings.Join(st.Health.Failing, ", "))
	}
	p("  OSPF:        Full with DR/BDR %s; peer's floating stubs gone %s", yes(st.OSPF.Full), yes(st.OSPF.PeerStubsGone))
	p("  data:        MariaDB %s; MongoDB optime %s", orNone(st.Position.MariaDB), timeOrNone(st.Position.Mongo))
	t := st.LastTransition
	if !t.At.IsZero() {
		from := string(t.From)
		if from == "" {
			from = "-"
		}
		p("  last change: %s -> %s %s: %s", from, t.To, ago(t.At), t.Reason)
	}
	pv := st.Peer
	p("Peer %s (%s): %s, term %d", pv.Node, pv.Management, strings.ToUpper(orNone(string(pv.Role))), pv.Term)
	p("  heard:       pair link %s; management %s", ago(pv.SeenLink), ago(pv.SeenMgmt))
	switch {
	case pv.BadMAC:
		p("  heartbeats:  FAIL AUTHENTICATION (the pair keys differ)")
	case pv.Lost:
		p("  heartbeats:  LOST on both paths")
	}
	if pv.Unseeded {
		p("  databases:   not seeded yet (this node seeds them)")
	}
	if pv.VMState != "" {
		p("  VM:          %s", pv.VMState)
	}
	ph := "OK"
	if !pv.Health.OK {
		ph = "NOT OK: " + pv.Health.Detail
	}
	p("  health:      %s; OSPF Full %s", ph, yes(pv.OSPF.Full))
	p("  data:        MariaDB %s; MongoDB optime %s", orNone(pv.Position.MariaDB), timeOrNone(pv.Position.Mongo))
	p("Updated %s", ago(st.Updated))
}

func orNone(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func timeOrNone(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.UTC().Format(time.RFC3339)
}
