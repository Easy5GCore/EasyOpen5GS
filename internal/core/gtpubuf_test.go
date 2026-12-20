package core

import (
	"strings"
	"testing"
)

func renderedFile(t *testing.T, s Site, path string) string {
	t.Helper()
	files, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Path == path {
			return f.Content
		}
	}
	t.Fatalf("%s not rendered", path)
	return ""
}

func TestRenderGTPUBuffers(t *testing.T) {
	s, _ := siteL3Both()
	const base = "/etc/sysctl.d/90-easyopen5gs.conf"

	// Zero buffers: no block, no sysctl lines.
	if c := renderedFile(t, s, "/etc/open5gs/sgwu.yaml"); strings.Contains(c, "performance:") {
		t.Errorf("zero buffers rendered a block:\n%s", c)
	}
	plain := renderedFile(t, s, base)
	if strings.Contains(plain, "net.core") {
		t.Errorf("zero buffers set net.core limits:\n%s", plain)
	}

	// Native plus buffers: the buffer keys follow the native keys.
	s.SGWU = SGWU{Backend: UPFNative, Workers: 4, CPUAffinity: []int{8, 9, 10, 11}, ReceiveBuffer: 4194304}
	want := "  performance:\n    backend: native\n    workers: 4\n    cpu_affinity: [8, 9, 10, 11]\n    receive_buffer: 4194304\n  pfcp:"
	if c := renderedFile(t, s, "/etc/open5gs/sgwu.yaml"); !strings.Contains(c, want) {
		t.Errorf("native+buffer lacks %q:\n%s", want, c)
	}
	sys := renderedFile(t, s, base)
	if !strings.Contains(sys, "net.core.rmem_max = 4194304\n") || strings.Contains(sys, "wmem_max") {
		t.Errorf("sysctl:\n%s", sys)
	}

	// Socket plus buffers: only the buffer keys.
	s.SGWU = SGWU{Backend: UPFSocket, Workers: 4, ReceiveBuffer: 4194304}
	want = "  performance:\n    backend: socket\n    receive_buffer: 4194304\n  pfcp:"
	if c := renderedFile(t, s, "/etc/open5gs/sgwu.yaml"); !strings.Contains(c, want) {
		t.Errorf("socket+buffer lacks %q:\n%s", want, c)
	}

	// UPF: both buffers, larger than the floor, socket and native.
	s.SGWU = SGWU{}
	s.UPF = UPF{Backend: UPFSocket, N6Steering: N6Fixed, ReceiveBuffer: 8388608, TransmitBuffer: 1048576}
	want = "  performance:\n    backend: socket\n    receive_buffer: 8388608\n    transmit_buffer: 1048576\n  pfcp:"
	if c := renderedFile(t, s, "/etc/open5gs/upf.yaml"); !strings.Contains(c, want) {
		t.Errorf("upf socket lacks %q:\n%s", want, c)
	}
	sys = renderedFile(t, s, base)
	if !strings.Contains(sys, "net.core.rmem_max = 8388608\n") || !strings.Contains(sys, "net.core.wmem_max = 4194304\n") ||
		strings.Count(sys, "GTP-U socket buffers") != 1 {
		t.Errorf("sysctl (both limits, one comment):\n%s", sys)
	}
	s.UPF.Backend = UPFNative
	want = "    n6_steering: fixed\n    receive_buffer: 8388608\n    transmit_buffer: 1048576\n  pfcp:"
	if c := renderedFile(t, s, "/etc/open5gs/upf.yaml"); !strings.Contains(c, want) {
		t.Errorf("upf native lacks %q:\n%s", want, c)
	}
}

func TestSysctlBufferLimitsIgnoresDisabledSGWU(t *testing.T) {
	s, _ := siteL3Both()
	s.CoreType = Core5G
	s.SGWU.ReceiveBuffer = 16777216
	if rx, tx := sysctlBufferLimits(s); rx != 0 || tx != 0 {
		t.Errorf("5G-only core sized for the SGW-U: %d %d", rx, tx)
	}
}

