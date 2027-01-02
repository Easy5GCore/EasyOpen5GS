// Run: npm --prefix web test. The EasyIMS link helpers.
import { test } from "node:test";
import assert from "node:assert/strict";
import {
  allChecks,
  checkTally,
  heartbeatAge,
  impactInfo,
  linkIDOf,
  linkStateInfo,
  parsePairingLink,
  parseSources,
  peerChecks,
  peerKinds,
  peerStateInfo,
  pendingApprovals,
  remaining,
  scopeTitle,
  type LinkChangeSummary,
  type LinkCheck,
} from "./link.ts";

test("states and impacts have words and fall back safely", () => {
  assert.equal(linkStateInfo("linked").tone, "ok");
  assert.equal(linkStateInfo("overridden").word, "taken over locally");
  assert.equal(linkStateInfo("subscribers_only").word, "linked · subscribers only");
  assert.equal(linkStateInfo(undefined).word, "not linked");
  assert.equal(linkStateInfo("bogus").word, "not linked");
  assert.equal(impactInfo("disruptive").tone, "err");
  assert.match(impactInfo("brief").explain, /PCRF/);
  assert.equal(impactInfo("nope").word, "no impact");
});

test("remaining counts down and reports expiry", () => {
  const now = Date.parse("2026-12-17T08:00:00Z");
  assert.deepEqual(remaining("2026-12-17T08:14:05Z", now), {
    text: "14:05",
    seconds: 845,
    expired: false,
  });
  assert.equal(remaining("2026-12-17T07:59:59Z", now).text, "expired");
  assert.equal(remaining(null, now).expired, true);
});

test("pairing link parts", () => {
  const p = parsePairingLink(
    "eo5glink://core.example.net:8443?v=1&code=K7QF-9MZD-2WXC-HT4N-PV8R-6JLA&pin=sha256:abc_-x&exp=2026-12-17T08:15:00Z",
  );
  assert.deepEqual(p, {
    host: "core.example.net:8443",
    version: "1",
    code: "K7QF-9MZD-2WXC-HT4N-PV8R-6JLA",
    pin: "sha256:abc_-x",
    exp: "2026-12-17T08:15:00Z",
  });
  assert.equal(parsePairingLink("https://x"), null);
});

test("heartbeat age is late after 3 minutes", () => {
  const now = Date.parse("2026-12-17T08:10:00Z");
  assert.deepEqual(heartbeatAge("2026-12-17T08:09:00Z", now), {
    seconds: 60,
    late: false,
  });
  assert.equal(heartbeatAge("2026-12-17T08:07:00Z", now)?.late, true);
  assert.equal(heartbeatAge(null, now), null);
});

test("peer checks come from the heartbeat and merge worst first", () => {
  const ims = peerChecks({
    checks: [
      { id: "rx.cer", title: "Rx CER", result: "pass", detail: "CEA OK" },
      { id: "pool.route", result: "fail", detail: "no route" },
      { nope: 1 },
      "junk",
    ],
  });
  assert.equal(ims.length, 2);
  assert.equal(ims[1].title, "pool.route");
  assert.equal(ims[1].side, "ims");
  assert.deepEqual(peerChecks(null), []);
  assert.deepEqual(peerChecks({ checks: "x" }), []);
  const core: LinkCheck[] = [
    {
      id: "bgp.session",
      title: "BGP",
      result: "pass",
      side: "core",
      detail: "Established",
    },
    {
      id: "dnn.ims",
      title: "IMS DNN",
      result: "warn",
      side: "core",
      detail: "MTU",
    },
    {
      id: "bgp.session",
      title: "BGP dup",
      result: "fail",
      side: "core",
      detail: "dup",
    },
  ];
  const all = allChecks(core, ims);
  assert.deepEqual(
    all.map((c) => `${c.side}/${c.id}/${c.result}`),
    [
      "ims/pool.route/fail",
      "core/dnn.ims/warn",
      "core/bgp.session/pass",
      "ims/rx.cer/pass",
    ],
  );
  assert.deepEqual(checkTally(all), { pass: 2, warn: 1, fail: 1, skip: 0 });
});

test("pending approvals, scopes and managed_by", () => {
  const c = (status: LinkChangeSummary["status"]) =>
    ({
      id: status,
      kind: "apply",
      status,
      impact: "disruptive",
      intent_revision: 1,
      job_id: null,
      created_at: "",
    }) as LinkChangeSummary;
  assert.deepEqual(
    pendingApprovals([
      c("succeeded"),
      c("pending_approval"),
      c("rejected"),
    ]).map((x) => x.id),
    ["pending_approval"],
  );
  assert.deepEqual(pendingApprovals(null), []);
  assert.equal(scopeTitle("subscribers.keys"), "Copy SIM keys");
  assert.equal(scopeTitle("link.peer"), "Link API");
  assert.equal(scopeTitle("x.y"), "x.y");
  assert.equal(linkIDOf("link:lnk_01"), "lnk_01");
  assert.equal(linkIDOf("local"), "");
  assert.equal(linkIDOf(undefined), "");
});

test("peer kinds and the EasyDNS link's words", () => {
  assert.deepEqual(Object.keys(peerKinds), ["easyims", "easydns"]);
  assert.equal(scopeTitle("dns.read"), "Read the DNS manifest");
  assert.equal(peerStateInfo("easydns", "pairing").word, "waiting for EasyDNS");
  assert.ok(peerStateInfo("easydns", "linked").explain.includes("EasyDNS"));
  assert.ok(!peerStateInfo("easydns", "unlinked").explain.includes("EasyIMS"));
  // States EasyDNS never reaches fall back to the IMS words with a DNS
  // explanation; EasyIMS keeps its own words.
  assert.ok(!peerStateInfo("easydns", "overridden").explain.includes("EasyIMS"));
  assert.equal(peerStateInfo("easyims", "pairing").word, "waiting for EasyIMS");
  assert.equal(peerStateInfo(undefined, "linked"), linkStateInfo("linked"));
});

test("allowed sources parse addresses and CIDRs", () => {
  assert.deepEqual(
    parseSources("198.51.100.233\n198.51.100.0/24, 198.51.100.233  2001:db8::1"),
    {
      sources: ["198.51.100.233/32", "198.51.100.0/24", "2001:db8::1/128"],
      bad: [],
    },
  );
  assert.deepEqual(parseSources("300.1.1.1 ims.example.net 10.0.0.0/33").bad, [
    "300.1.1.1",
    "ims.example.net",
    "10.0.0.0/33",
  ]);
});

test("field diffs show only what changed", async () => {
  const { fieldDiff } = await import("./link.ts");
  assert.deepEqual(
    fieldDiff(
      { name: "ims", mtu: 1380, dns: ["a"], qos: { qci: 5 } },
      { name: "ims", mtu: 1360, dns: ["a"], qos: { qci: 6 }, nat: false },
    ),
    [
      { key: "mtu", before: "1380", after: "1360" },
      { key: "nat", before: "—", after: "false" },
      { key: "qos.qci", before: "5", after: "6" },
    ],
  );
  assert.deepEqual(fieldDiff(null, { name: "xcap" }), [
    { key: "", before: "—", after: '{"name":"xcap"}' },
  ]);
  assert.deepEqual(fieldDiff(["10.0.0.1"], ["10.0.0.2"]), [
    { key: "", before: '["10.0.0.1"]', after: '["10.0.0.2"]' },
  ]);
});
