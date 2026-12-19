package core

import (
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
)

// The iperf3 server: phones on the UE pools run an iperf3 client (any iperf3
// app) against the core's gateway addresses and every test is logged
// (internal/iperflog). iperf3 serves one test at a time, so the agent
// (internal/iperfsrv) supervises Instances servers on consecutive ports per
// gateway address, and several phones can test at once. Like the speed test it
// listens on the UE pools' gateway addresses only (the TUN, ogstun, delivers
// a packet for its own gateway to this host) and the firewall opens the ports
// to the UE pools alone. Unlike the speed test it is OFF until an
// administrator turns it on.

// IPerfUnit is the iperf3 server's systemd unit.
const IPerfUnit = "easyopen5gs-iperf3.service"

// IPerfUnitPath is where the unit is written.
const IPerfUnitPath = "/etc/systemd/system/" + IPerfUnit

// Defaults of the iperf3 server.
const (
	// IPerfDefaultPort is iperf3's own default port: the first instance.
	IPerfDefaultPort = 5201
	// IPerfDefaultInstances is how many tests can run at once by default.
	IPerfDefaultInstances = 4
	// IPerfMaxInstances caps the instances per address.
	IPerfMaxInstances = 32
)

// IPerf is the iperf3 server (core plan, Data networks). Off unless Enabled.
type IPerf struct {
	Enabled        bool     `json:"enabled" required:"false" doc:"Run the built-in iperf3 server on the UE pools' gateway addresses so phones can measure throughput through the core and every test is logged. Off by default"`
	DNNs           []string `json:"dnns" required:"false" nullable:"true" doc:"The data networks whose gateway address serves iperf3, by name. Empty: the first data network that is not for IMS or XCAP (the internet one)"`
	BasePort       int      `json:"base_port" required:"false" minimum:"0" maximum:"65535" example:"5201" doc:"TCP and UDP port of the first server instance, 1024-65535; 0 or empty: 5201 (iperf3's default). Instance n listens on base_port + n - 1"`
	Instances      int      `json:"instances" required:"false" minimum:"0" maximum:"32" example:"4" doc:"Server instances per address, on consecutive ports; each serves one test at a time, so this many phones can test at once. 0 or empty: 4"`
	ReceiveTimeout int      `json:"receive_timeout" required:"false" minimum:"0" maximum:"3600" doc:"Seconds a running test may receive no data before the instance ends it (iperf3 --rcv-timeout); 0 or empty: iperf3's default, 120"`
	IdleTimeout    int      `json:"idle_timeout" required:"false" minimum:"0" maximum:"86400" doc:"Seconds an instance may sit with a stuck connection before it restarts itself (iperf3 --idle-timeout); 0: never"`
	BitrateLimit   int      `json:"bitrate_limit" required:"false" minimum:"0" maximum:"100000" doc:"Limit of one instance's total bit rate in Mbit/s (iperf3 --server-bitrate-limit); 0: none"`
	MaxDuration    int      `json:"max_duration" required:"false" minimum:"0" maximum:"86400" doc:"Longest test a phone may request, in seconds (iperf3 --server-max-duration): a longer request is refused; 0: no limit"`
}

// Port is the first instance's port.
func (c IPerf) Port() int {
	if c.BasePort <= 0 {
		return IPerfDefaultPort
	}
	return c.BasePort
}

// Count is the number of instances per address.
func (c IPerf) Count() int {
	if c.Instances <= 0 {
		return IPerfDefaultInstances
	}
	return c.Instances
}

