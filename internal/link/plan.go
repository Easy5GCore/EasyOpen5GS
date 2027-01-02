package link

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/provision"
)

// Impact classes, from least to most disruptive.
const (
	ImpactNone       = "none"
	ImpactHitless    = "hitless"
	ImpactBrief      = "brief"
	ImpactDisruptive = "disruptive"
)

var impactRank = map[string]int{ImpactNone: 0, ImpactHitless: 1, ImpactBrief: 2, ImpactDisruptive: 3}

// worse returns the more disruptive of two impact classes.
func worse(a, b string) string {
	if impactRank[b] > impactRank[a] {
		return b
	}
	return a
}

// atMost reports whether impact a is no worse than b.
func atMost(a, b string) bool { return impactRank[a] <= impactRank[b] }

// briefUnits restart without dropping a UE: policy and SBI plumbing.
var briefUnits = []string{"open5gs-pcrfd", "open5gs-pcfd", "open5gs-scpd", "open5gs-nrfd", "open5gs-bsfd", "open5gs-seppd"}

// hitlessUnits are host services whose restart no session notices.
var hitlessUnits = []string{"named", "bind9", "systemd-resolved", "frr", "nftables", "easyopen5gs-nat", "systemd-sysctl",
	"prometheus", "easyopen5gs-dns-ready"}

// UnitImpact classifies a unit action. Unknown units are disruptive (fail
// safe).
func UnitImpact(unit, action string) string {
	if action == "" || action == provision.ActNone || action == provision.ActReapply {
		return ImpactNone
	}
	name := strings.TrimSuffix(unit, ".service")
	switch {
	case slices.Contains(hitlessUnits, name):
		return ImpactHitless
	case action == provision.ActStart:
		// Starting a unit that isn't running drops nothing.
		return ImpactHitless
	case slices.Contains(briefUnits, name):
		return ImpactBrief
	}
	return ImpactDisruptive
}

// unitWhy explains a unit's impact in words.
func unitWhy(unit, impact string) string {
	name := strings.TrimSuffix(unit, ".service")
	switch impact {
	case ImpactDisruptive:
		switch name {
		case "open5gs-smfd", "open5gs-upfd", "open5gs-sgwcd", "open5gs-sgwud":
			return name + " restarts: every data session on this core drops and the phones reconnect"
		case "open5gs-mmed", "open5gs-amfd":
			return name + " restarts: every attached phone re-attaches (seconds); calls in progress drop"
		case "open5gs-hssd", "open5gs-udmd", "open5gs-udrd", "open5gs-ausfd", "open5gs-nssfd":
			return name + " restarts: attaches and registrations fail while it restarts (seconds); registered phones stay"
		}
		return name + " restarts: sessions may drop"
	case ImpactBrief:
		return name + " restarts: policy sessions reset; calls in progress may lose their dedicated bearer until the next re-INVITE"
	case ImpactHitless:
		return name + ": no session or call is affected"
	}
	return ""
}

// Change is one field the plan changes.
type Change struct {
	Path   string `json:"path" example:"ims.pcscf"`
	Before any    `json:"before"`
	After  any    `json:"after"`
	Text   string `json:"text" example:"Hand the P-CSCF 192.0.2.70 to UEs on ims"`
}

// PlanUnit is a service the plan acts on, with its impact.
type PlanUnit struct {
	Unit   string `json:"unit" example:"open5gs-smfd.service"`
	Action string `json:"action" enum:"start,restart,reload,stop,none" example:"restart"`
	Impact string `json:"impact" enum:"none,hitless,brief,disruptive" example:"disruptive"`
	Reason string `json:"reason"`
}

// PlanFile is a file the plan writes.
type PlanFile struct {
	Path     string `json:"path" example:"/etc/open5gs/smf.yaml"`
	Status   string `json:"status" enum:"new,changed,unchanged,delete" example:"changed"`
	Original string `json:"original,omitempty" required:"false" doc:"?include=diffs: the live file (secrets masked)"`
	Modified string `json:"modified,omitempty" required:"false" doc:"?include=diffs: the new file"`
}

// PlanNetwork is the host network change.
type PlanNetwork struct {
	Summary []string         `json:"summary"`
	Risks   []provision.Risk `json:"risks" doc:"Network risks: only the core's administrator may accept them (the change waits as pending_approval)"`
}

// Problem is a plan problem (core.Problem).
type Problem = core.Problem

// Plan is what applying an intent would do on the core.
type Plan struct {
	ID                string        `json:"id" example:"lp_01JFX3P0AZ"`
	Expect            string        `json:"expect" example:"2f6d0c4e9a1b7c33" doc:"Hash of the plan in force, the target and the preview: send it to apply"`
	Impact            string        `json:"impact" enum:"none,hitless,brief,disruptive" doc:"The worst unit impact"`
	Changes           []Change      `json:"changes"`
	Units             []PlanUnit    `json:"units"`
	Files             []PlanFile    `json:"files"`
	Network           PlanNetwork   `json:"network"`
	Problems          []Problem     `json:"problems" doc:"Error problems block the apply (link.plan_has_errors)"`
	Warnings          []Warning     `json:"warnings"`
	NeedsCoreApproval bool          `json:"needs_core_approval" doc:"The change waits for the core's administrator (network risks, or the policy says so)"`
	ManifestAfter     *CoreManifest `json:"manifest_after,omitempty" required:"false" doc:"The core manifest as it will be once applied (EasyIMS derives its half from it)"`
}

