package easydns

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// EasyManager takes the EasyDNS servers over: this core asks for the
// transfer code, learns from EasyDNS that it is a delegate, keeps the DNS
// plan and stops changing the network, the pair and the handover.
func TestDelegateAfterTransfer(t *testing.T) {
	ctx := context.Background()
	h := adoptedPair(t)

	// Not a delegate yet: the status says the core owns the servers.
	st, err := h.s.Status(ctx)
	if err != nil || st.Owner == nil || st.Owner.Role != "core" || st.Owner.Product != "easyopen5gs" {
		t.Fatalf("owner before: %+v %v", st.Owner, err)
	}
	if p := h.s.ClusterPair(ctx); p.Owner == nil || p.Owner.Product != "easyopen5gs" {
		t.Fatalf("cluster owner before: %+v", p.Owner)
	}

	// The transfer: the active node's code and fingerprint come back.
	res, err := h.s.Transfer(ctx, "EasyManager mgr")
	if err != nil {
		t.Fatal(err)
	}
	an := h.w.nodes["a"]
	if res.Code != "edns-owner1:TRANSFER" || res.Fingerprint != an.fp || res.Node != "a" || !strings.HasPrefix(res.Address, "127.0.0.1:") {
		t.Fatalf("transfer: %+v", res)
	}
	if an.count("POST /owner/transfer") != 1 {
		t.Fatalf("calls: %v", an.calls)
	}

	// EasyManager claims: the next live read says delegate.
	h.w.manager = &struct{ name, url string }{"mgr", "https://203.0.113.9:8443"}
	h.s.refreshLive(ctx)
	rec := h.rec(t)
	if rec.Delegate == nil || rec.Delegate.Manager != "mgr" || rec.Delegate.ManagerURL != "https://203.0.113.9:8443" {
		t.Fatalf("delegate: %+v", rec.Delegate)
	}
	st, _ = h.s.Status(ctx)
	if st.Owner.Role != "delegate" || st.Owner.Product != "easymanager" || st.Owner.ManagerURL != "https://203.0.113.9:8443" {
		t.Fatalf("owner after: %+v", st.Owner)
	}
	if p := h.s.ClusterPair(ctx); p.Owner == nil || p.Owner.Product != "easymanager" || p.Owner.Name != "mgr" || p.Owner.URL != "https://203.0.113.9:8443" {
		t.Fatalf("cluster owner after: %+v", p.Owner)
	}

	// The delegate's refusals: 409 managed_by_easymanager with the URL,
	// nothing sent to EasyDNS.
	before := an.count("POST /network/apply") + an.count("POST /owner/sso") + an.count("POST /owner/release")
	refused := func(what string, err error) {
		t.Helper()
		var e *Error
		if !errors.As(err, &e) || e.Status != http.StatusConflict || e.Code != ManagedCode || e.ManagerURL != "https://203.0.113.9:8443" {
			t.Errorf("%s: %v", what, err)
		}
	}
	_, err = h.s.ApplyNetwork(ctx, []byte(`{"interfaces":[],"routes":[]}`), "admin")
	refused("network", err)
	_, err = h.s.Release(ctx, ReleaseRequest{}, "admin")
	refused("release", err)
	_, err = h.s.Retry(ctx, RetryRequest{}, "admin")
	refused("retry", err)
	_, err = h.s.Start(ctx, StartRequest{}, "admin")
	refused("adopt", err)
	_, err = h.s.Handover(ctx, "admin")
	refused("handover", err)
	_, err = h.s.Revert(ctx, "admin")
	refused("revert", err)
	_, err = h.s.OwnerSSO(ctx, "", SSORequest{User: "pat", Role: "admin"})
	refused("sso relay", err)
	_, err = h.s.Transfer(ctx, "x")
	if !IsErr(err, "easydns.already_transferred") {
		t.Errorf("second transfer: %v", err)
	}
	if after := an.count("POST /network/apply") + an.count("POST /owner/sso") + an.count("POST /owner/release"); after != before {
		t.Errorf("a refused call reached EasyDNS: %d -> %d", before, after)
	}
	// The switchover is the delegate's operation: both paths reach EasyDNS with the core's token.
	res2, err := h.s.ClusterSwitchover(ctx, "b", SwitchOrigin{Product: "EasyIMS"})
	if err != nil || !res2.Accepted {
		t.Errorf("a delegate's Make Active: %+v %v", res2, err)
	}
	if an.count("POST /ha/switchover") != 1 {
		t.Errorf("the switchover reached EasyDNS %d times: %v", an.count("POST /ha/switchover"), an.calls)
	}
	if _, err := h.s.Switchover(ctx, "admin"); err != nil {
		t.Errorf("a delegate's plain switchover: %v", err)
	}
	// The core keeps working with its token: the live read still runs, the
	// status needs no owner write.
	if h.s.liveView() == nil || h.s.liveView().HA == nil {
		t.Error("the live view stopped")
	}

	// EasyManager releases: EasyDNS goes back to the core.
	h.w.manager = nil
	h.s.refreshLive(ctx)
	if h.rec(t).Delegate != nil {
		t.Fatal("still a delegate after the hand-back")
	}
	st, _ = h.s.Status(ctx)
	if st.Owner.Role != "core" {
		t.Fatalf("owner after hand-back: %+v", st.Owner)
	}
	if _, err := h.s.Switchover(ctx, "admin"); err != nil {
		t.Errorf("switchover after hand-back: %v", err)
	}
}

// An EasyDNS without GET /owner/role (older) is never a delegate.
func TestOlderEasyDNSHasNoRole(t *testing.T) {
	h := adoptedPair(t)
	h.w.noRole = true
	h.w.manager = &struct{ name, url string }{"mgr", "https://203.0.113.9:8443"}
	h.s.refreshLive(context.Background())
	if h.rec(t).Delegate != nil {
		t.Fatal("delegate without /owner/role")
	}
}

// IsErr reports whether err is an *Error with the code.
func IsErr(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}
