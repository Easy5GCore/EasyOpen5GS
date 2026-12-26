// Package agentapi defines the protocol between easyopen5gs-api (unprivileged)
// and easyopen5gs-agent (root, allow-listed operations), and a client for it.
//
// The transport is HTTP/1.1 over a Unix socket. The agent checks the peer's
// credentials (SO_PEERCRED) on every connection.
package agentapi

import "time"

// FileReadRequest reads one file.
type FileReadRequest struct {
	Path string `json:"path"`
}

// FileInfo describes a file on disk.
type FileInfo struct {
	Path    string    `json:"path"`
	Exists  bool      `json:"exists"`
	Content string    `json:"content,omitempty"`
	SHA256  string    `json:"sha256,omitempty"`
	Mode    uint32    `json:"mode,omitempty"`
	Owner   string    `json:"owner,omitempty"`
	Group   string    `json:"group,omitempty"`
	Size    int64     `json:"size,omitempty"`
	ModTime time.Time `json:"mod_time,omitzero"`
}

// FileStatRequest returns metadata and hashes (no content) for paths.
type FileStatRequest struct {
	Paths []string `json:"paths"`
}

// FileStatResponse lists file metadata.
type FileStatResponse struct {
	Files []FileInfo `json:"files"`
}

// FileListRequest lists regular files below a directory (recursively).
type FileListRequest struct {
	Dir      string `json:"dir"`
	MaxFiles int    `json:"max_files,omitempty"`
}

// FileListResponse lists files found.
type FileListResponse struct {
	Files []FileInfo `json:"files"`
}

// FileWrite is one file to write.
type FileWrite struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	// Delete removes the file instead of writing it.
	Delete bool `json:"delete,omitempty"`
	// Mode, Owner, Group: zero values keep the existing file's attributes
	// (or 0644 root:root for new files).
	Mode  uint32 `json:"mode,omitempty"`
	Owner string `json:"owner,omitempty"`
	Group string `json:"group,omitempty"`
	// ExpectSHA256, if set, must match the current content ("" with
	// ExpectAbsent for a new file). It protects against overwriting
	// concurrent external edits.
	ExpectSHA256 string `json:"expect_sha256,omitempty"`
	ExpectAbsent bool   `json:"expect_absent,omitempty"`
}

// FileWriteBatchRequest writes several files atomically as a group: either
// all are replaced or none are.
type FileWriteBatchRequest struct {
	Files []FileWrite `json:"files"`
	// Secrets maps placeholder names to values substituted at write time.
	// Placeholders look like «secret:NAME».
	Secrets map[string]string `json:"secrets,omitempty"`
}

// FileWriteBatchResponse returns the resulting file hashes.
type FileWriteBatchResponse struct {
	Files []FileInfo `json:"files"`
}

// ValidateRequest runs an allow-listed native validator against a staged
// copy of a component's files with draft overlays applied.
type ValidateRequest struct {
	// Validator is one of: yaml, chrony, nft, systemd-analyze.
	Validator string `json:"validator"`
	// Root is the component's config directory (copied into the stage).
	Root string `json:"root"`
	// Entry is the main file relative to Root (e.g. "amf.yaml").
	Entry string `json:"entry"`
	// Overlay maps paths relative to Root to draft content.
	Overlay map[string]string `json:"overlay,omitempty"`
	// Remove lists paths relative to Root the change deletes: they are left
	// out of the staged copy.
	Remove []string `json:"remove,omitempty"`
	// Args are validator-specific extra arguments (validated per validator).
	Args []string `json:"args,omitempty"`
	// Secrets are substituted into the staged copy, like FileWriteBatchRequest.
	Secrets map[string]string `json:"secrets,omitempty"`
}

// ValidateResponse reports the validator's outcome.
type ValidateResponse struct {
	OK       bool          `json:"ok"`
	Command  string        `json:"command"`
	Output   string        `json:"output"`
	ExitCode int           `json:"exit_code"`
	Duration time.Duration `json:"duration"`
	Issues   []Issue       `json:"issues,omitempty"`
}

