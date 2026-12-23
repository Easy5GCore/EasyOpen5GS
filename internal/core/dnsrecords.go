package core

// The operator's records (dns.records) beyond plain A records: typed
// records (AAAA, CNAME, SRV, NAPTR, TXT, MX, PTR) placed in the zone that
// holds their name, and overrides, an A record that answers one of the
// core's own names with another address. Generated records stay the
// plan's; an override replaces the generated A record of its name only.

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Record types of dns.records ("" is A).
var RecordTypes = []string{"A", "AAAA", "CNAME", "SRV", "NAPTR", "TXT", "MX", "PTR"}

// reOwnerName is a record owner: as reDNSName, labels may also start with
// an underscore (SRV and NAPTR service labels such as _sip._udp).
var reOwnerName = regexp.MustCompile(`^(_?[a-z0-9]([a-z0-9_-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// ValidOwnerName reports whether n is a usable owner of a typed record.
func ValidOwnerName(n string) bool { return len(n) <= 253 && reOwnerName.MatchString(n) }

// RecordType is a record's type, A when empty.
func RecordType(r DNSRecord) string {
	if t := strings.ToUpper(strings.TrimSpace(r.Type)); t != "" {
		return t
	}
	return "A"
}

// isOverride: an A record that answers one of the core's own names.
func isOverride(r DNSRecord) bool { return r.Override && RecordType(r) == "A" }

// overrides are the usable overrides by name.
func overrides(s Site) map[string]string {
	out := map[string]string{}
	for _, r := range s.DNS.Records {
		if !isOverride(r) {
			continue
		}
		if a, ok := parseV4(r.Address); ok {
			out[r.Name] = a.String()
		}
	}
	return out
}

// typedRecord is a usable typed record as the zone files write it.
type typedRecord struct {
	Name, Type, Data string
	TTL              int
}

// typedRecords are the usable records of dns.records that are not A
// records, in order, each once.
func typedRecords(s Site) []typedRecord {
	var out []typedRecord
	for _, r := range s.DNS.Records {
		t := RecordType(r)
		if t == "A" || !ValidOwnerName(r.Name) {
			continue
		}
		d, err := recordData(t, r)
		if err != nil {
			continue
		}
		tr := typedRecord{Name: r.Name, Type: t, Data: d, TTL: max(r.TTL, 0)}
		if !slices.Contains(out, tr) {
			out = append(out, tr)
		}
	}
	return out
}

// absName makes a target name absolute (the trailing dot).
func absName(n string) string {
	n = strings.ToLower(strings.TrimSpace(n))
	if n == "." || strings.HasSuffix(n, ".") {
		return n
	}
	return n + "."
}

func validTarget(n string) bool {
	n = strings.TrimSuffix(strings.ToLower(n), ".")
	return n == "" || ValidOwnerName(n) || ValidDNSName(n)
}

func u16(f string) bool {
	n, err := strconv.Atoi(f)
	return err == nil && n >= 0 && n <= 65535
}

// recordData is a typed record's data in presentation form (target names
// absolute), or why it is not usable.
func recordData(t string, r DNSRecord) (string, error) {
	d := strings.Join(strings.Fields(r.Data), " ")
	switch t {
	case "AAAA":
		a, err := netip.ParseAddr(strings.TrimSpace(r.Address))
		if err != nil || !a.Is6() || a.Is4In6() {
			return "", fmt.Errorf("the address %q is not an IPv6 address", r.Address)
		}
		return a.String(), nil
	case "CNAME", "PTR":
		if d == "" || strings.Contains(d, " ") || !validTarget(d) {
			return "", fmt.Errorf("%q is not a name", r.Data)
		}
		return absName(d), nil
	case "MX": // preference exchange
		f := strings.Fields(d)
		if len(f) != 2 || !u16(f[0]) || !validTarget(f[1]) {
			return "", fmt.Errorf("%q: give the preference and the mail server (10 mail.example.net.)", r.Data)
		}
		return f[0] + " " + absName(f[1]), nil
	case "SRV": // priority weight port target
		f := strings.Fields(d)
		if len(f) != 4 || !u16(f[0]) || !u16(f[1]) || !u16(f[2]) || !validTarget(f[3]) {
			return "", fmt.Errorf("%q: give priority, weight, port and target (0 0 5060 sip.example.net.)", r.Data)
		}
		return strings.Join(f[:3], " ") + " " + absName(f[3]), nil
	case "NAPTR": // order preference "flags" "service" "regexp" replacement
		m := reNAPTR.FindStringSubmatch(d)
		if m == nil || !u16(m[1]) || !u16(m[2]) || !validTarget(m[6]) {
			return "", fmt.Errorf(`%q: give order, preference, "flags", "service", "regexp" and replacement (10 50 "s" "SIP+D2U" "" _sip._udp.example.net.)`, r.Data)
		}
		return fmt.Sprintf(`%s %s "%s" "%s" "%s" %s`, m[1], m[2], m[3], m[4], m[5], absName(m[6])), nil
	case "TXT":
		if d == "" || len(d) > 1024 || strings.ContainsAny(d, "\n;") {
			return "", fmt.Errorf("the text is empty, longer than 1024 characters, or holds a ; or a new line")
		}
		if !strings.HasPrefix(d, `"`) {
			d = `"` + strings.ReplaceAll(d, `"`, `\"`) + `"`
		}
		return d, nil
	}
	return "", fmt.Errorf("type %q: one of %s", r.Type, strings.Join(RecordTypes, ", "))
}

