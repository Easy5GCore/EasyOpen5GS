package provision

import (
	"strings"
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/chronyconf"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

// The NTP service address gets UDP 123 (NTP) and TCP 4460 (NTS key
// establishment) open to everyone (base stations are wherever the RAN is)
// and nothing else; without one, nothing is opened.
// Its chrony file belongs to the chrony component.
func TestBindingsNTP(t *testing.T) {
	h := labHost()
	s := siteL3(h)
	core.Normalize(&s)
	ntp := func(s core.Site) []network.Binding {
		var out []network.Binding
		for _, b := range Bindings(s) {
			if strings.HasPrefix(b.UsedBy, "Chrony NT") {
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
	if len(got) != 2 || got[0].Address != l3.NTPAddress || got[0].Proto != "udp" || got[0].Ports != "123" || got[0].From != network.FromAny ||
		got[1].Address != l3.NTPAddress || got[1].Proto != "tcp" || got[1].Ports != "4460" || got[1].From != network.FromAny {
		t.Fatalf("NTP bindings %+v (address %s)", got, l3.NTPAddress)
	}
	if component(core.NTPChronyFile) != "chrony" || core.NTPChronyFile != chronyconf.NTPRoleFile {
		t.Errorf("the NTP chrony file is the chrony component's (%s)", core.NTPChronyFile)
	}
}

// The preview says whether chrony restarts to serve the NTP address or to
// stop serving it.
func TestNTPRestartReason(t *testing.T) {
	h := labHost()
	s := siteL3(h)
	core.Normalize(&s)
	if r := ntpRestartReason(s); !strings.HasPrefix(r, "stops serving") {
		t.Errorf("no address: %q", r)
	}
	l3 := s.Network.L3
	l3.NTPAddress = core.NTPAllocate(l3.Block, "", l3.NFAddresses, l3.DNSAddress, "")
	if r := ntpRestartReason(s); !strings.Contains(r, "serves the NTP service address "+l3.NTPAddress) {
		t.Errorf("with %s: %q", l3.NTPAddress, r)
	}
}
