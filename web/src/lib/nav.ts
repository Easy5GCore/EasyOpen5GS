// The sidebar's definition (lib/nav.json): one source for AppShell's sidebar
// and for GET /api/v1/ui/nav, which EasyManager reads to draw this product's
// tree. navdrift.test.ts checks that the two agree.
import def from "./nav.json" with { type: "json" };

export type NavDefItem = {
  path: string;
  label: string;
  icon: string;
  permission?: string;
  scope: "pair" | "node";
  exact?: boolean;
};
export type NavDefSection = { id: string; title: string; items: NavDefItem[] };
export type NavDefGroup = { key: string; title: string; members: string[] };
export type NavDef = {
  sections: NavDefSection[];
  componentGroups: NavDefGroup[];
  componentsHidden: string[];
  componentsIcon: string;
};

export const navDef = def as unknown as NavDef;
export const navItems: NavDefItem[] = navDef.sections.flatMap((s) => s.items);
