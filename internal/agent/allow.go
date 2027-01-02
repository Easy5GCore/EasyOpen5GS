package agent

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// The agent only touches files and units on these allow-lists. They are
// compiled in deliberately: a compromised easyopen5gs-api must not be able to
// widen them.

// allowedPathPrefixes are directory prefixes (ending in "/") or exact files.
var allowedPathPrefixes = []string{
	"/etc/easyopen5gs/",
	// Open5GS: one YAML file per NF, and the freeDiameter peers of the
	// Diameter NFs (MME, HSS, PCRF, SMF).
	"/etc/open5gs/",
	"/etc/freeDiameter/",
	// MongoDB, the subscriber store.
	"/etc/mongod.conf",
	// IP forwarding and rp_filter for the UPF.
	"/etc/sysctl.d/90-easyopen5gs.conf",
	"/etc/hosts",
	"/etc/chrony/",
	// BIND, the core's 3GPP zones, and the resolver routing them to it.
	"/etc/bind/",
	"/etc/systemd/resolved.conf.d/easyopen5gs-dns.conf",
	// systemd-networkd: the managed host network (05-easyopen5gs-*) and the
	// Open5GS packages' ogstun device (99-open5gs.netdev/.network).
	"/etc/systemd/network/",
	"/etc/systemd/system/",
	// FRR's Prometheus exporter (L3 mode).
	"/etc/default/prometheus-frr-exporter",
	"/etc/prometheus/easyopen5gs-frr-targets.json",
	// The monitoring stack (packaging/observability): Prometheus's
	// configuration and scrape-target lists (a core deployment writes the
	// Open5GS one), the exporters' options and Grafana's configuration.
	"/etc/prometheus/",
	"/etc/default/prometheus",
	"/etc/default/prometheus-node-exporter",
	"/etc/default/prometheus-bind-exporter",
	"/etc/grafana/grafana.ini",
}

// allowedUnitPrefixes restricts /etc/systemd/system to EasyOpen5GS-related
// units and drop-in directories.
var allowedUnitPrefixes = []string{"easyopen5gs", "open5gs", "mongod", "chrony"}

// allowedDropInDirs are the drop-in directories of other units the agent may
// write in /etc/systemd/system: BIND serves the core's floating DNS address,
// so on a pair its HA drop-in (hanet.DropInPath) ties it to the active
// target. The unit file itself stays off limits.
var allowedDropInDirs = []string{"named.service.d"}

// allowedUnitPatterns are glob patterns for units the agent may query and control.
var allowedUnitPatterns = []string{
	"easyopen5gs*.service",
	"open5gs-*.service",
	"mongod.service",
	"mariadb.service",
	"chrony.service",
	"named.service",
	"bind9.service",
	"systemd-resolved.service",
	"frr.service",
	"prometheus-frr-exporter.service",
	"prometheus.service",
	"prometheus-node-exporter.service",
	"prometheus-bind-exporter.service",
	"grafana-server.service",
	"nftables.service",
	"systemd-networkd.service",
	"systemd-sysctl.service",
}

var errForbidden = errors.New("path is not on the agent allow-list")

// checkPath cleans p and verifies it (and, after resolving symlinks, its
// real location) is allowed.
func checkPath(p string) (string, error) {
	if p == "" || !filepath.IsAbs(p) {
		return "", errors.New("absolute path required")
	}
	clean := filepath.Clean(p)
	if !pathAllowed(clean) {
		return "", errForbidden
	}
	// Resolve symlinks of the existing part of the path so that a link
	// inside an allowed directory can't point outside it.
	real, err := resolveExisting(clean)
	if err != nil {
		return "", err
	}
	if !pathAllowed(real) {
		return "", errForbidden
	}
	return clean, nil
}

// checkDir is checkPath for a directory to list: the allowed directory
// roots themselves (e.g. /etc/open5gs) are accepted too.
func checkDir(p string) (string, error) {
	if p == "" || !filepath.IsAbs(p) {
		return "", errors.New("absolute path required")
	}
	clean := filepath.Clean(p)
	ok := func(x string) bool { return dirRootAllowed(x) || pathAllowed(x) }
	if !ok(clean) {
		return "", errForbidden
	}
	real, err := resolveExisting(clean)
	if err != nil {
		return "", err
	}
	if !ok(real) {
		return "", errForbidden
	}
	return clean, nil
}

func dirRootAllowed(p string) bool {
	if p == "/etc/systemd/system" {
		return false // listed per unit, never wholesale
	}
	for _, pre := range allowedPathPrefixes {
		if strings.HasSuffix(pre, "/") && p+"/" == pre {
			return true
		}
	}
	return false
}

func resolveExisting(p string) (string, error) {
	cur := p
	var rest []string
	for {
		if _, err := os.Lstat(cur); err == nil {
			r, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return "", err
			}
			for i := len(rest) - 1; i >= 0; i-- {
				r = filepath.Join(r, rest[i])
			}
			return r, nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p, nil
		}
		rest = append(rest, filepath.Base(cur))
		cur = parent
	}
}

func pathAllowed(p string) bool {
	for _, pre := range allowedPathPrefixes {
		if strings.HasSuffix(pre, "/") {
			if !strings.HasPrefix(p+"/", pre) || p+"/" == pre {
				continue
			}
			if pre == "/etc/systemd/system/" {
				return systemdPathAllowed(strings.TrimPrefix(p, pre))
			}
			return true
		}
		if p == pre {
			return true
		}
	}
	return false
}

func systemdPathAllowed(rel string) bool {
	parts := strings.SplitN(rel, "/", 2)
	first := parts[0]
	if len(parts) == 2 && parts[1] != "" && !strings.Contains(parts[1], "/") && slices.Contains(allowedDropInDirs, first) {
		return true
	}
	for _, pre := range allowedUnitPrefixes {
		if strings.HasPrefix(first, pre) {
			return true
		}
	}
	return false
}

// unitAllowed reports whether a unit name matches the allow-list.
func unitAllowed(name string) bool {
	if strings.ContainsAny(name, "/\\ ") {
		return false
	}
	for _, pat := range allowedUnitPatterns {
		if ok, _ := path.Match(pat, name); ok {
			return true
		}
	}
	return false
}
