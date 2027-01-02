package owner

import (
	"testing"
	"time"
)

func TestSSOTicketSingleUseAndExpiry(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	s := New(Options{Now: func() time.Time { return now }})
	tk, err := s.MintSSO(SSORequest{User: "alice", Role: "admin", ReturnTo: "/network"})
	if err != nil {
		t.Fatal(err)
	}
	raw := tk.URL[len("/sso?ticket="):]
	if !tk.ExpiresAt.Equal(now.Add(60 * time.Second)) {
		t.Errorf("expires %v", tk.ExpiresAt)
	}
	id, err := s.RedeemSSO(raw)
	if err != nil || id.User != "alice" || id.ReturnTo != "/network" {
		t.Fatalf("redeem: %+v %v", id, err)
	}
	if _, err := s.RedeemSSO(raw); err == nil {
		t.Error("a ticket worked twice")
	}
	tk, _ = s.MintSSO(SSORequest{User: "alice", Role: "admin"})
	now = now.Add(61 * time.Second)
	if _, err := s.RedeemSSO(tk.URL[len("/sso?ticket="):]); err == nil {
		t.Error("an expired ticket worked")
	}
	if _, err := s.RedeemSSO("nope"); err == nil {
		t.Error("an unknown ticket worked")
	}
}

func TestReturnToIsSameOrigin(t *testing.T) {
	for _, bad := range []string{"//evil.example.com", "https://evil.example.com", "evil", "/\\evil", "/a\nb", "/sso?ticket=x"} {
		if _, err := checkReturnTo(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	for _, ok := range []string{"", "/", "/network", "/config/amf?tab=2"} {
		if _, err := checkReturnTo(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
}

func TestHealthAt(t *testing.T) {
	now := time.Now()
	for age, want := range map[time.Duration]string{0: "ok", 119 * time.Second: "ok", 3 * time.Minute: "unknown", 10 * time.Minute: "unknown", 11 * time.Minute: "failing"} {
		if got := HealthAt(now.Add(-age), now); got != want {
			t.Errorf("%v: %s want %s", age, got, want)
		}
	}
}
