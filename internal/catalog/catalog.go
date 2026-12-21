// Package catalog is the settings catalog (ADR-0014 §2): a machine-readable
// description of every setting of every managed component, generated at build
// time from the upstream sources of the pinned versions (cmd/catalog-gen) plus
// a hand-maintained overlay (overlay.yaml) for corrections, the EasyOpen5GS
// routing-script switches and the keys projected by the core setup wizard.
//
// The Settings view merges a file's parsed settings with the catalog: present
// settings get their documentation, absent ones are listed as "not set" with
// their default so that every setting has a GUI control.
package catalog

// Value types used by catalog entries. They extend cfgformat's types.
const (
	TypeInt    = "int"
	TypeString = "string"
	TypeBool   = "bool"
	TypeFloat  = "float"
	TypeEnum   = "enum"
	TypeList   = "list"
	TypeFlag   = "flag" // a directive that is either present or not (freeDiameter "No_SCTP;", chrony "rtcsync")
	// TypeSection documents a YAML block (mapping or list of mappings) or a
	// named.conf block: it holds settings and has no value of its own.
	TypeSection = "section"
)

// Impact of changing a setting.
const (
	ImpactRestart = "restart"
	ImpactReload  = "reload"
	ImpactNone    = "none"
)

// Entry documents one setting.
type Entry struct {
	// Key matches cfgformat setting keys: "modparam:<module>:<param>",
	// "core:<name>", "define:<NAME>", "substdef:<NAME>", "subst:<NAME>",
	// "yaml:<dotted.path>", "ini:<section>.<key>".
	Key string `json:"key"`
	// Kind is the key's prefix (modparam, core, define, substdef, subst, yaml, ini).
	Kind string `json:"kind"`
	// Section is the module (modparam), YAML parent path or INI section.
	Section string `json:"section,omitempty"`
	// Group is a display group, e.g. "TCP parameters" or "Logging".
	Group string `json:"group,omitempty"`
	Name  string `json:"name"`
	Type  string `json:"type"`
	// Default is the value used when the setting is absent, when it is a
	// plain value; DefaultText is the upstream wording when it says more
	// (e.g. "30000 ms (30 seconds)", "OS specific").
	Default     string   `json:"default,omitempty"`
	DefaultText string   `json:"default_text,omitempty"`
	Values      []string `json:"values,omitempty"`
	// ValueLabels says what enum values mean when their spelling doesn't
	// ({"1": "Profile A (X25519)"}): the form shows "1 — Profile A (X25519)".
	ValueLabels map[string]string `json:"value_labels,omitempty"`
	Unit        string            `json:"unit,omitempty"`
	// Range is the allowed range or length, e.g. "1-65535" or "0-15".
	Range       string `json:"range,omitempty"`
	Description string `json:"description,omitempty"`
	Example     string `json:"example,omitempty"`
	URL         string `json:"url,omitempty"`
	Impact      string `json:"impact,omitempty"`
	Secret      bool   `json:"secret,omitempty"`
	// Multi marks settings that may be given more than once.
	Multi bool `json:"multi,omitempty"`
	// Aliases are alternative names accepted by the component.
	Aliases []string `json:"aliases,omitempty"`
	// Roles lists the components whose scripts use a define (overlay only);
	// such entries are visible to those components only.
	Roles []string `json:"roles,omitempty"`
	// Shipped is the value or state EasyOpen5GS ships ("on", "off", "wizard",
	// or the value with wizard fields in braces, e.g. "{PCSCF.IP}").
	Shipped string `json:"shipped,omitempty"`
	// Internal marks script constants that are not meant to be changed.
	Internal bool `json:"internal,omitempty"`
	// Wizard marks identity and addressing the core setup wizard writes
	// (shown read-only, with a link to Core settings).
	Wizard bool `json:"wizard,omitempty"`
	// Pattern marks an entry that documents every key of its form (e.g.
	// custom global parameters "group.variable"); it is never listed as unset.
	Pattern bool `json:"pattern,omitempty"`
	// Source names where the entry comes from, e.g. "Open5GS 2.8 sample configs".
	Source string `json:"source,omitempty"`
	// Options documents the options a directive takes after its arguments
	// (chrony: "server ... minpoll 6 iburst"), each with its own text.
	Options []Option `json:"options,omitempty"`
}

// Option is one documented option of a directive: a keyword, the
// placeholder of its value ("" for a flag) and what it does. Sub holds the
// option's own options (a chrony refclock driver's parameters).
type Option struct {
	Name        string   `json:"name"`
	Arg         string   `json:"arg,omitempty"`
	Description string   `json:"description,omitempty"`
	DefaultText string   `json:"default_text,omitempty"`
	Sub         []Option `json:"sub,omitempty"`
}

// DataFile is the generated catalog of one upstream project.
type DataFile struct {
	Project string   `json:"project"`
	Version string   `json:"version"`
	Sources []string `json:"sources"`
	Entries []Entry  `json:"entries"`
}
