// Package alerts works out the node's own active alerts for
// GET /alerts/active. The node keeps no alert history and sends nothing:
// the conditions are computed on demand from the node's current state, and
// EasyManager's alert engine (which holds the notification channels, rules,
// acknowledgements and silences) reads them from every node. The shape is
// the one EasyIMS serves.
package alerts

import (
	"fmt"
	"sort"
	"sync"
	"time"
)

// Severities.
const (
	SevInfo     = "info"
	SevWarning  = "warning"
	SevCritical = "critical"
)

// Rule IDs.
const (
	RuleServiceDown = "service_down"
	RuleHealthWarn  = "health_warn"
	RuleHAState     = "ha_state"
	RuleDiskLow     = "disk_low"
	RuleCertExpiry  = "cert_expiry"
	RuleOSRestart   = "os_restart_pending"
	RuleNFMetrics   = "nf_metrics"
)

// Titles are the rules' titles, by ID.
var Titles = map[string]string{
	RuleServiceDown: "Service down",
	RuleHealthWarn:  "Node health degraded",
	RuleHAState:     "High-availability pair not healthy",
	RuleDiskLow:     "Disk space low",
	RuleCertExpiry:  "Certificate expiring",
	RuleOSRestart:   "OS update waiting for a restart or reboot",
	RuleNFMetrics:   "Network function down or not listening",
}

// Thresholds.
const (
	DiskWarnPercent = 85
	DiskCritPercent = 95
	CertWarnDays    = 30
	CertCritDays    = 7
)

// Alert is one active condition, in the shape EasyIMS's /alerts/active has.
type Alert struct {
	Rule      string    `json:"rule"`
	Key       string    `json:"key" doc:"What the alert is about, unique within the rule"`
	Title     string    `json:"title"`
	Detail    string    `json:"detail"`
	Severity  string    `json:"severity" enum:"info,warning,critical"`
	Since     time.Time `json:"since" doc:"When the condition was first seen by this node"`
	Firing    bool      `json:"firing" doc:"Always true here: the node has no hold-down"`
	LastSent  time.Time `json:"last_sent" doc:"Always zero here: the node sends nothing"`
	RuleTitle string    `json:"rule_title"`
}

// Unit is a managed service.
type Unit struct {
	Name          string
	Title         string
	LoadState     string
	ActiveState   string
	SubState      string
	UnitFileState string
}

// Disk is a file system.
type Disk struct {
	Mount       string
	Total, Free uint64
}

// HA is the node's view of its pair; nil on a single node.
type HA struct {
	Role       string
	Stale      bool
	Isolated   bool
	Unseeded   bool
	PeerLost   bool
	PeerBadMAC bool
	HealthOK   bool
	HealthText string
	Failing    []string
	Invariants []string
	NeedReseed bool
	PeerCaught bool // the standby has applied everything (meaningful on the active node)
	Alerts     []HAAlert
}

// HAAlert is an alert the HA controller raised.
type HAAlert struct {
	Key, Level, Text string
	Since            time.Time
}

// Input is everything the rules read. A nil or zero part is skipped.
type Input struct {
	Now      time.Time
	Standby  bool
	Units    []Unit
	UnitsErr bool
	Disks    []Disk
	// Cert is the node's TLS certificate expiry (zero: unknown or no TLS).
	CertNotAfter time.Time
	CertName     string
	HA           *HA
	// RebootRequired and RestartServices come from the OS update report.
	RebootRequired  bool
	RestartServices []string
	// HealthIssues are other health findings (rule health_warn).
	HealthIssues []Alert
	// Extra are product-specific conditions (the core's network functions).
	Extra []Alert
}

func cond(rule, key, sev, title, detail string) Alert {
	return Alert{Rule: rule, Key: key, Severity: sev, Title: title, Detail: detail, Firing: true, RuleTitle: Titles[rule]}
}

// Condition builds an alert for the product-specific part of Input.
func Condition(rule, key, sev, title, detail string) Alert {
	return cond(rule, key, sev, title, detail)
}

