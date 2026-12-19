package iperfsrv

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/iperflog"
)

func TestArgs(t *testing.T) {
	c := Config{RcvTimeoutS: 30, IdleTimeoutS: 600, BitrateMbit: 200, MaxDurationS: 120}
	want := []string{"-s", "-B", "10.45.0.1", "-p", "5202", "--json-stream", "--forceflush", "--rcv-timeout", "30000",
		"--idle-timeout", "600", "--server-bitrate-limit", "200M", "--server-max-duration", "120"}
	if got := c.Args("10.45.0.1", 5202); !slices.Equal(got, want) {
		t.Errorf("args %v", got)
	}
	if got := (Config{}).Args("10.45.0.1", 5201); len(got) != 7 {
		t.Errorf("default args %v", got)
	}
}

func TestCommandRefusesBadArguments(t *testing.T) {
	for _, args := range [][]string{{}, {"-instances", "0", "10.45.0.1"}, {"-base-port", "70000", "10.45.0.1"}, {"not-an-ip"}, {"::1"}} {
		if err := Command(context.Background(), args); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

// A fake iperf3 that prints a recorded test and then waits: the supervisor
// starts one process per address and port, passes the flags, posts the live
// state and the result, and stops on cancel.
func TestSupervisorRunsInstancesAndPostsTests(t *testing.T) {
	dir := t.TempDir()
	fix, err := os.ReadFile("../iperflog/testdata/tcp_download.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), fix, 0o644); err != nil {
		t.Fatal(err)
	}
	argsLog := filepath.Join(dir, "args.log")
	script := "#!/bin/sh\necho \"$@\" >> " + argsLog + "\n" +
		`case "$*" in *"-p 5201 "*) cat ` + filepath.Join(dir, "events.jsonl") + `;; esac` + "\n" +
		"trap 'exit 0' TERM\nsleep 60 &\nwait\n"
	bin := filepath.Join(dir, "iperf3")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var msgs []iperflog.Message
	c := Config{Bin: bin, Addrs: []string{"192.0.2.1"}, BasePort: 5201, Instances: 2, MaxDurationS: 60,
		HasAddr:   func(string) bool { return true },
		Heartbeat: 50 * time.Millisecond,
		Post: func(_ context.Context, m iperflog.Message) (uint64, error) {
			mu.Lock()
			defer mu.Unlock()
			msgs = append(msgs, m)
			return 1, nil
		}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, c) }()
	deadline := time.Now().Add(10 * time.Second)
	var haveEnd bool
	for time.Now().Before(deadline) && !haveEnd {
		time.Sleep(50 * time.Millisecond)
		mu.Lock()
		for _, m := range msgs {
			haveEnd = haveEnd || m.Kind == "end"
		}
		mu.Unlock()
	}
	time.Sleep(200 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("did not stop")
	}
	mu.Lock()
	defer mu.Unlock()
	kinds := map[string]int{}
	var end *iperflog.Report
	states := map[int]string{}
	for _, m := range msgs {
		kinds[m.Kind]++
		if m.Kind == "end" {
			end = m.Report
		}
		if m.Kind == "instance" {
			states[m.Instance.ServerPort] = m.Instance.State
		}
		if m.Kind == "live" && len(m.Running.History) != 0 {
			t.Error("a live message carries the history")
		}
	}
	if !haveEnd || end == nil || end.Direction != iperflog.DirDownload || end.Instance != 1 || end.ServerPort != 5201 || end.ClientIP != "198.51.100.7" {
		t.Fatalf("end %+v (kinds %v)", end, kinds)
	}
	if kinds["live"] < 2 || kinds["instance"] < 4 {
		t.Errorf("kinds %v", kinds)
	}
	if states[5201] != "stopped" || states[5202] != "stopped" {
		t.Errorf("final states %v", states)
	}
	b, _ := os.ReadFile(argsLog)
	for _, want := range []string{"-s -B 192.0.2.1 -p 5201 --json-stream", "-p 5202", "--server-max-duration 60"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("args log lacks %q:\n%s", want, b)
		}
	}
}

func TestWaitsForTheAddress(t *testing.T) {
	var mu sync.Mutex
	var states []string
	has := false
	c := Config{Bin: "/nonexistent/iperf3", Addrs: []string{"192.0.2.1"}, BasePort: 5201, Instances: 1,
		HasAddr: func(string) bool { mu.Lock(); defer mu.Unlock(); return has },
		Post: func(_ context.Context, m iperflog.Message) (uint64, error) {
			mu.Lock()
			defer mu.Unlock()
			if m.Kind == "instance" {
				states = append(states, m.Instance.State)
			}
			return 0, nil
		}}
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	_ = Run(ctx, c)
	mu.Lock()
	defer mu.Unlock()
	if len(states) == 0 || states[0] != "waiting" {
		t.Errorf("states %v", states)
	}
}
