package provision

import (
	"slices"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

// The EasyDNS fields of the plan (dns.mode, dns.servers, dns.recursive and
// dns.bgp) change only through the DNS page's handover and the EasyDNS
// adoption (internal/api/easydns_*.go), which deploy the plan in force and
// keep the draft. A draft saved before them would otherwise still say
// "local": deploying it from Core setup would quietly take the core's DNS
// back from EasyDNS. So, like the SUCI keys, the draft always carries the
// plan in force's EasyDNS fields: on every read of the stored plan and on
// every save (PUT /core/site never changes them).

// carryEasyDNS replaces s's EasyDNS fields with the plan in force's (none
// before the first deployment).
func carryEasyDNS(applied *core.Site, s *core.Site) {
	if applied == nil {
		return
	}
	a := applied.DNS
	s.DNS.Mode, s.DNS.Recursive = a.Mode, a.Recursive
	s.DNS.Servers = slices.Clone(a.Servers)
	s.DNS.BGP = slices.Clone(a.BGP)
}

// withEasyDNSOfApplied is st with a saved draft's EasyDNS fields taken
// from the plan in force.
func withEasyDNSOfApplied(st stored) stored {
	if st.Saved && st.Applied != nil {
		st.Site = st.Site.Clone()
		carryEasyDNS(st.Applied, &st.Site)
	}
	return st
}
