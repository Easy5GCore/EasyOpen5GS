package configengine

import (
	"path"
	"slices"
	"strings"
)

// Component is a managed component: a set of config files, the units
// that use them, and how changes are validated and applied.
type Component struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	Group string `json:"group"` // epc | 5gc | data | host
	// Root is a directory whose files are managed (walked recursively).
	Root string `json:"root,omitempty"`
	// Include narrows Root to the files matching one of these patterns
	// (path.Match, relative to Root); empty manages every file under Root.
	Include []string `json:"-"`
	// Files are additional managed files (absolute paths).
	Files []string `json:"files,omitempty"`
	// Units are restarted or reloaded after a change, in this order.
	Units []string `json:"units"`
	// Apply is "restart", "reload" or "none".
	Apply string `json:"apply"`
	// Disruptive explains what a restart interrupts (shown in review).
	Disruptive string `json:"disruptive,omitempty"`
	// Validator is the native validator ("yaml", "chrony", ...), run on
	// Entry (relative to Root) with the draft overlaid.
	Validator     string   `json:"validator,omitempty"`
	Entry         string   `json:"entry,omitempty"`
	ValidatorArgs []string `json:"-"`
	// SecretKeys are keys whose values are always secrets in this
	// component's files, whatever their names (lower case; the setting's
	// own name, not its section). The settings catalog's secret settings
	// count too; any other key is judged by its name (internal/secretkey).
	SecretKeys []string `json:"-"`
	// Followers are services of other components that read one of this
	// component's files: an apply or rollback that changes the file
	// restarts them after Units, and its review says so.
	Followers []Follower `json:"-"`
}

// includes reports whether rel, a path relative to Root, is one of c's
// files: any file under Root, unless Include narrows them.
func (c Component) includes(rel string) bool {
	if len(c.Include) == 0 {
		return true
	}
	for _, p := range c.Include {
		if ok, _ := path.Match(p, rel); ok {
			return true
		}
	}
	return false
}

// Follower is a service of another component that reads one of a
// component's files.
type Follower struct {
	Path string
	Unit string
	// Why says what its restart does, for the review.
	Why string
}

// followers returns the units that follow the changed paths, each once and
// none of c's own, and why they restart.
func (c Component) followers(paths []string) (units []string, why string) {
	var whys []string
	for _, f := range c.Followers {
		if !slices.Contains(paths, f.Path) || slices.Contains(c.Units, f.Unit) {
			continue
		}
		if !slices.Contains(units, f.Unit) {
			units = append(units, f.Unit)
		}
		if f.Why != "" && !slices.Contains(whys, f.Why) {
			whys = append(whys, f.Why)
		}
	}
	return units, strings.Join(whys, " ")
}

// withFollowers is c as a change of paths applies it: the followers of the
// changed paths restart after c's own units, and Disruptive says why.
func (c Component) withFollowers(paths []string) Component {
	units, why := c.followers(paths)
	if len(units) == 0 {
		return c
	}
	c.Units = append(slices.Clone(c.Units), units...)
	if c.Apply != "restart" && c.Apply != "reload" {
		c.Apply = "restart"
	}
	c.Disruptive = strings.TrimSpace(c.Disruptive + " " + why)
	return c
}

// Open5GSConfDir is where the Open5GS packages keep one YAML file per NF.
const Open5GSConfDir = "/etc/open5gs"

// NF is one Open5GS network function as the config engine manages it.
type NF struct {
	Name, Title, Group, Disruptive string
}

// NFs lists the Open5GS network functions in start order (the order the
// core provisioner deploys them in): /etc/open5gs/<name>.yaml, unit
// open5gs-<name>d.service. SEPP is never managed.
func NFs() []NF {
	return []NF{
		{"nrf", "NRF (NF repository)", "5gc", "Restarting the NRF makes every 5GC function re-register; sessions in progress continue."},
		{"scp", "SCP (service proxy)", "5gc", "SBI requests between 5GC functions fail for a few seconds."},
		{"mme", "MME", "epc", "Restarting the MME drops every S1 association: eNodeBs reconnect and UEs re-attach."},
		{"sgwc", "SGW-C", "epc", "Restarting the SGW-C drops the 4G bearers it controls; UEs re-attach."},
		{"sgwu", "SGW-U (S1-U)", "epc", "Restarting the SGW-U interrupts 4G user-plane traffic until the bearers are rebuilt."},
		{"hss", "HSS", "epc", "Restarting the HSS drops its Diameter peers (MME) until they reconnect; new attaches wait."},
		{"pcrf", "PCRF", "epc", "Restarting the PCRF drops its Diameter peers (SMF/PGW-C) until they reconnect."},
		{"smf", "SMF (PGW-C)", "5gc", "Restarting the SMF drops every PDU session and 4G default bearer it controls."},
		{"upf", "UPF (PGW-U, N3)", "5gc", "Restarting the UPF interrupts all user-plane traffic until the sessions are rebuilt."},
		{"amf", "AMF (N2)", "5gc", "Restarting the AMF drops every NGAP association: gNodeBs reconnect and UEs re-register."},
		{"ausf", "AUSF", "5gc", "5G authentications fail for a few seconds."},
		{"udm", "UDM", "5gc", "5G registrations and authentications fail for a few seconds."},
		{"udr", "UDR", "5gc", "Subscriber data lookups (UDM/PCF) fail for a few seconds."},
		{"pcf", "PCF", "5gc", "New 5G sessions wait for policy for a few seconds."},
		{"nssf", "NSSF", "5gc", "Slice selection for new 5G registrations fails for a few seconds."},
		{"bsf", "BSF", "5gc", "Binding lookups fail for a few seconds."},
	}
}

