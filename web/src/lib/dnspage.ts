// The core's DNS page: the words for what it shows. The records the core
// publishes to EasyDNS (GET /link/dns: each record's rule, each zone's
// purpose, each record's scope), EasyDNS's view of this core as its source,
// the EasyDNS network model (its fields and the last change's outcome), and
// the lookup tool (servers, types, header flags, response codes). Pure
// functions; tested in dnspage.test.ts. Every rule and purpose the core
// emits has its words here (internal/link's TestUIExplainsEveryDNSRule
// reads this file).
import type { Schemas } from "./api.ts";
import type { Tone } from "./easydns.ts";

export type DNSManifest = Schemas["LinkDNSManifest"];
export type DNSZone = Schemas["LinkDNSZone"];
export type DNSRR = Schemas["LinkDNSRR"];
export type NetworkView = Schemas["EasyDNSNetworkView"];
export type NetPreview = Schemas["EasyDNSNetPreview"];
export type LookupResponse = Schemas["EasyDNSLookupResponse"];

type Info = { title: string; explain: string };

/** The page's tabs, in order. */
export type DNSTab = "servers" | "records" | "network" | "lookup" | "handover" | "bind";

export const tabs: Record<DNSTab, Info> = {
  servers: {
    title: "EasyDNS Servers",
    explain:
      "The EasyDNS servers this core owns: claim them with their owner codes, follow the setup, their roles (active green, standby blue), switch the pair over or release them; and this core's link as EasyDNS's source.",
  },
  records: {
    title: "Records",
    explain:
      "Every zone and record this core publishes to EasyDNS (its DNS manifest, GET /link/dns), each with the rule that made it and the plan field it comes from. Read-only: change the core plan and the records follow its next deployment.",
  },
  network: {
    title: "Network",
    explain:
      "The EasyDNS servers' own network: interfaces, OSPF on the transit link, the announced name server and floating addresses, BGP and static routes. The core changes it with EasyDNS's own preview, apply and confirm, with its owner token.",
  },
  lookup: {
    title: "Lookup",
    explain:
      "Ask an EasyDNS name server for a name, as a phone or a network function would: ns1, ns2, a floating address or any address. EasyDNS's active node sends the query.",
  },
  handover: {
    title: "Handover",
    explain:
      "Make EasyDNS the only authoritative DNS: the phones keep their DNS address (on L3 EasyDNS takes it over as a floating address; on L2 they get EasyDNS's floating recursive address), and the core's BIND becomes a forward-only cache of ns1 and ns2 for its own host. One confirmation; any failed check rolls it back.",
  },
  bind: {
    title: "Core BIND (Local)",
    explain:
      "This core's own BIND (named). Until the handover it holds the core's zones and answers the core's network functions and UEs on the core's DNS address; after it, it is a forward-only cache of ns1 and ns2 for this host alone (127.0.0.1, no zones). Its files are edited in the BIND component.",
  },
};

export const tabOrder: DNSTab[] = ["servers", "records", "network", "lookup", "handover", "bind"];

/** The tabs the page offers: all of them in both DNS modes (after the handover Core BIND is the host's forward-only cache). */
export function visibleTabs(_mode: string | undefined): DNSTab[] {
  return tabOrder;
}

/** The banner on the BIND tab and the BIND component: shown once EasyDNS is owned and the core's BIND still serves. */
export function bindBanner(adopted: boolean, mode: string | undefined): string | null {
  if (!adopted || mode === "easydns") return null;
  return "EasyDNS is linked: hand over to make it the only authoritative DNS";
}

