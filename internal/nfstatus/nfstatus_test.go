package nfstatus

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/paulmataruso/easyopen5gs/internal/agentapi"
	"github.com/paulmataruso/easyopen5gs/internal/core"
	"github.com/paulmataruso/easyopen5gs/internal/network"
)

type fakeSites struct{ s *core.Site }

func (f fakeSites) Applied() (*core.Site, bool) { return f.s, f.s != nil }

type fakeAgent struct {
	fail   bool
	socks  map[string][]agentapi.Listener
	asked  []string
	active map[string]bool
}

func (f *fakeAgent) Units(_ context.Context, names []string) ([]agentapi.UnitStatus, error) {
	if f.fail {
		return nil, errors.New("agent unavailable")
	}
	f.asked = names
	var out []agentapi.UnitStatus
	for _, n := range names {
		u := agentapi.UnitStatus{Name: n, ActiveState: "inactive", SubState: "dead", UnitFileState: "disabled"}
		if f.active[n] {
			u.ActiveState, u.SubState, u.UnitFileState = "active", "running", "enabled"
			u.ActiveSince = time.Date(2026, 12, 1, 10, 0, 0, 0, time.FixedZone("x", 3600))
		}
		out = append(out, u)
	}
	return out, nil
}

func (f *fakeAgent) Listeners(_ context.Context, units []string) ([]agentapi.UnitListeners, error) {
	if f.fail {
		return nil, errors.New("agent unavailable")
	}
	var out []agentapi.UnitListeners
	for _, u := range units {
		out = append(out, agentapi.UnitListeners{Unit: u, Listeners: f.socks[u]})
	}
	return out, nil
}

type fakeRouting struct{ calls int }

func (f *fakeRouting) CachedRoutingStatus(context.Context, time.Duration) (*network.RoutingStatus, error) {
	f.calls++
	return &network.RoutingStatus{RouterID: "192.0.2.1", OSPF: &network.OSPFStatus{Neighbors: []network.OSPFNeighbor{
		{RouterID: "192.0.2.9", Address: "192.0.2.9", State: "Full", Interface: "ens19"},
		{RouterID: "192.0.2.8", Address: "fe80::1", State: "Full", Interface: "ens19", IPv6: true},
		{RouterID: "192.0.2.7", Address: "192.0.2.7", State: "2-Way", Role: "DROther", Interface: "ens19"},
	}}}, nil
}

