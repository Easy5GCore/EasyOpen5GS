package network

import (
	"strings"
	"testing"
)

// The ePDG's services are open to the ePDG's address (S2b GTP) and its AAA
// servers (SWx, S6b Diameter) only; an empty set means nobody.
func TestRenderFirewallEPDG(t *testing.T) {
	m, b, _ := fwFixture()
	b = append(b,
		Binding{Address: "198.51.100.33", UsedBy: "Open5GS SMF gtpc (ePDG)", Proto: "udp", Ports: "2123", From: FromEPDG},
		Binding{Address: "198.51.100.35", UsedBy: "Open5GS HSS diameter (ePDG AAA)", Proto: "tcp", Ports: "3868", From: FromAAA},
		Binding{Address: "198.51.100.35", UsedBy: "Open5GS HSS diameter (ePDG AAA)", Proto: "sctp", Ports: "3868", From: FromAAA},
	)
	auto := map[string][]string{"core": {"192.0.2.168"}, "epdg": {"192.0.2.50"}, "aaa": {"192.0.2.80", "192.0.2.81"}}
	r := RenderFirewall(m, b, auto)
	for _, want := range []string{
		"set epdg_v4 {", "elements = { 192.0.2.50 }", "set aaa_v4 {", "elements = { 192.0.2.80, 192.0.2.81 }",
		`ip daddr 198.51.100.33 ip saddr @epdg_v4 udp dport 2123 accept comment "Open5GS SMF gtpc (ePDG)"`,
		`ip daddr 198.51.100.35 ip saddr @aaa_v4 tcp dport 3868 accept`,
		`ip daddr 198.51.100.35 ip saddr @aaa_v4 sctp dport 3868 accept`,
	} {
		if !strings.Contains(r, want) {
			t.Errorf("ruleset lacks %q", want)
		}
	}
	for _, line := range strings.Split(r, "\n") {
		if (strings.Contains(line, "198.51.100.33") || strings.Contains(line, "198.51.100.35")) &&
			!strings.Contains(line, "@epdg_v4") && !strings.Contains(line, "@aaa_v4") {
			t.Errorf("rule not scoped to the ePDG or its AAA: %s", line)
		}
	}
	r = RenderFirewall(m, b, map[string][]string{"core": {"192.0.2.168"}})
	if strings.Contains(r, "198.51.100.33") || strings.Contains(r, "198.51.100.35") {
		t.Errorf("empty ePDG sets must open nothing:\n%s", r)
	}
	m.Firewall.Mode = FirewallScoped
	r = RenderFirewall(m, b, auto)
	if !strings.Contains(r, `ip daddr 198.51.100.33 udp dport 2123 drop comment "Open5GS SMF gtpc (ePDG): everyone else"`) {
		t.Errorf("scoped mode lacks the drop for everyone else:\n%s", r)
	}
}

// The TWAG's services (S2a GTP-C and GTP-U) are open to the TWAG nodes only,
// next to the ePDG's on the same listener; an empty set opens nothing.
func TestRenderFirewallTWAG(t *testing.T) {
	m, b, _ := fwFixture()
	b = append(b,
		Binding{Address: "198.51.100.33", UsedBy: "Open5GS SMF gtpc (ePDG)", Proto: "udp", Ports: "2123", From: FromEPDG},
		Binding{Address: "198.51.100.33", UsedBy: "Open5GS SMF gtpc (TWAG)", Proto: "udp", Ports: "2123", From: FromTWAG},
		Binding{Address: "198.51.100.34", UsedBy: "Open5GS UPF gtpu (TWAG)", Proto: "udp", Ports: "2152", From: FromTWAG},
	)
	auto := map[string][]string{"core": {"192.0.2.168"}, "epdg": {"192.0.2.50"}, "twag": {"192.0.2.61", "192.0.2.62"}}
	r := RenderFirewall(m, b, auto)
	for _, want := range []string{
		"set twag_v4 {", "elements = { 192.0.2.61, 192.0.2.62 }",
		`ip daddr 198.51.100.33 ip saddr @epdg_v4 udp dport 2123 accept`,
		`ip daddr 198.51.100.33 ip saddr @twag_v4 udp dport 2123 accept comment "Open5GS SMF gtpc (TWAG)"`,
		`ip daddr 198.51.100.34 ip saddr @twag_v4 udp dport 2152 accept comment "Open5GS UPF gtpu (TWAG)"`,
	} {
		if !strings.Contains(r, want) {
			t.Errorf("ruleset lacks %q", want)
		}
	}
	r = RenderFirewall(m, b, map[string][]string{"core": {"192.0.2.168"}, "epdg": {"192.0.2.50"}})
	if strings.Contains(r, "198.51.100.34") || strings.Contains(r, "@twag_v4 udp") {
		t.Errorf("an empty TWAG set must open nothing:\n%s", r)
	}
}
