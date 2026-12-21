package cputopo

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestNICs(t *testing.T) {
	f := newTree(t)
	// virtio NIC: numa_node and msi_irqs only on the PCI parent.
	pci := "/sys/devices/pci0000:00/0000:00:13.0"
	f.w(pci+"/numa_node", "-1\n")
	f.w(pci+"/msi_irqs/45", "")
	f.w(pci+"/msi_irqs/46", "")
	f.w(pci+"/msi_irqs/47", "")
	f.w(pci+"/msi_irqs/48", "")
	f.mk(pci + "/virtio3/net/ens3")
	f.mk("/sys/bus/virtio/drivers/virtio_net")
	f.ln(pci+"/virtio3/driver", "../../../../bus/virtio/drivers/virtio_net")
	f.mk("/sys/class/net/ens3/queues/rx-0")
	f.mk("/sys/class/net/ens3/queues/rx-1")
	f.mk("/sys/class/net/ens3/queues/tx-0")
	f.mk("/sys/class/net/ens3/queues/tx-1")
	f.ln("/sys/class/net/ens3/device", "../../../devices/pci0000:00/0000:00:13.0/virtio3")
	f.w("/proc/interrupts", `            CPU0       CPU1
  45:          1          0  PCI-MSIX-0000:00:13.0   0-edge      virtio3-config
  46:     123271          0  PCI-MSIX-0000:00:13.0   1-edge      virtio3-input.0
  47:          5        100  PCI-MSIX-0000:00:13.0   2-edge      virtio3-output.0
  48:          0          0  PCI-MSIX-0000:00:13.0   3-edge      virtio3-input.1
NMI:          0          0   Non-maskable interrupts
`)
	f.w("/proc/irq/46/smp_affinity_list", "0-1\n")
	f.w("/proc/irq/46/effective_affinity_list", "1\n")
	f.w("/proc/irq/47/smp_affinity_list", "2\n")

	// PCI NIC with numa_node 1 and a VLAN over it.
	p2 := "/sys/devices/pci0000:80/0000:81:00.0"
	f.w(p2+"/numa_node", "1\n")
	f.w(p2+"/msi_irqs/100", "")
	f.mk("/sys/bus/pci/drivers/ixgbe")
	f.ln(p2+"/driver", "../../../bus/pci/drivers/ixgbe")
	f.mk("/sys/class/net/ens1f0/queues/rx-0")
	f.mk("/sys/class/net/ens1f0/queues/tx-0")
	f.ln("/sys/class/net/ens1f0/device", "../../../devices/pci0000:80/0000:81:00.0")
	f.mk("/sys/class/net/ens1f0.253/queues/rx-0")
	f.ln("/sys/class/net/ens1f0.253/lower_ens1f0", "../ens1f0")
	// Left out.
	f.mk("/sys/class/net/dummy-bgp")
	f.mk("/sys/class/net/ogstun")
	f.mk("/sys/class/net/lo")
	f.w("/proc/interrupts", `            CPU0       CPU1
  45:          1          0  PCI-MSIX-0000:00:13.0   0-edge      virtio3-config
  46:     123271          0  PCI-MSIX-0000:00:13.0   1-edge      virtio3-input.0
  47:          5        100  PCI-MSIX-0000:00:13.0   2-edge      virtio3-output.0
  48:          0          0  PCI-MSIX-0000:00:13.0   3-edge      virtio3-input.1
 100:          9          0  PCI-MSIX-0000:81:00.0   0-edge      ens1f0-TxRx-0
`)

	nics, problems := f.r().NICs()
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	var names []string
	for _, n := range nics {
		names = append(names, n.Name)
	}
	if !reflect.DeepEqual(names, []string{"ens1f0", "ens1f0.253", "ens3"}) {
		t.Fatalf("names = %v", names)
	}
	by := map[string]NIC{}
	for _, n := range nics {
		by[n.Name] = n
	}
	v := by["ens3"]
	if v.Device != "0000:00:13.0" || v.Driver != "virtio_net" || v.Node != -1 || v.RxQueues != 2 || v.TxQueues != 2 || v.Via != "" {
		t.Errorf("ens3 = %+v", v)
	}
	if len(v.IRQs) != 3 || v.IRQs[0].IRQ != 46 || v.IRQs[0].Name != "virtio3-input.0" ||
		!reflect.DeepEqual(v.IRQs[0].Affinity, []int{0, 1}) || !reflect.DeepEqual(v.IRQs[0].Effective, []int{1}) {
		t.Errorf("ens3 irqs = %+v", v.IRQs)
	}
	if v.IRQs[1].Effective == nil || len(v.IRQs[1].Effective) != 0 {
		t.Errorf("effective should be empty non-nil: %+v", v.IRQs[1])
	}
	p := by["ens1f0"]
	if p.Node != 1 || p.Driver != "ixgbe" || p.Device != "0000:81:00.0" || len(p.IRQs) != 1 || p.Roles == nil {
		t.Errorf("ens1f0 = %+v", p)
	}
	vl := by["ens1f0.253"]
	if vl.Via != "ens1f0" || vl.Node != 1 || vl.Device != "0000:81:00.0" || len(vl.IRQs) != 1 {
		t.Errorf("vlan = %+v", vl)
	}
}

