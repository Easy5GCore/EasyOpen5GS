package provision

import (
	"testing"

	"github.com/paulmataruso/easyopen5gs/internal/core"
)

func linkSites() (core.Site, core.Site) {
	h := core.HostFacts{
		Interfaces: []core.HostIf{
			{Name: "lo", Kind: "loopback", Addresses: []string{"127.0.0.1/8"}, Up: true},
			{Name: "eth0", Kind: "ethernet", MAC: "bc:24:11:00:00:10", Addresses: []string{"198.51.100.20/24"}, Up: true},
		},
		DefaultInterface: "eth0", MgmtAddress: "198.51.100.20/24",
	}
	base := core.Defaults(h)
	base.DNNs = []core.DNN{{Name: "internet", Subnet: "10.45.0.0/24", DNS: []string{"9.9.9.9"}, MTU: 1400, NAT: true}}
	core.Normalize(&base)
	deployed := base.Clone()
	ims := core.IMSDefaults(deployed)
	ims.PCSCF, ims.DNS = []string{"192.0.2.70"}, "192.0.2.72"
	ims.BGP.Address = "198.51.100.10"
	core.ApplyIMS(&deployed, ims)
	return base, deployed
}

func TestPlanExpectStable(t *testing.T) {
	base, target := linkSites()
	pv := &Preview{Units: []UnitAction{{Unit: "open5gs-smfd.service", Action: ActRestart}}}
	a := planExpect(&base, &plan{site: target, preview: pv})
	if b := planExpect(&base, &plan{site: target, preview: pv}); a != b || len(a) != 16 {
		t.Fatalf("expect %q %q", a, b)
	}
	// Ownership isn't part of the plan.
	owned := target.Clone()
	owned.IMS.ManagedBy = "link:lnk_X"
	if planExpect(&base, &plan{site: owned, preview: pv}) != a {
		t.Error("managed_by changed the expect")
	}
	// The plan in force, the target and the preview each change it.
	if planExpect(&target, &plan{site: target, preview: pv}) == a {
		t.Error("another plan in force, same expect")
	}
	if planExpect(&base, &plan{site: base, preview: pv}) == a {
		t.Error("another target, same expect")
	}
	if planExpect(&base, &plan{site: target, preview: &Preview{}}) == a {
		t.Error("another preview, same expect")
	}
}

func TestRebaseIMS(t *testing.T) {
	base, deployed := linkSites()
	// A draft that only changed something else gets the IMS DNNs and ims.
	draft := base.Clone()
	draft.DNNs[0].MTU = 1300
	got, res, _ := rebaseIMS(draft, deployed, draft.IMS)
	if res != RebaseOK || !got.IMS.Enabled || len(got.DNNs) != len(deployed.DNNs) || got.DNNs[0].MTU != 1300 {
		t.Fatalf("rebase: %s %+v", res, got.DNNs)
	}
	// The draft holds the ims DNN with another pool: conflict, untouched.
	clash := base.Clone()
	clash.DNNs = append(clash.DNNs, core.DNN{Name: core.DefaultIMSDNN, Subnet: "10.99.0.0/24", MTU: 1400})
	got, res, why := rebaseIMS(clash, deployed, clash.IMS)
	if res != RebaseConflict || why == "" || got.IMS.Enabled {
		t.Errorf("pool clash: %s %q", res, why)
	}
	// The draft NATs the ims DNN: conflict.
	nat := base.Clone()
	for _, d := range deployed.DNNs {
		if d.Purpose == core.DNNPurposeIMS {
			d.NAT = true
			nat.DNNs = append(nat.DNNs, d)
		}
	}
	if _, res, _ := rebaseIMS(nat, deployed, nat.IMS); res != RebaseConflict {
		t.Errorf("NATed ims DNN: %s", res)
	}
}
