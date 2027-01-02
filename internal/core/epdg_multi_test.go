package core

import (
	"slices"
	"strings"
	"testing"
)

func epdgMultiSite() (Site, HostFacts) {
	s, h := siteL3EasyIMSFull()
	s.IMS.EPDG = "192.0.2.50"
	return s, h
}

func TestEPDGSourcesUnion(t *testing.T) {
	s, _ := epdgMultiSite()
	if got := EPDGSources(s); !slices.Equal(got, []string{"192.0.2.50"}) {
		t.Fatalf("default: %v", got)
	}
	s.IMS.EPDGNodes = []string{"192.0.2.51", "192.0.2.50", "192.0.2.52", "192.0.2.51"}
	if got := EPDGSources(s); !slices.Equal(got, []string{"192.0.2.50", "192.0.2.51", "192.0.2.52"}) {
		t.Fatalf("union: %v", got)
	}
	s.IMS.EPDG = ""
	if !EPDGOn(s) || !slices.Equal(EPDGSources(s), []string{"192.0.2.51", "192.0.2.50", "192.0.2.52"}) {
		t.Fatalf("nodes only: %v", EPDGSources(s))
	}
}

func TestEPDGNodesInDNSClients(t *testing.T) {
	s, _ := epdgMultiSite()
	before := DNSClients(s)
	s.IMS.EPDGNodes = []string{"192.0.2.51", "192.0.2.52"}
	got := DNSClients(s)
	for _, a := range []string{"192.0.2.50", "192.0.2.51", "192.0.2.52"} {
		if !slices.Contains(got, a) {
			t.Errorf("DNS clients %v lack %s", got, a)
		}
	}
	if len(got) != len(before)+2 {
		t.Errorf("before %v after %v", before, got)
	}
}

func TestEPDGSeveralARecords(t *testing.T) {
	s, _ := epdgMultiSite()
	n := EPDGName(s)
	count := func() (out []string) {
		for _, r := range localRecords(s) {
			if r.Name == n {
				out = append(out, r.Address)
			}
		}
		return
	}
	if got := count(); !slices.Equal(got, []string{"192.0.2.50"}) {
		t.Fatalf("default: %v", got)
	}
	s.IMS.EPDGSWu = []string{"192.0.2.53", "192.0.2.50", "192.0.2.54"}
	if got := count(); !slices.Equal(got, []string{"192.0.2.50", "192.0.2.53", "192.0.2.54"}) {
		t.Fatalf("swu: %v", got)
	}
	names := 0
	for _, r := range localNames(s) {
		if r.Name == n && r.NF == "epdg" {
			names++
		}
	}
	if names != 3 {
		t.Errorf("name records %d", names)
	}
	// the operator's own record under the same name stays out
	s.DNS.Records = append(s.DNS.Records, DNSRecord{Name: n, Address: "192.0.2.99"})
	if got := count(); len(got) != 3 {
		t.Errorf("operator record joined: %v", got)
	}
	s.IMS.Enabled = false
	if got := count(); !slices.Equal(got, []string{"192.0.2.99"}) {
		t.Errorf("off: %v", got)
	}
}

func TestEPDGAddressValidation(t *testing.T) {
	for _, c := range []struct {
		name  string
		nodes []string
		swu   []string
		err   string
	}{
		{name: "clean", nodes: []string{"192.0.2.51", "192.0.2.52"}, swu: []string{"192.0.2.53"}},
		{name: "bad node", nodes: []string{"nope"}, err: "ims.epdg_nodes[0]"},
		{name: "multicast", swu: []string{"224.0.0.1"}, err: "ims.epdg_swu[0]"},
		{name: "dup in list", nodes: []string{"192.0.2.51", "192.0.2.51"}, err: "ims.epdg_nodes[1]"},
		{name: "equals epdg", nodes: []string{"192.0.2.50"}, err: "ims.epdg_nodes[0]"},
		{name: "swu equals epdg", swu: []string{"192.0.2.50"}, err: "ims.epdg_swu[0]"},
		{name: "both lists", nodes: []string{"192.0.2.51"}, swu: []string{"192.0.2.51"}, err: "ims.epdg_swu[0]"},
		{name: "pcscf clash", nodes: []string{"192.0.2.70"}, err: "ims.epdg_nodes[0]"},
		{name: "aaa clash", swu: []string{"192.0.2.80"}, err: "ims.epdg_swu[0]"},
	} {
		s, h := epdgMultiSite()
		s.IMS.EPDGNodes, s.IMS.EPDGSWu = c.nodes, c.swu
		var got string
		for _, f := range problemFields(Validate(s, h), SeverityError) {
			if strings.HasPrefix(f, "ims.epdg_") {
				got = f
				break
			}
		}
		if got != c.err {
			t.Errorf("%s: error field %q, want %q", c.name, got, c.err)
		}
	}
}
