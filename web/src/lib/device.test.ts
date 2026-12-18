// Run: npm --prefix web test. The device label of a SIM.
import { test } from "node:test";
import assert from "node:assert/strict";
import { deviceOf } from "./device.ts";

test("deviceOf reads the TAC and software version from an IMEISV", () => {
  const d = deviceOf("3555550100000112");
  assert.equal(d?.label, "TAC 35555501");
  assert.match(d?.tip ?? "", /software version 12/);
  assert.match(d?.tip ?? "", /Stored by the core/);
});

test("deviceOf prefers the live PEI over the stored value", () => {
  const d = deviceOf("3555550100000112", "imeisv-3555550200000199");
  assert.equal(d?.label, "TAC 35555502");
  assert.match(d?.tip ?? "", /now/);
});

test("deviceOf is empty without a usable identity", () => {
  assert.equal(deviceOf("", ""), undefined);
  assert.equal(deviceOf("1234", undefined), undefined);
  assert.equal(deviceOf("", "mac-00:11:22:33:44:55"), undefined);
});
