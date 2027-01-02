package auth

import "slices"

// Permission is a fine-grained capability checked by API operations.
type Permission string

// Permissions. Keep in sync with the UI (web/src/lib/permissions.ts).
const (
	PermSystemRead  Permission = "system.read"
	PermSystemWrite Permission = "system.write"
	// PermSystemPower reboots the host and installs or rolls back a release. Admin only.
	PermSystemPower      Permission = "system.power"
	PermUsersManage      Permission = "users.manage"
	PermAuditRead        Permission = "audit.read"
	PermServicesRead     Permission = "services.read"
	PermServicesControl  Permission = "services.control"
	PermLogsRead         Permission = "logs.read"
	PermConfigRead       Permission = "config.read"
	PermConfigWrite      Permission = "config.write"
	PermConfigAdvanced   Permission = "config.advanced"
	PermSubscribersRead  Permission = "subscribers.read"
	PermSubscribersWrite Permission = "subscribers.write"
	PermSecretsExport    Permission = "secrets.export"
	PermNetworkRead      Permission = "network.read"
	PermNetworkWrite     Permission = "network.write"
	PermJobsRead         Permission = "jobs.read"
	PermSUCIKeys         Permission = "suci.keys"
	// PermSubscribersKeys reads subscribers' SIM keys (reveal, export with
	// keys, the link's key import); split from subscribers.write.
	PermSubscribersKeys Permission = "subscribers.keys"
	// PermLinkManage pairs this core with EasyIMS and governs the link.
	PermLinkManage Permission = "link.manage"
	// PermBackupFull makes, downloads, schedules and restores full backups
	// (ADR-0032): they hold every secret, the encryption key, SUCI private
	// keys and every subscriber's K/OPc. Admin only.
	PermBackupFull Permission = "backup.full"
	// PermSpeedTestsRead views and exports the speed-test results; write
	// deletes them and sets their retention.
	PermSpeedTestsRead  Permission = "speedtests.read"
	PermSpeedTestsWrite Permission = "speedtests.write"
	// PermIPerfRead views and exports the iperf3 test results and the live
	// view; write deletes them and sets their retention.
	PermIPerfRead  Permission = "iperf.read"
	PermIPerfWrite Permission = "iperf.write"
	// PermIPerfRun starts and stops iperf3 tests from the core toward a
	// phone (admin and operator only).
	PermIPerfRun Permission = "iperf.run"
	// PermNetMonRead views the continuous network monitors and their live
	// samples; run starts and stops them (admin and operator only).
	PermNetMonRead Permission = "netmon.read"
	PermNetMonRun  Permission = "netmon.run"
	// PermHARead views the high-availability status (viewer and up);
	// PermHAWrite switches the pair over, sets maintenance mode and tests
	// fencing. Admin only.
	PermHARead  Permission = "ha.read"
	PermHAWrite Permission = "ha.write"
	// PermEasyDNSRead views the EasyDNS servers this core owns (viewer and
	// up); PermEasyDNSManage claims them with owner codes, sets their
	// network, forms their pair, switches it over and releases them. Admin
	// only.
	PermEasyDNSRead   Permission = "easydns.read"
	PermEasyDNSManage Permission = "easydns.manage"
	// PermDiagRun runs the node's diagnostic tools (ping, traceroute, dig, port checks,
	// interface and socket dumps, journal reads, a packet capture) and builds and downloads
	// the support bundle. A capture holds subscriber traffic and a bundle holds the
	// configuration, so it is admin and operator only.
	PermDiagRun Permission = "diag.run"
)

// Link scopes: held only by a link's service principal (role ims-link for
// EasyIMS, dns-link for EasyDNS), never by people. A pairing code grants a
// subset of the optional ones; link.peer is always granted.
const (
	PermLinkPeer             Permission = "link.peer"
	PermSubscribersIMSAccess Permission = "subscribers.ims_access"
	PermCoreRestartMobility  Permission = "core.restart_mobility"
	// PermDNSRead reads the core's DNS manifest (GET /link/dns): always
	// granted to an EasyDNS link, never to an EasyIMS one.
	PermDNSRead Permission = "dns.read"
)