// Issue is a validator finding mapped to a file and line.
type Issue struct {
	File     string `json:"file"`
	Line     int    `json:"line,omitempty"`
	Column   int    `json:"column,omitempty"`
	Severity string `json:"severity"` // error | warning
	Message  string `json:"message"`
}

// UnitsRequest names units.
type UnitsRequest struct {
	Units []string `json:"units"`
}

// UnitStatus is a systemd unit's state.
type UnitStatus struct {
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	LoadState     string    `json:"load_state"`
	ActiveState   string    `json:"active_state"`
	SubState      string    `json:"sub_state"`
	UnitFileState string    `json:"unit_file_state"`
	MainPID       uint32    `json:"main_pid"`
	ActiveSince   time.Time `json:"active_since,omitzero"`
	NRestarts     uint32    `json:"n_restarts"`
	MemoryCurrent uint64    `json:"memory_current"`
	// CPUUsageNSec is the CPU time the unit used since it started, in
	// nanoseconds (0 when systemd doesn't account for it).
	CPUUsageNSec uint64 `json:"cpu_usage_nsec,omitempty"`
	FragmentPath string `json:"fragment_path"`
	CanReload    bool   `json:"can_reload"`
	// ReplacedModules are modules the service's main process runs an
	// outdated copy of until it restarts: files under EasyOpen5GS's own build
	// directory (OwnBuildDir) replaced or removed since it loaded them. File
	// names only, sorted.
	ReplacedModules []string `json:"replaced_modules,omitempty"`
}

// OwnBuildDir holds what EasyOpen5GS builds or installs on the host itself
// (nothing yet: Open5GS comes from its packages).
const OwnBuildDir = "/usr/lib/easyopen5gs/"

// UnitsResponse lists unit states.
type UnitsResponse struct {
	Units []UnitStatus `json:"units"`
}

// UnitActionRequest controls a unit.
type UnitActionRequest struct {
	Unit   string `json:"unit"`
	Action string `json:"action"` // start | stop | restart | reload | enable | disable
}

// UnitActionResponse reports the job result from systemd.
type UnitActionResponse struct {
	Unit   string     `json:"unit"`
	Action string     `json:"action"`
	Result string     `json:"result"` // done | failed | timeout | ...
	Status UnitStatus `json:"status"`
	// NoOp is set when the unit was already in the state the action asks
	// for (a start of a running unit, a stop of a stopped one, an enable
	// of an enabled one): systemd reported done, but nothing changed.
	NoOp bool `json:"no_op,omitempty"`
}

// JournalEntry is one log line (already redacted by the agent).
type JournalEntry struct {
	TS       time.Time `json:"ts"`
	Unit     string    `json:"unit"`
	Priority int       `json:"priority"`
	PID      string    `json:"pid,omitempty"`
	Message  string    `json:"message"`
	Cursor   string    `json:"cursor,omitempty"`
}

// HostInfo is basic host information.
type HostInfo struct {
	Hostname      string  `json:"hostname"`
	OS            string  `json:"os"`
	Kernel        string  `json:"kernel"`
	UptimeSeconds float64 `json:"uptime_seconds"`
	Load1         float64 `json:"load1"`
	Load5         float64 `json:"load5"`
	Load15        float64 `json:"load15"`
	MemTotal      uint64  `json:"mem_total"`
	MemAvailable  uint64  `json:"mem_available"`
	CPUs          int     `json:"cpus"`
	AgentVersion  string  `json:"agent_version"`
	// Interfaces are the host's network interfaces and their addresses.
	Interfaces []HostInterface `json:"interfaces"`
	// Disks are the file systems holding /, /var/lib and /var/log (each
	// file system once).
	Disks []HostDisk `json:"disks"`
}

// HostDisk is a mounted file system's size.
type HostDisk struct {
	Mount string `json:"mount"`
	Total uint64 `json:"total"`
	Free  uint64 `json:"free" doc:"Bytes available to unprivileged writers"`
}

