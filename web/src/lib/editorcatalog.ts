// The settings catalog in the Advanced editor: which directives fit where,
// the snippet a directive is inserted with, its hover text, the "Insert
// option" search and the light checks of freeDiameter, chrony and BIND
// files. Pure functions without Monaco; snippets use Monaco's snippet syntax
// (${1:placeholder}, ${1|a,b|}, $0).

import { parseCatalogPath, parseConf, chronyLines, type PathTok, type YamlValue } from "./editorlang.ts";

/** The fields of a catalog entry (api.ts CatalogEntry) the editor uses. */
export type Entry = {
  key: string;
  kind: string;
  name: string;
  type: string;
  group?: string;
  section?: string;
  values?: string[];
  default?: string;
  default_text?: string;
  unit?: string;
  range?: string;
  example?: string;
  description?: string;
  url?: string;
  multi?: boolean;
  pattern?: boolean;
  internal?: boolean;
  secret?: boolean;
};

/** Where an entry applies: its directive name, its block (BIND), its path (YAML). */
export type Directive = { name: string; block: string | null; path?: PathTok[] };

export function directiveOf(e: Entry): Directive {
  const i = e.key.indexOf(":");
  const kind = i >= 0 ? e.key.slice(0, i) : e.kind;
  const rest = i >= 0 ? e.key.slice(i + 1) : e.key;
  if (kind === "yaml") {
    const path = parseCatalogPath(rest);
    const last = [...path].reverse().find((t) => !t.item);
    return { name: last?.key ?? rest, block: null, path };
  }
  if (kind === "bind") {
    const dot = rest.indexOf(".");
    return dot < 0 ? { name: rest, block: null } : { name: rest.slice(dot + 1), block: rest.slice(0, dot) };
  }
  return { name: e.name || rest, block: null };
}

/** The entries an editor offers (no internal or wildcard ones). */
export function usableEntries(entries: Entry[]): Entry[] {
  return entries.filter((e) => !e.internal && !e.pattern && !e.key.includes("*"));
}

/**
 * The directives that may start a statement in a BIND block (innermost
 * block name; null at the top level), or in a freeDiameter / chrony file.
 */
export function statementEntries(lang: string, entries: Entry[], blocks: string[]): Entry[] {
  const usable = usableEntries(entries);
  if (lang === "bind") {
    const inner = blocks[blocks.length - 1] ?? null;
    if (inner === null) return usable.filter((e) => directiveOf(e).block === null);
    // A view takes the options and its own zones.
    const ctx = inner === "view" ? "options" : inner;
    const list = usable.filter((e) => directiveOf(e).block === ctx);
    if (inner === "view") list.push(...usable.filter((e) => e.key === "bind:zone"));
    return list;
  }
  if (lang === "freediameter") return blocks.length ? [] : usable;
  return usable;
}

/** The entry of a directive typed in a block (case-insensitive for freeDiameter). */
export function findDirective(lang: string, entries: Entry[], blocks: string[], name: string): Entry | undefined {
  const lower = name.toLowerCase();
  const match = (e: Entry) => (lang === "freediameter" ? directiveOf(e).name.toLowerCase() === lower : directiveOf(e).name === name);
  const scoped = statementEntries(lang, entries, blocks).find(match);
  if (scoped || lang !== "bind") return scoped;
  return usableEntries(entries).find(match);
}

/** The values a directive takes, when it names them. */
export function valueChoices(e: Entry): string[] {
  const vals = (e.values ?? []).filter((v) => /^[\w.+:/-]+$/.test(v));
  if (vals.length) return vals;
  if (e.type === "bool") return e.kind === "yaml" ? ["true", "false"] : ["yes", "no"];
  return [];
}

/* ---------- snippets ---------- */

/** Escapes literal text for a snippet. */
export function snippetText(s: string): string {
  return s.replace(/[\\$}]/g, "\\$&");
}

function placeholder(n: number, text: string): string {
  return text ? `\${${n}:${snippetText(text)}}` : `$${n}`;
}

function choice(n: number, vals: string[], first?: string): string {
  const ordered = first && vals.includes(first) ? [first, ...vals.filter((v) => v !== first)] : vals;
  return `\${${n}|${ordered.map((v) => v.replace(/[\\,|$}]/g, "\\$&")).join(",")}|}`;
}

/** The "Syntax:" line of a BIND or chrony entry's description (chrony's
 * first line, BIND's last). */
export function syntaxOf(e: Entry): string | undefined {
  const m = /^Syntax:\s*(.+)$/m.exec(e.description ?? "");
  return m?.[1].trim();
}

