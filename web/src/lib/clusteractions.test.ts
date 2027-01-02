// Run: npm --prefix web test. EasyOpen5GS's Make Active wiring: every pair
// switches from this core, through its own POST /ha/cluster/switchover.
import { test } from "node:test";
import assert from "node:assert/strict";
import { CLUSTER_KINDS, SWITCH_NO, type ClusterHAStatusLike } from "./cluster.ts";
import { coreSwitchCall, coreSwitchCaps, OWN_PAIR } from "./clusteractions.ts";

const active = (eligible = true): ClusterHAStatusLike => ({ role: "active", node: "b", peer: { role: "standby", node: "a", health: { ok: true }, attached: true, eligible } });

test("the core's page switches every pair; ha.write for all; its own HA status rules the core pair only", () => {
  assert.equal(OWN_PAIR, "core");
  const c = coreSwitchCaps(active(), true);
  for (const k of CLUSTER_KINDS) assert.deepEqual(c[k], { denied: null, block: null }, k);
  const ne = coreSwitchCaps(active(false), true);
  assert.equal(ne.core.block?.word, "Standby Not Eligible");
  for (const k of ["ims", "epdg", "dns"] as const) assert.equal(ne[k].block, null, k);
  // On the standby's page (or a single core) nothing local stands against it: the backend decides.
  assert.deepEqual(coreSwitchCaps({ ...active(), role: "standby" }, true).core, { denied: null, block: null });
  assert.deepEqual(coreSwitchCaps(null, true).core, { denied: null, block: null });
  for (const k of CLUSTER_KINDS) assert.deepEqual(coreSwitchCaps(null, false)[k].denied, SWITCH_NO.admin, k);
});

test("each pair's Make Active calls this core's POST /ha/cluster/switchover with the pair and the node", async () => {
  const sent: unknown[] = [];
  const call = coreSwitchCall(async (path, body) => (sent.push([path, body]), { accepted: body.pair !== "dns", reason: body.pair === "dns" ? "peer not caught up" : "" }));
  assert.deepEqual(await call("core", "a"), { accepted: true, reason: "" });
  assert.deepEqual(await call("dns", "a"), { accepted: false, reason: "peer not caught up" });
  await call("ims", "b");
  await call("epdg", "a");
  assert.deepEqual(sent, [
    ["/ha/cluster/switchover", { pair: "core", node: "a" }],
    ["/ha/cluster/switchover", { pair: "dns", node: "a" }],
    ["/ha/cluster/switchover", { pair: "ims", node: "b" }],
    ["/ha/cluster/switchover", { pair: "epdg", node: "a" }],
  ]);
});