// Listener is a socket a unit's processes listen on (TCP), are bound to
// (UDP) or hold as an SCTP endpoint.
type Listener struct {
	Proto string `json:"proto" enum:"tcp,udp,sctp"`
	Addr  string `json:"addr"`
	Port  uint16 `json:"port"`
}

// UnitListeners is the sockets of one unit.
type UnitListeners struct {
	Unit      string     `json:"unit"`
	Listeners []Listener `json:"listeners"`
}

// ListenersResponse is the answer of POST /v1/listeners.
type ListenersResponse struct {
	Units []UnitListeners `json:"units"`
}

// HostInterface is a network interface.
type HostInterface struct {
	Name      string   `json:"name"`
	Up        bool     `json:"up"`
	Loopback  bool     `json:"loopback"`
	MAC       string   `json:"mac,omitempty"`
	MTU       int      `json:"mtu"`
	Addresses []string `json:"addresses"` // CIDR notation
}

// Error is the agent's error body.
type Error struct {
	Error string `json:"error"`
	Code  string `json:"code,omitempty"` // forbidden | not_found | conflict | invalid | failed
}

// Prerequisite is one installed-software check.
type Prerequisite struct {
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	Detail    string `json:"detail,omitempty"`
	// Group is set for optional parts: "epc" (4G only), "5gc" (5G only),
	// "l3" (L3 networking only).
	Group string `json:"group,omitempty" required:"false"`
}

// Crash is a crash of one of the services EasyOpen5GS runs, from
// systemd-coredump's journal entry.
type Crash struct {
	Unit   string    `json:"unit"`
	At     time.Time `json:"at"`
	Signal string    `json:"signal,omitempty" required:"false"`
	Exe    string    `json:"exe,omitempty" required:"false"`
	PID    int       `json:"pid,omitempty" required:"false"`
	// Stored is true when the core file was kept (within the size caps).
	Stored bool `json:"stored"`
	// Cause is read from the core file's siginfo (NT_SIGINFO); empty when
	// the core was not kept or could not be read.
	Cause string `json:"cause,omitempty" required:"false" enum:"fault,signal,self" doc:"Why it crashed, from the core file's siginfo: fault (the kernel raised the signal: a bad memory access or similar, a real fault), signal (another process sent it, e.g. kill), self (the process sent it to itself: abort or an assertion). Absent when the core file was not kept or could not be read"`
	// SenderPID and SenderUser name the process that sent the signal
	// (Cause signal).
	SenderPID  int    `json:"sender_pid,omitempty" required:"false" doc:"PID of the process that sent the signal (cause signal)"`
	SenderUser string `json:"sender_user,omitempty" required:"false" doc:"User the sending process ran as (cause signal)"`
}

// Crash causes (Crash.Cause).
const (
	CrashFault  = "fault"
	CrashSignal = "signal"
	CrashSelf   = "self"
)

// Prerequisite groups: software needed only by part of the product.
const (
	// PrereqEPC marks what only a 4G (EPC) core needs.
	PrereqEPC = "epc"
	// Prereq5GC marks what only a 5G core needs.
	Prereq5GC = "5gc"
	// PrereqL3 marks what only L3 (OSPF) networking needs.
	PrereqL3 = "l3"
)

// NetAddr is one address on a link.
type NetAddr struct {
	CIDR    string `json:"cidr"`
	Family  int    `json:"family"`  // 4 or 6
	Scope   string `json:"scope"`   // global, link, host
	Dynamic bool   `json:"dynamic"` // from DHCP or SLAAC (has a lifetime)
}

// NetStats are a link's counters.
type NetStats struct {
	RxBytes   uint64 `json:"rx_bytes"`
	TxBytes   uint64 `json:"tx_bytes"`
	RxPackets uint64 `json:"rx_packets"`
	TxPackets uint64 `json:"tx_packets"`
	RxErrors  uint64 `json:"rx_errors"`
	TxErrors  uint64 `json:"tx_errors"`
	RxDropped uint64 `json:"rx_dropped"`
	TxDropped uint64 `json:"tx_dropped"`
}

