// Package diagenv tells the shared diagnostics package (EasyCore-HA diag) what EasyOpen5GS is: its
// units, configuration files, secrets and state. The agent (root) registers the diag kinds from
// it and the API builds the Manager from the same Config.
package diagenv

import (
	"context"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyCore-HA/diag"

	"github.com/Easy5GCore/EasyOpen5GS/internal/appconfig"
	"github.com/Easy5GCore/EasyOpen5GS/internal/version"
)

// Units are the units whose journal and status the diagnostics may read.
var Units = []string{
	"easyopen5gs-api.service", "easyopen5gs-agent.service", "easyopen5gs-ha.service", "easyopen5gs-firewall.service",
	"easyopen5gs-net-guard.service", "easyopen5gs-ranblock.service",
	"open5gs-nrfd.service", "open5gs-scpd.service", "open5gs-amfd.service", "open5gs-smfd.service", "open5gs-upfd.service",
	"open5gs-ausfd.service", "open5gs-udmd.service", "open5gs-udrd.service", "open5gs-pcfd.service", "open5gs-nssfd.service",
	"open5gs-bsfd.service", "open5gs-mmed.service", "open5gs-sgwcd.service", "open5gs-sgwud.service", "open5gs-hssd.service",
	"open5gs-pcrfd.service",
	"mongod.service", "mariadb.service", "chrony.service", "named.service", "frr.service", "nftables.service",
	"systemd-networkd.service", "systemd-resolved.service", "prometheus.service", "prometheus-node-exporter.service", "grafana-server.service",
}

// Rules are the product's own redaction rules, added to the shared ones: database and Diameter secrets,
// SUCI keys and the subscriber identity in logs are not configuration, but a bundle must not leak them.
var Rules = []diag.Rule{
	{Pattern: regexp.MustCompile(`(?i)(\b(?:kek|suci[-_ ]?(?:private)?[-_ ]?key|home[-_ ]network[-_ ]private[-_ ]key)\b["']?\s*[:=]\s*)\S+`), Replace: "${1}" + diag.Mask},
	{Pattern: regexp.MustCompile(`(?i)(\bTLS[-_]PrivateKey\s*=\s*)\S+`), Replace: "${1}" + diag.Mask},
}

// Redactor is the product's redactor.
var Redactor diag.Redactor = diag.NewRedactor("easyopen5gs", Rules...)

// Files are the configuration files of a bundle.
func Files() []diag.FileSpec {
	return []diag.FileSpec{
		{Path: "/etc/easyopen5gs/easyopen5gs.yaml"}, {Path: "/etc/easyopen5gs/node.yaml"}, {Path: "/etc/easyopen5gs/*.yaml"},
		{Path: "/etc/open5gs/*.yaml"}, {Path: "/etc/freeDiameter/*.conf"},
		{Path: "/etc/frr/frr.conf"}, {Path: "/etc/frr/daemons"}, {Path: "/etc/mongod.conf"}, {Path: "/etc/chrony/chrony.conf"},
		{Path: "/etc/bind/named.conf*"}, {Path: "/etc/systemd/network/*.network"}, {Path: "/etc/systemd/network/*.netdev"},
		{Path: "/etc/sysctl.d/*easyopen5gs*.conf"}, {Path: "/run/easyopen5gs/ha/*"},
		{Path: "/etc/systemd/system/easyopen5gs*.service.d/*.conf"},
	}
}

// New is the Config for a node.
func New(cfg appconfig.Config, gid int) *diag.Config {
	state := cfg.StateDir
	if state == "" {
		state = "/var/lib/easyopen5gs"
	}
	return &diag.Config{
		Product: "easyopen5gs", JobsDir: filepath.Join(state, "hostjobs"), Dir: filepath.Join(state, "diag"), GID: gid,
		Units: Units, Packages: []string{"open5gs*", "frr", "mongodb-org*", "mongodb-server", "bind9", "mariadb-server", "chrony", "iperf3"},
		Versions: func(ctx context.Context) map[string]string {
			v := map[string]string{"easyopen5gs": version.Version, "commit": version.Commit}
			ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if out, err := exec.CommandContext(ctx, "/usr/bin/easyopen5gs-agent", "-version").Output(); err == nil {
				v["agent"] = strings.TrimSpace(string(out))
			}
			return v
		},
		Files: Files(), DiskPaths: []string{state, "/var/lib/mongodb", "/var/log"}, Redactor: Redactor,
	}
}
