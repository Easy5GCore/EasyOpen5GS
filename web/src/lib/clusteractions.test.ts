// Run: npm --prefix web test. EasyOpen5GS's Make Active wiring: what this
// core can switch, per pair, why not, and the call each pair's switch makes.
import { test } from "node:test";
import assert from "node:assert/strict";
import { CLUSTER_KINDS, clusterView, makeActiveState, type ClusterHAStatusLike, type ClusterModel } from "./cluster.ts";
import { CORE_NO, coreSwitchCall, coreSwitchCaps, type CoreSwitchIn } from "./clusteractions.ts";

const active: ClusterHAStatusLike = { role: "active", node: "b", peer: { role: "standby", node: "a", health: { ok: true }, attached: true, eligible: true } };
const dnsDone = { state: "done", running: false, pair: { formed: true }, last_error: null } as unknown as CoreSwitchIn["dns"];
const all = (over: Partial<CoreSwitchIn> = {}): CoreSwitchIn => ({ status: active, canHA: true, canDNS: true, dns: dnsDone, ...over });

test("the core switches its own pair and its EasyDNS pair from its active node's page; EasyIMS and the ePDG elsewhere", () => {
  const c = coreSwitchCaps(all());
  assert.deepEqual(c.core, { elsewhere: null, denied: null, block: null });
  assert.deepEqual(c.dns, { elsewhere: null, denied: null, block: null });
  assert.deepEqual(c.ims.elsewhere, CORE_NO.ims);
  assert.deepEqual(c.epdg.elsewhere, CORE_NO.epdg);
  // On the standby's page: neither, from the active node.
  const s = coreSwitchCaps(all({ status: { ...active, role: "standby", node: "a", peer: { ...active.peer, role: "active", node: "b" } } }));
  assert.equal(s.core.elsewhere?.word, "From the Active Node");
  assert.equal(s.dns.elsewhere?.word, "From the Active Node");
  // A single core (no HA status): its EasyDNS pair still switches.
  assert.deepEqual(coreSwitchCaps(all({ status: null })).dns, { elsewhere: null, denied: null, block: null });
});

test("the core's Make Active needs the admin role, a standby that can take over and, for EasyDNS, a done setup with a formed pair", () => {
  assert.deepEqual(coreSwitchCaps(all({ canHA: false })).core.denied, CORE_NO.haWrite);
  assert.deepEqual(coreSwitchCaps(all({ canDNS: false })).dns.denied, CORE_NO.dnsManage);
  assert.equal(coreSwitchCaps(all({ status: { ...active, peer: { ...active.peer, eligible: false } } })).core.block?.word, "Standby Not Eligible");
  const dns = (st: object | null | undefined) => coreSwitchCaps(all({ dns: st as CoreSwitchIn["dns"] })).dns;
  assert.deepEqual(dns(null).elsewhere, CORE_NO.dnsNone);
  assert.deepEqual(dns(undefined).block, CORE_NO.dnsReading);
  assert.deepEqual(dns({ state: "done", running: true, pair: { formed: true } }).block, CORE_NO.dnsRunning);
  assert.deepEqual(dns({ state: "failed", running: false, pair: { formed: true } }).block, CORE_NO.dnsNotDone);
  assert.deepEqual(dns({ state: "done", running: false, pair: { formed: false } }).block, CORE_NO.dnsNotPaired);
});

test("on the diagram: Core Node A (standby) enabled, the ePDG and EasyIMS standbys disabled with where to switch them", () => {
  const m: ClusterModel = {
    schema: "easycore.cluster/v1",
    at: "2026-01-01T10:00:00Z",
    reporter: "b",
    pairs: [
      { kind: "core", product: "EasyOpen5GS", state: "ok", paired: true, active: "b", degraded: false, nodes: [{ id: "a", hostname: "c-a", role: "standby", answering: true }, { id: "b", hostname: "c-b", role: "active", answering: true }], health: { link_up: true, heartbeat_up: true, replication_ok: true }, source: "local" },
      { kind: "ims", product: "EasyIMS", state: "ok", paired: true, active: "a", degraded: false, nodes: [{ id: "a", hostname: "i-a", role: "active" }, { id: "b", hostname: "i-b", role: "standby" }], source: "link" },
      { kind: "epdg", product: "EasyCore-ePDG", state: "ok", paired: true, active: "b", degraded: false, nodes: [{ id: "a", hostname: "e-a", role: "standby", answering: true }, { id: "b", hostname: "e-b", role: "active", answering: true }], source: "poll" },
      { kind: "dns", product: "EasyDNS", state: "ok", paired: true, active: "b", degraded: false, nodes: [{ id: "a", hostname: "d-a", role: "standby", answering: true }, { id: "b", hostname: "d-b", role: "active", answering: true }], source: "owner" },
    ],
  };
  const v = clusterView(m, Date.parse("2026-01-01T10:00:03Z"));
  const caps = coreSwitchCaps(all());
  const at = (kind: string, id: "a" | "b") => {
    const p = v.pairs.find((x) => x.kind === kind)!;
    const r = makeActiveState(p, p.nodes.find((n) => n.id === id)!, caps[p.kind]);
    return r.enabled ? "enabled" : `${r.label}${r.word ? `: ${r.word}` : ""}`;
  };
  assert.deepEqual(
    CLUSTER_KINDS.map((k) => [k, at(k, "a"), at(k, "b")]),
    [
      ["core", "enabled", "Active Now"],
      ["ims", "Active Now", "Make Active: Switch in EasyIMS"],
      ["epdg", "Make Active: Use the ePDG's CLI", "Active Now"],
      ["dns", "enabled", "Active Now"],
    ],
  );
});

test("each pair's Make Active calls its own switchover: the core's POST /ha/switchover, EasyDNS's through the core; no other", async () => {
  const called: string[] = [];
  const calls = {
    ha: async () => (called.push("POST /ha/switchover"), { accepted: true, reason: "" }),
    easydns: async () => (called.push("POST /easydns/switchover"), { accepted: false, reason: "not paired" }),
  };
  assert.deepEqual(await coreSwitchCall("core", calls), { accepted: true, reason: "" });
  assert.deepEqual(await coreSwitchCall("dns", calls), { accepted: false, reason: "not paired" });
  await assert.rejects(coreSwitchCall("ims", calls));
  await assert.rejects(coreSwitchCall("epdg", calls));
  assert.deepEqual(called, ["POST /ha/switchover", "POST /easydns/switchover"]);
});

test("every reason the core's wiring gives is explained", () => {
  for (const [k, r] of Object.entries(CORE_NO)) {
    assert.ok(r.word.length <= 24 && /^[A-Z]/.test(r.word), k);
    assert.ok(r.why.endsWith(".") && r.why.length > r.word.length + 10, k);
  }
});