var reNAPTR = regexp.MustCompile(`^(\d+) (\d+) "([^"]*)" "([^"]*)" "([^"]*)" (\S+)$`)

// validateRecords checks dns.records: names, addresses and data per type,
// duplicates, overrides of the core's own names (core: the generated
// names, with the address each has in the plan).
func validateRecords(p *problems, s Site, own map[string]string, zoneNames map[string]bool) {
	seen := map[string]bool{}
	if imsOn(s) && s.IMS.EPDG != "" {
		seen[EPDGName(s)+" A"] = true
	}
	cname := map[string]bool{}
	other := map[string]bool{}
	for _, r := range s.DNS.Records {
		if RecordType(r) == "CNAME" {
			cname[r.Name] = true
		} else {
			other[r.Name] = true
		}
	}
	for k, r := range s.DNS.Records {
		f := fmt.Sprintf("dns.records[%d]", k)
		t := RecordType(r)
		if !slices.Contains(RecordTypes, t) {
			p.err(f+".type", "Type %q is not one of %s.", r.Type, strings.Join(RecordTypes, ", "))
			continue
		}
		if r.TTL < 0 || r.TTL > 86400 {
			p.err(f+".ttl", "The TTL %d is not 0 (the zone's) to 86400 seconds.", r.TTL)
		}
		if r.Override && t != "A" {
			p.err(f+".override", "Only an A record overrides: the core's own names are A records.")
		}
		if t == "A" {
			switch {
			case !ValidDNSName(r.Name):
				p.err(f+".name", "%q is not a valid DNS name: labels of a-z, 0-9 and hyphens (63 characters each, 253 in all) and at least one dot.", r.Name)
			case zoneNames[r.Name] && !r.Override:
				p.err(f+".name", "%s is one of the core's zones.", r.Name)
			case own[r.Name] != "" && !r.Override:
				p.err(f+".name", "%s is one of the core's own names (it answers %s): tick Override to answer it with this address instead.", r.Name, own[r.Name])
			case r.Override && own[r.Name] == "":
				p.err(f+".override", "%s is not one of the core's own names: there is nothing to override (untick Override).", r.Name)
			case seen[r.Name+" A"]:
				p.err(f+".name", "%s is listed twice.", r.Name)
			}
			seen[r.Name+" A"] = true
			a, ok := parseV4(r.Address)
			if !ok || badHost(a) != "" {
				p.err(f+".address", "The address %q is not a usable IPv4 address.", r.Address)
			} else if r.Override && own[r.Name] != "" {
				if own[r.Name] == a.String() {
					p.warn(f+".address", "The override answers %s with %s, the address the core gives it anyway.", r.Name, a)
				} else {
					p.warn(f, "Override: %s answers %s instead of %s. Every NF and phone that reaches it by name follows; the NF itself still listens on %s.",
						r.Name, a, own[r.Name], own[r.Name])
				}
			}
			continue
		}
		if !ValidOwnerName(r.Name) {
			p.err(f+".name", "%q is not a valid record name: labels of a-z, 0-9, hyphens and underscores (_sip._udp) and at least one dot.", r.Name)
			continue
		}
		d, err := recordData(t, r)
		if err != nil {
			field := ".data"
			if t == "AAAA" {
				field = ".address"
			}
			p.err(f+field, "%s: %v.", t, err)
			continue
		}
		key := r.Name + " " + t + " " + d
		switch {
		case seen[key]:
			p.err(f, "%s %s %s is listed twice.", r.Name, t, d)
		case t == "CNAME" && (own[r.Name] != "" || zoneNames[r.Name] || other[r.Name]):
			p.err(f+".name", "%s has other records (a CNAME name holds nothing else): pick a name of its own.", r.Name)
		case t == "CNAME" && strings.TrimSuffix(d, ".") == r.Name:
			p.err(f+".data", "The CNAME points at itself.")
		}
		seen[key] = true
		if t != "CNAME" && cname[r.Name] {
			p.err(f+".name", "%s is a CNAME's name: it holds nothing else.", r.Name)
		}
	}
}