function stripOptional(s: string): string {
  let out = "";
  let depth = 0;
  for (const c of s) {
    if (c === "[") depth++;
    else if (c === "]" && depth > 0) depth--;
    else if (depth === 0) out += c;
  }
  return out.replace(/\s+/g, " ").trim();
}

const BIND_PLACEHOLDER: Record<string, string> = {
  string: "name",
  ipv4_address: "127.0.0.1",
  ipv6_address: "::1",
  address_match_element: "any",
  duration: "1h",
  size: "unlimited",
  sizeval: "unlimited",
  percentage: "10%",
  port: "53",
};

/** A BIND statement as a snippet, built from its "Syntax:" line. */
export function bindSnippet(e: Entry): string {
  const name = directiveOf(e).name;
  const syntax = syntaxOf(e);
  const vals = valueChoices(e);
  if (!syntax) {
    if (vals.length) return `${name} ${choice(1, vals, e.default)};`;
    return `${name} ${placeholder(1, e.default ?? "")};`;
  }
  let rest = syntax.startsWith(name) ? syntax.slice(name.length) : syntax;
  rest = stripOptional(rest).replace(/;\s*$/, "").trim();
  const toks = rest.match(/<[^>]+>|\.\.\.|[{}();|]|[^\s{}();|<]+/g) ?? [];
  let n = 0;
  const convert = (list: string[]): string[] => {
    const out: string[] = [];
    for (let pos = 0; pos < list.length; pos++) {
      const t = list[pos];
      if (t === "(") {
        const end = closing(list, pos);
        const alts = splitTop(list.slice(pos + 1, end));
        pos = end;
        const plain = alts.filter((a) => a.length === 1 && /^[\w.*-]+$/.test(a[0])).map((a) => a[0]);
        if (plain.length) out.push(choice(++n, plain, e.default));
        else if (alts[0]?.length) out.push(...convert(alts[0]));
      } else if (t === "{") {
        const end = closing(list, pos);
        const inner = list.slice(pos + 1, end).filter((x) => x !== "...");
        pos = end;
        if (!inner.length || (inner.length === 1 && /^<unspecified/.test(inner[0]))) {
          out.push("{\n\t$0\n}");
          continue;
        }
        const items = convert(inner)
          .join(" ")
          .split(";")
          .map((x) => x.trim())
          .filter(Boolean);
        if (items.length > 1) out.push("{\n" + items.map((x) => `\t${x};`).join("\n") + "\n}");
        else out.push(`{ ${items[0] ?? ""}; }`);
      } else if (t === "..." || t === ")" || t === "}" || t === "|") {
        continue;
      } else if (t === ";") {
        out.push(";");
      } else if (t.startsWith("<")) {
        const kind = t.slice(1, -1);
        if (kind === "boolean") out.push(choice(++n, ["yes", "no"], e.default));
        else if (kind === "quoted_string") out.push(`"${placeholder(++n, e.default ?? "")}"`);
        else if (kind === "integer") out.push(placeholder(++n, e.default && /^\d+$/.test(e.default) ? e.default : "0"));
        else if (kind === "string" && name === "zone") out.push(`"${placeholder(++n, "example.org")}"`);
        else out.push(placeholder(++n, BIND_PLACEHOLDER[kind] ?? kind));
      } else out.push(snippetText(t));
    }
    return out;
  };
  const body = convert(toks).join(" ").replace(/\s+;/g, ";").trim();
  return body ? `${name} ${body};` : `${name};`;
}

// The index of the bracket closing the one at open (or the end).
function closing(list: string[], at: number): number {
  const o = list[at];
  const c = o === "(" ? ")" : "}";
  let depth = 0;
  for (let i = at; i < list.length; i++) {
    if (list[i] === o) depth++;
    else if (list[i] === c && --depth === 0) return i;
  }
  return list.length;
}

// Splits a group's tokens at its top-level "|".
function splitTop(list: string[]): string[][] {
  const alts: string[][] = [[]];
  let depth = 0;
  for (const t of list) {
    if (t === "(" || t === "{") depth++;
    if (t === ")" || t === "}") depth--;
    if (t === "|" && depth === 0) alts.push([]);
    else alts[alts.length - 1].push(t);
  }
  return alts;
}

function fdRhs(e: Entry): string | undefined {
  const ex = (e.example ?? "").split("\n")[0].trim();
  const name = directiveOf(e).name;
  if (!ex.toLowerCase().startsWith(name.toLowerCase())) return undefined;
  let rhs = ex.slice(name.length).trim();
  if (rhs.startsWith("=")) rhs = rhs.slice(1).trim();
  return stripOptional(rhs.replace(/;\s*$/, "")).trim();
}

