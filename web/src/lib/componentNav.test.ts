// Run: npm --prefix web test. The sidebar's component subgroups.
import { test } from "node:test";
import assert from "node:assert/strict";
import { componentSubgroups, groupComponents, navTitle } from "./componentNav.ts";

const names = ["mme", "amf", "smf", "upf", "sgwc", "sgwu", "hss", "pcrf", "nrf", "ausf", "freediameter", "mongod", "chrony", "grafana", "newthing"];
const comps = names.map((n) => ({ name: n, title: n === "smf" ? "SMF (PGW-C)" : n }));

test("places every component exactly once", () => {
  const all = groupComponents(comps).flatMap((g) => g.entries.map((e) => e.name));
  assert.deepEqual([...all].sort(), [...names].sort());
});

test("puts unknown components in Other and skips empty groups", () => {
  assert.deepEqual(groupComponents([{ name: "newthing", title: "x" }]).map((g) => g.key), ["other"]);
  assert.equal(groupComponents(comps).at(-1)?.key, "other");
  assert.ok(componentSubgroups.length >= 6);
});

test("network functions get their bare acronym", () => {
  assert.equal(navTitle("smf", "SMF (PGW-C)"), "SMF");
  assert.equal(navTitle("nrf", "NRF (NF repository)"), "NRF");
  assert.equal(navTitle("dns", "DNS (BIND)"), "DNS (BIND)");
  assert.equal(groupComponents(comps)[1].entries[0].title, "SMF");
});

test("BIND has the DNS page instead of a sidebar entry", () => {
  const g = groupComponents([...comps, { name: "dns", title: "DNS (BIND)" }]);
  assert.ok(!g.flatMap((x) => x.entries.map((e) => e.name)).includes("dns"));
});
