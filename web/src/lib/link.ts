// The core's links (EasyIMS, EasyDNS) as the core's administrator sees
// them: words, tones and explanations for the link's states, impact classes,
// scopes and policy, plus the small calculations the IMS & voice page needs
// (pairing countdown, heartbeat age, the peer's checks). Pure functions;
// tested in link.test.ts.
import type { Schemas } from "./api.ts";

export type LinkView = Schemas["LinkView"];
export type LinkState = LinkView["state"];
export type PeerKind = LinkView["peer_kind"];
export type LinkImpact = Schemas["LinkPlan"]["impact"];
export type LinkChangeSummary = Schemas["LinkChangeSummary"];
export type LinkCheck = Schemas["LinkCheck"];
export type Tone = "neutral" | "ok" | "warn" | "err" | "info" | "accent";

/** How the IMS card shows each link state (design §7.3). */
export const linkStates: Record<
  LinkState,
  { word: string; tone: Tone; explain: string }
> = {
  unlinked: {
    word: "not linked",
    tone: "neutral",
    explain:
      "No EasyIMS manages this core's IMS settings. You set them by hand on the Settings tab, or pair with EasyIMS so it sets them for you.",
  },
  pairing: {
    word: "waiting for EasyIMS",
    tone: "info",
    explain:
      "A pairing link is open. Paste it on EasyIMS's Packet core page before it expires. Nothing changes on this core until EasyIMS sends its settings and they are applied.",
  },
  linked: {
    word: "linked",
    tone: "ok",
    explain:
      "EasyIMS reports every minute (the heartbeat) and its IMS settings are applied here. EasyIMS manages the IMS settings; this core's other settings stay yours.",
  },
  subscribers_only: {
    word: "linked · subscribers only",
    tone: "info",
    explain:
      "EasyIMS reads this core's subscribers (and copies SIM keys when the pairing link allowed it). The IMS settings stay yours until EasyIMS starts managing them.",
  },
  out_of_step: {
    word: "out of step",
    tone: "warn",
    explain:
      "One side changed and the other side's half is not applied yet: a change is running, waits for approval, or failed. Review the pending changes below.",
  },
  unreachable: {
    word: "not heard from",
    tone: "warn",
    explain:
      "EasyIMS has not sent a heartbeat for 3 minutes or more. Nothing is undone: the core keeps the settings in force. Check EasyIMS and the network path between the two.",
  },
  overridden: {
    word: "taken over locally",
    tone: "warn",
    explain:
      "This core's administrator manages the IMS settings by hand; the link is paused and EasyIMS's changes are refused (link.overridden) until you give the settings back.",
  },
};

export function linkStateInfo(state?: string) {
  return linkStates[(state ?? "unlinked") as LinkState] ?? linkStates.unlinked;
}

/** Impact classes (design §6.2): what applying a change does to traffic. */
export const impacts: Record<
  LinkImpact,
  { word: string; tone: Tone; explain: string }
> = {
  none: {
    word: "no impact",
    tone: "neutral",
    explain: "Nothing restarts: the change only records the settings.",
  },
  hitless: {
    word: "hitless",
    tone: "ok",
    explain:
      "Reloads only (BIND, FRR's routes, the firewall): no data session or call is affected.",
  },
  brief: {
    word: "brief",
    tone: "info",
    explain:
      "Restarts policy or service-framework functions (PCRF, PCF, SCP, NRF, BSF): policy sessions reset and calls in progress may lose their dedicated bearer until the next re-INVITE. No phone detaches.",
  },
  disruptive: {
    word: "disruptive",
    tone: "err",
    explain:
      "Restarts a function every session depends on (SMF, UPF, SGW, MME, AMF, HSS, UDM, UDR, AUSF) or FRR: every data session on the core drops, or attaches fail while it runs. Phones reconnect within seconds to minutes.",
  },
};

export function impactInfo(impact?: string) {
  return impacts[(impact ?? "none") as LinkImpact] ?? impacts.none;
}

/** Change statuses (GET /link/changes). */
export const changeStatuses: Record<
  LinkChangeSummary["status"],
  { word: string; tone: Tone; explain: string }