func l3Site(t *testing.T, coreType string) *core.Site {
	t.Helper()
	h := core.HostFacts{Interfaces: []core.HostIf{
		{Name: "lo", Kind: "loopback", Addresses: []string{"127.0.0.1/8"}, Up: true},
		{Name: "eth0", Kind: "ethernet", Addresses: []string{"198.51.100.10/24"}, Up: true},
		{Name: "eth1", Kind: "ethernet", Up: true},
	}, DefaultInterface: "eth0", MgmtAddress: "198.51.100.10"}
	s := core.Defaults(h)
	s.CoreType = coreType
	s.Network.Mode = core.ModeL3
	if s.Network.L3 == nil {
		s.Network.L3 = &core.L3{}
	}
	s.Network.L3.TransitInterface = "eth1"
	s.Network.L3.TransitAddress = "192.0.2.1/24"
	s.Network.L3.Block = "203.0.113.0/27"
	addrs, err := core.Allocate(s.Network.L3.Block, core.EnabledNFs(coreType), nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Network.L3.NFAddresses = addrs
	return &s
}

const amfMetrics = `# HELP gnb gNBs
# TYPE gnb gauge
gnb 2
ran_ue 5
amf_session 3
fivegs_amffunction_rm_registeredsubnbr{plmnid="00101",snssai="1"} 4
`

const smfMetrics = `ues_active 4
pfcp_sessions_active 6
fivegs_smffunction_sm_sessionnbr{plmnid="00101",snssai="1-000001"} 2
fivegs_smffunction_sm_sessionnbr{plmnid="00101",snssai="1"} 3
`

func TestStatusL3(t *testing.T) {
	site := l3Site(t, core.Core5G)
	amf := site.Network.L3.NFAddresses["amf"]
	ag := &fakeAgent{active: map[string]bool{"open5gs-amfd.service": true, "open5gs-smfd.service": true},
		socks: map[string][]agentapi.Listener{
			"open5gs-amfd.service": {{Proto: "tcp", Addr: amf, Port: 7777}, {Proto: "sctp", Addr: amf, Port: 38412}, {Proto: "tcp", Addr: "127.0.9.8", Port: 9090}},
			"open5gs-smfd.service": {{Proto: "udp", Addr: "0.0.0.0", Port: 8805}},
		}}
	rt := &fakeRouting{}
	s := New(ag, rt, fakeSites{site})
	var (
		mu      sync.Mutex
		scraped []string
	)
	s.scrape = func(_ context.Context, url string) ([]byte, error) {
		mu.Lock()
		scraped = append(scraped, url)
		mu.Unlock()
		switch {
		case strings.Contains(url, "127.0.9.8:"):
			return []byte(amfMetrics), nil
		case strings.Contains(url, "127.0.9.4:"):
			return []byte(smfMetrics), nil
		}
		return nil, errors.New("connection refused")
	}
	st := s.Status(context.Background())
	if !st.Deployed || st.Mode != "l3" || len(st.NFs) != len(core.EnabledNFs(core.Core5G)) {
		t.Fatalf("status = %+v", st)
	}
	if len(scraped) != 4 { // amf, smf, upf, pcf (no mme in 5G)
		t.Errorf("scraped %v", scraped)
	}
	want := CoreRAN{ENBs: -1, GNBs: 2, UEs4G: -1, UEs5G: 5, Sessions: 6, Registered5G: 4, Sessions4G: -1, Sessions5G: 3,
		UPFSessions: -1, DataUEs: 4, Bearers: -1, PolicySess: -1}
	if st.RAN != want {
		t.Errorf("ran = %+v, want %+v", st.RAN, want)
	}
	var amfSt *CoreNFStatus
	for i := range st.NFs {
		if st.NFs[i].NF == "amf" {
			amfSt = &st.NFs[i]
		}
	}
	if amfSt == nil || amfSt.Title != "AMF" || amfSt.ActiveState != "active" || !amfSt.Enabled || amfSt.Since != "2026-12-01T09:00:00Z" {
		t.Fatalf("amf = %+v", amfSt)
	}
	if len(amfSt.Addresses) != 1 || amfSt.Addresses[0] != amf {
		t.Errorf("amf addresses = %v", amfSt.Addresses)
	}
	got := map[string]bool{}
	for _, l := range amfSt.Listeners {
		got[l.Role] = l.Listening
	}
	if !got["sbi"] || !got["ngap"] || !got["metrics"] { // ngap: the agent's SCTP endpoint
		t.Errorf("amf listeners = %+v", amfSt.Listeners)
	}
	for _, n := range st.NFs {
		if n.NF == "smf" {
			for _, l := range n.Listeners {
				if l.Role == "pfcp" && !l.Listening {
					t.Error("wildcard pfcp bind not counted")
				}
				if l.Role == "sbi" && l.Listening {
					t.Error("missing sbi counted as listening")
				}
			}
		}
		if n.NF == "nrf" && (n.ActiveState != "inactive" || n.Since != "" || n.Listeners[0].Listening) {
			t.Errorf("nrf = %+v", n)
		}
	}
	// The role rides in the state (FRR's "2-Way/DROther"), so the Overview
	// counts a DROther pair at 2-Way as up and 2-Way toward the DR as not.
	if !st.OSPF.Enabled || st.OSPF.RouterID != "192.0.2.1" || len(st.OSPF.Neighbors) != 2 ||
		st.OSPF.Neighbors[0].State != "2-Way/DROther" || st.OSPF.Neighbors[1].State != "Full" {
		t.Errorf("ospf = %+v", st.OSPF)
	}
	if len(st.OSPF.Advertised) == 0 || !strings.HasSuffix(st.OSPF.Advertised[0], "/32") {
		t.Errorf("advertised = %v", st.OSPF.Advertised)
	}
	if rt.calls != 1 {
		t.Errorf("routing queried %d times", rt.calls)
	}
}

func TestStatusNotDeployed(t *testing.T) {
	ag := &fakeAgent{fail: true}
	rt := &fakeRouting{}
	s := New(ag, rt, nil)
	s.scrape = func(context.Context, string) ([]byte, error) { t.Error("scraped without a plan"); return nil, nil }
	st := s.Status(context.Background())
	if st.Deployed || st.Mode != "" || len(st.NFs) != 16 || st.NFs[0].ActiveState != "unknown" {
		t.Errorf("status = %+v", st)
	}
	if st.RAN != unknownRAN || st.OSPF.Enabled || rt.calls != 0 {
		t.Errorf("ran/ospf = %+v %+v", st.RAN, st.OSPF)
	}
}

func TestStatusUPFSessionFallback(t *testing.T) {
	site := l3Site(t, core.Core4G)
	s := New(&fakeAgent{}, nil, fakeSites{site})
	s.scrape = func(_ context.Context, url string) ([]byte, error) {
		switch {
		case strings.Contains(url, "127.0.9.1:"):
			return []byte("enb 1\nenb_ue 3\nmme_session 3\n"), nil
		case strings.Contains(url, "127.0.9.5:"):
			return []byte("fivegs_upffunction_upf_sessionnbr 4\n"), nil
		}
		return nil, errors.New("timeout")
	}
	st := s.Status(context.Background())
	if st.RAN != (CoreRAN{ENBs: 1, GNBs: -1, UEs4G: 3, UEs5G: -1, Sessions: 4, Registered5G: -1, Sessions4G: 3,
		Sessions5G: -1, UPFSessions: 4, DataUEs: -1, Bearers: -1, PolicySess: -1}) {
		t.Errorf("ran = %+v", st.RAN)
	}
	if !st.OSPF.Enabled || len(st.OSPF.Neighbors) != 0 {
		t.Errorf("ospf without routing = %+v", st.OSPF)
	}
}

func TestParseMetrics(t *testing.T) {
	m := ParseMetrics([]byte(`# HELP x
a 1
a{l="x y } z"} 2 1700000000000
b{l="q\"}"} 3.5
c NaN
bad{ 7
d +Inf
`))
	if m["a"] != 3 || m["b"] != 3.5 || gauge(m, "c") != -1 || gauge(m, "d") != -1 || gauge(m, "missing") != -1 {
		t.Errorf("metrics = %v", m)
	}
	if _, ok := m["bad"]; ok {
		t.Error("malformed line parsed")
	}
}
