package api

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/owner"
)

// The EasyManager pair's nodes come from the owner record's nodes[]: none for
// a single EasyManager, two (a then b) for a pair, with the role, addresses
// and health EasyManager sent; a node it said nothing about is unknown.
func TestManagerNodes(t *testing.T) {
	now := time.Now()
	if got := managerNodes(nil, now, now); got != nil {
		t.Fatalf("no nodes: %v", got)
	}
	one := []owner.ManagerNode{{URL: "https://198.51.100.40"}}
	if got := managerNodes(one, now, now); got != nil {
		t.Fatalf("one node is the single EasyManager: %v", got)
	}
	mk := func(name, u, role, health string) owner.ManagerNode {
		return owner.ManagerNode{Name: name, URL: u, Role: role, Health: health}
	}
	two := []owner.ManagerNode{mk("MGR-A", "https://198.51.100.40:8443", "", ""), mk("", "https://198.51.100.41", "", ""), mk("extra", "https://198.51.100.42", "", "")}
	got := managerNodes(two, now, now)
	if len(got) != 2 {
		t.Fatalf("two nodes (the first two): %v", got)
	}
	if got[0].ID != "a" || got[0].Name != "MGR-A" || got[0].Management != "198.51.100.40" || got[0].URL != "https://198.51.100.40:8443" {
		t.Errorf("node a: %+v", got[0])
	}
	if got[1].ID != "b" || got[1].Name != "Node B" || got[1].Management != "198.51.100.41" {
		t.Errorf("node b: %+v", got[1])
	}
	for _, n := range got {
		if n.Role != "unknown" || n.Health != "unknown" {
			t.Errorf("an older record carries neither role nor health: %+v", n)
		}
	}
}

// The role round trip: the body EasyManager sends (PUT /owner) is accepted and
// stored by the owner module, and the cluster model carries the roles; a
// record older than three resend intervals shows them as unknown.
func TestManagerRolesRoundTripAndStaleness(t *testing.T) {
	body := `{"name":"mgr","product":"easymanager","version":"1","url":"https://203.0.113.5:8443","caller_addresses":[],
	  "management":"203.0.113.5","transit":"198.51.100.5","address":"203.0.113.30",
	  "nodes":[{"name":"mgr-a","url":"https://203.0.113.5:8443","fingerprint":"` + fp + `","role":"standby","management":"203.0.113.5","transit":"198.51.100.5","loopback":"203.0.113.6","health":"ok"},
	           {"name":"mgr-b","url":"https://203.0.113.7:8443","fingerprint":"` + fp + `","role":"active","management":"203.0.113.7","transit":"198.51.100.7","loopback":"203.0.113.8","health":"failing"}]}`
	var u owner.Update
	if err := json.Unmarshal([]byte(body), &u); err != nil {
		t.Fatal(err)
	}
	rec, err := owner.CheckUpdate(u)
	if err != nil {
		t.Fatal(err)
	}
	// What is stored is read back through JSON (the owner table's nodes column).
	b, _ := json.Marshal(rec.Nodes)
	var stored []owner.ManagerNode
	if err := json.Unmarshal(b, &stored); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	got := managerNodes(stored, now, now)
	if len(got) != 2 || got[0].Role != "standby" || got[1].Role != "active" || got[1].Health != "failing" || got[0].Health != "ok" ||
		got[1].Transit != "198.51.100.7" || got[0].Loopback != "203.0.113.6" || got[1].Management != "203.0.113.7" {
		t.Fatalf("roles lost on the way: %+v", got)
	}
	old := managerNodes(stored, now.Add(-owner.StaleAfter-time.Second), now)
	for _, n := range old {
		if n.Role != "unknown" || n.Health != "unknown" {
			t.Errorf("a stale record shows unknown: %+v", n)
		}
	}
	if old[1].Transit != "198.51.100.7" {
		t.Errorf("addresses are kept when stale: %+v", old[1])
	}
	u.Nodes[0].Role = "boss"
	if _, err := owner.CheckUpdate(u); err == nil {
		t.Error("an unknown role is refused")
	}
}

// fp is a SHA-256 fingerprint (colon-hex) for the tests.
const fp = "AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99"
