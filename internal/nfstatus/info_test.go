package nfstatus

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

// Shapes as EasyCore-gOpen5GS 2.8 serves them (src/mme/enb-info.c, ue-info.c,
// src/amf/gnb-info.c, ue-info.c, src/smf/pdu-info.c).
const (
	enbPage0 = `{"items":[{"enb_id":264040,"name":"enb-a","plmn":"00101","network":{"mme_name":"eo-mme"},
	  "s1":{"sctp":{"peer":"[192.0.2.10]:36412","max_out_streams":10,"next_ostream_id":3},"setup_success":true},
	  "supported_ta_list":[{"tac":"0001","plmn":"00101"}],"num_connected_ues":1}],
	  "pager":{"page":0,"page_size":100,"count":1,"next":"/enb-info?page=1"}}`
	enbPage1 = `{"items":[{"enb_id":7,"name":"","plmn":"00101","network":{"mme_name":"eo-mme"},
	  "s1":{"sctp":{"peer":"[192.0.2.11]:36412","max_out_streams":2},"setup_success":false},
	  "supported_ta_list":[],"num_connected_ues":0}],"pager":{"page":1,"page_size":100,"count":1,"prev":"/enb-info?page=0"}}`
	mmeUEs = `{"items":[{"supi":"001010000000001","domain":"EPS","rat":"E-UTRA","cm_state":"connected","mm_state":"registered",
	  "enb":{"ostream_id":3,"mme_ue_ngap_id":3,"ran_ue_ngap_id":9,"enb_id":264040,"cell_id":67594275},
	  "location":{"tai":{"plmn":"00101","tac_hex":"0001","tac":1},"timestamp":1778223227627488},
	  "ambr":{"downlink":1000000000,"uplink":500000000},
	  "pdn":[{"apn":"internet","qos_flows":[{"ebi":5}],"qci":9,"ebi":5,"bearer_count":1,"pdu_state":"active"},
	         {"apn":"ims","qos_flows":[{"ebi":6}],"qci":5,"ebi":6,"bearer_count":1,"pdu_state":"active"}],"pdn_count":2}],
	  "pager":{"page":0,"page_size":100,"count":1}}`
	gnbs = `{"items":[{"gnb_id":100,"name":"UERANSIM-gnb-1-1-100","plmn":"00101","network":{"amf_name":"eo-amf","ngap_port":38412},
	  "ng":{"sctp":{"peer":"[192.0.2.20]:60110","max_out_streams":2,"next_ostream_id":1},"setup_success":true},
	  "supported_ta_list":[{"tac":"000001","bplmns":[{"plmn":"00101","snssai":[{"sst":1,"sd":"ffffff"},{"sst":2,"sd":"000001"}]}]}],
	  "num_connected_ues":1}],"pager":{"page":0,"page_size":100,"count":1}}`
	amfUEs = `{"items":[{"supi":"imsi-001010000000002","suci":"suci-0-001-01-0000-0-0-0000000002","pei":"imeisv-3535938300494715",
	  "cm_state":"idle","mm_state":"registered","guti":"00101-020040-C0000001","m_tmsi":3221225473,
	  "gnb":{"ostream_id":1,"amf_ue_ngap_id":2,"ran_ue_ngap_id":39,"gnb_id":100,"cell_id":1},
	  "location":{"timestamp":1.758733375895512e+15,"nr_tai":{"plmn":"00101","tac_hex":"000001","tac":1},
	    "nr_cgi":{"plmn":"00101","nci":1638401,"gnb_id":100,"cell_id":1},"last_visited_plmn_id":"000000"},
	  "msisdn":["15550100002"],"security":{"valid":1,"enc":"nea2","int":"nia2"},
	  "ambr":{"downlink":1000000000,"uplink":1000000000},"pdu_sessions":[],"pdu_sessions_count":1,
	  "allowed_slices":[{"sst":1,"sd":"ffffff"}]}],"pager":{"page":0,"page_size":100,"count":1}}`
	pdus = `{"items":[
	  {"supi":"imsi-001010000000001","pdu":[
	    {"ebi":5,"apn":"internet","ipv4":"10.45.0.2","qos_flows":[{"ebi":5,"qci":9}],"pdu_state":"unknown"},
	    {"ebi":6,"apn":"ims","ipv4":"10.46.0.2","ipv6":"2001:db8:46::2","qos_flows":[{"ebi":6,"qci":5}],"pdu_state":"unknown"}],
	   "ue_activity":"active"},
	  {"supi":"imsi-001010000000002","pdu":[
	    {"psi":1,"dnn":"internet","ipv4":"10.45.0.3","snssai":{"sst":1,"sd":"ffffff"},"qos_flows":[{"qfi":1,"5qi":9}],
	     "n3":{"gnb":{"teid":76,"addr":"[192.0.2.20]:2152"},"upf":{"teid":11426,"addr":"[192.0.2.1]:2152","pdr_id":2}},
	     "pdu_state":"inactive","ue_location_timestamp":1778223227627488}],
	   "ue_activity":"idle"},
	  {"supi":"imsi-001010000000009","pdu":[{"psi":2,"dnn":"ims","ipv4":"10.46.0.9","qos_flows":[{"qfi":1,"5qi":5}],"pdu_state":"active"}],
	   "ue_activity":"active"}],
	  "pager":{"page":0,"page_size":100,"count":3}}`
)

