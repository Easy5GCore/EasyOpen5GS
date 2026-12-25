package easydns

import "context"

// Owned are the EasyDNS servers this core owns, for EasyIMS (the core
// manifest's dns.easydns): nil until an adoption finished, and after a
// release.
type Owned struct {
	Servers   []string // ns1, ns2: the nodes' loopbacks
	Names     []string // ns1.<zone>., ns2.<zone>.
	Auth      string
	Recursive string
}

// Owned reads the adoption; nil when this core owns no EasyDNS that an
// adoption finished once (a re-run keeps it owned; a release ends it).
func (s *Service) Owned(ctx context.Context) *Owned {
	rec, err := s.d.Store.Load(ctx)
	if err != nil || rec == nil || rec.DoneAt == nil || rec.State == StateReleased {
		return nil
	}
	o := &Owned{Servers: []string{}, Names: []string{}, Auth: rec.Addresses.Auth, Recursive: rec.Addresses.Recursive}
	for _, n := range nameServers(rec) {
		o.Servers = append(o.Servers, n.Address)
		if z := rec.Addresses.Zone; z != "" {
			o.Names = append(o.Names, n.Name+"."+trimDot(z)+".")
		}
	}
	if len(o.Servers) == 0 {
		return nil
	}
	return o
}

func trimDot(z string) string {
	for len(z) > 0 && z[len(z)-1] == '.' {
		z = z[:len(z)-1]
	}
	return z
}