/** What made a record (DNSRR.rule, internal/core zonerecords.go). */
export const recordRules: Record<string, Info> = {
  "nf.address": {
    title: "NF Address",
    explain: "A network function's own name (amf, smf, nrf...) and the address it listens on, from the core plan's network section.",
  },
  "nf.ran-binding": {
    title: "RAN Binding",
    explain: "A RAN-facing listener (S1-MME, S1-U, N2, N3): the name base stations resolve and the address the NF binds for them.",
  },
  "nf.metrics": {
    title: "NF Metrics",
    explain: "The name of an NF's metrics endpoint (Prometheus scrapes it), on the NF's own address.",
  },
  "mme.gummei": {
    title: "MME GUMMEI",
    explain: "The MME's 3GPP name built from its GUMMEI (MME group and code, TS 23.003 §19.4.2.4): other EPC nodes find it by it.",
  },
  "amf.guami": {
    title: "AMF GUAMI",
    explain: "The AMF's 3GPP name built from its GUAMI (region, set and pointer, TS 23.003 §28.3.2.5).",
  },
  "epc.apn": {
    title: "APN",
    explain: "A data network's APN name in the EPC zone (TS 23.003 §19.4.2.2), pointing at the gateway that serves it.",
  },
  "epc.gw-alias": {
    title: "Gateway Alias",
    explain: "A gateway's 3GPP alias (the SGW or PGW name the MME looks up), on the gateway's address.",
  },
  "ims.delegation": {
    title: "IMS Delegation",
    explain:
      "The NS record (and its glue address) for the ims subdomain: to EasyIMS's DNS while EasyIMS serves the IMS zones itself; once EasyIMS has published them (PUT /link/ims/dns), to EasyDNS, which then serves them.",
  },
  "ims.zone": {
    title: "IMS Record",
    explain:
      "A record of an IMS zone as EasyIMS defines it (published by EasyIMS over the link, PUT /link/ims/dns): EasyDNS serves it while the core owns EasyDNS, in place of the delegation to EasyIMS's DNS.",
  },
  "epdg.name": {
    title: "ePDG Name",
    explain: "The ePDG's 3GPP name (epdg.epc.mnc<MNC>.mcc<MCC>.pub.3gppnetwork.org, TS 23.003 §19.4.2.9) that phones resolve for Wi-Fi calling.",
  },
  "local.record": {
    title: "Local Record",
    explain: "A local DNS record of the core plan (dns.records): a name the core answers itself, such as a carrier's Wi-Fi calling name.",
  },
  "nf.hand-edit": {
    title: "Hand Edit",
    explain:
      "A name a hand edit of an NF file needs (its Advanced editor, a file apply or an edit over SSH): another name in place of the plan's answers the address the plan's name has, a listener moved to an address takes its name along, an advertised name answers the listener. The files are only read; EasyDNS follows within seconds.",
  },
  "local.override": {
    title: "Override",
    explain:
      "A local record (dns.records, Override ticked) that answers one of the core's own names with another address: every NF and phone that reaches the name follows it, while the NF itself still listens on its own address.",
  },
  "zone.ns": {
    title: "Zone Name Server",
    explain: "The zone's own name server record and its glue. EasyDNS replaces the core's loopback glue with its own authoritative address.",
  },
  "zone.child": {
    title: "Child Zone",
    explain: "A core zone inside a PLMN parent zone (5gc or epc under mnc<MNC>.mcc<MCC>.3gppnetwork.org): the parent names it so resolvers find it.",
  },
};

export function ruleInfo(rule: string): Info {
  return recordRules[rule] ?? { title: rule, explain: "" };
}

/** Why a zone exists (DNSZone.purpose). */
export const zonePurposes: Record<string, Info> = {
  "core-5gc": { title: "5GC Zone", explain: "The core's 5GC zone (5gc.mnc<MNC>.mcc<MCC>.3gppnetwork.org): the SBI names of the 5G functions." },
  "core-epc": { title: "EPC Zone", explain: "The core's EPC zone (epc.mnc<MNC>.mcc<MCC>.3gppnetwork.org): the EPC nodes, APNs and Diameter names." },
  "plmn-parent": {
    title: "PLMN Parent",
    explain: "The PLMN domain (mnc<MNC>.mcc<MCC>.3gppnetwork.org): it names the 5gc and epc zones and delegates ims to EasyIMS.",
  },
  "plmn-pub-parent": {
    title: "PLMN Public Parent",
    explain: "The public PLMN domain (mnc<MNC>.mcc<MCC>.pub.3gppnetwork.org) that phones use: the ePDG name and the public ims delegation.",
  },
  local: { title: "Local Zone", explain: "A small zone of its own for a local record that no core zone holds." },
  ims: {
    title: "IMS Zone",
    explain:
      "An IMS zone from the records EasyIMS published over the link (PUT /link/ims/dns): the core hands it to the EasyDNS it owns, with EasyDNS as its name server, so EasyIMS can hand its own DNS over too.",
  },
};

