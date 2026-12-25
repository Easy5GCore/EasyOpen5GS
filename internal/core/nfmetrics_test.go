package core

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

// metricsNFsAdded are the NFs that got a metrics server after the first
// seven (MME, SMF, UPF, HSS, PCRF, AMF, PCF) and the SGW-U.
var metricsNFsAdded = []string{"sgwc", "nrf", "scp", "ausf", "udm", "udr", "nssf", "bsf"}

// Every core NF renders a metrics block on 127.0.9.<order>:9090 and lists the
// listener, in every layout where it runs.
func TestEveryNFMetricsOnByDefault(t *testing.T) {
	for _, nf := range metricsNFsAdded {
		n, _ := nfByName(nf)
		if !n.metrics {
			t.Fatalf("nfTable: %s has no metrics", nf)
		}
		if got := metricsAddr(nf); got != "127.0.9."+strconv.Itoa(n.order) {
			t.Errorf("metricsAddr(%s) = %s", nf, got)
		}
	}
	seen := map[string]bool{}
	for _, c := range propertyCases() {
		s, _ := c.make()
		files, err := Render(s)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		for _, nf := range metricsNFsAdded {
			if !slices.Contains(EnabledNFs(s.CoreType), nf) {
				continue
			}
			seen[nf] = true
			var body string
			for _, f := range files {
				if f.Path == "/etc/open5gs/"+nf+".yaml" {
					body = f.Content
				}
			}
			if !strings.Contains(body, "\n  metrics:\n    server:\n      - address: ") || !strings.Contains(body, "        port: 9090\n") {
				t.Errorf("%s: %s.yaml has no metrics block:\n%s", c.name, nf, body)
			}
			n, _ := nfByName(nf)
			found := false
			for _, l := range Listeners(s) {
				if l.NF == nf && l.Role == "metrics" {
					found = true
					if l.Port != 9090 || l.Address != "127.0.9."+strconv.Itoa(n.order) {
						t.Errorf("%s: %s metrics listener %+v", c.name, nf, l)
					}
				}
			}
			if !found {
				t.Errorf("%s: no %s metrics listener", c.name, nf)
			}
		}
	}
	for _, nf := range metricsNFsAdded {
		if !seen[nf] {
			t.Errorf("no property case runs %s", nf)
		}
	}
}

// Sharing with EasyIMS is unchanged: only the original five are read.
func TestNewMetricsNFsNotSharedWithIMS(t *testing.T) {
	for _, nf := range metricsNFsAdded {
		if slices.Contains(imsMetricsNFs, nf) {
			t.Errorf("imsMetricsNFs lists %s", nf)
		}
	}
}