// Evaluate returns the conditions that hold now (Since not set).
func Evaluate(in Input) []Alert {
	var out []Alert
	for _, u := range in.Units {
		if u.LoadState != "loaded" {
			continue
		}
		name := u.Title
		if name == "" {
			name = u.Name
		}
		switch {
		case u.ActiveState == "failed":
			out = append(out, cond(RuleServiceDown, u.Name, SevCritical, name+" has failed", fmt.Sprintf("%s is in state failed (%s).", u.Name, u.SubState)))
		case !in.Standby && u.UnitFileState == "enabled" && u.ActiveState != "active" && u.ActiveState != "activating" && u.ActiveState != "reloading":
			out = append(out, cond(RuleServiceDown, u.Name, SevCritical, name+" is not running", fmt.Sprintf("%s is %s (%s) but starts at boot.", u.Name, u.ActiveState, u.SubState)))
		}
	}
	if in.UnitsErr {
		out = append(out, cond(RuleHealthWarn, "agent", SevWarning, "The node agent does not answer", "The services and host state could not be read."))
	}
	for _, d := range in.Disks {
		if d.Total == 0 {
			continue
		}
		used := (d.Total - min(d.Free, d.Total)) * 100 / d.Total
		switch {
		case used >= DiskCritPercent:
			out = append(out, cond(RuleDiskLow, d.Mount, SevCritical, "Disk almost full: "+d.Mount, fmt.Sprintf("%s is %d%% full (%d MiB free).", d.Mount, used, d.Free>>20)))
		case used >= DiskWarnPercent:
			out = append(out, cond(RuleDiskLow, d.Mount, SevWarning, "Disk filling up: "+d.Mount, fmt.Sprintf("%s is %d%% full (%d MiB free).", d.Mount, used, d.Free>>20)))
		}
	}
	if !in.CertNotAfter.IsZero() {
		left := in.CertNotAfter.Sub(in.Now)
		days := int(left.Hours() / 24)
		name := in.CertName
		if name == "" {
			name = "web and API certificate"
		}
		switch {
		case left <= 0:
			out = append(out, cond(RuleCertExpiry, "tls", SevCritical, "Certificate expired", fmt.Sprintf("The %s expired on %s.", name, in.CertNotAfter.UTC().Format("2006-01-02"))))
		case days < CertCritDays:
			out = append(out, cond(RuleCertExpiry, "tls", SevCritical, "Certificate expires within a week", fmt.Sprintf("The %s expires on %s (%d days).", name, in.CertNotAfter.UTC().Format("2006-01-02"), days)))
		case days < CertWarnDays:
			out = append(out, cond(RuleCertExpiry, "tls", SevWarning, "Certificate expires soon", fmt.Sprintf("The %s expires on %s (%d days).", name, in.CertNotAfter.UTC().Format("2006-01-02"), days)))
		}
	}
	if h := in.HA; h != nil {
		out = append(out, haConditions(h)...)
	}
	if in.RebootRequired {
		out = append(out, cond(RuleOSRestart, "reboot", SevInfo, "A reboot is pending", "Installed updates ask for a reboot. Reboot from System when calls may end."))
	}
	if len(in.RestartServices) > 0 {
		out = append(out, cond(RuleOSRestart, "restart", SevInfo, "Services run on outdated libraries", fmt.Sprintf("%d service(s) need a restart: %s.", len(in.RestartServices), joinMax(in.RestartServices, 5))))
	}
	out = append(out, in.HealthIssues...)
	out = append(out, in.Extra...)
	return out
}

func haConditions(h *HA) []Alert {
	var out []Alert
	add := func(key, sev, title, detail string) { out = append(out, cond(RuleHAState, key, sev, title, detail)) }
	if h.Stale {
		add("controller", SevWarning, "The HA controller is not publishing", "The pair status is the last one the controller wrote; its figures may be old.")
	}
	if h.PeerLost {
		add("peer-lost", SevCritical, "The other node of the pair is not seen", "No valid heartbeat arrived from the peer on the pair link or the management path.")
	}
	if h.PeerBadMAC {
		add("peer-auth", SevCritical, "Pair heartbeats fail authentication", "Heartbeats arrive from the peer but do not match the pair key.")
	}
	if h.Isolated {
		add("isolated", SevCritical, "This node is isolated", "This node is active but cannot reach the upstream router; it refuses writes.")
	}
	if h.Unseeded {
		add("unseeded", SevWarning, "This node's data is not seeded yet", "The active node has not seeded this node; it will not take over.")
	}
	if h.NeedReseed {
		add("reseed", SevWarning, "A data re-seed is requested", "This node's copy cannot follow the active node and must be re-seeded.")
	}
	if !h.HealthOK {
		d := h.HealthText
		if len(h.Failing) > 0 {
			d += " Failing: " + joinMax(h.Failing, 5) + "."
		}
		add("health", SevCritical, "The pair's health checks fail", d)
	}
	for i, v := range h.Invariants {
		add(fmt.Sprintf("invariant-%d", i), SevWarning, "A pair invariant does not hold", v)
	}
	for _, a := range h.Alerts {
		sev := SevWarning
		if a.Level == "critical" {
			sev = SevCritical
		}
		c := cond(RuleHAState, "ctl-"+a.Key, sev, a.Text, "Raised by the pair controller.")
		c.Since = a.Since
		out = append(out, c)
	}
	return out
}

func joinMax(s []string, n int) string {
	if len(s) <= n {
		return join(s)
	}
	return join(s[:n]) + fmt.Sprintf(" and %d more", len(s)-n)
}

func join(s []string) string {
	out := ""
	for i, x := range s {
		if i > 0 {
			out += ", "
		}
		out += x
	}
	return out
}

// Tracker remembers when each condition was first seen, so Since is stable
// between reads. It forgets a condition when it clears.
type Tracker struct {
	mu    sync.Mutex
	first map[string]time.Time
}

// Apply sets Since on the conditions and returns them most serious first,
// then oldest first. Conditions that carry a Since of their own keep it.
func (t *Tracker) Apply(conds []Alert, now time.Time) []Alert {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.first == nil {
		t.first = map[string]time.Time{}
	}
	seen := map[string]bool{}
	out := make([]Alert, 0, len(conds))
	for _, c := range conds {
		k := c.Rule + "|" + c.Key
		if seen[k] {
			continue
		}
		seen[k] = true
		if c.Since.IsZero() {
			f, ok := t.first[k]
			if !ok {
				f = now
				t.first[k] = f
			}
			c.Since = f
		}
		out = append(out, c)
	}
	for k := range t.first {
		if !seen[k] {
			delete(t.first, k)
		}
	}
	rank := map[string]int{SevCritical: 0, SevWarning: 1, SevInfo: 2}
	sort.SliceStable(out, func(i, j int) bool {
		if rank[out[i].Severity] != rank[out[j].Severity] {
			return rank[out[i].Severity] < rank[out[j].Severity]
		}
		if !out[i].Since.Equal(out[j].Since) {
			return out[i].Since.Before(out[j].Since)
		}
		return out[i].Rule+out[i].Key < out[j].Rule+out[j].Key
	})
	return out
}
