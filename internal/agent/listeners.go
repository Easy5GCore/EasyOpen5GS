package agent

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/paulmataruso/easyopen5gs/internal/agentapi"
)

// handleListeners answers POST /v1/listeners: the TCP sockets in LISTEN
// state, the bound UDP sockets and the listening SCTP endpoints of each named unit's
// processes. A unit's processes are the members of its cgroup; their
// sockets are matched by inode against /proc/net/{tcp,tcp6,udp,udp6} and
// /proc/net/sctp/eps. Read-only.
func (s *Server) handleListeners(w http.ResponseWriter, r *http.Request) {
	var req agentapi.UnitsRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	if len(req.Units) > 64 {
		writeErr(w, http.StatusBadRequest, "invalid", fmt.Errorf("at most 64 units"))
		return
	}
	socks := readSockets()
	out := agentapi.ListenersResponse{Units: []agentapi.UnitListeners{}}
	for _, u := range req.Units {
		if !unitAllowed(u) {
			writeErr(w, http.StatusForbidden, "forbidden", fmt.Errorf("unit %q is not allowed", u))
			return
		}
		out.Units = append(out.Units, agentapi.UnitListeners{Unit: u, Listeners: unitListeners(u, socks)})
	}
	writeJSON(w, out)
}

// sockInfo is a listening socket found in /proc/net.
type sockInfo struct {
	proto string
	addr  string
	port  uint16
}

// unitListeners lists the sockets owned by the processes of a unit, sorted
// and without duplicates.
func unitListeners(unit string, socks map[uint64][]sockInfo) []agentapi.Listener {
	out := []agentapi.Listener{}
	base := "/sys/fs/cgroup/system.slice/" + unit
	procs, _ := filepath.Glob(base + "/cgroup.procs")
	sub, _ := filepath.Glob(base + "/*/cgroup.procs")
	seenPID := map[string]bool{}
	seen := map[agentapi.Listener]bool{}
	for _, f := range append(procs, sub...) {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, pid := range strings.Fields(string(b)) {
			if seenPID[pid] {
				continue
			}
			seenPID[pid] = true
			for _, ino := range socketInodes(pid) {
				for _, si := range socks[ino] {
					li := agentapi.Listener{Proto: si.proto, Addr: si.addr, Port: si.port}
					if !seen[li] {
						seen[li] = true
						out = append(out, li)
					}
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Proto != out[j].Proto {
			return out[i].Proto < out[j].Proto
		}
		if out[i].Port != out[j].Port {
			return out[i].Port < out[j].Port
		}
		return out[i].Addr < out[j].Addr
	})
	return out
}

// procRoot is where procfs is mounted (a directory tree in tests).
var procRoot = "/proc"

// socketInodes lists the inodes of the sockets a process has open.
func socketInodes(pid string) []uint64 {
	dir := filepath.Join(procRoot, pid, "fd")
	fds, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []uint64
	for _, fd := range fds {
		l, err := os.Readlink(filepath.Join(dir, fd.Name()))
		if err != nil || !strings.HasPrefix(l, "socket:[") {
			continue
		}
		if ino, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(l, "socket:["), "]"), 10, 64); err == nil {
			out = append(out, ino)
		}
	}
	return out
}

// hostListeners lists every listening socket of the host for the firewall
// exposure audit: TCP in LISTEN, bound UDP and listening SCTP endpoints
// (S1-MME, NGAP, Diameter over SCTP), each with the program that owns it
// (empty for a kernel socket). One entry per protocol, address and port.
func hostListeners() []agentapi.NetListener {
	socks := readSockets()
	owner := map[uint64]string{}
	ents, _ := os.ReadDir(procRoot)
	var pids []int
	for _, e := range ents {
		if pid, err := strconv.Atoi(e.Name()); err == nil && e.IsDir() {
			pids = append(pids, pid)
		}
	}
	sort.Ints(pids) // a parent before its workers
	for _, pid := range pids {
		var name string
		for _, ino := range socketInodes(strconv.Itoa(pid)) {
			if _, ok := socks[ino]; !ok || ino == 0 || owner[ino] != "" {
				continue
			}
			if name == "" {
				name = procName(strconv.Itoa(pid))
			}
			owner[ino] = name
		}
	}
	out := []agentapi.NetListener{}
	seen := map[agentapi.NetListener]bool{}
	for ino, sis := range socks {
		for _, si := range sis {
			l := agentapi.NetListener{Proto: si.proto, Address: si.addr, Port: int(si.port)}
			if seen[l] {
				continue
			}
			seen[l] = true
			l.Process = owner[ino]
			out = append(out, l)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Proto != b.Proto {
			return a.Proto < b.Proto
		}
		if a.Port != b.Port {
			return a.Port < b.Port
		}
		return a.Address < b.Address
	})
	return out
}

