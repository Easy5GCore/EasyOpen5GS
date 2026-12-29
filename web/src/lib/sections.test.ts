// The page sections (sections.json) are drawn by the pages' second vertical navbar and validated by the router.
// This fails when they drift apart.
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { test } from "node:test";
import { tabOrder, tabs as dnsTabs } from "./dnspage.ts";
import { HA_ALL_TABS, HA_TAB_LABELS } from "./hapage.ts";
import { validateIPerfSearch } from "./iperf.ts";
import { navItems } from "./nav.ts";
import { networkTabs, validateNetworkSearch } from "./networktabs.ts";
import { SYSTEM_TABS } from "./routesearch.ts";
import { sectionIds, sectionPages, validateConfigSearch, validateTabSearch } from "./sections.ts";
import { validateSpeedSearch } from "./speedtests.ts";

const web = new URL("../../", import.meta.url);
const read = (p: string) => readFileSync(new URL(p, web), "utf8");
const router = read("src/router.tsx");
const routes = readdirSync(new URL("src/routes/", web)).filter((f) => f.endsWith(".tsx"));

test("every page with sections is in the sidebar, has unique ids and a Title Case label", () => {
  const paths = new Set(navItems.map((i) => i.path));
  for (const [page, pg] of Object.entries(sectionPages)) {
    assert.ok(page.startsWith("/config/") || paths.has(pg.parent ?? page), `${page} is not in nav.json`);
    const ids = pg.sections.map((s) => s.id);
    assert.equal(new Set(ids).size, ids.length, `${page}: ids twice`);
    assert.ok(pg.sections.length >= 2, page);
    assert.ok(!pg.sections[0].flow, `${page}: the default section is not a flow step`);
    for (const s of pg.sections) assert.match(s.label, /^(iperf3 )?[A-Z0-9]/, `${page}/${s.id}: ${s.label}`);
  }
});

test("each page draws its sections from the list, once", () => {
  for (const page of Object.keys(sectionPages)) {
    if (page.startsWith("/config/")) {
      assert.ok(read("src/routes/component.tsx").includes(`'${page}'`), `${page}: component.tsx`);
      continue;
    }
    const hits = routes.filter((f) => new RegExp(`pageSections<[^>]*>\\(["']${page}["']`).test(read(`src/routes/${f}`)));
    assert.equal(hits.length, 1, `${page}: drawn by ${hits.join(", ") || "no page"}`);
  }
});

test("the router keeps a section's ?tab= for every page", () => {
  const own: Record<string, (s: Record<string, unknown>) => { tab?: string }> = {
    "/network": validateNetworkSearch,
    "/speedtests": validateSpeedSearch,
    "/speedtests/iperf": validateIPerfSearch,
  };
  for (const [page, pg] of Object.entries(sectionPages)) {
    if (page.startsWith("/config/")) {
      assert.ok(router.includes("validateConfigSearch"), "the component route keeps ?tab=");
      for (const s of pg.sections) assert.equal(validateConfigSearch({ tab: s.id }).tab, s.id, `${page}?tab=${s.id}`);
      continue;
    }
    const check = own[page] ?? (router.includes(`validateTabSearch("${page}")`) ? validateTabSearch(page) : undefined);
    if (!check) {
      assert.ok(["/system", "/logs", "/dns", "/ha"].includes(page), `${page} has no ?tab= validator`);
      continue;
    }
    pg.sections.forEach((s, i) => {
      if (s.flow) return;
      const kept = check({ tab: s.id }).tab;
      assert.equal(kept, i === 0 ? undefined : s.id, `${page}?tab=${s.id}`);
    });
  }
});

test("the pages' own lists say what sections.json says", () => {
  assert.deepEqual(networkTabs.map((t) => [t.key, t.label.toLowerCase()]), sectionPages["/network"].sections.map((s) => [s.id, s.label.toLowerCase()]));
  assert.deepEqual(HA_ALL_TABS, sectionIds("/ha"));
  for (const t of HA_ALL_TABS) assert.equal(HA_TAB_LABELS[t], sectionPages["/ha"].sections.find((s) => s.id === t)?.label, t);
  assert.deepEqual(tabOrder, sectionIds("/dns"));
  for (const t of tabOrder) assert.equal(dnsTabs[t].title, sectionPages["/dns"].sections.find((s) => s.id === t)?.label, t);
  for (const id of sectionIds("/system")) assert.ok((SYSTEM_TABS as string[]).includes(id), id);
  assert.deepEqual(sectionIds("/logs"), ["live", "shipping"]);
});