// LinkScopes lists the link-only scopes with a description.
var LinkScopes = []struct {
	Name        Permission `json:"name"`
	Description string     `json:"description"`
}{
	{PermLinkPeer, "Call the link API (/api/v1/link/*) as the paired EasyIMS or EasyDNS"},
	{PermSubscribersIMSAccess, "Give subscribers the ims and xcap sessions with IMS QoS (POST /link/subscribers/ims-access)"},
	{PermCoreRestartMobility, "Restart the MME and AMF after subscriber APN/DNN changes (POST /link/core/restart-mobility)"},
	{PermDNSRead, "Read the core's DNS manifest: its zones, records and DNS clients (GET /link/dns), as the paired EasyDNS"},
}

// ValidLinkScope reports whether p may be granted to a link token: a link
// scope, or subscribers.read / subscribers.keys.
func ValidLinkScope(p Permission) bool {
	if p == PermSubscribersRead || p == PermSubscribersKeys {
		return true
	}
	for _, l := range LinkScopes {
		if l.Name == p {
			return true
		}
	}
	return false
}

// AllPermissions lists every permission with a description.
var AllPermissions = []struct {
	Name        Permission `json:"name"`
	Description string     `json:"description"`
}{
	{PermSystemRead, "View system status and settings"},
	{PermSystemWrite, "Change system settings"},
	{PermSystemPower, "Reboot the host and install or roll back a release (every phone drops and every radio reconnects)"},
	{PermUsersManage, "Manage users, roles and API tokens"},
	{PermAuditRead, "Read the audit log"},
	{PermServicesRead, "View service status"},
	{PermServicesControl, "Start, stop, restart and reload services"},
	{PermLogsRead, "Read service logs"},
	{PermConfigRead, "View component configuration"},
	{PermConfigWrite, "Change component settings through the GUI"},
	{PermConfigAdvanced, "Edit configuration files directly (Advanced mode)"},
	{PermSubscribersRead, "View subscribers"},
	{PermSubscribersWrite, "Create, change and delete subscribers"},
	{PermSecretsExport, "Export secret material (subscriber keys)"},
	{PermNetworkRead, "View host networking"},
	{PermNetworkWrite, "Change host networking and firewall"},
	{PermJobsRead, "View jobs and workflow progress"},
	{PermSUCIKeys, "Generate, import, retire and delete the 5G SUCI home-network keys"},
	{PermSubscribersKeys, "Read subscribers' SIM keys (K, OPc/OP): reveal, export with keys"},
	{PermLinkManage, "Pair this core with EasyIMS, approve or reject link changes, override and unlink"},
	{PermSpeedTestsRead, "View and export the speed-test results"},
	{PermSpeedTestsWrite, "Delete speed-test results and set how long they are kept"},
	{PermIPerfRead, "View and export the iperf3 test results and the live view"},
	{PermIPerfWrite, "Delete iperf3 test results and set how long they are kept"},
	{PermIPerfRun, "Start and stop iperf3 tests from the core toward a connected phone (the core sends traffic through the user plane)"},
	{PermNetMonRead, "View the continuous network monitors and their live throughput, latency, jitter and loss samples"},
	{PermNetMonRun, "Start and stop continuous network monitors from the core toward a connected phone (the core sends traffic through the user plane)"},
	{PermHARead, "View the high-availability status of the core pair"},
	{PermHAWrite, "Switch the core pair over, set maintenance mode and test fencing (every UE re-attaches on a switchover)"},
	{PermEasyDNSRead, "View the EasyDNS servers this core owns: their claim, network, pair, source and verification"},
	{PermEasyDNSManage, "Claim EasyDNS servers with their owner codes, set their network, form and switch over their pair, and release them"},
	{PermDiagRun, "Run the diagnostic tools (ping, traceroute, dig, port check, packet capture, journal reads) and build and download the support bundle (a capture holds subscriber traffic)"},
	{PermBackupFull, "Create, download, schedule and restore full backups (they hold every secret: the encryption key, SUCI private keys, subscriber keys)"},
}