// IPerfDNNs are the data networks that serve iperf3: the named ones, else
// the first data network that is not for IMS signalling or XCAP.
func IPerfDNNs(s Site) []DNN {
	var out []DNN
	if len(s.IPerf.DNNs) > 0 {
		for _, n := range s.IPerf.DNNs {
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

// IPerfAddresses are the gateway addresses iperf3 listens on (none while it
// is off).
func IPerfAddresses(s Site) []string {
	s = s.Clone()
	Normalize(&s)
	if !s.IPerf.Enabled {
		return nil
	}
	var out []string
	for _, d := range IPerfDNNs(s) {
		if a, ok := parseV4(d.Gateway); ok && !slices.Contains(out, a.String()) {
			out = append(out, a.String())
		}
	}
	return out
}

// IPerfPorts is the firewall's port range of the instances ("5201-5204", or
// one port).
func IPerfPorts(s Site) string {
	lo, n := s.IPerf.Port(), s.IPerf.Count()
	if n <= 1 {
		return strconv.Itoa(lo)
	}
	return fmt.Sprintf("%d-%d", lo, lo+n-1)
}

// IPerfListen are the "address:port" pairs of every instance.
func IPerfListen(s Site) []string {
	var out []string
	for _, a := range IPerfAddresses(s) {
		for i := 0; i < s.IPerf.Count(); i++ {
			out = append(out, net.JoinHostPort(a, strconv.Itoa(s.IPerf.Port()+i)))
		}
	}
	return out
}

// renderIPerfUnit is the unit: the agent binary's iperf3 subcommand, which
// supervises the iperf3 servers, under a throwaway unprivileged user (the
// ports are above 1024, so it needs no capability).
func renderIPerfUnit(s Site) string {
	c := s.IPerf
	return fmt.Sprintf(`# Managed by EasyOpen5GS: the iperf3 server (core plan, Data networks).
[Unit]
Description=EasyOpen5GS iperf3 server (on the UE pools' gateway addresses)
After=network.target systemd-networkd.service

[Service]
# The agent starts one iperf3 server per address and port and logs each test;
# an address that does not exist yet (ogstun before the UPF) is waited for.
ExecStart=/usr/bin/easyopen5gs-agent iperf3 -base-port %d -instances %d -rcv-timeout %d -idle-timeout %d -bitrate-limit %d -max-duration %d %s
Restart=on-failure
RestartSec=2
DynamicUser=yes
CapabilityBoundingSet=
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectControlGroups=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
LimitNOFILE=65536
TasksMax=512
MemoryMax=1G

[Install]
WantedBy=multi-user.target
`, c.Port(), c.Count(), c.ReceiveTimeout, c.IdleTimeout, c.BitrateLimit, c.MaxDuration, strings.Join(IPerfAddresses(s), " "))
}

// validateIPerf checks the iperf3 settings.
func validateIPerf(p *problems, s Site) {
	c := s.IPerf
	if c.BasePort < 0 || c.BasePort > 65535 || (c.BasePort > 0 && c.BasePort < 1024) {
		p.err("iperf.base_port", "The base port must be 1024 to 65535 (0: 5201).")
	}
	if c.Instances < 0 || c.Instances > IPerfMaxInstances {
		p.err("iperf.instances", "Instances must be 1 to %d (0: %d).", IPerfMaxInstances, IPerfDefaultInstances)
	}
	if c.BasePort > 0 && c.Instances >= 0 && c.Instances <= IPerfMaxInstances && c.Port()+c.Count()-1 > 65535 {
		p.err("iperf.base_port", "The instances run past port 65535: lower the base port or the instance count.")
	}
	if c.ReceiveTimeout < 0 || c.ReceiveTimeout > 3600 {
		p.err("iperf.receive_timeout", "The receive timeout must be 0 to 3600 seconds.")
	}
	if c.IdleTimeout < 0 || c.IdleTimeout > 86400 {
		p.err("iperf.idle_timeout", "The idle timeout must be 0 to 86400 seconds.")
	}
	if c.BitrateLimit < 0 || c.BitrateLimit > 100000 {
		p.err("iperf.bitrate_limit", "The bit rate limit must be 0 to 100000 Mbit/s.")
	}
	if c.MaxDuration < 0 || c.MaxDuration > 86400 {
		p.err("iperf.max_duration", "The longest test must be 0 to 86400 seconds.")
	}
	for i, n := range c.DNNs {
		if !slices.ContainsFunc(s.DNNs, func(d DNN) bool { return strings.EqualFold(d.Name, n) }) {
			p.err(fmt.Sprintf("iperf.dnns[%d]", i), "%q is not one of the data networks.", n)
		}
	}
	if !c.Enabled {
		return
	}
	ds := IPerfDNNs(s)
	if len(ds) == 0 {
		p.err("iperf.dnns", "Name a data network: none of them is a plain internet one (all are for IMS or XCAP).")
		return
	}
	for _, d := range ds {
		if _, ok := parseV4(d.Gateway); !ok {
			p.err("iperf.dnns", "Data network %s has no gateway address to serve on.", d.Name)
		}
		if d.Purpose != "" {
			p.warn("iperf.dnns", "Data network %s is for %s: phones normally reach it only for that, so they will not run iperf3 there.", d.Name, strings.ToUpper(d.Purpose))
		}
	}
	// A port taken by the speed test (TCP) on the same address would clash.
	if s.SpeedTest.On() {
		sp := SpeedTestPort(s)
		if sp >= c.Port() && sp < c.Port()+c.Count() {
			p.err("iperf.base_port", "The speed test already uses port %d on the same addresses: move iperf3's ports.", sp)
		}
	}
}

// IPerfEndpoint is what phones reach on one data network.
type IPerfEndpoint struct {
	DNN     string `json:"dnn" doc:"The data network's name"`
	Address string `json:"address" doc:"The gateway address phones connect to"`
	Ports   []int  `json:"ports" doc:"One port per server instance: each serves one test at a time"`
}

// IPerfEndpoints are the data networks' gateway addresses and instance ports
// phones use (none while iperf3 is off).
func IPerfEndpoints(s Site) []IPerfEndpoint {
	s = s.Clone()
	Normalize(&s)
	if !s.IPerf.Enabled {
		return []IPerfEndpoint{}
	}
	out := []IPerfEndpoint{}
	var seen []string
	for _, d := range IPerfDNNs(s) {
		a, ok := parseV4(d.Gateway)
		if !ok || slices.Contains(seen, a.String()) {
			continue
		}
		seen = append(seen, a.String())
		e := IPerfEndpoint{DNN: d.Name, Address: a.String(), Ports: []int{}}
		for i := 0; i < s.IPerf.Count(); i++ {
			e.Ports = append(e.Ports, s.IPerf.Port()+i)
		}
		out = append(out, e)
	}
	return out
}