> = {
  pending_approval: {
    word: "waits for you",
    tone: "warn",
    explain:
      "The change waits for this core's administrator: approve it to apply it, or reject it. It expires after 24 hours.",
  },
  running: {
    word: "running",
    tone: "info",
    explain: "The deployment job is applying the change now.",
  },
  succeeded: {
    word: "applied",
    tone: "ok",
    explain: "The change was applied and recorded in the core's History.",
  },
  failed: {
    word: "failed",
    tone: "err",
    explain:
      "The deployment failed; the core kept or restored the settings in force. Open the job for the cause.",
  },
  rolled_back: {
    word: "rolled back",
    tone: "warn",
    explain:
      "The deployment was rolled back (a failed step or an unconfirmed network change).",
  },
  partial: {
    word: "partial",
    tone: "warn",
    explain:
      "Some steps were applied and some were not; open the job for which.",
  },
  rejected: {
    word: "rejected",
    tone: "neutral",
    explain:
      "This core's administrator rejected the change; EasyIMS sees that on its next sync.",
  },
  expired: {
    word: "expired",
    tone: "neutral",
    explain:
      "The core changed since the plan, or nobody approved it within 24 hours; EasyIMS plans again on its next sync.",
  },
};

export function changeStatusInfo(status?: string) {
  return (
    changeStatuses[(status ?? "expired") as LinkChangeSummary["status"]] ??
    changeStatuses.expired
  );
}

export const changeKinds: Record<LinkChangeSummary["kind"], string> = {
  apply: "Apply EasyIMS's settings",
  remove: "Remove the IMS settings (unlink)",
  restart_mobility: "Restart the MME and AMF",
};

/** The scopes a pairing link can grant on top of link.peer (design §5.1). */
export const linkScopes: {
  id: string;
  title: string;
  explain: string;
  default: boolean;
}[] = [
  {
    id: "subscribers.read",
    title: "Read subscribers",
    explain:
      "EasyIMS lists this core's subscribers (IMSI, MSISDN, data networks, a digest that changes with the subscriber; never keys) to import them into its HSS, and names the UE behind a SIP source address.",
    default: true,
  },
  {
    id: "subscribers.keys",
    title: "Copy SIM keys",
    explain:
      "EasyIMS reads Ki and OPc (at most 100 per call, every read audited on both sides) so its HSS can authenticate IMS registrations with the same SIM credentials. Off unless you need it.",
    default: false,
  },
  {
    id: "subscribers.ims_access",
    title: "Give subscribers IMS access",
    explain:
      "EasyIMS adds the ims and xcap sessions (data networks) to subscribers it provisions for voice.",
    default: true,
  },
  {
    id: "core.restart_mobility",
    title: "Restart the MME and AMF",
    explain:
      "After it changes subscribers' data networks, EasyIMS may restart the MME and AMF so phones pick the change up. It always asks its own user first; the restart is disruptive.",
    default: true,
  },
];

/** The EasyDNS link's grant: always given, nothing to choose. */
export const dnsScopes: { id: string; title: string; explain: string }[] = [
  {
    id: "dns.read",
    title: "Read the DNS manifest",
    explain:
      "EasyDNS reads GET /link/dns: the zones this core's BIND serves with every record, its SOA and the plan field behind it, BIND's listen addresses and recursion clients, the UE DNS servers, the IMS delegations and the addresses this core asks from. Never keys, secrets or subscribers.",
  },
];

export const scopeTitle = (id: string) =>
  id === "link.peer"
    ? "Link API"
    : (linkScopes.find((s) => s.id === id)?.title ??
      dnsScopes.find((s) => s.id === id)?.title ??
      id);

/** The two kinds of peer a core pairs with: one link of each at a time. */
export const peerKinds: Record<PeerKind, { title: string; explain: string }> = {
  easyims: {
    title: "EasyIMS",
    explain:
      "The IMS appliance: it manages this core's IMS settings and reads subscribers for voice.",
  },
  easydns: {
    title: "EasyDNS",
    explain:
      "The DNS appliance: it reads this core's DNS manifest (zones, records, DNS clients) and serves them centrally. It changes nothing on this core.",
  },
};

/** How the EasyDNS card shows its link's states (it has no IMS settings). */
const dnsLinkStates: Partial<
  Record<LinkState, { word: string; tone: Tone; explain: string }>