// NFUnit is the systemd unit of an Open5GS network function.
func NFUnit(nf string) string { return "open5gs-" + nf + "d.service" }

// freeDiameterFollowers maps each freeDiameter file to the NF that reads it.
var freeDiameterFollowers = []Follower{
	{Path: "/etc/freeDiameter/mme.conf", Unit: NFUnit("mme"), Why: "The MME restarts: eNodeBs reconnect and UEs re-attach."},
	{Path: "/etc/freeDiameter/hss.conf", Unit: NFUnit("hss"), Why: "The HSS restarts: its Diameter peers reconnect."},
	{Path: "/etc/freeDiameter/pcrf.conf", Unit: NFUnit("pcrf"), Why: "The PCRF restarts: its Diameter peers reconnect."},
	{Path: "/etc/freeDiameter/smf.conf", Unit: NFUnit("smf"), Why: "The SMF restarts: PDU sessions and default bearers drop."},
}

// DefaultComponents are the files EasyOpen5GS manages: one component per
// Open5GS NF (its YAML file under /etc/open5gs), the freeDiameter peers of
// the Diameter NFs, MongoDB (the subscriber store) and host time.
func DefaultComponents() []Component {
	var out []Component
	for _, nf := range NFs() {
		out = append(out, Component{
			Name: nf.Name, Title: nf.Title, Group: nf.Group,
			Root:    Open5GSConfDir,
			Include: []string{nf.Name + ".yaml"},
			Units:   []string{NFUnit(nf.Name)}, Apply: "restart",
			Disruptive: nf.Disruptive,
			Validator:  "yaml", Entry: nf.Name + ".yaml",
		})
	}
	out = append(out,
		// Each freeDiameter file belongs to one NF: a change restarts only
		// the NF that reads it (Followers).
		Component{
			Name: "freediameter", Title: "Diameter", Group: "epc",
			Root:      "/etc/freeDiameter",
			Include:   []string{"mme.conf", "hss.conf", "pcrf.conf", "smf.conf"},
			Apply:     "none",
			Followers: freeDiameterFollowers,
		},
		Component{
			Name: "mongod", Title: "MongoDB", Group: "data",
			Files: []string{"/etc/mongod.conf"},
			Units: []string{"mongod.service"}, Apply: "restart",
			Disruptive: "Restarting MongoDB briefly stops subscriber lookups: new attaches and registrations wait.",
		},
		// Host time: chrony.conf and the conf.d and sources.d files it
		// includes, Ubuntu's (ubuntu-nts.conf, ubuntu-ntp-pools.sources) and
		// EasyOpen5GS's (easyopen5gs.conf and easyopen5gs.sources, which the time
		// settings page writes). The key file, the NTS certificates and the
		// READMEs are not settings.
		Component{
			Name: "chrony", Title: "Chrony", Group: "host",
			Root:    "/etc/chrony",
			Include: []string{"chrony.conf", "conf.d/*.conf", "sources.d/*.sources"},
			Units:   []string{"chrony.service"}, Apply: "restart",
			Disruptive: "chrony restarts and re-synchronises the clock; sessions are not affected.",
			Validator:  "chrony", Entry: "chrony.conf",
		},
		// BIND: the core's 3GPP zones (TS 23.003), rendered by the core
		// deployment, and the resolver drop-in routing them to it.
		Component{
			Name: "dns", Title: "DNS (BIND)", Group: "host",
			Root:    "/etc/bind",
			Include: []string{"named.conf.options", "named.conf.local", "zones/db.*"},
			Files:   []string{"/etc/systemd/resolved.conf.d/easyopen5gs-dns.conf"},
			Units:   []string{"named.service"}, Apply: "reload",
			Disruptive: "BIND reloads its zones; NFs resolve names only when they start, so running sessions are not affected.",
			Validator:  "named-checkconf", Entry: "named.conf",
		},
		// Monitoring (packaging/observability): Prometheus's configuration
		// and the exporters' options, checked with promtool. The scrape-target
		// lists in /etc/prometheus belong to the deployments that write them.
		Component{
			Name: "prometheus", Title: "Prometheus", Group: "host",
			Root:    "/etc/prometheus",
			Include: []string{"prometheus.yml"},
			Files:   []string{"/etc/default/prometheus", "/etc/default/prometheus-node-exporter", "/etc/default/prometheus-bind-exporter"},
			Units:   []string{"prometheus-node-exporter.service", "prometheus-bind-exporter.service", "prometheus.service"}, Apply: "restart",
			Disruptive: "Prometheus restarts: the dashboards show a gap of a few seconds; the core is not affected.",
			Validator:  "promtool", Entry: "prometheus.yml",
		},
		// Grafana, served at /grafana/ behind the EasyOpen5GS session.
		Component{
			Name: "grafana", Title: "Grafana", Group: "host",
			Files: []string{"/etc/grafana/grafana.ini"},
			Units: []string{"grafana-server.service"}, Apply: "restart",
			Disruptive: "Grafana restarts: open dashboards reload; the core is not affected.",
		},
	)
	return out
}