func addProc(f *tree, pid, tid int, comm, allowed string, last int) {
	d := fmt.Sprintf("/proc/%d/task/%d/", pid, tid)
	f.w(d+"comm", comm+"\n")
	if tid == pid {
		f.w(fmt.Sprintf("/proc/%d/comm", pid), comm+"\n")
	}
	f.w(d+"status", fmt.Sprintf("Name:\t%s\nCpus_allowed:\tff\nCpus_allowed_list:\t%s\n", comm, allowed))
	fields := make([]string, 50)
	for i := range fields {
		fields[i] = "0"
	}
	fields[0] = "S"
	fields[36] = fmt.Sprint(last)
	f.w(d+"stat", fmt.Sprintf("%d (%s) %s\n", tid, "we (ird) name", strings.Join(fields, " ")))
}

func TestThreads(t *testing.T) {
	f := newTree(t)
	addProc(f, 100, 100, "open5gs-upfd", "0-1", 0)
	for i := 0; i < 4; i++ {
		addProc(f, 100, 101+i, fmt.Sprintf("glbx-fwd-%d", i), fmt.Sprint(2+i), 2+i)
	}
	addProc(f, 100, 110, "timer-thread", "0-1", 1)
	addProc(f, 200, 200, "open5gs-sgwud", "0-3", 3)
	addProc(f, 200, 201, "glbx-relay-0", "2", 2)
	addProc(f, 200, 202, "glbx-relay-1", "3", 3)
	addProc(f, 300, 300, "open5gs-amfd", "0-7", 5)
	addProc(f, 400, 400, "mongod", "0-7", 6)
	addProc(f, 400, 401, "conn1", "0-7", 6)
	addProc(f, 400, 402, "conn2", "0-7", 6)
	addProc(f, 500, 500, "sshd", "0", 0)
	f.w("/proc/self/comm", "x\n")
	nfs := map[string]string{"open5gs-upfd": "upf", "open5gs-sgwud": "sgwu", "open5gs-amfd": "amf", "mongod": "mongod"}
	th, problems := f.r().Threads(nfs)
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	var got []string
	for _, x := range th {
		got = append(got, fmt.Sprintf("%s/%s/%d/%d/%s", x.Role, x.NF, x.Worker, x.TID, x.Name))
	}
	want := []string{
		"upf-main/upf/-1/100/open5gs-upfd",
		"upf-worker/upf/0/101/glbx-fwd-0",
		"upf-worker/upf/1/102/glbx-fwd-1",
		"upf-worker/upf/2/103/glbx-fwd-2",
		"upf-worker/upf/3/104/glbx-fwd-3",
		"sgwu-main/sgwu/-1/200/open5gs-sgwud",
		"sgwu-worker/sgwu/0/201/glbx-relay-0",
		"sgwu-worker/sgwu/1/202/glbx-relay-1",
		"control/amf/-1/300/open5gs-amfd",
		"database/mongod/-1/400/mongod",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !reflect.DeepEqual(th[0].Allowed, []int{0, 1}) || th[0].Threads != 1 {
		t.Errorf("upf main %+v", th[0])
	}
	if th[3].LastCPU != 4 || !reflect.DeepEqual(th[3].Allowed, []int{4}) {
		t.Errorf("worker 2 %+v", th[3])
	}
	if th[8].LastCPU != 5 {
		t.Errorf("amf last cpu = %d (comm with parentheses)", th[8].LastCPU)
	}
	if th[9].Threads != 3 || th[9].PID != 400 {
		t.Errorf("mongod %+v", th[9])
	}
}

func TestVirt(t *testing.T) {
	cases := []struct {
		name, vendor, product, hyp, cpuinfo string
		vm                                  bool
		kind                                string
	}{
		{"bare metal", "Dell Inc.", "PowerEdge R730", "", "flags : fpu vme sse\n", false, ""},
		{"kvm", "QEMU", "Standard PC", "", "flags : fpu hypervisor\n", true, "kvm"},
		{"vmware", "VMware, Inc.", "VMware7,1", "", "", true, "vmware"},
		{"hyperv", "Microsoft Corporation", "Virtual Machine", "", "", true, "microsoft"},
		{"vbox", "innotek GmbH", "VirtualBox", "", "", true, "oracle"},
		{"xen", "", "", "xen", "", true, "xen"},
		{"amazon", "Amazon EC2", "m5.large", "", "", true, "amazon"},
		{"google", "Google", "Google Compute Engine", "", "", true, "google"},
		{"flag only", "Acme", "Cloud", "", "flags : hypervisor\n", true, ""},
		{"unknown", "", "", "", "", false, ""},
	}
	for _, c := range cases {
		f := newTree(t)
		if c.vendor != "" {
			f.w("/sys/class/dmi/id/sys_vendor", c.vendor+"\n")
			f.w("/sys/class/dmi/id/product_name", c.product+"\n")
		}
		if c.hyp != "" {
			f.w("/sys/hypervisor/type", c.hyp+"\n")
		}
		if c.cpuinfo != "" {
			f.w("/proc/cpuinfo", c.cpuinfo)
		}
		v := f.r().Virt()
		if v.VM != c.vm || v.Kind != c.kind {
			t.Errorf("%s: %+v", c.name, v)
		}
	}
}

func statFile(vals ...[2]int) string { // {busy user, idle} per cpu
	var sb strings.Builder
	sb.WriteString("cpu  0 0 0 0 0 0 0 0 0 0\n")
	for i, v := range vals {
		fmt.Fprintf(&sb, "cpu%d %d 0 0 %d 0 0 0 0 0 0\n", i, v[0], v[1])
	}
	sb.WriteString("intr 1\n")
	return sb.String()
}

func TestCPUTimes(t *testing.T) {
	f := newTree(t)
	f.w("/proc/stat", "cpu  1 1 1 1 1 1 1 1 1 1\ncpu3 10 2 3 100 20 1 2 4 50 60\n")
	got, err := f.r().CPUTimes()
	if err != nil {
		t.Fatal(err)
	}
	// Total = 10+2+3+100+20+1+2+4 = 142; Busy = 142-100-20 = 22.
	if len(got) != 1 || got[3] != (Times{Busy: 22, Total: 142}) {
		t.Errorf("%v", got)
	}
	if _, err := newTree(t).r().CPUTimes(); err == nil {
		t.Error("want error")
	}
}

func TestSampler(t *testing.T) {
	f := newTree(t)
	r := f.r()
	f.w("/proc/stat", statFile([2]int{100, 900}, [2]int{0, 1000}))
	clock := time.Unix(1000, 0)
	now := func() time.Time { return clock }
	sleeps := 0
	sleep := func(_ context.Context, d time.Duration) error {
		sleeps++
		if d != 250*time.Millisecond {
			t.Errorf("sleep %v", d)
		}
		f.w("/proc/stat", statFile([2]int{150, 950}, [2]int{0, 1050}))
		clock = clock.Add(d)
		return nil
	}
	var s Sampler
	u, err := s.Usage(context.Background(), r, now, sleep)
	if err != nil || sleeps != 1 {
		t.Fatalf("err=%v sleeps=%d", err, sleeps)
	}
	if want := []CPUUsage{{0, 50}, {1, 0}}; !reflect.DeepEqual(u, want) {
		t.Errorf("first = %v", u)
	}
	// 5 s later: reads once, no sleep.
	clock = clock.Add(5 * time.Second)
	f.w("/proc/stat", statFile([2]int{200, 1050}, [2]int{50, 1050}))
	u, err = s.Usage(context.Background(), r, now, sleep)
	if err != nil || sleeps != 1 {
		t.Fatalf("err=%v sleeps=%d", err, sleeps)
	}
	if want := []CPUUsage{{0, 33.3}, {1, 100}}; !reflect.DeepEqual(u, want) {
		t.Errorf("second = %v", u)
	}
	// 100 ms later: cached.
	clock = clock.Add(100 * time.Millisecond)
	f.w("/proc/stat", statFile([2]int{999, 1050}, [2]int{50, 9999}))
	u2, err := s.Usage(context.Background(), r, now, sleep)
	if err != nil || !reflect.DeepEqual(u2, u) {
		t.Errorf("third = %v, %v", u2, err)
	}
	// Stale (over 30 s): sleeps again.
	clock = clock.Add(31 * time.Second)
	if _, err := s.Usage(context.Background(), r, now, sleep); err != nil || sleeps != 2 {
		t.Errorf("stale: err=%v sleeps=%d", err, sleeps)
	}
}

func TestReadEmptyJSON(t *testing.T) {
	snap := Read(context.Background(), newTree(t).r(), &Sampler{}, map[string]string{})
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "null") {
		t.Errorf("null in %s", b)
	}
	if len(snap.Problems) == 0 {
		t.Error("want problems")
	}
}
