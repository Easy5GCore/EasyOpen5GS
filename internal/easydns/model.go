package easydns

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// The changes the core makes to EasyDNS's own documents (the network model
// and the DNS plan). Both are kept as generic JSON: every field the core
// does not change goes back as EasyDNS sent it.

// LoopbackInterface carries a node's own loopback /32 (its name server).
const LoopbackInterface = "dummy-loopback"

// Default dummies of the floating DNS service addresses.
const (
	AuthInterface      = "dummy-dns-auth"
	RecursiveInterface = "dummy-dns-rec"
)

// NodeNet is node a's L3 addressing for step b.
type NodeNet struct {
	TransitInterface string // e.g. ens19
	Transit          string // CIDR, e.g. 192.0.2.20/24
	Loopback         string // the node loopback (ns1), an IPv4 address
}

// FloatingAddr is a floating DNS service /32 and the dummy it lives on.
type FloatingAddr struct {
	Interface string
	Address   string
}

type obj = map[string]any

func decode(raw json.RawMessage) (obj, error) {
	var m obj
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	if m == nil {
		return nil, errors.New("empty document")
	}
	stripSchema(m)
	return m, nil
}

// stripSchema removes huma's $schema members (read-only links).
func stripSchema(v any) {
	switch x := v.(type) {
	case obj:
		delete(x, "$schema")
		for _, e := range x {
			stripSchema(e)
		}
	case []any:
		for _, e := range x {
			stripSchema(e)
		}
	}
}

func list(m obj, k string) []any {
	l, _ := m[k].([]any)
	return l
}

func child(m obj, k string) obj {
	c, _ := m[k].(obj)
	return c
}

func str(m obj, k string) string {
	s, _ := m[k].(string)
	return s
}