> = {
  unlinked: {
    word: "not linked",
    tone: "neutral",
    explain:
      "No EasyDNS reads this core's DNS. This core's own BIND serves its zones as always; pair with EasyDNS to serve them centrally.",
  },
  pairing: {
    word: "waiting for EasyDNS",
    tone: "info",
    explain:
      "A pairing link is open. Paste it on EasyDNS (add this core as a source) before it expires. Nothing changes on this core.",
  },
  linked: {
    word: "linked",
    tone: "ok",
    explain:
      "EasyDNS reports every minute (the heartbeat) and follows this core's DNS manifest: each deployment that changes a zone, record or DNS client reaches it within seconds.",
  },
  unreachable: {
    word: "not heard from",
    tone: "warn",
    explain:
      "EasyDNS has not sent a heartbeat for 3 minutes or more. Nothing changes here; check EasyDNS and the network path between the two.",
  },
};

/** linkStateInfo for a peer kind: EasyDNS has its own words. */
export function peerStateInfo(kind: PeerKind | undefined, state?: string) {
  if (kind !== "easydns") return linkStateInfo(state);
  return (
    dnsLinkStates[(state ?? "unlinked") as LinkState] ?? {
      ...linkStateInfo(state),
      explain: dnsLinkStates.linked!.explain,
    }
  );
}

/** The policy's auto_apply choices. */
export const autoApplyOptions: {
  value: Schemas["LinkPolicy"]["auto_apply"];
  title: string;
  explain: string;
}[] = [
  {
    value: "none",
    title: "Nothing",
    explain: "Every change waits for a person on EasyIMS to accept it.",
  },
  {
    value: "hitless",
    title: "Hitless changes",
    explain:
      "EasyIMS applies reload-only changes on its own (DNS, BGP routes, firewall).",
  },
  {
    value: "brief",
    title: "Hitless and brief changes",
    explain:
      "Also policy restarts (PCRF, PCF, SCP): calls keep going, a dedicated bearer may be re-established.",
  },
];

/** remaining is the "mm:ss" left until t ("expired" when past). */
export function remaining(
  t: string | null | undefined,
  now = Date.now(),
): { text: string; seconds: number; expired: boolean } {
  const end = t ? new Date(t).getTime() : NaN;
  if (isNaN(end)) return { text: "—", seconds: 0, expired: true };
  const s = Math.floor((end - now) / 1000);
  if (s <= 0) return { text: "expired", seconds: 0, expired: true };
  const m = Math.floor(s / 60);
  return {
    text: `${m}:${String(s % 60).padStart(2, "0")}`,
    seconds: s,
    expired: false,
  };
}

/** The parts of a pairing link, for the dialog's explanation. */
export function parsePairingLink(link: string): {
  host: string;
  code: string;
  pin: string;
  exp: string;
  version: string;
} | null {
  const m = /^eo5glink:\/\/([^?]+)\?(.*)$/.exec(link.trim());
  if (!m) return null;
  const q = new URLSearchParams(m[2]);
  return {
    host: m[1],
    version: q.get("v") ?? "",
    code: q.get("code") ?? "",
    pin: q.get("pin") ?? "",
    exp: q.get("exp") ?? "",
  };
}

/** heartbeat: how long ago EasyIMS reported, and whether that is late
 * (3 minutes without a heartbeat makes the link unreachable). */
export function heartbeatAge(
  sentAt: string | null | undefined,
  now = Date.now(),
): { seconds: number; late: boolean } | null {
  const t = sentAt ? new Date(sentAt).getTime() : NaN;
  if (isNaN(t)) return null;
  const seconds = Math.max(0, Math.round((now - t) / 1000));
  return { seconds, late: seconds >= 180 };
}

/** peerChecks pulls EasyIMS's own checks out of its last heartbeat's status
 * (a free-form map); anything malformed is skipped. */
