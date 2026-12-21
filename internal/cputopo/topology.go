package cputopo

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	cpuDirRe  = regexp.MustCompile(`^cpu(\d+)$`)
	nodeDirRe = regexp.MustCompile(`^node(\d+)$`)
)

const (
	cpuSys  = "/sys/devices/system/cpu"
	nodeSys = "/sys/devices/system/node"
)

// readCPUList reads a cpulist file; a missing file is an error.
func (r Reader) readCPUList(p string) ([]int, error) {
	s, err := r.readString(p)
	if err != nil {
		return nil, err
	}
	return ParseCPUList(s)
}

// memKB finds "<key>:" in meminfo-style text and returns its value in bytes.
func memBytes(text, key string) uint64 {
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		for i, w := range f {
			if w == key+":" && i+1 < len(f) {
				v, err := strconv.ParseUint(f[i+1], 10, 64)
				if err != nil {
					return 0
				}
				return v * 1024
			}
		}
	}
	return 0
}

// Topology reads sockets, NUMA nodes, cores and CPUs.
func (r Reader) Topology() (Topology, []string) {
	var problems []string
	t := Topology{
		CPUs: []CPU{}, Sockets: []Socket{}, Nodes: []Node{},
		Online: []int{}, Offline: []int{}, Isolated: []int{}, ThreadsPerCore: 0,
	}

	// Present CPUs.
	present, err := r.readCPUList(cpuSys + "/present")
	if err != nil {
		present = []int{}
		ents, derr := os.ReadDir(r.path(cpuSys))
		for _, e := range ents {
			if m := cpuDirRe.FindStringSubmatch(e.Name()); m != nil {
				n, _ := strconv.Atoi(m[1])
				present = append(present, n)
			}
		}
		sort.Ints(present)
		if derr != nil || len(present) == 0 {
			problems = append(problems, "cannot read the present CPUs: "+err.Error())
		}
	}
	online, err := r.readCPUList(cpuSys + "/online")
	if err != nil {
		online = append([]int{}, present...)
		problems = append(problems, "cannot read the online CPUs (assuming all are online): "+err.Error())
	}
	onlineSet := map[int]bool{}
	for _, c := range online {
		if contains(present, c) {
			onlineSet[c] = true
		}
	}
	online = online[:0]
	for _, c := range present {
		if onlineSet[c] {
			online = append(online, c)
		} else {
			t.Offline = append(t.Offline, c)
		}
	}
	t.Online = online
	if iso, err := r.readCPUList(cpuSys + "/isolated"); err == nil {
		t.Isolated = iso
	} else if !os.IsNotExist(err) {
		problems = append(problems, "cannot read the isolated CPUs: "+err.Error())
	}

	// NUMA nodes.
	nodes, cpuNode, nprob := r.readNodes(online)
	problems = append(problems, nprob...)
	t.Nodes = nodes

	// CPUs.
	badTopo := 0
	cpus := map[int]*CPU{}
	for _, id := range present {
		c := &CPU{ID: id, Online: onlineSet[id], Isolated: contains(t.Isolated, id),
			Socket: -1, CoreID: -1, Node: -1, Siblings: []int{}}
		if n, ok := cpuNode[id]; ok {
			c.Node = n
		} else if n, ok := r.offlineNode(id); ok {
			c.Node = n
		}
		if c.Online {
			dir := fmt.Sprintf("%s/cpu%d/topology/", cpuSys, id)
			pkg, e1 := r.readInt(dir + "physical_package_id")
			core, e2 := r.readInt(dir + "core_id")
			die, e3 := r.readInt(dir + "die_id")
			if e1 != nil || pkg < 0 {
				pkg = 0
				badTopo++
			}
			if e2 != nil || core < 0 {
				core = id
			}
			if e3 != nil || die < 0 {
				die = 0
			}
			c.Socket, c.CoreID, c.Die = pkg, core, die
			sib, err := r.readCPUList(dir + "thread_siblings_list")
			if err != nil || len(sib) == 0 {
				sib = []int{id}
			}
			// Keep the CPU itself, drop anything not online.
			var f []int
			for _, s := range sib {
				if s == id || onlineSet[s] {
					f = append(f, s)
				}
			}
			if !contains(f, id) {
				f = append(f, id)
				sort.Ints(f)
			}
			c.Siblings = f
		}
		cpus[id] = c
		t.CPUs = append(t.CPUs, *c)
	}
	if badTopo > 0 {
		problems = append(problems, fmt.Sprintf("%d online CPU(s) have no topology information (socket 0 assumed)", badTopo))
	}

	// Physical cores: online CPUs with identical sibling lists.
	type coreKey = string
	cores := map[coreKey][]int{}
	var keys []coreKey
	for _, id := range online {
		k := FormatCPUList(cpus[id].Siblings)
		if _, ok := cores[k]; !ok {
			keys = append(keys, k)
		}
		cores[k] = append(cores[k], id)
	}
	type placed struct {
		socket, node int
		core         Core
	}
	var all []placed
	for _, k := range keys {
		ids := cores[k]
		sort.Ints(ids)
		first := cpus[ids[0]]
		if len(ids) > t.ThreadsPerCore {
			t.ThreadsPerCore = len(ids)
		}
		all = append(all, placed{first.Socket, first.Node, Core{CoreID: first.CoreID, CPUs: ids}})
	}
	if len(online) > 0 && t.ThreadsPerCore < 1 {
		t.ThreadsPerCore = 1
	}
	sort.Slice(all, func(i, j int) bool { return all[i].core.CPUs[0] < all[j].core.CPUs[0] })

	socketIdx := map[int]int{}
	for _, p := range all {
		si, ok := socketIdx[p.socket]
		if !ok {
			t.Sockets = append(t.Sockets, Socket{ID: p.socket, Nodes: []SocketNode{}})
			si = len(t.Sockets) - 1
			socketIdx[p.socket] = si
		}
		s := &t.Sockets[si]
		ni := -1
		for i := range s.Nodes {
			if s.Nodes[i].Node == p.node {
				ni = i
			}
		}
		if ni < 0 {
			s.Nodes = append(s.Nodes, SocketNode{Node: p.node, Cores: []Core{}})
			ni = len(s.Nodes) - 1
		}
		s.Nodes[ni].Cores = append(s.Nodes[ni].Cores, p.core)
	}
	sort.Slice(t.Sockets, func(i, j int) bool { return t.Sockets[i].ID < t.Sockets[j].ID })
	for i := range t.Sockets {
		ns := t.Sockets[i].Nodes
		sort.Slice(ns, func(a, b int) bool { return ns[a].Node < ns[b].Node })
	}
	return t, problems
}

