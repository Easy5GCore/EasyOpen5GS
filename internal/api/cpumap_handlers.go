package api

// GET /system/cpu: the System page's CPU & NUMA view. This host's sockets,
// NUMA nodes, physical cores and logical CPUs, its data NICs (NUMA node,
// queues, queue IRQs and their affinity), where the UPF's and SGW-U's
// threads and the rest of the core run, and per-CPU utilisation, read from
// the local /sys and /proc only (internal/cputopo). Read-only: the user
// plane's pinning is changed through the core plan (upf/sgwu cpu_affinity),
// control-plane pinning and IRQ affinity are shown only.

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/cputopo"
	"github.com/Easy5GCore/EasyOpen5GS/internal/provision"
)

// cpuReader reads the local OS ("/"); tests point it at a fake tree.
var cpuReader = cputopo.Reader{Root: "/"}

// cpuSampler keeps the previous /proc/stat sample for the utilisation.
var cpuSampler cputopo.Sampler

// coreProcesses maps the process names of the Open5GS functions and
// MongoDB to their function.
func coreProcesses() map[string]string {
	m := map[string]string{"mongod": "mongod"}
	for _, nf := range append(core.AllNFs(), "sepp") {
		m["open5gs-"+nf+"d"] = nf
	}
	return m
}

// CPUMapView is GET /system/cpu.
type CPUMapView struct {
	cputopo.Snapshot
	Interfaces    provision.DataPlaneIfs `json:"interfaces" doc:"The interfaces the core plan carries the user plane on"`
	ReservedCPUs  []int                  `json:"reserved_cpus" doc:"The CPUs kept free for the control plane and the rest of the host: every thread of the first physical cores, counted from CPU 0's. The CPU suggestion leaves them out"`
	ControlPinned []int                  `json:"control_pinned" doc:"The CPUs the control-plane functions and MongoDB are restricted to, when any of them is; empty: they may run on any CPU"`
}

// cpuSnapshot reads the host and the plan's interfaces.
func (s *Server) cpuSnapshot(ctx context.Context) (cputopo.Snapshot, provision.DataPlaneIfs) {
	snap := cputopo.Read(ctx, cpuReader, &cpuSampler, coreProcesses())
	ifs := provision.DataPlaneIfs{Plan: "none"}
	if s.d.Core != nil {
		if got, err := s.d.Core.DataPlaneInterfaces(ctx); err == nil {
			ifs = got
		} else {
			snap.Problems = append(snap.Problems, "the core plan's interfaces: "+err.Error())
		}
	}
	provision.AnnotateNICs(snap.NICs, ifs)
	return snap, ifs
}

func (s *Server) registerCPUMap() {
	huma.Register(s.api, huma.Operation{OperationID: "getSystemCPU", Method: http.MethodGet, Path: "/system/cpu",
		Summary: "This host's CPU and NUMA topology, its data NICs and where the user plane runs", Tags: []string{"system"},
		Description: "Read from the local /sys and /proc only, never from a hypervisor: inside a VM this is the topology the " +
			"hypervisor presents. topology: sockets (physical_package_id), NUMA nodes, physical cores (core_id, " +
			"thread_siblings) and logical CPUs, online, offline and isolated CPUs, memory per node. nics: each device-backed " +
			"interface's NUMA node (-1: unknown), queues and queue IRQs with their smp_affinity_list, and the roles the core " +
			"plan gives it (s1u, n3, n6). threads: the UPF's and SGW-U's main threads and workers (glbx-fwd-N, glbx-relay-N) " +
			"with the CPUs each may run on and the one it last ran on, then the other Open5GS functions (control) and " +
			"MongoDB (database). usage: per-CPU utilisation from /proc/stat over the last sample. Pinning is changed in the " +
			"core plan (upf.cpu_affinity, sgwu.cpu_affinity); control-plane pinning and IRQ affinity are shown only."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body CPUMapView }, error) {
			if _, err := require(ctx, auth.PermSystemRead); err != nil {
				return nil, err
			}
			snap, ifs := s.cpuSnapshot(ctx)
			f := provision.CPUFactsFrom(snap, ifs)
			out := CPUMapView{Snapshot: snap, Interfaces: ifs, ReservedCPUs: provision.ReservedFor(&f, len(snap.Topology.Online)),
				ControlPinned: f.ControlPinned}
			return &struct{ Body CPUMapView }{Body: out}, nil
		})
}
