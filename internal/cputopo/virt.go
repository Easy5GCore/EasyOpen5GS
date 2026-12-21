package cputopo

import (
	"bufio"
	"strings"
)

// Virt detects whether this host is a virtual machine, from DMI, the
// hypervisor type and the CPU "hypervisor" flag.
func (r Reader) Virt() Virt {
	v := Virt{}
	v.Vendor, _ = r.readString("/sys/class/dmi/id/sys_vendor")
	v.Product, _ = r.readString("/sys/class/dmi/id/product_name")
	hyp, _ := r.readString("/sys/hypervisor/type")
	vendor, product := strings.ToLower(v.Vendor), strings.ToLower(v.Product)
	both := vendor + " " + product
	has := func(subs ...string) bool {
		for _, s := range subs {
			if strings.Contains(both, s) {
				return true
			}
		}
		return false
	}
	switch {
	case has("qemu", "kvm"):
		v.Kind = "kvm"
	case has("vmware"):
		v.Kind = "vmware"
	case strings.Contains(vendor, "microsoft") && strings.Contains(product, "virtual machine"):
		v.Kind = "microsoft"
	case has("innotek", "virtualbox"):
		v.Kind = "oracle"
	case has("xen") || strings.EqualFold(hyp, "xen"):
		v.Kind = "xen"
	case has("amazon ec2"):
		v.Kind = "amazon"
	case has("google"):
		v.Kind = "google"
	case has("parallels"):
		v.Kind = "parallels"
	case has("bochs"):
		v.Kind = "bochs"
	}
	v.VM = v.Kind != "" || r.hypervisorFlag()
	return v
}

func (r Reader) hypervisorFlag() bool {
	f, err := openFile(r.path("/proc/cpuinfo"))
	if err != nil {
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "flags") {
			continue
		}
		if i := strings.IndexByte(line, ':'); i >= 0 {
			for _, w := range strings.Fields(line[i+1:]) {
				if w == "hypervisor" {
					return true
				}
			}
		}
		return false
	}
	return false
}