// NetLink is a live link.
type NetLink struct {
	Index     int       `json:"index"`
	Name      string    `json:"name"`
	Kind      string    `json:"kind"` // netlink type: device, dummy, vlan, bridge, bond, veth, ...
	MAC       string    `json:"mac"`
	PermMAC   string    `json:"perm_mac"`
	MTU       int       `json:"mtu"`
	Up        bool      `json:"up"`         // administratively up
	OperState string    `json:"oper_state"` // kernel operstate
	Master    string    `json:"master"`
	Parent    string    `json:"parent"`
	VLANID    int       `json:"vlan_id"`
	Speed     int       `json:"speed_mbps"`
	Setup     string    `json:"setup"` // networkd setup state: configured, unmanaged, failed, ...
	Addresses []NetAddr `json:"addresses"`
	Stats     NetStats  `json:"stats"`
}

// NetRoute is a live route.
type NetRoute struct {
	Destination string `json:"destination"`
	Gateway     string `json:"gateway"`
	Interface   string `json:"interface"`
	Source      string `json:"source"`
	Metric      int    `json:"metric"`
	Table       int    `json:"table"`
	Protocol    string `json:"protocol"`
	Scope       string `json:"scope"`
	Family      int    `json:"family"`
}

// NetState is the host's live network state.
type NetState struct {
	Links  []NetLink  `json:"links"`
	Routes []NetRoute `json:"routes"`
	// Netplan is `netplan get all` output while netplan is still in charge.
	Netplan      string   `json:"netplan"`
	NetplanFiles []string `json:"netplan_files"`
	// Owned is true once EasyOpen5GS has taken over the network configuration.
	Owned bool `json:"owned"`
	// ManagedFiles are the 05-easyopen5gs-* files present now.
	ManagedFiles []NetFile `json:"managed_files"`
	Pending      *NetTx    `json:"pending,omitempty"`
	// Firewall is the EasyOpen5GS ruleset file's content ("" if none).
	Firewall       string        `json:"firewall"`
	FirewallActive bool          `json:"firewall_active"`
	OtherFirewalls []string      `json:"other_firewalls"`
	Listeners      []NetListener `json:"listeners"`
	// Routing is FRR's state (ADR-0023).
	Routing NetRoutingState `json:"routing"`
}

// NetListener is a listening socket.
type NetListener struct {
	Proto   string `json:"proto"`
	Address string `json:"address"`
	Port    int    `json:"port"`
	Process string `json:"process"`
}

// NetFile is one networkd file, by base name.
type NetFile struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// NetApplyRequest applies a network change with automatic rollback.
type NetApplyRequest struct {
	Files       []NetFile `json:"files"`       // the complete new set of 05-easyopen5gs-* files
	Delete      []string  `json:"delete"`      // virtual links to delete first
	Reconfigure []string  `json:"reconfigure"` // links to reconfigure
	Takeover    bool      `json:"takeover"`    // move netplan aside on commit
	TimeoutSec  int       `json:"timeout_sec"` // rollback deadline
	Meta        string    `json:"meta"`        // opaque, kept with the transaction (the model)
	Summary     string    `json:"summary"`
	// Firewall is the new nftables ruleset: nil leaves it alone, "" removes it.
	Firewall *string `json:"firewall,omitempty"`
	// Routing is the new FRR configuration: nil leaves FRR alone.
	Routing *NetRouting `json:"routing,omitempty"`
	// ListenFollow moves the API's listen address in the same transaction:
	// the agent writes http.listen and the listener state, and puts both back
	// when the change is reverted.
	ListenFollow *ListenFollow `json:"listen_follow,omitempty"`
}

// ListenFollow is a change of the address the API listens on.
type ListenFollow struct {
	// From and To are host:port.
	From string `json:"from"`
	To   string `json:"to"`
}

