package core

import (
	"strings"
	"testing"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/paulmataruso/easyopen5gs/internal/suci"
)

func suciKey(t *testing.T, id int, s suci.Scheme, retired bool) SUCIKey {
	t.Helper()
	k, err := suci.Generate(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	return SUCIKey{ID: id, Scheme: int(s), PublicKey: k.Public().Hex(), Created: time.Now().UTC(), Source: SUCISourceGenerated, Retired: retired}
}

func renderedUDM(t *testing.T, s Site) string {
	t.Helper()
	files, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Path == "/etc/open5gs/udm.yaml" {
			return f.Content
		}
	}
	t.Fatal("no udm.yaml")
	return ""
}

func TestUDMRendersActiveSUCIKeys(t *testing.T) {
	s, _ := site5GL3()
	s.SUCI.Keys = []SUCIKey{
		suciKey(t, 1, suci.ProfileA, false),
		suciKey(t, 2, suci.ProfileB, false),
		suciKey(t, 7, suci.ProfileA, true),
	}
	out := renderedUDM(t, s)
	var doc struct {
		UDM struct {
			HNet []struct {
				ID     int    `yaml:"id"`
				Scheme int    `yaml:"scheme"`
				Key    string `yaml:"key"`
			} `yaml:"hnet"`
			SBI map[string]any `yaml:"sbi"`
		} `yaml:"udm"`
	}
	if err := yaml.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("udm.yaml: %v\n%s", err, out)
	}
	h := doc.UDM.HNet
	if len(h) != 2 || h[0].ID != 1 || h[0].Scheme != 1 || h[0].Key != "/etc/open5gs/hnet/eo5gs-hnet-1-x25519.key" ||
		h[1].ID != 2 || h[1].Scheme != 2 || h[1].Key != "/etc/open5gs/hnet/eo5gs-hnet-2-secp256r1.key" {
		t.Fatalf("hnet %+v\n%s", h, out)
	}
	if doc.UDM.SBI == nil {
		t.Fatalf("sbi lost:\n%s", out)
	}
	for _, pkg := range []string{"curve25519-", "secp256r1-"} {
		if strings.Contains(out, "/hnet/"+pkg) {
			t.Fatalf("udm.yaml still names a packaged sample key:\n%s", out)
		}
	}
	if strings.Contains(out, "eo5gs-hnet-7-") {
		t.Fatal("a retired key is loaded")
	}
}

func TestValidateSUCI(t *testing.T) {
	s, _ := site5GL3()
	if ps := ValidateSUCI(s); !HasErrors(ps) {
		t.Fatal("a 5G core without keys must not validate")
	}
	s.SUCI.Keys = []SUCIKey{suciKey(t, 1, suci.ProfileA, false), suciKey(t, 2, suci.ProfileB, true)}
	if ps := ValidateSUCI(s); HasErrors(ps) {
		t.Fatalf("valid keys: %+v", ps)
	}
	bad := s.Clone()
	bad.SUCI.Keys = append(bad.SUCI.Keys, suciKey(t, 1, suci.ProfileB, false))
	bad.SUCI.Keys = append(bad.SUCI.Keys, SUCIKey{ID: 255, Scheme: 1, PublicKey: s.SUCI.Keys[0].PublicKey})
	bad.SUCI.Keys = append(bad.SUCI.Keys, SUCIKey{ID: 9, Scheme: 3})
	bad.SUCI.Keys = append(bad.SUCI.Keys, SUCIKey{ID: 10, Scheme: 2, PublicKey: "abcd"})
	// The Open5GS package's curve25519-1.key.
	bad.SUCI.Keys = append(bad.SUCI.Keys, SUCIKey{ID: 11, Scheme: 1, PublicKey: "e421686f6fb2d70e3fa28d940494095686c3179fef53514667a6ed106b8a7d3d"})
	ps := ValidateSUCI(bad)
	want := map[string]bool{"suci.keys[2].id": false, "suci.keys[3].id": false, "suci.keys[4].scheme": false, "suci.keys[5].public_key": false, "suci.keys[6]": false}
	for _, p := range ps {
		if _, ok := want[p.Field]; ok {
			want[p.Field] = true
		}
	}
	for f, seen := range want {
		if !seen {
			t.Errorf("no problem for %s (got %+v)", f, ps)
		}
	}
	// All retired on a 5G core: refused. A 4G core needs none.
	allRetired := s.Clone()
	for i := range allRetired.SUCI.Keys {
		allRetired.SUCI.Keys[i].Retired = true
	}
	if !HasErrors(ValidateSUCI(allRetired)) {
		t.Fatal("every key retired must not validate on 5G")
	}
	allRetired.CoreType = Core4G
	if HasErrors(ValidateSUCI(allRetired)) {
		t.Fatal("a 4G core needs no SUCI key")
	}
	// Clone copies the keys.
	c := s.Clone()
	c.SUCI.Keys[0].Retired = true
	if s.SUCI.Keys[0].Retired {
		t.Fatal("Clone shares the keys")
	}
}
