// Run: npm --prefix web test. The EasyDNS ownership helpers.
import { test } from "node:test";
import assert from "node:assert/strict";
import {
  actions,
  addressDraft,
  addressesMissing,
  adoptionState,
  adoptionStates,
  checkInfo,
  isDelegate,
  codeExplain,
  codeNodes,
  codesBody,
  looksLikeCode,
  missingLabel,
  nodeTitle,
  roleTone,
  stepOrder,
  stepState,
  stepStates,
  steps,
  type EasyDNSStatus,
} from "./easydns.ts";

test("every state, step and step state has its words", () => {
  for (const s of [
    "none",
    "running",
    "needs_input",
    "failed",
    "done",
    "releasing",
    "released",
  ]) {
    assert.ok(adoptionStates[s]?.explain, s);
    assert.match(adoptionStates[s].word, /^[A-Z]/, `${s}: Title Case`);
  }
  assert.deepEqual(Object.keys(steps), stepOrder);
  for (const n of stepOrder) assert.ok(steps[n].explain.length > 40, n);
  for (const s of [
    "pending",
    "running",
    "done",
    "failed",
    "skipped",
    "waiting",
  ])
    assert.ok(stepStates[s], s);
  assert.equal(stepState("waiting").tone, "warn");
  assert.equal(adoptionState("nope").word, "nope");
  for (const w of [
    ...Object.values(adoptionStates).map((s) => s.word + s.explain),
    ...Object.values(steps).map((s) => s.explain),
  ]) {
    assert.ok(!w.includes(" · "), w);
  }
});

test("codes, checks and roles", () => {
  assert.match(codeExplain("easydns.code_needed"), /new owner code/);
  assert.equal(codeExplain("nope"), "");
  assert.equal(
    checkInfo("lookup ns1.example.net").title,
    "Lookup: ns1.example.net",
  );
  assert.ok(checkInfo("source").explain);
  assert.equal(roleTone("active"), "ok");
  assert.equal(roleTone("standby"), "info");
  assert.equal(roleTone(undefined), "neutral");
});

test("owner-code boxes", () => {
  assert.deepEqual(codeNodes(false), ["a"]);
  assert.deepEqual(codeNodes(true), ["a", "b"]);
  assert.equal(nodeTitle("b", true), "EasyDNS B");
  assert.equal(nodeTitle("a", false), "EasyDNS");
  assert.ok(looksLikeCode("  edns-owner1:AAAAAAAAAAAAAAAAAAAAAAAA "));
  assert.ok(!looksLikeCode("edns-owner1:"));
  assert.deepEqual(codesBody({ a: " edns-owner1:x ", b: "  " }), {
    a: "edns-owner1:x",
  });
});

const status = (over: Partial<EasyDNSStatus>): EasyDNSStatus =>
  ({
    adopted: false,
    state: "needs_input",
    core_paired: true,
    running: false,
    mode: "pair",
    steps: [],
    nodes: [
      {
        node: "a",
        management: "198.51.100.30",
        port: 443,
        fingerprint: "AA",
        claimed: true,
        merged: false,
        interfaces: ["ens18", "ens19"],
        role: "unknown",
      },
      {
        node: "b",
        management: "198.51.100.31",
        port: 443,
        fingerprint: "BB",
        claimed: true,
        merged: false,
        interfaces: ["ens18"],
        role: "unknown",
      },
    ],
    addresses: {
      zone: "",
      upstream_rid: "192.0.2.1",
      auth: "192.0.2.53",
      recursive: "",
      nodes: [
        {
          node: "a",
          management: "",
          transit_interface: "ens19",
          transit: "192.0.2.40/24",
          loopback: "",
          link: "",
        },
      ],
    },
    missing: [],
    confirmed: false,
    floating: {},
    network: {},
    dns: {},
    verify: { ok: false },
    ...over,
  }) as EasyDNSStatus;

test("the address draft and what is missing", () => {
  const d = addressDraft(status({}), {
    zone: "5gc.mnc001.mcc001.3gppnetwork.org",
    upstream_rid: "192.0.2.9",
  });
  assert.equal(d.zone, "5gc.mnc001.mcc001.3gppnetwork.org");
  assert.equal(d.upstream_rid, "192.0.2.1", "the status wins over the prefill");
  assert.equal(d.nodes.length, 2);
  assert.equal(d.nodes[0].management, "198.51.100.30");
  assert.equal(d.nodes[1].transit_interface, "");
  assert.deepEqual(addressesMissing(d, true), [
    "recursive",
    "nodes.a.loopback",
    "nodes.a.link",
    "nodes.b.transit",
    "nodes.b.loopback",
    "nodes.b.link",
  ]);
  assert.deepEqual(addressesMissing(d, false).includes("nodes.a.link"), false);
  assert.equal(
    missingLabel("nodes.b.transit_interface"),
    "EasyDNS B Transit Interface",
  );
  assert.equal(missingLabel("upstream_rid"), "Upstream Router");
  // No nodes yet: one row per box.
  assert.equal(
    addressDraft(
      status({
        nodes: [],
        mode: undefined,
        core_paired: false,
        addresses: undefined as never,
      }),
    ).nodes.length,
    1,
  );
});

test("what the card offers", () => {
  const confirm = actions(
    status({
      last_error: {
        step: "addresses",
        code: "easydns.confirm_addresses",
        detail: "",
        at: "",
      },
    }),
  );
  assert.ok(
    confirm.confirm &&
      !confirm.newCode &&
      confirm.release &&
      !confirm.switchover,
  );
  const code = actions(
    status({
      last_error: {
        step: "claim",
        code: "easydns.code_needed",
        detail: "",
        at: "",
        node: "b",
      },
    }),
  );
  assert.ok(code.newCode && !code.confirm);
  const done = actions(
    status({
      state: "done",
      pair: {
        formed: true,
        retries: 0,
        local: [],
        remote: [],
        checks: [],
        degraded: false,
      },
    }),
  );
  assert.ok(done.rerun && done.switchover && !done.retry);
  const rel = actions(
    status({
      state: "failed",
      last_error: {
        step: "release",
        code: "easydns.release",
        detail: "",
        at: "",
      },
    }),
  );
  assert.ok(rel.retry && rel.releaseFailed);
  assert.ok(!actions(status({ state: "running", running: true })).release);
});

test("isDelegate: only EasyManager's ownership makes this core a delegate", () => {
  assert.equal(isDelegate(undefined), false);
  assert.equal(isDelegate({ owner: { role: "core", product: "easyopen5gs" } }), false);
  assert.equal(isDelegate({ owner: { role: "delegate", product: "easymanager", name: "mgr", manager_url: "https://203.0.113.9:8443" } }), true);
  assert.ok(codeExplain("managed_by_easymanager"));
  assert.ok(codeExplain("easydns.already_transferred"));
});
