package core

import (
	"strings"
	"testing"

	"github.com/goccy/go-yaml"

	"github.com/Easy5GCore/EasyOpen5GS/internal/textmerge"
)

// siteL3ExtraPLMN is the full EasyIMS core serving PLMN 315-010 too, on
// tracking area 1, internet only.
func siteL3ExtraPLMN() (Site, HostFacts) {
	s, h := siteL3EasyIMSFull()
	s.Identity.ExtraPLMNs = []ExtraPLMN{{MCC: "315", MNC: "010", TACs: []int{1}, DNNs: []string{"internet"}}}
	return s, h
}

// siteL3ExtraPLMNs serves two more PLMNs: 315-010 on the primary's
// tracking areas (no TACs of its own) and 999-70 on TACs 2 and 3, with an
// AMF pointer and two slices.
func siteL3ExtraPLMNs() (Site, HostFacts) {
	s, h := siteL3EasyIMSFull()
	s.Identity.AMFPointer = 4
	s.Identity.Slices = []Slice{{SST: 1, SD: "000001"}, {SST: 1}}
	s.Identity.ExtraPLMNs = []ExtraPLMN{
		{MCC: "315", MNC: "010", DNNs: []string{"internet"}},
		{MCC: "999", MNC: "70", TACs: []int{2, 3}, DNNs: []string{"internet"}},
	}
	return s, h
}

func init() {
	goldenCases = append(goldenCases,
		fixture{"l3-extra-plmn", siteL3ExtraPLMN},
		fixture{"l3-extra-plmns", siteL3ExtraPLMNs},
	)
}

// liveIdentity is the identity of a core whose PLMN 315-010 was added by
// hand in the Advanced editor: MMEGI 2, MMEC 1, AMF region 2 set 1, TAC 1
// and the slices SST 1 SD 19cde1 and SST 1.
func liveIdentity(s *Site) {
	s.Identity.MCC, s.Identity.MNC = "001", "01"
	s.Identity.TACs = []int{1}
	s.Identity.MMEGID, s.Identity.MMECode = 2, 1
	s.Identity.AMFRegion, s.Identity.AMFSet, s.Identity.AMFPointer = 2, 1, 0
	s.Identity.Slices = []Slice{{SST: 1, SD: "19cde1"}, {SST: 1}}
}

// The hand edits, entry by entry: the plan's rendering of 315-010 must be
// exactly these lines, so adopting the PLMN in the plan changes nothing.
const (
	handMME = `  gummei:
    - plmn_id:
        - mcc: 001
          mnc: 01
        - mcc: 315
          mnc: 010
      mme_gid: 2
      mme_code: 1
  tai:
    - plmn_id:
        mcc: 001
        mnc: 01
      tac: 1
    - plmn_id:
        mcc: 315
        mnc: 010
      tac: 1
`
	// The older hand edit: one gummei entry per PLMN.
	oldHandMME = `  gummei:
    - plmn_id:
        mcc: 001
        mnc: 01
      mme_gid: 2
      mme_code: 1
    - plmn_id:
        mcc: 315
        mnc: 010
      mme_gid: 2
      mme_code: 1
  tai:
    - plmn_id:
        mcc: 001
        mnc: 01
      tac: 1
    - plmn_id:
        mcc: 315
        mnc: 010
      tac: 1
`
	handAMF = `  guami:
    - plmn_id:
        mcc: 001
        mnc: 01
      amf_id:
        region: 2
        set: 1
    - plmn_id:
        mcc: 315
        mnc: 010
      amf_id:
        region: 2
        set: 1
  tai:
    - plmn_id:
        mcc: 001
        mnc: 01
      tac: 1
    - plmn_id:
        mcc: 315
        mnc: 010
      tac: 1
  plmn_support:
    - plmn_id:
        mcc: 001
        mnc: 01
      s_nssai:
        - sst: 1
          sd: 19cde1
        - sst: 1
    - plmn_id:
        mcc: 315
        mnc: 010
      s_nssai:
        - sst: 1
          sd: 19cde1
        - sst: 1
`
	wantNRF = `  serving:  # 5G roaming requires PLMN in NRF
    - plmn_id:
        mcc: 001
        mnc: 01
    - plmn_id:
        mcc: 315
        mnc: 010
`
)

