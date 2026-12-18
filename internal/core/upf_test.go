package core

import (
	"strings"
	"testing"
)

func TestValidateUPF(t *testing.T) {
	h := HostFacts{CPUs: 8}
	for _, c := range []struct {
		name  string
		upf   UPF
		field string // "" no error
		warn  bool
	}{
		{"socket default", UPF{}, "", false},
		{"native defaults", UPF{Backend: "native"}, "", false},
		{"native pinned", UPF{Backend: "native", Workers: 4, CPUAffinity: []int{4, 5, 6, 7}}, "", false},
		{"bad backend", UPF{Backend: "dpdk"}, "upf.backend", false},
		{"too many workers", UPF{Backend: "native", Workers: 33}, "upf.workers", false},
		{"cpu missing on host", UPF{Backend: "native", CPUAffinity: []int{8}}, "upf.cpu_affinity", false},
		{"cpu twice", UPF{Backend: "native", CPUAffinity: []int{2, 2}}, "upf.cpu_affinity", false},
		{"count mismatch", UPF{Backend: "native", Workers: 2, CPUAffinity: []int{1, 2, 3}}, "upf.cpu_affinity", false},
		{"bad steering", UPF{Backend: "native", N6Steering: "random"}, "upf.n6_steering", false},
		{"bad batch", UPF{Backend: "native", ReceiveBatch: 64}, "upf.receive_batch", false},
		{"kernel steering warns", UPF{Backend: "native", N6Steering: "kernel"}, "", true},
		{"all cpus pinned warns", UPF{Backend: "native", CPUAffinity: []int{0, 1, 2, 3, 4, 5, 6, 7}}, "", true},
		{"socket ignores native fields", UPF{Backend: "socket", Workers: 99, CPUAffinity: []int{99}}, "", false},
	} {
		s, _ := siteL3Both()
		s.UPF = c.upf
		var errField string
		warned := false
		for _, p := range Validate(s, h) {
			if !strings.HasPrefix(p.Field, "upf.") {
				continue
			}
			if p.Severity == SeverityError && errField == "" {
				errField = p.Field
			}
			if p.Severity == SeverityWarning {
				warned = true
			}
		}
		if errField != c.field || warned != c.warn {
			t.Errorf("%s: error field %q warned %v; want %q %v", c.name, errField, warned, c.field, c.warn)
		}
	}
}

func TestRenderUPFBackend(t *testing.T) {
	s, _ := siteL3Both()
	find := func(files []File, path string) string {
		for _, f := range files {
			if f.Path == path {
				return f.Content
			}
		}
		t.Fatalf("%s not rendered", path)
		return ""
	}
	files, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	if c := find(files, "/etc/open5gs/upf.yaml"); strings.Contains(c, "performance:") {
		t.Errorf("socket backend renders a performance block:\n%s", c)
	}
	if c := find(files, NetdevPath); strings.Contains(c, "MultiQueue") {
		t.Errorf("socket backend renders a multi-queue TUN:\n%s", c)
	}
	if c := find(files, UPFDropInPath); strings.Contains(c, "CAP_BPF") {
		t.Errorf("socket backend grants CAP_BPF:\n%s", c)
	}

	s.UPF = UPF{Backend: UPFNative, Workers: 2, CPUAffinity: []int{2, 3}}
	files, err = Render(s)
	if err != nil {
		t.Fatal(err)
	}
	upf := find(files, "/etc/open5gs/upf.yaml")
	for _, want := range []string{"  performance:\n    backend: native\n    workers: 2\n    cpu_affinity: [2, 3]\n    n6_steering: fixed\n  pfcp:"} {
		if !strings.Contains(upf, want) {
			t.Errorf("upf.yaml lacks %q:\n%s", want, upf)
		}
	}
	if strings.Contains(upf, "receive_batch") {
		t.Errorf("unset batches rendered:\n%s", upf)
	}
	if c := find(files, NetdevPath); !strings.Contains(c, "[Tun]\nMultiQueue=yes\nUser=open5gs\nGroup=open5gs") {
		// Unowned, the device created at boot refuses the UPF's queues (EPERM).
		t.Errorf("native backend TUN is not multi-queue and owned by open5gs:\n%s", c)
	}
	if c := find(files, UPFDropInPath); !strings.Contains(c, "AmbientCapabilities=CAP_BPF") {
		t.Errorf("native backend lacks CAP_BPF:\n%s", c)
	}
}