func strs(v any) []string {
	var out []string
	for _, e := range asList(v) {
		if s, ok := e.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

func toAny(l []string) []any {
	out := make([]any, len(l))
	for i, s := range l {
		out[i] = s
	}
	return out
}

func findIface(ifs []any, name string) obj {
	for _, e := range ifs {
		if f, ok := e.(obj); ok && str(f, "name") == name {
			return f
		}
	}
	return nil
}

// ifaceHolding is the dummy that holds addr/32 already ("" when none).
func ifaceHolding(ifs []any, addr string) string {
	p := addr + "/32"
	for _, e := range ifs {
		f, ok := e.(obj)
		if !ok || str(f, "kind") != "dummy" {
			continue
		}
		if slices.Contains(strs(f["addresses"]), p) {
			return str(f, "name")
		}
	}
	return ""
}

func newIface(name, kind string, addrs []string) obj {
	return obj{"name": name, "kind": kind, "enabled": true, "dhcp4": false, "dhcp6": false, "accept_ra": false, "addresses": toAny(addrs)}
}

// setIPv4 makes cidr the interface's only IPv4 address (IPv6 ones stay).
func setIPv4(f obj, cidr string) {
	var out []string
	for _, a := range strs(f["addresses"]) {
		if p, err := netip.ParsePrefix(a); err == nil && p.Addr().Is4() {
			continue
		}
		out = append(out, a)
	}
	f["addresses"] = toAny(append([]string{cidr}, out...))
}

// NetworkResult is the model to preview, with the dummies the floating
// addresses ended up on (an address EasyDNS already has keeps its dummy).
type NetworkResult struct {
	Model    json.RawMessage
	Floating []FloatingAddr
}

// BuildNetwork is EasyDNS node a's network model with the L3 addressing a
// node of a pair needs (and a standalone node uses the same way): the
// transit interface with its static IPv4 and OSPF (area 0, priority 0), the
// node loopback /32 on dummy-loopback and the floating DNS /32s on their
// dummies, each announced into OSPF. Everything else is kept.
func BuildNetwork(raw json.RawMessage, n NodeNet, floating []FloatingAddr) (NetworkResult, error) {
	m, err := decode(raw)
	if err != nil {
		return NetworkResult{}, fmt.Errorf("EasyDNS's network model: %w", err)
	}
	tp, err := netip.ParsePrefix(n.Transit)
	if err != nil || !tp.Addr().Is4() {
		return NetworkResult{}, fmt.Errorf("transit %q: an IPv4 address with its prefix length (192.0.2.20/24)", n.Transit)
	}
	if n.TransitInterface == "" {
		return NetworkResult{}, errors.New("the transit interface is missing")
	}
	if !validIPv4(n.Loopback) {
		return NetworkResult{}, fmt.Errorf("loopback %q: an IPv4 address", n.Loopback)
	}
	ifs := list(m, "interfaces")
	// The transit link: static IPv4, up.
	t := findIface(ifs, n.TransitInterface)
	if t == nil {
		t = newIface(n.TransitInterface, "ethernet", nil)
		ifs = append(ifs, t)
	}
	if !slices.Contains(strs(t["addresses"]), tp.String()) {
		setIPv4(t, tp.String())
	}
	t["enabled"], t["dhcp4"] = true, false
	// The node loopback.
	lo := findIface(ifs, LoopbackInterface)
	if lo == nil {
		lo = newIface(LoopbackInterface, "dummy", nil)
		ifs = append(ifs, lo)
	}
	lo["kind"], lo["enabled"] = "dummy", true
	setIPv4(lo, n.Loopback+"/32")
	lo["description"] = "EasyDNS node loopback (name server)"
	// The floating addresses.
	var placed []FloatingAddr
	for _, fa := range floating {
		if !validIPv4(fa.Address) {
			return NetworkResult{}, fmt.Errorf("floating address %q: an IPv4 address", fa.Address)
		}
		name := ifaceHolding(ifs, fa.Address)
		if name == "" || name == LoopbackInterface {
			name = fa.Interface
		}
		f := findIface(ifs, name)
		if f == nil {
			f = newIface(name, "dummy", nil)
			ifs = append(ifs, f)
		}
		f["kind"], f["enabled"] = "dummy", true
		setIPv4(f, fa.Address+"/32")
		placed = append(placed, FloatingAddr{Interface: name, Address: fa.Address})
	}
	m["interfaces"] = ifs
	if _, ok := m["routes"]; !ok {
		m["routes"] = []any{}
	}
	// Routing: OSPF on the transit.
	r := child(m, "routing")
	if r == nil {
		r = obj{"router_id": "", "transits": []any{}, "bfd": obj{"multiplier": 0, "rx_ms": 0, "tx_ms": 0}, "advertise": []any{},
			"import": obj{"preset": "all", "accept": []any{}, "prefer_learned_default": false}, "advanced": ""}
		m["routing"] = r
	}
	if child(r, "ospf") == nil {
		r["ospf"] = obj{"graceful_restart": false, "ipv6": false}
	}
	r["router_id"] = tp.Addr().String()
	transits := list(r, "transits")
	var tr obj
	for _, e := range transits {
		if x, ok := e.(obj); ok && str(x, "interface") == n.TransitInterface {
			tr = x
		}
	}
	if tr == nil {
		tr = obj{"interface": n.TransitInterface}
		transits = append(transits, tr)
	}
	o := child(tr, "ospf")
	if o == nil {
		o = obj{"area": "0", "network": "broadcast", "cost": 0, "hello": 0, "dead": 0, "auth": "none", "key_id": 0, "key_set": false,
			"bfd": false, "mtu_ignore": false, "priority": 0}
		tr["ospf"] = o
	}
	if a := strings.TrimSpace(str(o, "area")); a != "0" && a != "0.0.0.0" {
		o["area"] = "0"
	}
	o["priority"] = 0
	r["transits"] = transits
	// Announcements.
	adv := list(r, "advertise")
	announce := func(prefix, iface, desc string) {
		for _, e := range adv {
			x, ok := e.(obj)
			if !ok || str(x, "prefix") != prefix {
				continue
			}
			via := strs(x["via"])
			if !slices.Contains(via, "ospf") {
				x["via"] = toAny(append(via, "ospf"))
			}
			return
		}
		adv = append(adv, obj{"prefix": prefix, "kind": "service-address", "interface": iface, "via": []any{"ospf"}, "anchor": false, "description": desc})
	}
	announce(n.Loopback+"/32", LoopbackInterface, "EasyDNS node loopback (name server)")
	for _, fa := range placed {
		announce(fa.Address+"/32", fa.Interface, "EasyDNS floating DNS address")
	}
	r["advertise"] = adv
	b, err := json.Marshal(m)
	if err != nil {
		return NetworkResult{}, err
	}
	return NetworkResult{Model: b, Floating: placed}, nil
}

// LiveNetwork is what node a's model already gives (the prefill).
type LiveNetwork struct {
	TransitInterface string
	Transit          string // CIDR
	Loopback         string
	Auth, Recursive  string
}

// loopbackLink is the dummy that carries a node's own loopback (ns1, ns2).
const loopbackLink = "dummy-loopback"

// Over puts the node's live addresses over the model's: the transit
// interface's global IPv4 and the loopback dummy's /32 as they are on the
// node now. The live state wins: a node that left a pair keeps a copy of
// the other node's model, whose addresses are not its own.
func (l LiveNetwork) Over(links []LiveLink) LiveNetwork {
	v4 := func(name string, host bool) string {
		for _, k := range links {
			if k.Name != name {
				continue
			}
			for _, a := range k.Addresses {
				p, err := netip.ParsePrefix(a.CIDR)
				if err != nil || !p.Addr().Is4() || a.Scope == "host" || a.Scope == "link" {
					continue
				}
				if host != (p.Bits() == 32) {
					continue
				}
				return p.String()
			}
		}
		return ""
	}
	if l.TransitInterface != "" {
		if t := v4(l.TransitInterface, false); t != "" {
			l.Transit = t
		}
	}
	if lo := v4(loopbackLink, true); lo != "" {
		l.Loopback = hostOf(lo)
	}
	return l
}

// PreferredZone is the zone the pair's name servers are named in: the one
// that is the parent of most of the others (mnc001.mcc001.3gppnetwork.org
// over its 5gc and epc children), else the first.
func PreferredZone(zones []string) string {
	best, score := "", -1
	for _, z := range zones {
		n := 0
		for _, o := range zones {
			if o != z && strings.HasSuffix(strings.TrimSuffix(o, "."), "."+strings.TrimSuffix(z, ".")) {
				n++
			}
		}
		if n > score {
			best, score = z, n
		}
	}
	return best
}

// SuggestLink proposes a node's pair-link /32 when none is known: the
// address after its loopback (the reference plan's layout). The operator
// confirms it with the rest.
func SuggestLink(loopback string) string {
	a, err := netip.ParseAddr(loopback)
	if err != nil || !a.Is4() {
		return ""
	}
	n := a.Next()
	if !n.IsValid() || n.As4()[3] == 0 || n.As4()[3] == 255 {
		return ""
	}
	return n.String()
}

// ReadNetwork reads a model's L3 addressing: the transit link that runs
// OSPF (with its IPv4), the node loopback, and the floating DNS addresses on
// the default dummies.
func ReadNetwork(raw json.RawMessage) LiveNetwork {
	var out LiveNetwork
	m, err := decode(raw)
	if err != nil {
		return out
	}
	ifs := list(m, "interfaces")
	if r := child(m, "routing"); r != nil && child(r, "ospf") != nil {
		for _, e := range list(r, "transits") {
			x, ok := e.(obj)
			if !ok || child(x, "ospf") == nil {
				continue
			}
			out.TransitInterface = str(x, "interface")
			if f := findIface(ifs, out.TransitInterface); f != nil {
				for _, a := range strs(f["addresses"]) {
					if p, err := netip.ParsePrefix(a); err == nil && p.Addr().Is4() {
						out.Transit = p.String()
						break
					}
				}
			}
			break
		}
	}
	if out.TransitInterface == "" {
		// No OSPF yet (a fresh node): its first interface with an IPv4
		// subnet that is not a dummy.
		for _, e := range ifs {
			f, ok := e.(obj)
			if !ok || str(f, "kind") == "dummy" || f["enabled"] == false {
				continue
			}
			for _, a := range strs(f["addresses"]) {
				if p, err := netip.ParsePrefix(a); err == nil && p.Addr().Is4() && p.Bits() < 32 {
					out.TransitInterface, out.Transit = str(f, "name"), p.String()
					break
				}
			}
			if out.TransitInterface != "" {
				break
			}
		}
	}
	first := func(name string) string {
		if f := findIface(ifs, name); f != nil {
			for _, a := range strs(f["addresses"]) {
				if p, err := netip.ParsePrefix(a); err == nil && p.Addr().Is4() && p.Bits() == 32 {
					return p.Addr().String()
				}
			}
		}
		return ""
	}
	out.Loopback = first(LoopbackInterface)
	out.Auth = first(AuthInterface)
	out.Recursive = first(RecursiveInterface)
	return out
}

// Interfaces are the names of a model's interfaces.
func Interfaces(raw json.RawMessage) []string {
	m, err := decode(raw)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range list(m, "interfaces") {
		if f, ok := e.(obj); ok {
			out = append(out, str(f, "name"))
		}
	}
	return out
}

// ------------------------------------------------------------- DNS plan

// DNSServer is what the core sets in EasyDNS's plan (server).
type DNSServer struct {
	Pair bool
	// Zone names the name servers on a pair: ns1.<zone>. and ns2.<zone>.
	Zone string
	// Loopback is node a's loopback (the standalone listener).
	Loopback string
	// Auth and Recursive are the floating listeners, with the network
	// service (the dummy's name without "dummy-") they live on.
	Auth, AuthService           string
	Recursive, RecursiveService string
	// AllowRecursion is who may recurse: the core's UE pools and its own
	// addresses (EasyDNS does not read the manifest's recursion).
	AllowRecursion []string
	// NodeAddresses are the EasyDNS nodes' own addresses (management,
	// transit, loopbacks): on a pair a listener on one of them (node "")
	// exists on one node only, so the per-node loopback listener replaces it.
	NodeAddresses []string
}

// NSNames are the pair's name servers (ns1 on node a, ns2 on node b).
func NSNames(zone string) (string, string) {
	z := strings.TrimSuffix(strings.TrimSpace(zone), ".")
	return "ns1." + z + ".", "ns2." + z + "."
}

// ServiceOf is a dummy's network service name (dummy-dns-auth: dns-auth).
func ServiceOf(iface string) string { return strings.TrimPrefix(iface, "dummy-") }

// BuildDNSPlan sets the plan's listeners, name servers and recursion for the
// core; everything else stays. It reports whether the server changed.
func BuildDNSPlan(raw json.RawMessage, d DNSServer) (json.RawMessage, bool, error) {
	p, err := decode(raw)
	if err != nil {
		return nil, false, fmt.Errorf("EasyDNS's DNS plan: %w", err)
	}
	srv := child(p, "server")
	if srv == nil {
		return nil, false, errors.New("EasyDNS's DNS plan has no server section")
	}
	before, _ := json.Marshal(srv)
	ours := []any{
		obj{"address": d.Auth, "role": "auth", "service": d.AuthService, "node": "floating"},
		obj{"address": d.Recursive, "role": "recursive", "service": d.RecursiveService, "node": "floating"},
	}
	if d.Pair {
		ours = append(ours, obj{"address": "", "role": "both", "node": "loopback"})
	} else {
		ours = append(ours, obj{"address": d.Loopback, "role": "both"})
	}
	taken := map[string]bool{d.Auth: true, d.Recursive: true, d.Loopback: true}
	if d.Pair {
		for _, a := range d.NodeAddresses {
			taken[a] = true
		}
	}
	for _, e := range list(srv, "listeners") {
		l, ok := e.(obj)
		if !ok {
			continue
		}
		a, node := str(l, "address"), str(l, "node")
		if taken[a] || node == "loopback" || (!d.Pair && (node == "a" || node == "b")) {
			continue
		}
		ours = append(ours, l)
	}
	srv["listeners"] = ours
	if d.Pair {
		ns1, ns2 := NSNames(d.Zone)
		srv["name_servers"] = []any{obj{"name": ns1, "node": "a"}, obj{"name": ns2, "node": "b"}}
	} else {
		delete(srv, "name_servers")
	}
	rec := child(srv, "recursion")
	if rec == nil {
		rec = obj{"dnssec_validation": "auto"}
		srv["recursion"] = rec
	}
	rec["enabled"] = true
	if str(rec, "dnssec_validation") == "" {
		rec["dnssec_validation"] = "auto"
	}
	allow := strs(rec["allow_recursion"])
	for _, a := range d.AllowRecursion {
		if !slices.Contains(allow, a) {
			allow = append(allow, a)
		}
	}
	rec["allow_recursion"] = toAny(allow)
	after, _ := json.Marshal(srv)
	b, err := json.Marshal(p)
	return b, string(before) != string(after), err
}

// SameServer reports whether two plans have the same server section.
func SameServer(a, b json.RawMessage) bool {
	pa, err1 := decode(a)
	pb, err2 := decode(b)
	if err1 != nil || err2 != nil {
		return false
	}
	ja, _ := json.Marshal(child(pa, "server"))
	jb, _ := json.Marshal(child(pb, "server"))
	return string(ja) == string(jb)
}

// PlanFloating are the plan's floating authoritative and recursive
// listener addresses ("" when none).
func PlanFloating(raw json.RawMessage) (auth, recursive string) {
	p, err := decode(raw)
	if err != nil {
		return "", ""
	}
	for _, e := range list(child(p, "server"), "listeners") {
		l, ok := e.(obj)
		if !ok || str(l, "node") != "floating" {
			continue
		}
		switch str(l, "role") {
		case "auth":
			if auth == "" {
				auth = str(l, "address")
			}
		case "recursive":
			if recursive == "" {
				recursive = str(l, "address")
			}
		}
	}
	return auth, recursive
}

// PlanNSZone is the zone of the plan's ns1 name server ("" when none).
func PlanNSZone(raw json.RawMessage) string {
	p, err := decode(raw)
	if err != nil {
		return ""
	}
	for _, e := range list(child(p, "server"), "name_servers") {
		if ns, ok := e.(obj); ok && str(ns, "node") == "a" {
			name := strings.TrimSuffix(str(ns, "name"), ".")
			if _, z, ok := strings.Cut(name, "."); ok {
				return z
			}
		}
	}
	return ""
}
