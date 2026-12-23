// Run: npm --prefix web test. The cluster diagram's model: four pairs, both
// nodes of each always drawn, the floating addresses on their holder, This
// Host, the pairs' own lines and their links to the core.
// SHARED FILE: byte-identical in EasyOpen5GS, EasyIMS and EasyDNS (see cluster.ts).
import { test } from "node:test";
import assert from "node:assert/strict";
import { ageWords, CLUSTER_KINDS, clusterView, pairLines, pairsOf, roleView, type ClusterModel, type ClusterPair } from "./cluster.ts";

const AT = "2026-01-01T10:00:00Z";
const NOW = Date.parse(AT) + 3000;

function fixture(): ClusterModel {
  return {
    schema: "easycore.cluster/v1",
    at: AT,
    reporter: "b",
    pairs: [
      {
        kind: "core",
        product: "EasyOpen5GS",
        name: "CORE-00101",
        state: "ok",
        paired: true,
        active: "b",
        degraded: false,
        floating: [1, 2, 3, 4, 5, 6, 7, 8].map((i) => ({ address: `192.0.2.${10 + i}`, purpose: "core-nf", holder: "b" })),
        nodes: [
          { id: "a", hostname: "CORE-00101", management: "198.51.100.10", transit: "203.0.113.10", loopback: "192.0.2.100", link: "192.0.2.200", role: "standby", answering: true, version: "v1" },
          { id: "b", hostname: "CORE-00101-B", management: "198.51.100.11", transit: "203.0.113.11", loopback: "192.0.2.101", link: "192.0.2.201", role: "active", answering: true, version: "v1" },
        ],
        health: { link_up: true, heartbeat_up: true, replication_ok: true, replication_lag_seconds: 0, last_pulse: AT },
        source: "local",
        at: AT,
      },
      {
        kind: "ims",
        product: "EasyIMS",
        name: "IMS-00101",
        state: "ok",
        paired: true,
        active: "a",
        degraded: false,
        floating: [{ address: "192.0.2.40", purpose: "ims", holder: "a" }],
        nodes: [
          { id: "a", hostname: "IMS-00101", role: "active" },
          { id: "b", hostname: "IMS-00101-B", role: "standby" },
        ],
        health: { link_up: true, heartbeat_up: true, replication_ok: true, last_pulse: AT },
        source: "link",
        at: AT,
      },
      {
        kind: "epdg",
        product: "EasyCore-ePDG",
        state: "unknown",
        paired: false,
        degraded: false,
        reason: "the ePDG nodes' management addresses are not set",
        floating: [],
        nodes: [],
        source: "none",
      },
      {
        kind: "dns",
        product: "EasyDNS",
        name: "DNS-00101",
        state: "ok",
        paired: true,
        active: "a",
        degraded: false,
        floating: [
          { address: "192.0.2.60", purpose: "dns-auth", holder: "a" },
          { address: "192.0.2.61", purpose: "dns-recursive", holder: "a" },
        ],
        nodes: [
          { id: "a", hostname: "DNS-00101", ns_name: "ns1.dns.example.net.", role: "active", answering: true },
          { id: "b", hostname: "DNS-00101-B", ns_name: "ns2.dns.example.net.", role: "standby", answering: true },
        ],
        health: { heartbeat_up: true, last_pulse: AT },
        source: "owner",
        at: AT,
      },
    ],
  };
}

test("every pair is drawn, in order, each with both nodes", () => {
  const v = clusterView(fixture(), NOW, { kind: "dns", node: "b" });
  assert.deepEqual(
    v.pairs.map((p) => p.kind),
    CLUSTER_KINDS,
  );
  for (const p of v.pairs) assert.deepEqual(
    p.nodes.map((n) => n.title),
    ["Node A", "Node B"],
  );
  // A pair the model does not carry, or no model at all: both boxes, greyed, Unknown.
  const none = clusterView(null, NOW);
  assert.equal(none.pairs.length, 4);
  for (const p of none.pairs) {
    assert.equal(p.stateWord, "Unknown");
    for (const n of p.nodes) {
      assert.equal(n.greyed, true);
      assert.equal(n.roleWord, "Unknown");
      assert.equal(n.empty, false);
    }
  }
  const partial = pairsOf({ schema: "easycore.cluster/v1", at: AT, reporter: "", pairs: [fixture().pairs![3], fixture().pairs![0]] });
  assert.deepEqual(
    partial.map((p) => [p.kind, p.state]),
    [
      ["core", "ok"],
      ["ims", "unknown"],
      ["epdg", "unknown"],
      ["dns", "ok"],
    ],
  );
});

test("the floating addresses sit on their holder; the other node says who holds them", () => {
  const v = clusterView(fixture(), NOW);
  const [a, b] = v.pairs[0].nodes;
  assert.equal(b.holds, true);
  assert.equal(b.floatCount, 8);
  assert.equal(b.pills.length, 6);
  assert.equal(b.pillsMore, 2);
  assert.equal(v.pairs[0].twoCol, true);
  assert.equal(a.holds, false);
  assert.equal(a.pillNote, "None: Node B Holds Them");
  // Mixed purposes: one per row, with the purpose written.
  const dns = v.pairs[3];
  assert.equal(dns.twoCol, false);
  assert.deepEqual(
    dns.nodes[0].pills.map((p) => p.purpose),
    ["Authoritative", "Recursive"],
  );
  assert.ok(dns.nodes[0].rows.some((r) => r.k === "NS Name" && r.v === "ns1.dns.example.net."));
});