export function purposeInfo(p: string): Info {
  return zonePurposes[p] ?? { title: p, explain: "" };
}

/** Where a record is answered (DNSRR.scope). */
export const scopes: Record<string, Info & { tone: Tone }> = {
  global: { title: "Global", tone: "neutral", explain: "Answered to every client EasyDNS serves." },
  "host-local": {
    title: "Host Local",
    tone: "warn",
    explain:
      "A loopback address (127.0.0.0/8, ::1) that means something on this core only: EasyDNS answers it only to this core's own addresses (client_addresses), in a view of its own.",
  },
};

/** EasyDNS's view of this core as its source (GET /sources/{id} state). */
export const sourceStates: Record<string, Info & { tone: Tone }> = {
  linked: { title: "Linked", tone: "ok", explain: "EasyDNS follows this core's DNS manifest and serves its records." },
  unreachable: { title: "Unreachable", tone: "err", explain: "EasyDNS cannot reach this core's API: it keeps serving the last records it had." },
  unlinked: { title: "Unlinked", tone: "neutral", explain: "EasyDNS no longer follows this core." },
  trust_failed: {
    title: "Trust Failed",
    tone: "err",
    explain: "This core's certificate does not match the pin EasyDNS keeps: EasyDNS stops reading until it is paired again.",
  },
  error: { title: "Error", tone: "err", explain: "EasyDNS refused the manifest (another instance ID, or a malformed answer): pair it again." },
  kept: { title: "Kept", tone: "neutral", explain: "Released with keep source: EasyDNS still follows this core, unowned." },
};

export function sourceState(s?: string) {
  return sourceStates[s ?? ""] ?? { title: s || "Unknown", tone: "neutral" as Tone, explain: "" };
}

/** The network summary's fields (EasyDNS's network model). */
export const netFields: Record<string, Info> = {
  router_id: {
    title: "Router ID",
    explain: "The OSPF and BGP router ID. On a pair each node uses its own transit address, whatever the shared model says.",
  },
  interface: { title: "Interface", explain: "The link's name on the node (ens18, dummy-loopback...)." },
  kind: {
    title: "Kind",
    explain: "ethernet: a NIC; dummy: a virtual link that holds a /32 (the node loopback, a floating address); vlan, bond, bridge.",
  },
  addresses: { title: "Addresses", explain: "Its static addresses with their prefix length; DHCP: the address comes from a DHCP server." },
  area: { title: "Area", explain: "The OSPF area; EasyDNS's transit runs in the backbone, area 0." },
  network: { title: "Network Type", explain: "broadcast (a LAN with a DR election) or point-to-point." },
  cost: { title: "Cost", explain: "The OSPF cost of the link; 0: FRR's default from the link speed." },
  priority: {
    title: "Priority",
    explain: "The DR election priority. 0: never the DR, which a node of a pair needs so the upstream router stays DR.",
  },
  hello: { title: "Hello", explain: "Seconds between OSPF hellos; 0: the default (10)." },
  dead: { title: "Dead", explain: "Seconds without a hello before the neighbor is down; 0: the default (40)." },
  auth: { title: "Authentication", explain: "none, md5 or hmac-sha256 on the OSPF packets (the key is never shown)." },
  bfd: { title: "BFD", explain: "Bidirectional Forwarding Detection: a lost neighbor is seen in a second instead of the dead interval." },
  mtu_ignore: { title: "MTU Ignore", explain: "OSPF forms the adjacency even when the two ends' MTUs differ." },
  prefix: { title: "Prefix", explain: "An address announced to the network: the node loopback (its name server) and the floating /32s." },
  via: {
    title: "Via",
    explain: "ospf: into OSPF; bgp: to the BGP neighbors. On a pair the floating /32s are announced only by the active node.",
  },
  import: {
    title: "Import",
    explain: "The routes EasyDNS accepts from the network: all, default-only (just a default route) or none, then the accept and reject lists.",
  },
  asn: { title: "BGP AS", explain: "EasyDNS's BGP AS number; 0: no BGP." },
  neighbors: { title: "BGP Neighbors", explain: "The BGP sessions: the neighbor's address and AS, the update source, BFD and shut down." },
  routes: { title: "Static Routes", explain: "Routes set by hand: destination, gateway, interface and metric." },
};

