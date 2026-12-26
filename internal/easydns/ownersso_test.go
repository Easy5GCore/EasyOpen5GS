package easydns

import (
	"context"
	"strings"
	"testing"
)

// The core relays EasyManager's sign-in request to the EasyDNS node with
// the owner token it holds, and answers with the node's pin.
func TestOwnerSSORelay(t *testing.T) {
	h := adoptStandalone(t)
	ctx := context.Background()
	res, err := h.s.OwnerSSO(ctx, "", SSORequest{User: "alice", DisplayName: "Alice", Role: "admin", ReturnTo: "/network"})
	if err != nil {
		t.Fatal(err)
	}
	a := h.w.nodes["a"]
	if res.URL != "/sso?ticket=t-a" || res.Node.Letter != "a" || res.Node.Fingerprint != a.fp || !strings.HasPrefix(res.Node.URL, "https://") {
		t.Fatalf("result: %+v", res)
	}
	if got := strings.Join(a.calls, " "); !strings.Contains(got, "sso:alice:admin") {
		t.Errorf("the node was not asked: %s", got)
	}
	// An unknown node.
	if _, err := h.s.OwnerSSO(ctx, "b", SSORequest{User: "alice", Role: "admin"}); err == nil || !strings.Contains(err.Error(), "no node") {
		t.Errorf("node b of a standalone EasyDNS: %v", err)
	}
}
