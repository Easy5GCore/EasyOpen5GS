// Run: npm --prefix web test. The device label of a SIM.
import { test } from "node:test";
import assert from "node:assert/strict";
import { deviceOf, indexNames, type DevicesView } from "./device.ts";

const view = (over: Partial<DevicesView["source"]> = {}): DevicesView => ({
  devices: [{ imsi: "001010000000001", name: "iPhone · iOS 27.3", tac: "35027005", registered: true, last_seen: "2026-12-18T10:00:00Z", source: "ims.example.net" }],
  tacs: [{ tac: "35027005", name: "iPhone", last_seen: "2026-12-18T10:00:00Z", source: "ims.example.net" }],
  source: { name: "ims.example.net", link: "linked", stale: false, ...over },
});

test("deviceOf reads the TAC and software version from an IMEISV", () => {
  const d = deviceOf("3555550100000112");
  assert.equal(d?.label, "TAC 35555501");
  assert.equal(d?.named, false);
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

test("deviceOf shows the name EasyIMS reported for the IMSI", () => {
  const d = deviceOf("3502700512345601", undefined, indexNames(view()), "001010000000001");
  assert.equal(d?.label, "iPhone · iOS 27.3");
  assert.equal(d?.named, true);
  assert.equal(d?.stale, false);
  assert.match(d?.tip ?? "", /From EasyIMS \(ims.example.net\), SIP registration, last seen 2026-12-18 10:00 UTC/);
  assert.match(d?.tip ?? "", /IMEISV 3502700512345601/);
  assert.match(d?.tip ?? "", /TAC 35027005, software version 01/);
});

test("deviceOf names another SIM by its TAC", () => {
  const d = deviceOf("3502700599999900", undefined, indexNames(view()), "001010000000009");
  assert.equal(d?.label, "iPhone");
  assert.match(d?.tip ?? "", /another SIM with TAC 35027005/);
});

test("deviceOf falls back to the TAC for a SIM and a TAC EasyIMS does not know", () => {
  const d = deviceOf("3555550100000112", undefined, indexNames(view()), "001010000000009");
  assert.equal(d?.label, "TAC 35555501");
  assert.match(d?.tip ?? "", /No name yet/);
});

test("deviceOf names a SIM the core has no IMEISV for, from EasyIMS's TAC", () => {
  const d = deviceOf("", undefined, indexNames(view()), "001010000000001");
  assert.equal(d?.label, "iPhone · iOS 27.3");
  assert.match(d?.tip ?? "", /TAC 35027005 \(from EasyIMS/);
});

test("deviceOf marks the names stale when the link is gone or silent", () => {
  const gone = deviceOf("", undefined, indexNames(view({ link: "unlinked", stale: true })), "001010000000001");
  assert.equal(gone?.stale, true);
  assert.match(gone?.tip ?? "", /Stale: the link to EasyIMS is removed/);
  const quiet = deviceOf("", undefined, indexNames(view({ link: "unreachable", stale: true })), "001010000000001");
  assert.match(quiet?.tip ?? "", /not answering/);
  // A TAC fallback is never marked stale: it is the core's own fact.
  assert.equal(deviceOf("3555550100000112", undefined, indexNames(view({ stale: true })), "001010000000009")?.stale, false);
});