/** A freeDiameter directive as a snippet: "Key = value;", "Flag;". */
export function fdSnippet(e: Entry): string {
  const name = directiveOf(e).name;
  if (e.type === "flag") return `${name};`;
  const vals = valueChoices(e);
  if (vals.length) return `${name} = ${choice(1, vals, e.default)};`;
  if (e.type === "int") return `${name} = ${placeholder(1, e.default ?? "0")};`;
  if (name === "ConnectPeer") return `ConnectPeer = "\${1:peer.localdomain}" { ConnectTo = "\${2:127.0.0.1}"; No_TLS; };`;
  const rhs = fdRhs(e);
  const usesEquals = !(e.example ?? "").trim().toLowerCase().startsWith(`${name.toLowerCase()} "`);
  if (rhs && rhs.includes('"')) {
    let n = 0;
    const value = rhs
      .split(/("(?:[^"\\]|\\.)*")/)
      .map((part) => (part.startsWith('"') ? `"${placeholder(++n, part.slice(1, -1).replace(/^<|>$/g, ""))}"` : snippetText(part)))
      .join("");
    return usesEquals ? `${name} = ${value};` : `${name} ${value}`;
  }
  return `${name} = "${placeholder(1, e.default ?? "")}";`;
}

/** A chrony directive as a snippet: "directive args". */
export function chronySnippet(e: Entry): string {
  const name = directiveOf(e).name;
  if (e.type === "flag") return name;
  if (CHRONY_SOURCES[name]) return CHRONY_SOURCES[name];
  // The manual's examples use build-time paths; Debian's are these.
  const ex = (e.example ?? "")
    .split("\n")[0]
    .trim()
    .replace(/@SYSCONFDIR@/g, "/etc/chrony")
    .replace(/@CHRONYVARDIR@/g, "/var/lib/chrony")
    .replace(/@CHRONYRUNDIR@/g, "/run/chrony");
  if (ex.startsWith(name + " ") && !ex.includes("@")) return `${name} ${placeholder(1, ex.slice(name.length + 1).trim())}`;
  const syntax = syntaxOf(e);
  if (syntax?.startsWith(name)) {
    const args = stripOptional(syntax.slice(name.length)).replace(/\.\.\./g, "").trim();
    if (args) return `${name} ${placeholder(1, args)}`;
  }
  return `${name} $1`;
}

const CHRONY_SOURCES: Record<string, string> = {
  server: "server ${1:ntp.example.org} iburst",
  pool: "pool ${1:pool.ntp.org} iburst",
  peer: "peer ${1:ntp.example.org}",
};

export function directiveSnippet(lang: string, e: Entry): string {
  if (lang === "bind") return bindSnippet(e);
  if (lang === "freediameter") return fdSnippet(e);
  if (lang === "chrony") return chronySnippet(e);
  return directiveOf(e).name;
}

/** The value a YAML key is inserted with (snippet text). */
export function yamlValue(e: Entry): YamlValue {
  const ex = (e.example ?? "").replace(/\s+$/, "");
  if (e.type === "section") {
    // The documented example block, as written; the cursor ends after it.
    if (ex.includes("\n") || /^[\w-]+:(\s|$)|^- /.test(ex)) {
      const lines = ex.split("\n").map(snippetText);
      lines[lines.length - 1] += "$0";
      return { block: lines };
    }
    return { block: ["$0"] };
  }
  const vals = valueChoices(e);
  if (e.type === "list") {
    const item = vals.length ? choice(1, vals) : placeholder(1, ex.split("\n")[0].replace(/^-\s*/, "") || e.default || "");
    // A list also takes one value; several examples make it a block.
    return ex.includes("\n") || vals.length ? { block: [`- ${item}`] } : { inline: item };
  }
  if (vals.length) return { inline: choice(1, vals, e.default) };
  const v = e.default ?? (ex.includes("\n") ? "" : ex);
  const quoted = e.type === "string" && /^[\d.]+$/.test(v) && e.secret !== true ? `"${placeholder(1, v)}"` : placeholder(1, v);
  return { inline: quoted };
}

/* ---------- hover ---------- */

