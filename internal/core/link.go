package core

import (
	"fmt"
	"slices"
	"strings"
)

// Exported views the EasyIMS link's core manifest is built from
// (internal/link). Each takes a site as stored and normalizes a copy.

// NATExempt are the destinations UE traffic reaches without NAT while the
// IMS sub-document is on: every EasyIMS address and prefix (CIDR).
func NATExempt(s Site) []string {
	s = s.Clone()
	Normalize(&s)
	return natExempt(s)
}

// ParentZones are the PLMN domains whose ims subdomain BIND delegates to
// EasyIMS's DNS (private and public), none without EasyIMS's DNS.
func ParentZones(s Site) []string {
	s = s.Clone()
	Normalize(&s)
	return parentZones(s)
}

// ExtraIMSZones are the IMS home domains of the additional PLMNs with IMS
// on (identity.extra_plmns[].ims, while the EasyIMS settings are on):
// ims.mnc<MNC>.mcc<MCC>.3gppnetwork.org for each (TS 23.003 13.2: a SIM
// without an ISIM derives its home domain from its IMSI), and with them,
// when the core delegates the primary's ims subdomains (ParentZones), the
// public ims.mnc<MNC>.mcc<MCC>.pub zone of each (the XCAP root, TS 23.003
// 13.9). EasyIMS serves them as additional home domains; the core serves
// none of them itself.
func ExtraIMSZones(s Site) []string {
	s = s.Clone()
	Normalize(&s)
	if !imsOn(s) {
		return nil
	}
	pub := len(parentZones(s)) > 0
	var out []string
	for _, p := range s.Identity.ExtraPLMNs {
		if !p.IMS {
			continue
		}
		d := fmt.Sprintf("mnc%s.mcc%s.3gppnetwork.org", mnc3(p.MNC), p.MCC)
		out = append(out, "ims."+d)
		if pub {
			out = append(out, "ims."+strings.Replace(d, ".3gppnetwork.org", ".pub.3gppnetwork.org", 1))
		}
	}
	return out
}

// NFAddress is where nf's role listens ("" when the NF is unknown or has
// no address).
func NFAddress(s Site, nf, role string) string {
	s = s.Clone()
	Normalize(&s)
	a, err := newAddrMap(s).addr(nf, role)
	if err != nil {
		return ""
	}
	return a
}

// RolePort is a role's port (sbi 7777, diameter 3868, metrics 9090, ...).
func RolePort(role string) int { return rolePorts[role] }

// IMSMetricsNFs are the NFs whose metrics EasyIMS reads.
func IMSMetricsNFs() []string { return slices.Clone(imsMetricsNFs) }

// IMSMetricsShared reports whether nf's metrics listen where EasyIMS can
// read them (shared, L3).
func IMSMetricsShared(s Site, nf string) bool {
	s = s.Clone()
	Normalize(&s)
	return imsMetrics(s, nf)
}

// RxPeer reports whether the PCRF peers with EasyIMS's P-CSCF on Rx.
func RxPeer(s Site) bool {
	s = s.Clone()
	Normalize(&s)
	return rxPeer(s)
}

// Has4G and Has5G report what a core type runs.
func Has4G(coreType string) bool { return has4G(coreType) }

// Has5G reports whether the core type runs the 5GC.
func Has5G(coreType string) bool { return has5G(coreType) }
