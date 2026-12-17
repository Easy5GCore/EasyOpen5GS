package agent

import "testing"

func TestAllowList(t *testing.T) {
	for _, p := range []string{
		"/etc/open5gs/amf.yaml",
		"/etc/open5gs/mme.yaml",
		"/etc/freeDiameter/hss.conf",
		"/etc/mongod.conf",
		"/etc/sysctl.d/90-easyopen5gs.conf",
		"/etc/systemd/network/99-open5gs.netdev",
		"/etc/systemd/network/99-open5gs.network",
		"/etc/systemd/network/05-easyopen5gs-eo5gs0.netdev",
		"/etc/systemd/network/05-easyopen5gs-dummy-sgwc.netdev",
		"/etc/systemd/network/05-easyopen5gs-dummy-sgwc.network",
		"/etc/systemd/system/open5gs-amfd.service.d/override.conf",
		"/etc/default/prometheus-frr-exporter",
		"/etc/prometheus/easyopen5gs-frr-targets.json",
		// The monitoring stack is the appliance's too.
		"/etc/prometheus/prometheus.yml",
		"/etc/prometheus/easyopen5gs-open5gs-targets.json",
		"/etc/default/prometheus",
		"/etc/default/prometheus-bind-exporter",
		"/etc/grafana/grafana.ini",
	} {
		if !pathAllowed(p) {
			t.Errorf("%s not allowed", p)
		}
	}
	for _, p := range []string{
		"/etc/open5gs",
		"/etc/sysctl.d/99-other.conf",
		"/etc/mongod.conf.d/x",
		"/etc/systemd/system/ssh.service",
		"/etc/default/grub",
		"/etc/grafana/provisioning/datasources/x.yaml",
		"/etc/shadow",
		"/var/lib/mongodb/WiredTiger",
	} {
		if pathAllowed(p) {
			t.Errorf("%s allowed", p)
		}
	}
	if _, err := checkDir("/etc/open5gs"); err != nil {
		t.Errorf("checkDir /etc/open5gs: %v", err)
	}
	for _, u := range []string{"open5gs-amfd.service", "open5gs-mmed.service", "mongod.service", "frr.service",
		"easyopen5gs-api.service", "systemd-networkd.service", "nftables.service", "chrony.service",
		"prometheus.service", "prometheus-node-exporter.service", "grafana-server.service"} {
		if !unitAllowed(u) {
			t.Errorf("unit %s not allowed", u)
		}
	}
	for _, u := range []string{"ssh.service", "open5gs-amfd.socket", "mongod@x.timer", "../open5gs-amfd.service"} {
		if unitAllowed(u) {
			t.Errorf("unit %s allowed", u)
		}
	}
}
