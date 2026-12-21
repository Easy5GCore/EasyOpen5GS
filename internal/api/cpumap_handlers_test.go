package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/cputopo"
)

// cpuTree writes a 4-CPU host without NUMA nodes (node 0 is synthesised)
// running a UPF with two pinned workers and an AMF.
func cpuTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	w := func(p, s string) {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w("sys/devices/system/cpu/present", "0-3\n")
	w("sys/devices/system/cpu/online", "0-3\n")
	w("sys/devices/system/cpu/isolated", "\n")
	for c := range 4 {
		d := filepath.Join("sys/devices/system/cpu", "cpu"+string(rune('0'+c)), "topology")
		w(filepath.Join(d, "physical_package_id"), "0\n")
		w(filepath.Join(d, "core_id"), string(rune('0'+c))+"\n")
		w(filepath.Join(d, "thread_siblings_list"), string(rune('0'+c))+"\n")
	}
	w("proc/meminfo", "MemTotal:        8000000 kB\nMemFree:         4000000 kB\n")
	w("proc/stat", "cpu  1 1 1 1 1 0 0 0 0 0\ncpu0 10 0 10 80 0 0 0 0 0 0\ncpu1 10 0 10 80 0 0 0 0 0 0\ncpu2 10 0 10 80 0 0 0 0 0 0\ncpu3 10 0 10 80 0 0 0 0 0 0\n")
	stat := func(cpu string) string { // processor is field 39
		s := "1 (x) S"
		for i := 4; i <= 38; i++ {
			s += " 0"
		}
		return s + " " + cpu + " 0 0\n"
	}
	w("proc/100/comm", "open5gs-upfd\n")
	for tid, name := range map[string]string{"100": "open5gs-upfd", "101": "glbx-fwd-0", "102": "glbx-fwd-1"} {
		d := filepath.Join("proc/100/task", tid)
		w(filepath.Join(d, "comm"), name+"\n")
		cpus := map[string]string{"100": "0-3", "101": "2", "102": "3"}[tid]
		w(filepath.Join(d, "status"), "Name:\t"+name+"\nCpus_allowed_list:\t"+cpus+"\n")
		w(filepath.Join(d, "stat"), stat(map[string]string{"100": "1", "101": "2", "102": "3"}[tid]))
	}
	w("proc/200/comm", "open5gs-amfd\n")
	w("proc/200/task/200/comm", "open5gs-amfd\n")
	w("proc/200/task/200/status", "Cpus_allowed_list:\t0-1\n")
	w("proc/200/task/200/stat", stat("0"))
	return root
}

func cpuAPI(t *testing.T, perms ...auth.Permission) humatest.TestAPI {
	t.Helper()
	_, api := humatest.New(t)
	p := &auth.Principal{UserID: 1, Username: "pat", Permissions: map[auth.Permission]bool{}}
	for _, x := range perms {
		p.Permissions[x] = true
	}
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) { next(huma.WithValue(ctx, principalKey, p)) })
	s := &Server{api: api, d: Deps{Log: slog.New(slog.DiscardHandler)}}
	s.registerCPUMap()
	return api
}

func TestSystemCPU(t *testing.T) {
	old := cpuReader
	cpuReader = cputopo.Reader{Root: cpuTree(t)}
	defer func() { cpuReader = old }()

	if r := cpuAPI(t, auth.PermConfigRead).Get("/system/cpu"); r.Code != http.StatusForbidden {
		t.Fatalf("without system.read: %d", r.Code)
	}
	r := cpuAPI(t, auth.PermSystemRead).Get("/system/cpu")
	if r.Code != http.StatusOK {
		t.Fatalf("get: %d %s", r.Code, r.Body.String())
	}
	var v CPUMapView
	if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Topology.Online) != 4 || len(v.Topology.Nodes) != 1 || v.Topology.Nodes[0].MemTotal != 8000000*1024 {
		t.Errorf("topology: %+v", v.Topology)
	}
	if !slices.Equal(v.ReservedCPUs, []int{0, 1}) || !slices.Equal(v.ControlPinned, []int{0, 1}) || v.Interfaces.Plan != "none" {
		t.Errorf("reserved %v, control pinned %v, interfaces %+v", v.ReservedCPUs, v.ControlPinned, v.Interfaces)
	}
	var workers []int
	for _, th := range v.Threads {
		if th.Role == cputopo.RoleUPFWorker {
			workers = append(workers, th.LastCPU)
		}
	}
	if !slices.Equal(workers, []int{2, 3}) || len(v.Usage) != 4 {
		t.Errorf("workers on %v, usage %v", workers, v.Usage)
	}
	if v.NICs == nil || v.Problems == nil {
		t.Error("empty lists must be [] in JSON")
	}
}
