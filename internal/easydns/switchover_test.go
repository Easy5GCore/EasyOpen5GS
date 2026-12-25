package easydns

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func adoptedPair(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, true)
	ctx := context.Background()
	if _, err := h.s.Start(ctx, StartRequest{Codes: Codes{A: h.w.nodes["a"].code(), B: h.w.nodes["b"].code()}, Addresses: pairAddresses()}, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.jobs.wait(t); err != nil {
		t.Fatalf("%v (%+v)", err, h.rec(t).LastError)
	}
	h.s.refreshLive(ctx)
	return h
}

func TestClusterSwitchover(t *testing.T) {
	ctx := context.Background()
	origin := SwitchOrigin{Product: "EasyIMS", Host: "ims-a", User: "pat", Via: "EasyOpen5GS core-a"}

	// No EasyDNS owned.
	h := newHarness(t, true)
	var e *Error
	if _, err := h.s.ClusterSwitchover(ctx, "b", origin); !errors.As(err, &e) || e.Status != http.StatusNotFound || e.Code != SwitchoverCode {
		t.Fatalf("not owned: %v", err)
	}
	// One EasyDNS server: nothing to switch.
	h = adoptStandalone(t)
	if _, err := h.s.ClusterSwitchover(ctx, "b", origin); !errors.As(err, &e) || e.Status != http.StatusConflict {
		t.Fatalf("standalone: %v", err)
	}

	h = adoptedPair(t)
	// Node a is active already; node c does not exist.
	if res, err := h.s.ClusterSwitchover(ctx, "a", origin); err != nil || res.Accepted || res.Reason != "already active" {
		t.Fatalf("already active: %+v %v", res, err)
	}
	if _, err := h.s.ClusterSwitchover(ctx, "c", origin); !errors.As(err, &e) || e.Status != http.StatusUnprocessableEntity {
		t.Fatalf("node c: %v", err)
	}
	// The active node's view: node b is not eligible, nothing is asked.
	h.w.peerIneligible = true
	h.s.refreshLive(ctx)
	if _, err := h.s.ClusterSwitchover(ctx, "b", origin); !errors.As(err, &e) || e.Status != http.StatusConflict || !strings.Contains(e.Detail, "not eligible") {
		t.Fatalf("ineligible: %v", err)
	}
	if h.w.nodes["a"].count("POST /ha/switchover")+h.w.nodes["a"].count("POST /ha/cluster/switchover") != 0 {
		t.Fatal("asked EasyDNS anyway")
	}
	h.w.peerIneligible = false
	h.s.refreshLive(ctx)

	// An older EasyDNS has no /ha/cluster/switchover: the plain switchover.
	if res, err := h.s.ClusterSwitchover(ctx, "b", origin); err != nil || !res.Accepted || h.w.active != "b" {
		t.Fatalf("older EasyDNS: %+v %v (active %s)", res, err, h.w.active)
	}
	if h.w.nodes["a"].count("POST /ha/switchover") != 1 {
		t.Fatal("no fallback")
	}

	// A newer one gets the origin, so its audit names the user and the host.
	h.w.clusterSwitch = true
	h.s.refreshLive(ctx)
	res, err := h.s.ClusterSwitchover(ctx, "a", origin)
	if err != nil || !res.Accepted || len(h.w.switchIns) != 1 {
		t.Fatalf("newer EasyDNS: %+v %v", res, err)
	}
	var in clusterSwitchIn
	if err := json.Unmarshal(h.w.switchIns[0], &in); err != nil || in.Pair != "dns" || in.Node != "a" || in.Origin != origin {
		t.Fatalf("body %s", h.w.switchIns[0])
	}
	// Its refusal keeps its status; another problem is a bad gateway.
	h.s.refreshLive(ctx)
	for _, n := range []string{"a", "b"} {
		h.w.fail[n+" POST /ha/cluster/switchover"] = &Problem{Status: http.StatusConflict, Code: SwitchoverCode, Detail: "Node B has not caught up"}
	}
	if _, err := h.s.ClusterSwitchover(ctx, "b", origin); !errors.As(err, &e) || e.Status != http.StatusConflict || !strings.Contains(e.Detail, "EasyDNS refused: Node B has not caught up") {
		t.Fatalf("refused: %v", err)
	}
	h.w.fail = map[string]*Problem{}
	for _, n := range []string{"a", "b"} {
		h.w.fail[n+" POST /ha/cluster/switchover"] = &Problem{Status: http.StatusInternalServerError, Code: "internal", Detail: "boom"}
	}
	if _, err := h.s.ClusterSwitchover(ctx, "b", origin); !errors.As(err, &e) || e.Status != http.StatusBadGateway {
		t.Fatalf("500: %v", err)
	}
}

func TestPeerNotReady(t *testing.T) {
	for _, tc := range []struct {
		p    HAPeerView
		want string
	}{
		{HAPeerView{Role: "standby", Eligible: true, CaughtUp: true}, ""},
		{HAPeerView{Lost: true}, "not heard"},
		{HAPeerView{Role: "fault"}, "fault, not standby"},
		{HAPeerView{Role: "standby", CaughtUp: true}, "not eligible"},
		{HAPeerView{Role: "standby", Eligible: true}, "not caught up"},
	} {
		got := peerNotReady(tc.p, "b")
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) || (got != "" && !strings.HasPrefix(got, "Node B ")) {
			t.Errorf("%+v: %q", tc.p, got)
		}
	}
}
