package link

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
)

const dnsInstance = "6c1e2d3f-4a5b-4c6d-8e7f-90a1b2c3d4e5"

func dnsPeer() Peer {
	return Peer{Kind: PeerEasyDNS, InstanceID: dnsInstance, Name: "dns.example.net", LinkAPI: []int{1}}
}

// pairDNS mints an EasyDNS code and pairs from src.
func (r *rig) pairDNS(t *testing.T, src string) *PairResult {
	t.Helper()
	ctx := context.Background()
	mint, err := r.svc.Mint(ctx, MintRequest{PeerKind: PeerEasyDNS}, "core.example.net:8443", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(mint.PairingLink, "&kind=easydns") || mint.PeerKind != PeerEasyDNS || !slices.Equal(mint.Scopes, []string{"link.peer", "dns.read"}) {
		t.Fatalf("easydns pairing link %q kind %q scopes %v", mint.PairingLink, mint.PeerKind, mint.Scopes)
	}
	res, err := r.svc.Pair(ctx, PairRequest{Code: mint.Code, Peer: dnsPeer()}, src)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func (r *rig) linkOf(t *testing.T, kind string) *Link {
	t.Helper()
	l, err := r.store.ActiveLink(context.Background(), kind)
	if err != nil {
		t.Fatalf("%s link: %v", kind, err)
	}
	return l
}

// An EasyIMS link and an EasyDNS link coexist; each kind still has one.
func TestPeerKindsCoexist(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	m := testManifest(t)
	r.pair(t, "192.0.2.10", &m)
	r.pairDNS(t, "192.0.2.53")

	ims, dns := r.linkOf(t, PeerEasyIMS), r.linkOf(t, PeerEasyDNS)
	if ims.ID == dns.ID || ims.PrincipalID == dns.PrincipalID {
		t.Fatalf("the links share an ID or a principal: %s/%d %s/%d", ims.ID, ims.PrincipalID, dns.ID, dns.PrincipalID)
	}
	// Each principal resolves to its own link.
	for _, l := range []*Link{ims, dns} {
		got, err := r.svc.LinkFor(ctx, l.PrincipalID)
		if err != nil || got.ID != l.ID {
			t.Errorf("LinkFor(%d) = %v, %v; want %s", l.PrincipalID, got, err, l.ID)
		}
	}
	// The EasyDNS account: its own name and role, link.peer and dns.read.
	acct := r.pr.account(dns.PrincipalID)
	if acct.Name != "link:dns-dns.example.net" || !slices.Equal(acct.Roles, []string{auth.RoleDNSLink}) {
		t.Errorf("easydns account %+v", acct)
	}
	if tok := r.pr.tokens[dns.TokenID]; !slices.Equal(tok.opts.Perms, []auth.Permission{auth.PermLinkPeer, auth.PermDNSRead}) ||
		!slices.Equal(tok.opts.AllowedSources, []string{"192.0.2.53/32"}) {
		t.Errorf("easydns token %+v", tok.opts)
	}
	if acct := r.pr.account(ims.PrincipalID); acct.Name != "link:ims.example.net" || !slices.Equal(acct.Roles, []string{auth.RoleIMSLink}) {
		t.Errorf("easyims account %+v", acct)
	}

	h, err := r.svc.Hello(ctx)
	if err != nil || !h.Linked || !slices.Equal(h.LinkedKinds, []string{PeerEasyIMS, PeerEasyDNS}) {
		t.Errorf("hello: linked %v kinds %v (%v)", h.Linked, h.LinkedKinds, err)
	}
	vi, _ := r.svc.View(ctx, PeerEasyIMS)
	vd, _ := r.svc.View(ctx, PeerEasyDNS)
	if vi.LinkID != ims.ID || vi.PeerKind != PeerEasyIMS || vd.LinkID != dns.ID || vd.PeerKind != PeerEasyDNS || vd.State != LinkLinked {
		t.Errorf("views: ims %s/%s dns %s/%s/%s", vi.LinkID, vi.PeerKind, vd.LinkID, vd.PeerKind, vd.State)
	}
	// The EasyIMS link still owns the IMS settings.
	if o := r.svc.Owner(ctx); o != "link:"+ims.ID {
		t.Errorf("owner %q", o)
	}

	// A second EasyDNS: 409, and the EasyIMS link is untouched.
	mint, _ := r.svc.Mint(ctx, MintRequest{PeerKind: PeerEasyDNS}, "core.example.net:8443", "admin")
	other := dnsPeer()
	other.InstanceID, other.Name = "another", "dns2.example.net"
	if _, err := r.svc.Pair(ctx, PairRequest{Code: mint.Code, Peer: other}, "192.0.2.54"); code(err) != "link.already_linked" {
		t.Errorf("second EasyDNS: %v", err)
	}
	// A second EasyIMS: 409 too.
	mint, _ = r.svc.Mint(ctx, MintRequest{}, "core.example.net:8443", "admin")
	if _, err := r.svc.Pair(ctx, PairRequest{Code: mint.Code, Peer: Peer{Kind: PeerEasyIMS, InstanceID: "another", Name: "ims2", LinkAPI: []int{1}}}, "192.0.2.11"); code(err) != "link.already_linked" {
		t.Errorf("second EasyIMS: %v", err)
	}

	// Unlinking one leaves the other.
	if _, err := r.svc.Unpair(ctx, dns, UnpairRequest{Mode: "remove"}, audit.Actor{Name: "admin"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.LinkFor(ctx, dns.PrincipalID); code(err) != "link.token_revoked" {
		t.Errorf("unlinked EasyDNS: %v", err)
	}
	if l := r.linkOf(t, PeerEasyIMS); l.ID != ims.ID || l.State == StateUnlinked {
		t.Errorf("EasyIMS link after the EasyDNS unlink: %+v", l)
	}
	if !r.pr.account(dns.PrincipalID).Disabled || r.pr.account(ims.PrincipalID).Disabled {
		t.Errorf("disabled accounts: %+v", r.pr.accounts)
	}
	// A new EasyDNS may pair again.
	r.pairDNS(t, "192.0.2.53")
}

// A code pairs only its own kind; the EasyDNS link has no IMS part.
func TestPeerKindIsolation(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	imsCode, _ := r.svc.Mint(ctx, MintRequest{}, "core.example.net:8443", "admin")
	dnsCode, _ := r.svc.Mint(ctx, MintRequest{PeerKind: PeerEasyDNS}, "core.example.net:8443", "admin")
	if strings.Contains(imsCode.PairingLink, "kind=") || imsCode.PeerKind != PeerEasyIMS {
		t.Errorf("easyims pairing link %q kind %q", imsCode.PairingLink, imsCode.PeerKind)
	}
	imsPeer := Peer{Kind: PeerEasyIMS, InstanceID: "2b7f1e0a-58e4-4f0f-8a5e-0d4b1f6c9e77", Name: "ims.example.net", LinkAPI: []int{1}}
	if _, err := r.svc.Pair(ctx, PairRequest{Code: imsCode.Code, Peer: dnsPeer()}, "192.0.2.53"); code(err) != "link.code_invalid" {
		t.Errorf("easydns with an easyims code: %v", err)
	}
	if _, err := r.svc.Pair(ctx, PairRequest{Code: dnsCode.Code, Peer: imsPeer}, "192.0.2.10"); code(err) != "link.code_invalid" {
		t.Errorf("easyims with an easydns code: %v", err)
	}
	if _, err := r.svc.Pair(ctx, PairRequest{Code: dnsCode.Code, Peer: Peer{Kind: "easyfoo", InstanceID: "x", Name: "x", LinkAPI: []int{1}}}, "192.0.2.10"); code(err) != "link.invalid" {
		t.Errorf("unknown kind: %v", err)
	}
	m := testManifest(t)
	if _, err := r.svc.Pair(ctx, PairRequest{Code: dnsCode.Code, Peer: dnsPeer(), IMSManifest: &m}, "192.0.2.53"); code(err) != "link.invalid" {
		t.Errorf("easydns with an IMS manifest: %v", err)
	}
	// A mismatch doesn't spend the code: each still pairs its own kind.
	if _, err := r.svc.Pair(ctx, PairRequest{Code: imsCode.Code, Peer: imsPeer}, "192.0.2.10"); err != nil {
		t.Fatalf("easyims code after a mismatch: %v", err)
	}
	if _, err := r.svc.Pair(ctx, PairRequest{Code: dnsCode.Code, Peer: dnsPeer()}, "192.0.2.53"); err != nil {
		t.Fatalf("easydns code after a mismatch: %v", err)
	}
	// Scopes and policy: EasyDNS gets dns.read only, never an IMS scope.
	if _, err := r.svc.Mint(ctx, MintRequest{PeerKind: PeerEasyDNS, Scopes: []string{"subscribers.read"}}, "core.example.net", "admin"); code(err) != "link.invalid" {
		t.Errorf("easydns with subscribers.read: %v", err)
	}
	if _, err := r.svc.Mint(ctx, MintRequest{Scopes: []string{"dns.read"}}, "core.example.net", "admin"); code(err) != "link.invalid" {
		t.Errorf("easyims with dns.read: %v", err)
	}
	if _, err := r.svc.Mint(ctx, MintRequest{PeerKind: "easyfoo"}, "core.example.net", "admin"); code(err) != "link.invalid" {
		t.Errorf("unknown peer kind: %v", err)
	}
	dns := r.linkOf(t, PeerEasyDNS)
	if _, err := r.svc.UpdateSettings(ctx, PeerEasyDNS, Settings{Policy: &Policy{AutoApply: ImpactNone}}, audit.Actor{Name: "admin"}); code(err) != "link.invalid" {
		t.Errorf("easydns policy: %v", err)
	}
	if l, err := r.svc.UpdateSettings(ctx, PeerEasyDNS, Settings{AllowedSources: []string{"192.0.2.53/32", "192.0.2.54/32"}}, audit.Actor{Name: "admin"}); err != nil || l.ID != dns.ID {
		t.Errorf("easydns sources: %v", err)
	}
	if ims := r.linkOf(t, PeerEasyIMS); len(ims.AllowedSources) != 1 {
		t.Errorf("the EasyDNS sources reached the EasyIMS link: %v", ims.AllowedSources)
	}
	// The EasyDNS link's status: linked, its own checks and the DNS revision.
	r.now = r.now.Add(time.Minute)
	if _, err := r.svc.Heartbeat(ctx, dns, HeartbeatRequest{SentAt: r.now}); err != nil {
		t.Fatal(err)
	}
	st, err := r.svc.Status(ctx, dns)
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, c := range st.Checks {
		ids = append(ids, c.ID)
	}
	if st.LinkState != LinkLinked || st.PeerKind != PeerEasyDNS || st.DNSRevision == nil || st.DNSETag == "" ||
		!slices.Equal(ids, []string{"core.deployed", "dns.manifest", "time.skew"}) {
		t.Errorf("easydns status %s %s rev %v etag %q checks %v", st.LinkState, st.PeerKind, st.DNSRevision, st.DNSETag, ids)
	}
	if st, _ := r.svc.Status(ctx, r.linkOf(t, PeerEasyIMS)); st.PeerKind != PeerEasyIMS || st.DNSRevision != nil {
		t.Errorf("easyims status kind %s dns revision %v", st.PeerKind, st.DNSRevision)
	}
	// Rotating the EasyDNS token keeps its scopes.
	if _, err := r.svc.RotateToken(ctx, dns); err != nil {
		t.Fatal(err)
	}
	if tok := r.pr.tokens[r.linkOf(t, PeerEasyDNS).TokenID]; !slices.Equal(tok.opts.Perms, []auth.Permission{auth.PermLinkPeer, auth.PermDNSRead}) {
		t.Errorf("rotated easydns token %+v", tok.opts)
	}
}

func (p *fakePrincipals) account(id uint64) auth.ServiceAccount {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, a := range p.accounts {
		if a.ID == id {
			return a
		}
	}
	return auth.ServiceAccount{}
}

// DELETE /link/pairing-codes?kind= revokes only that kind's open pairing
// links; without kind every kind's.
func TestRevokeCodesPerKind(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	mintKind := func(kind string) {
		t.Helper()
		if _, err := r.svc.Mint(ctx, MintRequest{PeerKind: kind}, "core.example.net:8443", "admin"); err != nil {
			t.Fatal(err)
		}
	}
	mintKind(PeerEasyIMS)
	mintKind(PeerEasyDNS)
	if res, err := r.svc.RevokeCodes(ctx, PeerEasyDNS, "admin"); err != nil || res.Revoked != 1 {
		t.Fatalf("revoke easydns: %v %v", res, err)
	}
	if v, _ := r.svc.View(ctx, PeerEasyIMS); v.State != LinkPairing {
		t.Errorf("easyims after revoking easydns codes: %s", v.State)
	}
	if v, _ := r.svc.View(ctx, PeerEasyDNS); v.State != LinkUnlinked {
		t.Errorf("easydns after revoking its codes: %s", v.State)
	}
	if _, err := r.svc.RevokeCodes(ctx, "bind9", "admin"); code(err) != "link.invalid" {
		t.Errorf("unknown kind: %v", err)
	}
	mintKind(PeerEasyDNS)
	if res, _ := r.svc.RevokeCodes(ctx, "", "admin"); res.Revoked != 2 {
		t.Errorf("revoke all: %d", res.Revoked)
	}
}