// NetTx is a network transaction.
type NetTx struct {
	ID       string    `json:"id"`
	Status   string    `json:"status"` // pending, committed, rolled_back, failed
	Reason   string    `json:"reason,omitempty"`
	Summary  string    `json:"summary"`
	Takeover bool      `json:"takeover"`
	Created  time.Time `json:"created"`
	Deadline time.Time `json:"deadline"`
	Finished time.Time `json:"finished,omitzero"`
	Meta     string    `json:"meta,omitempty"`
	// Links are link states right after apply; Errors are networkd journal errors since apply.
	Links  []NetLink `json:"links,omitempty"`
	Errors []string  `json:"errors,omitempty"`
	// Routing is what happened to FRR: "started", "reloaded", "restarted
	// daemons", "stopped" or "" (untouched).
	Routing string `json:"routing,omitempty"`
	// RoutingResidual are lines frr-reload.py still wanted to change after
	// the apply (from the Advanced snippet only; anything else rolls back).
	RoutingResidual []string `json:"routing_residual,omitempty"`
	// ListenFollow is the API address change this transaction carries: the
	// confirm must arrive on To.
	ListenFollow *ListenFollow `json:"listen_follow,omitempty"`
}

// TimeState is the host's clock: chrony's state, EasyOpen5GS's chrony files,
// timezone and hostname.
type TimeState struct {
	Hostname           string        `json:"hostname"`
	Timezone           string        `json:"timezone"`
	Synchronized       bool          `json:"synchronized"`
	ChronyActive       bool          `json:"chrony_active"`
	UbuntuPools        bool          `json:"ubuntu_pools" doc:"Ubuntu's NTS pool file is in use"`
	EasyOpen5GSSources string        `json:"easyopen5gs_sources"`
	EasyOpen5GSConf    string        `json:"easyopen5gs_conf"`
	Tracking           *TimeTracking `json:"tracking,omitempty"`
	Sources            []TimeSource  `json:"sources"`
	// Now is the host's clock when the state was read.
	Now time.Time `json:"now,omitzero" required:"false" doc:"The host's clock when this was read (UTC)"`
}

// TimeTracking is chronyc tracking.
type TimeTracking struct {
	RefID          string    `json:"ref_id"`
	Reference      string    `json:"reference"`
	Stratum        int       `json:"stratum"`
	RefTime        time.Time `json:"ref_time,omitzero"`
	Offset         float64   `json:"offset" doc:"Seconds the system clock is off (positive: fast)"`
	RMSOffset      float64   `json:"rms_offset"`
	Frequency      float64   `json:"frequency" doc:"ppm"`
	Skew           float64   `json:"skew" doc:"ppm"`
	RootDelay      float64   `json:"root_delay"`
	RootDispersion float64   `json:"root_dispersion"`
	UpdateInterval float64   `json:"update_interval"`
	Leap           string    `json:"leap"`
}

// TimeSource is one chronyc sources line.
type TimeSource struct {
	Name    string  `json:"name"`
	Address string  `json:"address"`
	Mode    string  `json:"mode"`  // ^ server, = peer, # local clock
	State   string  `json:"state"` // * selected, + combined, - not combined, ? unusable, x falseticker, ~ too variable
	Stratum int     `json:"stratum"`
	Poll    int     `json:"poll"`
	Reach   string  `json:"reach"`
	LastRx  int64   `json:"last_rx"`
	Offset  float64 `json:"offset"`
	Error   float64 `json:"error"`
	NTS     bool    `json:"nts"`
}

// TimeApplyRequest replaces EasyOpen5GS's chrony files.
type TimeApplyRequest struct {
	Sources     string `json:"sources"` // sources.d/easyopen5gs.sources
	Conf        string `json:"conf"`    // conf.d/easyopen5gs.conf
	UbuntuPools bool   `json:"ubuntu_pools"`
}

// TimeSetRequest sets the host's clock by hand (for a host without a
// usable time source).
type TimeSetRequest struct {
	// Unix is the new time, in seconds since 1970-01-01 UTC.
	Unix int64 `json:"unix"`
}

// HostSettingsRequest changes the timezone and/or hostname.
type HostSettingsRequest struct {
	Timezone string `json:"timezone,omitempty"`
	Hostname string `json:"hostname,omitempty"`
}

// DiameterCertRequest asks for an NF's freeDiameter certificate to name its
// Diameter Identity.
type DiameterCertRequest struct {
	NF       string `json:"nf"`
	Identity string `json:"identity"`
}