test("This Host is the node the page is served from, and only that one", () => {
  const v = clusterView(fixture(), NOW, { kind: "ims", node: "b" });
  const here = v.pairs.flatMap((p) => p.nodes.filter((n) => n.here).map((n) => `${p.kind}:${n.id}`));
  assert.deepEqual(here, ["ims:b"]);
  assert.deepEqual(
    clusterView(fixture(), NOW).pairs.flatMap((p) => p.nodes.filter((n) => n.here)),
    [],
  );
});

test("roles: active green, standby blue, a node that does not answer is down", () => {
  assert.deepEqual(roleView("active"), { word: "Active", tone: "ok" });
  assert.deepEqual(roleView("standby"), { word: "Standby", tone: "standby" });
  assert.deepEqual(roleView("single"), { word: "Single", tone: "ok" });
  assert.deepEqual(roleView("active", false), { word: "Down", tone: "err" });
  assert.deepEqual(roleView(""), { word: "Unknown", tone: "neutral" });
  const m = fixture();
  m.pairs![3].nodes![1].answering = false;
  const n = clusterView(m, NOW).pairs[3].nodes[1];
  assert.equal(n.roleWord, "Down");
  assert.equal(n.attach, "down");
});

test("the pair lines: ha0 link, heartbeat and replication from the active node", () => {
  const core = clusterView(fixture(), NOW).pairs[0].lines;
  assert.deepEqual(
    core.map((l) => [l.key, l.detail, l.tone, l.arrow]),
    [
      ["link", "Up", "ok", ""],
      ["heartbeat", "Up", "ok", ""],
      ["replication", "A <- B, In Step", "ok", "up"],
    ],
  );
  assert.equal(core[1].pulseKey, AT);
  // EasyDNS reports no link and no replication: the link is not reported, there is no replication line.
  const dns = clusterView(fixture(), NOW).pairs[3].lines;
  assert.deepEqual(
    dns.map((l) => [l.key, l.detail, l.tone]),
    [
      ["link", "Not Reported", "neutral"],
      ["heartbeat", "Up", "ok"],
    ],
  );
  const down: ClusterPair = { ...fixture().pairs![1], health: { link_up: false, heartbeat_up: false, replication_ok: false, replication_lag_seconds: 12 } };
  assert.deepEqual(
    pairLines(down, "ims", true).map((l) => [l.detail, l.tone, l.dashed]),
    [
      ["Down", "err", true],
      ["Lost", "err", true],
      ["A -> B, 12 s Behind", "err", true],
    ],
  );
  const single: ClusterPair = { ...fixture().pairs![1], paired: false, nodes: [{ id: "a", role: "single" }] };
  assert.deepEqual(
    pairLines(single, "ims", true).map((l) => l.detail),
    ["Single Node"],
  );
});

test("a single node keeps an empty Node B box", () => {
  const m = fixture();
  m.pairs![0] = { ...m.pairs![0], paired: false, active: "a", nodes: [{ id: "a", hostname: "CORE-00101", role: "single" }], health: null, floating: [{ address: "192.0.2.11", purpose: "core-nf", holder: "a" }] };
  const v = clusterView(m, NOW, { kind: "core", node: "a" });
  const [a, b] = v.pairs[0].nodes;
  assert.equal(a.roleWord, "Single");
  assert.equal(a.here, true);
  assert.equal(a.holds, true);
  assert.equal(b.empty, true);
  assert.equal(b.subtitle, "No Standby: Single Node");
  const bgp = v.links.find((l) => l.key === "bgp")!;
  assert.deepEqual(
    bgp.bundles.map((x) => [x.node, x.live]),
    [["a", true]],
  );
});

test("the links to the core: BGP live from the active core node, the ePDG not known, EasyDNS fed", () => {
  const v = clusterView(fixture(), NOW);
  const by = Object.fromEntries(v.links.map((l) => [l.key, l]));
  assert.deepEqual(
    by.bgp.bundles.map((b) => [b.node, b.up, b.live]),
    [
      ["a", true, false],
      ["b", true, true],
    ],
  );
  assert.ok(by.bgp.lines.includes("Live: Node B To EasyIMS A"));
  assert.equal(by.epdg.tone, "neutral");
  assert.equal(by.epdg.dashed, true);
  assert.equal(by.dns.up, true);
  assert.equal(by.dns.pulseKey, AT);
  const m = fixture();
  m.pairs![3] = { kind: "dns", product: "EasyDNS", state: "absent", paired: false, degraded: false, floating: [], nodes: [], source: "none" };
  m.pairs![1].state = "down";
  const w = Object.fromEntries(clusterView(m, NOW).links.map((l) => [l.key, l]));
  assert.equal(w.dns.title, "EasyDNS: Not Set Up");
  assert.equal(w.bgp.tone, "err");
  assert.equal(w.bgp.up, false);
});

test("the words around the picture", () => {
  const v = clusterView(fixture(), NOW);
  assert.equal(v.footer, "Cluster View: From Core Node B, 3 s Ago");
  assert.equal(v.transit, "L3 Transit - OSPF");
  assert.equal(v.pairs[1].source, "Read: The Link Heartbeat, 3 s Ago");
  assert.equal(v.pairs[2].reason, "The ePDG nodes' management addresses are not set");
  assert.equal(v.pairs[2].source, "Read: Nothing to Read");
  assert.equal(ageWords(AT, Date.parse(AT) + 500), "Now");
  assert.equal(ageWords(AT, Date.parse(AT) + 300_000), "5 Min Ago");
  assert.equal(ageWords("", NOW), "");
  // No " · " separators anywhere in the words.
  const words = JSON.stringify(v);
  assert.equal(words.includes(" · "), false);
});
