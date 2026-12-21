package provision

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

// metricsAddedNFs got their metrics server after the first release of it.
var metricsAddedNFs = []string{"sgwc", "nrf", "scp", "ausf", "udm", "udr", "nssf", "bsf"}

var metricsOctet = map[string]int{"sgwc": 2, "nrf": 9, "scp": 10, "ausf": 11, "udm": 12, "udr": 13, "nssf": 15, "bsf": 16}

func nfRendered(nf string) string {
	return "logger:\n  file:\n    path: /var/log/open5gs/" + nf + ".log\n" + nf + ":\n  sbi:\n    server:\n      - address: 192.0.2.10\n        port: 7777\n"
}

func nfMetricsBlock(nf string) string {
	return "  metrics:\n    server:\n      - address: 127.0.9." + strconv.Itoa(metricsOctet[nf]) + "\n        port: 9090\n"
}

// An upgrade to a version that renders an NF's metrics block changes nothing
// on its own; at the next deployment the block is merged into the live file
// with the hand edits kept.
func TestUpgradeAddsMetricsBlocksKeepingHandEdits(t *testing.T) {
	for _, nf := range metricsAddedNFs {
		path := "/etc/open5gs/" + nf + ".yaml"
		old := nfRendered(nf)
		block := nfMetricsBlock(nf)
		next := old + block
		live := strings.Replace(old, "    path: /var/log/open5gs/"+nf+".log\n", "    path: /var/log/open5gs/"+nf+".log\n    level: debug\n", 1)
		p := &Provisioner{engine: baseEngine{bases: map[string]string{path: old}}}
		f := core.File{Path: path, Content: next}
		o, err := p.mergeEdits(context.Background(), &f, live, true, false, time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC), "")
		if err != nil {
			t.Fatalf("%s: %v", nf, err)
		}
		if o.status != EditsMerged {
			t.Fatalf("%s: status %q, notes %v, conflicts %v", nf, o.status, o.notes, o.conflicts)
		}
		if !strings.Contains(f.Content, "level: debug\n") || !strings.HasSuffix(f.Content, block) {
			t.Errorf("%s: merged file:\n%s", nf, f.Content)
		}
	}
}
