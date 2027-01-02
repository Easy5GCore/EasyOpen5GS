package core

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

// identity.eps_only_combined_attach: off by default, it leaves mme.yaml as
// before; on, the MME gets combined_attach_without_sgsap: eps_only
// (EasyCore-gOpen5GS) and answers combined attach and TAU as EPS only with EMM cause
// #18.
func TestEPSOnlyCombinedAttachRender(t *testing.T) {
	const line = "\n  combined_attach_without_sgsap: eps_only\n"
	for _, c := range []struct {
		name string
		make func() (Site, HostFacts)
	}{
		{"l3 both", siteL3Both},
		{"l2 4g", site4GL2},
		{"l3 easyims", siteL3EasyIMSFull},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _ := c.make()
			if s.Identity.EPSOnlyCombinedAttach {
				t.Fatal("on by default")
			}
			off := renderedFile(t, s, "/etc/open5gs/mme.yaml")
			if strings.Contains(off, "combined_attach_without_sgsap") {
				t.Fatalf("off: mme.yaml sets the option:\n%s", off)
			}

			s.Identity.EPSOnlyCombinedAttach = true
			on := renderedFile(t, s, "/etc/open5gs/mme.yaml")
			if !strings.Contains(on, line) {
				t.Fatalf("on: mme.yaml lacks %q:\n%s", strings.TrimSpace(line), on)
			}
			// The only change is that one line, right after mme_name.
			if got := strings.Replace(on, line, "\n", 1); got != off {
				t.Errorf("on: more than the one line changed:\n%s", firstDiff(off, got))
			}
			if !strings.Contains(on, "  mme_name: open5gs-mme0"+line) {
				t.Errorf("on: the option is not under mme, after mme_name:\n%s", on)
			}
			var v struct {
				MME map[string]any `yaml:"mme"`
			}
			if err := yaml.Unmarshal([]byte(on), &v); err != nil {
				t.Fatalf("on: mme.yaml does not parse: %v", err)
			}
			if got := v.MME["combined_attach_without_sgsap"]; got != "eps_only" {
				t.Errorf("on: mme.combined_attach_without_sgsap = %v", got)
			}
		})
	}
}

// The switch touches mme.yaml only: no other file of the plan changes.
func TestEPSOnlyCombinedAttachTouchesOnlyMME(t *testing.T) {
	s, _ := siteL3Both()
	before, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	s.Identity.EPSOnlyCombinedAttach = true
	after, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	old := map[string]string{}
	for _, f := range before {
		old[f.Path] = f.Content
	}
	for _, f := range after {
		if f.Content != old[f.Path] && f.Path != "/etc/open5gs/mme.yaml" {
			t.Errorf("%s changed", f.Path)
		}
	}
}

// Off, the plan's JSON has no eps_only_combined_attach key, so a saved plan
// from before the setting reads and compares the same.
func TestEPSOnlyCombinedAttachJSON(t *testing.T) {
	s, _ := siteL3Both()
	b, err := json.Marshal(s.Identity)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "eps_only_combined_attach") {
		t.Errorf("off: %s", b)
	}
	s.Identity.EPSOnlyCombinedAttach = true
	b, _ = json.Marshal(s.Identity)
	var back Identity
	if err := json.Unmarshal(b, &back); err != nil || !back.EPSOnlyCombinedAttach {
		t.Errorf("on: %s (%v)", b, err)
	}
}

// The no-IMS warning shows on the Core setup's card, whose terms
// (web/src/lib/combinedattach.ts) explain IMS, CS and LTE: it uses no other
// abbreviation.
func TestEPSOnlyCombinedAttachWarningExplained(t *testing.T) {
	s, h := siteL2Both()
	s.Identity.EPSOnlyCombinedAttach = true
	var msg string
	for _, p := range Validate(s, h) {
		if p.Field == "identity.eps_only_combined_attach" {
			msg = p.Message
		}
	}
	if msg == "" {
		t.Fatal("no warning without IMS")
	}
	explained := map[string]bool{"IMS": true, "CS": true, "LTE": true}
	for _, tk := range regexp.MustCompile(`\b[A-Z][A-Z0-9]+\b`).FindAllString(msg, -1) {
		if !explained[tk] {
			t.Errorf("%s is not explained on the card: %s", tk, msg)
		}
	}
}
