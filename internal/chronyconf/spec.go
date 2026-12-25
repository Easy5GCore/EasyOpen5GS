// Package chronyconf knows every directive of chrony.conf(5) of the chrony
// version EasyOpen5GS installs (4.8): its arguments and options, their
// types and ranges, the places a path may point to, and how chronyd treats
// a directive given more than once. It parses a line into fields, checks
// every field, and writes the line back; the chrony page's forms are drawn
// from it and the agent checks every line it writes with it.
//
// The table follows chrony's own parser (conf.c and cmdparse.c of chrony
// 4.8), not only its manual: the manual is the catalog's text, and a test
// keeps the two in step (every directive and option the manual documents
// is here, and nothing else).
package chronyconf

// Value types.
const (
	TInt       = "int"        // a whole number (Min/Max)
	TFloat     = "float"      // a decimal number
	TPort      = "port"       // a UDP/TCP port, 0-65535
	THost      = "host"       // a hostname or IP address
	TIP        = "ip"         // an IP address
	TSubnet    = "subnet"     // an address or network (allow/deny forms)
	TInterface = "interface"  // a network interface name
	TPath      = "path"       // a file or directory, within Paths
	TEnum      = "enum"       // one of Values
	TRefid     = "refid"      // a reference ID: 1-4 characters
	TEmail     = "email"      // a mail address or local user
	TTimezone  = "timezone"   // a tz database name (right/UTC)
	TKeyword   = "keyword"    // the word Literal itself
	TCmdAddr   = "cmdaddress" // an IP address, or the command socket's path
)

// Repeat rules: how chronyd treats a directive given more than once.
const (
	// RepeatOnce: chronyd keeps the last one it reads.
	RepeatOnce = "once"
	// RepeatAdd: every line adds one more (a source, a directory...).
	RepeatAdd = "add"
	// RepeatFamily: the last one per address family (IPv4, IPv6; for
	// bindcmdaddress also the socket path) counts.
	RepeatFamily = "family"
	// RepeatOrder: every line adds a rule, and their order matters
	// (allow/deny: for the same network the later rule wins).
	RepeatOrder = "order"
	// RepeatFlags: every line adds what it names (log).
	RepeatFlags = "flags"
)

// Arg is a positional argument of a directive, or the value of an option.
type Arg struct {
	// Name is the placeholder chrony.conf(5) uses ("hostname", "poll").
	Name string `json:"name"`
	Type string `json:"type"`
	// Optional arguments may be left out (an empty value).
	Optional bool `json:"optional,omitempty"`
	// Repeat: one or more values separated by spaces.
	Repeat bool `json:"repeat,omitempty"`
	// Literal is the word of a TKeyword argument ("all", "leaponly").
	Literal string   `json:"literal,omitempty"`
	Values  []string `json:"values,omitempty"`
	// ValueLabels say what enum values mean when the value doesn't.
	ValueLabels map[string]string `json:"value_labels,omitempty"`
	Min         *float64          `json:"min,omitempty"`
	Max         *float64          `json:"max,omitempty"`
	Unit        string            `json:"unit,omitempty"`
	// Paths are where a path may point: exact paths, shell patterns
	// matching one name per "*", or "dir/**" for anything below dir.
	Paths []string `json:"paths,omitempty"`
	// Glob: the path may itself be a pattern (include).
	Glob bool `json:"glob,omitempty"`
	// Dir: the path is a directory.
	Dir bool `json:"dir,omitempty"`
	// Placeholder is an example value for an empty field.
	Placeholder string `json:"placeholder,omitempty"`
	// Note is EasyOpen5GS's own word on the field (why a value is limited).
	Note string `json:"note,omitempty"`
}

// OptionSpec is a keyword option after a directive's arguments.
type OptionSpec struct {
	Name string `json:"name"`
	// Value is nil for a flag.
	Value *Arg `json:"value,omitempty"`
	// Repeat: the option may be given more than once (extfield).
	Repeat bool `json:"repeat,omitempty"`
}

// Driver is a refclock driver: its parameter and the parameter's own
// options (written "parameter:option" or "parameter:option=value").
type Driver struct {
	Name    string       `json:"name"`
	Param   Arg          `json:"param"`
	Options []OptionSpec `json:"options,omitempty"`
}