// metricsAddr is where the plan puts an NF's metrics server.
func planMetrics(t *testing.T, site *core.Site) map[string]string {
	t.Helper()
	out := map[string]string{}
	exp := map[string][]core.ListenerBinding{}
	for _, l := range core.Listeners(*site) {
		exp[l.NF] = append(exp[l.NF], l)
	}
	for nf, ls := range exp {
		if a := metricsEndpoint(ls); a != "" {
			out[nf] = a
		}
	}
	return out
}

// infoScrape serves the fixtures; amfDown makes the AMF's lists fail.
func infoScrape(t *testing.T, site *core.Site, amfDown *bool) func(context.Context, string) ([]byte, error) {
	m := planMetrics(t, site)
	return func(_ context.Context, url string) ([]byte, error) {
		switch {
		case strings.Contains(url, m["mme"]+"/enb-info?page=0"):
			return []byte(enbPage0), nil
		case strings.Contains(url, m["mme"]+"/enb-info?page=1"):
			return []byte(enbPage1), nil
		case strings.Contains(url, m["mme"]+"/ue-info"):
			return []byte(mmeUEs), nil
		case strings.Contains(url, m["amf"]+"/gnb-info") && (amfDown == nil || !*amfDown):
			return []byte(gnbs), nil
		case strings.Contains(url, m["amf"]+"/ue-info") && (amfDown == nil || !*amfDown):
			return []byte(amfUEs), nil
		case strings.Contains(url, m["smf"]+"/pdu-info"):
			return []byte(pdus), nil
		}
		return nil, errors.New("connection refused")
	}
}

