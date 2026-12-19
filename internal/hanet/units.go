package hanet

import (
	"path"
	"slices"
	"strings"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hanode"
)

// TargetPath is the unit file of the active target.
const TargetPath = "/etc/systemd/system/" + hanode.ActiveTarget

// DropInName is the file name of the HA drop-in every HA-managed unit gets.
const DropInName = "20-easyopen5gs-ha.conf"

const header = "# Managed by EasyOpen5GS. Edits here are overwritten: use the web UI.\n"

// TargetUnit is the active target: it exists to start and stop together the
// services that run only on the active node. The units are linked into its
// .wants directory (not into multi-user.target), and the condition keeps the
// target, and so everything it pulls in, from starting on a node that is not
// active.
func TargetUnit() string {
	return header + `[Unit]
Description=EasyOpen5GS HA: the services of the active node
Documentation=https://github.com/Easy5GCore/EasyOpen5GS
# The controller creates this marker when the node becomes active and removes
# it when it stops being so; it lives under /run, so a booted node is never
# active.
ConditionPathExists=` + hanode.ActiveMarker + `
`
}

// DropIn is the drop-in of one HA-managed unit: it is part of the active
// target (stopped and restarted with it) and refuses to start without the
// active marker, whoever asks (a restart=always loop, an administrator, a
// reboot).
func DropIn(unit string) string {
	var b strings.Builder
	b.WriteString(header)
	b.WriteString("[Unit]\nPartOf=" + hanode.ActiveTarget + "\nConditionPathExists=" + hanode.ActiveMarker + "\n")
	if after, ok := afterUPF(unit); ok {
		// The speed test and the iperf3 server bind the UE pools' gateway
		// addresses, which the UPF creates: start them after it.
		b.WriteString("After=" + after + "\n")
	}
	return b.String()
}

// afterUPF is the ordering of the services on the UE pools' gateways.
func afterUPF(unit string) (string, bool) {
	if unit == core.SpeedTestUnit || unit == core.IPerfUnit {
		return core.Unit("upf"), true
	}
	return "", false
}

// DropInPath is where a unit's HA drop-in lives.
func DropInPath(unit string) string {
	return "/etc/systemd/system/" + unit + ".d/" + DropInName
}

// Managed are the units of a plan that run only on the active node: the
// NFs, BIND (it serves the floating DNS address), the speed test and the
// iperf3 server. MongoDB, the NAT loader and the readiness gates run on both
// nodes, and so do FRR and the agent.
func Managed(enable []string) []string {
	var out []string
	for _, u := range enable {
		if strings.HasPrefix(u, "open5gs-") || u == core.DNSUnit || u == core.SpeedTestUnit || u == core.IPerfUnit {
			if !slices.Contains(out, u) {
				out = append(out, u)
			}
		}
	}
	return out
}

// UnitFiles are the unit files of an HA node for the given enabled units:
// the active target and one drop-in per managed unit.
func UnitFiles(enable []string) []core.File {
	files := []core.File{{Path: TargetPath, Content: TargetUnit(), Mode: 0o644, Units: []string{}}}
	for _, u := range Managed(enable) {
		files = append(files, core.File{Path: DropInPath(u), Content: DropIn(u), Mode: 0o644, Units: []string{}})
	}
	return files
}

// IsManaged reports whether a unit carries the HA drop-in at root's file
// system (root is "" on a host): it is then enabled through the active target
// instead of multi-user.target.
func IsManaged(root, unit string) bool {
	return exists(path.Join(root, DropInPath(unit)))
}
