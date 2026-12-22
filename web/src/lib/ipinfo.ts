/**
 * The IP Information tab (GET /network/addresses): the addresses by host and
 * the routing links between hosts. Pure helpers for how it is grouped,
 * filtered and coloured, so they can be tested without a page.
 */
import type { Schemas } from "@/lib/api";

export type IPInfo = Schemas["IPInfoBody"];
export type IPGroup = Schemas["IPInfoGroup"];
export type IPSection = Schemas["IPInfoSection"];
export type IPRow = Schemas["IPInfoRow"];
export type IPLink = Schemas["IPInfoLink"];

export type BadgeTone = "neutral" | "ok" | "warn" | "err" | "info" | "accent" | "violet";

/** The role badge: Active is green, Standby blue (the accent colour). */
export function roleBadge(role: string | undefined): { label: string; tone: BadgeTone } {
  switch (role) {
    case "active":
      return { label: "Active", tone: "ok" };
    case "standby":
      return { label: "Standby", tone: "accent" };
    case "single":
      return { label: "Single Node", tone: "neutral" };
    default:
      return { label: "Role Unknown", tone: "warn" };
  }
}

/** A link's state colour: green good, red bad. */
export function linkTone(tone: string): BadgeTone {
  switch (tone) {
    case "ok":
      return "ok";
    case "bad":
      return "err";
    case "warn":
      return "warn";
    default:
      return "neutral";
  }
}

/** How many addresses a group lists. */
export function groupRowCount(g: IPGroup): number {
  return g.sections.reduce((n, s) => n + s.rows.length, 0);
}

/** The total of addresses on the page. */
export function totalRows(groups: IPGroup[]): number {
  return groups.reduce((n, g) => n + groupRowCount(g), 0);
}

const rowText = (r: IPRow) =>
  [r.address, r.interface, r.nf, r.purpose, r.source, r.state].filter(Boolean).join(" ").toLowerCase();

/**
 * filterGroups keeps the rows that match every word of the query (address,
 * interface, function, purpose); a section or group with no rows left goes.
 * A query that matches a group's title or host name keeps the whole group.
 */
export function filterGroups(groups: IPGroup[], query: string): IPGroup[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return groups;
  const out: IPGroup[] = [];
  for (const g of groups) {
    const head = `${g.title} ${g.hostname ?? ""}`.toLowerCase();
    if (words.every((w) => head.includes(w))) {
      out.push(g);
      continue;
    }
    const sections = g.sections
      .map((s) => ({ ...s, rows: s.rows.filter((r) => words.every((w) => rowText(r).includes(w) || s.title.toLowerCase().includes(w))) }))
      .filter((s) => s.rows.length > 0);
    if (sections.length > 0) out.push({ ...g, sections });
  }
  return out;
}

/** filterLinks does the same for the routing links. */
export function filterLinks(links: IPLink[], query: string): IPLink[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return links;
  return links.filter((l) => {
    const text = [l.protocol, l.from_host, l.from_address, l.to_host, l.to_address, l.detail, l.state, l.purpose, l.announces]
      .filter(Boolean)
      .join(" ")
      .toLowerCase();
    return words.every((w) => text.includes(w));
  });
}

/** The summary line under the filter: "42 addresses in 4 groups". */
export function summary(groups: IPGroup[], links: IPLink[]): string {
  const n = totalRows(groups);
  return `${n} ${n === 1 ? "Address" : "Addresses"} in ${groups.length} ${groups.length === 1 ? "Group" : "Groups"}, ${links.length} ${links.length === 1 ? "Link" : "Links"}`;
}

/** How many links are in each tone (the table's legend of health). */
export function linkCounts(links: IPLink[]): { ok: number; warn: number; bad: number; idle: number } {
  const c = { ok: 0, warn: 0, bad: 0, idle: 0 };
  for (const l of links) {
    if (l.tone === "ok" || l.tone === "warn" || l.tone === "bad" || l.tone === "idle") c[l.tone]++;
  }
  return c;
}