function mdEscape(s: string): string {
  return s.replace(/[\\`*_{}[\]<>#|~]/g, "\\$&");
}

/** The hover text of an entry (Markdown). */
export function hoverMarkdown(e: Entry, title?: string): string {
  const name = directiveOf(e).name;
  const head = [`**${mdEscape(name)}**`, `\`${e.type}\``];
  if (e.default_text) head.push(`default: ${mdEscape(e.default_text)}`);
  else if (e.default) head.push(`default: \`${e.default}\`${e.unit ? " " + mdEscape(e.unit) : ""}`);
  const parts = [head.join(" · ")];
  if (e.kind === "yaml") parts.push(`\`${e.key.replace(/^yaml:/, "")}\``);
  const desc = (e.description ?? "").trim();
  const syntax = syntaxOf(e);
  if (syntax) parts.push("```\n" + syntax + "\n```");
  const body = syntax ? desc.replace(/^Syntax:.*$/m, "").trim() : desc;
  if (body) parts.push(...body.split(/\n{2,}/).map((p) => mdEscape(p.replace(/\n/g, " "))));
  const facts: string[] = [];
  const vals = (e.values ?? []).filter((v) => /^[\w.+:/-]+$/.test(v));
  if (vals.length) facts.push(`Values: ${vals.map((v) => `\`${v}\``).join(" · ")}`);
  if (e.range) facts.push(`Range: \`${e.range}\``);
  if (e.unit && !e.default) facts.push(`Unit: ${mdEscape(e.unit)}`);
  if (e.multi) facts.push("May occur more than once.");
  if (facts.length) parts.push(facts.join("  \n"));
  if (e.example && !syntax && e.type !== "section") parts.push("Example:\n```\n" + e.example + "\n```");
  if (e.url) parts.push(`[${mdEscape(title ? `${title} documentation` : "Documentation")} ↗](${e.url})`);
  return parts.join("\n\n");
}

/* ---------- Insert option search ---------- */

/** Entries matching every word of a query, best first: name, key, then description hits. */
export function searchEntries(entries: Entry[], query: string, prefer?: (e: Entry) => boolean): Entry[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  const scored: { e: Entry; s: number }[] = [];
  for (const e of entries) {
    const name = directiveOf(e).name.toLowerCase();
    const key = e.key.toLowerCase();
    const hay = `${key} ${(e.description ?? "").toLowerCase()} ${(e.group ?? "").toLowerCase()}`;
    let s = 0;
    let ok = true;
    for (const w of words) {
      if (name === w) s += 100;
      else if (name.startsWith(w)) s += 60;
      else if (name.includes(w)) s += 40;
      else if (key.includes(w)) s += 25;
      else if (hay.includes(w)) s += 5;
      else {
        ok = false;
        break;
      }
    }
    if (!ok) continue;
    if (prefer?.(e)) s += 30;
    scored.push({ e, s });
  }
  return scored.sort((a, b) => b.s - a.s || a.e.key.localeCompare(b.e.key)).map((x) => x.e);
}

/* ---------- checks ---------- */

export type Problem = { start: number; end: number; message: string; severity: "warning" | "error" };

function checkValue(e: Entry, word: { text: string; start: number; end: number } | undefined, out: Problem[]) {
  const vals = (e.values ?? []).filter((v) => /^[\w.+:/-]+$/.test(v));
  if (!word || !vals.length) return;
  const v = word.text.replace(/^"|"$/g, "");
  if (v.startsWith("«")) return;
  if (!vals.some((x) => x.toLowerCase() === v.toLowerCase())) {
    out.push({ start: word.start, end: word.end, severity: "warning", message: `${directiveOf(e).name} takes ${vals.join(", ")}; “${v}” is not one of them.` });
  }
}

/**
 * Light checks the editor shows as problems: unknown freeDiameter and
 * chrony directives, a freeDiameter statement missing its ";", and values
 * outside a directive's list. Nothing is reported without catalog entries.
 */
export function lintConf(lang: string, text: string, entries: Entry[]): Problem[] {
  const out: Problem[] = [];
  if (!entries.length) return out;
  if (lang === "chrony") {
    const known = new Set(usableEntries(entries).map((e) => directiveOf(e).name.toLowerCase()));
    for (const d of chronyLines(text)) {
      if (!known.has(d.name.toLowerCase())) out.push({ start: d.start, end: d.nameEnd, severity: "warning", message: `Unknown chrony directive “${d.name}”.` });
    }
    return out;
  }
  if (lang !== "freediameter" && lang !== "bind") return out;
  const { stmts } = parseConf(text, lang);
  if (lang === "freediameter") {
    for (const s of stmts) {
      const name = s.words[0];
      if (!name) continue;
      const e = findDirective(lang, entries, [], name.text);
      if (!e) out.push({ start: name.start, end: name.end, severity: "warning", message: `Unknown freeDiameter directive “${name.text}”.` });
      const eqs = s.words.filter((w) => w.text === "=");
      if (eqs.length > 1) {
        const i = s.words.indexOf(eqs[1]);
        const next = s.words[i - 1];
        out.push({ start: next.start, end: next.end, severity: "error", message: `Missing “;” before “${next.text}”.` });
      }
      if (e && s.words[1]?.text === "=") checkValue(e, s.words[2], out);
    }
    return out;
  }
  const visit = (list: typeof stmts, blocks: string[]) => {
    for (const s of list) {
      const name = s.words[0];
      if (!name) continue;
      const inner = blocks[blocks.length - 1];
      if (inner === "options" || inner === "zone" || inner === "view") {
        const e = findDirective(lang, entries, blocks, name.text);
        if (e && !s.blocks) checkValue(e, s.words[1], out);
      }
      if (s.blocks) visit(s.children, [...blocks, name.text]);
    }
  };
  visit(stmts, []);
  return out;
}

