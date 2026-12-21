package cputopo

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

func openFile(p string) (*os.File, error) { return os.Open(p) }

var pciRe = regexp.MustCompile(`^[0-9a-fA-F]{4,8}:[0-9a-fA-F]{2}:[0-9a-fA-F]{2}\.[0-9a-fA-F]$`)

// Interrupts that are not queue interrupts.
var irqSkip = []string{"config", "async", "misc", "control", "ctrl", "event", "mbox"}

func (r Reader) hasDevice(ifname string) bool {
	_, err := os.Stat(r.path("/sys/class/net/" + ifname + "/device"))
	return err == nil
}

// deviceIface returns the device-backed interface for ifname, following
// lower_* links (VLAN, bond, bridge).
func (r Reader) deviceIface(ifname string, depth int) (string, bool) {
	if r.hasDevice(ifname) {
		return ifname, true
	}
	if depth >= 4 {
		return "", false
	}
	ents, err := os.ReadDir(r.path("/sys/class/net/" + ifname))
	if err != nil {
		return "", false
	}
	for _, e := range ents {
		if low, ok := strings.CutPrefix(e.Name(), "lower_"); ok {
			if d, ok := r.deviceIface(low, depth+1); ok {
				return d, true
			}
		}
	}
	return "", false
}

func (r Reader) countQueues(ifname, prefix string) int {
	ents, err := os.ReadDir(r.path("/sys/class/net/" + ifname + "/queues"))
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), prefix) {
			n++
		}
	}
	return n
}

// irqNames maps IRQ number to the name in /proc/interrupts.
func (r Reader) irqNames() (map[int]string, error) {
	b, err := os.ReadFile(r.path("/proc/interrupts"))
	if err != nil {
		return nil, err
	}
	m := map[int]string{}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || !strings.HasSuffix(f[0], ":") {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSuffix(f[0], ":"))
		if err != nil {
			continue
		}
		last := f[len(f)-1]
		// A line with only counters has no name.
		if _, err := strconv.ParseUint(last, 10, 64); err == nil {
			last = ""
		}
		m[n] = last
	}
	return m, nil
}

func (r Reader) irqList(p string) []int {
	v, err := r.readCPUList(p)
	if err != nil || v == nil {
		return []int{}
	}
	return v
}

// NICs lists the device-backed network interfaces with NUMA node, queues and
// queue IRQs.
func (r Reader) NICs() ([]NIC, []string) {
	var problems []string
	nics := []NIC{}
	ents, err := os.ReadDir(r.path("/sys/class/net"))
	if err != nil {
		return nics, []string{"cannot list network interfaces: " + err.Error()}
	}
	names, nameErr := r.irqNames()
	nameErrReported := false
	for _, e := range ents {
		name := e.Name()
		if name == "lo" {
			continue
		}
		dev, ok := r.deviceIface(name, 0)
		if !ok {
			continue
		}
		n := NIC{Name: name, Node: -1, Roles: []string{}, IRQs: []IRQ{},
			RxQueues: r.countQueues(name, "rx-"), TxQueues: r.countQueues(name, "tx-")}
		if dev != name {
			n.Via = dev
		}
		devdir, err := filepath.EvalSymlinks(r.path("/sys/class/net/" + dev + "/device"))
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: cannot resolve its device: %v", name, err))
			nics = append(nics, n)
			continue
		}
		parent := filepath.Dir(devdir)
		switch {
		case pciRe.MatchString(filepath.Base(devdir)):
			n.Device = filepath.Base(devdir)
		case pciRe.MatchString(filepath.Base(parent)):
			n.Device = filepath.Base(parent)
		default:
			n.Device = filepath.Base(devdir)
		}
		if d, err := filepath.EvalSymlinks(filepath.Join(devdir, "driver")); err == nil {
			n.Driver = filepath.Base(d)
		}
		for _, d := range []string{devdir, parent} {
			if b, err := os.ReadFile(filepath.Join(d, "numa_node")); err == nil {
				if v, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
					n.Node = v
				}
				break
			}
		}
		irqDir := filepath.Join(devdir, "msi_irqs")
		ie, err := os.ReadDir(irqDir)
		if err != nil {
			ie, _ = os.ReadDir(filepath.Join(parent, "msi_irqs"))
		}
		for _, x := range ie {
			num, err := strconv.Atoi(x.Name())
			if err != nil {
				continue
			}
			if nameErr != nil && !nameErrReported {
				problems = append(problems, "cannot read /proc/interrupts: "+nameErr.Error())
				nameErrReported = true
			}
			irqName := names[num]
			low := strings.ToLower(irqName)
			skip := false
			for _, s := range irqSkip {
				if strings.Contains(low, s) {
					skip = true
				}
			}
			if skip {
				continue
			}
			n.IRQs = append(n.IRQs, IRQ{
				IRQ: num, Name: irqName,
				Affinity:  r.irqList(fmt.Sprintf("/proc/irq/%d/smp_affinity_list", num)),
				Effective: r.irqList(fmt.Sprintf("/proc/irq/%d/effective_affinity_list", num)),
			})
		}
		sort.Slice(n.IRQs, func(i, j int) bool { return n.IRQs[i].IRQ < n.IRQs[j].IRQ })
		nics = append(nics, n)
	}
	sort.Slice(nics, func(i, j int) bool { return nics[i].Name < nics[j].Name })
	return nics, problems
}
