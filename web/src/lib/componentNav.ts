/**
 * How the Components section of the sidebar is organised, as EasyIMS's
 * lib/componentNav: the component list comes from the server (the catalog of
 * managed components); this only groups it into subgroups by role and gives
 * the network functions their bare 3GPP acronym (the role words are in the
 * page header).
 */

export type NavSub = { key: string; title: string; members: string[] };

/** Sidebar subgroups, in order, with their components in order. A component
 * no subgroup lists shows in "Other" at the end. */
export const componentSubgroups: NavSub[] = [
  { key: "access", title: "Access & mobility", members: ["mme", "amf"] },
  { key: "sessions", title: "Sessions & user plane", members: ["smf", "upf", "sgwc", "sgwu"] },
  { key: "subscriber", title: "Subscriber data & policy", members: ["hss", "udm", "udr", "ausf", "pcrf", "pcf"] },
  { key: "framework", title: "Service framework", members: ["nrf", "scp", "nssf", "bsf"] },
  { key: "stores", title: "Diameter & data stores", members: ["freediameter", "mongod", "mariadb"] },
  { key: "platform", title: "Platform", members: ["dns", "bind", "hosts", "chrony", "prometheus", "monitoring", "grafana"] },
];

/** Components with a page of their own instead of a sidebar entry: BIND
 * ("dns") is the DNS page's Core BIND (Local) tab, and its files open from
 * there (/config/dns stays). */
export const navHidden = new Set(["dns"]);

/** The network functions: their nav title is the acronym alone. */
const nfs = new Set(componentSubgroups.slice(0, 4).flatMap((s) => s.members));

/** navTitle is the sidebar title of a component: "SMF (PGW-C)" → "SMF". */
export function navTitle(name: string, title: string): string {
  if (!nfs.has(name)) return title;
  const short = title.replace(/\s*\(.*\)\s*$/, "").trim();
  return short || title;
}

export type NavEntry = { name: string; title: string };
export type NavGroupModel = { key: string; title: string; entries: NavEntry[] };

/** The sidebar's subgroups for the given components; empty subgroups are left
 * out. */
export function groupComponents(comps: { name: string; title: string }[]): NavGroupModel[] {
  comps = comps.filter((c) => !navHidden.has(c.name));
  const byName = new Map(comps.map((c) => [c.name, c]));
  const out: NavGroupModel[] = [];
  const known = new Set(componentSubgroups.flatMap((s) => s.members));
  const other = comps.map((c) => c.name).filter((n) => !known.has(n));
  for (const sub of [...componentSubgroups, { key: "other", title: "Other", members: other }]) {
    const entries = sub.members
      .filter((n) => byName.has(n))
      .map((n) => ({ name: n, title: navTitle(n, byName.get(n)!.title) }));
    if (entries.length) out.push({ key: sub.key, title: sub.title, entries });
  }
  return out;
}