/** The last network change's outcome (NetChangeRec.outcome). */
export const netOutcomes: Record<string, Info & { tone: Tone }> = {
  running: { title: "Running", tone: "info", explain: "The core is applying the change and will confirm it before EasyDNS's deadline." },
  unchanged: { title: "Unchanged", tone: "neutral", explain: "The node already ran the model: nothing was applied." },
  applied: { title: "Applied", tone: "ok", explain: "EasyDNS applied the change and the core confirmed it in time: it is kept." },
  failed: {
    title: "Failed",
    tone: "err",
    explain: "EasyDNS refused or reverted the change (its error says why). A change the core cannot confirm in time is reverted by EasyDNS itself.",
  },
};

export function netOutcome(o?: string) {
  return netOutcomes[o ?? ""] ?? { title: o || "None", tone: "neutral" as Tone, explain: "" };
}

/** Where the lookup asks (LookupRequest.server). */
export const lookupServers: Record<string, Info> = {
  ns1: { title: "ns1 (Node A)", explain: "Node A's loopback: always answered by node A, whichever node is active." },
  ns2: { title: "ns2 (Node B)", explain: "Node B's loopback: always answered by node B." },
  auth: { title: "Authoritative Floating", explain: "The floating authoritative address: answered by the active node; it pauses some seconds at a switchover." },
  recursive: { title: "Recursive Floating", explain: "The floating recursive address: the active node resolves any name for allowed clients there." },
  dns: { title: "Core DNS Address", explain: "The core's own DNS address, which EasyDNS serves after the handover (old UE sessions and Wi-Fi DHCP use it)." },
  address: { title: "Another Address", explain: "Any address you give: EasyDNS's active node sends the query there." },
};

/** The record types the lookup asks for. */
export const lookupTypes = ["A", "AAAA", "NS", "SOA", "SRV", "NAPTR", "CNAME", "TXT", "PTR", "MX", "CAA", "DS", "DNSKEY", "ANY"];

/** The DNS header flags a lookup's answer carries. */
export const flagWords: Record<string, string> = {
  qr: "QR: a response",
  aa: "AA: authoritative (the server holds the zone)",
  tc: "TC: truncated (ask over TCP)",
  rd: "RD: recursion asked",
  ra: "RA: recursion available",
  ad: "AD: DNSSEC verified",
  cd: "CD: DNSSEC checking disabled",
};

/** The response codes (RFC 1035, 2136, 6895). */
export const rcodes: Record<string, Info & { tone: Tone }> = {
  NOERROR: { title: "NOERROR", tone: "ok", explain: "The name exists; the answer holds its records (none of this type when the answer is empty)." },
  NXDOMAIN: { title: "NXDOMAIN", tone: "warn", explain: "The name does not exist in the zone the server holds." },
  SERVFAIL: { title: "SERVFAIL", tone: "err", explain: "The server could not answer: a zone that does not load, or a resolution that failed." },
  REFUSED: { title: "REFUSED", tone: "err", explain: "The server will not answer this client for this name (not in its ACLs, or recursion not allowed)." },
  FORMERR: { title: "FORMERR", tone: "err", explain: "The server could not read the query." },
  NOTIMP: { title: "NOTIMP", tone: "err", explain: "The server does not implement this kind of query." },
  YXDOMAIN: { title: "YXDOMAIN", tone: "warn", explain: "A name that should not exist does (dynamic updates)." },
  NOTAUTH: { title: "NOTAUTH", tone: "err", explain: "The server is not authoritative for the zone." },
};

export function rcode(s?: string) {
  return rcodes[s ?? ""] ?? { title: s || "No Answer", tone: (s ? "neutral" : "err") as Tone, explain: s ? "" : "Nothing answered." };
}

/** The flags of an answer as words. */
export function flagsText(flags: string[] | undefined): string[] {
  return (flags ?? []).map((f) => flagWords[f.toLowerCase()] ?? f.toUpperCase());
}

