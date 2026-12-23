/*
 * The EasyCore cluster diagram's model: the cluster view (schema
 * easycore.cluster/v1, as the packet core publishes it in GET /ha/cluster
 * and in its link manifests) turned into what the diagram draws, for every
 * product's HA page alike.
 *
 * SHARED FILE: byte-identical in EasyOpen5GS, EasyIMS and EasyDNS
 * (web/src/lib/cluster.ts), with ClusterDiagram.tsx and the tests listed in
 * cluster.shared.json. Change it in the core first, copy it to the other two
 * and update the hashes there (clustershared.test.ts fails on any drift).
 * Nothing here may depend on one product: the only per-product input is
 * which node the page is served from (ClusterHere).
 */

export type ClusterKind = "core" | "ims" | "epdg" | "dns";
export type ClusterTone = "ok" | "warn" | "err" | "info" | "neutral";

/** The model's version. */
export const CLUSTER_SCHEMA = "easycore.cluster/v1";

/** Every pair kind, in the model's order (and the diagram's, left to right). */
export const CLUSTER_KINDS: ClusterKind[] = ["core", "ims", "epdg", "dns"];

export interface ClusterAddress {
  address: string;
  purpose: string;
  holder?: string;
}

export interface ClusterHealth {
  link_up?: boolean | null;
  heartbeat_up?: boolean | null;
  replication_ok?: boolean | null;
  replication_lag_seconds?: number | null;
  last_pulse?: string | null;
}

export interface ClusterNode {
  id: string;
  hostname?: string;
  management?: string;
  transit?: string;
  loopback?: string;
  link?: string;
  ns_name?: string;
  role: string;
  answering?: boolean | null;
  version?: string;
  last_heard?: string | null;
  detail?: string;
}

export interface ClusterPair {
  kind: string;
  product: string;
  name?: string;
  state: string;
  paired: boolean;
  active?: string;
  degraded: boolean;
  reason?: string;
  floating?: ClusterAddress[] | null;
  nodes?: ClusterNode[] | null;
  health?: ClusterHealth | null;
  source: string;
  at?: string | null;
}

export interface ClusterModel {
  schema: string;
  at: string;
  reporter: string;
  pairs?: ClusterPair[] | null;
}

/** ClusterHere is the node this page is served from: its pair's kind and the node (a or b). */
export interface ClusterHere {
  kind: ClusterKind;
  node: string;
}

/** The pair titles, as the diagram heads each column. */
export const CLUSTER_TITLES: Record<ClusterKind, string> = { core: "Packet Core", ims: "EasyIMS", epdg: "ePDG", dns: "EasyDNS" };

/** The products' names when the model gives none. */
export const CLUSTER_PRODUCTS: Record<ClusterKind, string> = { core: "EasyOpen5GS", ims: "EasyIMS", epdg: "EasyCore-ePDG", dns: "EasyDNS" };

/** The node's own /32 row label: the core and EasyIMS peer over BGP from it; EasyDNS serves its name server on it. */
const LOOPBACK_LABEL: Record<ClusterKind, string> = { core: "BGP /32", ims: "BGP /32", epdg: "Loopback", dns: "NS /32" };

/** Purpose words of the floating addresses. */
export const PURPOSE_WORDS: Record<string, string> = {
  "core-nf": "Core NF",
  ims: "IMS",
  epdg: "SWu",
  aaa: "AAA",
  "epdg-service": "ePDG",
  "dns-auth": "Authoritative",
  "dns-recursive": "Recursive",
};

/** Where an entry was read from, in words. */
export const SOURCE_WORDS: Record<string, string> = {
  local: "Its Own HA Controller",
  link: "The Link Heartbeat",
  owner: "The EasyDNS API",
  poll: "Each Node's Role",
  none: "Nothing to Read",
};

