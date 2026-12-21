package core

import (
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

// propertyCases are the golden cases plus variations.
func propertyCases() []fixture {
	cs := slices.Clone(goldenCases)
	cs = append(cs,
		fixture{"l3-4g", func() (Site, HostFacts) {
			s, h := siteL3Both()
			s.CoreType = Core4G
			Resolve(&s, h)
			return s, h
		}},
		fixture{"l3-both-overrides", func() (Site, HostFacts) {
			s, h := siteL3Both()
			s.Network.L3.NFAddresses["amf"] = "10.0.50.120"
			s.Network.L3.NFAddresses["mme"] = "10.0.50.126"
			Resolve(&s, h)
			return s, h
		}},
		fixture{"l2-5g", func() (Site, HostFacts) {
			s, h := siteL2Both()
			s.CoreType = Core5G
			s.Network.L2.N3.Address = "172.16.0.225/24"
			Resolve(&s, h)
			return s, h
		}},
		fixture{"l2-both-split", func() (Site, HostFacts) {
			h := labHost()
			h.Interfaces[2].Addresses = []string{"192.168.253.225/24"}
			s := defaultsL2(h)
			s.Network.L2.N2 = &Binding{Interface: "ens19", Address: "192.168.253.225/24"}
			s.Network.L2.N3 = &Binding{Interface: "ens19", Address: "192.168.253.226/24"}
			Resolve(&s, h)
			return s, h
		}},
	)
	return cs
}

type renderedCase struct {
	name  string
	site  Site
	files map[string]string // path -> content
	docs  map[string]map[string]any
	ls    []ListenerBinding
	// dns is every A record of the rendered BIND zones: name -> address.
	dns map[string]string
}

var (
	reOrigin = regexp.MustCompile(`(?m)^\$ORIGIN (\S+)\.$`)
	reARec   = regexp.MustCompile(`(?m)^(\S+)\s+IN A\s+(\S+)$`)
)

// zoneRecords reads the A records of the rendered zone files, as BIND
// would load them.
func zoneRecords(files map[string]string) map[string]string {
	out := map[string]string{}
	for p, c := range files {
		if !IsZoneFile(p) {
			continue
		}
		o := reOrigin.FindStringSubmatch(c)
		if o == nil {
			continue
		}
		for _, m := range reARec.FindAllStringSubmatch(c, -1) {
			name := m[1] + "." + o[1]
			if m[1] == "@" {
				name = o[1]
			}
			out[name] = m[2]
		}
	}
	return out
}

// resolve is what an NF's getaddrinfo returns for a name in its file:
// the zone's A record (a literal stays itself).
func (rc renderedCase) resolve(t *testing.T, name string) string {
	t.Helper()
	if _, err := netip.ParseAddr(name); err == nil {
		return name
	}
	a, ok := rc.dns[name]
	if !ok {
		t.Errorf("%s: %s is not in the BIND zones", rc.name, name)
	}
	return a
}

func renderCases(t *testing.T) []renderedCase {
	t.Helper()
	var out []renderedCase
	for _, c := range propertyCases() {
		s, h := c.make()
		if ps := Validate(s, h); HasErrors(ps) {
			t.Fatalf("%s: fixture has errors: %+v", c.name, ps)
		}
		fs, err := Render(s)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		rc := renderedCase{name: c.name, site: s, files: map[string]string{}, docs: map[string]map[string]any{}, ls: Listeners(s)}
		for _, f := range fs {
			rc.files[f.Path] = f.Content
			if strings.HasSuffix(f.Path, ".yaml") {
				var doc map[string]any
				if err := yaml.Unmarshal([]byte(f.Content), &doc); err != nil {
					t.Errorf("%s: %s does not parse: %v", c.name, f.Path, err)
				}
				nf := strings.TrimSuffix(strings.TrimPrefix(f.Path, "/etc/open5gs/"), ".yaml")
				rc.docs[nf] = doc
			}
		}
		rc.dns = zoneRecords(rc.files)
		out = append(out, rc)
	}
	return out
}

func TestRenderedYAMLParses(t *testing.T) {
	for _, rc := range renderCases(t) {
		if len(rc.docs) != len(EnabledNFs(rc.site.CoreType)) {
			t.Errorf("%s: %d NF YAML files, want %d", rc.name, len(rc.docs), len(EnabledNFs(rc.site.CoreType)))
		}
		for nf, doc := range rc.docs {
			if _, ok := doc[nf].(map[string]any); !ok {
				t.Errorf("%s: %s.yaml has no %q section", rc.name, nf, nf)
			}
		}
	}
}

type sockKey struct {
	addr, proto string
	port        int
}

func TestListenersUnique(t *testing.T) {
	for _, rc := range renderCases(t) {
		seen := map[sockKey]string{}
		for _, l := range rc.ls {
			k := sockKey{l.Address, l.Proto, l.Port}
			if prev, dup := seen[k]; dup {
				t.Errorf("%s: %s/%s %s:%d already bound by %s", rc.name, l.NF, l.Role, l.Address, l.Port, prev)
			}
			seen[k] = l.NF + "/" + l.Role
			if _, err := netip.ParseAddr(l.Address); err != nil {
				t.Errorf("%s: %s/%s has address %q", rc.name, l.NF, l.Role, l.Address)
			}
		}
	}
}

func TestL3EveryNFBindsOnlyItsOwn32(t *testing.T) {
	for _, rc := range renderCases(t) {
		if rc.site.Network.Mode != ModeL3 {
			continue
		}
		own := rc.site.Network.L3.NFAddresses
		for _, l := range rc.ls {
			if l.Address != own[l.NF] && l.Address != metricsAddr(l.NF) {
				t.Errorf("%s: %s/%s binds %s, own /32 is %s", rc.name, l.NF, l.Role, l.Address, own[l.NF])
			}
			if l.Role == "metrics" && l.Address != metricsAddr(l.NF) && !imsMetrics(rc.site, l.NF) {
				t.Errorf("%s: %s metrics on %s", rc.name, l.NF, l.Address)
			}
		}
		// The dummies hold exactly the enabled NFs' /32s, BIND's after them
		// and the NTP service's (when the plan has one) last, all
		// advertised; BIND's and NTP's are none of the NFs'.
		n := Network(rc.site)
		dns, ntp := DNSServiceAddress(rc.site), NTPServiceAddress(rc.site)
		extra := 1
		if ntp != "" {
			extra = 2
			if last := n.Dummies[len(n.Dummies)-1]; last.Name != "dummy-ntp" || last.Addresses[0] != ntp+"/32" || ntp == dns {
				t.Errorf("%s: NTP dummy %v (ntp %q)", rc.name, last, ntp)
			}
		}
		if len(n.Dummies) != len(EnabledNFs(rc.site.CoreType))+extra || !slices.Equal(n.Prefixes(), n.Advertise) ||
			dns == "" || n.Dummies[len(EnabledNFs(rc.site.CoreType))].Name != "dummy-dns" || n.Dummies[len(EnabledNFs(rc.site.CoreType))].Addresses[0] != dns+"/32" {
			t.Errorf("%s: dummies %v advertise %v dns %q", rc.name, n.Dummies, n.Advertise, dns)
		}
		for i, nf := range EnabledNFs(rc.site.CoreType) {
			if d := n.Dummies[i]; d.Name != "dummy-"+nf || d.NF != nf || len(d.Addresses) != 1 || d.Addresses[0] != own[nf]+"/32" {
				t.Errorf("%s: dummy %d is %+v, want dummy-%s %s/32", rc.name, i, d, nf, own[nf])
			}
		}
		for _, nf := range EnabledNFs(rc.site.CoreType) {
			if own[nf] == dns {
				t.Errorf("%s: BIND's /32 %s is %s's", rc.name, dns, nf)
			}
		}
	}
}

func TestL2OnlyRANListenersLeaveLoopback(t *testing.T) {
	lo := netip.MustParsePrefix("127.0.0.0/8")
	for _, rc := range renderCases(t) {
		if rc.site.Network.Mode != ModeL2 || PerNFL2(rc.site) != nil {
			continue // per-NF addresses: every listener is off loopback (TestL2PerNF)
		}
		var ran []string
		imsFacing := IMSFacingAddress(rc.site)
		for _, l := range rc.ls {
			a := netip.MustParseAddr(l.Address)
			if l.Address == imsFacing && !l.External {
				// The PCRF and SCP also listen there for EasyIMS.
				if (l.NF != "pcrf" || !strings.HasPrefix(l.Role, "diameter")) && (l.NF != "scp" || l.Role != "sbi") {
					t.Errorf("%s: %s/%s on the IMS-facing address %s", rc.name, l.NF, l.Role, a)
				}
				continue
			}
			if !lo.Contains(a) {
				if !l.External {
					t.Errorf("%s: internal listener %s/%s on %s", rc.name, l.NF, l.Role, a)
				}
				ran = append(ran, l.RAN)
			} else if l.External {
				t.Errorf("%s: RAN listener %s/%s still on loopback %s", rc.name, l.NF, l.Role, a)
			}
		}
		var want []string
		if has4G(rc.site.CoreType) {
			want = append(want, "S1-MME", "S1-U")
		}
		if has5G(rc.site.CoreType) {
			want = append(want, "N3", "N2")
		}
		slices.Sort(ran)
		slices.Sort(want)
		if !slices.Equal(ran, want) {
			t.Errorf("%s: external listeners %v, want %v", rc.name, ran, want)
		}
	}
}

// listenerSet is (nf, role, address, port) of the expected listeners.
type lkey struct {
	nf, role, addr string
	port           int
}

func listenerSet(ls []ListenerBinding) map[lkey]bool {
	m := map[lkey]bool{}
	for _, l := range ls {
		m[lkey{l.NF, l.Role, l.Address, l.Port}] = true
	}
	return m
}

var (
	reListenOn = regexp.MustCompile(`(?m)^ListenOn = "([^"]+)";`)
	reIdentity = regexp.MustCompile(`(?m)^Identity = "([^"]+)";`)
	reConnect  = regexp.MustCompile(`(?m)^ConnectPeer = "([^"]+)" \{ No_TLS; \};`)
)

func toInt(v any) int {
	n, _ := strconv.Atoi(fmt.Sprint(v))
	return n
}

// TestRenderedServersMatchListeners: what the files bind is exactly what
// Listeners reports.
func TestRenderedServersMatchListeners(t *testing.T) {
	for _, rc := range renderCases(t) {
		got := map[lkey]bool{}
		for nf, doc := range rc.docs {
			root, _ := doc[nf].(map[string]any)
			for role, v := range root {
				sec, ok := v.(map[string]any)
				if !ok {
					continue
				}
				servers, _ := sec["server"].([]any)
				for _, it := range servers {
					e, _ := it.(map[string]any)
					port := rolePorts[role]
					if p, ok := e["port"]; ok {
						port = toInt(p)
					}
					got[lkey{nf, role, rc.resolve(t, fmt.Sprint(e["address"])), port}] = true
				}
			}
		}
		for p, c := range rc.files {
			if strings.HasPrefix(p, "/etc/freeDiameter/") {
				nf := strings.TrimSuffix(strings.TrimPrefix(p, "/etc/freeDiameter/"), ".conf")
				for _, m := range reListenOn.FindAllStringSubmatch(c, -1) {
					got[lkey{nf, "diameter", m[1], rolePorts["diameter"]}] = true
					got[lkey{nf, "diameter-tls", m[1], rolePorts["diameter-tls"]}] = true
				}
			}
		}
		want := listenerSet(rc.ls)
		for k := range want {
			if !got[k] {
				t.Errorf("%s: listener %+v is not in the rendered files", rc.name, k)
			}
		}
		for k := range got {
			if !want[k] {
				t.Errorf("%s: rendered server %+v is not a listener", rc.name, k)
			}
		}
	}
}

// TestClientReferencesResolve: every client reference points at a
// listener of the right NF and role.
func TestClientReferencesResolve(t *testing.T) {
	for _, rc := range renderCases(t) {
		want := listenerSet(rc.ls)
		refs := 0
		for nf, doc := range rc.docs {
			root, _ := doc[nf].(map[string]any)
			for role, v := range root {
				sec, ok := v.(map[string]any)
				if !ok {
					continue
				}
				clients, _ := sec["client"].(map[string]any)
				for peer, lv := range clients {
					target := peer
					if peer == "nsi" {
						target = "nrf" // NSSF's NSI list points at the NRF
					}
					list, _ := lv.([]any)
					for _, it := range list {
						e, _ := it.(map[string]any)
						var addr string
						port := rolePorts[role]
						if u, ok := e["uri"]; ok {
							pu, err := url.Parse(fmt.Sprint(u))
							if err != nil || pu.Scheme != "http" {
								t.Errorf("%s: %s %s.client.%s uri %v", rc.name, nf, role, peer, u)
								continue
							}
							addr, port = pu.Hostname(), toInt(pu.Port())
						} else {
							addr = fmt.Sprint(e["address"])
						}
						refs++
						if _, err := netip.ParseAddr(addr); err == nil {
							t.Errorf("%s: %s %s.client.%s is the literal %s, not a name", rc.name, nf, role, peer, addr)
						}
						addr = rc.resolve(t, addr)
						if !want[lkey{target, role, addr, port}] {
							t.Errorf("%s: %s %s.client.%s -> %s:%d is not a %s %s listener", rc.name, nf, role, peer, addr, port, target, role)
						}
					}
				}
			}
			if fd, ok := root["freeDiameter"]; ok {
				if _, ok := rc.files[fmt.Sprint(fd)]; !ok {
					t.Errorf("%s: %s points at %v, which is not rendered", rc.name, nf, fd)
				}
			}
		}
		for p, c := range rc.files {
			if !strings.HasPrefix(p, "/etc/freeDiameter/") {
				continue
			}
			own := reIdentity.FindStringSubmatch(c)
			if own == nil || rc.resolve(t, own[1]) == "" {
				t.Errorf("%s: %s has no resolvable Identity", rc.name, p)
			} else if lo := reListenOn.FindStringSubmatch(c); lo == nil || lo[1] != rc.resolve(t, own[1]) {
				t.Errorf("%s: %s listens on %v, its Identity %s resolves to %s", rc.name, p, lo, own[1], rc.resolve(t, own[1]))
			}
			if strings.Contains(c, "ConnectTo = \"127.") {
				t.Errorf("%s: %s connects to a loopback literal", rc.name, p)
			}
			for _, m := range reConnect.FindAllStringSubmatch(c, -1) {
				refs++
				peer := strings.SplitN(m[1], ".", 2)[0]
				// freeDiameter resolves the peer's identity: it must be the
				// peer's Diameter listener.
				if !want[lkey{peer, "diameter", rc.resolve(t, m[1]), rolePorts["diameter"]}] {
					t.Errorf("%s: %s peer %s resolves to %s, not the %s Diameter listener", rc.name, p, m[1], rc.resolve(t, m[1]), peer)
				}
				id := reIdentity.FindStringSubmatch(rc.files["/etc/freeDiameter/"+peer+".conf"])
				if id == nil || id[1] != m[1] {
					t.Errorf("%s: %s connects to %s but that peer's Identity is %v", rc.name, p, m[1], id)
				}
			}
		}
		// Every NF but nrf, upf, sgwu, hss and pcrf has client references.
		min := 0
		for _, nf := range EnabledNFs(rc.site.CoreType) {
			if !slices.Contains([]string{"nrf", "upf", "sgwu", "hss", "pcrf"}, nf) {
				min++
			}
		}
		if refs < min {
			t.Errorf("%s: only %d client references, want at least %d", rc.name, refs, min)
		}
	}
}

// TestSMFDiameterFollowsCoreType: 5G-only drops the freeDiameter key and
// every Diameter file; 4G keeps both links.
func TestSMFDiameterFollowsCoreType(t *testing.T) {
	for _, rc := range renderCases(t) {
		_, hasKey := rc.docs["smf"]["smf"].(map[string]any)["freeDiameter"]
		n := 0
		for p := range rc.files {
			if strings.HasPrefix(p, "/etc/freeDiameter/") {
				n++
			}
		}
		if has4G(rc.site.CoreType) != hasKey || (has4G(rc.site.CoreType) && n != 4) || (!has4G(rc.site.CoreType) && n != 0) {
			t.Errorf("%s: smf freeDiameter key %v, %d Diameter files", rc.name, hasKey, n)
		}
	}
}

// reIPv4 finds IPv4 literals.
var reIPv4 = regexp.MustCompile(`\b(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3})\b`)

// TestNoAddressLiteralsInOpen5GSFiles: the Open5GS files name every
// service; the only IPv4 literals left are UE-facing data (UE pools and
// their gateways, the DNS servers and P-CSCFs handed to UEs). freeDiameter
// keeps its ListenOn (it takes no name) and the external Rx peer's address.
func TestNoAddressLiteralsInOpen5GSFiles(t *testing.T) {
	for _, rc := range renderCases(t) {
		allowed := map[string]bool{}
		for _, d := range rc.site.DNNs {
			p, _ := netip.ParsePrefix(d.Subnet)
			allowed[p.Addr().String()], allowed[d.Gateway] = true, true
			for _, a := range append(slices.Clone(d.DNS), d.PCSCF...) {
				allowed[a] = true
			}
		}
		for _, a := range rc.site.IMS.PCSCF {
			allowed[a] = true
		}
		// L2: the SCP's second SBI server is the IMS-facing address (a
		// literal: it is not one of the core's names).
		if x := IMSFacingAddress(rc.site); x != "" {
			allowed[x] = true
		}
		connectTo := []string{rc.site.IMS.PCSCFAddress}
		for _, a := range rc.site.IMS.AAAPeers {
			connectTo = append(connectTo, a.Address)
		}
		for p, c := range rc.files {
			switch {
			case strings.HasPrefix(p, "/etc/open5gs/"):
				for _, m := range reIPv4.FindAllString(c, -1) {
					if !allowed[m] {
						t.Errorf("%s: %s holds the literal %s", rc.name, p, m)
					}
				}
				if strings.Contains(c, "127.") {
					t.Errorf("%s: %s holds a loopback literal", rc.name, p)
				}
			case strings.HasPrefix(p, "/etc/freeDiameter/"):
				for _, l := range strings.Split(c, "\n") {
					if strings.HasPrefix(l, "#") || !reIPv4.MatchString(l) {
						continue
					}
					if !strings.HasPrefix(l, "ListenOn = ") && !slices.ContainsFunc(connectTo, func(a string) bool {
						return a != "" && strings.Contains(l, "ConnectTo = \""+a+"\"")
					}) {
						t.Errorf("%s: %s: unexpected literal in %q", rc.name, p, l)
					}
				}
			}
		}
	}
}

// TestZonesCoverEveryName: every listener's name resolves to the
// listener's address, and the zones hold exactly Names.
func TestZonesCoverEveryName(t *testing.T) {
	for _, rc := range renderCases(t) {
		for _, l := range rc.ls {
			if l.Name == "" && l.Address == IMSFacingAddress(rc.site) {
				continue // the IMS-facing listeners have no name
			}
			if got := rc.resolve(t, l.Name); got != l.Address {
				t.Errorf("%s: %s resolves to %s, the %s %s listener is on %s", rc.name, l.Name, got, l.NF, l.Role, l.Address)
			}
		}
		recs := Names(rc.site)
		// Each zone adds ns.<zone>; a parent zone also ns.ims.<zone>.
		if len(recs) != len(rc.dns)-len(zones(rc.site))-len(ownZones(rc.site))-len(parentZones(rc.site)) {
			t.Errorf("%s: %d names, %d zone records", rc.name, len(recs), len(rc.dns))
		}
		for _, r := range recs {
			// A name lives in its own zone, never in the delegating parent.
			// (Local records, the ePDG's among them, may be in the public one.)
			if isParentZone(rc.site, r.Zone) && r.NF != "dns" && r.NF != "epdg" {
				t.Errorf("%s: %s is in the parent zone %s", rc.name, r.Name, r.Zone)
			}
			if rc.dns[r.Name] != r.Address {
				t.Errorf("%s: %s is %s in the zone, %s in Names", rc.name, r.Name, rc.dns[r.Name], r.Address)
			}
		}
		if rc.site.Network.Mode == ModeL3 {
			for _, r := range recs {
				if r.Role != "metrics" && strings.HasPrefix(r.Address, "127.") {
					t.Errorf("%s: L3 name %s on loopback %s", rc.name, r.Name, r.Address)
				}
			}
		}
	}
}