func TestExtraPLMNMatchesHandEdit(t *testing.T) {
	s, _ := siteL3ExtraPLMN()
	liveIdentity(&s)
	for path, want := range map[string]string{
		"/etc/open5gs/mme.yaml": handMME,
		"/etc/open5gs/amf.yaml": handAMF,
		"/etc/open5gs/nrf.yaml": wantNRF,
	} {
		if got := renderedFile(t, s, path); !strings.Contains(got, want) {
			t.Errorf("%s lacks the hand-edit blocks:\n%s\nrendered:\n%s", path, want, got)
		}
	}
}

// Adopting a PLMN added by hand merges cleanly: the live file (the last
// rendering plus the hand-added entries and an unrelated comment) and the
// new rendering made the same change, so the merge keeps the comment and
// reports no conflict. The MME's live block is either the condensed gummei
// (one entry, a list of PLMNs) or the older one entry per PLMN. Both merge
// without a conflict, but the older form does not come out clean: the
// three-way merge keeps the live 315-010 gummei entry next to the plan's
// condensed one (the lines it added by hand are not in the base, so it
// treats them as the user's own). The test records that.
func TestExtraPLMNAdoptsHandEdit(t *testing.T) {
	s, _ := siteL3EasyIMSFull()
	liveIdentity(&s)
	for _, c := range []struct{ name, path, block, primarySource string }{
		{"mme condensed gummei", "/etc/open5gs/mme.yaml", handMME, oldHandMME},
		{"mme separate gummei entries", "/etc/open5gs/mme.yaml", oldHandMME, oldHandMME},
		{"amf", "/etc/open5gs/amf.yaml", handAMF, handAMF},
	} {
		t.Run(c.name, func(t *testing.T) {
			base := renderedFile(t, s, c.path)
			// The primary-only block is the hand block without the 315-010 entries.
			primary := strings.Join(dropPLMN(strings.Split(c.primarySource, "\n"), "315"), "\n")
			if !strings.Contains(base, primary) {
				t.Fatalf("%s: the primary-only block is not in the base rendering:\n%s\nbase:\n%s", c.path, primary, base)
			}
			live := strings.Replace(base, primary, c.block, 1)
			live = strings.Replace(live, "\nlogger:\n", "\n# edited by hand\nlogger:\n", 1)

			n := s.Clone()
			n.Identity.ExtraPLMNs = []ExtraPLMN{{MCC: "315", MNC: "010", TACs: []int{1}, DNNs: []string{"internet"}}}
			next := renderedFile(t, n, c.path)
			got, conflicts := textmerge.Merge3(base, live, next)
			if len(conflicts) > 0 {
				t.Fatalf("%s: conflicts %v", c.path, conflicts)
			}
			want := strings.Replace(next, "\nlogger:\n", "\n# edited by hand\nlogger:\n", 1)
			if c.name == "mme separate gummei entries" {
				// Not clean: the old 315-010 entry stays as a second gummei entry.
				leftover := "      mme_code: 1\n    - plmn_id:\n        mcc: 315\n        mnc: 010\n      mme_gid: 2\n      mme_code: 1\n  tai:"
				if !strings.Contains(got, leftover) {
					t.Errorf("%s: expected the old 315-010 gummei entry to stay:\n%s", c.path, got)
				}
				return
			}
			if got != want {
				t.Errorf("%s: merge result differs:\n%s", c.path, firstDiff(want, got))
			}
		})
	}
}

// dropPLMN removes the list entries (a "- plmn_id:" line and the lines
// below it up to the next entry or key) whose MCC is mcc.
func dropPLMN(lines []string, mcc string) []string {
	var out []string
	for i := 0; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "- plmn_id:" && i+1 < len(lines) && strings.TrimSpace(lines[i+1]) == "mcc: "+mcc {
			ind := len(lines[i]) - len(strings.TrimLeft(lines[i], " "))
			j := i + 1
			for j < len(lines) && lines[j] != "" && len(lines[j])-len(strings.TrimLeft(lines[j], " ")) > ind {
				j++
			}
			i = j - 1
			continue
		}
		out = append(out, lines[i])
	}
	return out
}

// The NF files with several PLMNs stay plain YAML (no repeated key): the
// deploy's check and the Advanced editor parse them.
func TestExtraPLMNFilesParse(t *testing.T) {
	s, _ := siteL3ExtraPLMNs()
	for _, nf := range []string{"mme", "amf", "nrf"} {
		var v map[string]any
		if err := yaml.Unmarshal([]byte(renderedFile(t, s, "/etc/open5gs/"+nf+".yaml")), &v); err != nil {
			t.Errorf("%s.yaml: %v", nf, err)
		}
	}
}

