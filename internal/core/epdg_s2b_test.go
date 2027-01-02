package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func renderedSMF(t *testing.T, s Site) string {
	t.Helper()
	files, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Path == "/etc/open5gs/smf.yaml" {
			return f.Content
		}
	}
	t.Fatal("no smf.yaml")
	return ""
}

func TestEPDGS2bRender(t *testing.T) {
	s, _ := epdgMultiSite()
	base := renderedSMF(t, s)
	if strings.Contains(base, "s2b:") {
		t.Fatal("default plan renders s2b")
	}
	// all off, with and without an echo_interval: still no s2b key
	for _, o := range []*EPDGS2b{{}, {EchoInterval: 30}} {
		s.IMS.EPDGS2b = o
		Normalize(&s)
		if got := renderedSMF(t, s); got != base {
			t.Errorf("%+v changed smf.yaml", o)
		}
	}
	s.IMS.EPDGS2b = &EPDGS2b{ReplaceCrossPeer: true, PeerRestartCleanup: true, PathFailureHold: 90}
	Normalize(&s)
	got := renderedSMF(t, s)
	want := "  s2b:\n    replace_cross_peer: true\n    peer_restart_cleanup: true\n    path_failure_hold: 90\n    echo_interval: 60\n"
	if !strings.Contains(got, want) {
		t.Fatalf("smf.yaml lacks\n%s\nin\n%s", want, got)
	}
	if strings.Contains(got, "restart_counter") {
		t.Error("restart_counter must stay at the build's default (on)")
	}
	s.IMS.EPDGS2b = &EPDGS2b{ReplaceCrossPeer: true}
	got = renderedSMF(t, s)
	if !strings.Contains(got, "    replace_cross_peer: true\n    peer_restart_cleanup: false\n    path_failure_hold: 0\n") || strings.Contains(got, "echo_interval") {
		t.Errorf("replace only:\n%s", got)
	}
	s.IMS.Enabled = false
	if strings.Contains(renderedSMF(t, s), "s2b:") {
		t.Error("s2b rendered with the IMS settings off")
	}
}

func TestEPDGS2bValidate(t *testing.T) {
	for _, c := range []struct {
		name string
		o    *EPDGS2b
		err  string
		warn string
	}{
		{name: "nil"},
		{name: "ok", o: &EPDGS2b{PathFailureHold: 60, EchoInterval: 60}},
		{name: "negative hold", o: &EPDGS2b{PathFailureHold: -1}, err: "ims.epdg_s2b.path_failure_hold"},
		{name: "huge hold", o: &EPDGS2b{PathFailureHold: 3601}, err: "ims.epdg_s2b.path_failure_hold"},
		{name: "negative echo", o: &EPDGS2b{EchoInterval: -5}, err: "ims.epdg_s2b.echo_interval"},
		{name: "huge echo", o: &EPDGS2b{EchoInterval: 99999}, err: "ims.epdg_s2b.echo_interval"},
		{name: "short echo", o: &EPDGS2b{PathFailureHold: 30, EchoInterval: 10}, warn: "ims.epdg_s2b.echo_interval"},
	} {
		s, h := epdgMultiSite()
		s.IMS.EPDGS2b = c.o
		ps := Validate(s, h)
		var got string
		for _, f := range problemFields(ps, SeverityError) {
			if strings.HasPrefix(f, "ims.epdg_s2b") {
				got = f
			}
		}
		if got != c.err {
			t.Errorf("%s: error %q, want %q", c.name, got, c.err)
		}
		if c.warn != "" && !hasProblem(ps, c.warn, SeverityWarning) {
			t.Errorf("%s: no warning on %s", c.name, c.warn)
		}
	}
}

func TestEPDGS2bJSON(t *testing.T) {
	s, _ := epdgMultiSite()
	b, _ := json.Marshal(s.IMS)
	if strings.Contains(string(b), "epdg_s2b") {
		t.Error("epdg_s2b in the default plan JSON")
	}
	s.IMS.EPDGS2b = &EPDGS2b{PeerRestartCleanup: true}
	c := s.Clone()
	c.IMS.EPDGS2b.PeerRestartCleanup = false
	if !s.IMS.EPDGS2b.PeerRestartCleanup {
		t.Error("Clone shares the s2b group")
	}
}
