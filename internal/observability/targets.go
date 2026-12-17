package observability

import (
	"encoding/json"
	"net"
	"strconv"

	"github.com/paulmataruso/easyopen5gs/internal/core"
)

// TargetGroup is one entry of a Prometheus file_sd list.
type TargetGroup struct {
	Targets []string          `json:"targets"`
	Labels  map[string]string `json:"labels"`
}

// Open5GSTargets lists the metrics endpoints of the NFs in a plan: every
// listener with role "metrics", labelled with the NF (nf="amf") and its
// systemd unit. The addresses come from the plan (core.Listeners), never
// from a fixed table, so they follow the plan wherever it puts them.
func Open5GSTargets(listeners []core.ListenerBinding) []TargetGroup {
	out := []TargetGroup{}
	for _, l := range listeners {
		if l.Role != "metrics" || l.Address == "" || l.Port == 0 {
			continue
		}
		out = append(out, TargetGroup{
			Targets: []string{net.JoinHostPort(l.Address, strconv.Itoa(l.Port))},
			Labels:  map[string]string{"nf": l.NF, "unit": "open5gs-" + l.NF + "d.service"},
		})
	}
	return out
}

// CoreFiles are the monitoring files a core deployment writes with the
// Open5GS configuration: Prometheus's list of the NF metrics endpoints.
// Prometheus re-reads file_sd lists when they change, so no service is
// restarted. The provisioner adds them to every deployment's files.
func CoreFiles(s core.Site) []core.File {
	b, _ := json.MarshalIndent(Open5GSTargets(core.Listeners(s)), "", "  ")
	return []core.File{{Path: Open5GSTargetsFile, Content: string(b) + "\n", Mode: 0o644, Units: []string{}}}
}
