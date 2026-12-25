package easydns

import (
	"encoding/json"
	"testing"
)

// A node that left a pair still holds the other node's model: its live
// addresses win, and the pair link is proposed after the loopback.
func TestLiveAddressesWinOverACopiedModel(t *testing.T) {
	var st NetworkState
	raw := `{"model":{"interfaces":[{"name":"ens19","kind":"ethernet","addresses":["198.51.100.20/24"]},
	  {"name":"dummy-loopback","kind":"dummy","addresses":["203.0.113.32/32"]}],
	  "routing":{"ospf":{},"transits":[{"interface":"ens19","ospf":{}}]}},
	 "links":[{"name":"ens19","kind":"device","addresses":[{"cidr":"198.51.100.21/24","family":4,"scope":"global"},{"cidr":"fe80::1/64","family":6,"scope":"link"}]},
	  {"name":"dummy-loopback","kind":"dummy","addresses":[{"cidr":"203.0.113.40/32","family":4,"scope":"global"}]},
	  {"name":"lo","kind":"device","addresses":[{"cidr":"127.0.0.1/8","family":4,"scope":"host"}]}]}`
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		t.Fatal(err)
	}
	model := ReadNetwork(st.Model)
	if model.Transit != "198.51.100.20/24" {
		t.Fatalf("model transit %q", model.Transit)
	}
	live := model.Over(st.Links)
	if live.TransitInterface != "ens19" || live.Transit != "198.51.100.21/24" || live.Loopback != "203.0.113.40" {
		t.Fatalf("live %+v", live)
	}
	if got := SuggestLink(live.Loopback); got != "203.0.113.41" {
		t.Fatalf("link %q", got)
	}
	if got := SuggestLink("203.0.113.254"); got != "" {
		t.Fatalf("link after .254: %q", got)
	}
	if got := (LiveNetwork{TransitInterface: "ens19", Transit: "198.51.100.20/24"}).Over(nil); got.Transit != "198.51.100.20/24" {
		t.Fatalf("no live state: %+v", got)
	}
}

func TestPreferredZoneIsTheParent(t *testing.T) {
	z := []string{"5gc.mnc001.mcc001.3gppnetwork.org", "epc.mnc001.mcc001.3gppnetwork.org", "mnc001.mcc001.3gppnetwork.org", "mnc001.mcc001.pub.3gppnetwork.org"}
	if got := PreferredZone(z); got != "mnc001.mcc001.3gppnetwork.org" {
		t.Fatalf("got %q", got)
	}
	if got := PreferredZone([]string{"example.net"}); got != "example.net" {
		t.Fatalf("one zone: %q", got)
	}
	if got := PreferredZone(nil); got != "" {
		t.Fatalf("none: %q", got)
	}
}

func TestSignedZonesRunAhead(t *testing.T) {
	if !serialAtLeast(2026122305, 2026122303) || !serialAtLeast(7, 7) || serialAtLeast(2026122302, 2026122303) {
		t.Fatal("plain comparison")
	}
	if !serialAtLeast(3, 4294967290) { // wrapped past 2^32
		t.Fatal("wrap")
	}
	act := []HAZoneSerial{{Zone: "sec.example.net", View: "v", Serial: 2026122303}, {Zone: "example.net", View: "v", Serial: 5}}
	if !sameSerials(act, []HAZoneSerial{{Zone: "sec.example.net", View: "v", Serial: 2026122305}, {Zone: "example.net", View: "v", Serial: 5}}) {
		t.Fatal("a signed zone ahead on the standby is in sync")
	}
	if sameSerials(act, []HAZoneSerial{{Zone: "example.net", View: "v", Serial: 4}}) {
		t.Fatal("a standby behind is not")
	}
}
