package provision

import (
	"strings"
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/chronyconf"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

// The NTP service address gets UDP 123 open to everyone (base stations are
// wherever the RAN is) and nothing else; without one, nothing is opened.
// Its chrony file belongs to the chrony component.
func TestBindingsNTP(t *testing.T) {
	h := labHost()
	s := siteL3(h)
	core.Normalize(&s)
	ntp := func(s core.Site) []network.Binding {
		var out []network.Binding
		for _, b := range Bindings(s) {
			if strings.HasPrefix(b.UsedBy, "Chrony NTP") {
				out = append(out, b)
			}
		}
		return out
	}
	if got := ntp(s); len(got) != 0 {
		t.Fatalf("no NTP address: %v", got)
	}
	l3 := s.Network.L3
	l3.NTPAddress = core.NTPAllocate(l3.Block, "", l3.NFAddresses, l3.DNSAddress, "")
	got := ntp(s)
	if len(got) != 1 || got[0].Address != l3.NTPAddress || got[0].Proto != "udp" || got[0].Ports != "123" || got[0].From != network.FromAny {
		t.Fatalf("NTP binding %+v (address %s)", got, l3.NTPAddress)
	}
	if component(core.NTPChronyFile) != "chrony" || core.NTPChronyFile != chronyconf.NTPRoleFile {
		t.Errorf("the NTP chrony file is the chrony component's (%s)", core.NTPChronyFile)
	}
}
