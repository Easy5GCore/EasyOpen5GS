import assert from "node:assert/strict";
import { test } from "node:test";
import { countByStatus, countsLine, diffNotices, statusInfo, visibleItems, type MockItem } from "./mockrestore.ts";

const item = (id: string, status: string): MockItem => ({ id, group: "files", kind: "file", name: id, status, diffable: true, summary: "" });
const items = [item("a", "changed"), item("b", "added"), item("c", "removed"), item("d", "kept"), item("e", "unchanged"), item("f", "unchanged")];

test("by default only changed, added and removed items show, in the API's order", () => {
  assert.deepEqual(visibleItems(items, false).map((i) => i.id), ["a", "b", "c"]);
  assert.deepEqual(visibleItems(items, true).map((i) => i.id), ["a", "b", "c", "d", "e", "f"]);
});

test("counts per status and the header line", () => {
  assert.deepEqual(countByStatus(items), { added: 1, removed: 1, changed: 1, kept: 1, unchanged: 2 });
  assert.equal(countsLine(items), "1 changed, 1 added, 1 removed, 1 kept, 2 unchanged");
  assert.equal(countsLine([]), "Nothing to compare");
});

test("status colours: added green, removed red, changed amber", () => {
  assert.equal(statusInfo("added").tone, "ok");
  assert.equal(statusInfo("removed").tone, "err");
  assert.equal(statusInfo("changed").tone, "warn");
  assert.equal(statusInfo("odd").label, "odd");
});

test("notices for masked, truncated and binary content", () => {
  assert.deepEqual(diffNotices({ masked: false, truncated: false, note: "" }, true), []);
  const n = diffNotices({ masked: true, truncated: true, note: "" }, false);
  assert.equal(n.length, 3);
  assert.match(n[1], /«secret/);
});
