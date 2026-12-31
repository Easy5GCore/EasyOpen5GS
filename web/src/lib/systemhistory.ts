// The System page's History: its changes as the audit log records them
// (the hostname, the GUI's certificate, the backup schedule, targets and
// settings, restores). These settings have no versioned store, so the
// history reads the audit log and has no rollback.

/** A History filter: its label and the audit actions (prefixes) it covers. */
export interface AuditGroup {
  key: string;
  label: string;
  actions: string[];
}

export const systemHistoryGroups: AuditGroup[] = [
  { key: "host", label: "Host", actions: ["host.settings"] },
  {
    key: "os",
    label: "Operating system",
    actions: ["os.swap", "os.sysctl", "os.access", "os.storage.", "os.updates.", "os.job.", "os.shutdown", "os.reboot"],
  },
  { key: "tls", label: "Certificate", actions: ["tls."] },
  {
    key: "backup",
    label: "Backup & restore",
    actions: ["backup.schedule", "backup.age_key", "backup.settings", "backup.target.", "backup.restore"],
  },
  { key: "ha", label: "High availability", actions: ["ha."] },
];

/** The audit record fields the history reads. */
export interface AuditEntry {
  action: string;
  target_id?: string;
  details?: unknown;
}

type Obj = Record<string, unknown>;
const obj = (v: unknown): Obj => (v && typeof v === "object" && !Array.isArray(v) ? (v as Obj) : {});
const str = (v: unknown): string => (typeof v === "string" ? v : typeof v === "number" ? String(v) : "");
const list = (v: unknown): string[] => (Array.isArray(v) ? v.map(str).filter(Boolean) : []);
const days = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];

/** schedule says when a full backup runs, as the Schedules card sets it. */
export function schedule(full: unknown): string {
  const f = obj(full);
  if (f.enabled !== true) return "full backup off";
  const at = str(f.time) ? ` at ${str(f.time)}` : "";
  const when = f.frequency === "weekly" ? `weekly on ${days[Number(f.weekday)] ?? "?"}` : "daily";
  const n = list(f.targets).length;
  return `full backup ${when}${at}${n ? `, copied to ${n} target${n === 1 ? "" : "s"}` : ""}`;
}

/** change lists the settings that differ between two objects: "keep 5 → 6". */
function change(before: unknown, after: unknown, names: Record<string, string>): string {
  const b = obj(before);
  const a = obj(after);
  return Object.entries(names)
    .filter(([k]) => str(b[k]) !== str(a[k]))
    .map(([k, label]) => `${label} ${str(b[k]) || "—"} → ${str(a[k]) || "—"}`)
    .join(" · ");
}

/** describeSystemChange words an audit record: what was done, and to what. */
export function describeSystemChange(r: AuditEntry): { what: string; detail: string } {
  const d = obj(r.details);
  const target = str(obj(d.after).name) || str(d.name);
  switch (r.action) {
    case "host.settings":
      return {
        what: "Changed the hostname",
        detail: [str(d.hostname) && `to ${str(d.hostname)}`, str(d.timezone) && `timezone ${str(d.timezone)}`]
          .filter(Boolean)
          .join(" · "),
      };
    case "os.swap":
      return { what: "Set the swap file", detail: Number(d.size_mb) ? `${str(d.size_mb)} MiB` : "off" };
    case "os.sysctl":
      return { what: "Set kernel parameters", detail: list(d.keys).join(", ") };
    case "os.access":
      return {
        what: "Set the SSH access",
        detail: [d.enabled === false ? "SSH off" : `listens on ${str(d.listen)}`, d.password_auth === true ? "passwords allowed" : "keys only", `${str(d.break_glass_keys) || "0"} break-glass keys`].join(" · "),
      };
    case "os.storage.grow":
      return { what: "Grew the root file system", detail: "" };
    case "os.updates.apply":
      return { what: "Installed OS updates", detail: str(d.scope) };
    case "os.updates.policy":
      return { what: "Set the update policy", detail: d.security_auto === false ? "security updates not automatic" : "security updates automatic" };
    case "os.job.confirm":
      return { what: "Kept a change that waited for its confirm", detail: r.target_id ?? "" };
    case "os.job.revert":
      return { what: "Reverted a change that waited for its confirm", detail: r.target_id ?? "" };
    case "os.shutdown":
      return { what: "Shut the host down", detail: str(d.reason) };
    case "os.reboot":
      return { what: "Rebooted the host", detail: str(d.reason) };
    case "tls.issue":
      return {
        what: "Issued a certificate from the appliance CA",
        detail: [...list(d.dns_names), ...list(d.ips)].join(", "),
      };
    case "tls.upload":
      return { what: "Installed an uploaded certificate", detail: str(d.subject) };
    case "backup.schedule":
      return {
        what: "Saved the schedules and encryption",
        detail: [
          schedule(d.full),
          d.encryption_mode === "age" ? "encrypted to an age public key" : "encrypted with the stored passphrase",
          d.passphrase_changed === true ? "passphrase changed" : "",
        ]
          .filter(Boolean)
          .join(" · "),
      };
    case "backup.age_key":
      return { what: "Generated an age key pair", detail: str(d.recipient) };
    case "backup.settings":
      return {
        what: "Saved the backup settings",
        detail: change(d.before, d.after, { keep_full: "full backups to keep", upload_limit_mb: "largest upload (MB)" }),
      };
    case "backup.target.create":
      return { what: "Added a target", detail: target };
    case "backup.target.update":
      return { what: "Changed a target", detail: target };
    case "backup.target.delete":
      return { what: "Removed a target", detail: target };
    case "backup.target.test":
      return { what: "Tested a target", detail: target };
    case "backup.target.host_key":
      return { what: "Accepted a target's SSH host key", detail: target };
    case "backup.target.rotate_key":
      return { what: "Made a new SSH key for a target", detail: target };
    case "backup.restore":
      return { what: "Started a restore from a full backup", detail: "" };
    case "ha.switchover":
      return { what: "Switched the pair over", detail: str(d.reason) };
    case "ha.cluster_switchover":
      return {
        what: `Made node ${str(d.node).toUpperCase() || "?"} of the ${str(d.pair) || "?"} pair active`,
        detail: [str(d.origin) && `from ${str(d.origin)}`, str(d.user) && `by ${str(d.user)}`, str(d.reason)].filter(Boolean).join(" · "),
      };
    case "ha.cluster.epdg_key":
      return { what: d.set === true ? "Set the ePDG switchover key" : "Removed the ePDG switchover key", detail: str(d.key_id) && `key ID ${str(d.key_id)}` };
    case "ha.cluster.agw_key":
      return { what: d.set === true ? "Set the Wi-Fi gateway switchover key" : "Removed the Wi-Fi gateway switchover key", detail: str(d.key_id) && `key ID ${str(d.key_id)}` };
    case "ha.maintenance":
      return { what: d.on === true ? "Turned maintenance mode on" : "Turned maintenance mode off", detail: "" };
    default:
      return { what: r.action, detail: str(r.target_id) };
  }
}
