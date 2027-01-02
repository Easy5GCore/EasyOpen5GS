package cputopo

import "testing"

// Worker threads of a build from before the identifier rename (glbx-*) are
// still recognised until the node restarts onto the new build (ecg-*).
func TestWorkerThreadNames(t *testing.T) {
	for name, re := range map[string]interface{ MatchString(string) bool }{
		"ecg-fwd-3": fwdRe, "glbx-fwd-3": fwdRe, "ecg-relay-0": relayRe, "glbx-relay-0": relayRe,
	} {
		if !re.MatchString(name) {
			t.Errorf("%s not recognised", name)
		}
	}
	if fwdRe.MatchString("easycore-fwd-1") || relayRe.MatchString("ecg-fwd-1") {
		t.Error("an unrelated thread name matched")
	}
}