func TestServedPLMNs(t *testing.T) {
	s, _ := siteL3ExtraPLMNs()
	got := ServedPLMNs(s)
	if len(got) != 3 || got[0].ID() != "001-01" || got[1].ID() != "315-010" || got[2].ID() != "999-70" {
		t.Fatalf("ServedPLMNs = %+v", got)
	}
	if len(got[1].TACs) != 1 || got[1].TACs[0] != 1 {
		t.Errorf("315-010 should take the primary's TACs, got %v", got[1].TACs)
	}
	if len(got[2].TACs) != 2 {
		t.Errorf("999-70 TACs = %v", got[2].TACs)
	}
}

func TestExtraPLMNClone(t *testing.T) {
	s, _ := siteL3ExtraPLMNs()
	c := s.Clone()
	c.Identity.ExtraPLMNs[1].TACs[0] = 9
	c.Identity.ExtraPLMNs[0].DNNs[0] = "other"
	if s.Identity.ExtraPLMNs[1].TACs[0] != 2 || s.Identity.ExtraPLMNs[0].DNNs[0] != "internet" {
		t.Error("Clone shares the additional PLMNs' lists")
	}
}

func TestValidateExtraPLMNs(t *testing.T) {
	extra := func(x ExtraPLMN) func(s *Site) {
		return func(s *Site) { s.Identity.ExtraPLMNs = []ExtraPLMN{x} }
	}
	ok := ExtraPLMN{MCC: "315", MNC: "010", DNNs: []string{"internet"}}
	with := func(f func(x *ExtraPLMN)) ExtraPLMN {
		x := ok
		x.DNNs = append([]string(nil), ok.DNNs...)
		f(&x)
		return x
	}
	tacs := func(n, from int) []int {
		var out []int
		for i := range n {
			out = append(out, from+i)
		}
		return out
	}
	cases := []struct {
		name  string
		base  func() (Site, HostFacts)
		mut   func(s *Site)
		field string // "" = clean
	}{
		{"internet only", siteL3EasyIMSFull, extra(ok), ""},
		{"own tacs", siteL3EasyIMSFull, extra(with(func(x *ExtraPLMN) { x.TACs = []int{1, 7} })), ""},
		{"two extras", siteL3ExtraPLMNs, func(*Site) {}, ""},
		{"mcc", siteL3EasyIMSFull, extra(with(func(x *ExtraPLMN) { x.MCC = "31" })), "identity.extra_plmns[0].mcc"},
		{"mnc", siteL3EasyIMSFull, extra(with(func(x *ExtraPLMN) { x.MNC = "0100" })), "identity.extra_plmns[0].mnc"},
		{"primary", siteL3EasyIMSFull, extra(with(func(x *ExtraPLMN) { x.MCC, x.MNC = "001", "01" })), "identity.extra_plmns[0]"},
		{"duplicate", siteL3EasyIMSFull, func(s *Site) { s.Identity.ExtraPLMNs = []ExtraPLMN{ok, ok} }, "identity.extra_plmns[1]"},
		{"ims on", siteL3EasyIMSFull, extra(with(func(x *ExtraPLMN) { x.IMS, x.DNNs = true, []string{"internet", "ims", "xcap"} })), ""},
		{"ims on without xcap (a warning)", siteL3EasyIMSFull, extra(with(func(x *ExtraPLMN) { x.IMS, x.DNNs = true, []string{"internet", "IMS"} })), ""},
		{"ims needs the ims dnn", siteL3EasyIMSFull, extra(with(func(x *ExtraPLMN) { x.IMS = true })), "identity.extra_plmns[0].dnns"},
		{"ims with the easyims settings off", siteL3EasyIMSFull, func(s *Site) {
			s.IMS.Enabled = false
			s.Identity.ExtraPLMNs = []ExtraPLMN{with(func(x *ExtraPLMN) { x.IMS, x.DNNs = true, []string{"internet", "ims"} })}
		}, "identity.extra_plmns[0].ims"},
		{"no dnn", siteL3EasyIMSFull, extra(with(func(x *ExtraPLMN) { x.DNNs = nil })), "identity.extra_plmns[0].dnns"},
		{"unknown dnn", siteL3EasyIMSFull, extra(with(func(x *ExtraPLMN) { x.DNNs = []string{"iot"} })), "identity.extra_plmns[0].dnns[0]"},
		{"ims dnn without ims", siteL3EasyIMSFull, extra(with(func(x *ExtraPLMN) { x.DNNs = []string{"internet", "ims"} })), "identity.extra_plmns[0].dnns[1]"},
		{"xcap dnn without ims", siteL3EasyIMSFull, extra(with(func(x *ExtraPLMN) { x.DNNs = []string{"internet", "xcap"} })), "identity.extra_plmns[0].dnns[1]"},
		{"dnn twice", siteL3EasyIMSFull, extra(with(func(x *ExtraPLMN) { x.DNNs = []string{"internet", "Internet"} })), "identity.extra_plmns[0].dnns[1]"},
		{"tac 0", siteL3EasyIMSFull, extra(with(func(x *ExtraPLMN) { x.TACs = []int{0} })), "identity.extra_plmns[0].tacs[0]"},
		{"tac 16 bits with 4g", siteL3EasyIMSFull, extra(with(func(x *ExtraPLMN) { x.TACs = []int{70000} })), "identity.extra_plmns[0].tacs[0]"},
		{"tac twice", siteL3EasyIMSFull, extra(with(func(x *ExtraPLMN) { x.TACs = []int{3, 3} })), "identity.extra_plmns[0].tacs[1]"},
		{"tacs per plmn", siteL3EasyIMSFull, extra(with(func(x *ExtraPLMN) { x.TACs = tacs(17, 1) })), "identity.extra_plmns[0].tacs"},
		{"tai total", siteL3EasyIMSFull, extra(with(func(x *ExtraPLMN) { x.TACs = tacs(16, 1) })), "identity.extra_plmns"},
		{"primary tacs", siteL3EasyIMSFull, func(s *Site) { s.Identity.TACs = tacs(17, 1) }, "identity.tacs"},
		{"too many with 5g", siteL3EasyIMSFull, func(s *Site) {
			for i := range 12 {
				s.Identity.ExtraPLMNs = append(s.Identity.ExtraPLMNs, ExtraPLMN{MCC: "315", MNC: "01" + string(rune('0'+i%10)), DNNs: []string{"internet"}})
			}
		}, "identity.extra_plmns"},
		{"too many with 4g only", siteL3EasyIMSFull, func(s *Site) {
			s.CoreType = Core4G
			for i := range 32 {
				s.Identity.ExtraPLMNs = append(s.Identity.ExtraPLMNs, ExtraPLMN{MCC: "315", MNC: "0" + string(rune('0'+i/10)) + string(rune('0'+i%10)), DNNs: []string{"internet"}})
			}
		}, "identity.extra_plmns"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, h := c.base()
			c.mut(&s)
			ps := Validate(s, h)
			if c.field == "" {
				if HasErrors(ps) {
					t.Fatalf("want clean, got %+v", ps)
				}
				return
			}
			for _, p := range ps {
				if p.Field == c.field && p.Severity == SeverityError {
					// Every message says what is wrong and why or what to do:
					// a statement, then a colon and its reason.
					if !strings.Contains(p.Message, ": ") || !strings.HasSuffix(p.Message, ".") {
						t.Errorf("message does not explain itself: %q", p.Message)
					}
					return
				}
			}
			t.Fatalf("no error at %s: %+v", c.field, ps)
		})
	}
}

