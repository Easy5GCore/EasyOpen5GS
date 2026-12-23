package easydns

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every code the core answers or stops with, every step and every state
// has its explanation in the UI (web/src/lib/easydns.ts): the card shows
// it beside the detail.
func TestUIExplainsEveryCode(t *testing.T) {
	ts, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "lib", "easydns.ts"))
	if err != nil {
		t.Skip("no web sources:", err)
	}
	ui := string(ts)
	files, _ := filepath.Glob("*.go")
	files = append(files, filepath.Join("..", "api", "easydns.go"), filepath.Join("..", "api", "easydns_dns.go"), filepath.Join("..", "api", "easydns_handover.go"))
	code := regexp.MustCompile(`"(easydns\.[a-z_]+)"`)
	audit := regexp.MustCompile(`s\.audit\(ctx, "(easydns\.[a-z_]+)"`)
	seen := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		skip := map[string]bool{}
		for _, m := range audit.FindAllStringSubmatch(string(b), -1) {
			skip[m[1]] = true
		}
		for _, m := range code.FindAllStringSubmatch(string(b), -1) {
			if !skip[m[1]] {
				seen[m[1]] = true
			}
		}
	}
	if len(seen) < 20 {
		t.Fatalf("found only %d codes", len(seen))
	}
	for c := range seen {
		if !strings.Contains(ui, `"`+c+`":`) {
			t.Errorf("web/src/lib/easydns.ts does not explain %s", c)
		}
	}
	for _, s := range []string{StepClaim, StepInputs, StepNetwork, StepPair, StepToken, StepSource, StepDNS, StepBGP, StepVerify, StepRelease,
		SPending, SRunning, SDone, SFailed, SSkipped, SWaiting,
		StateRunning, StateNeedsInput, StateFailed, StateDone, StateReleasing, StateReleased} {
		if !regexp.MustCompile(`(?m)^\s+` + s + `: \{`).MatchString(ui) {
			t.Errorf("web/src/lib/easydns.ts has no words for %s", s)
		}
	}
}

// The DNS page has words for every handover step and state.
func TestUIExplainsEveryHandoverWord(t *testing.T) {
	ts, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "lib", "dnspage.ts"))
	if err != nil {
		t.Fatal(err)
	}
	ui := string(ts)
	for _, s := range []string{HStepChecks, HStepResolve, HStepPeer, HStepCore, HStepWithdrawn, HStepAdopt, HStepVerify, HStepUnadopt, HStepRestore, HStepBIND,
		HStateRunning, HStateDone, HStateRolledBack, HStateFailed, HStateReverting, HStateReverted,
		SPending, SRunning, SDone, SFailed, SSkipped, SWaiting} {
		if !regexp.MustCompile(`(?m)^\s+"?` + s + `"?: \{`).MatchString(ui) {
			t.Errorf("web/src/lib/dnspage.ts has no words for %s", s)
		}
	}
}
