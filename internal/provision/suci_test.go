package provision

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/paulmataruso/easyopen5gs/internal/core"
	"github.com/paulmataruso/easyopen5gs/internal/jobs"
	"github.com/paulmataruso/easyopen5gs/internal/suci"
)

func testKey(t *testing.T, id int, s suci.Scheme, retired bool, age time.Duration) core.SUCIKey {
	t.Helper()
	k, err := suci.Generate(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	return core.SUCIKey{ID: id, Scheme: int(s), PublicKey: k.Public().Hex(), Created: time.Now().Add(-age).UTC(),
		Source: core.SUCISourceGenerated, Retired: retired}
}

func siteWith(keys ...core.SUCIKey) core.Site {
	s := core.Site{CoreType: core.CoreBoth}
	s.SUCI.Keys = keys
	return s
}

func TestRollbackSUCI(t *testing.T) {
	k1 := testKey(t, 1, suci.ProfileA, false, 3*time.Hour)
	k2 := testKey(t, 2, suci.ProfileB, false, 3*time.Hour)
	k3 := testKey(t, 3, suci.ProfileA, false, time.Hour)
	k2r := k2
	k2r.Retired = true

	// Version had 1 and 2 active; since then 3 was added and 2 retired:
	// rolling back loads 1 and 2 again and keeps 3, retired.
	cur := siteWith(k1, k2r, k3)
	got := rollbackSUCI(siteWith(k1, k2), &cur)
	byID := map[int]core.SUCIKey{}
	for _, k := range got.SUCI.Keys {
		byID[k.ID] = k
	}
	if len(byID) != 3 || byID[1].Retired || byID[2].Retired || !byID[3].Retired || byID[3].PublicKey != k3.PublicKey {
		t.Fatalf("rollback keys %+v", got.SUCI.Keys)
	}

	// A version from before keys were managed keeps today's keys as they are.
	got = rollbackSUCI(siteWith(), &cur)
	if !sameSUCI(got.SUCI, cur.SUCI) {
		t.Fatalf("pre-SUCI version: %+v", got.SUCI.Keys)
	}

	// A key deleted since (absent today) stays deleted; a key whose ID was
	// reused with other material is today's key, retired.
	k4old := testKey(t, 4, suci.ProfileA, false, 5*time.Hour)
	k4new := testKey(t, 4, suci.ProfileA, false, time.Minute)
	cur = siteWith(k1, k4new)
	got = rollbackSUCI(siteWith(k1, k2, k4old), &cur)
	if len(got.SUCI.Keys) != 2 || got.SUCI.Keys[1].PublicKey != k4new.PublicKey || !got.SUCI.Keys[1].Retired || got.SUCI.Keys[0].Retired {
		t.Fatalf("reused/deleted: %+v", got.SUCI.Keys)
	}

	// Nothing deployed: the target as it is.
	if got := rollbackSUCI(siteWith(k1), nil); len(got.SUCI.Keys) != 1 {
		t.Fatal("no current plan")
	}
}

func TestDeletedSUCIKeys(t *testing.T) {
	k1 := testKey(t, 1, suci.ProfileA, false, time.Hour)
	k2 := testKey(t, 2, suci.ProfileB, true, time.Hour)
	k3 := testKey(t, 3, suci.ProfileB, false, time.Hour)
	before := siteWith(k1, k2, k3)
	// 2 (retired) and 3 (active: never deleted by a deployment) dropped.
	got := deletedSUCIKeys(&before, siteWith(k1))
	if len(got) != 1 || got[0].ID != 2 {
		t.Fatalf("deleted %+v", got)
	}
	if deletedSUCIKeys(nil, siteWith()) != nil {
		t.Fatal("nothing before")
	}
}

func TestCarrySUCI(t *testing.T) {
	d := siteWith(testKey(t, 5, suci.ProfileA, false, 0))
	a := siteWith(testKey(t, 1, suci.ProfileA, false, 0))
	in := siteWith(testKey(t, 9, suci.ProfileB, false, 0)) // a client's keys: ignored
	carrySUCI(stored{Site: d, Saved: true, Applied: &a}, &in)
	if len(in.SUCI.Keys) != 1 || in.SUCI.Keys[0].ID != 5 {
		t.Fatalf("saved draft: %+v", in.SUCI.Keys)
	}
	carrySUCI(stored{Applied: &a}, &in)
	if len(in.SUCI.Keys) != 1 || in.SUCI.Keys[0].ID != 1 {
		t.Fatalf("applied: %+v", in.SUCI.Keys)
	}
	carrySUCI(stored{}, &in)
	if len(in.SUCI.Keys) != 0 {
		t.Fatal("nothing yet")
	}
}

func TestEnsureSUCIFallback(t *testing.T) {
	// With a plan in force that has keys, a key-less site takes them (no
	// secret store needed).
	p := &Provisioner{}
	a := siteWith(testKey(t, 1, suci.ProfileA, false, 0), testKey(t, 2, suci.ProfileB, false, 0))
	s := siteWith()
	changed, err := p.ensureSUCI(context.Background(), &s, &a)
	if err != nil || !changed || !sameSUCI(s.SUCI, a.SUCI) {
		t.Fatalf("fallback: %v %v %+v", changed, err, s.SUCI.Keys)
	}
	if changed, _ := p.ensureSUCI(context.Background(), &s, nil); changed {
		t.Fatal("a site with keys changed")
	}
	// Without keys anywhere it generates, which needs the secret store.
	empty := siteWith()
	if _, err := p.ensureSUCI(context.Background(), &empty, nil); err == nil {
		t.Fatal("generated without a secret store")
	}
}

func TestSUCIView(t *testing.T) {
	act := testKey(t, 1, suci.ProfileA, false, 5*time.Hour)
	old := testKey(t, 2, suci.ProfileB, false, 6*time.Hour)
	ret := testKey(t, 3, suci.ProfileA, true, 7*time.Hour)
	gone := testKey(t, 4, suci.ProfileB, true, 8*time.Hour)
	back := testKey(t, 5, suci.ProfileB, true, 9*time.Hour)
	applied := siteWith(act, old, ret, gone, back)

	oldRetiring := old
	oldRetiring.Retired = true
	backAgain := back
	backAgain.Retired = false
	fresh := testKey(t, 6, suci.ProfileB, false, 0)
	draft := siteWith(act, oldRetiring, ret, backAgain, fresh) // 4 deleted
	st := stored{Site: draft, Saved: true, Applied: &applied, Deployed: true}

	out := &SUCIState{}
	suciView(out, st, &draft, map[int]bool{1: true, 2: true, 3: true, 4: true, 5: true, 6: true})
	want := map[int]string{1: "active", 2: "retiring", 3: "retired", 4: "deleting", 5: "reinstating", 6: "new"}
	if len(out.Keys) != len(want) {
		t.Fatalf("keys %+v", out.Keys)
	}
	for _, k := range out.Keys {
		if k.Status != want[k.ID] {
			t.Errorf("key %d: %s, want %s", k.ID, k.Status, want[k.ID])
		}
		if k.Path == "" || k.PublicKeyPEM == "" || k.Fingerprint == "" || (k.Profile == "B") != (k.PublicKeyUncompressed != "") {
			t.Errorf("key %d view %+v", k.ID, k)
		}
	}
	if !out.DraftDiffers || out.OtherChanges {
		t.Fatalf("differs %v other %v", out.DraftDiffers, out.OtherChanges)
	}
	// New SIMs get the newest key the deployed UDM loads: 2 is retiring and
	// 6 not deployed, so 1.
	if out.SIMKey == nil || out.SIMKey.ID != 1 {
		t.Fatalf("sim key %+v", out.SIMKey)
	}
	if out.NextID != 7 {
		t.Fatalf("next id %d", out.NextID)
	}
	if ks := simKeys(out.Keys); len(ks) != 1 || ks[0].ID != 1 {
		t.Fatalf("sim keys %+v", ks)
	}

	// Same keys in the draft as in force: nothing to deploy; another
	// change in the draft is reported.
	same := applied.Clone()
	same.Identity.MCC = "999"
	out = &SUCIState{}
	suciView(out, stored{Site: same, Saved: true, Applied: &applied, Deployed: true}, &same, nil)
	if out.DraftDiffers || !out.OtherChanges {
		t.Fatalf("same keys: differs %v other %v", out.DraftDiffers, out.OtherChanges)
	}
}

func TestPickSUCIID(t *testing.T) {
	d := siteWith(testKey(t, 1, suci.ProfileA, false, 0))
	a := siteWith(testKey(t, 2, suci.ProfileB, false, 0))
	st := stored{Applied: &a}
	if id, err := pickSUCIID(0, st, &d); err != nil || id != 3 {
		t.Fatalf("next: %d %v", id, err)
	}
	for _, id := range []int{1, 2} {
		var se *SUCIError
		if _, err := pickSUCIID(id, st, &d); !errors.As(err, &se) || se.Status != 409 {
			t.Fatalf("id %d in use: %v", id, err)
		}
	}
	var se *SUCIError
	if _, err := pickSUCIID(255, st, &d); !errors.As(err, &se) || se.Status != 422 {
		t.Fatalf("255: %v", err)
	}
	if id, err := pickSUCIID(200, st, &d); err != nil || id != 200 {
		t.Fatalf("200: %d %v", id, err)
	}
}

func TestWithSUCISteps(t *testing.T) {
	steps := []jobs.Step{{Name: "Check installed software"}, {Name: "Write configuration files"}, {Name: "Start the core services"}, {Name: "Refresh the firewall"}}
	p := &Provisioner{}
	got := p.withSUCISteps(steps, DeployRequest{}, stored{}, &plan{})
	names := make([]string, len(got))
	for i, s := range got {
		names[i] = s.Name
	}
	want := []string{"Check installed software", "Write configuration files", "Write the SUCI home-network keys", "Start the core services", "Refresh the firewall", "Remove deleted SUCI keys"}
	if len(names) != len(want) {
		t.Fatalf("steps %v", names)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("steps %v", names)
		}
	}
}