// IMS on an additional PLMN warns when xcap is left out while the EasyIMS
// settings add it.
func TestExtraPLMNIMSWithoutXCAPWarns(t *testing.T) {
	s, h := siteL3ExtraPLMN()
	s.Identity.ExtraPLMNs[0].IMS = true
	s.Identity.ExtraPLMNs[0].DNNs = []string{"internet", "ims"}
	var warned bool
	for _, p := range Validate(s, h) {
		if p.Field == "identity.extra_plmns[0].dnns" && p.Severity == SeverityWarning && strings.Contains(p.Message, "xcap") {
			warned = true
		}
	}
	if !warned {
		t.Fatal("no xcap warning")
	}
	s.Identity.ExtraPLMNs[0].DNNs = append(s.Identity.ExtraPLMNs[0].DNNs, "xcap")
	for _, p := range Validate(s, h) {
		if strings.HasPrefix(p.Field, "identity.extra_plmns") {
			t.Errorf("unexpected %+v", p)
		}
	}
}

// IMS on an additional PLMN renders nothing of its own: the SMF's P-CSCF
// list, the PCRF's Rx and the MME's and AMF's IMS voice indication are the
// same for every PLMN (plmn.go), so every file is as with IMS off.
func TestExtraPLMNIMSRendersNothing(t *testing.T) {
	off, _ := siteL3ExtraPLMN()
	on := off.Clone()
	on.Identity.ExtraPLMNs[0].IMS = true
	on.Identity.ExtraPLMNs[0].DNNs = []string{"internet", "ims", "xcap"}
	a, err := Render(off)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Render(on)
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != len(b) {
		t.Fatalf("%d files with IMS off, %d with IMS on", len(a), len(b))
	}
	old := map[string]string{}
	for _, f := range a {
		old[f.Path] = f.Content
	}
	for _, f := range b {
		if old[f.Path] != f.Content {
			t.Errorf("%s changed with IMS on the additional PLMN", f.Path)
		}
	}
}

