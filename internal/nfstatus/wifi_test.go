package nfstatus

import (
	"encoding/json"
	"testing"
	"time"
)

func wifiRaw(t *testing.T, mme, pdu string, mmeOK bool) *ranRaw {
	t.Helper()
	var m struct{ Items []infoMMEUE }
	var p struct{ Items []infoPDUUE }
	if err := json.Unmarshal([]byte(mme), &m); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(pdu), &p); err != nil {
		t.Fatal(err)
	}
	return &ranRaw{at: time.Unix(1_800_000_000, 0), deployed: true, mmeUEs: m.Items, pdus: p.Items, epdg: "192.0.2.50",
		ok: map[string]bool{"mme/ue-info": mmeOK, "smf/pdu-info": true}}
}

// A phone on Wi-Fi Calling: the SMF holds its ims PDN, the MME (detached)
// does not. A phone on LTE (and one of its two PDNs also over S2b) is told apart by the MME's bearers.
func TestWifiClassification(t *testing.T) {
	mme := `{"items":[
	 {"supi":"001010000000001","mm_state":"deregistered","cm_state":"idle","enb":{"enb_id":50},"pdn":[],"pdn_count":0},
	 {"supi":"001010000000002","mm_state":"registered","cm_state":"connected","enb":{"enb_id":50},"pdn":[{"apn":"internet","ebi":5,"qci":9}]},
	 {"supi":"001010000000003","mm_state":"registered","cm_state":"connected","enb":{"enb_id":50},"pdn":[{"apn":"ims","ebi":5,"qci":5}]}]}`
	pdu := `{"items":[
	 {"supi":"imsi-001010000000001","pdu":[{"ebi":5,"apn":"IMS","ipv4":"10.46.0.8","qos_flows":[{"ebi":5,"qci":5}],"pdu_state":"unknown"}]},
	 {"supi":"imsi-001010000000002","pdu":[{"ebi":5,"apn":"internet","ipv4":"10.45.0.2","qos_flows":[{"ebi":5,"qci":9}]},
	                                       {"ebi":6,"apn":"ims","ipv4":"10.46.0.2","qos_flows":[{"ebi":6,"qci":5}]}]},
	 {"supi":"imsi-001010000000003","pdu":[{"ebi":5,"apn":"ims","ipv4":"10.46.0.3","qos_flows":[{"ebi":5,"qci":5}]}]}]}`
	st := assemble(wifiRaw(t, mme, pdu, true), map[string]sinceEntry{})

	by := map[string]RANUE{}
	for _, u := range st.UEs {
		by[u.RAT+"/"+u.IMSI[len(u.IMSI)-1:]] = u
	}
	// 1: detached on LTE, ims over S2b: only the Wi-Fi entry remains.
	if _, ok := by["4g/1"]; ok {
		t.Errorf("the detached, empty 4G context should give way to the Wi-Fi entry: %+v", by["4g/1"])
	}
	w := by["wifi/1"]
	if w.RAT != "wifi" || w.EPDG != "192.0.2.50" || w.WifiSource != "inferred" || !w.Connected || w.RadioID != 0 ||
		len(w.Sessions) != 1 || w.Sessions[0].IPv4 != "10.46.0.8" {
		t.Errorf("wifi ue = %+v", w)
	}
	// 2: on LTE with internet, plus an ims session the MME has no bearer for: both lines.
	if u := by["4g/2"]; len(u.Sessions) != 1 || u.Sessions[0].DNN != "internet" {
		t.Errorf("4g ue 2 = %+v", u)
	}
	if u := by["wifi/2"]; len(u.Sessions) != 1 || u.Sessions[0].DNN != "ims" {
		t.Errorf("wifi ue 2 = %+v", u)
	}
	// 3: ims is an LTE bearer: no Wi-Fi entry.
	if _, ok := by["wifi/3"]; ok {
		t.Errorf("an LTE ims session was taken for Wi-Fi: %+v", by["wifi/3"])
	}
	var ims RANDNN
	for _, d := range st.DNNs {
		if d.DNN == "ims" || d.DNN == "IMS" {
			ims.SessionsWifi += d.SessionsWifi
			ims.Sessions4G += d.Sessions4G
		}
	}
	if ims.SessionsWifi != 2 || ims.Sessions4G != 1 {
		t.Errorf("dnn counts = %+v", st.DNNs)
	}
}

// Without the MME's list nothing can be inferred; an explicit RAT type from
// the SMF is believed, and a non-WLAN one is LTE even if the MME lacks it.
func TestWifiSignals(t *testing.T) {
	mme := `{"items":[]}`
	pdu := `{"items":[{"supi":"imsi-001010000000004","pdu":[{"ebi":5,"apn":"ims","ipv4":"10.46.0.4","rat_type":"WLAN"}]},
	                  {"supi":"imsi-001010000000005","pdu":[{"ebi":5,"apn":"ims","ipv4":"10.46.0.5","rat_type":"EUTRAN"}]},
	                  {"supi":"imsi-001010000000006","pdu":[{"ebi":5,"apn":"ims","ipv4":"10.46.0.6"}]}]}`
	st := assemble(wifiRaw(t, mme, pdu, false), map[string]sinceEntry{})
	got := map[string]string{}
	for _, u := range st.UEs {
		got[u.IMSI[len(u.IMSI)-1:]] = u.RAT + "/" + u.WifiSource
	}
	if got["4"] != "wifi/smf" || got["5"] != "4g/" || got["6"] != "4g/" {
		t.Errorf("classification with the MME silent = %v", got)
	}
	// With the MME answering, the plain one becomes Wi-Fi (inferred).
	st = assemble(wifiRaw(t, mme, pdu, true), map[string]sinceEntry{})
	got = map[string]string{}
	for _, u := range st.UEs {
		got[u.IMSI[len(u.IMSI)-1:]] = u.RAT + "/" + u.WifiSource
	}
	if got["4"] != "wifi/smf" || got["5"] != "4g/" || got["6"] != "wifi/inferred" {
		t.Errorf("classification with the MME answering = %v", got)
	}
}