func TestSUCIPlaceholderHasNoSecret(t *testing.T) {
	k, _ := suci.Generate(suci.ProfileB, nil)
	file, _ := k.MarshalOpen5GS()
	e := core.SUCIKey{ID: 3, Scheme: 2, PublicKey: k.Public().Hex()}
	ph := suciPlaceholder(e)
	if len(ph) == 0 || containsAny(ph, "PRIVATE KEY", string(file[40:80])) {
		t.Fatalf("placeholder %q", ph)
	}
}

func containsAny(s string, subs ...string) bool {
	for _, x := range subs {
		if x != "" && len(s) >= len(x) {
			for i := 0; i+len(x) <= len(s); i++ {
				if s[i:i+len(x)] == x {
					return true
				}
			}
		}
	}
	return false
}

func TestSUCICurrent(t *testing.T) {
	k := testKey(t, 1, suci.ProfileA, false, 0)
	old := siteWith()
	draft := siteWith(k)
	if c := suciCurrent(stored{Applied: &old, Site: draft, Saved: true}); c == nil || len(c.SUCI.Keys) != 1 {
		t.Fatal("pre-SUCI plan in force: the draft's keys")
	}
	withKeys := siteWith(k, testKey(t, 2, suci.ProfileB, false, 0))
	if c := suciCurrent(stored{Applied: &withKeys, Site: draft, Saved: true}); len(c.SUCI.Keys) != 2 {
		t.Fatal("the plan in force's keys first")
	}
	if c := suciCurrent(stored{}); c != nil {
		t.Fatal("nothing")
	}
}