func TestRANInfo(t *testing.T) {
	site := l3Site(t, core.CoreBoth)
	s := New(&fakeAgent{}, nil, fakeSites{site})
	s.scrape = infoScrape(t, site, nil)
	st := s.RAN(context.Background(), true)
	if !st.Deployed || len(st.Sources) != 5 {
		t.Fatalf("state = %+v", st)
	}
	for _, src := range st.Sources {
		if !src.OK || src.Error != "" {
			t.Errorf("source %+v", src)
		}
	}
	if len(st.Radios) != 3 {
		t.Fatalf("radios = %+v", st.Radios)
	}
	e := st.Radios[1] // 4g sorted by ID: 7, 264040
	if e.RAT != "4g" || e.ID != 264040 || e.Name != "enb-a" || e.Address != "192.0.2.10" || e.Port != 36412 || !e.SetupOK ||
		e.Core != "eo-mme" || e.UEs != 1 || len(e.TAs) != 1 || e.TAs[0].TAC != 1 || e.TAs[0].PLMNs[0].PLMN != "00101" {
		t.Errorf("enb = %+v", e)
	}
	if st.Radios[0].ID != 7 || st.Radios[0].SetupOK {
		t.Errorf("second page enb = %+v", st.Radios[0])
	}
	g := st.Radios[2]
	if g.RAT != "5g" || g.ID != 100 || g.Address != "192.0.2.20" || len(g.TAs) != 1 || g.TAs[0].TAC != 1 ||
		len(g.TAs[0].PLMNs[0].Slices) != 2 || g.TAs[0].PLMNs[0].Slices[0] != (RANSlice{SST: 1}) ||
		g.TAs[0].PLMNs[0].Slices[1] != (RANSlice{SST: 2, SD: "000001"}) {
		t.Errorf("gnb = %+v", g)
	}

	if len(st.UEs) != 3 {
		t.Fatalf("ues = %+v", st.UEs)
	}
	u4 := st.UEs[0]
	if u4.IMSI != "001010000000001" || u4.RAT != "4g" || !u4.Connected || u4.MMState != "registered" || u4.RadioID != 264040 ||
		u4.TAC != 1 || u4.AMBRUL != 500000000 || u4.Activity != "active" || len(u4.Sessions) != 2 {
		t.Fatalf("4g ue = %+v", u4)
	}
	if x := u4.Sessions[1]; x.DNN != "ims" || x.ID != 6 || x.IPv4 != "10.46.0.2" || x.QoS != 5 {
		t.Errorf("4g ims session = %+v", x)
	}
	u5 := st.UEs[1]
	if u5.IMSI != "001010000000002" || u5.RAT != "5g" || u5.Connected || u5.PEI != "imeisv-3535938300494715" ||
		u5.CellID != 1638401 || u5.Ciphering != "nea2" || len(u5.MSISDN) != 1 || u5.MSISDN[0] != "15550100002" ||
		len(u5.Sessions) != 1 || u5.Sessions[0].RadioGTP != "192.0.2.20" || u5.Sessions[0].QoS != 9 || u5.LocatedAt == "" {
		t.Errorf("5g ue = %+v", u5)
	}
	if u := st.UEs[2]; u.IMSI != "001010000000009" || u.MMState != "unknown" || u.RAT != "5g" {
		t.Errorf("smf-only ue = %+v", u)
	}
	want := []RANDNN{{DNN: "ims", Sessions: 2, Sessions4G: 1, Sessions5G: 1, IPv4: 2, IPv6: 1},
		{DNN: "internet", Sessions: 2, Sessions4G: 1, Sessions5G: 1, IPv4: 2}}
	if len(st.DNNs) != 2 || st.DNNs[0] != want[0] || st.DNNs[1] != want[1] {
		t.Errorf("dnns = %+v", st.DNNs)
	}

	hidden := s.RAN(context.Background(), false)
	if !hidden.UEsHidden || len(hidden.UEs) != 0 || len(hidden.Radios) != 3 {
		t.Errorf("hidden = %+v", hidden)
	}

	l, err := s.LookupIP(context.Background(), netip.MustParseAddr("10.46.0.2"))
	if err != nil || l.IMSI != "001010000000001" || l.DNN != "ims" || l.RAT != "4g" || l.RadioName != "enb-a" || l.Radio != "192.0.2.10" {
		t.Errorf("lookup v4 = %+v, %v", l, err)
	}
	l, err = s.LookupIP(context.Background(), netip.MustParseAddr("2001:db8:46::abcd"))
	if err != nil || l.IMSI != "001010000000001" {
		t.Errorf("lookup v6 in the /64 = %+v, %v", l, err)
	}
	if _, err = s.LookupIP(context.Background(), netip.MustParseAddr("10.46.0.77")); !errors.Is(err, ErrNoUE) {
		t.Errorf("lookup unknown: %v", err)
	}
}

func TestRANInfoNotDeployed(t *testing.T) {
	s := New(&fakeAgent{}, nil, fakeSites{})
	s.scrape = func(context.Context, string) ([]byte, error) { t.Error("read without a plan"); return nil, nil }
	st := s.RAN(context.Background(), true)
	if st.Deployed || len(st.Radios) != 0 || len(st.UEs) != 0 || st.Sources == nil {
		t.Errorf("state = %+v", st)
	}
}

