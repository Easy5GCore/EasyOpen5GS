package easydns

import (
	"context"
	"testing"
	"time"
)

// After a DNS manifest change EasyDNS must take the revision and answer
// the changed records at every name server.
func TestSyncCheck(t *testing.T) {
	h := adoptStandalone(t)
	ctx := context.Background()
	h.s.d.SyncWait, h.s.d.Poll = 200*time.Millisecond, 20*time.Millisecond
	name := []LookupName{{Name: "amf-a.5gc.mnc001.mcc001.3gppnetwork.org", Type: "A", Data: "203.0.113.8"}}

	h.s.SyncCheck(ctx, 3, name)
	v := h.s.syncView()
	if v == nil || v.State != SyncOK || len(v.Checks) != 2 || v.Changed[0] != name[0].Name+" A" {
		t.Fatalf("accepted: %+v", v)
	}
	if st, _ := h.s.Status(ctx); st.Sync == nil || st.Sync.Revision != 3 {
		t.Fatalf("status sync %+v", st.Sync)
	}

	// A wrong answer fails.
	h.w.answer = "203.0.113.9"
	h.s.SyncCheck(ctx, 3, name)
	if v := h.s.syncView(); v.State != SyncFailed || v.Checks[1].OK {
		t.Fatalf("wrong answer: %+v", v)
	}

	// A revision EasyDNS never takes fails after the wait.
	h.w.answer = "203.0.113.8"
	h.s.SyncCheck(ctx, 9, name)
	if v := h.s.syncView(); v.State != SyncFailed || len(v.Checks) != 1 || v.Checks[0].Name != "revision" {
		t.Fatalf("not accepted: %+v", v)
	}
}
