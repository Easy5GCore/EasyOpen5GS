// Package haprod names EasyOpen5GS to the shared HA module
// (github.com/Easy5GCore/EasyCore-HA): its directories, units, databases and
// texts. The values are the ones the module had built in up to v0.1.0, so a
// pair upgrades in place. The commands import it first.
package haprod

import "github.com/Easy5GCore/EasyCore-HA/hanode"

// Product is EasyOpen5GS as the HA module sees it.
var Product = hanode.Product{
	Name:            "easyopen5gs",
	Display:         "EasyOpen5GS",
	Databases:       []string{"easyopen5gs"},
	Mongo:           true,
	RestartCounters: true,
}

func init() {
	if err := hanode.Configure(Product); err != nil {
		panic("EasyOpen5GS HA product: " + err.Error())
	}
}