func TestLineTokens(t *testing.T) {
	cases := map[string][]string{
		"eNB-S1 accepted[192.0.2.10]:36412 in s1_path module": {"radio:192.0.2.10"},
		"gNB-N2 accepted[192.0.2.20] in master_sm module":     {"radio:192.0.2.20"},
		"[001010000000001] Attach complete":                   {"ue:001010000000001"},
		"[imsi-001010000000002] Registration complete":        {"ue:001010000000002"},
		"[imsi-001010000000002] Registration request":         nil,
	}
	for in, want := range cases {
		got := lineTokens(in)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%q: %v, want %v", in, got, want)
		}
	}
}

// journalAgent adds a journal to fakeAgent.
type journalAgent struct {
	fakeAgent
	lines []agentapi.LogEntry
	asked int
}

func (a *journalAgent) Logs(_ context.Context, q agentapi.LogQuery, fn func(agentapi.LogEntry) error) (*agentapi.LogEnd, error) {
	a.asked++
	for _, e := range a.lines {
		if e.Unit != q.Units[0] {
			continue
		}
		if err := fn(e); err != nil {
			break
		}
	}
	return &agentapi.LogEnd{}, nil
}

func TestRANSince(t *testing.T) {
	site := l3Site(t, core.CoreBoth)
	t0 := time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)
	ag := &journalAgent{fakeAgent: fakeAgent{active: map[string]bool{"open5gs-mmed.service": true, "open5gs-amfd.service": true}},
		lines: []agentapi.LogEntry{ // newest first, as a reverse read gives them
			{Unit: "open5gs-mmed.service", TS: t0.Add(5 * time.Minute), Message: "[001010000000001] Attach complete"},
			{Unit: "open5gs-mmed.service", TS: t0.Add(4 * time.Minute), Message: "eNB-S1 accepted[192.0.2.10]:36412 in s1_path module"},
			{Unit: "open5gs-mmed.service", TS: t0.Add(1 * time.Minute), Message: "[001010000000001] Attach complete"},
			{Unit: "open5gs-amfd.service", TS: t0.Add(3 * time.Minute), Message: "gNB-N2 accepted[192.0.2.20]:60110 in ng-path module"},
		}}
	amfDown := false
	s := New(ag, nil, fakeSites{site})
	s.scrape = infoScrape(t, site, &amfDown)
	st := s.RAN(context.Background(), true)
	byKey := func(st *RANState) map[string][2]string {
		out := map[string][2]string{}
		for _, r := range st.Radios {
			out[r.RAT+"/"+r.Address] = [2]string{r.Since, r.SinceSource}
		}
		for _, u := range st.UEs {
			out[u.RAT+"/"+u.IMSI] = [2]string{u.Since, u.SinceSource}
		}
		return out
	}
	got := byKey(st)
	start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC).Format(time.RFC3339) // fakeAgent's ActiveSince
	for k, want := range map[string][2]string{
		"4g/192.0.2.10":      {t0.Add(4 * time.Minute).Format(time.RFC3339), "log"},
		"4g/192.0.2.11":      {start, "nf_start"},
		"4g/001010000000001": {t0.Add(5 * time.Minute).Format(time.RFC3339), "log"},
		"5g/192.0.2.20":      {t0.Add(3 * time.Minute).Format(time.RFC3339), "log"},
		"5g/001010000000002": {start, "nf_start"},
		"5g/001010000000009": {"", ""}, // known to the SMF only
	} {
		if got[k] != want {
			t.Errorf("%s: %v, want %v", k, got[k], want)
		}
	}
	if ag.asked != 2 {
		t.Errorf("journal read %d times, want once per NF", ag.asked)
	}

	// The AMF stops answering: its entries stay. A later read reuses the
	// cache; once it expires, nothing new is looked up in the journal.
	amfDown = true
	s.ic.raw.at = s.ic.raw.at.Add(-time.Minute)
	st = s.RAN(context.Background(), true)
	if len(st.Radios) != 2 || ag.asked != 2 {
		t.Errorf("radios %d, journal reads %d", len(st.Radios), ag.asked)
	}
	amfDown = false
	s.ic.raw.at = s.ic.raw.at.Add(-time.Minute)
	got = byKey(s.RAN(context.Background(), true))
	if got["5g/192.0.2.20"][1] != "log" || ag.asked != 2 {
		t.Errorf("after the AMF came back: %v (journal reads %d)", got["5g/192.0.2.20"], ag.asked)
	}
}