// BuiltinRole describes a role created at first start.
type BuiltinRole struct {
	Name        string
	Description string
	Permissions []Permission
}

// BuiltinRoles are seeded on first start; they can't be deleted.
var BuiltinRoles = []BuiltinRole{
	{
		Name:        "admin",
		Description: "Full control, including users and Advanced mode",
		Permissions: allPerms(),
	},
	{
		Name:        "operator",
		Description: "Day-to-day operation: services, settings, subscribers, network",
		Permissions: []Permission{
			PermSystemRead, PermAuditRead, PermServicesRead, PermServicesControl, PermLogsRead,
			PermConfigRead, PermConfigWrite, PermSubscribersRead, PermSubscribersWrite,
			PermNetworkRead, PermNetworkWrite, PermJobsRead, PermSUCIKeys, PermSubscribersKeys,
			PermSpeedTestsRead, PermSpeedTestsWrite, PermIPerfRead, PermIPerfWrite, PermIPerfRun, PermHARead,
			PermEasyDNSRead, PermDiagRun,
			PermNetMonRead, PermNetMonRun,
		},
	},
	{
		Name:        "viewer",
		Description: "Read-only access",
		Permissions: []Permission{
			PermSystemRead, PermServicesRead, PermLogsRead, PermConfigRead,
			PermSubscribersRead, PermNetworkRead, PermJobsRead, PermSpeedTestsRead, PermIPerfRead, PermHARead,
			PermEasyDNSRead, PermNetMonRead,
		},
	},
}

// Built-in roles for service accounts (automation); people can hold them
// too. RoleIMSLink is the EasyIMS link's: every EasyIMS link scope, narrowed
// by the link token to the scopes granted at pairing. RoleDNSLink is the
// EasyDNS link's: link.peer and dns.read only.
const (
	RoleIMSLink = "ims-link"
	RoleDNSLink = "dns-link"
)

// LinkRoles are the roles only pairing grants.
var LinkRoles = []string{RoleIMSLink, RoleDNSLink}

func init() {
	var reads []Permission
	for _, p := range AllPermissions {
		if len(p.Name) > 5 && string(p.Name[len(p.Name)-5:]) == ".read" {
			reads = append(reads, p.Name)
		}
	}
	BuiltinRoles = append(BuiltinRoles,
		BuiltinRole{Name: "automation-readonly", Description: "Machines: read everything, change nothing (no SIM keys)", Permissions: reads},
		BuiltinRole{Name: "provisioning", Description: "Machines: create, change and delete subscribers (no SIM keys)",
			Permissions: []Permission{PermSubscribersRead, PermSubscribersWrite}},
		BuiltinRole{Name: RoleIMSLink, Description: "The EasyIMS link's service account (link scopes only)",
			Permissions: []Permission{PermLinkPeer, PermSubscribersRead, PermSubscribersKeys, PermSubscribersIMSAccess, PermCoreRestartMobility}},
		BuiltinRole{Name: RoleDNSLink, Description: "The EasyDNS link's service account (link.peer and dns.read only)",
			Permissions: []Permission{PermLinkPeer, PermDNSRead}},
	)
}

func allPerms() []Permission {
	out := make([]Permission, 0, len(AllPermissions))
	for _, p := range AllPermissions {
		out = append(out, p.Name)
	}
	return out
}

// ValidPermission reports whether p is a known permission.
func ValidPermission(p Permission) bool {
	return slices.Contains(allPerms(), p)
}
