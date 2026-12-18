// Run: npm --prefix web test. Radio block helpers.
import { test } from "node:test";
import assert from "node:assert/strict";
import { blockActions, blockImpact, blockedRats, isBlocked } from "./ranblock.ts";

const st = (g4: boolean, g5: boolean) => ({ "4g": { blocked: g4 }, "5g": { blocked: g5 } }) as never;

test("buttons: Block / Unblock per RAT, Block all becomes Unblock all only when everything is blocked", () => {
  const labels = (b: never) => blockActions(b, ["4g", "5g"]).map((a) => a.label);
  assert.deepEqual(labels(st(false, false)), ["Block 4G", "Block 5G", "Block all"]);
  assert.deepEqual(labels(st(true, false)), ["Unblock 4G", "Block 5G", "Block all"]);
  assert.deepEqual(labels(st(true, true)), ["Unblock 4G", "Unblock 5G", "Unblock all"]);
  // "Block all" with 4G already blocked only asks for 5G.
  assert.deepEqual(blockActions(st(true, false), ["4g", "5g"])[2].rats, ["5g"]);
  assert.deepEqual(blockActions(st(true, true), ["4g", "5g"])[2].rats, ["4g", "5g"]);
  // A 4G-only core has no 5G button and no "all".
  assert.deepEqual(blockActions(st(false, false), ["4g"]).map((a) => a.label), ["Block 4G"]);
  assert.deepEqual(blockedRats(st(true, true)), ["4g", "5g"]);
  assert.equal(isBlocked(undefined, "4g"), false);
});

test("impact counts the registered phones and lists the radios of the blocked RATs", () => {
  const ran = {
    ues_hidden: false,
    radios: [
      { rat: "4g", id: 50, name: "enb-a", address: "192.0.2.10" },
      { rat: "5g", id: 7, name: "", address: "192.0.2.20" },
    ],
    ues: [
      { rat: "4g", radio_id: 50, mm_state: "registered" },
      { rat: "4g", radio_id: 50, mm_state: "deregistered" },
      { rat: "5g", radio_id: 7, mm_state: "registered" },
      { rat: "wifi", radio_id: 0, mm_state: "registered" },
    ],
  } as never;
  const a = blockImpact(ran, ["4g"]);
  assert.equal(a.phones, 1);
  assert.deepEqual(a.radios, [{ name: "enb-a", address: "192.0.2.10", phones: 1 }]);
  const all = blockImpact(ran, ["4g", "5g"]);
  assert.equal(all.phones, 2);
  assert.equal(all.radios[1].name, "gNB 7");
  assert.equal(blockImpact({ ...(ran as object), ues_hidden: true } as never, ["4g"]).known, false);
});
