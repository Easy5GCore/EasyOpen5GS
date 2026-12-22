package haprod

import (
	"reflect"
	"testing"

	"github.com/Easy5GCore/EasyCore-HA/ha"
	"github.com/Easy5GCore/EasyCore-HA/hanode"
)

// The live pair's paths must not move with the module upgrade.
func TestProductKeepsThePairsPaths(t *testing.T) {
	if !reflect.DeepEqual(Product, hanode.EasyOpen5GS()) {
		t.Fatalf("product %+v differs from the module's built-in EasyOpen5GS %+v", Product, hanode.EasyOpen5GS())
	}
	if hanode.Path != "/etc/easyopen5gs/node.yaml" || ha.StatusFile != "/run/easyopen5gs/ha/status.json" ||
		hanode.ActiveTarget != "easyopen5gs-ha-active.target" {
		t.Fatalf("paths %s %s %s", hanode.Path, ha.StatusFile, hanode.ActiveTarget)
	}
}