// offlineNode finds a cpuN/nodeM entry (a symlink in sysfs).
func (r Reader) offlineNode(cpu int) (int, bool) {
	ents, err := os.ReadDir(r.path(fmt.Sprintf("%s/cpu%d", cpuSys, cpu)))
	if err != nil {
		return 0, false
	}
	for _, e := range ents {
		if m := nodeDirRe.FindStringSubmatch(e.Name()); m != nil {
			n, _ := strconv.Atoi(m[1])
			return n, true
		}
	}
	return 0, false
}

// readNodes reads the NUMA nodes and the CPU -> node map from their cpulists.
func (r Reader) readNodes(online []int) ([]Node, map[int]int, []string) {
	var problems []string
	nodes := []Node{}
	cpuNode := map[int]int{}
	ents, err := os.ReadDir(r.path(nodeSys))
	if err != nil {
		// No NUMA in this kernel: one synthetic node.
		n := Node{ID: 0, CPUs: append([]int{}, online...), Distances: []int{10}}
		if mi, err := r.readString("/proc/meminfo"); err == nil {
			n.MemTotal = memBytes(mi, "MemTotal")
			n.MemFree = memBytes(mi, "MemFree")
		} else {
			problems = append(problems, "cannot read /proc/meminfo: "+err.Error())
		}
		for _, c := range online {
			cpuNode[c] = 0
		}
		if len(n.CPUs) > 0 || n.MemTotal > 0 {
			nodes = append(nodes, n)
		}
		return nodes, cpuNode, problems
	}
	onlineSet := map[int]bool{}
	for _, c := range online {
		onlineSet[c] = true
	}
	for _, e := range ents {
		m := nodeDirRe.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		id, _ := strconv.Atoi(m[1])
		dir := nodeSys + "/" + e.Name()
		n := Node{ID: id, CPUs: []int{}, Distances: []int{}}
		if l, err := r.readCPUList(dir + "/cpulist"); err == nil {
			for _, c := range l {
				if onlineSet[c] {
					n.CPUs = append(n.CPUs, c)
					cpuNode[c] = id
				}
			}
		} else {
			problems = append(problems, fmt.Sprintf("node%d: cannot read cpulist: %v", id, err))
		}
		if mi, err := r.readString(dir + "/meminfo"); err == nil {
			n.MemTotal = memBytes(mi, "MemTotal")
			n.MemFree = memBytes(mi, "MemFree")
		}
		if d, err := r.readString(dir + "/distance"); err == nil {
			for _, f := range strings.Fields(d) {
				if v, err := strconv.Atoi(f); err == nil {
					n.Distances = append(n.Distances, v)
				}
			}
		}
		if len(n.CPUs) > 0 || n.MemTotal > 0 {
			nodes = append(nodes, n)
		}
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })
	return nodes, cpuNode, problems
}