/** A zone's records grouped by rule, in first-seen order (for the Records tab's summary line). */
export function ruleCounts(z: { records?: { rule: string }[] | null }): { rule: string; count: number }[] {
  const out: { rule: string; count: number }[] = [];
  for (const r of z.records ?? []) {
    const e = out.find((x) => x.rule === r.rule);
    if (e) e.count++;
    else out.push({ rule: r.rule, count: 1 });
  }
  return out;
}

/** Records matching a filter on name, type, data, rule or reason (case-insensitive). */
export function filterRecords<T extends { name: string; type: string; rdata: string; rule: string; reason: string }>(
  records: T[],
  q: string,
): T[] {
  const s = q.trim().toLowerCase();
  if (!s) return records;
  return records.filter((r) =>
    [r.name, r.type, r.rdata, r.rule, r.reason, ruleInfo(r.rule).title].some((v) => v.toLowerCase().includes(s)),
  );
}

/** The model as pretty JSON for the editor, and back. */
export function modelText(model: unknown): string {
  return JSON.stringify(model ?? {}, null, 2);
}

export function parseModel(text: string): { model?: Record<string, unknown>; error?: string } {
  try {
    const v: unknown = JSON.parse(text);
    if (!v || typeof v !== "object" || Array.isArray(v)) return { error: "The model is a JSON object ({ ... })." };
    return { model: v as Record<string, unknown> };
  } catch (e) {
    return { error: e instanceof Error ? e.message : String(e) };
  }
}

/** Whether the edited model differs from the one read (key order kept, white space ignored). */
export function modelChanged(read: unknown, text: string): boolean {
  const p = parseModel(text);
  if (!p.model) return text.trim() !== modelText(read).trim();
  return JSON.stringify(p.model) !== JSON.stringify(read ?? {});
}

/** The DNS page's search: ?tab= (servers, the default, is left out). */
export function validateDNSSearch(s: Record<string, unknown>): { tab?: DNSTab } {
  const t = typeof s.tab === "string" ? s.tab : "";
  return (tabOrder as string[]).includes(t) && t !== "servers" ? { tab: t as DNSTab } : {};
}

/** The OSPF fields the Network tab edits in place on each transit. */
export type OSPFEdit = { cost: number; priority: number; hello: number; dead: number; bfd: boolean };
export const ospfEditFields = ["cost", "priority", "hello", "dead"] as const;

type Obj = Record<string, unknown>;
const isObj = (v: unknown): v is Obj => !!v && typeof v === "object" && !Array.isArray(v);

/** The transits of a model (routing.transits) with their OSPF settings, as the editor shows them. */
export function modelTransits(model: Obj | undefined): { interface: string; ospf: OSPFEdit | null }[] {
  const r = isObj(model?.routing) ? (model.routing as Obj) : undefined;
  const list = Array.isArray(r?.transits) ? (r.transits as unknown[]) : [];
  return list.filter(isObj).map((t) => {
    const o = isObj(t.ospf) ? t.ospf : null;
    const n = (k: string) => (o && typeof o[k] === "number" ? (o[k] as number) : 0);
    return {
      interface: typeof t.interface === "string" ? t.interface : "",
      ospf: o ? { cost: n("cost"), priority: n("priority"), hello: n("hello"), dead: n("dead"), bfd: o.bfd === true } : null,
    };
  });
}

/** A copy of the model with one transit's OSPF field set (every other field kept as it was). */
export function setTransitOSPF(model: Obj, index: number, field: keyof OSPFEdit, value: number | boolean): Obj {
  const m = structuredClone(model);
  const r = isObj(m.routing) ? m.routing : undefined;
  const t = Array.isArray(r?.transits) ? (r.transits as unknown[])[index] : undefined;
  if (!isObj(t) || !isObj(t.ospf)) return model;
  t.ospf[field] = value;
  return m;
}

/** The DNS servers each data network hands to UEs, as one line: "internet: a, b; ims: c". */
export function ueDNSText(ue: { dnn: string; servers?: string[] | null }[] | null | undefined): string {
  return (ue ?? []).map((d) => `${d.dnn}: ${(d.servers ?? []).join(", ") || "None"}`).join("; ") || "None";
}