func TestDefaultsGTPUBuffers(t *testing.T) {
	s := Defaults(HostFacts{})
	if s.UPF.ReceiveBuffer != 4194304 || s.SGWU.ReceiveBuffer != 4194304 || s.UPF.TransmitBuffer != 0 || s.SGWU.TransmitBuffer != 0 {
		t.Errorf("defaults: %+v %+v", s.UPF, s.SGWU)
	}
}

func TestValidateGTPUBuffers(t *testing.T) {
	h := HostFacts{CPUs: 8}
	for _, c := range []struct {
		name  string
		upf   UPF
		sgwu  SGWU
		field string
	}{
		{"max", UPF{Backend: UPFSocket, ReceiveBuffer: 16777216, TransmitBuffer: 16777216}, SGWU{Backend: UPFSocket, ReceiveBuffer: 16777216}, ""},
		{"upf rx over", UPF{Backend: UPFSocket, ReceiveBuffer: 16777217}, SGWU{}, "upf.receive_buffer"},
		{"upf tx negative", UPF{Backend: UPFSocket, TransmitBuffer: -1}, SGWU{}, "upf.transmit_buffer"},
		{"sgwu rx over", UPF{}, SGWU{Backend: UPFSocket, ReceiveBuffer: 20000000}, "sgwu.receive_buffer"},
		{"sgwu tx over native", UPF{}, SGWU{Backend: UPFNative, TransmitBuffer: 20000000}, "sgwu.transmit_buffer"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _ := siteL3Both()
			s.UPF, s.SGWU = c.upf, c.sgwu
			if s.UPF.Backend == "" {
				s.UPF.Backend, s.UPF.N6Steering = UPFSocket, N6Fixed
			}
			if s.SGWU.Backend == "" {
				s.SGWU.Backend = UPFSocket
			}
			if s.UPF.Native() && s.UPF.N6Steering == "" {
				s.UPF.N6Steering = N6Fixed
			}
			var got []string
			for _, p := range Validate(s, h) {
				if p.Severity == SeverityError && strings.HasSuffix(p.Field, "_buffer") {
					got = append(got, p.Field)
				}
			}
			if c.field == "" && len(got) > 0 || c.field != "" && (len(got) != 1 || got[0] != c.field) {
				t.Errorf("want %q, got %v", c.field, got)
			}
		})
	}
}

func TestApplyPerformanceCopiesBuffersForBothBackends(t *testing.T) {
	var s Site
	s.UPF = UPF{Backend: UPFNative, Workers: 2}
	ApplyPerformance(&s, "upf", Performance{Backend: UPFSocket, ReceiveBuffer: 4194304, TransmitBuffer: 65536})
	if s.UPF.ReceiveBuffer != 4194304 || s.UPF.TransmitBuffer != 65536 || s.UPF.Workers != 2 {
		t.Errorf("upf socket: %+v", s.UPF)
	}
	ApplyPerformance(&s, "sgwu", Performance{Backend: UPFNative, Workers: 2, ReceiveBuffer: 2097152})
	if s.SGWU.ReceiveBuffer != 2097152 {
		t.Errorf("sgwu native: %+v", s.SGWU)
	}
	// A hand-added key in the file is read back into the plan.
	p, err := ParsePerformance("sgwu", "sgwu:\n  performance:\n    receive_buffer: 4194304\n")
	if err != nil {
		t.Fatal(err)
	}
	ApplyPerformance(&s, "sgwu", p)
	if s.SGWU.Backend != UPFSocket || s.SGWU.ReceiveBuffer != 4194304 {
		t.Errorf("file sync: %+v", s.SGWU)
	}
}

func TestSysctlSCTPPathMTUProbing(t *testing.T) {
	s, _ := siteL3Both()
	got := renderedFile(t, s, "/etc/sysctl.d/90-easyopen5gs.conf")
	if !strings.Contains(got, "net.sctp.plpmtud_probe_interval = 5000\n") {
		t.Errorf("SCTP path-MTU probing missing:\n%s", got)
	}
}
