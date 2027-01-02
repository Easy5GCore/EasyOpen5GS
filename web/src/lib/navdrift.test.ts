// The sidebar and GET /api/v1/ui/nav draw one definition (nav.json). This
// fails when a sidebar item has no route or no icon, when AppShell stops
// reading the definition, or when the component grouping drifts from the
// fixture the Go manifest is checked against (internal/api/ui_nav_test.go).
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { groupComponents } from "./componentNav.ts";
import { navDef, navItems } from "./nav.ts";

const web = new URL("../../", import.meta.url);
const read = (p: string) => readFileSync(new URL(p, web), "utf8");
const router = read("src/router.tsx");
const shell = read("src/components/layout/AppShell.tsx");

test("every nav item has a route, a permission string or none, a scope and a known icon", () => {
  const icons = /const navIcons[^=]*=\s*\{([^}]*)\}/s.exec(shell)?.[1] ?? "";
  const known = new Set(icons.split(",").map((x) => x.trim()).filter(Boolean));
  const seen = new Set<string>();
  for (const it of navItems) {
    assert.ok(!seen.has(it.path), `${it.path} twice`);
    seen.add(it.path);
    assert.ok(it.path === "/" || (router.includes(`route("${it.path}"`) || router.includes(`path: "${it.path}"`)), `${it.path} has no route in router.tsx`);
    assert.ok(known.has(it.icon), `${it.path}: icon ${it.icon} is not in AppShell's navIcons`);
    assert.ok(it.scope === "pair" || it.scope === "node", `${it.path}: scope`);
    assert.ok(it.label.length > 0);
  }
  assert.ok(known.has(navDef.componentsIcon));
});

test("AppShell draws the definition and keeps no list of its own", () => {
  assert.match(shell, /navItems\.map\(/);
  assert.match(shell, /navDef\.sections\.map\(/);
  assert.doesNotMatch(shell, /to: "\/health"/);
});

test("the node pages are marked", () => {
  const node = navItems.filter((i) => i.scope === "node").map((i) => i.path);
  for (const p of ["/health", "/services", "/logs", "/system", "/dashboards"]) assert.ok(node.includes(p), p);
  for (const p of ["/core", "/ha", "/subscribers"]) assert.ok(!node.includes(p), p);
});

test("component groups match the shared fixture", () => {
  const fx = JSON.parse(read("src/lib/testdata/nav.fixture.json")) as { components: { name: string; title: string }[]; groups: unknown };
  assert.deepEqual(groupComponents(fx.components), fx.groups);
});
