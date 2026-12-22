// Run: npm --prefix web test. The IP Information tab's grouping, filter and colours.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { filterGroups, filterLinks, groupRowCount, linkCounts, linkTone, roleBadge, summary, totalRows } from "./ipinfo.ts";
import type { IPGroup, IPLink } from "./ipinfo.ts";

const groups: IPGroup[] = [
  {
    kind: "host",
    title: "Node A",
    hostname: "core-a.example.net",
    role: "standby",
    sections: [
      {
        title: "Host Addresses",
        rows: [
          { address: "192.0.2.21", interface: "eth0", purpose: "Management: web UI", source: "Pair Identity" },
          { address: "198.51.100.241/32", interface: "ha0", purpose: "Pair link (WireGuard ha0)", source: "Pair Identity" },
        ],
      },
      { title: "NF Metrics", rows: [{ address: "127.0.9.8:9090", nf: "AMF", purpose: "Prometheus scrape endpoint for the AMF", source: "Core Plan" }] },
    ],
  },
  {
    kind: "floating",
    title: "Service Addresses (Floating)",
    sections: [{ title: "AMF", rows: [{ address: "198.51.100.2/32", nf: "AMF", purpose: "AMF: NGAP (N2) from gNBs over SCTP 38412", source: "Core Plan", state: "Held by Node B" }] }],
  },
];

const links: IPLink[] = [
  { kind: "pair", protocol: "WireGuard", from_host: "Node A", from_address: "198.51.100.241/32", to_host: "Node B", to_address: "198.51.100.231/32", detail: "ha0", state: "Up", tone: "ok", purpose: "Pair link", source: "Heartbeat" },
  { kind: "bgp", protocol: "BGP", from_host: "Node B", from_address: "198.51.100.230/32", to_host: "EasyIMS", to_address: "198.51.100.77/32", detail: "AS: 65030 to 65010", state: "Idle", tone: "bad", purpose: "UE pools only", source: "Routing" },
];

test("the role badge: Active green, Standby blue", () => {
  assert.deepEqual(roleBadge("active"), { label: "Active", tone: "ok" });
  assert.deepEqual(roleBadge("standby"), { label: "Standby", tone: "accent" });
  assert.equal(roleBadge("single").label, "Single Node");
  assert.equal(roleBadge(undefined).tone, "warn");
});

test("link states: green good, red bad", () => {
  assert.equal(linkTone("ok"), "ok");
  assert.equal(linkTone("bad"), "err");
  assert.equal(linkTone("warn"), "warn");
  assert.equal(linkTone("idle"), "neutral");
});

test("row counts and the summary line", () => {
  assert.equal(groupRowCount(groups[0]!), 3);
  assert.equal(totalRows(groups), 4);
  assert.equal(summary(groups, links), "4 Addresses in 2 Groups, 2 Links");
  assert.equal(summary([groups[1]!], [links[0]!]), "1 Address in 1 Group, 1 Link");
  assert.deepEqual(linkCounts(links), { ok: 1, warn: 0, bad: 1, idle: 0 });
});

test("filter keeps matching rows, sections and groups", () => {
  assert.equal(filterGroups(groups, "  "), groups);
  const f = filterGroups(groups, "amf");
  assert.deepEqual(f.map((g) => g.title), ["Node A", "Service Addresses (Floating)"]);
  assert.equal(groupRowCount(f[0]!), 1);
  assert.deepEqual(filterGroups(groups, "198.51.100.241").map((g) => groupRowCount(g)), [1]);
  assert.deepEqual(filterGroups(groups, "ha0 pair").length, 1);
  assert.equal(filterGroups(groups, "nothing like this").length, 0);
  // A title or host name match keeps the whole group.
  assert.equal(groupRowCount(filterGroups(groups, "core-a")[0]!), 3);
  assert.equal(groupRowCount(filterGroups(groups, "node a")[0]!), 3);
});

test("link filter looks at every column", () => {
  assert.equal(filterLinks(links, "").length, 2);
  assert.deepEqual(filterLinks(links, "easyims idle").map((l) => l.kind), ["bgp"]);
  assert.deepEqual(filterLinks(links, "wireguard").map((l) => l.kind), ["pair"]);
});

test("the tab's page has no middle-dot separator and no lowercase-only labels", () => {
  const src = readFileSync(new URL("../components/network/IPInformation.tsx", import.meta.url), "utf8");
  assert.ok(!src.includes(" \u00b7 "), "no middle dot separators");
  const labels = [...src.matchAll(/title="([^"]+)"/g)].map((m) => m[1]!);
  for (const l of labels) assert.notEqual(l, l.toLowerCase(), `label ${l} is lowercase only`);
});