// The IMS zones EasyIMS may publish for an additional PLMN: only one with
// IMS on, only while the EasyIMS settings are on.
func TestExtraIMSZones(t *testing.T) {
	s, _ := siteL3ExtraPLMNs()
	if z := ExtraIMSZones(s); len(z) != 0 {
		t.Fatalf("IMS off on every additional PLMN: %v", z)
	}
	s.Identity.ExtraPLMNs[1].IMS = true
	z := ExtraIMSZones(s)
	want := []string{"ims.mnc070.mcc999.3gppnetwork.org"}
	if len(ParentZones(s)) > 0 {
		want = append(want, "ims.mnc070.mcc999.pub.3gppnetwork.org")
	}
	if strings.Join(z, " ") != strings.Join(want, " ") {
		t.Fatalf("zones %v, want %v", z, want)
	}
	s.IMS.Enabled = false
	if z := ExtraIMSZones(s); len(z) != 0 {
		t.Fatalf("EasyIMS settings off: %v", z)
	}
}

// The MME's one gummei lists 32 PLMNs (31 additional) with 4G only; with 5G
// on the AMF's 12 PLMNs (11 additional) are the limit.
func TestExtraPLMNLimits(t *testing.T) {
	if MaxExtraPLMNs(Core4G) != 31 || MaxExtraPLMNs(CoreBoth) != 11 || MaxExtraPLMNs(Core5G) != 11 {
		t.Fatalf("limits: 4g %d, both %d, 5g %d", MaxExtraPLMNs(Core4G), MaxExtraPLMNs(CoreBoth), MaxExtraPLMNs(Core5G))
	}
	s, h := siteL3EasyIMSFull()
	s.CoreType = Core5G
	for i := range 11 {
		s.Identity.ExtraPLMNs = append(s.Identity.ExtraPLMNs, ExtraPLMN{MCC: "315", MNC: "02" + string(rune('0'+i%10)), DNNs: []string{"internet"}})
	}
	s.Identity.ExtraPLMNs[10].MNC = "030"
	if ps := Validate(s, h); HasErrors(ps) {
		t.Fatalf("11 extra PLMNs in 5G: %+v", ps)
	}
}

// Adding 315-010 (TAC 1) changes exactly mme.yaml, amf.yaml and nrf.yaml
// against the same plan without it, and each file gains only 315-010 lines
// (no other rendered file mentions the PLMN, none loses a line).
func TestExtraPLMNTouchesOnlyMMEAMFNRF(t *testing.T) {
	with, _ := siteL3ExtraPLMN()
	without := with.Clone()
	without.Identity.ExtraPLMNs = nil
	a, err := Render(without)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Render(with)
	if err != nil {
		t.Fatal(err)
	}
	old := map[string]string{}
	for _, f := range a {
		old[f.Path] = f.Content
	}
	changed := map[string]bool{}
	for _, f := range b {
		if old[f.Path] != f.Content {
			changed[f.Path] = true
		}
	}
	want := map[string]bool{"/etc/open5gs/mme.yaml": true, "/etc/open5gs/amf.yaml": true, "/etc/open5gs/nrf.yaml": true}
	for p := range want {
		if !changed[p] {
			t.Errorf("%s did not change", p)
		}
	}
	for p := range changed {
		if !want[p] {
			t.Errorf("%s changed but should not: only the MME, AMF and NRF carry an additional PLMN", p)
		}
	}
	for _, f := range b {
		if !want[f.Path] && strings.Contains(f.Content, "315") && !strings.Contains(old[f.Path], "315") {
			t.Errorf("%s mentions 315 newly", f.Path)
		}
	}
}
