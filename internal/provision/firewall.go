package provision

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

// nfTitles name the NFs in firewall rules and status pages.
var nfTitles = map[string]string{
	"mme": "MME", "sgwc": "SGW-C", "sgwu": "SGW-U", "smf": "SMF", "upf": "UPF", "hss": "HSS", "pcrf": "PCRF",
	"amf": "AMF", "nrf": "NRF", "scp": "SCP", "ausf": "AUSF", "udm": "UDM", "udr": "UDR", "pcf": "PCF",
	"nssf": "NSSF", "bsf": "BSF",
}

// NFTitle is an NF's display name.
func NFTitle(nf string) string {
	if t, ok := nfTitles[nf]; ok {
		return t
	}
	return strings.ToUpper(nf)
}

// Bindings are the firewall bindings of a plan: the RAN-facing listeners
// (S1-MME, NGAP, S1-U and N3 GTP-U) are open to anyone; every other
// listener is local (the NFs reach each other on this host). OSPF on the
// transit link is the network module's own rule.
func Bindings(s core.Site) []network.Binding {
	var out []network.Binding
	seen := map[string]bool{}
	for _, l := range core.Listeners(s) {
		from := network.FromLocal
		used := fmt.Sprintf("Open5GS %s %s", NFTitle(l.NF), l.Role)
		if a, err := netip.ParseAddr(l.Address); err == nil && !a.IsLoopback() && core.IMSOpens(s, l.NF, l.Role) {
			from = network.FromCore
			used = fmt.Sprintf("Open5GS %s %s (EasyIMS)", NFTitle(l.NF), l.Role)
		}
		// The ePDG (VoWiFi): S2b GTP-C and GTP-U open to its address, SWx and
		// S6b Diameter to its AAA servers, nobody else.
		if a, err := netip.ParseAddr(l.Address); err == nil && !a.IsLoopback() && !l.External {
			switch core.EPDGOpens(s, l.NF, l.Role) {
			case "epdg":
				from, used = network.FromEPDG, fmt.Sprintf("Open5GS %s %s (ePDG)", NFTitle(l.NF), l.Role)
			case "aaa":
				from, used = network.FromAAA, fmt.Sprintf("Open5GS %s %s (ePDG AAA)", NFTitle(l.NF), l.Role)
			}
		}
		// The TWAG (trusted Wi-Fi): S2a GTP-C and GTP-U open to its nodes. A
		// binding has one source set, so next to the ePDG's it is a second
		// binding on the same listener; alone it replaces the local one.
		twag := false
		if a, err := netip.ParseAddr(l.Address); err == nil && !a.IsLoopback() && !l.External && core.TWAGOpens(s, l.NF, l.Role) {
			twag = true
			if from == network.FromLocal {
				from, used, twag = network.FromTWAG, fmt.Sprintf("Open5GS %s %s (TWAG)", NFTitle(l.NF), l.Role), false
			}
		}
		if l.External {
			from = network.FromAny
			if l.RAN != "" {
				used = fmt.Sprintf("Open5GS %s %s (%s)", NFTitle(l.NF), l.RAN, strings.ToUpper(l.Role))
			}
		}
		k := l.Address + "/" + l.Proto + "/" + strconv.Itoa(l.Port) + "/" + from
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, network.Binding{Address: l.Address, UsedBy: used, Proto: l.Proto, Ports: strconv.Itoa(l.Port), From: from})
		if twag {
			out = append(out, network.Binding{Address: l.Address, UsedBy: fmt.Sprintf("Open5GS %s %s (TWAG)", NFTitle(l.NF), l.Role), Proto: l.Proto, Ports: strconv.Itoa(l.Port), From: network.FromTWAG})
		}
	}
	// BIND also answers EasyIMS (the epc/5gc zones) on the IMS-facing
	// address (L2) or its own /32 (L3); BIND is not an NF, so it has no
	// listener above.
	// In easydns mode BIND is stopped: no DNS opening at all.
	if x := core.IMSDNSAddress(s); x != "" && !core.EasyDNSMode(s) {
		for _, proto := range []string{"udp", "tcp"} {
			out = append(out, network.Binding{Address: x, UsedBy: "BIND DNS (EasyIMS)", Proto: proto, Ports: "53", From: network.FromCore})
		}
	}
	// DNS clients (Wi-Fi networks, UE pools handing out BIND's address)
	// are not known to the firewall as sources, and UEs and access points
	// change address: open DNS on BIND's address to everyone and let BIND's
	// own ACL ("clients", with allow-query and allow-recursion) restrict
	// who is answered.
	if x := core.DNSAddress(s); x != "" && len(core.DNSClients(s)) > 0 && !core.EasyDNSMode(s) {
		for _, proto := range []string{"udp", "tcp"} {
			out = append(out, network.Binding{Address: x, UsedBy: "BIND DNS (DNS clients)", Proto: proto, Ports: "53", From: network.FromAny})
		}
	}
	// The NTP service: the RAN's base stations ask for the time there.
	// They are anywhere the RAN is (like S1-MME and NGAP), so NTP is open to
	// everyone on that address only; chrony's allow/deny decide who is
	// answered.
	// NTS clients first ask for keys on TCP 4460: open too, so an NTS
	// server set on the Chrony page is reachable (nothing answers there
	// until chronyd has an NTS certificate).
	if x := core.NTPServiceAddress(s); x != "" {
		out = append(out,
			network.Binding{Address: x, UsedBy: "Chrony NTP (RAN time)", Proto: "udp", Ports: strconv.Itoa(core.NTPPort), From: network.FromAny},
			network.Binding{Address: x, UsedBy: "Chrony NTS-KE (RAN time)", Proto: "tcp", Ports: strconv.Itoa(core.NTSKEPort), From: network.FromAny})
	}
	// The speed test answers the UE pools only, on the gateway addresses.
	for _, l := range core.SpeedTestListen(s) {
		if host, port, err := net.SplitHostPort(l); err == nil {
			out = append(out, network.Binding{Address: host, UsedBy: "Speed test (LibreSpeed, UEs)", Proto: "tcp", Ports: port, From: network.FromUE})
		}
	}
	// The iperf3 server answers the UE pools only, on the gateway addresses:
	// TCP for the control connection and TCP tests, UDP for UDP tests, on
	// every instance's port.
	for _, a := range core.IPerfAddresses(s) {
		for _, proto := range []string{"tcp", "udp"} {
			out = append(out, network.Binding{Address: a, UsedBy: "iperf3 (UEs)", Proto: proto, Ports: core.IPerfPorts(s), From: network.FromUE})
		}
	}
	return out
}

