package core

import (
	"slices"
	"strings"
	"testing"
)

// The SGW-U exports its native relay counters (globex5gs_sgwu_relay_*) from
// a metrics server like every other NF: the rendered file carries the block,
// the plan lists the listener on 127.0.9.<order>:9090, and the 4G and 5G
// layouts agree.
func TestSGWUMetricsOnByDefault(t *testing.T) {
	n, _ := nfByName("sgwu")
	if !n.metrics {
		t.Fatal("nfTable: sgwu has no metrics")
	}
	for _, c := range propertyCases() {
		s, _ := c.make()
		if !slices.Contains(EnabledNFs(s.CoreType), "sgwu") {
			continue
		}
		files, err := Render(s)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		var body string
		for _, f := range files {
			if f.Path == "/etc/open5gs/sgwu.yaml" {
				body = f.Content
			}
		}
		if !strings.Contains(body, "\n  metrics:\n    server:\n      - address: ") || !strings.Contains(body, "        port: 9090\n") {
			t.Errorf("%s: sgwu.yaml has no metrics block:\n%s", c.name, body)
		}
		found := false
		for _, l := range Listeners(s) {
			if l.NF == "sgwu" && l.Role == "metrics" {
				found = true
				if l.Port != 9090 || l.Address != "127.0.9.3" {
					t.Errorf("%s: sgwu metrics listener %+v", c.name, l)
				}
			}
		}
		if !found {
			t.Errorf("%s: no sgwu metrics listener", c.name)
		}
	}
	if got := metricsAddr("sgwu"); got != "127.0.9.3" {
		t.Errorf("metricsAddr(sgwu) = %s", got)
	}
}

// Sharing metrics with EasyIMS is unchanged: the SGW-U is not one of the NFs
// EasyIMS reads.
func TestSGWUMetricsNotSharedWithIMS(t *testing.T) {
	if slices.Contains(imsMetricsNFs, "sgwu") {
		t.Fatal("imsMetricsNFs lists sgwu")
	}
}
