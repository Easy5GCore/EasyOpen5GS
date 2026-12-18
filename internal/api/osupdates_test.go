package api

import (
	"reflect"
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/osupdate"
)

func TestClassifyOSUpdates(t *testing.T) {
	known := map[string][3]string{
		"mongod.service":          {"mongodb", "MongoDB", "host"},
		"open5gs-amfd.service":    {"amf", "AMF", "core"},
		"open5gs-nrfd.service":    {"nrf", "NRF", "core"},
		"frr.service":             {"network", "FRR", "host"},
		"easyopen5gs-api.service": {"easyopen5gs", "EasyOpen5GS", "management"},
	}
	rep := osupdate.ParseBatch("NEEDRESTART-SVC: open5gs-amfd.service\nNEEDRESTART-SVC: mongod.service\nNEEDRESTART-SVC: dbus.service\n" +
		"NEEDRESTART-SVC: frr.service\nNEEDRESTART-SVC: easyopen5gs-api.service\nNEEDRESTART-SVC: open5gs-nrfd.service\n")
	out := classifyOSUpdates(rep, known)
	if want := []string{"mongod.service", "open5gs-nrfd.service", "open5gs-amfd.service"}; !reflect.DeepEqual(out.RestartOrder, want) {
		t.Fatalf("order %v, want %v", out.RestartOrder, want)
	}
	by := map[string]OSUpdateUnit{}
	for _, u := range out.Units {
		by[u.Unit] = u
	}
	if !by["mongod.service"].Restartable || by["dbus.service"].Managed || by["dbus.service"].Note == "" {
		t.Fatalf("units %+v", by)
	}
	if by["frr.service"].Restartable || by["frr.service"].Note == "" || by["easyopen5gs-api.service"].Restartable {
		t.Fatalf("frr/api must be left out: %+v", by)
	}
}

func TestPickRestartUnits(t *testing.T) {
	allowed := []string{"mongod.service", "open5gs-nrfd.service", "open5gs-amfd.service"}
	if got, err := pickRestartUnits(allowed, nil); err != nil || !reflect.DeepEqual(got, allowed) {
		t.Fatalf("%v %v", got, err)
	}
	got, err := pickRestartUnits(allowed, []string{"open5gs-amfd.service", "mongod.service"})
	if err != nil || !reflect.DeepEqual(got, []string{"mongod.service", "open5gs-amfd.service"}) {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := pickRestartUnits(allowed, []string{"ssh.service"}); err == nil {
		t.Fatal("an unlisted unit was accepted")
	}
	if _, err := pickRestartUnits(nil, nil); err == nil {
		t.Fatal("nothing to restart must be an error")
	}
}