// FirewallUEPools are the plan's UE pools (every data network's subnet):
// the sources the firewall's "UE pools" set is made of, besides the ones
// the administrator lists. From the plan in force (or the one a deployment
// acts for).
func (p *Provisioner) FirewallUEPools(ctx context.Context) []string {
	pools := func(s core.Site) []string {
		var out []string
		for _, cp := range CorePools(s) {
			out = append(out, cp.Subnet)
		}
		return out
	}
	if s := siteFrom(ctx); s != nil {
		return pools(*s)
	}
	st, _, err := p.load(ctx)
	if err != nil || st.Applied == nil || !st.Deployed {
		return nil
	}
	return pools(*st.Applied)
}

// FirewallPeers are EasyIMS's addresses (P-CSCF, Rx peer) that reach the
// bindings opened to it, from the plan in force (or the one a deployment
// acts for).
func (p *Provisioner) FirewallPeers(ctx context.Context) []string {
	if s := siteFrom(ctx); s != nil {
		return core.IMSPeers(*s)
	}
	st, _, err := p.load(ctx)
	if err != nil || st.Applied == nil || !st.Deployed {
		return nil
	}
	a := st.Applied.Clone()
	core.Normalize(&a)
	return core.IMSPeers(a)
}

// FirewallEPDG are the ePDG's address and its AAA servers' addresses (the
// firewall's "epdg" and "aaa" sets), from the plan in force (or the one a
// deployment acts for).
func (p *Provisioner) FirewallEPDG(ctx context.Context) (epdg, aaa []string) {
	of := func(s core.Site) ([]string, []string) {
		s = s.Clone()
		core.Normalize(&s)
		return core.EPDGSources(s), core.AAASources(s)
	}
	if s := siteFrom(ctx); s != nil {
		return of(*s)
	}
	st, _, err := p.load(ctx)
	if err != nil || st.Applied == nil || !st.Deployed {
		return nil, nil
	}
	return of(*st.Applied)
}

// FirewallBindings are the core's bindings for the network services
// callback: those of the site a deployment acts for (WithSite), else those
// of the plan in force, else none.
func (p *Provisioner) FirewallBindings(ctx context.Context) []network.Binding {
	if s := siteFrom(ctx); s != nil {
		return Bindings(*s)
	}
	st, _, err := p.load(ctx)
	if err != nil {
		p.log.Warn("core: firewall bindings: load the plan in force", "err", err)
		return nil
	}
	if st.Applied == nil || !st.Deployed {
		return nil
	}
	a := st.Applied.Clone()
	core.Normalize(&a)
	return Bindings(a)
}

// FirewallTWAG are the TWAG nodes' addresses (the firewall's "twag" set),
// from the plan in force (or the one a deployment acts for).
func (p *Provisioner) FirewallTWAG(ctx context.Context) []string {
	of := func(s core.Site) []string {
		s = s.Clone()
		core.Normalize(&s)
		return core.TWAGSources(s)
	}
	if s := siteFrom(ctx); s != nil {
		return of(*s)
	}
	st, _, err := p.load(ctx)
	if err != nil || st.Applied == nil || !st.Deployed {
		return nil
	}
	return of(*st.Applied)
}