export function peerChecks(
  status: Record<string, unknown> | null | undefined,
): LinkCheck[] {
  const raw = status?.checks;
  if (!Array.isArray(raw)) return [];
  const out: LinkCheck[] = [];
  for (const c of raw) {
    if (!c || typeof c !== "object") continue;
    const o = c as Record<string, unknown>;
    if (typeof o.id !== "string") continue;
    const result = ["pass", "warn", "fail", "skip"].includes(o.result as string)
      ? (o.result as LinkCheck["result"])
      : "skip";
    out.push({
      id: o.id,
      title: typeof o.title === "string" ? o.title : o.id,
      result,
      side: "ims",
      detail: typeof o.detail === "string" ? o.detail : "",
      fix: typeof o.fix === "string" ? o.fix : undefined,
    });
  }
  return out;
}

/** allChecks: the core's checks and EasyIMS's (from its heartbeat), worst
 * first, so the card leads with what needs attention. */
export function allChecks(
  core: LinkCheck[] | null | undefined,
  ims: LinkCheck[],
): LinkCheck[] {
  const rank = { fail: 0, warn: 1, pass: 2, skip: 3 } as const;
  const seen = new Set<string>();
  const out: LinkCheck[] = [];
  for (const c of [...(core ?? []), ...ims]) {
    const k = c.side + "/" + c.id;
    if (seen.has(k)) continue;
    seen.add(k);
    out.push(c);
  }
  return out.sort(
    (a, b) =>
      rank[a.result] - rank[b.result] ||
      a.side.localeCompare(b.side) ||
      a.id.localeCompare(b.id),
  );
}

export function checkTally(checks: LinkCheck[]) {
  const t = { pass: 0, warn: 0, fail: 0, skip: 0 };
  for (const c of checks) t[c.result]++;
  return t;
}

/** pendingApprovals are the changes that wait for this core's admin. */
export function pendingApprovals(
  changes: LinkChangeSummary[] | null | undefined,
): LinkChangeSummary[] {
  return (changes ?? []).filter((c) => c.status === "pending_approval");
}

/** linkIDOf is the link id in a managed_by value ("link:<id>"), else "". */
export function linkIDOf(managedBy?: string | null): string {
  return managedBy?.startsWith("link:") ? managedBy.slice(5) : "";
}

/** parseSources splits a textarea of CIDRs or addresses (one per line,
 * commas or spaces also accepted); bare IPv4 addresses become /32s.
 * Returns the cleaned list and the entries that are not addresses. */
export function parseSources(text: string): {
  sources: string[];
  bad: string[];
} {
  const sources: string[] = [];
  const bad: string[] = [];
  for (const raw of text.split(/[\s,]+/)) {
    const s = raw.trim();
    if (!s) continue;
    const m =
      /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})(?:\/(\d{1,2}))?$/.exec(s);
    if (
      m &&
      m.slice(1, 5).every((o) => Number(o) <= 255) &&
      (m[5] === undefined || Number(m[5]) <= 32)
    ) {
      const v = m[5] === undefined ? `${s}/32` : s;
      if (!sources.includes(v)) sources.push(v);
    } else if (/^[0-9a-f:]+(\/\d{1,3})?$/i.test(s) && s.includes(":")) {
      const v = s.includes("/") ? s : `${s}/128`;
      if (!sources.includes(v)) sources.push(v);
    } else {
      bad.push(s);
    }
  }
  return { sources, bad };
}

/** fieldDiff lists what differs between two values of a plan change: for
 * two objects, each differing key (nested keys joined with dots); for
 * anything else, the values themselves under "". Values are shown as JSON
 * text (strings bare, absent as "—"). */
export function fieldDiff(
  before: unknown,
  after: unknown,
  prefix = "",
): { key: string; before: string; after: string }[] {
  const show = (v: unknown) =>
    v === null || v === undefined || v === ""
      ? "—"
      : typeof v === "string"
        ? v
        : JSON.stringify(v);
  const isObj = (v: unknown): v is Record<string, unknown> =>
    !!v && typeof v === "object" && !Array.isArray(v);
  if (isObj(before) && isObj(after)) {
    const out: { key: string; before: string; after: string }[] = [];
    for (const k of [
      ...new Set([...Object.keys(before), ...Object.keys(after)]),
    ].sort()) {
      if (JSON.stringify(before[k]) === JSON.stringify(after[k])) continue;
      out.push(
        ...fieldDiff(before[k], after[k], prefix ? `${prefix}.${k}` : k),
      );
    }
    return out;
  }
  return [{ key: prefix, before: show(before), after: show(after) }];
}