/** The pair states in words and tones. */
export const STATE_VIEW: Record<string, { word: string; tone: ClusterTone }> = {
  ok: { word: "OK", tone: "ok" },
  degraded: { word: "Degraded", tone: "warn" },
  down: { word: "Down", tone: "err" },
  unknown: { word: "Unknown", tone: "neutral" },
  absent: { word: "Not Set Up", tone: "neutral" },
};

/** Two-column pills show at most this many floating addresses; single-column ones three. */
export const PILLS_TWO_COL = 6;
export const PILLS_ONE_COL = 3;

export const capFirst = (s: string) => (s ? s[0].toUpperCase() + s.slice(1) : s);
export const nodeTitle = (id: string) => `Node ${id.toUpperCase()}`;

/** ageWords is how long ago an instant was: "Now", "4 s Ago", "3 Min Ago", "2 h Ago"; "" when unknown. */
export function ageWords(iso: string | null | undefined, nowMs: number): string {
  if (!iso) return "";
  const t = Date.parse(iso);
  if (Number.isNaN(t) || t <= 0) return "";
  const s = Math.max(0, Math.round((nowMs - t) / 1000));
  if (s < 2) return "Now";
  if (s < 120) return `${s} s Ago`;
  if (s < 7200) return `${Math.round(s / 60)} Min Ago`;
  if (s < 172800) return `${Math.round(s / 3600)} h Ago`;
  return `${Math.round(s / 86400)} Days Ago`;
}

/** durationWords: "0.4 s", "12 s", "3 Min". */
export function durationWords(sec: number): string {
  if (sec < 10) return `${Math.round(sec * 10) / 10} s`;
  if (sec < 120) return `${Math.round(sec)} s`;
  return `${Math.round(sec / 60)} Min`;
}