// A core that reports rat_type on every session: the SMF's word beats the
// MME's bearers both ways, and NR is a 5G session.
func TestWifiRATTypePreferred(t *testing.T) {
	mme := `{"items":[
	 {"supi":"001010000000007","mm_state":"registered","cm_state":"connected","enb":{"enb_id":50},"pdn":[{"apn":"internet","ebi":5,"qci":9}]},
	 {"supi":"001010000000008","mm_state":"registered","cm_state":"connected","enb":{"enb_id":50},"pdn":[{"apn":"ims","ebi":5,"qci":5}]}]}`
	pdu := `{"items":[
	 {"supi":"imsi-001010000000007","pdu":[{"ebi":5,"apn":"internet","ipv4":"10.45.0.7","rat_type":"EUTRAN"},
	                                       {"ebi":6,"apn":"ims","ipv4":"10.46.0.7","rat_type":"EUTRAN"}]},
	 {"supi":"imsi-001010000000008","pdu":[{"ebi":5,"apn":"ims","ipv4":"10.46.0.8","rat_type":"WLAN"}]},
	 {"supi":"imsi-001010000000009","pdu":[{"psi":1,"dnn":"internet","ipv4":"10.45.0.9","snssai":{"sst":1},"rat_type":"NR"}]}]}`
	st := assemble(wifiRaw(t, mme, pdu, true), map[string]sinceEntry{})
	got := map[string][]string{}
	for _, u := range st.UEs {
		k := u.IMSI[len(u.IMSI)-1:]
		for _, s := range u.Sessions {
			got[k] = append(got[k], u.RAT+"/"+u.WifiSource+"/"+s.DNN)
		}
	}
	// 7: ims has no MME bearer, but the SMF says EUTRAN: LTE, not inferred Wi-Fi.
	if g := got["7"]; len(g) != 2 || g[0] != "4g//internet" || g[1] != "4g//ims" {
		t.Errorf("ue 7 = %v", g)
	}
	// 8: the MME still holds an ims bearer, but the SMF says WLAN: the
	// session is Wi-Fi. The 4G line keeps only the MME's PDN, without an IP.
	if g := got["8"]; len(g) != 2 || g[0] != "4g//ims" || g[1] != "wifi/smf/ims" {
		t.Errorf("ue 8 = %v", g)
	}
	for _, u := range st.UEs {
		if u.IMSI == "001010000000008" && u.RAT == "4g" && u.Sessions[0].IPv4 != "" {
			t.Errorf("the SMF's Wi-Fi session was put on the 4G line: %+v", u.Sessions)
		}
	}
	// 9: NR is a 5G session.
	if g := got["9"]; len(g) != 1 || g[0] != "5g//internet" {
		t.Errorf("ue 9 = %v", g)
	}
	counts := map[string]RANDNN{}
	for _, d := range st.DNNs {
		counts[d.DNN] = d
	}
	if d := counts["ims"]; d.SessionsWifi != 1 || d.Sessions4G != 1 {
		t.Errorf("ims counts = %+v", d)
	}
	if d := counts["internet"]; d.Sessions4G != 1 || d.Sessions5G != 1 {
		t.Errorf("internet counts = %+v", d)
	}
}

func TestEPCSession(t *testing.T) {
	for _, c := range []struct {
		rat, apn, dnn string
		ebi           int
		want          bool
	}{
		{"", "ims", "", 5, true},
		{"", "", "", 5, true},
		{"", "", "internet", 0, false},
		{"EUTRAN", "ims", "", 5, true},
		{"WLAN", "ims", "", 5, true},
		{"NR", "", "internet", 0, false},
		{"nr", "internet", "", 5, false},
	} {
		if got := epcSession(c.rat, c.apn, c.dnn, c.ebi); got != c.want {
			t.Errorf("epcSession(%q, %q, %q, %d) = %v; want %v", c.rat, c.apn, c.dnn, c.ebi, got, c.want)
		}
	}
}

func TestWifiSinceIsFirstSeen(t *testing.T) {
	mme := `{"items":[]}`
	pdu := `{"items":[{"supi":"imsi-001010000000004","pdu":[{"ebi":5,"apn":"ims","ipv4":"10.46.0.4","rat_type":"WLAN"}]}]}`
	r := wifiRaw(t, mme, pdu, true)
	var tr sinceTracker
	tr.trackWifi(r)
	snap := tr.snapshot()
	if e, ok := snap["ue/wifi/001010000000004"]; !ok || e.src != "observed" || !e.at.Equal(r.at) {
		t.Fatalf("since = %+v", snap)
	}
	st := assemble(r, snap)
	if st.UEs[0].Since == "" || st.UEs[0].SinceSource != "observed" {
		t.Errorf("ue = %+v", st.UEs[0])
	}
	r.pdus = nil
	tr.trackWifi(r)
	if len(tr.snapshot()) != 0 {
		t.Errorf("a UE that left Wi-Fi keeps its time: %+v", tr.snapshot())
	}
}
