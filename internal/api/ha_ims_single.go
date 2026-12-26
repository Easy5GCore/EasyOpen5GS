package api

import (
	"github.com/Easy5GCore/EasyOpen5GS/internal/link"
)

// HAIMSSingle is a single EasyIMS's identity as its heartbeat reports it
// (status.single): the addresses the cluster view draws it with.
type HAIMSSingle struct {
	Hostname   string
	Management string
	BGPAddress string
	Transit    string
	Service    []string
}

// imsSingleOf reads status.single from the last heartbeat: nil when there is
// none. Strings are capped and addresses must parse (the heartbeat is
// EasyIMS's word, shown as is, never acted on).
func imsSingleOf(l *link.Link) *HAIMSSingle {
	if l == nil || l.LastHeartbeat == nil {
		return nil
	}
	m, ok := l.LastHeartbeat.Status["single"].(map[string]any)
	if !ok {
		return nil
	}
	return &HAIMSSingle{Hostname: pairText(m, "hostname"), Management: pairAddr(m, "management"), BGPAddress: pairAddr(m, "bgp_address"),
		Transit: pairAddr(m, "transit"), Service: pairService(m["service"])}
}