// ------------------------------------------------------------- the handover

export type HandoverPreview = Schemas["EasyDNSHandoverPreview"];
export type HandoverRec = Schemas["EasyDNSHandoverRec"];

/** The handover's states (HandoverRec.state, internal/easydns handover.go). */
export const handoverStates: Record<string, Info & { tone: Tone }> = {
  "": { title: "Not Run", tone: "neutral", explain: "The core's own BIND answers its names; the handover has never run." },
  running: { title: "Running", tone: "info", explain: "The handover job runs its steps now." },
  done: { title: "Done", tone: "ok", explain: "The EasyDNS servers answer the core's names: the phones keep their DNS address, now answered by EasyDNS, and the core's BIND only forwards this host's lookups to them." },
  rolled_back: {
    title: "Rolled Back",
    tone: "warn",
    explain: "A step failed and the rollback worked: the core's BIND answers its names again. The failed step says why.",
  },
  failed: { title: "Failed", tone: "err", explain: "A step failed and so did part of the rollback. The steps say which; fix it and run Take DNS Back." },
  reverting: { title: "Taking Back", tone: "info", explain: "Take DNS Back runs: EasyDNS drops the core's DNS address and the core's BIND starts again." },
  reverted: { title: "Taken Back", tone: "neutral", explain: "Taken back on request: the core's BIND answers its names again." },
};

export function handoverState(s?: string) {
  return handoverStates[s ?? ""] ?? { title: s ?? "", tone: "neutral" as Tone, explain: "" };
}

/** The handover's steps and the rollback's (StepRec.name). */
export const handoverSteps: Record<string, Info> = {
  checks: { title: "EasyDNS Checks", explain: "EasyDNS is verified: this core is its source with every record accepted, its DNS is deployed, the pair is in step, and its lookups answer." },
  resolve: { title: "Lookups From This Core Node", explain: "This core node gets the core's names right from ns1 and from ns2." },
  peer: { title: "Lookups From The Other Core Node", explain: "The other core node gets them right too (a request signed with the pair key; it answers signed)." },
  core: {
    title: "Core Deployment",
    explain:
      "The core plan in force is deployed in DNS mode easydns: the resolver moves to ns1 and ns2 and the phones keep their DNS address (L3: the core's DNS /32, which EasyDNS takes over; L2: EasyDNS's floating recursive address), BIND on both core nodes becomes a forward-only cache of ns1 and ns2 (127.0.0.1, no zones), the names must resolve through it, and the core's DNS /32 leaves the host.",
  },
  withdrawn: { title: "Route Withdrawn", explain: "No router announces the core's DNS /32 into OSPF any more (EasyDNS's OSPF routes say so)." },
  adopt: {
    title: "EasyDNS Takes The Address",
    explain:
      "EasyDNS holds the core's DNS /32 on its own dummy, announced into OSPF (network apply and confirm), with a floating listener in its DNS plan; on a pair the standby is brought up to date.",
  },
  verify: { title: "Verify", explain: "Lookups at ns1, ns2 and the adopted address, and EasyDNS's checks again." },
  unadopt: { title: "EasyDNS Drops The Address", explain: "Rollback: EasyDNS takes the listener and the /32 off again." },
  restore: { title: "Core Back To BIND", explain: "Rollback: the core plan is deployed in DNS mode local again: BIND starts, the /32 comes back on the core." },
  bind: { title: "BIND Answers", explain: "Rollback: the core's BIND answers the core's names again." },
};

export function handoverStep(n: string): Info {
  return handoverSteps[n] ?? { title: n, explain: "" };
}

/** The step states (StepRec.state). */
export const stepStates: Record<string, Info & { tone: Tone }> = {
  pending: { title: "Pending", tone: "neutral", explain: "Not started yet." },
  running: { title: "Running", tone: "info", explain: "Runs now." },
  done: { title: "Done", tone: "ok", explain: "Finished." },
  failed: { title: "Failed", tone: "err", explain: "Failed: its detail says why." },
  skipped: { title: "Skipped", tone: "neutral", explain: "Not needed here." },
  waiting: { title: "Waiting", tone: "warn", explain: "Waits for something outside the core." },
};