/** roleView: a node's role as the diagram writes and colours it. */
export function roleView(role: string, answering?: boolean | null): { word: string; tone: ClusterTone | "standby" } {
  if (answering === false) return { word: "Down", tone: "err" };
  switch (role) {
    case "active":
      return { word: "Active", tone: "ok" };
    case "standby":
      return { word: "Standby", tone: "standby" };
    case "single":
      return { word: "Single", tone: "ok" };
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

export interface ClusterRow {
  k: string;
  v: string;
  mono: boolean;
  tone?: ClusterTone;
}

export interface ClusterPill {
  address: string;
  purpose: string;
}

export interface ClusterNodeView {
  id: "a" | "b";
  title: string;
  /** The host name (mono), or what is known instead. */
  subtitle: string;
  subtitleMono: boolean;
  role: string;
  roleWord: string;
  roleTone: ClusterTone | "standby";
  /** The node is not known (the pair is unknown or not set up, or the node is missing): drawn grey. */
  greyed: boolean;
  /** There is no such node: a single node's empty B slot. */
  empty: boolean;
  rows: ClusterRow[];
  /** The node holds the pair's floating addresses (and announces them). */
  holds: boolean;
  pills: ClusterPill[];
  pillsMore: number;
  /** What the pill area says when the node holds none. */
  pillNote: string;
  pillTone: ClusterTone;
  floatCount: number;
  here: boolean;
  /** The node's path to the transit: up, down (it does not answer) or not known. */
  attach: "up" | "down" | "unknown";
}

export interface ClusterLineView {
  key: "link" | "heartbeat" | "replication";
  title: string;
  detail: string;
  tone: ClusterTone;
  dashed: boolean;
  /** The replication's arrow: down (A to B), up (B to A), none. */
  arrow: "down" | "up" | "";
  /** Changes on every new heartbeat: the line glows once per change. */
  pulseKey: string;
}

export interface ClusterPairView {
  kind: ClusterKind;
  title: string;
  product: string;
  name: string;
  state: string;
  stateWord: string;
  stateTone: ClusterTone;
  reason: string;
  /** "Read: The Link Heartbeat, 4 s Ago". */
  source: string;
  greyed: boolean;
  active: string;
  holder: string;
  paired: boolean;
  /** Floating pills: two per row (one purpose) or one per row with the purpose. */
  twoCol: boolean;
  nodes: [ClusterNodeView, ClusterNodeView];
  lines: ClusterLineView[];
}

export interface ClusterLinkView {
  key: "bgp" | "epdg" | "dns";
  from: ClusterKind;
  to: ClusterKind;
  title: string;
  lines: string[];
  tone: ClusterTone;
  dashed: boolean;
  /** Both ends serve: the link is drawn as working. */
  up: boolean;
  /** BGP: each core node's bundle, with its role (for the stripe) and whether it carries the live session. */
  bundles: { node: string; role: string; up: boolean; live: boolean }[];
  pulseKey: string;
}

export interface ClusterView {
  pairs: ClusterPairView[];
  links: ClusterLinkView[];
  reporter: string;
  at: string;
  /** "Cluster View: From Core Node B, 3 s Ago". */
  footer: string;
  /** The transit's title: L3 when any node has a transit address. */
  transit: string;
  /** The whole picture in words, for screen readers. */
  summary: string;
  here: ClusterHere | null;
}

const isKind = (k: string): k is ClusterKind => (CLUSTER_KINDS as string[]).includes(k);
const serving = (p: ClusterPairView) => p.state === "ok" || p.state === "degraded";

/** unknownPair is the entry of a kind the model does not carry. */
function unknownPair(kind: ClusterKind, reason: string): ClusterPair {
  return { kind, product: CLUSTER_PRODUCTS[kind], state: "unknown", paired: false, degraded: false, reason, floating: [], nodes: [], source: "none" };
}

/** pairsOf is the model's four pairs, in order, one per kind: a kind it lacks is unknown. */
export function pairsOf(m: ClusterModel | null | undefined): ClusterPair[] {
  const got = new Map<string, ClusterPair>();
  for (const p of m?.pairs ?? []) if (p && isKind(p.kind) && !got.has(p.kind)) got.set(p.kind, p);
  const why = !m ? "the cluster view is not available" : m.schema && m.schema !== CLUSTER_SCHEMA ? `the cluster view is in an unknown schema (${m.schema})` : "the cluster view does not carry this pair";
  return CLUSTER_KINDS.map((k) => got.get(k) ?? unknownPair(k, why));
}

function lineOf(key: "link" | "heartbeat", title: string, up: boolean | null | undefined, pulse: string, known: boolean): ClusterLineView {
  if (!known) return { key, title, detail: "Not Known", tone: "neutral", dashed: true, arrow: "", pulseKey: "" };
  if (up == null) return { key, title, detail: "Not Reported", tone: "neutral", dashed: true, arrow: "", pulseKey: "" };
  return up ? { key, title, detail: "Up", tone: "ok", dashed: false, arrow: "", pulseKey: pulse } : { key, title, detail: key === "heartbeat" ? "Lost" : "Down", tone: "err", dashed: true, arrow: "", pulseKey: "" };
}

/**
 * pairLines are the lines between a pair's two nodes: the pair link (ha0),
 * the heartbeat and, where the pair has databases to copy or reports it,
 * the replication from the active node. A single node has no pair link.
 */
export function pairLines(p: ClusterPair, kind: ClusterKind, known: boolean): ClusterLineView[] {
  if (known && !p.paired) return [{ key: "link", title: "ha0 Link", detail: "Single Node", tone: "neutral", dashed: true, arrow: "", pulseKey: "" }];
  const h = p.health ?? null;
  const pulse = h?.last_pulse ?? "";
  const out = [lineOf("link", "ha0 Link", h?.link_up, pulse, known), lineOf("heartbeat", "Heartbeat", h?.heartbeat_up, pulse, known)];
  const reported = h != null && (h.replication_ok != null || h.replication_lag_seconds != null);
  if (reported || kind === "core" || kind === "ims") {
    const from = p.active === "a" || p.active === "b" ? p.active : "";
    let l: ClusterLineView;
    if (!known) l = { key: "replication", title: "Replication", detail: "Not Known", tone: "neutral", dashed: true, arrow: "", pulseKey: "" };
    else if (!reported) l = { key: "replication", title: "Replication", detail: "Not Reported", tone: "neutral", dashed: true, arrow: "", pulseKey: "" };
    else {
      const lag = h?.replication_lag_seconds;
      const dir = from === "a" ? "A -> B" : from === "b" ? "A <- B" : "No Active Node";
      const ok = h?.replication_ok;
      const state = ok === false ? (lag != null && lag > 0 ? `${durationWords(lag)} Behind` : "Not Following") : ok == null ? "Not Reported" : lag != null && lag >= 1 ? `${durationWords(lag)} Apart` : "In Step";
      const tone: ClusterTone = ok === false || !from ? "err" : ok ? "ok" : "neutral";
      l = { key: "replication", title: "Replication", detail: from ? `${dir}, ${state}` : dir, tone, dashed: tone !== "ok", arrow: tone === "ok" ? (from === "a" ? "down" : "up") : "", pulseKey: tone === "ok" ? pulse : "" };
    }
    out.push(l);
  }
  return out;
}

function nodeView(kind: ClusterKind, p: ClusterPair, id: "a" | "b", pairKnown: boolean, holder: string, twoCol: boolean, here: ClusterHere | null): ClusterNodeView {
  const n = (p.nodes ?? []).find((x) => x.id === id);
  const floats = (p.floating ?? []).filter((f) => (f.holder || holder) === id);
  const all = p.floating ?? [];
  const isHere = !!here && here.kind === kind && (here.node || "a") === id;
  const max = twoCol ? PILLS_TWO_COL : PILLS_ONE_COL;
  const base: ClusterNodeView = {
    id,
    title: nodeTitle(id),
    subtitle: "",
    subtitleMono: false,
    role: n?.role ?? "unknown",
    roleWord: "Unknown",
    roleTone: "neutral",
    greyed: true,
    empty: false,
    rows: [],
    holds: false,
    pills: [],
    pillsMore: 0,
    pillNote: "Unknown",
    pillTone: "neutral",
    floatCount: 0,
    here: isHere,
    attach: "unknown",
  };
  const rowsFor = (x: ClusterNode | undefined): ClusterRow[] => {
    const r: ClusterRow[] = [
      { k: "MGMT", v: x?.management || "—", mono: !!x?.management },
      { k: "Transit", v: x?.transit || "—", mono: !!x?.transit },
      { k: LOOPBACK_LABEL[kind], v: x?.loopback || "—", mono: !!x?.loopback },
      { k: "ha0 Link", v: x?.link || "—", mono: !!x?.link },
    ];
    if (kind === "dns") r.push({ k: "NS Name", v: x?.ns_name || "—", mono: !!x?.ns_name });
    r.push({ k: "Version", v: x?.version || "—", mono: !!x?.version });
    if (x?.detail) r.push({ k: "Detail", v: capFirst(x.detail), mono: false, tone: "err" });
    return r;
  };
  if (!n) {
    // No such node: a single node's B slot, or a pair whose nodes are not known.
    const single = pairKnown && !p.paired && (p.nodes ?? []).length > 0;
    return {
      ...base,
      empty: single,
      subtitle: single ? "No Standby: Single Node" : p.state === "absent" ? "Not Part of This Stack" : "Not Known",
      rows: rowsFor(undefined),
      pillNote: single ? "None: No Pair" : "Unknown",
    };
  }
  const rv = roleView(n.role || "unknown", n.answering);
  const holds = pairKnown && holder === id && all.length > 0;
  return {
    ...base,
    subtitle: n.hostname || "Host Name Not Known",
    subtitleMono: !!n.hostname,
    role: n.role || "unknown",
    roleWord: rv.word,
    roleTone: rv.tone,
    greyed: !pairKnown || (rv.tone === "neutral" && !n.hostname && !n.management),
    rows: rowsFor(n),
    holds,
    pills: holds ? floats.slice(0, max).map((f) => ({ address: f.address, purpose: PURPOSE_WORDS[f.purpose] ?? capFirst(f.purpose) })) : [],
    pillsMore: holds ? Math.max(0, floats.length - max) : 0,
    floatCount: holds ? floats.length : 0,
    pillNote: !pairKnown ? "Unknown" : all.length === 0 ? "None" : holder && holder !== id ? `None: ${nodeTitle(holder)} Holds Them` : "None: No Node Holds Them",
    pillTone: !pairKnown || all.length === 0 || (holder && holder !== id) ? "neutral" : "warn",
    attach: n.answering === false ? "down" : pairKnown ? "up" : "unknown",
  };
}

/** pairView is one pair as the diagram draws it: always both nodes, A and B. */
export function pairView(p: ClusterPair, nowMs: number, here: ClusterHere | null): ClusterPairView {
  const kind = isKind(p.kind) ? p.kind : "core";
  const st = STATE_VIEW[p.state] ?? STATE_VIEW.unknown;
  const known = p.state !== "unknown" && p.state !== "absent";
  const active = p.active === "a" || p.active === "b" ? p.active : "";
  const holder = (p.floating ?? []).find((f) => f.holder === "a" || f.holder === "b")?.holder ?? active;
  const purposes = new Set((p.floating ?? []).map((f) => f.purpose));
  const twoCol = purposes.size <= 1 && (p.floating ?? []).length > 2;
  const age = ageWords(p.at, nowMs);
  const src = SOURCE_WORDS[p.source] ?? capFirst(p.source || "none");
  return {
    kind,
    title: CLUSTER_TITLES[kind],
    product: p.product || CLUSTER_PRODUCTS[kind],
    name: p.name ?? "",
    state: p.state,
    stateWord: st.word,
    stateTone: st.tone,
    reason: p.reason ? capFirst(p.reason) : "",
    source: `Read: ${src}${age && p.source !== "none" ? `, ${age}` : ""}`,
    greyed: !known,
    active,
    holder,
    paired: p.paired,
    twoCol,
    nodes: [nodeView(kind, p, "a", known, holder, twoCol, here), nodeView(kind, p, "b", known, holder, twoCol, here)],
    lines: pairLines(p, kind, known),
  };
}

/**
 * links are the pairs' links to each other, all from the packet core: the
 * BGP sessions with EasyIMS (each core node peers with each EasyIMS node,
 * loopback to loopback), the ePDG's S2b and SWx, and the core's ownership
 * of EasyDNS (its API) with the zone feed EasyDNS reads (GET /link/dns).
 * The cluster view carries no per-session state: a link is drawn working
 * when both of its pairs serve.
 */
export function clusterLinks(pairs: ClusterPairView[]): ClusterLinkView[] {
  const by = Object.fromEntries(pairs.map((p) => [p.kind, p])) as Record<ClusterKind, ClusterPairView>;
  const core = by.core;
  const tone = (other: ClusterPairView): { tone: ClusterTone; dashed: boolean; up: boolean } => {
    if (other.state === "down" || core.state === "down") return { tone: "err", dashed: true, up: false };
    if (serving(other) && serving(core)) return { tone: "ok", dashed: false, up: true };
    return { tone: "neutral", dashed: true, up: false };
  };
  const ims = by.ims;
  const bt = tone(ims);
  const imsActive = ims.active ? `EasyIMS ${ims.active.toUpperCase()}` : "";
  // A single core has one bundle; a pair whose nodes are not known still draws both.
  const bundles = core.nodes
    .filter((n) => !n.empty)
    .map((n) => {
      const up = bt.up && !n.greyed && n.attach !== "down";
      return { node: n.id, role: n.role, up, live: up && (n.role === "active" || n.role === "single") && !!ims.active };
    });
  const live = bundles.find((b) => b.live);
  const bgp: ClusterLinkView = {
    key: "bgp",
    from: "core",
    to: "ims",
    title: ims.state === "absent" ? "BGP: No EasyIMS Linked" : "BGP: Packet Core To EasyIMS",
    lines:
      ims.state === "absent"
        ? ["Link EasyIMS To Announce the UE Pools"]
        : [ims.paired && core.paired ? "Sessions: 4, Loopback To Loopback" : "Sessions: Loopback To Loopback", live ? `Live: ${nodeTitle(live.node)} To ${imsActive}` : bt.up ? "Live: No Active Pair of Nodes" : `State: ${bt.tone === "err" ? "Down" : "Not Known"}`],
    ...bt,
    bundles,
    pulseKey: "",
  };
  const ep = by.epdg;
  const et = tone(ep);
  const epdg: ClusterLinkView = {
    key: "epdg",
    from: "core",
    to: "epdg",
    title: ep.state === "absent" ? "ePDG: Not Set Up" : "ePDG: S2b and SWx To the Core",
    lines: ep.state === "absent" ? ["Wi-Fi Calling Needs an ePDG"] : ["S2b: GTP To the SMF and UPF", `SWx: AAA To the HSS${et.up ? "" : et.tone === "err" ? " (Down)" : " (Not Known)"}`],
    ...et,
    bundles: [],
    pulseKey: "",
  };
  const dn = by.dns;
  const dt = tone(dn);
  const dns: ClusterLinkView = {
    key: "dns",
    from: "core",
    to: "dns",
    title: dn.state === "absent" ? "EasyDNS: Not Set Up" : "EasyDNS: Owned and Fed by the Core",
    lines: dn.state === "absent" ? ["The Core Serves Its Own Names"] : ["Owner: The Core Drives Its API", `Feed: Zones From GET /link/dns${dt.up ? "" : dt.tone === "err" ? " (Down)" : " (Not Known)"}`],
    ...dt,
    bundles: [],
    pulseKey: "",
  };
  return [bgp, epdg, dns];
}

/** clusterView is the whole diagram's model: the four pairs, their links and the words around them. */
export function clusterView(m: ClusterModel | null | undefined, nowMs: number, here?: ClusterHere | null): ClusterView {
  const h = here ?? null;
  const raw = pairsOf(m);
  const pairs = raw.map((p) => pairView(p, nowMs, h));
  // Each pair's pulse key: its own last pulse, else when it was read.
  raw.forEach((p, i) => {
    for (const l of pairs[i].lines) if (l.pulseKey === "" && l.tone === "ok") l.pulseKey = p.at ?? "";
  });
  const links = clusterLinks(pairs);
  for (const l of links) {
    const p = raw.find((x) => x.kind === l.to);
    l.pulseKey = l.up ? (p?.health?.last_pulse ?? p?.at ?? "") : "";
  }
  const reporter = m?.reporter === "a" || m?.reporter === "b" ? m.reporter : "";
  const age = ageWords(m?.at, nowMs);
  const fromCore = raw[0].source !== "none";
  const footer = !m
    ? "Cluster View: Not Available"
    : fromCore
      ? `Cluster View: From ${reporter ? `Core ${nodeTitle(reporter)}` : "the Packet Core"}${age ? `, ${age}` : ""}`
      : `Cluster View: This Node Only${age ? `, ${age}` : ""}`;
  const l3 = raw.some((p) => (p.nodes ?? []).some((n) => !!n.transit));
  const summary = `The EasyCore cluster: ${pairs
    .map((p) => `${p.title} ${p.stateWord}${p.reason ? ` (${p.reason})` : ""}: ${p.nodes.map((n) => `${n.title} ${n.empty ? "none" : n.roleWord}${n.holds ? " holding the floating addresses" : ""}${n.here ? " (this host)" : ""}`).join(", ")}`)
    .join("; ")}. ${links.map((l) => `${l.title}: ${l.up ? "working" : l.tone === "err" ? "down" : "not known"}`).join("; ")}.`;
  return { pairs, links, reporter, at: m?.at ?? "", footer, transit: l3 ? "L3 Transit - OSPF" : "Service Network", summary, here: h };
}