func TestValidateSGWU(t *testing.T) {
	h := HostFacts{CPUs: 8}
	for _, c := range []struct {
		name  string
		core  string
		upf   UPF
		sgwu  SGWU
		field string // "" no error
		warn  bool
	}{
		{"socket default", "", UPF{}, SGWU{}, "", false},
		{"native defaults", "", UPF{}, SGWU{Backend: "native"}, "", false},
		{"native pinned", "", UPF{Backend: "native", CPUAffinity: []int{4, 5, 6, 7}}, SGWU{Backend: "native", Workers: 2, CPUAffinity: []int{2, 3}}, "", false},
		{"bad backend", "", UPF{}, SGWU{Backend: "dpdk"}, "sgwu.backend", false},
		{"too many workers", "", UPF{}, SGWU{Backend: "native", Workers: 33}, "sgwu.workers", false},
		{"cpu missing on host", "", UPF{}, SGWU{Backend: "native", CPUAffinity: []int{8}}, "sgwu.cpu_affinity", false},
		{"cpu twice", "", UPF{}, SGWU{Backend: "native", CPUAffinity: []int{2, 2}}, "sgwu.cpu_affinity", false},
		{"count mismatch", "", UPF{}, SGWU{Backend: "native", Workers: 2, CPUAffinity: []int{1, 2, 3}}, "sgwu.cpu_affinity", false},
		{"bad batch", "", UPF{}, SGWU{Backend: "native", TransmitBatch: 64}, "sgwu.transmit_batch", false},
		{"cpu shared with the upf warns", "", UPF{Backend: "native", CPUAffinity: []int{4, 5, 6, 7}}, SGWU{Backend: "native", CPUAffinity: []int{3, 4}}, "", true},
		{"socket upf cpus don't count", "", UPF{Backend: "socket", CPUAffinity: []int{4, 5}}, SGWU{Backend: "native", CPUAffinity: []int{4, 5}}, "", false},
		{"all cpus pinned warns", "", UPF{Backend: "native", CPUAffinity: []int{4, 5, 6, 7}}, SGWU{Backend: "native", CPUAffinity: []int{0, 1, 2, 3}}, "", true},
		{"socket ignores native fields", "", UPF{}, SGWU{Backend: "socket", Workers: 99, CPUAffinity: []int{99}}, "", false},
		{"5g only ignores native fields", Core5G, UPF{}, SGWU{Backend: "native", Workers: 99}, "", false},
	} {
		s, _ := siteL3Both()
		if c.core != "" {
			s.CoreType = c.core
		}
		s.UPF, s.SGWU = c.upf, c.sgwu
		var errField string
		warned := false
		for _, p := range Validate(s, h) {
			if !strings.HasPrefix(p.Field, "sgwu.") {
				continue
			}
			if p.Severity == SeverityError && errField == "" {
				errField = p.Field
			}
			if p.Severity == SeverityWarning {
				warned = true
			}
		}
		if errField != c.field || warned != c.warn {
			t.Errorf("%s: error field %q warned %v; want %q %v", c.name, errField, warned, c.field, c.warn)
		}
	}
}

func TestRenderSGWUBackend(t *testing.T) {
	s, _ := siteL3Both()
	sgwu := func() string {
		files, err := Render(s)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if f.Path == "/etc/open5gs/sgwu.yaml" {
				return f.Content
			}
		}
		t.Fatal("sgwu.yaml not rendered")
		return ""
	}
	if c := sgwu(); strings.Contains(c, "performance:") {
		t.Errorf("socket backend renders a performance block:\n%s", c)
	}

	s.SGWU = SGWU{Backend: UPFNative, Workers: 2, CPUAffinity: []int{2, 3}}
	c := sgwu()
	if want := "sgwu:\n  performance:\n    backend: native\n    workers: 2\n    cpu_affinity: [2, 3]\n  pfcp:"; !strings.Contains(c, want) {
		t.Errorf("sgwu.yaml lacks %q:\n%s", want, c)
	}
	if strings.Contains(c, "receive_batch") {
		t.Errorf("unset batches rendered:\n%s", c)
	}

	s.SGWU = SGWU{Backend: UPFNative, ReceiveBatch: 8, TransmitBatch: 32}
	if c := sgwu(); !strings.Contains(c, "  performance:\n    backend: native\n    receive_batch: 8\n    transmit_batch: 32\n  pfcp:") {
		t.Errorf("sgwu.yaml batches:\n%s", c)
	}
}
