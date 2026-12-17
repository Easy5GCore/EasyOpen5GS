package core

import "strings"

// FillN3 gives an L2 plan with a 5G core its N3 (gNB GTP-U) address when
// the client left it out and this host offers exactly one candidate, as
// the setup wizard does (web/src/lib/core.ts withRanBindings), so an API
// client needn't scan the host's addresses itself:
//
//   - the candidates are the host's IPv4 addresses on the N3 interface (the
//     one given, else every interface but loopback and dummies);
//   - with a 4G core too, N3 can't share S1-U's address (the UPF and SGW-U
//     both bind GTP-U port 2152), so the S1-U, S1-MME and N2 addresses are
//     not candidates (the wizard's suggestion avoids them as well);
//   - a 5G-only core puts N3 where it likes, usually the one address of
//     the management interface.
//
// It reports whether it filled N3. With no candidate, or several, N3 stays
// empty and validation asks for it.
func FillN3(s *Site, h HostFacts) bool {
	if s.Network.Mode != ModeL2 || !has5G(s.CoreType) {
		return false
	}
	if s.Network.L2 == nil {
		s.Network.L2 = &L2{}
	}
	l2 := s.Network.L2
	if l2.N3 != nil && strings.TrimSpace(l2.N3.Address) != "" {
		return false
	}
	iface := ""
	if l2.N3 != nil {
		iface = strings.TrimSpace(l2.N3.Interface)
	}
	avoid := map[string]bool{}
	if has4G(s.CoreType) {
		for _, b := range []*Binding{l2.S1U, l2.S1MME, l2.N2} {
			if b != nil && cidrIP(b.Address) != "" {
				avoid[cidrIP(b.Address)] = true
			}
		}
	}
	var cands []Binding
	for _, hi := range h.Interfaces {
		if iface != "" && hi.Name != iface {
			continue
		}
		if iface == "" && (hi.Name == "lo" || hi.Kind == "loopback" || hi.Kind == "dummy") {
			continue
		}
		for _, a := range hi.Addresses {
			p, ok := parseV4Prefix(a)
			if !ok || !strings.Contains(a, "/") || p.Addr().IsLoopback() || p.Addr().IsLinkLocalUnicast() || avoid[p.Addr().String()] {
				continue
			}
			cands = append(cands, Binding{Interface: hi.Name, Address: strings.TrimSpace(a)})
		}
	}
	if len(cands) != 1 {
		return false
	}
	b := cands[0]
	l2.N3 = &b
	return true
}
