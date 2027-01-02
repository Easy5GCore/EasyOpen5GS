package link

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/provision"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func golden(t *testing.T, name string, v any) {
	t.Helper()
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, '\n')
	path := "testdata/" + name + ".golden.json"
	if *update {
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update)", err)
	}
	if !bytes.Equal(want, b) {
		t.Errorf("%s differs from the golden file (run with -update to accept):\n%s", name, b)
	}
}

func code(err error) string { return errorCode(err) }

var linkActor = audit.Actor{Type: "token", Name: "link:ims.example.net", IP: "192.0.2.10"}

func TestPairingCodeFormat(t *testing.T) {
	re := regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{4}(-[0-9A-HJKMNP-TV-Z]{4}){5}$`)
	seen := map[string]bool{}
	for range 200 {
		c := newCode()
		if !re.MatchString(c) {
			t.Fatalf("code %q", c)
		}
		if seen[c] {
			t.Fatal("repeated code")
		}
		seen[c] = true
	}
	c := "K7QF-9MZD-2WXC-HT4N-PV8R-6JLA"
	if !bytes.Equal(codeHash(c), codeHash(strings.ToLower(strings.ReplaceAll(c, "-", " ")))) {
		t.Error("normalisation: case and separators")
	}
	if !bytes.Equal(codeHash("0000-1111"), codeHash("OOOO-IlLi")) {
		t.Error("normalisation: Crockford aliases")
	}
}

func TestPin(t *testing.T) {
	ca := testCA(t)
	p, err := Pin(ca)
	if err != nil || !strings.HasPrefix(p, "sha256:") || len(p) != len("sha256:")+43 {
		t.Fatalf("pin %q %v", p, err)
	}
	if _, err := Pin([]byte("junk")); err == nil {
		t.Error("junk CA pinned")
	}
}

func TestUnitImpact(t *testing.T) {
	for _, c := range []struct{ unit, action, want string }{
		{"open5gs-smfd.service", "restart", ImpactDisruptive},
		{"open5gs-upfd.service", "restart", ImpactDisruptive},
		{"open5gs-mmed.service", "restart", ImpactDisruptive},
		{"open5gs-hssd.service", "restart", ImpactDisruptive},
		{"open5gs-pcrfd.service", "restart", ImpactBrief},
		{"open5gs-scpd.service", "restart", ImpactBrief},
		{"named.service", "restart", ImpactHitless},
		{"frr.service", "restart", ImpactHitless},
		{"open5gs-smfd.service", "start", ImpactHitless},
		{"open5gs-smfd.service", "none", ImpactNone},
		{"something-new.service", "restart", ImpactDisruptive},
	} {
		if got := UnitImpact(c.unit, c.action); got != c.want {
			t.Errorf("%s %s: %s, want %s", c.unit, c.action, got, c.want)
		}
	}
}

func TestValidate(t *testing.T) {
	s := testSite()
	m := testManifest(t)
	if errs, _ := Validate(m, s); len(errs) > 0 {
		t.Fatalf("fixture invalid: %+v", errs)
	}
	bad := func(name string, mut func(*IMSManifest), loc string) {
		t.Helper()
		x := testManifest(t)
		mut(&x)
		errs, _ := Validate(x, s)
		for _, e := range errs {
			if e.Location == loc {
				return
			}
		}
		t.Errorf("%s: no error at %s (%+v)", name, loc, errs)
	}
	bad("pcscf in a UE pool", func(m *IMSManifest) { m.PCSCF.IPv4 = []string{"10.45.0.9"} }, "body.pcscf.ipv4[0]")
	bad("pcscf in the service block", func(m *IMSManifest) { m.PCSCF.IPv4 = []string{"203.0.113.5"} }, "body.pcscf.ipv4[0]")
	bad("no pcscf", func(m *IMSManifest) { m.PCSCF.IPv4 = nil }, "body.pcscf.ipv4")
	bad("identity outside the domain", func(m *IMSManifest) { m.PCSCF.Identity = "pcscf.example.org" }, "body.pcscf.identity")
	bad("same AS", func(m *IMSManifest) { m.BGP.ASN = core.DefaultCoreASN }, "body.bgp.asn")
	bad("no AS", func(m *IMSManifest) { m.BGP.ASN = 0 }, "body.bgp.asn")
	bad("multihop without source", func(m *IMSManifest) { m.BGP.Multihop = 3 }, "body.bgp.update_source")
	bad("no ims DNN", func(m *IMSManifest) { m.DNNsRequested = m.DNNsRequested[1:] }, "body.dnns_requested")
	bad("bad MTU", func(m *IMSManifest) { m.DNNsRequested[0].MTU = 9000 }, "body.dnns_requested[0].mtu")
	bad("smsc not sip", func(m *IMSManifest) { m.SMSC.SIPURI = "http://x" }, "body.smsc.sip_uri")
	bad("networks overlap", func(m *IMSManifest) { m.Networks = []string{"10.45.0.0/16"} }, "body.networks[0]")
	bad("qos index", func(m *IMSManifest) { m.N5QoSProfiles[0].QoSIndex = 42 }, "body.n5_qos_profiles[0].qos_index")
	bad("loopback dns", func(m *IMSManifest) { m.DNS.Servers = []string{"127.0.0.1"} }, "body.dns.servers[0]")
	bad("schema", func(m *IMSManifest) { m.SchemaVer = 2 }, "body.schema")
}

func TestTargetSiteGolden(t *testing.T) {
	s := testSite()
	tg := TargetSite(s, testManifest(t), DefaultPolicy)
	if errs := core.Validate(tg, testHost()); core.HasErrors(errs) {
		t.Fatalf("target invalid: %+v", errs)
	}
	golden(t, "target-l3", map[string]any{"ims": tg.IMS, "dnns": tg.DNNs, "changes": siteChanges(&s, tg)})
	// Applying the same manifest again changes nothing.
	if again := TargetSite(tg, testManifest(t), DefaultPolicy); !sameSite(again, tg) {
		t.Error("TargetSite isn't idempotent")
	}
	// The policy refuses metrics.
	if TargetSite(s, testManifest(t), Policy{AutoApply: ImpactBrief}).IMS.ShareMetrics {
		t.Error("metrics shared against the policy")
	}
}

func TestCoreManifestGolden(t *testing.T) {
	s := TargetSite(testSite(), testManifest(t), DefaultPolicy)
	m := BuildCoreManifest(ManifestInput{Site: s, Deployed: true, Host: testHost(), InstanceID: "8d0c5a8e-3c1e-4a8e-9a43-1f0d6f5b2c11",
		UIURL: "https://core.example.net:8443/", Version: "1.0.0", Build: core.PackageBuildInfo("2.7.6"),
		BGPStates: map[string]string{"192.0.2.10": "Established"}, Now: time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC), Revision: 42})
	golden(t, "core-manifest-l3", m)
	h1 := ContentHash(m)
	m.GeneratedAt, m.BGP.Neighbors[0].State = "later", "Active"
	if ContentHash(m) != h1 {
		t.Error("time and session state changed the content hash")
	}
}

func TestPairAndSourceBinding(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	m := testManifest(t)
	mint, err := r.svc.Mint(ctx, MintRequest{}, "core.example.net:8443", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(mint.PairingLink, "eo5glink://core.example.net:8443?v=1&code=") || mint.Pin == "" {
		t.Fatalf("pairing link %q", mint.PairingLink)
	}
	peer := Peer{Kind: "easyims", InstanceID: m.InstanceID, Name: "ims.example.net", LinkAPI: []int{1}}
	res, err := r.svc.Pair(ctx, PairRequest{Code: mint.Code, Peer: peer, IMSManifest: &m}, "192.0.2.10")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.AllowedSources) != 1 || res.AllowedSources[0] != "192.0.2.10/32" {
		t.Errorf("allowed sources %v", res.AllowedSources)
	}
	tok := r.pr.tokens[r.link(t).TokenID]
	if !tok.opts.LinkScopes || len(tok.opts.AllowedSources) != 1 || tok.opts.AllowedSources[0] != "192.0.2.10/32" {
		t.Errorf("token options %+v", tok.opts)
	}
	if res.Plan == nil || res.Plan.Impact != ImpactDisruptive || res.Intent == nil || res.Intent.Revision != 17 {
		t.Fatalf("pair plan %+v intent %+v", res.Plan, res.Intent)
	}
	// A retry by the same instance within 10 minutes: the same answer.
	again, err := r.svc.Pair(ctx, PairRequest{Code: mint.Code, Peer: peer}, "192.0.2.10")
	if err != nil || again.Token != res.Token {
		t.Fatalf("retry: %v", err)
	}
	// Another instance with the used code: the uniform error.
	other := peer
	other.InstanceID = "another"
	if _, err := r.svc.Pair(ctx, PairRequest{Code: mint.Code, Peer: other}, "192.0.2.11"); code(err) != "link.code_invalid" {
		t.Errorf("used code by another instance: %v", err)
	}
	// Another instance with a fresh code: already linked.
	mint2, _ := r.svc.Mint(ctx, MintRequest{}, "core.example.net:8443", "admin")
	if _, err := r.svc.Pair(ctx, PairRequest{Code: mint2.Code, Peer: other}, "192.0.2.11"); code(err) != "link.already_linked" {
		t.Errorf("second EasyIMS: %v", err)
	}
}

func TestPairingBurnsAfterFiveFailures(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.svc.Pair(ctx, PairRequest{Code: "AAAA-AAAA-AAAA-AAAA-AAAA-AAAA"}, "192.0.2.10"); code(err) != "link.pairing_closed" {
		t.Errorf("no code minted: %v", err)
	}
	mint, _ := r.svc.Mint(ctx, MintRequest{}, "core.example.net:8443", "admin")
	for range 5 {
		if _, err := r.svc.Pair(ctx, PairRequest{Code: "AAAA-AAAA-AAAA-AAAA-AAAA-AAAA"}, "192.0.2.10"); code(err) != "link.code_invalid" {
			t.Fatalf("wrong code: %v", err)
		}
	}
	_, err := r.svc.Pair(ctx, PairRequest{Code: mint.Code, Peer: Peer{Kind: "easyims", InstanceID: "x", Name: "ims", LinkAPI: []int{1}}}, "192.0.2.10")
	if code(err) != "link.code_invalid" && code(err) != "link.pairing_closed" {
		t.Errorf("burnt code still works: %v", err)
	}
}

func TestRevokePairingCodes(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if res, err := r.svc.RevokeCodes(ctx, "", "admin"); err != nil || res.Revoked != 0 {
		t.Fatalf("nothing open: %+v %v", res, err)
	}
	mint, _ := r.svc.Mint(ctx, MintRequest{}, "core.example.net:8443", "admin")
	_, _ = r.svc.Mint(ctx, MintRequest{}, "core.example.net:8443", "admin")
	if v, _ := r.svc.View(ctx, ""); v.State != LinkPairing || !v.PairingOpen {
		t.Fatalf("before revoke: %s open=%v", v.State, v.PairingOpen)
	}
	res, err := r.svc.RevokeCodes(ctx, "", "admin")
	if err != nil || res.Revoked != 2 {
		t.Fatalf("revoke: %+v %v", res, err)
	}
	if v, _ := r.svc.View(ctx, ""); v.State != LinkUnlinked || v.PairingOpen {
		t.Errorf("after revoke: %s open=%v", v.State, v.PairingOpen)
	}
	peer := Peer{Kind: "easyims", InstanceID: "x", Name: "ims", LinkAPI: []int{1}}
	if _, err := r.svc.Pair(ctx, PairRequest{Code: mint.Code, Peer: peer}, "192.0.2.10"); code(err) != "link.code_invalid" && code(err) != "link.pairing_closed" {
		t.Errorf("revoked code still works: %v", err)
	}
	// A used code keeps its retry window: revoking doesn't touch it.
	m := testManifest(t)
	pr := r.pair(t, "192.0.2.10", &m)
	if res, _ := r.svc.RevokeCodes(ctx, "", "admin"); res.Revoked != 0 || pr.Token == "" {
		t.Errorf("used code revoked: %+v", res)
	}
}

func TestMintRefusesDisruptiveAutoApply(t *testing.T) {
	r := newRig(t)
	_, err := r.svc.Mint(context.Background(), MintRequest{Policy: &Policy{AutoApply: ImpactDisruptive}}, "core.example.net", "admin")
	if code(err) != "link.invalid" {
		t.Errorf("disruptive auto-apply accepted: %v", err)
	}
	_, err = r.svc.Mint(context.Background(), MintRequest{Scopes: []string{"config.write"}}, "core.example.net", "admin")
	if code(err) != "link.invalid" {
		t.Errorf("config.write granted: %v", err)
	}
}

func TestApplyRules(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	m := testManifest(t)
	res := r.pair(t, "192.0.2.10", &m)
	l := r.link(t)
	if _, err := r.svc.Apply(ctx, l, ApplyRequest{Expect: res.Plan.Expect}, "", linkActor); code(err) != "link.impact_not_acknowledged" {
		t.Fatalf("disruptive without acknowledgement: %v", err)
	}
	if _, err := r.svc.Apply(ctx, l, ApplyRequest{Expect: res.Plan.Expect, AcknowledgeImpact: ImpactBrief}, "", linkActor); code(err) != "link.impact_not_acknowledged" {
		t.Fatalf("disruptive acknowledged as brief: %v", err)
	}
	if _, err := r.svc.Apply(ctx, l, ApplyRequest{Expect: "0000", AcknowledgeImpact: ImpactDisruptive}, "", linkActor); code(err) != "link.stale_plan" {
		t.Fatalf("stale expect: %v", err)
	}
	ar, err := r.svc.Apply(ctx, l, ApplyRequest{Expect: res.Plan.Expect, AcknowledgeImpact: ImpactDisruptive}, "key-1", linkActor)
	if err != nil || ar.Status != ChangeRunning || ar.JobID == nil {
		t.Fatalf("apply: %+v %v", ar, err)
	}
	if d := r.core.deploys[0]; d.Req.Source != provision.SourceLink || d.Expect != res.Plan.Expect {
		t.Errorf("deploy request %+v", d.Req)
	}
	// The same Idempotency-Key returns the same change.
	ar2, err := r.svc.Apply(ctx, l, ApplyRequest{Expect: "whatever"}, "key-1", linkActor)
	if err != nil || ar2.ChangeID != ar.ChangeID {
		t.Fatalf("idempotent retry: %+v %v", ar2, err)
	}
	// Busy while it runs.
	if _, err := r.svc.Apply(ctx, l, ApplyRequest{Expect: res.Plan.Expect, AcknowledgeImpact: ImpactDisruptive}, "", linkActor); code(err) != "link.busy" {
		t.Errorf("second apply while running: %v", err)
	}
	r.jobs.finish(*ar.JobID, "succeeded")
	cv, err := r.svc.Change(ctx, l, ar.ChangeID)
	if err != nil || cv.Status != ChangeSucceeded || cv.CoreVersionID == nil || cv.DraftRebase != provision.RebaseNotNeeded {
		t.Fatalf("change after the job: %+v %v", cv, err)
	}
	l = r.link(t)
	if l.Applied == nil || l.Applied.Revision != 17 {
		t.Error("applied revision not recorded")
	}
	st, err := r.svc.Status(ctx, l)
	if err != nil || st.LinkState != LinkLinked || st.Drift != nil {
		t.Fatalf("status: %+v %v", st, err)
	}
	for _, c := range st.Checks {
		if c.Result == "fail" {
			t.Errorf("check %s failed: %s", c.ID, c.Detail)
		}
	}
	// In sync now: nothing to apply.
	iv, err := r.svc.Intent(ctx, l, false)
	if err != nil || !iv.InSync || iv.Plan != nil {
		t.Fatalf("intent after apply: %+v %v", iv, err)
	}
	// With no plan there is no expect: an in-sync apply still records it.
	if ar, err := r.svc.Apply(ctx, l, ApplyRequest{}, "", linkActor); err != nil || ar.Status != ChangeSucceeded || ar.JobID != nil {
		t.Fatalf("in-sync apply without expect: %+v %v", ar, err)
	}
}

func TestNetworkRisksWaitForCoreApproval(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.core.risks = []provision.Risk{{ID: "frr.bgp", Message: "adds a BGP neighbor"}}
	m := testManifest(t)
	res := r.pair(t, "192.0.2.10", &m)
	if !res.Plan.NeedsCoreApproval {
		t.Fatal("risky plan doesn't need the core's approval")
	}
	l := r.link(t)
	ar, err := r.svc.Apply(ctx, l, ApplyRequest{Expect: res.Plan.Expect, AcknowledgeImpact: ImpactDisruptive}, "", linkActor)
	if err != nil || ar.Status != ChangePending || ar.JobID != nil {
		t.Fatalf("risky apply: %+v %v", ar, err)
	}
	admin := audit.Actor{Type: "user", ID: 1, Name: "admin"}
	if _, err := r.svc.Approve(ctx, ar.ChangeID, nil, admin); code(err) != "core.risks_unacknowledged" {
		t.Fatalf("approve without the risks: %v", err)
	}
	ap, err := r.svc.Approve(ctx, ar.ChangeID, []string{"frr.bgp"}, admin)
	if err != nil || ap.Status != ChangeRunning {
		t.Fatalf("approve: %+v %v", ap, err)
	}
	if _, err := r.svc.Reject(ctx, ar.ChangeID, admin); code(err) != "link.not_pending" {
		t.Errorf("reject after approval: %v", err)
	}
}

func TestIMSAccessAndRestart(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	m := testManifest(t)
	res := r.pair(t, "192.0.2.10", &m)
	l := r.link(t)
	ar, _ := r.svc.Apply(ctx, l, ApplyRequest{Expect: res.Plan.Expect, AcknowledgeImpact: ImpactDisruptive}, "", linkActor)
	r.jobs.finish(*ar.JobID, "succeeded")
	_, _ = r.svc.Change(ctx, l, ar.ChangeID)
	l = r.link(t)

	// Nothing pending: no restart.
	rr, nothing, err := r.svc.RestartMobility(ctx, l, RestartRequest{AcknowledgeImpact: ImpactDisruptive}, "", linkActor)
	if err != nil || !nothing || rr.JobID != nil {
		t.Fatalf("restart with nothing pending: %+v %v", rr, err)
	}
	ia, err := r.svc.IMSAccess(ctx, l, IMSAccessRequest{IMSIs: []string{"001010000000001", "001010000000002", "001010000000009"}}, linkActor)
	if err != nil || ia.Added != 2 || ia.Failed != 1 || !ia.RestartRequired {
		t.Fatalf("ims-access: %+v %v", ia, err)
	}
	if got := r.subs.dnns["001010000000001"]; strings.Join(got, ",") != "internet,ims,xcap" {
		t.Errorf("sessions %v", got)
	}
	if _, _, err := r.svc.RestartMobility(ctx, l, RestartRequest{}, "", linkActor); code(err) != "link.impact_not_acknowledged" {
		t.Errorf("restart without acknowledgement: %v", err)
	}
	rr, _, err = r.svc.RestartMobility(ctx, l, RestartRequest{AcknowledgeImpact: ImpactDisruptive, Reason: "2 subscribers"}, "rk", linkActor)
	if err != nil || rr.JobID == nil {
		t.Fatalf("restart: %+v %v", rr, err)
	}
	// Within 60 s while it runs: coalesced.
	r.now = r.now.Add(20 * time.Second)
	rc, _, err := r.svc.RestartMobility(ctx, l, RestartRequest{AcknowledgeImpact: ImpactDisruptive, Force: true}, "", linkActor)
	if err != nil || !rc.Coalesced || *rc.JobID != *rr.JobID {
		t.Fatalf("coalesce: %+v %v", rc, err)
	}
	r.jobs.finish(*rr.JobID, "succeeded")
	if _, err := r.svc.Change(ctx, l, rr.ChangeID); err != nil {
		t.Fatal(err)
	}
	if r.link(t).PendingRestartSince != nil {
		t.Error("pending restart not cleared")
	}
	// Within 5 minutes of the last one: throttled.
	r.now = r.now.Add(time.Minute)
	_, _, err = r.svc.RestartMobility(ctx, r.link(t), RestartRequest{AcknowledgeImpact: ImpactDisruptive, Force: true}, "", linkActor)
	var e *Error
	if code(err) != "link.restart_throttled" || !asErr(err, &e) || e.RetryAfter <= 0 {
		t.Errorf("throttle: %v", err)
	}
	if r.core.restarts != 1 {
		t.Errorf("%d restarts", r.core.restarts)
	}
}

func asErr(err error, e **Error) bool {
	x, ok := err.(*Error)
	*e = x
	return ok
}

func TestSubscribersAndKeys(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.pair(t, "192.0.2.10", nil)
	l := r.link(t)
	p, err := r.svc.Subscribers(ctx, l, SubscriberQuery{Limit: 1})
	if err != nil || len(p.Items) != 1 || p.NextCursor == "" || p.Total != 2 || !strings.HasPrefix(p.Items[0].Digest, "hm1:") || p.Items[0].KeyType != "opc" {
		t.Fatalf("page 1: %+v %v", p, err)
	}
	p2, err := r.svc.Subscribers(ctx, l, SubscriberQuery{Limit: 1, Cursor: p.NextCursor})
	if err != nil || len(p2.Items) != 1 || p2.NextCursor != "" || p2.Items[0].IMSI == p.Items[0].IMSI {
		t.Fatalf("page 2: %+v %v", p2, err)
	}
	k, err := r.svc.Keys(ctx, l, KeysRequest{IMSIs: []string{"001010000000001", "001010000000002"}}, linkActor)
	if err != nil || len(k.Items) != 1 || len(k.Missing) != 1 || k.Items[0].AMF != "8000" {
		t.Fatalf("keys: %+v %v", k, err)
	}
}

func TestUnpairDetachRevokes(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	m := testManifest(t)
	r.pair(t, "192.0.2.10", &m)
	l := r.link(t)
	if owner := r.svc.Owner(ctx); owner != "link:"+l.ID {
		t.Errorf("owner %q", owner)
	}
	ur, err := r.svc.Unpair(ctx, l, UnpairRequest{Mode: "detach"}, linkActor, false)
	if err != nil || ur.State != LinkUnlinked {
		t.Fatalf("detach: %+v %v", ur, err)
	}
	if !r.pr.tokens[l.TokenID].revoked {
		t.Error("token not revoked")
	}
	if _, err := r.svc.LinkFor(ctx, l.PrincipalID); code(err) != "link.token_revoked" {
		t.Errorf("after detach: %v", err)
	}
	if r.svc.Owner(ctx) != "" {
		t.Error("still owned after detach")
	}
}

func TestUnpairRemoveNeedsReview(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	m := testManifest(t)
	res := r.pair(t, "192.0.2.10", &m)
	l := r.link(t)
	ar, _ := r.svc.Apply(ctx, l, ApplyRequest{Expect: res.Plan.Expect, AcknowledgeImpact: ImpactDisruptive}, "", linkActor)
	r.jobs.finish(*ar.JobID, "succeeded")
	_, _ = r.svc.Change(ctx, l, ar.ChangeID)
	ur, err := r.svc.Unpair(ctx, l, UnpairRequest{Mode: "remove"}, linkActor, false)
	if err != nil || ur.Plan == nil || ur.State != LinkLinked || ur.Plan.Impact != ImpactDisruptive {
		t.Fatalf("remove review: %+v %v", ur, err)
	}
	ur2, err := r.svc.Unpair(ctx, l, UnpairRequest{Mode: "remove", AcknowledgeImpact: ImpactDisruptive, Expect: ur.Plan.Expect}, linkActor, false)
	if err != nil || ur2.JobID == nil {
		t.Fatalf("remove: %+v %v", ur2, err)
	}
	if r.pr.tokens[l.TokenID].revoked {
		t.Error("token revoked before the removal finished")
	}
	r.jobs.finish(*ur2.JobID, "succeeded")
	_, _ = r.svc.Change(ctx, nil, ur2.ChangeID)
	if !r.pr.tokens[l.TokenID].revoked {
		t.Error("token not revoked after the removal")
	}
	if r.core.applied.IMS.Enabled {
		t.Error("IMS still on")
	}
}

func TestOverrideBlocksLinkWrites(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.pair(t, "192.0.2.10", nil)
	on := true
	if _, err := r.svc.UpdateSettings(ctx, PeerEasyIMS, Settings{Override: &on}, audit.Actor{Name: "admin"}); err != nil {
		t.Fatal(err)
	}
	if r.svc.Owner(ctx) != "local" {
		t.Error("owner not local")
	}
	if _, err := r.svc.PutIntent(ctx, r.link(t), testManifest(t), "", false); code(err) != "link.overridden" {
		t.Errorf("intent while overridden: %v", err)
	}
}

func TestPlmnMismatch(t *testing.T) {
	r := newRig(t)
	r.pair(t, "192.0.2.10", nil)
	m := testManifest(t)
	m.PLMN.MNC = "02"
	if _, err := r.svc.PutIntent(context.Background(), r.link(t), m, "", false); code(err) != "link.plmn_mismatch" {
		t.Errorf("PLMN mismatch: %v", err)
	}
}

// A link without an IMS manifest (EasyIMS only reads subscribers) leaves the
// core's IMS settings editable; storing an intent hands them to the link.
func TestSubscribersOnlyLinkOwnership(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.pair(t, "192.0.2.10", nil)
	l := r.link(t)
	if owner := r.svc.Owner(ctx); owner != "" {
		t.Errorf("intent-less link owns the IMS settings: %q", owner)
	}
	if st := r.svc.state(ctx, l); st != LinkSubscribersOnly {
		t.Errorf("state %q, want %q", st, LinkSubscribersOnly)
	}
	if _, err := r.svc.PutIntent(ctx, l, testManifest(t), "", false); err != nil {
		t.Fatal(err)
	}
	l = r.link(t)
	if owner := r.svc.Owner(ctx); owner != "link:"+l.ID {
		t.Errorf("owner with an intent %q", owner)
	}
	if st := r.svc.state(ctx, l); st == LinkSubscribersOnly {
		t.Error("link with an intent still subscribers_only")
	}
}
