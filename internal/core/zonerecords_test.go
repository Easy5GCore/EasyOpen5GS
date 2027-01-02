package core

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// zoneFileRecords reads a rendered zone file's records as
// "name type rdata" with absolute names (the SOA aside).
func zoneFileRecords(t *testing.T, zone, content string) []string {
	t.Helper()
	abs := func(n string) string {
		if n == "@" {
			return zone + "."
		}
		return n + "." + zone + "."
	}
	var out []string
	for _, line := range strings.Split(content, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || f[1] != "IN" || f[2] == "SOA" || strings.HasPrefix(line, ";") {
			continue
		}
		data := f[3]
		if f[2] == "NS" {
			data = abs(data)
		}
		out = append(out, fmt.Sprintf("%s %s %s", abs(f[0]), f[2], data))
	}
	return out
}

// DNSZones is exactly what the BIND files hold: the zones named.conf.local
// lists, in its order, each with its zone file's records; BindListen is the
// listen-on of named.conf.options. Checked against every golden case.
func TestDNSZonesMatchZoneFiles(t *testing.T) {
	reZone := regexp.MustCompile(`(?m)^zone "([^"]+)"`)
	reListen := regexp.MustCompile(`(?m)^\s*listen-on port 53 \{ ([^}]*)\};`)
	for _, c := range goldenCases {
		t.Run(c.name, func(t *testing.T) {
			s, _ := c.make()
			dir := filepath.Join("testdata", "golden", c.name)
			local, err := os.ReadFile(filepath.Join(dir, strings.TrimPrefix(BindLocalPath, "/")))
			if err != nil {
				t.Fatal(err)
			}
			var want []string
			for _, m := range reZone.FindAllStringSubmatch(string(local), -1) {
				want = append(want, m[1])
			}
			zs := DNSZones(s)
			var got []string
			for _, z := range zs {
				got = append(got, z.Name)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("zones %v, named.conf.local %v", got, want)
			}
			for _, z := range zs {
				b, err := os.ReadFile(filepath.Join(dir, strings.TrimPrefix(zonePath(z.Name), "/")))
				if err != nil {
					t.Fatal(err)
				}
				var recs []string
				for _, r := range z.Records {
					if r.Rule == "" || r.Reason == "" || !strings.HasSuffix(r.Name, ".") {
						t.Errorf("%s: record %+v lacks a rule, a reason or an absolute name", z.Name, r)
					}
					recs = append(recs, fmt.Sprintf("%s %s %s", r.Name, r.Type, r.RData))
				}
				if file := zoneFileRecords(t, z.Name, string(b)); !slices.Equal(recs, file) {
					t.Errorf("%s:\n records %v\n file    %v", z.Name, recs, file)
				}
				if z.Purpose == "" || z.SOA.MName != "ns."+z.Name+"." {
					t.Errorf("%s: purpose %q, soa %+v", z.Name, z.Purpose, z.SOA)
				}
			}
			opts, err := os.ReadFile(filepath.Join(dir, strings.TrimPrefix(BindOptionsPath, "/")))
			if err != nil {
				t.Fatal(err)
			}
			m := reListen.FindStringSubmatch(string(opts))
			if m == nil {
				t.Fatal("no listen-on")
			}
			var listen []string
			for _, a := range strings.Split(m[1], ";") {
				if a = strings.TrimSpace(a); a != "" && a != dnsListen {
					listen = append(listen, a)
				}
			}
			if got := BindListen(s); !slices.Equal(got, listen) && !(len(got) == 0 && len(listen) == 0) {
				t.Errorf("BindListen %v, listen-on %v", got, listen)
			}
		})
	}
}
