package cputopo

import (
	"fmt"
	"reflect"
	"testing"
)

func TestCPUList(t *testing.T) {
	parse := []struct {
		in   string
		want []int
		bad  bool
	}{
		{"", []int{}, false},
		{"\n", []int{}, false},
		{"5", []int{5}, false},
		{" 0-3,8,10-11\n", []int{0, 1, 2, 3, 8, 10, 11}, false},
		{"3,1,1-2", []int{1, 2, 3}, false},
		{"a", []int{}, true},
		{"4-2", []int{}, true},
	}
	for _, c := range parse {
		got, err := ParseCPUList(c.in)
		if (err != nil) != c.bad || !reflect.DeepEqual(got, c.want) {
			t.Errorf("ParseCPUList(%q) = %v, %v; want %v bad=%v", c.in, got, err, c.want, c.bad)
		}
	}
	format := []struct {
		in   []int
		want string
	}{
		{nil, ""}, {[]int{4}, "4"}, {[]int{0, 1, 2, 3, 8, 10, 11}, "0-3,8,10-11"},
		{[]int{11, 10, 3, 3, 2}, "2-3,10-11"}, {[]int{0, 2}, "0,2"},
	}
	for _, c := range format {
		if got := FormatCPUList(c.in); got != c.want {
			t.Errorf("FormatCPUList(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func seq(a, b int) []int {
	s := []int{}
	for i := a; i <= b; i++ {
		s = append(s, i)
	}
	return s
}

func coreCPUs(cs []Core) [][]int {
	out := [][]int{}
	for _, c := range cs {
		out = append(out, c.CPUs)
	}
	return out
}

func TestTopologyVM16(t *testing.T) {
	f := newTree(t)
	var specs []cpuSpec
	for i := 0; i < 16; i++ {
		specs = append(specs, cpuSpec{id: i, pkg: 0, core: i, die: -1, sib: []int{i}})
	}
	f.cpus("0-15", "0-15", "", specs)
	f.node(0, "0-15", 16368888, 8000000, []int{10})
	f.w("/sys/class/dmi/id/sys_vendor", "QEMU\n")
	f.w("/sys/class/dmi/id/product_name", "Standard PC (Q35 + ICH9, 2009)\n")
	f.w("/proc/cpuinfo", "processor\t: 0\nflags\t\t: fpu vme sse hypervisor lm\n")

	top, problems := f.r().Topology()
	if len(problems) != 0 {
		t.Fatalf("problems: %v", problems)
	}
	if len(top.CPUs) != 16 || top.ThreadsPerCore != 1 || len(top.Sockets) != 1 {
		t.Fatalf("bad topology: %+v", top)
	}
	if len(top.Sockets[0].Nodes) != 1 || len(top.Sockets[0].Nodes[0].Cores) != 16 {
		t.Fatalf("hierarchy: %+v", top.Sockets)
	}
	if got := top.Sockets[0].Nodes[0].Cores[5]; !reflect.DeepEqual(got, Core{CoreID: 5, CPUs: []int{5}}) {
		t.Errorf("core 5 = %+v", got)
	}
	n := top.Nodes[0]
	if len(top.Nodes) != 1 || n.MemTotal != 16368888*1024 || n.MemFree != 8000000*1024 || !reflect.DeepEqual(n.CPUs, seq(0, 15)) {
		t.Errorf("node: %+v", top.Nodes)
	}
	if !reflect.DeepEqual(top.Online, seq(0, 15)) || len(top.Offline) != 0 || len(top.Isolated) != 0 {
		t.Errorf("sets: %v %v %v", top.Online, top.Offline, top.Isolated)
	}
	v := f.r().Virt()
	if !v.VM || v.Kind != "kvm" || v.Vendor != "QEMU" {
		t.Errorf("virt: %+v", v)
	}
}

func TestTopologyXeonEvenOdd(t *testing.T) {
	f := newTree(t)
	var specs []cpuSpec
	for n := 0; n < 40; n++ {
		b := n % 20
		specs = append(specs, cpuSpec{id: n, pkg: n % 2, core: b / 2, die: -1, sib: []int{b, b + 20}})
	}
	f.cpus("0-39", "0-39", "", specs)
	var even, odd []int
	for n := 0; n < 40; n++ {
		if n%2 == 0 {
			even = append(even, n)
		} else {
			odd = append(odd, n)
		}
	}
	f.node(0, FormatCPUList(even), 1000, 500, []int{10, 21})
	f.node(1, FormatCPUList(odd), 1000, 500, []int{21, 10})
	top, problems := f.r().Topology()
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if len(top.Sockets) != 2 || top.ThreadsPerCore != 2 {
		t.Fatalf("sockets=%d tpc=%d", len(top.Sockets), top.ThreadsPerCore)
	}
	for s, sock := range top.Sockets {
		if sock.ID != s || len(sock.Nodes) != 1 || sock.Nodes[0].Node != s {
			t.Fatalf("socket %d: %+v", s, sock)
		}
		cores := sock.Nodes[0].Cores
		if len(cores) != 10 {
			t.Fatalf("socket %d cores = %d", s, len(cores))
		}
		for _, c := range cores {
			if len(c.CPUs) != 2 || c.CPUs[1] != c.CPUs[0]+20 {
				t.Errorf("core %+v", c)
			}
		}
	}
	if got := top.Sockets[0].Nodes[0].Cores[0].CPUs; !reflect.DeepEqual(got, []int{0, 20}) {
		t.Errorf("first core = %v", got)
	}
	if got := top.Sockets[1].Nodes[0].Cores[0].CPUs; !reflect.DeepEqual(got, []int{1, 21}) {
		t.Errorf("socket 1 first core = %v", got)
	}
	if !reflect.DeepEqual(top.Nodes[1].Distances, []int{21, 10}) || top.CPUs[21].Node != 1 || top.CPUs[20].Socket != 0 {
		t.Errorf("nodes/cpus wrong: %+v %+v", top.Nodes[1], top.CPUs[21])
	}
}

func TestTopologyNPS4(t *testing.T) {
	f := newTree(t)
	var specs []cpuSpec
	for n := 0; n < 128; n++ {
		c := n % 64
		specs = append(specs, cpuSpec{id: n, pkg: c / 32, core: c % 32, die: 0, sib: []int{c, c + 64}})
	}
	f.cpus("0-127", "0-127", "", specs)
	for k := 0; k < 8; k++ {
		var cl []int
		for c := 8 * k; c < 8*k+8; c++ {
			cl = append(cl, c, c+64)
		}
		dist := make([]int, 8)
		for i := range dist {
			dist[i] = 32
			if i == k {
				dist[i] = 10
			} else if i/4 == k/4 {
				dist[i] = 12
			}
		}
		f.node(k, FormatCPUList(cl), 1<<20, 1<<19, dist)
	}
	top, problems := f.r().Topology()
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if len(top.Nodes) != 8 || len(top.Sockets) != 2 || top.ThreadsPerCore != 2 {
		t.Fatalf("nodes=%d sockets=%d", len(top.Nodes), len(top.Sockets))
	}
	for s, sock := range top.Sockets {
		if len(sock.Nodes) != 4 {
			t.Fatalf("socket %d has %d nodes", s, len(sock.Nodes))
		}
		for i, sn := range sock.Nodes {
			if sn.Node != 4*s+i || len(sn.Cores) != 8 {
				t.Errorf("socket %d node %+v", s, sn)
			}
			for _, c := range sn.Cores {
				if len(c.CPUs) != 2 {
					t.Errorf("core %+v", c)
				}
			}
		}
	}
	if got := coreCPUs(top.Sockets[1].Nodes[1].Cores)[0]; !reflect.DeepEqual(got, []int{40, 104}) {
		t.Errorf("got %v", got)
	}
	if len(top.Nodes[5].Distances) != 8 {
		t.Errorf("distances %v", top.Nodes[5].Distances)
	}
	if top.Nodes[5].Distances[5] != 10 || top.Nodes[5].Distances[4] != 12 || top.Nodes[5].Distances[0] != 32 {
		t.Errorf("distances %v", top.Nodes[5].Distances)
	}
}

func TestTopologyOneCPUNoNUMA(t *testing.T) {
	f := newTree(t)
	f.cpus("0", "0", "", []cpuSpec{{id: 0, pkg: 0, core: 0, die: -1, sib: []int{0}}})
	f.w("/proc/meminfo", "MemTotal:        2048000 kB\nMemFree:         1000000 kB\n")
	top, problems := f.r().Topology()
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if len(top.Nodes) != 1 || top.Nodes[0].ID != 0 || top.Nodes[0].MemTotal != 2048000*1024 ||
		top.Nodes[0].MemFree != 1000000*1024 || !reflect.DeepEqual(top.Nodes[0].CPUs, []int{0}) {
		t.Errorf("nodes %+v", top.Nodes)
	}
	if top.CPUs[0].Node != 0 || top.ThreadsPerCore != 1 || len(top.Sockets) != 1 {
		t.Errorf("%+v", top)
	}
}

func TestTopologyOffline(t *testing.T) {
	f := newTree(t)
	var specs []cpuSpec
	for i := 0; i < 6; i++ {
		specs = append(specs, cpuSpec{id: i, pkg: 0, core: i / 2, die: -1, sib: []int{i &^ 1, i | 1}})
	}
	f.cpus("0-7", "0-5", "4-5", specs)
	f.mk("/sys/devices/system/cpu/cpu6")
	f.mk("/sys/devices/system/cpu/cpu7")
	f.ln("/sys/devices/system/cpu/cpu6/node0", "../../node/node0")
	f.node(0, "0-5", 1000, 100, []int{10})
	top, problems := f.r().Topology()
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if !reflect.DeepEqual(top.Offline, []int{6, 7}) || !reflect.DeepEqual(top.Online, seq(0, 5)) || !reflect.DeepEqual(top.Isolated, []int{4, 5}) {
		t.Errorf("sets: %v %v %v", top.Online, top.Offline, top.Isolated)
	}
	c6, c7 := top.CPUs[6], top.CPUs[7]
	if c6.Node != 0 || c6.Socket != -1 || c6.CoreID != -1 || c6.Online || c6.Siblings == nil || len(c6.Siblings) != 0 {
		t.Errorf("cpu6 %+v", c6)
	}
	if c7.Node != -1 {
		t.Errorf("cpu7 %+v", c7)
	}
	if !top.CPUs[4].Isolated || top.CPUs[3].Isolated {
		t.Error("isolated flags")
	}
	n := 0
	for _, sn := range top.Sockets[0].Nodes {
		for _, c := range sn.Cores {
			n += len(c.CPUs)
			if contains(c.CPUs, 6) || contains(c.CPUs, 7) {
				t.Errorf("offline CPU in %+v", c)
			}
		}
	}
	if n != 6 || top.ThreadsPerCore != 2 {
		t.Errorf("n=%d tpc=%d", n, top.ThreadsPerCore)
	}
}

func TestTopologyEmptyRoot(t *testing.T) {
	top, problems := newTree(t).r().Topology()
	if len(problems) == 0 {
		t.Error("want problems")
	}
	if top.CPUs == nil || top.Sockets == nil || top.Nodes == nil || top.Online == nil || top.Offline == nil || top.Isolated == nil {
		t.Errorf("nil slices: %+v", top)
	}
	_ = fmt.Sprint(top)
}
