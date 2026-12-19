// Pure helpers for the High availability page and the standby page: how the
// two nodes' status reads, so it is tested without a browser.

/** The status fields the helpers read (the API's HAStatus). */
export interface HAHealth {
  ok: boolean;
  failing?: string[];
  detail?: string;
}
export interface HAOSPF {
  full: boolean;
  peer_stubs_gone: boolean;
}
export interface HAPosition {
  mariadb: string;
  mongo: string;
}
export interface HAStatusLike {
  node: string;
  role: string;
  term: number;
  maintenance: boolean;
  updated: string;
  ospf: HAOSPF;
  health: HAHealth;
  position: HAPosition;
  peer: {
    node: string;
    role: string;
    term: number;
    management: string;
    seen_link: string;
    seen_mgmt: string;
    bad_mac: boolean;
    position: HAPosition;
    ospf: HAOSPF;
    health: HAHealth;
    vm_state?: string;
  };
  last_transition: { from: string; to: string; at: string; reason: string };
}

/** About how long the standby needs to take over after a switchover. */
export const SWITCHOVER_SECONDS = 15;

export type Tone = "ok" | "warn" | "err" | "neutral" | "info";

/** The Go zero time: a field the controller never set. */
const isZeroTime = (ts?: string | null): boolean => !ts || new Date(ts).getFullYear() < 1971 || isNaN(new Date(ts).getTime());

/** ageSeconds is how long ago ts was (null when never). */
export function ageSeconds(ts: string | undefined | null, nowMs: number): number | null {
  if (isZeroTime(ts)) return null;
  return Math.max(0, Math.round((nowMs - new Date(ts as string).getTime()) / 1000));
}

/** ageText reads an age: "never", "2 s ago", "3 min ago", "2 h ago". */
export function ageText(ts: string | undefined | null, nowMs: number): string {
  const s = ageSeconds(ts, nowMs);
  if (s === null) return "never";
  if (s < 60) return `${s} s ago`;
  if (s < 3600) return `${Math.floor(s / 60)} min ago`;
  if (s < 86400) return `${Math.floor(s / 3600)} h ago`;
  return `${Math.floor(s / 86400)} d ago`;
}

/** heartbeatTone: a path is fine within 3 s, late within 10 s, otherwise down. */
export function heartbeatTone(ts: string | undefined | null, nowMs: number): Tone {
  const s = ageSeconds(ts, nowMs);
  if (s === null || s > 10) return "err";
  return s > 3 ? "warn" : "ok";
}

/** roleView words a role and picks its colour. */
export function roleView(role: string): { word: string; tone: Tone } {
  switch (role) {
    case "active":
      return { word: "Active", tone: "ok" };
    case "standby":
      return { word: "Standby", tone: "info" };
    case "promoting":
      return { word: "Promoting", tone: "warn" };
    case "demoting":
      return { word: "Demoting", tone: "warn" };
    case "fault":
      return { word: "Fault", tone: "err" };
    default:
      return { word: "Unknown", tone: "neutral" };
  }
}

/** healthText: "healthy", or what is failing. */
export function healthText(h: HAHealth): string {
  if (h.ok) return "healthy";
  const failing = (h.failing ?? []).join(", ");
  return [failing && `failing: ${failing}`, h.detail].filter(Boolean).join(" · ") || "not healthy";
}

/** positionText shows a replication position on one line. */
export function positionText(p: HAPosition, nowMs: number): string {
  const parts = [p.mariadb && `MariaDB ${p.mariadb}`];
  const m = ageSeconds(p.mongo, nowMs);
  if (m !== null) parts.push(`MongoDB optime ${new Date(p.mongo).toISOString().replace("T", " ").replace(/\.\d+Z$/, "Z")}`);
  return parts.filter(Boolean).join(" · ") || "—";
}

/**
 * replicationText compares this node's and the peer's positions: how far the
 * peer's MongoDB optime is behind, and whether the MariaDB positions match.
 */
export function replicationText(self: HAPosition, peer: HAPosition): string {
  const out: string[] = [];
  if (self.mariadb && peer.mariadb) out.push(self.mariadb === peer.mariadb ? "MariaDB in step" : "MariaDB positions differ");
  if (!isZeroTime(self.mongo) && !isZeroTime(peer.mongo)) {
    const lag = Math.abs(Math.round((new Date(self.mongo).getTime() - new Date(peer.mongo).getTime()) / 1000));
    out.push(lag === 0 ? "MongoDB in step" : `MongoDB ${lag} s apart`);
  }
  return out.join(" · ") || "no position yet";
}

/** switchoverBlock is why Switch over is disabled (null: allowed). The controller decides in the end. */
export function switchoverBlock(s: HAStatusLike): string | null {
  if (s.role !== "active") return "Switch over from the active node.";
  if (s.maintenance) return "Maintenance mode is on: turn it off first.";
  if (s.peer.role !== "standby") return "The other node is not a standby.";
  if (!s.peer.health.ok) return "The standby is not healthy.";
  return null;
}

/** switchoverWarning is the confirmation text. */
export function switchoverWarning(seconds: number = SWITCHOVER_SECONDS): string {
  return `Every UE re-attaches; the standby takes over in about ${seconds} s.`;
}

/** transitionText: "standby → active, 3 min ago: reason". */
export function transitionText(t: HAStatusLike["last_transition"], nowMs: number): string {
  if (isZeroTime(t.at)) return "none since this node started";
  const what = t.from && t.to ? `${t.from} → ${t.to}` : t.to || t.from;
  return `${what}, ${ageText(t.at, nowMs)}${t.reason ? `: ${t.reason}` : ""}`;
}

/**
 * standbyAddress is the link to the active node's web UI: the peer's
 * management address on the port this page is served from (empty port: the
 * HTTPS default).
 */
export function standbyAddress(peer: string, port: string): string {
  if (!peer) return "";
  return `https://${peer}${port && port !== "443" ? `:${port}` : ""}/`;
}
