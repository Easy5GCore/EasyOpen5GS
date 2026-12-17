package agent

import (
	"net/http"
	"os"
	"os/user"
	"strings"

	"github.com/paulmataruso/easyopen5gs/internal/agentapi"
	"github.com/paulmataruso/easyopen5gs/internal/core"
)

// open5gsNFs are the Open5GS daemons the product manages, by group: the
// 4G-only ones (EPC), the 5G-only ones (5GC) and those both cores use.
var open5gsNFs = map[string][]string{
	agentapi.PrereqEPC: {"mme", "sgwc", "sgwu", "hss", "pcrf"},
	agentapi.Prereq5GC: {"amf", "ausf", "udm", "udr", "pcf", "nssf", "bsf"},
	"":                 {"nrf", "scp", "smf", "upf"},
}

// handlePrereqs checks fixed paths and accounts; it takes no input.
func (s *Server) handlePrereqs(w http.ResponseWriter, _ *http.Request) {
	build := core.PackageBuild
	if b, err := os.ReadFile(core.BuildStampPath); err == nil {
		build = core.ParseBuildStamp(string(b))
	}
	file := func(name, path, missing string) agentapi.Prerequisite {
		p := agentapi.Prerequisite{Name: name, Detail: path}
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			p.Installed = true
		} else {
			p.Detail = missing
		}
		return p
	}
	account := func(name string) agentapi.Prerequisite {
		p := agentapi.Prerequisite{Name: "user " + name}
		if _, err := user.Lookup(name); err == nil {
			p.Installed = true
		} else {
			p.Detail = "system account " + name + " does not exist"
		}
		return p
	}
	items := []agentapi.Prerequisite{
		file("mongod", "/usr/bin/mongod", "install mongodb-org-server (MongoDB 8.0; install.sh adds its repository)"),
		file("mariadb", "/usr/bin/mariadb", "install mariadb-server"),
		file("nft", "/usr/sbin/nft", "install nftables"),
		// BIND names the core's NFs (TS 23.003 zones).
		file("named", "/usr/sbin/named", "install bind9 (packaging/bind/install-bind.sh)"),
		account("open5gs"),
		account("mongodb"),
	}
	for _, group := range []string{"", agentapi.PrereqEPC, agentapi.Prereq5GC} {
		for _, nf := range open5gsNFs[group] {
			p := file("open5gs-"+nf+"d", build.BinDir+"/open5gs-"+nf+"d", "install open5gs-"+nf+" (install.sh installs every NF)")
			p.Group = group
			items = append(items, p)
		}
	}
	// The core is built from a pinned commit (packaging/open5gs); its stamp
	// names the build, the Ubuntu packages are no longer used.
	coreBuild := agentapi.Prerequisite{Name: "core build", Detail: "run install.sh: it builds the core from source (packaging/open5gs)"}
	if b, err := os.ReadFile(core.BuildStampPath); err == nil {
		kv := map[string]string{}
		for _, l := range strings.Split(string(b), "\n") {
			if k, v, ok := strings.Cut(l, "="); ok {
				kv[k] = v
			}
		}
		if ref := kv["source_ref"]; len(ref) >= 12 {
			coreBuild.Installed = true
			coreBuild.Detail = kv["source_name"] + " " + kv["version"] + " @ " + ref[:12]
		}
	}
	items = append(items, coreBuild)
	// The Diameter NFs' certificates name their identities (EPC only).
	dc := file("diameter-cert", diameterCertHelper, "install the core build's helpers (install.sh)")
	dc.Group = agentapi.PrereqEPC
	items = append(items, dc)
	// FRR runs only in L3 mode (OSPF advertises the NF addresses).
	for _, p := range []agentapi.Prerequisite{
		file("frr ospfd", "/usr/lib/frr/ospfd", "install frr (packaging/frr/install-frr.sh)"),
		file("frr-reload", "/usr/lib/frr/frr-reload.py", "install frr-pythontools"),
		file("vtysh", "/usr/bin/vtysh", "install frr"),
	} {
		p.Group = agentapi.PrereqL3
		items = append(items, p)
	}
	writeJSON(w, map[string]any{"items": items})
}
