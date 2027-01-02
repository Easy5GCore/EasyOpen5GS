// The page sections of every page that has a second vertical navbar (sections.json is the one list: the navbar, the
// router's ?tab= validators read it).
import raw from "./sections.json" with { type: "json" };
import type { SectionItem } from "./sectionnav.ts";

export interface SectionDef {
  id: string;
  label: string;
  group?: string;
  flow?: boolean;
  permission?: string;
}
export interface PageSections {
  title: string;
  parent?: string;
  sections: SectionDef[];
}

export const sectionPages = raw.pages as Record<string, PageSections>;

/** pageSections: the navbar items of a page, with the ones the page hides (no permission, feature off, no job yet),
 * and the badges it shows, applied. */
export function pageSections<T extends string = string>(
  route: string,
  opts: { hidden?: readonly string[]; badge?: Record<string, string | number | undefined> } = {},
): SectionItem<T>[] {
  const page = sectionPages[route];
  if (!page) throw new Error(`no sections for ${route}`);
  return page.sections.map((s) => ({
    id: s.id as T,
    label: s.label,
    group: s.group,
    hidden: opts.hidden?.includes(s.id) || undefined,
    badge: opts.badge?.[s.id],
  }));
}

/** sectionIds: a page's ids, the default first. */
export function sectionIds(route: string): string[] {
  return (sectionPages[route]?.sections ?? []).map((s) => s.id);
}

/** validateTabSearch: a router validator that keeps a known ?tab= (the default section needs none). */
export function validateTabSearch(route: string): (s: Record<string, unknown>) => { tab?: string } {
  const ids = sectionIds(route);
  return (s) => (typeof s.tab === "string" && ids.includes(s.tab) && s.tab !== ids[0] ? { tab: s.tab } : {});
}

/** validateConfigSearch: a component page keeps a known ?tab= (the chrony page's views, Settings and Advanced). */
export function validateConfigSearch(s: Record<string, unknown>): { tab?: string } {
  const ids = new Set([...sectionIds("/config/chrony"), ...sectionIds("/config/$component")]);
  return typeof s.tab === "string" && ids.has(s.tab) ? { tab: s.tab } : {};
}