// DiameterCertResponse says whether the certificate was kept or issued.
type DiameterCertResponse struct {
	NF       string `json:"nf"`
	Identity string `json:"identity"`
	Result   string `json:"result"` // kept | issued
}

// ChronyStatus is chronyd's live state for the chrony page: tracking and
// sources (as TimeState has them), the sources' statistics, the clients
// that ask this host for the time, and the server's counters.
type ChronyStatus struct {
	Active      bool               `json:"active"`
	Tracking    *TimeTracking      `json:"tracking,omitempty"`
	Sources     []TimeSource       `json:"sources"`
	SourceStats []ChronySourceStat `json:"sourcestats"`
	Clients     []ChronyClient     `json:"clients"`
	ServerStats *ChronyServerStats `json:"serverstats,omitempty"`
	// Now is the host's clock when this was read.
	Now time.Time `json:"now"`
}

// ChronySourceStat is one chronyc sourcestats line.
type ChronySourceStat struct {
	Address   string  `json:"address"`
	Samples   int     `json:"samples" doc:"NP: sample points kept"`
	Runs      int     `json:"runs" doc:"NR: runs of residuals with the same sign"`
	Span      float64 `json:"span" doc:"Seconds between the oldest and newest sample"`
	Frequency float64 `json:"frequency" doc:"ppm"`
	FreqSkew  float64 `json:"freq_skew" doc:"ppm"`
	Offset    float64 `json:"offset" doc:"Seconds"`
	StdDev    float64 `json:"std_dev" doc:"Seconds"`
}

// ChronyClient is one chronyc clients line: a host that asked this host
// for the time (NTP), sent commands, or made NTS-KE connections.
type ChronyClient struct {
	Address string `json:"address"`
	NTP     uint64 `json:"ntp" doc:"NTP requests received"`
	Dropped uint64 `json:"dropped" doc:"NTP requests dropped by the rate limit"`
	// Interval is log2 of the average seconds between requests (nil: not
	// known yet).
	Interval *int `json:"interval,omitempty"`
	// LastNTP is seconds since the last NTP request (nil: none).
	LastNTP *int64 `json:"last_ntp,omitempty"`
	NTSKE   uint64 `json:"nts_ke" doc:"NTS-KE connections accepted"`
	Cmd     uint64 `json:"cmd" doc:"Command packets received"`
}

// ChronyServerStats is chronyc serverstats.
type ChronyServerStats struct {
	NTPReceived       uint64 `json:"ntp_received"`
	NTPDropped        uint64 `json:"ntp_dropped"`
	CmdReceived       uint64 `json:"cmd_received"`
	CmdDropped        uint64 `json:"cmd_dropped"`
	LogRecordsDropped uint64 `json:"log_records_dropped"`
	NTSKEAccepted     uint64 `json:"nts_ke_accepted"`
	NTSKEDropped      uint64 `json:"nts_ke_dropped"`
	AuthNTP           uint64 `json:"auth_ntp"`
	InterleavedNTP    uint64 `json:"interleaved_ntp"`
}

// NTSCert is an NTS server certificate EasyOpen5GS installed for chronyd
// (NTSDir/<name>.crt with its key <name>.key).
type NTSCert struct {
	Name      string    `json:"name"`
	CertPath  string    `json:"cert_path"`
	KeyPath   string    `json:"key_path"`
	Subject   string    `json:"subject"`
	Issuer    string    `json:"issuer"`
	DNSNames  []string  `json:"dns_names"`
	IPs       []string  `json:"ips"`
	NotBefore time.Time `json:"not_before"`
	NotAfter  time.Time `json:"not_after"`
	// KeyOK: the key is there and matches the certificate.
	KeyOK bool `json:"key_ok"`
}

// NTSCertRequest installs an NTS server certificate (PEM chain) and its
// key (PEM) under a name.
type NTSCertRequest struct {
	Name string `json:"name"`
	Cert string `json:"cert"`
	Key  string `json:"key"`
}