export function stepState(s?: string) {
  return stepStates[s ?? ""] ?? { title: s ?? "", tone: "neutral" as Tone, explain: "" };
}

/** The two-slot warning: what the SMF drops after the handover (null when nothing). */
export function smfWarning(dropped: string[] | null | undefined): string | null {
  const d = dropped ?? [];
  if (d.length === 0) return null;
  return `Open5GS's SMF hands UEs the first 2 IPv4 DNS servers of all data networks combined: ${d.join(", ")} ${d.length === 1 ? "is" : "are"} dropped.`;
}

/** A list now and after, as one line: "a, b → c, d" ("No Change: a, b" when equal). */
export function changeText(now: string[] | null | undefined, after: string[] | null | undefined): string {
  const a = (now ?? []).join(", ") || "None";
  const b = (after ?? []).join(", ") || "None";
  return a === b ? `No Change: ${a}` : `${a} → ${b}`;
}

/** The DNS mode's words (dns.mode). */
export const dnsModes: Record<string, Info> = {
  local: { title: "Local (Core BIND)", explain: "The core's own BIND answers the core's names, its resolver and its UEs." },
  easydns: { title: "EasyDNS", explain: "The EasyDNS servers this core owns are the only authoritative servers of the core's names; the core's BIND is a forward-only cache of them for its own host." },
};

export function dnsMode(m?: string): Info {
  return dnsModes[m || "local"] ?? { title: m ?? "", explain: "" };
}

// ------------------------------------------------------------- BGP with the core

/** A node id as a label: "a" → "Node A"; empty → the fallback (a single node). */
export function nodeLabel(id: string | undefined, single: string): string {
  return id ? `Node ${id.toUpperCase()}` : single;
}

/** Whether EasyDNS routes a UE pool back to the core, in words. */
export function bgpRouteText(r: { ok: boolean; next_hops?: string[] | null }): string {
  if (!r.ok) return "No Route: the phones' DNS answers would be lost";
  const via = (r.next_hops ?? []).join(", ");
  return via ? `Via BGP: ${via}` : "Via BGP";
}

// ------------------------------------------------------------- the last change

/** The check after a DNS manifest change (Status.sync.state). */
export const syncStates: Record<string, { title: string; tone: "ok" | "warn" | "err"; explain: string }> = {
  checking: { title: "Checking", tone: "warn", explain: "Waiting for EasyDNS to take the new revision, then asking every name server for each changed record." },
  ok: { title: "In Step", tone: "ok", explain: "EasyDNS took the revision and every name server answers each changed record." },
  failed: {
    title: "Not In Step",
    tone: "err",
    explain: "EasyDNS did not take the revision in time, or a name server does not answer a changed record as published: see the checks.",
  },
};

export function syncState(s: string | undefined) {
  return syncStates[s ?? ""] ?? { title: s ?? "", tone: "warn" as const, explain: "" };
}

// ------------------------------------------------------------- check names

const checkWords: Record<string, string> = {
  source: "Source Link",
  dns_status: "DNS Status",
  pair: "Pair",
  revision: "Revision",
  easydns: "EasyDNS",
  lookup: "Lookup",
  "bgp sessions": "BGP Sessions",
  "routes to the UE pools": "Routes To The UE Pools",
  "the other core node": "The Other Core Node",
};

/** A check's name as a label: known names in Title Case, server and record
 * names (ns1.dns.example.net, amf.5gc... A at ns1) as they are. */
export function checkLabel(name: string): string {
  if (checkWords[name]) return checkWords[name];
  const m = /^(lookup|phones on|this core node at|the other core node at)\s+(.+)$/i.exec(name);
  if (m) {
    const head = m[1].toLowerCase() === "lookup" ? "Lookup At" : m[1].replace(/\b\w/g, (c) => c.toUpperCase());
    const rest = /[.:\d]/.test(m[2]) || /^ns\d/.test(m[2]) ? m[2] : m[2].replace(/\b\w/g, (c) => c.toUpperCase());
    return `${head} ${rest}`;
  }
  return name;
}
