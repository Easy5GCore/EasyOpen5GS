package core

import (
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/paulmataruso/easyopen5gs/internal/speedtest"
)

// The speed test: a LibreSpeed page and its backend (internal/speedtest)
// served on the UE pools' gateway addresses, so a phone types
// http://10.45.0.1 and measures its path through the radio, the UPF and the
// core. The UPF's TUN (ogstun) carries the gateways, so a packet from a UE
// to its gateway is delivered to this host's own stack: the listener binds
// the gateway itself and is reachable from the UE pools only (the firewall
// opens its port to them alone).

// SpeedTestUnit is the speed test's systemd unit.
const SpeedTestUnit = "easyopen5gs-speedtest.service"

// SpeedTestUnitPath is where the unit is written.
const SpeedTestUnitPath = "/etc/systemd/system/" + SpeedTestUnit

// SpeedTest is the speed-test service (core plan, Data networks). It is on
// unless Disabled: an absent field (a new plan, a plan saved before the
// feature) means on, and an administrator who turned it off stays off.
type SpeedTest struct {
	Disabled bool     `json:"disabled" required:"false" doc:"Turn the speed-test page (LibreSpeed on the UE pools' gateway addresses: phones open http://<gateway> to measure download, upload, ping and jitter through the core) off. The page is on by default, so a plan without this field has it on"`
	DNNs    []string `json:"dnns" required:"false" nullable:"true" doc:"The data networks whose gateway address serves the page, by name. Empty: the first data network that is not for IMS or XCAP (the internet one)"`
	Port    int      `json:"port" minimum:"0" maximum:"65535" example:"80" doc:"TCP port, 1-65535; 0 or empty: 80, so phones need type no port. Reachable from the UE pools only"`
}

// On reports whether the speed test runs.
func (st SpeedTest) On() bool { return !st.Disabled }

// speedTestDNNs are the data networks that serve the page: the named ones,
// else the first data network that is not for IMS signalling or XCAP.
func speedTestDNNs(s Site) []DNN {
	var out []DNN
	if len(s.SpeedTest.DNNs) > 0 {
		for _, n := range s.SpeedTest.DNNs {
			for _, d := range s.DNNs {
				if strings.EqualFold(d.Name, n) && !slices.ContainsFunc(out, func(x DNN) bool { return x.Name == d.Name }) {
					out = append(out, d)
				}
			}
		}
		return out
	}
	for _, d := range s.DNNs {
		if d.Purpose == "" {
			return []DNN{d}
		}
	}
	return nil
}

// SpeedTestAddresses are the gateway addresses the speed test listens on
// (none while it is off).
func SpeedTestAddresses(s Site) []string {
	s = s.Clone()
	Normalize(&s)
	if !s.SpeedTest.On() {
		return nil
	}
	var out []string
	for _, d := range speedTestDNNs(s) {
		if a, ok := parseV4(d.Gateway); ok && !slices.Contains(out, a.String()) {
			out = append(out, a.String())
		}
	}
	return out
}

// SpeedTestPort is the effective TCP port.
func SpeedTestPort(s Site) int {
	if s.SpeedTest.Port <= 0 {
		return speedtest.DefaultPort
	}
	return s.SpeedTest.Port
}

// SpeedTestListen are the "address:port" pairs the service binds.
func SpeedTestListen(s Site) []string {
	var out []string
	for _, a := range SpeedTestAddresses(s) {
		out = append(out, net.JoinHostPort(a, strconv.Itoa(SpeedTestPort(s))))
	}
	return out
}

// renderSpeedTestUnit is the unit: the agent binary's speedtest subcommand
// under a throwaway unprivileged user that may only bind a low port.
func renderSpeedTestUnit(s Site) string {
	return fmt.Sprintf(`# Managed by EasyOpen5GS: the speed test (core plan, Data networks).
[Unit]
Description=EasyOpen5GS speed test (LibreSpeed on the UE pools' gateway addresses)
After=network.target systemd-networkd.service

[Service]
# One argument per listen address; the sockets bind before the addresses exist
# (IP_FREEBIND), so the start order against ogstun does not matter.
ExecStart=/usr/bin/easyopen5gs-agent speedtest %s
Restart=on-failure
RestartSec=2
DynamicUser=yes
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectControlGroups=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
LimitNOFILE=65536
MemoryMax=512M

[Install]
WantedBy=multi-user.target
`, strings.Join(SpeedTestListen(s), " "))
}

// validateSpeedTest checks the speed-test settings.
func validateSpeedTest(p *problems, s Site) {
	st := s.SpeedTest
	if st.Port < 0 || st.Port > 65535 {
		p.err("speedtest.port", "The port must be 1 to 65535 (0: 80).")
	}
	for i, n := range st.DNNs {
		if !slices.ContainsFunc(s.DNNs, func(d DNN) bool { return strings.EqualFold(d.Name, n) }) {
			p.err(fmt.Sprintf("speedtest.dnns[%d]", i), "%q is not one of the data networks.", n)
		}
	}
	if !st.On() {
		return
	}
	ds := speedTestDNNs(s)
	if len(ds) == 0 {
		p.err("speedtest.dnns", "Name a data network: none of them is a plain internet one (all are for IMS or XCAP).")
		return
	}
	for _, d := range ds {
		if _, ok := parseV4(d.Gateway); !ok {
			p.err("speedtest.dnns", "Data network %s has no gateway address to serve on.", d.Name)
		}
		if d.Purpose != "" {
			p.warn("speedtest.dnns", "Data network %s is for %s: phones normally reach it only for that, so they will not open the page there.", d.Name, strings.ToUpper(d.Purpose))
		}
	}
}
