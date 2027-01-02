// Ownership by EasyManager (GET /owner): the words and logic the shell's
// "Managed by" note, the banner on owned pages, the Owner page and the
// read-only fence share. Pure, so owner.test.ts can check them against the
// API schema.
import type { Schemas } from "./api";

export type OwnerStatus = Schemas["OwnerStatus"];
export type OwnerRecord = Schemas["OwnerRecord"];
export type OwnerCodeInfo = Schemas["OwnerCodeInfo"];
export type OwnerNewCode = Schemas["OwnerNewCode"];
export type CodeState = OwnerCodeInfo["state"];

/** The areas only EasyManager changes while it owns the core (internal/owner). */
export const OWNED_AREAS = ["core", "network", "ha", "links", "dns", "backup", "config", "system"] as const;
export type OwnedArea = (typeof OWNED_AREAS)[number];

export const OWNED_AREA_TERMS: Record<OwnedArea, { label: string; help: string }> = {
  core: { label: "Core Plan", help: "The core plan and site, the deployment and the SUCI keys." },
  network: { label: "Network", help: "Host networking and routing." },
  ha: { label: "High Availability", help: "Forming, switching over and dissolving the HA pair (not maintenance mode)." },
  links: { label: "EasyIMS Link", help: "Pairing codes, link settings and the approval of link changes." },
  dns: { label: "DNS And EasyDNS", help: "EasyDNS ownership, the handover and the core's DNS." },
  backup: { label: "Backups", help: "Backup settings, schedules, targets and the restore." },
  config: { label: "Product Configuration", help: "Every configuration page: components, chrony, secrets and rollbacks." },
  system: { label: "Host Settings", help: "Host settings, time, TLS certificates and log shipping." },
};

/** The page each area lives on: the first prefix that matches the path wins. */
const ROUTE_AREAS: [string, OwnedArea][] = [
  ["/core", "core"],
  ["/suci", "core"],
  ["/network", "network"],
  ["/ha", "ha"],
  ["/ims", "links"],
  ["/dns", "dns"],
  ["/config", "config"],
  ["/ran", "config"],
  ["/dnn", "config"],
  ["/secrets", "config"],
  ["/system", "system"],
];

/** areaOfPath is the owned area a page belongs to (undefined: not owned). */
export function areaOfPath(path: string): OwnedArea | undefined {
  for (const [prefix, area] of ROUTE_AREAS) {
    if (path === prefix || path.startsWith(prefix + "/")) return area;
  }
  return undefined;
}

export const CODE_STATE_TONES: Record<CodeState, { label: string; tone: "info" | "warn" | "err" | "ok"; help: string }> = {
  waiting: { label: "Waiting", tone: "info", help: "The code is open: paste it into EasyManager. It works once, for an hour." },
  contacted: { label: "Contacted", tone: "info", help: "EasyManager proved the code and may claim the core now." },
  expired: { label: "Expired", tone: "warn", help: "The code is older than an hour and no longer works. Make a new one." },
  burnt: { label: "Burnt", tone: "err", help: "Five wrong attempts burnt the code. Make a new one." },
  used: { label: "Used", tone: "ok", help: "EasyManager claimed the core with this code; it works no more." },
};

/** managedBy is the shell's note ("" when no EasyManager owns the core). */
export function managedBy(st: OwnerStatus | undefined): string {
  return st?.owned && st.owner ? `Managed by EasyManager ${st.owner.name}` : "";
}

/** managerURL is where Open EasyManager goes: the record's URL, else its first node. */
export function managerURL(st: OwnerStatus | undefined): string {
  const o = st?.owner;
  return o ? o.url || o.nodes?.[0]?.url || "" : "";
}

/** ownedNote is why the controls of a page are off ("" when they are not):
 * the core is owned, the page is in an owned area and the session is not the owner's. */
export function ownedNote(st: OwnerStatus | undefined, path: string, viaOwner: boolean): string {
  const area = areaOfPath(path);
  if (!st?.owned || !st.owner || !area || viaOwner) return "";
  return `Managed by EasyManager ${st.owner.name}: change ${OWNED_AREA_TERMS[area].label.toLowerCase()} there.`;
}

/** codeTimeLeft words the time left on a code ("" once it no longer works). */
export function codeTimeLeft(c: Pick<OwnerCodeInfo, "state" | "expires_at">, now: number): string {
  if (c.state !== "waiting" && c.state !== "contacted") return "";
  const s = Math.floor((Date.parse(c.expires_at) - now) / 1000);
  if (s <= 0) return "Expired";
  const m = Math.floor(s / 60);
  return m > 0 ? `${m} Min Left` : `${s} S Left`;
}

/** The controls the read-only fence leaves alone: tabs and disclosure toggles only read. */
export const FENCE_KEEPS = '[role="tab"], [aria-expanded], [data-owned-allow]';
