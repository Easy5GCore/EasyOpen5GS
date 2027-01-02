package core

import (
	"strings"
	"testing"
)

// A hand edit that renames an NF's listener or peer, moves a listener to
// an address or advertises a name gives the names DNS must answer.
func TestLiveNames(t *testing.T) {
	s, _ := siteL3DNSClients()
	files, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	rendered := NFFiles(files)
	amfPath := "/etc/open5gs/amf.yaml"
	amf, ok := rendered[amfPath]
	if !ok {
		t.Fatal("no amf.yaml")
	}
	z := Zone5GC(s)
	names := Names(s)
	addr := map[string]string{}
	for _, n := range names {
		addr[n.Name] = n.Address
	}
	live := map[string]string{}
	for p, c := range rendered {
		live[p] = c
	}
	if got := LiveNames(rendered, live, names); len(got) != 0 {
		t.Fatalf("unchanged files: %+v", got)
	}
	edited := strings.Replace(amf, "uri: http://nrf."+z+":7777", "uri: http://nrf-a."+z+":7777", 1)
	edited = strings.Replace(edited, "- address: n2.amf."+z, "- address: 192.0.2.88", 1)
	edited = strings.Replace(edited, "        port: 7777\n", "        port: 7777\n        advertise: amf-pub.example.net\n", 1)
	if edited == amf {
		t.Fatal("the edits did not apply")
	}
	live[amfPath] = edited
	got := LiveNames(rendered, live, names)
	by := map[string]LiveName{}
	for _, l := range got {
		by[l.Name] = l
	}
	if l := by["nrf-a."+z]; l.Address != addr["nrf."+z] || l.Replaces != "nrf."+z || l.File != amfPath || !strings.Contains(l.Field, "client.nrf[0].uri") {
		t.Errorf("renamed peer %+v", l)
	}
	if l := by["n2.amf."+z]; l.Address != "192.0.2.88" || !strings.Contains(l.Reason, "listens on 192.0.2.88") {
		t.Errorf("moved listener %+v", l)
	}
	if l := by["amf-pub.example.net"]; l.Address != addr["amf."+z] {
		t.Errorf("advertised %+v (amf %s)", l, addr["amf."+z])
	}
	if len(got) != 3 {
		t.Errorf("got %+v", got)
	}
}