// planFromPreview turns a core preview into a link plan.
func planFromPreview(pv *provision.Preview, expect string, diffs bool) *Plan {
	pl := &Plan{Expect: expect, Impact: ImpactNone, Changes: []Change{}, Units: []PlanUnit{}, Files: []PlanFile{},
		Network:  PlanNetwork{Summary: append([]string{}, pv.Network.Summary...), Risks: append([]provision.Risk{}, pv.Network.Risks...)},
		Problems: []Problem{}, Warnings: []Warning{}}
	if len(expect) >= 10 {
		pl.ID = "lp_" + expect[:10]
	}
	for _, u := range pv.Units {
		if u.Action == provision.ActNone || u.Action == provision.ActReapply {
			continue
		}
		imp := UnitImpact(u.Unit, u.Action)
		reason := u.Reason
		if w := unitWhy(u.Unit, imp); w != "" {
			reason = w + " (" + u.Reason + ")"
		}
		pl.Units = append(pl.Units, PlanUnit{Unit: u.Unit, Action: u.Action, Impact: imp, Reason: reason})
		pl.Impact = worse(pl.Impact, imp)
	}
	for _, f := range append(append([]provision.PreviewFile{}, pv.Files...), pv.Network.Files...) {
		if f.Status == provision.StatusUnchanged {
			continue
		}
		pf := PlanFile{Path: f.Path, Status: f.Status}
		if diffs {
			pf.Original, pf.Modified = f.Original, f.Modified
		}
		pl.Files = append(pl.Files, pf)
	}
	if len(pv.Network.Files) > 0 || len(pv.Network.Summary) > 0 {
		// FRR is reloaded with frr-reload (a delta), nftables likewise.
		pl.Impact = worse(pl.Impact, ImpactHitless)
	}
	pl.Problems = append(pl.Problems, pv.Problems...)
	return pl
}

// siteChanges lists what the link changes between two sites, in words:
// the ims sub-document's fields and the DNNs.
func siteChanges(before *core.Site, after core.Site) []Change {
	out := []Change{}
	var b core.Site
	if before != nil {
		b = before.Clone()
		core.Normalize(&b)
	}
	a := after.Clone()
	core.Normalize(&a)
	b.IMS.ManagedBy, a.IMS.ManagedBy = "", ""
	bm, am := toMap(b.IMS), toMap(a.IMS)
	keys := []string{}
	for k := range am {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if !reflect.DeepEqual(bm[k], am[k]) {
			out = append(out, Change{Path: "ims." + k, Before: bm[k], After: am[k], Text: imsText(k, am[k])})
		}
	}
	for i, d := range a.DNNs {
		var old *core.DNN
		for j := range b.DNNs {
			if strings.EqualFold(b.DNNs[j].Name, d.Name) {
				old = &b.DNNs[j]
			}
		}
		path := fmt.Sprintf("dnns[%d]", i)
		switch {
		case old == nil:
			nat := "no NAT"
			if d.NAT {
				nat = "NAT toward the internet only"
			}
			out = append(out, Change{Path: path, Before: nil, After: d,
				Text: fmt.Sprintf("Add the %s DNN (%s, %s, announced to EasyIMS)", d.Name, d.Subnet, nat)})
		case !reflect.DeepEqual(*old, d):
			out = append(out, Change{Path: path, Before: *old, After: d, Text: dnnText(*old, d)})
		}
	}
	return out
}

func toMap(v any) map[string]any {
	b, _ := json.Marshal(v)
	m := map[string]any{}
	_ = json.Unmarshal(b, &m)
	return m
}

func imsText(k string, v any) string {
	switch k {
	case "enabled":
		return "Work next to EasyIMS"
	case "pcscf":
		return fmt.Sprintf("Hand the P-CSCF %v to UEs on the IMS DNN", v)
	case "pcscf_identity", "pcscf_address", "pcscf_port":
		return "Peer the PCRF with the P-CSCF on Rx"
	case "n5":
		return "N5: open the SCP to EasyIMS's P-CSCF (5G voice QoS, PCF qosVoNR)"
	case "xcap":
		return "The xcap DNN for Ut"
	case "sms_over_ims":
		return fmt.Sprintf("HSS sms_over_ims = %v", v)
	case "aaa_peers":
		return "Diameter peers to the ePDG's AAA in the HSS (SWx) and SMF (S6b)"
	case "share_metrics":
		return fmt.Sprintf("Share the NF metrics with EasyIMS: %v", v)
	case "dns":
		return fmt.Sprintf("Delegate the IMS zones to EasyIMS's DNS %v", v)
	case "bgp":
		if m, ok := v.(map[string]any); ok {
			return fmt.Sprintf("EasyIMS as BGP neighbor %v (AS %v)", m["address"], m["remote_asn"])
		}
	case "networks", "sources":
		return "EasyIMS's addresses: firewall and NAT exemption"
	}
	return "ims." + k
}

func dnnText(old, d core.DNN) string {
	var parts []string
	if old.NAT != d.NAT {
		parts = append(parts, fmt.Sprintf("NAT %t", d.NAT))
	}
	if old.Announce != d.Announce {
		parts = append(parts, fmt.Sprintf("announced to EasyIMS %t", d.Announce))
	}
	if old.MTU != d.MTU {
		parts = append(parts, fmt.Sprintf("MTU %d", d.MTU))
	}
	if !slices.Equal(old.DNS, d.DNS) {
		parts = append(parts, "UE DNS "+strings.Join(d.DNS, ", "))
	}
	if old.Purpose != d.Purpose {
		parts = append(parts, "purpose "+d.Purpose)
	}
	if len(parts) == 0 {
		parts = append(parts, "changed")
	}
	return "The " + d.Name + " DNN: " + strings.Join(parts, "; ")
}