// Directive is one chrony.conf directive.
type Directive struct {
	Name string `json:"name"`
	// Group is the section of chrony.conf(5) it is documented in.
	Group string `json:"group"`
	// Forms are the argument lists the directive accepts (tempcomp has
	// two; every other one has one).
	Forms   [][]Arg      `json:"forms"`
	Options []OptionSpec `json:"options,omitempty"`
	Drivers []Driver     `json:"drivers,omitempty"`
	Repeat  string       `json:"repeat"`
	// Sources: the directive may also be in a sources.d file.
	Sources bool `json:"sources,omitempty"`
	// DocsFrom names the directive whose manual text documents the
	// options this one shares (pool and peer: server).
	DocsFrom string `json:"docs_from,omitempty"`
	// Alias of another directive (the same setting under an old name).
	Alias string `json:"alias,omitempty"`
	// Obsolete: chronyd accepts the line and ignores it.
	Obsolete string `json:"obsolete,omitempty"`
	// Note is EasyOpen5GS's own word on the directive.
	Note string `json:"note,omitempty"`
}

// Groups are chrony.conf(5)'s sections, in its order.
var Groups = []string{"Time sources", "Source selection", "System clock", "NTP server", "Command and monitoring access",
	"Real-time clock (RTC)", "Logging", "Miscellaneous"}

func num(v float64) *float64 { return &v }

func intArg(name string, min, max float64, unit string) Arg {
	a := Arg{Name: name, Type: TInt, Unit: unit}
	if min > -1e18 {
		a.Min = num(min)
	}
	if max < 1e18 {
		a.Max = num(max)
	}
	return a
}

const (
	noMin   = -1e19
	noMax   = 1e19
	intMax  = 2147483647
	uint32M = 4294967295
)

func floatArg(name, unit string) Arg { return Arg{Name: name, Type: TFloat, Unit: unit} }

func pathArg(name string, dir bool, paths ...string) Arg {
	return Arg{Name: name, Type: TPath, Dir: dir, Paths: paths}
}

func opt(name string, v *Arg) OptionSpec { return OptionSpec{Name: name, Value: v} }
func flag(name string) OptionSpec        { return OptionSpec{Name: name} }
func ref(a Arg) *Arg                     { return &a }

// Where paths may point. chronyd starts as root, so a path is confined to
// chrony's own directories (and the few system files a directive is meant
// for): no line EasyOpen5GS writes makes chronyd read or write elsewhere.
var (
	pathsEtcChrony = []string{"/etc/chrony/**"}
	pathsState     = []string{"/var/lib/chrony", "/var/lib/chrony/**", "/run/chrony", "/run/chrony/**", "/var/run/chrony", "/var/run/chrony/**"}
	pathsStateFile = []string{"/var/lib/chrony/**"}
)

// NTSDir is where EasyOpen5GS keeps the NTS server certificates and keys
// it installs (uploaded, or issued by the appliance CA); ntsservercert and
// ntsserverkey may name only these.
const NTSDir = "/etc/chrony/nts"

func serverOptions(peer bool) []OptionSpec {
	poll := intArg("poll", -32, 32, "log2 s")
	poll.Placeholder = "6"
	o := []OptionSpec{
		opt("minpoll", ref(poll)),
		opt("maxpoll", ref(Arg{Name: "poll", Type: TInt, Min: num(-32), Max: num(32), Unit: "log2 s", Placeholder: "10"})),
	}
	if !peer {
		o = append(o, flag("iburst"), flag("burst"))
	}
	o = append(o, opt("key", ref(intArg("ID", 1, uint32M, ""))))
	if !peer {
		o = append(o, flag("nts"))
	}
	o = append(o,
		opt("certset", ref(intArg("ID", 0, uint32M, ""))),
		opt("maxdelay", ref(floatArg("delay", "s"))),
		opt("maxdelayratio", ref(floatArg("ratio", ""))),
		opt("maxdelaydevratio", ref(floatArg("ratio", ""))),
		opt("maxdelayquant", ref(floatArg("p", ""))),
		opt("mindelay", ref(floatArg("delay", "s"))),
		opt("asymmetry", ref(floatArg("ratio", ""))),
		opt("offset", ref(floatArg("offset", "s"))),
		opt("minsamples", ref(intArg("samples", 0, intMax, ""))),
		opt("maxsamples", ref(intArg("samples", 0, intMax, ""))),
		opt("maxunreach", ref(intArg("polls", 0, intMax, ""))),
		opt("filter", ref(intArg("polls", 0, intMax, ""))),
		flag("offline"), flag("auto_offline"),
		flag("prefer"), flag("noselect"), flag("trust"), flag("require"),
		flag("xleave"),
		opt("polltarget", ref(intArg("target", 1, intMax, ""))),
		opt("port", ref(Arg{Name: "port", Type: TPort})),
		opt("ntsport", ref(Arg{Name: "port", Type: TPort})),
	)
	if !peer {
		o = append(o, opt("presend", ref(intArg("poll", -32, 32, "log2 s"))))
	}
	o = append(o,
		opt("minstratum", ref(intArg("stratum", 0, 16, ""))),
		opt("version", ref(intArg("version", 1, 4, ""))),
	)
	if !peer {
		o = append(o, flag("copy"))
	}
	o = append(o,
		OptionSpec{Name: "extfield", Repeat: true, Value: ref(Arg{Name: "type", Type: TEnum, Values: []string{"F323", "F324"},
			ValueLabels: map[string]string{"F323": "NTPv5 proposals: root delay/dispersion, monotonic timestamp", "F324": "Precision Time Protocol correction"}})},
		flag("ipv4"), flag("ipv6"),
	)
	return o
}

