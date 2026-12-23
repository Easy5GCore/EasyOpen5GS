package ownerclaim

import (
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"
)

const fpA = "AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89"

var t0 = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

func newOffer(t *testing.T) *Offer {
	t.Helper()
	o, err := NewOffer(netip.MustParseAddrPort("192.0.2.10:443"), fpA, t0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

var core = CoreInfo{InstanceID: "core-1", Name: "core-west", Product: "easyopen5gs", Version: "1.0.0"}

func owner() Owner {
	return Owner{InstanceID: "core-1", Name: "core-west", Product: "easyopen5gs", Version: "1.0.0",
		Nodes: []OwnerNode{{URL: "https://198.51.100.5", Fingerprint: fpA}}, CallerAddresses: []string{"198.51.100.5"}}
}

func TestCodeRoundTrip(t *testing.T) {
	for _, a := range []string{"192.0.2.10:443", "[2001:db8::10]:8443"} {
		c := Code{Address: netip.MustParseAddrPort(a), Fingerprint: fpA, Secret: NewSecret()}
		s := c.String()
		if !strings.HasPrefix(s, CodePrefix) {
			t.Fatalf("prefix: %s", s)
		}
		// A wrapped paste still reads.
		got, err := ParseCode("  " + s[:20] + "\n" + s[20:] + " ")
		if err != nil {
			t.Fatalf("%s: %v", a, err)
		}
		if got.Address != c.Address || got.Fingerprint != fpA || string(got.Secret) != string(c.Secret) {
			t.Errorf("%s: %+v", a, got)
		}
	}
	if b := (Code{Address: netip.MustParseAddrPort("192.0.2.10:443")}).Base(); b != "https://192.0.2.10" {
		t.Error(b)
	}
	if b := (Code{Address: netip.MustParseAddrPort("[2001:db8::10]:8443")}).Base(); b != "https://[2001:db8::10]:8443" {
		t.Error(b)
	}
}

func TestCodeRejectsDamage(t *testing.T) {
	s := Code{Address: netip.MustParseAddrPort("192.0.2.10:443"), Fingerprint: fpA, Secret: NewSecret()}.String()
	flip := []byte(s)
	i := len(CodePrefix) + 10
	if flip[i] == 'A' {
		flip[i] = 'B'
	} else {
		flip[i] = 'A'
	}
	for name, in := range map[string]string{
		"other prefix": "eo5glink://x",
		"cut off":      s[:len(s)-3],
		"changed":      string(flip),
		"not base64":   CodePrefix + "!!!",
		"empty":        "",
	} {
		if _, err := ParseCode(in); !errors.Is(err, ErrCodeFormat) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestFingerprintForms(t *testing.T) {
	for _, in := range []string{fpA, strings.ToLower(fpA), "sha256:" + strings.ReplaceAll(fpA, ":", ""), strings.ReplaceAll(fpA, ":", " ")} {
		if got, err := NormFingerprint(in); err != nil || got != fpA {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	if _, err := NormFingerprint("AB:CD"); err == nil {
		t.Error("short fingerprint accepted")
	}
}

// claim runs both steps of a claim against o at now.
func claim(t *testing.T, o *Offer, code string, now time.Time) (string, error) {
	t.Helper()
	c, err := NewClaimer(code)
	if err != nil {
		return "", err
	}
	h := c.Hello(core, now)
	self := NodeInfo{InstanceID: "dns-1", Hostname: "ns1", Address: o.Address, Fingerprint: o.Fingerprint}
	hr, err := o.AcceptHello(h, self, now)
	if err != nil {
		return "", err
	}
	if err := c.CheckHelloReply(h, hr); err != nil {
		t.Fatalf("reply: %v", err)
	}
	cl, err := c.Claim(h, hr, owner(), now)
	if err != nil {
		t.Fatal(err)
	}
	acc, err := o.AcceptClaim(cl, now)
	if err != nil {
		return "", err
	}
	if acc.Claim.Owner.Name != "core-west" || acc.Hello.InstanceID != "core-1" {
		t.Errorf("accepted: %+v", acc)
	}
	o.MarkUsed(now)
	r, err := acc.Reply("edns_0123abcd_secret", "0123abcd", "easyopen5gs-owner", self)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(r.SealedToken, "secret") {
		t.Fatal("token not sealed")
	}
	return c.OpenClaimReply(cl, r)
}

func TestClaim(t *testing.T) {
	o := newOffer(t)
	if o.State(t0) != StateWaiting {
		t.Error(o.State(t0))
	}
	tok, err := claim(t, o, o.Code(), t0.Add(time.Minute))
	if err != nil || tok != "edns_0123abcd_secret" {
		t.Fatalf("%q %v", tok, err)
	}
	if o.State(t0.Add(2*time.Minute)) != StateUsed {
		t.Error(o.State(t0))
	}
	// Used: no second claim.
	if _, err := claim(t, o, o.Code(), t0.Add(2*time.Minute)); !errors.Is(err, ErrUsed) {
		t.Errorf("reuse: %v", err)
	}
}

func TestWrongCodeBurns(t *testing.T) {
	o := newOffer(t)
	other := Code{Address: netip.MustParseAddrPort(o.Address), Fingerprint: fpA, Secret: NewSecret()}.String()
	for i := range MaxFailures {
		_, err := claim(t, o, other, t0)
		if i < MaxFailures-1 && !errors.Is(err, ErrBadProof) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if !o.Burnt || o.State(t0) != StateBurnt {
		t.Fatal("not burnt")
	}
	if _, err := claim(t, o, o.Code(), t0); !errors.Is(err, ErrBurnt) {
		t.Errorf("after burn: %v", err)
	}
}

func TestWrongFingerprintIsABadProof(t *testing.T) {
	o := newOffer(t)
	ap := netip.MustParseAddrPort(o.Address)
	fpB := strings.Replace(fpA, "AB", "BA", 1)
	sec := o.Secret
	// The right secret with another node's fingerprint derives other keys.
	code := Code{Address: ap, Fingerprint: fpB, Secret: sec}.String()
	if _, err := claim(t, o, code, t0); !errors.Is(err, ErrBadProof) {
		t.Errorf("%v", err)
	}
}

func TestExpiredStaleReplay(t *testing.T) {
	o := newOffer(t)
	if _, err := claim(t, o, o.Code(), t0.Add(CodeTTL+time.Second)); !errors.Is(err, ErrExpired) {
		t.Errorf("expired: %v", err)
	}
	c, _ := NewClaimer(o.Code())
	// A hello from a clock 5 minutes off.
	h := c.Hello(core, t0.Add(-5*time.Minute))
	if _, err := o.AcceptHello(h, NodeInfo{}, t0); !errors.Is(err, ErrStale) {
		t.Errorf("stale: %v", err)
	}
	h = c.Hello(core, t0)
	if _, err := o.AcceptHello(h, NodeInfo{}, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := o.AcceptHello(h, NodeInfo{}, t0); !errors.Is(err, ErrReplay) {
		t.Errorf("replay: %v", err)
	}
}

func TestClaimNeedsItsHello(t *testing.T) {
	o := newOffer(t)
	c, _ := NewClaimer(o.Code())
	h := c.Hello(core, t0)
	hr, err := o.AcceptHello(h, NodeInfo{}, t0)
	if err != nil {
		t.Fatal(err)
	}
	// A server nonce used twice: the second claim is refused.
	cl, _ := c.Claim(h, hr, owner(), t0)
	if _, err := o.AcceptClaim(cl, t0); err != nil {
		t.Fatal(err)
	}
	cl2, _ := c.Claim(h, hr, owner(), t0)
	if _, err := o.AcceptClaim(cl2, t0); !errors.Is(err, ErrBadProof) {
		t.Errorf("second use of a server nonce: %v", err)
	}
	// A server nonce older than NonceTTL.
	h = c.Hello(core, t0)
	hr, _ = o.AcceptHello(h, NodeInfo{}, t0)
	late := t0.Add(NonceTTL + time.Second)
	cl, _ = c.Claim(h, hr, owner(), late)
	if _, err := o.AcceptClaim(cl, late); !errors.Is(err, ErrBadProof) {
		t.Errorf("late claim: %v", err)
	}
	// A claim for another core than the hello's.
	h = c.Hello(core, t0)
	hr, _ = o.AcceptHello(h, NodeInfo{}, t0)
	ow := owner()
	ow.InstanceID = "core-2"
	cl, _ = c.Claim(h, hr, ow, t0)
	if _, err := o.AcceptClaim(cl, t0); !errors.Is(err, ErrMalformed) {
		t.Errorf("other core: %v", err)
	}
}

func TestTamperedReplyIsRefused(t *testing.T) {
	o := newOffer(t)
	c, _ := NewClaimer(o.Code())
	h := c.Hello(core, t0)
	hr, _ := o.AcceptHello(h, NodeInfo{Hostname: "ns1"}, t0)
	hr.Node.Hostname = "evil"
	if err := c.CheckHelloReply(h, hr); !errors.Is(err, ErrBadProof) {
		t.Errorf("tampered hello reply: %v", err)
	}
	hr.Node.Hostname = "ns1"
	cl, _ := c.Claim(h, hr, owner(), t0)
	acc, err := o.AcceptClaim(cl, t0)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := acc.Reply("edns_0123abcd_secret", "0123abcd", "easyopen5gs-owner", NodeInfo{})
	r.TokenPrefix = "ffffffff"
	if _, err := c.OpenClaimReply(cl, r); !errors.Is(err, ErrBadProof) {
		t.Errorf("tampered claim reply: %v", err)
	}
}

func TestPeerErrorMatchesItsCode(t *testing.T) {
	err := error(&PeerError{Status: 410, Code: "owner.code_burnt"})
	if !errors.Is(err, ErrBurnt) || errors.Is(err, ErrExpired) {
		t.Error(err)
	}
}
