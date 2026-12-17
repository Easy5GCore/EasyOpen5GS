package agent

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/paulmataruso/easyopen5gs/internal/agentapi"
)

func TestParseSockLine(t *testing.T) {
	tcp := "   0: 0100007F:13C4 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 12345 1 0000000000000000 100 0 0 10 0"
	ino, si, ok := parseSockLine(tcp, "tcp")
	if !ok || ino != 12345 || si.addr != "127.0.0.1" || si.port != 5060 || si.proto != "tcp" {
		t.Fatalf("tcp: %v %+v %v", ino, si, ok)
	}
	est := "   1: 0100007F:13C4 0100007F:9999 01 00000000:00000000 00:00000000 00000000     0        0 777 1 0"
	if _, _, ok := parseSockLine(est, "tcp"); ok {
		t.Fatal("established socket listed")
	}
	udp6 := "   2: 00000000000000000000000001000000:13C4 00000000000000000000000000000000:0000 07 00000000:00000000 00:00000000 00000000     0        0 4242 2 0"
	ino, si, ok = parseSockLine(udp6, "udp")
	if !ok || ino != 4242 || si.addr != "::1" || si.port != 5060 {
		t.Fatalf("udp6: %v %+v %v", ino, si, ok)
	}
}

func TestParseSCTPLine(t *testing.T) {
	ino, sis := parseSCTPLine("ffff8f0b4a0e5000 ffff8f0b45ad6c00 2   10  40   38412     0 28733 10.0.50.104 ")
	if ino != 28733 || len(sis) != 1 || sis[0] != (sockInfo{proto: "sctp", addr: "10.0.50.104", port: 38412}) {
		t.Fatalf("got %d %+v", ino, sis)
	}
	ino, sis = parseSCTPLine("ffff8f0b4a0e5000 ffff8f0b45ad6c00 2   10  40   3868     0 1234 127.0.0.8 127.0.0.9")
	if ino != 1234 || len(sis) != 2 || sis[1].addr != "127.0.0.9" || sis[1].port != 3868 {
		t.Fatalf("multi-homed: got %d %+v", ino, sis)
	}
	if ino, _ := parseSCTPLine(" ENDPT     SOCK   STY SST HBKT LPORT   UID INODE LADDRS"); ino != 0 {
		t.Fatal("header parsed")
	}
}

// TestHostListeners reads a fake /proc: TCP, UDP and listening SCTP
// endpoints are listed with the full program name (the kernel's comm is
// cut to 15 characters); a client SCTP endpoint and an established TCP
// socket are not listeners; a kernel socket has no program.
func TestHostListeners(t *testing.T) {
	root := t.TempDir()
	old := procRoot
	procRoot = root
	t.Cleanup(func() { procRoot = old })
	write := func(name, body string) {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(name, target string) {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
	}
	hdr := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	write("net/tcp", hdr+
		"   0: 00000000:2486 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 101 1 0\n"+ // :9350 exporter
		"   1: 0100007F:13C4 0100007F:9999 01 00000000:00000000 00:00000000 00000000     0        0 102 1 0\n") // established
	write("net/udp", hdr+
		"   0: 00000000:12B5 00000000:0000 07 00000000:00000000 00:00000000 00000000     0        0 0 2 0\n") // kernel :4789
	write("net/sctp/eps", " ENDPT     SOCK   STY SST HBKT LPORT   UID INODE LADDRS\n"+
		"ffff8f0b4a0e5000 ffff8f0b45ad6c00 2   10  40   36412     0 201 192.0.2.10 \n"+
		"ffff8f0b4a0e5000 ffff8f0b45ad6c00 2   10  41   38412     0 202 192.0.2.11 198.51.100.11\n"+
		"ffff8f0b4a0e5000 ffff8f0b45ad6c00 1   1   42   45000     0 203 192.0.2.12 \n") // a client
	write("100/comm", "prometheus-frr-\n")
	write("100/cmdline", "/usr/bin/prometheus-frr-exporter\x00--web.listen-address=:9350\x00")
	link("100/exe", "/usr/bin/prometheus-frr-exporter")
	link("100/fd/3", "socket:[101]")
	link("100/fd/4", "socket:[102]")
	write("200/comm", "open5gs-mmed\n")
	write("200/cmdline", "/usr/lib/easyopen5gs/open5gs/bin/open5gs-mmed\x00-c\x00/etc/open5gs/mme.yaml\x00")
	link("200/fd/7", "socket:[201]")
	link("200/fd/8", "socket:[203]")
	// A worker of the same program sharing the socket: the lower pid names it.
	write("300/comm", "open5gs-amfd\n")
	link("300/fd/9", "socket:[202]")
	write("301/comm", "worker\n")
	link("301/fd/9", "socket:[202]")
	link("301/fd/1", "/dev/null")

	got := hostListeners()
	want := []agentapi.NetListener{
		{Proto: "sctp", Address: "192.0.2.10", Port: 36412, Process: "open5gs-mmed"},
		{Proto: "sctp", Address: "192.0.2.11", Port: 38412, Process: "open5gs-amfd"},
		{Proto: "sctp", Address: "198.51.100.11", Port: 38412, Process: "open5gs-amfd"},
		{Proto: "tcp", Address: "0.0.0.0", Port: 9350, Process: "prometheus-frr-exporter"},
		{Proto: "udp", Address: "0.0.0.0", Port: 4789, Process: ""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestProcName(t *testing.T) {
	root := t.TempDir()
	old := procRoot
	procRoot = root
	t.Cleanup(func() { procRoot = old })
	for pid, c := range map[string]struct{ comm, cmdline, exe, want string }{
		// argv[0] rewritten with spaces: comm is short, kept as is.
		"1": {"sshd", "sshd: /usr/sbin/sshd -D [listener] 0 of 10-100 startups", "/usr/sbin/sshd", "sshd"},
		// argv[0] rewritten; the executable completes the name.
		"2": {"prometheus-mong", "prometheus-mongodb-exporter: worker", "/usr/bin/prometheus-mongodb-exporter", "prometheus-mongodb-exporter"},
		// A script: the interpreter is neither; argv[1] completes it.
		"3": {"easyopen5gs-wat", "/usr/bin/python3\x00/usr/lib/easyopen5gs/easyopen5gs-watchdog-helper", "/usr/bin/python3.12", "easyopen5gs-watchdog-helper"},
		// Nothing starts with comm: comm it is.
		"4": {"abcdefghijklmno", "/bin/other", "/bin/other", "abcdefghijklmno"},
	} {
		if err := os.MkdirAll(filepath.Join(root, pid), 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(root, pid, "comm"), []byte(c.comm+"\n"), 0o644)
		_ = os.WriteFile(filepath.Join(root, pid, "cmdline"), []byte(c.cmdline+"\x00"), 0o644)
		_ = os.Symlink(c.exe, filepath.Join(root, pid, "exe"))
		if got := procName(pid); got != c.want {
			t.Errorf("pid %s: %q, want %q", pid, got, c.want)
		}
	}
	if procName("999") != "" {
		t.Error("a missing process has no name")
	}
}
