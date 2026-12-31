package cputopo

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ecg-* are the fork's worker thread names; glbx-* are the names of builds
// from before the identifier rename, still seen on a node until it restarts.
var (
	fwdRe   = regexp.MustCompile(`^(?:ecg|glbx)-fwd-(\d+)$`)
	relayRe = regexp.MustCompile(`^(?:ecg|glbx)-relay-(\d+)$`)
)

var roleOrder = map[string]int{
	RoleUPFMain: 0, RoleUPFWorker: 1, RoleSGWUMain: 2, RoleSGWUWorker: 3,
	RoleControl: 4, RoleDatabase: 5,
}

// allowedList reads Cpus_allowed_list from a status file.
func (r Reader) allowedList(p string) []int {
	b, err := os.ReadFile(r.path(p))
	if err != nil {
		return []int{}
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "Cpus_allowed_list:"); ok {
			l, err := ParseCPUList(v)
			if err != nil {
				return []int{}
			}
			return l
		}
	}
	return []int{}
}

// lastCPU reads field 39 (processor) of a stat file; -1 when unavailable.
func (r Reader) lastCPU(p string) int {
	b, err := os.ReadFile(r.path(p))
	if err != nil {
		return -1
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return -1
	}
	f := strings.Fields(s[i+1:])
	if len(f) <= 36 {
		return -1
	}
	v, err := strconv.Atoi(f[36])
	if err != nil {
		return -1
	}
	return v
}

// Threads finds the processes whose comm is a key of nfs and reports the
// UPF's and SGW-U's threads and one entry for every other process.
func (r Reader) Threads(nfs map[string]string) ([]Thread, []string) {
	out := []Thread{}
	ents, err := os.ReadDir(r.path("/proc"))
	if err != nil {
		return out, []string{"cannot list /proc: " + err.Error()}
	}
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		comm, err := r.readString(fmt.Sprintf("/proc/%d/comm", pid))
		if err != nil {
			continue
		}
		nf, ok := nfs[comm]
		if !ok {
			continue
		}
		taskDir := fmt.Sprintf("/proc/%d/task", pid)
		tasks, terr := os.ReadDir(r.path(taskDir))
		switch nf {
		case "upf", "sgwu":
			if terr != nil {
				continue
			}
			mainRole, workerRole, re := RoleUPFMain, RoleUPFWorker, fwdRe
			if nf == "sgwu" {
				mainRole, workerRole, re = RoleSGWUMain, RoleSGWUWorker, relayRe
			}
			for _, t := range tasks {
				tid, err := strconv.Atoi(t.Name())
				if err != nil {
					continue
				}
				tdir := fmt.Sprintf("%s/%d", taskDir, tid)
				name, err := r.readString(tdir + "/comm")
				if err != nil {
					continue
				}
				th := Thread{NF: nf, PID: pid, TID: tid, Name: name, Worker: -1, Threads: 1}
				if tid == pid {
					th.Role = mainRole
				} else if m := re.FindStringSubmatch(name); m != nil {
					th.Role = workerRole
					th.Worker, _ = strconv.Atoi(m[1])
				} else {
					continue
				}
				th.Allowed = r.allowedList(tdir + "/status")
				th.LastCPU = r.lastCPU(tdir + "/stat")
				out = append(out, th)
			}
		default:
			th := Thread{Role: RoleControl, NF: nf, PID: pid, TID: pid, Name: comm, Worker: -1, Threads: 1}
			if nf == "mongod" {
				th.Role = RoleDatabase
			}
			if terr == nil && len(tasks) > 0 {
				th.Threads = len(tasks)
			}
			mainDir := fmt.Sprintf("%s/%d", taskDir, pid)
			if _, err := os.Stat(r.path(mainDir)); err != nil {
				mainDir = fmt.Sprintf("/proc/%d", pid)
			}
			th.Allowed = r.allowedList(mainDir + "/status")
			th.LastCPU = r.lastCPU(mainDir + "/stat")
			out = append(out, th)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if ra, rb := roleOrder[a.Role], roleOrder[b.Role]; ra != rb {
			return ra < rb
		}
		if a.NF != b.NF {
			return a.NF < b.NF
		}
		if a.Worker != b.Worker {
			return a.Worker < b.Worker
		}
		return a.TID < b.TID
	})
	return out, nil
}