// After a move the old access's context stays listed with the same addresses
// (the MME keeps it until detach): the lookup picks the newer registration.
func TestLookupIPAfterMovePicksTheCurrentAccess(t *testing.T) {
	sess := []RANSession{{DNN: "internet", ID: 5, IPv4: "192.0.2.73", State: "active"}, {DNN: "ims", ID: 6, IPv4: "198.51.100.73", State: "active"}}
	mk := func(rat, since string, cell uint64) RANUE {
		return RANUE{IMSI: "001010000000001", RAT: rat, MMState: "registered", Connected: false, CellID: cell, Since: since, Sessions: sess}
	}
	for name, c := range map[string]struct {
		ues  []RANUE
		want string
	}{
		"4g to 5g, 4g listed first": {[]RANUE{mk("4g", "2026-12-19T03:34:46Z", 12800), mk("5g", "2026-12-19T03:59:19Z", 8193277962)}, "5g"},
		"5g to 4g, 5g listed first": {[]RANUE{mk("4g", "2026-12-19T04:10:00Z", 12800), mk("5g", "2026-12-19T03:59:19Z", 8193277962)}, "4g"},
		"5g to 4g, 4g listed last":  {[]RANUE{mk("5g", "2026-12-19T03:59:19Z", 8193277962), mk("4g", "2026-12-19T04:10:00Z", 12800)}, "4g"},
	} {
		for _, ip := range []string{"192.0.2.73", "198.51.100.73"} {
			l, err := lookupIP(&RANState{UEs: c.ues}, netip.MustParseAddr(ip))
			if err != nil || l.RAT != c.want {
				t.Errorf("%s %s: %+v, %v; want %s", name, ip, l, err, c.want)
			}
		}
	}
	// Connected and a deregistered context win over the start time.
	a, b := mk("4g", "2026-12-19T05:00:00Z", 1), mk("5g", "2026-12-19T03:00:00Z", 2)
	a.MMState = "deregistered"
	if l, _ := lookupIP(&RANState{UEs: []RANUE{a, b}}, netip.MustParseAddr("192.0.2.73")); l.RAT != "5g" {
		t.Errorf("deregistered context chosen: %+v", l)
	}
	a.MMState, b.Connected = "registered", false
	a.Connected = true
	if l, _ := lookupIP(&RANState{UEs: []RANUE{b, a}}, netip.MustParseAddr("192.0.2.73")); l.RAT != "4g" {
		t.Errorf("connected UE not chosen: %+v", l)
	}
}

func TestLookupIPCarriesRadioAndQoS(t *testing.T) {
	st := &RANState{
		Radios: []RANRadio{{RAT: "5g", ID: 123456, Name: "gnb-a", Address: "198.51.100.7", Port: 38412}},
		UEs: []RANUE{{IMSI: "001010000000001", RAT: "5g", MMState: "registered", Connected: true, RadioID: 123456, CellID: 4660,
			PLMN: "00101", TAC: 1, AMBRUL: 1e9, AMBRDL: 2e9,
			Sessions: []RANSession{{DNN: "internet", ID: 1, IPv4: "192.0.2.5", SST: 1, SD: "000001", QoS: 9, State: "active", RadioGTP: "198.51.100.8"}}}},
	}
	l, err := lookupIP(st, netip.MustParseAddr("192.0.2.5"))
	if err != nil {
		t.Fatal(err)
	}
	if l.Radio != "198.51.100.7" || l.RadioPort != 38412 || l.RadioGTP != "198.51.100.8" || l.AMBRUL != 1e9 || l.AMBRDL != 2e9 || l.QoS != 9 || l.RadioName != "gnb-a" {
		t.Errorf("lookup %+v", l)
	}
}
