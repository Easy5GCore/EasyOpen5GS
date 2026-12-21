package cputopo

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type tree struct {
	t    *testing.T
	root string
}

func newTree(t *testing.T) *tree { return &tree{t: t, root: t.TempDir()} }

func (f *tree) r() Reader { return Reader{Root: f.root} }

func (f *tree) mk(dir string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Join(f.root, dir), 0o755); err != nil {
		f.t.Fatal(err)
	}
}

func (f *tree) w(path, content string) {
	f.t.Helper()
	f.mk(filepath.Dir(path))
	if err := os.WriteFile(filepath.Join(f.root, path), []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// ln creates a symlink at path whose (relative) target is resolved from the
// link's own directory, as in sysfs.
func (f *tree) ln(path, target string) {
	f.t.Helper()
	f.mk(filepath.Dir(path))
	if err := os.Symlink(target, filepath.Join(f.root, path)); err != nil {
		f.t.Fatal(err)
	}
}

type cpuSpec struct {
	id, pkg, core, die int
	sib                []int
}

func (f *tree) cpus(present, online, isolated string, specs []cpuSpec) {
	f.w("/sys/devices/system/cpu/present", present+"\n")
	f.w("/sys/devices/system/cpu/online", online+"\n")
	f.w("/sys/devices/system/cpu/isolated", isolated+"\n")
	for _, s := range specs {
		d := fmt.Sprintf("/sys/devices/system/cpu/cpu%d/topology/", s.id)
		f.w(d+"physical_package_id", fmt.Sprintf("%d\n", s.pkg))
		f.w(d+"core_id", fmt.Sprintf("%d\n", s.core))
		f.w(d+"thread_siblings_list", FormatCPUList(s.sib)+"\n")
		if s.die >= 0 {
			f.w(d+"die_id", fmt.Sprintf("%d\n", s.die))
		}
	}
}

func (f *tree) node(id int, cpulist string, totalKB, freeKB int, dist []int) {
	d := fmt.Sprintf("/sys/devices/system/node/node%d/", id)
	f.w(d+"cpulist", cpulist+"\n")
	f.w(d+"meminfo", fmt.Sprintf("Node %d MemTotal:       %d kB\nNode %d MemFree:        %d kB\nNode %d MemUsed: 5 kB\n", id, totalKB, id, freeKB, id))
	var ds []string
	for _, x := range dist {
		ds = append(ds, fmt.Sprint(x))
	}
	f.w(d+"distance", strings.Join(ds, " ")+"\n")
}
