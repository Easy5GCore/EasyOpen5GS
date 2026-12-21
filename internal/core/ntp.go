package core

import "fmt"

// The NTP service: chrony serves the time to the RAN's base stations (the
// eNodeB/gNodeB BBUs) on the plan's NTP service address.
const (
	// NTPChronyFile is the core plan's chrony file: it lets chronyd serve
	// NTP (chronyd reads it from conf.d, before conf.d/easyopen5gs.conf,
	// so allow/deny lines there narrow it).
	NTPChronyFile = "/etc/chrony/conf.d/easyopen5gs-ntp.conf"
	// NTPUnit is chrony's service.
	NTPUnit = "chrony.service"
	// NTPPort is NTP's UDP port.
	NTPPort = 123
	// NTSKEPort is the NTS key establishment port (TCP, chrony's ntsport
	// default): NTS clients start there when the Chrony page configures an
	// NTS server certificate.
	NTSKEPort = 4460
)

// ntpFile renders NTPChronyFile. chronyd answers on every address it has
// (no bindaddress), so the address can move between the nodes of an HA
// pair and chrony on both keeps running; the firewall opens UDP 123 (and TCP 4460 for NTS) on the
// NTP service address only.
func ntpFile(s Site) File {
	content := "# Managed by EasyOpen5GS (core plan: the NTP service address). Lines edited by hand are kept.\n"
	if a := NTPServiceAddress(s); a != "" {
		content += fmt.Sprintf("# The RAN's base stations (eNodeB/gNodeB BBUs) ask this host for the time at %s (UDP %d; the\n"+
			"# firewall opens it there). chronyd answers on every address it has, so on an HA pair the address moves with\n"+
			"# the active node. \"allow\" serves every client that reaches it; narrow it with allow/deny lines on the\n"+
			"# Chrony page (conf.d/easyopen5gs.conf is read after this file, so its lines win for the same network).\n"+
			"allow\n", a, NTPPort)
	} else {
		content += "# The plan has no NTP service address: the plan itself serves no time (the Chrony page can).\n"
	}
	return File{Path: NTPChronyFile, Content: content, Mode: 0o644, Units: []string{NTPUnit}}
}