/* ---------- fixed vocabularies ---------- */

/** The parameters of a freeDiameter ConnectPeer block (freediameter.conf.sample). */
export const FD_PEER_PARAMS: { name: string; snippet: string; doc: string }[] = [
  { name: "ConnectTo", snippet: 'ConnectTo = "${1:127.0.0.1}";', doc: "An IP address of the peer to connect to; repeat for several addresses (SCTP multi-homing)." },
  { name: "Port", snippet: "Port = ${1:3868};", doc: "The peer's Diameter port (3868 by default, 5868 for TLS)." },
  { name: "No_TLS", snippet: "No_TLS;", doc: "Connect to this peer without TLS." },
  { name: "Prefer_TCP", snippet: "Prefer_TCP;", doc: "Use TCP rather than SCTP when both are possible." },
  { name: "No_TCP", snippet: "No_TCP;", doc: "Never use TCP with this peer." },
  { name: "No_SCTP", snippet: "No_SCTP;", doc: "Never use SCTP with this peer." },
  { name: "No_IP", snippet: "No_IP;", doc: "Do not use IPv4 addresses for this peer." },
  { name: "No_IPv6", snippet: "No_IPv6;", doc: "Do not use IPv6 addresses for this peer." },
  { name: "TcTimer", snippet: "TcTimer = ${1:30};", doc: "Seconds before a new connection attempt to this peer." },
  { name: "TwTimer", snippet: "TwTimer = ${1:30};", doc: "Seconds of silence before a watchdog request to this peer." },
  { name: "TLS_Prio", snippet: 'TLS_Prio = "${1:NORMAL}";', doc: "GnuTLS priority string for this peer." },
  { name: "Realm", snippet: 'Realm = "${1:localdomain}";', doc: "The peer's Diameter realm, when it is not derived from its identity." },
];

/** Options of chrony's server, pool, peer and refclock directives (chrony.conf(5)). */
export const CHRONY_OPTIONS: { name: string; arg?: string; doc: string }[] = [
  { name: "iburst", doc: "Send a burst of four requests at the start for a quick first update." },
  { name: "burst", doc: "Send a burst of requests at each poll when the source is unreachable." },
  { name: "prefer", doc: "Prefer this source over others without the option." },
  { name: "noselect", doc: "Never select this source (monitoring only)." },
  { name: "trust", doc: "Assume this source's time is correct when sources disagree." },
  { name: "require", doc: "Synchronise only when this source (or another required one) is selectable." },
  { name: "nts", doc: "Authenticate the source with Network Time Security." },
  { name: "xleave", doc: "Use the interleaved mode for more accurate timestamps." },
  { name: "offline", doc: "Start with the source offline (chronyc online enables it)." },
  { name: "auto_offline", doc: "Set the source offline when sending requests fails." },
  { name: "minpoll", arg: "6", doc: "Minimum polling interval, as a power of 2 seconds." },
  { name: "maxpoll", arg: "10", doc: "Maximum polling interval, as a power of 2 seconds." },
  { name: "maxsources", arg: "4", doc: "pool: the most sources taken from the pool." },
  { name: "key", arg: "1", doc: "Authenticate with this symmetric key from the keyfile." },
  { name: "port", arg: "123", doc: "The source's NTP port." },
  { name: "maxdelay", arg: "3", doc: "Ignore measurements with a round-trip delay above this (seconds)." },
  { name: "minstratum", arg: "1", doc: "Treat the source as at least this stratum." },
  { name: "polltarget", arg: "8", doc: "Target number of measurements per polling interval." },
  { name: "version", arg: "4", doc: "NTP version of the requests." },
  { name: "refid", arg: "GPS", doc: "refclock: the reference ID of the clock." },
  { name: "lock", arg: "NMEA", doc: "refclock: lock a PPS refclock to another refclock." },
];