func rateOptions(kod bool) []OptionSpec {
	o := []OptionSpec{
		opt("interval", ref(intArg("interval", -32, 32, "log2 s"))),
		opt("burst", ref(intArg("responses", -32, 32, ""))),
		opt("leak", ref(intArg("rate", -32, 32, "log2"))),
	}
	if kod {
		o = append(o, opt("kod", ref(intArg("rate", -32, 32, "log2"))))
	}
	return o
}

func allowDeny(name, group string) Directive {
	return Directive{Name: name, Group: group, Repeat: RepeatOrder, Forms: [][]Arg{{
		{Name: "all", Type: TKeyword, Literal: "all", Optional: true},
		{Name: "subnet", Type: TSubnet, Optional: true, Placeholder: "192.0.2.0/24"},
	}}}
}

func one(name, group string, a ...Arg) Directive {
	return Directive{Name: name, Group: group, Repeat: RepeatOnce, Forms: [][]Arg{a}}
}

func flagDirective(name, group string) Directive {
	return Directive{Name: name, Group: group, Repeat: RepeatOnce, Forms: [][]Arg{{}}}
}

// directives is the table, in chrony.conf(5)'s order.
var directives = []Directive{
	// --- Time sources ---
	{Name: "server", Group: "Time sources", Repeat: RepeatAdd, Sources: true,
		Forms: [][]Arg{{{Name: "hostname", Type: THost, Placeholder: "time.example.net"}}}, Options: serverOptions(false)},
	{Name: "pool", Group: "Time sources", Repeat: RepeatAdd, Sources: true, DocsFrom: "server",
		Forms:   [][]Arg{{{Name: "name", Type: THost, Placeholder: "pool.ntp.org"}}},
		Options: append(serverOptions(false), opt("maxsources", ref(intArg("sources", 1, intMax, ""))))},
	{Name: "peer", Group: "Time sources", Repeat: RepeatAdd, Sources: true, DocsFrom: "server",
		Forms: [][]Arg{{{Name: "hostname", Type: THost}}}, Options: serverOptions(true)},
	{Name: "initstepslew", Group: "Time sources", Repeat: RepeatOnce, Forms: [][]Arg{{
		floatArg("step-threshold", "s"),
		{Name: "hostname", Type: THost, Optional: true, Repeat: true},
	}}},
	{Name: "refclock", Group: "Time sources", Repeat: RepeatAdd, Forms: [][]Arg{{
		{Name: "driver", Type: TEnum, Values: []string{"PPS", "SOCK", "SHM", "PHC", "RTC"}},
		{Name: "parameter", Type: TPath},
	}}, Drivers: []Driver{
		{Name: "PPS", Param: Arg{Name: "device", Type: TPath, Paths: []string{"/dev/pps*"}, Placeholder: "/dev/pps0"},
			Options: []OptionSpec{flag("clear")}},
		{Name: "SOCK", Param: Arg{Name: "socket", Type: TPath, Paths: []string{"/run/chrony.*.sock", "/var/run/chrony.*.sock", "/run/chrony/*.sock", "/var/run/chrony/*.sock"},
			Placeholder: "/run/chrony.ttyS0.sock", Note: "gpsd connects to /run/chrony.<device>.sock"}},
		{Name: "SHM", Param: intArg("segment", 0, 255, ""),
			Options: []OptionSpec{opt("perm", ref(Arg{Name: "mode", Type: TEnum, Values: []string{"0600", "0640", "0660", "0644", "0664", "0666"}}))}},
		{Name: "PHC", Param: Arg{Name: "device", Type: TPath, Paths: []string{"/dev/ptp*"}, Placeholder: "/dev/ptp0"},
			Options: []OptionSpec{flag("nocrossts"), flag("extpps"), opt("pin", ref(intArg("index", 0, intMax, ""))),
				opt("channel", ref(intArg("index", 0, intMax, ""))), flag("clear")}},
		{Name: "RTC", Param: Arg{Name: "device", Type: TPath, Paths: []string{"/dev/rtc", "/dev/rtc*"}, Placeholder: "/dev/rtc0"},
			Options: []OptionSpec{flag("utc")}},
	}, Options: []OptionSpec{
		opt("poll", ref(intArg("poll", -32, 32, "log2 s"))),
		opt("dpoll", ref(intArg("dpoll", -32, 32, "log2 s"))),
		opt("refid", ref(Arg{Name: "refid", Type: TRefid})),
		opt("lock", ref(Arg{Name: "refid", Type: TRefid})),
		opt("rate", ref(intArg("rate", 1, intMax, "Hz"))),
		opt("maxlockage", ref(intArg("pulses", 0, intMax, ""))),
		opt("width", ref(floatArg("width", "s"))),
		flag("pps"),
		opt("offset", ref(floatArg("offset", "s"))),
		opt("delay", ref(floatArg("delay", "s"))),
		opt("stratum", ref(intArg("stratum", 0, 15, ""))),
		opt("precision", ref(floatArg("precision", "s"))),
		opt("maxdispersion", ref(floatArg("dispersion", "s"))),
		opt("filter", ref(intArg("samples", 0, intMax, ""))),
		flag("prefer"), flag("noselect"), flag("trust"), flag("require"),
		flag("tai"), flag("local"),
		opt("minsamples", ref(intArg("samples", 0, intMax, ""))),
		opt("maxsamples", ref(intArg("samples", 0, intMax, ""))),
		opt("maxunreach", ref(intArg("polls", 0, intMax, ""))),
	}},
	flagDirective("manual", "Time sources"),
	one("acquisitionport", "Time sources", Arg{Name: "port", Type: TPort}),
	{Name: "bindacqaddress", Group: "Time sources", Repeat: RepeatFamily, Forms: [][]Arg{{{Name: "address", Type: TIP}}}},
	one("bindacqdevice", "Time sources", Arg{Name: "interface", Type: TInterface}),
	one("dscp", "Time sources", intArg("point", 0, 63, "")),
	one("dumpdir", "Time sources", pathArg("directory", true, pathsState...)),
	one("maxsamples", "Time sources", intArg("samples", 0, intMax, "")),
	one("minsamples", "Time sources", intArg("samples", 0, intMax, "")),
	one("ntsaeads", "Time sources", Arg{Name: "ID", Type: TEnum, Repeat: true, Values: []string{"30", "15"},
		ValueLabels: map[string]string{"30": "AES-128-GCM-SIV", "15": "AES-SIV-CMAC-256"}}),
	one("ntsdumpdir", "Time sources", pathArg("directory", true, pathsState...)),
	one("ntsrefresh", "Time sources", intArg("interval", 0, intMax, "s")),
	{Name: "ntstrustedcerts", Group: "Time sources", Repeat: RepeatAdd, Forms: [][]Arg{{
		{Name: "set-ID", Type: TInt, Optional: true, Min: num(0), Max: num(uint32M)},
		{Name: "file", Type: TPath, Paths: []string{"/etc/chrony/**", "/etc/ssl/certs", "/etc/ssl/certs/**"}, Placeholder: "/etc/ssl/certs"},
	}}},
	flagDirective("nosystemcert", "Time sources"),
	one("nocerttimecheck", "Time sources", intArg("limit", 0, intMax, "")),
	one("refresh", "Time sources", intArg("interval", 0, intMax, "s")),

	// --- Source selection ---
	one("authselectmode", "Source selection", Arg{Name: "mode", Type: TEnum, Values: []string{"require", "prefer", "mix", "ignore"}}),
	one("combinelimit", "Source selection", floatArg("limit", "")),
	one("maxdistance", "Source selection", floatArg("distance", "s")),
	one("maxjitter", "Source selection", floatArg("jitter", "s")),
	one("minsources", "Source selection", intArg("sources", 1, intMax, "")),
	one("reselectdist", "Source selection", floatArg("distance", "s")),
	one("stratumweight", "Source selection", floatArg("distance", "s")),

	// --- System clock ---
	one("clockprecision", "System clock", floatArg("precision", "s")),
	one("corrtimeratio", "System clock", floatArg("ratio", "")),
	{Name: "driftfile", Group: "System clock", Repeat: RepeatOnce, Forms: [][]Arg{{pathArg("file", false, pathsStateFile...)}},
		Options: []OptionSpec{opt("interval", ref(intArg("interval", noMin, intMax, "s")))}},
	one("fallbackdrift", "System clock", intArg("min-interval", -32, 32, "log2 s"), intArg("max-interval", -32, 32, "log2 s")),
	one("leapsecmode", "System clock", Arg{Name: "mode", Type: TEnum, Values: []string{"system", "step", "slew", "ignore"}}),
	one("leapsectz", "System clock", Arg{Name: "timezone", Type: TTimezone, Placeholder: "right/UTC"}),
	one("leapseclist", "System clock", pathArg("file", false, "/usr/share/zoneinfo/leap-seconds.list", "/etc/chrony/**")),
	one("makestep", "System clock", floatArg("threshold", "s"), intArg("limit", noMin, intMax, "updates")),
	one("maxchange", "System clock", floatArg("offset", "s"), intArg("start", noMin, intMax, "updates"), intArg("ignore", noMin, intMax, "updates")),
	one("maxclockerror", "System clock", floatArg("error-in-ppm", "ppm")),
	one("maxdrift", "System clock", floatArg("drift-in-ppm", "ppm")),
	one("maxupdateskew", "System clock", floatArg("skew-in-ppm", "ppm")),
	one("maxslewrate", "System clock", floatArg("rate-in-ppm", "ppm")),
	{Name: "tempcomp", Group: "System clock", Repeat: RepeatOnce, Forms: [][]Arg{
		{pathArg("file", false, "/sys/class/hwmon/**", "/sys/devices/**"), floatArg("interval", "s"),
			floatArg("T0", ""), floatArg("k0", ""), floatArg("k1", ""), floatArg("k2", "")},
		{pathArg("file", false, "/sys/class/hwmon/**", "/sys/devices/**"), floatArg("interval", "s"),
			pathArg("points-file", false, pathsEtcChrony...)},
	}},

	// --- NTP server ---
	allowDeny("allow", "NTP server"),
	allowDeny("deny", "NTP server"),
	{Name: "bindaddress", Group: "NTP server", Repeat: RepeatFamily, Forms: [][]Arg{{{Name: "address", Type: TIP}}},
		Note: "Binding to one address makes chronyd serve only there. EasyOpen5GS leaves it unset: chronyd then answers on every address, including the NTP service address when it moves to this node of an HA pair."},
	one("binddevice", "NTP server", Arg{Name: "interface", Type: TInterface}),
	{Name: "broadcast", Group: "NTP server", Repeat: RepeatAdd, Forms: [][]Arg{{
		intArg("interval", noMin, intMax, "s"), {Name: "address", Type: TIP}, {Name: "port", Type: TPort, Optional: true},
	}}},
	one("clientloglimit", "NTP server", intArg("limit", 0, 1<<53, "bytes")),
	flagDirective("noclientlog", "NTP server"),
	{Name: "local", Group: "NTP server", Repeat: RepeatOnce, Forms: [][]Arg{{}}, Options: []OptionSpec{
		opt("stratum", ref(intArg("stratum", 1, 15, ""))),
		opt("distance", ref(floatArg("distance", "s"))),
		opt("activate", ref(floatArg("distance", "s"))),
		flag("orphan"),
		opt("waitsynced", ref(floatArg("interval", "s"))),
		opt("waitunsynced", ref(floatArg("interval", "s"))),
	}},
	one("ntpsigndsocket", "NTP server", pathArg("directory", true, "/var/lib/samba/ntp_signd")),
	one("ntsport", "NTP server", Arg{Name: "port", Type: TPort}),
	{Name: "ntsservercert", Group: "NTP server", Repeat: RepeatAdd, Forms: [][]Arg{{pathArg("file", false, NTSDir+"/*.crt")}},
		Note: "A certificate EasyOpen5GS installed (uploaded, or issued by the appliance CA) under " + NTSDir + "."},
	{Name: "ntsserverkey", Group: "NTP server", Repeat: RepeatAdd, Forms: [][]Arg{{pathArg("file", false, NTSDir+"/*.key")}},
		Note: "The key of a certificate EasyOpen5GS installed under " + NTSDir + "."},
	one("ntsprocesses", "NTP server", intArg("processes", 0, 1000, "")),
	one("maxntsconnections", "NTP server", intArg("connections", 1, intMax, "")),
	one("ntsntpserver", "NTP server", Arg{Name: "hostname", Type: THost}),
	one("ntsrotate", "NTP server", intArg("interval", 0, intMax, "s")),
	one("port", "NTP server", Arg{Name: "port", Type: TPort,
		Note: "BBUs ask on port 123, which the firewall opens on the NTP service address."}),
	{Name: "ratelimit", Group: "NTP server", Repeat: RepeatOnce, Forms: [][]Arg{{}}, Options: rateOptions(true)},
	{Name: "ntsratelimit", Group: "NTP server", Repeat: RepeatOnce, Forms: [][]Arg{{}}, Options: rateOptions(false), DocsFrom: "ratelimit"},
	one("smoothtime", "NTP server", floatArg("max-freq", "ppm"), floatArg("max-wander", "ppm/s"),
		Arg{Name: "leaponly", Type: TKeyword, Literal: "leaponly", Optional: true}),

	// --- Command and monitoring ---
	{Name: "bindcmdaddress", Group: "Command and monitoring access", Repeat: RepeatFamily, Forms: [][]Arg{{{Name: "address", Type: TCmdAddr,
		Paths: []string{"/run/chrony/*.sock", "/var/run/chrony/*.sock"}, Placeholder: "127.0.0.1",
		Note: "EasyOpen5GS reads chronyd's state over the command socket, so it can be moved but not turned off (\"/\")."}}}},
	one("bindcmddevice", "Command and monitoring access", Arg{Name: "interface", Type: TInterface}),
	allowDeny("cmdallow", "Command and monitoring access"),
	allowDeny("cmddeny", "Command and monitoring access"),
	one("cmdport", "Command and monitoring access", Arg{Name: "port", Type: TPort}),
	{Name: "cmdratelimit", Group: "Command and monitoring access", Repeat: RepeatOnce, Forms: [][]Arg{{}}, Options: rateOptions(false), DocsFrom: "ratelimit"},
	one("opencommands", "Command and monitoring access", Arg{Name: "command", Type: TEnum, Optional: true, Repeat: true,
		Values: []string{"activity", "authdata", "clients", "manual", "ntpdata", "rtcdata", "selectdata", "serverstats", "smoothing",
			"sourcename", "sources", "sourcestats", "tracking"}}),

	// --- Real-time clock (RTC) ---
	one("hwclockfile", "Real-time clock (RTC)", pathArg("file", false, "/etc/adjtime")),
	one("rtcautotrim", "Real-time clock (RTC)", floatArg("threshold", "s")),
	one("rtcdevice", "Real-time clock (RTC)", pathArg("device", false, "/dev/rtc", "/dev/rtc*")),
	one("rtcfile", "Real-time clock (RTC)", pathArg("file", false, pathsStateFile...)),
	flagDirective("rtconutc", "Real-time clock (RTC)"),
	flagDirective("rtcsync", "Real-time clock (RTC)"),

	// --- Logging ---
	{Name: "log", Group: "Logging", Repeat: RepeatFlags, Forms: [][]Arg{{}}, Options: []OptionSpec{
		flag("rawmeasurements"), flag("measurements"), flag("statistics"), flag("selection"), flag("tracking"),
		flag("rtc"), flag("refclocks"), flag("tempcomp"),
	}},
	one("logbanner", "Logging", intArg("entries", 0, intMax, "")),
	one("logchange", "Logging", floatArg("threshold", "s")),
	one("logdir", "Logging", pathArg("directory", true, "/var/log/chrony")),
	one("mailonchange", "Logging", Arg{Name: "email", Type: TEmail}, floatArg("threshold", "s")),

	// --- Miscellaneous ---
	{Name: "confdir", Group: "Miscellaneous", Repeat: RepeatAdd, Forms: [][]Arg{{
		{Name: "directory", Type: TPath, Dir: true, Repeat: true, Paths: []string{"/etc/chrony", "/etc/chrony/**"}}}}},
	{Name: "sourcedir", Group: "Miscellaneous", Repeat: RepeatAdd, Forms: [][]Arg{{
		{Name: "directory", Type: TPath, Dir: true, Repeat: true, Paths: []string{"/etc/chrony", "/etc/chrony/**", "/run/chrony-dhcp", "/var/run/chrony-dhcp"}}}}},
	{Name: "include", Group: "Miscellaneous", Repeat: RepeatAdd, Forms: [][]Arg{{
		{Name: "pattern", Type: TPath, Glob: true, Paths: pathsEtcChrony, Placeholder: "/etc/chrony/site/*.conf"}}}},
	{Name: "hwtimestamp", Group: "Miscellaneous", Repeat: RepeatAdd, Forms: [][]Arg{{
		{Name: "interface", Type: TInterface, Note: "\"*\" enables every interface that supports it."}}}, Options: []OptionSpec{
		opt("minpoll", ref(intArg("poll", -32, 32, "log2 s"))),
		opt("maxpoll", ref(intArg("poll", -32, 32, "log2 s"))),
		opt("minsamples", ref(intArg("samples", 0, intMax, ""))),
		opt("maxsamples", ref(intArg("samples", 0, intMax, ""))),
		opt("precision", ref(floatArg("precision", "s"))),
		opt("txcomp", ref(floatArg("compensation", "s"))),
		opt("rxcomp", ref(floatArg("compensation", "s"))),
		flag("nocrossts"),
		opt("rxfilter", ref(Arg{Name: "filter", Type: TEnum, Values: []string{"all", "ntp", "ptp", "none"}})),
	}},
	one("hwtstimeout", "Miscellaneous", floatArg("timeout", "s")),
	one("keyfile", "Miscellaneous", pathArg("file", false, "/etc/chrony/*.keys")),
	flagDirective("lock_all", "Miscellaneous"),
	one("pidfile", "Miscellaneous", Arg{Name: "file", Type: TPath, Paths: []string{"/run/chrony/*.pid", "/var/run/chrony/*.pid"},
		Note: "systemd finds chronyd by its PID file, so it can be moved but not turned off (\"/\")."}),
	one("ptpport", "Miscellaneous", Arg{Name: "port", Type: TPort}),
	one("ptpdomain", "Miscellaneous", intArg("domain", 0, 255, "")),
	one("sched_priority", "Miscellaneous", intArg("priority", 0, 100, "")),
	one("user", "Miscellaneous", Arg{Name: "user", Type: TEnum, Values: []string{"_chrony"},
		Note: "chronyd drops root for Ubuntu's _chrony user; its files and AppArmor profile are made for it."}),

	// Old names chronyd still reads.
	{Name: "ntscachedir", Group: "Time sources", Repeat: RepeatOnce, Alias: "ntsdumpdir", Forms: [][]Arg{{pathArg("directory", true, pathsState...)}}},
	{Name: "dumponexit", Group: "Miscellaneous", Repeat: RepeatOnce, Forms: [][]Arg{{}}, Obsolete: "chronyd ignores it: it always saves its measurements on exit when dumpdir is set."},
}

// obsoleteWarned are directives chronyd 4.8 reads but no longer supports
// (it logs a warning and ignores them).
var obsoleteWarned = map[string]bool{"commandkey": true, "generatecommandkey": true, "linux_freq_scale": true, "linux_hz": true}

var byName = func() map[string]*Directive {
	m := map[string]*Directive{}
	for i := range directives {
		m[directives[i].Name] = &directives[i]
	}
	return m
}()

// Directives returns the table (do not modify it).
func Directives() []Directive { return directives }

// Lookup returns a directive (case-insensitive, as chronyd reads them).
func Lookup(name string) (*Directive, bool) {
	d, ok := byName[lower(name)]
	return d, ok
}

func lower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// Option returns the directive's option of that name.
func (d *Directive) Option(name string) (*OptionSpec, bool) {
	for i := range d.Options {
		if d.Options[i].Name == lower(name) {
			return &d.Options[i], true
		}
	}
	return nil, false
}

// Driver returns the refclock driver of that name.
func (d *Directive) Driver(name string) (*Driver, bool) {
	for i := range d.Drivers {
		if d.Drivers[i].Name == name {
			return &d.Drivers[i], true
		}
	}
	return nil, false
}
