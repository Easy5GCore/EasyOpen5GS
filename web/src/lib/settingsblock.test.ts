// Run: npm --prefix web test.
import { test } from "node:test";
import assert from "node:assert/strict";
import { blockSummary, isBlockRow } from "./settingsblock.ts";

test("server-marked blocks are block rows", () => {
  // upf.pfcp.client in the EasyCore 2.8 render: "client:" with its keys commented out.
  assert.equal(isBlockRow({ kind: "yaml", type: "block", value: "" }), true);
});

test("an empty catalog block is a block row even unmarked", () => {
  assert.equal(isBlockRow({ kind: "yaml", type: "string", value: "" }, { type: "section" }), true);
  assert.equal(isBlockRow({ kind: "yaml", type: "string", value: "  " }, { type: "section" }), true);
});

test("a block that holds a value keeps its value box", () => {
  // hss.freeDiameter: a block that also takes a file path.
  assert.equal(isBlockRow({ kind: "yaml", type: "string", value: "/etc/freeDiameter/hss.conf" }, { type: "section" }), false);
});

test("plain settings are not block rows", () => {
  assert.equal(isBlockRow({ kind: "yaml", type: "string", value: "" }, { type: "string" }), false);
  assert.equal(isBlockRow({ kind: "yaml", type: "string", value: "" }), false);
  assert.equal(isBlockRow({ kind: "ini", type: "string", value: "" }, { type: "section" }), false);
});

test("the summary names the block", () => {
  assert.match(blockSummary("yaml:mme.time"), /mme\.time/);
  assert.match(blockSummary("yaml:sgwu.pfcp.client#1"), /sgwu\.pfcp\.client in|sgwu\.pfcp\.client,|sgwu\.pfcp\.client /);
});
