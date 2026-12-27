package alerts

import "testing"

func TestNFConditions(t *testing.T) {
	nfs := []NF{
		{Key: "amf", Title: "AMF", Unit: "open5gs-amfd.service", Enabled: true, ActiveState: "active", Listeners: []Listener{
			{Role: "sbi", Proto: "tcp", Address: "10.0.0.1", Port: 80, Listening: true}, {Role: "metrics", Proto: "tcp", Address: "10.0.0.1", Port: 9090}}},
		{Key: "smf", Title: "SMF", Unit: "open5gs-smfd.service", Enabled: true, ActiveState: "failed"},
		{Key: "upf", Enabled: false, ActiveState: "inactive"},
		{Key: "ausf", Enabled: true, ActiveState: "activating"},
		{Key: "nrf", Enabled: true, ActiveState: "active", Listeners: []Listener{{Role: "sbi", Proto: "tcp", Port: 7777}}},
	}
	got := NFConditions(true, nfs)
	for _, k := range []string{"amf:metrics", "smf:unit", "nrf:listen"} {
		if find(got, RuleNFMetrics, k) == nil {
			t.Errorf("missing %s in %+v", k, got)
		}
	}
	if len(got) != 3 {
		t.Errorf("%+v", got)
	}
	if find(got, RuleNFMetrics, "smf:unit").Severity != SevCritical {
		t.Error("a down NF is critical")
	}
	if NFConditions(false, nfs) != nil {
		t.Error("nothing before a plan is deployed")
	}
}
