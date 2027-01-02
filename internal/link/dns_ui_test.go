package link

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// Every record rule and zone purpose the DNS manifest can carry has its
// words on the core's DNS page (web/src/lib/dnspage.ts): the Records tab
// explains each record by them.
func TestUIExplainsEveryDNSRule(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "lib", "dnspage.ts"))
	if err != nil {
		t.Skip("no web sources:", err)
	}
	ui := string(b)
	rr, _ := reflect.TypeOf(DNSRR{}).FieldByName("Rule")
	rules := regexp.MustCompile(`\b[a-z]+\.[a-z-]+\b`).FindAllString(rr.Tag.Get("doc"), -1)
	if len(rules) < 12 {
		t.Fatalf("found only %d rules in DNSRR.Rule's doc", len(rules))
	}
	z, _ := reflect.TypeOf(DNSZone{}).FieldByName("Purpose")
	purposes := strings.Split(z.Tag.Get("enum"), ",")
	// Every rule the zones of a full plan use is in the doc too.
	s, h := siteDNSClients()
	m := BuildDNSManifest(DNSManifestInput{Site: s, Deployed: true, Host: h, InstanceID: "x", Revision: 1})
	for _, zn := range m.Zones {
		for _, r := range zn.Records {
			if !strings.Contains(rr.Tag.Get("doc"), r.Rule) {
				t.Errorf("rule %s is not in DNSRR.Rule's doc", r.Rule)
			}
		}
	}
	for _, k := range append(rules, purposes...) {
		if !strings.Contains(ui, `"`+k+`": {`) && !regexp.MustCompile(`(?m)^\s+`+regexp.QuoteMeta(k)+`: \{`).MatchString(ui) {
			t.Errorf("web/src/lib/dnspage.ts does not explain %s", k)
		}
	}
}
