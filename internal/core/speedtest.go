package core

import (
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/Easy5GCore/EasyOpen5GS/internal/speedtest"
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
	DNNs     []string `json:"dnns" required:"false" nullable:"true" doc:"The data networks whose gateway address serves the page, by name. Empty: the first data network that is not for IMS or XCAP (the internet one)"`
	Port     int      `json:"port" minimum:"0" maximum:"65535" example:"80" doc:"TCP port, 1-65535; 0 or empty: 80, so phones need type no port. Reachable from the UE pools only"`

	// The LibreSpeed test parameters the page starts with (server-side
	// defaults, injected into the page). 0 or empty: LibreSpeed's own
	// default, so a plan saved before these existed runs as it did.
	DownloadSeconds int     `json:"download_seconds" required:"false" minimum:"0" maximum:"300" example:"15" doc:"Longest the download phase runs, in seconds (LibreSpeed time_dl_max); 0 or empty: 15. The test may end sooner on a fast path"`
	UploadSeconds   int     `json:"upload_seconds" required:"false" minimum:"0" maximum:"300" example:"15" doc:"Longest the upload phase runs, in seconds (time_ul_max); 0 or empty: 15"`
	DownloadStreams int     `json:"download_streams" required:"false" minimum:"0" maximum:"32" example:"6" doc:"Parallel download streams (xhr_dlMultistream); 0 or empty: 6. More streams fill a fast path but need more phone memory"`
	UploadStreams   int     `json:"upload_streams" required:"false" minimum:"0" maximum:"32" example:"3" doc:"Parallel upload streams (xhr_ulMultistream); 0 or empty: 3"`
	PingCount       int     `json:"ping_count" required:"false" minimum:"0" maximum:"100" example:"10" doc:"Ping requests the latency and jitter figures are taken from (count_ping); 0 or empty: 10"`
	ChunkMiB        int     `json:"chunk_mib" required:"false" minimum:"0" maximum:"1024" example:"100" doc:"Size in MiB of each download request (garbagePhp_chunkSize); 0 or empty: 100. The phone stops a request when the phase time is up"`
	Overhead        float64 `json:"overhead_compensation" required:"false" minimum:"0" maximum:"2" example:"1.06" doc:"Factor the measured speed is multiplied by to account for TCP, IP and GTP-U headers (overheadCompensationFactor), 1 to 2; 0 or empty: 1.06"`
	LogDisabled     bool    `json:"log_disabled" required:"false" doc:"Do not save finished tests (the page does not post them, and the speed-test service would drop them). Default off: every result is saved on the Speed tests page"`
}

// LibreSpeed's defaults for the test parameters (speedtest_worker.js), what a
// zero field means.
const (
	DefaultDownloadSeconds = 15
	DefaultUploadSeconds   = 15
	DefaultDownloadStreams = 6
	DefaultUploadStreams   = 3
	DefaultPingCount       = 10
	DefaultChunkMiB        = 100
	DefaultOverhead        = 1.06
)

// SpeedTestParams are the page's test parameters as "name=value" pairs in
// the page's own names, only those that differ from LibreSpeed's defaults
// (so an untouched plan renders the unit it always did), in a fixed order.
func SpeedTestParams(st SpeedTest) []string {
	var out []string
	num := func(name string, v, def int) {
		if v > 0 && v != def {
			out = append(out, name+"="+strconv.Itoa(v))
		}
	}
	num("time_dl_max", st.DownloadSeconds, DefaultDownloadSeconds)
	num("time_ul_max", st.UploadSeconds, DefaultUploadSeconds)
	num("xhr_dlMultistream", st.DownloadStreams, DefaultDownloadStreams)
	num("xhr_ulMultistream", st.UploadStreams, DefaultUploadStreams)
	num("count_ping", st.PingCount, DefaultPingCount)
	num("garbagePhp_chunkSize", st.ChunkMiB, DefaultChunkMiB)
	if st.Overhead > 0 && st.Overhead != DefaultOverhead {
		out = append(out, "overheadCompensationFactor="+strconv.FormatFloat(st.Overhead, 'f', -1, 64))
	}
	if st.LogDisabled {
		out = append(out, "telemetry_level=0")
	}
	return out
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

// speedTestArgs are the service's arguments: "-set name=value" for each test
// parameter that is not LibreSpeed's default, then the listen addresses.
func speedTestArgs(s Site) string {
	var a []string
	for _, p := range SpeedTestParams(s.SpeedTest) {
		a = append(a, "-set", p)
	}
	return strings.Join(append(a, SpeedTestListen(s)...), " ")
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
`, speedTestArgs(s))
}

// validateSpeedTest checks the speed-test settings.
func validateSpeedTest(p *problems, s Site) {
	st := s.SpeedTest
	if st.Port < 0 || st.Port > 65535 {
		p.err("speedtest.port", "The port must be 1 to 65535 (0: 80).")
	}
	for _, c := range []struct {
		field string
		v, hi int
		name  string
	}{
		{"speedtest.download_seconds", st.DownloadSeconds, 300, "The download time"},
		{"speedtest.upload_seconds", st.UploadSeconds, 300, "The upload time"},
		{"speedtest.download_streams", st.DownloadStreams, 32, "The download stream count"},
		{"speedtest.upload_streams", st.UploadStreams, 32, "The upload stream count"},
		{"speedtest.ping_count", st.PingCount, 100, "The ping count"},
		{"speedtest.chunk_mib", st.ChunkMiB, speedtest.MaxChunkMiB, "The chunk size"},
	} {
		if c.v < 0 || c.v > c.hi {
			p.err(c.field, "%s must be 1 to %d (0: the default).", c.name, c.hi)
		}
	}
	if st.Overhead != 0 && (st.Overhead < 1 || st.Overhead > 2) {
		p.err("speedtest.overhead_compensation", "The overhead factor must be 1 to 2 (0: 1.06).")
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