// procName is a process's program name. The kernel cuts comm to 15
// characters ("prometheus-frr-"), so a name that long is completed from
// argv[0], the executable or argv[1] (a script run by an interpreter),
// whichever starts with it; a shorter comm is the whole name.
func procName(pid string) string {
	b, err := os.ReadFile(filepath.Join(procRoot, pid, "comm"))
	if err != nil {
		return ""
	}
	comm := strings.TrimSpace(string(b))
	if len(comm) < 15 {
		return comm
	}
	var args []string
	if c, err := os.ReadFile(filepath.Join(procRoot, pid, "cmdline")); err == nil {
		args = strings.Split(strings.TrimRight(string(c), "\x00"), "\x00")
	}
	var cands []string
	if len(args) > 0 {
		cands = append(cands, args[0])
	}
	if exe, err := os.Readlink(filepath.Join(procRoot, pid, "exe")); err == nil {
		cands = append(cands, strings.TrimSuffix(exe, " (deleted)"))
	}
	if len(args) > 1 {
		cands = append(cands, args[1])
	}
	for _, c := range cands {
		// A process may rewrite argv[0] ("sshd: /usr/sbin/sshd -D").
		c, _, _ = strings.Cut(c, " ")
		if n := strings.TrimSuffix(filepath.Base(c), ":"); strings.HasPrefix(n, comm) {
			return n
		}
	}
	return comm
}

// readSockets reads the listening TCP, bound UDP and listening SCTP
// endpoint sockets, by inode (an SCTP endpoint may be bound to several
// addresses; kernel sockets have inode 0).
func readSockets() map[uint64][]sockInfo {
	m := map[uint64][]sockInfo{}
	for _, f := range []struct{ file, proto string }{
		{"net/tcp", "tcp"}, {"net/tcp6", "tcp"}, {"net/udp", "udp"}, {"net/udp6", "udp"},
	} {
		b, err := os.ReadFile(filepath.Join(procRoot, f.file))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n")[1:] {
			if ino, si, ok := parseSockLine(line, f.proto); ok {
				m[ino] = append(m[ino], si)
			}
		}
	}
	// SCTP (S1-MME, NGAP, Diameter): only present once the sctp module is
	// loaded, which a listening NF does.
	if b, err := os.ReadFile(filepath.Join(procRoot, "net/sctp/eps")); err == nil {
		for _, line := range strings.Split(string(b), "\n")[1:] {
			ino, sis := parseSCTPLine(line)
			m[ino] = append(m[ino], sis...)
		}
	}
	return m
}

// parseSCTPLine parses one line of /proc/net/sctp/eps:
// ENDPT SOCK STY SST HBKT LPORT UID INODE LADDRS... Only listening
// endpoints (SST 10): a client's endpoint is not a listener.
func parseSCTPLine(line string) (uint64, []sockInfo) {
	f := strings.Fields(line)
	if len(f) < 9 || f[3] != "10" {
		return 0, nil
	}
	port, err := strconv.ParseUint(f[5], 10, 16)
	if err != nil {
		return 0, nil
	}
	ino, err := strconv.ParseUint(f[7], 10, 64)
	if err != nil {
		return 0, nil
	}
	var out []sockInfo
	for _, a := range f[8:] {
		ip := net.ParseIP(strings.Trim(a, "[]*"))
		if ip == nil {
			continue
		}
		addr := ip.String()
		if v4 := ip.To4(); v4 != nil {
			addr = v4.String()
		}
		out = append(out, sockInfo{proto: "sctp", addr: addr, port: uint16(port)})
	}
	return ino, out
}

// parseSockLine parses one line of /proc/net/{tcp,udp}[6]: TCP lines only
// when LISTEN (0A); UDP lines when bound (07, the unconnected state).
func parseSockLine(line, proto string) (uint64, sockInfo, bool) {
	f := strings.Fields(line)
	if len(f) < 10 {
		return 0, sockInfo{}, false
	}
	state := f[3]
	if (proto == "tcp" && state != "0A") || (proto == "udp" && state != "07") {
		return 0, sockInfo{}, false
	}
	host, portHex, ok := strings.Cut(f[1], ":")
	if !ok {
		return 0, sockInfo{}, false
	}
	port, err := strconv.ParseUint(portHex, 16, 16)
	if err != nil {
		return 0, sockInfo{}, false
	}
	ino, err := strconv.ParseUint(f[9], 10, 64)
	if err != nil {
		return 0, sockInfo{}, false
	}
	addr := procAddr(host)
	if addr == "" {
		return 0, sockInfo{}, false
	}
	return ino, sockInfo{proto: proto, addr: addr, port: uint16(port)}, true
}

// procAddr decodes a /proc/net address: 8 hex digits (IPv4, host byte
// order) or 32 (IPv6, four host-order words).
func procAddr(h string) string {
	b := make([]byte, len(h)/2)
	for i := range b {
		v, err := strconv.ParseUint(h[2*i:2*i+2], 16, 8)
		if err != nil {
			return ""
		}
		b[i] = byte(v)
	}
	switch len(b) {
	case 4:
		return net.IPv4(b[3], b[2], b[1], b[0]).String()
	case 16:
		ip := make(net.IP, 16)
		for w := 0; w < 4; w++ {
			for k := 0; k < 4; k++ {
				ip[4*w+k] = b[4*w+3-k]
			}
		}
		return ip.String()
	}
	return ""
}
