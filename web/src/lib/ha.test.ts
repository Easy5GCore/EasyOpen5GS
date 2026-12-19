// Run: npm --prefix web test. The High availability page's wording and rules.
import { test } from "node:test";
import assert from "node:assert/strict";
import {
  ageText,
  healthText,
  heartbeatTone,
  positionText,
  replicationText,
  roleView,
  switchoverBlock,
  switchoverWarning,
  transitionText,
  type HAStatusLike,
} from "./ha.ts";

const now = Date.parse("2026-01-02T03:04:05Z");
const ago = (s: number) => new Date(now - s * 1000).toISOString();
const ZERO = "0001-01-01T00:00:00Z";

test("ages read in the largest sensible unit, never for a zero time", () => {
  assert.equal(ageText(ago(2), now), "2 s ago");
  assert.equal(ageText(ago(180), now), "3 min ago");
  assert.equal(ageText(ago(7300), now), "2 h ago");
  assert.equal(ageText(ago(3 * 86400), now), "3 d ago");
  assert.equal(ageText(ZERO, now), "never");
  assert.equal(ageText(undefined, now), "never");
});

test("heartbeat paths: fine, late, down", () => {
  assert.equal(heartbeatTone(ago(1), now), "ok");
  assert.equal(heartbeatTone(ago(5), now), "warn");
  assert.equal(heartbeatTone(ago(30), now), "err");
  assert.equal(heartbeatTone(ZERO, now), "err");
});

test("roles", () => {
  assert.deepEqual(roleView("active"), { word: "Active", tone: "ok" });
  assert.equal(roleView("fault").tone, "err");
  assert.equal(roleView("unknown").word, "Unknown");
});

test("health names the failing units", () => {
  assert.equal(healthText({ ok: true }), "healthy");
  assert.equal(healthText({ ok: false, failing: ["open5gs-amfd", "open5gs-smfd"], detail: "2 units down" }), "failing: open5gs-amfd, open5gs-smfd · 2 units down");
  assert.equal(healthText({ ok: false }), "not healthy");
});

test("positions and replication", () => {
  assert.equal(positionText({ mariadb: "0-1-42", mongo: "2026-01-02T03:04:05Z" }, now), "MariaDB 0-1-42 · MongoDB optime 2026-01-02 03:04:05Z");
  assert.equal(positionText({ mariadb: "", mongo: ZERO }, now), "—");
  const a = { mariadb: "0-1-42", mongo: "2026-01-02T03:04:05Z" };
  assert.equal(replicationText(a, a), "MariaDB in step · MongoDB in step");
  assert.equal(replicationText(a, { mariadb: "0-1-40", mongo: "2026-01-02T03:04:00Z" }), "MariaDB positions differ · MongoDB 5 s apart");
  assert.equal(replicationText(a, { mariadb: "", mongo: ZERO }), "no position yet");
});

function status(over: Partial<HAStatusLike> = {}, peer: Partial<HAStatusLike["peer"]> = {}): HAStatusLike {
  const pos = { mariadb: "", mongo: ZERO };
  return {
    node: "a",
    role: "active",
    term: 3,
    maintenance: false,
    updated: ago(0),
    ospf: { full: true, peer_stubs_gone: true },
    health: { ok: true },
    position: pos,
    peer: {
      node: "b",
      role: "standby",
      term: 3,
      management: "192.0.2.11",
      seen_link: ago(1),
      seen_mgmt: ago(1),
      bad_mac: false,
      position: pos,
      ospf: { full: true, peer_stubs_gone: true },
      health: { ok: true },
      ...peer,
    },
    last_transition: { from: "", to: "", at: ZERO, reason: "" },
    ...over,
  };
}

test("Switch over is offered only from a healthy active with a healthy standby", () => {
  assert.equal(switchoverBlock(status()), null);
  assert.match(switchoverBlock(status({ role: "standby" }))!, /active node/);
  assert.match(switchoverBlock(status({ maintenance: true }))!, /Maintenance/);
  assert.match(switchoverBlock(status({}, { role: "fault" }))!, /not a standby/);
  assert.match(switchoverBlock(status({}, { health: { ok: false } }))!, /not healthy/);
});

test("the confirmation says what happens", () => {
  assert.equal(switchoverWarning(15), "Every UE re-attaches; the standby takes over in about 15 s.");
});

test("last transition", () => {
  assert.equal(transitionText({ from: "", to: "", at: ZERO, reason: "" }, now), "none since this node started");
  assert.equal(
    transitionText({ from: "standby", to: "active", at: ago(180), reason: "peer lost on both paths" }, now),
    "standby → active, 3 min ago: peer lost on both paths",
  );
});

import { standbyAddress } from "./ha.ts";

test("the active node's link keeps the port", () => {
  assert.equal(standbyAddress("192.0.2.11", ""), "https://192.0.2.11/");
  assert.equal(standbyAddress("192.0.2.11", "443"), "https://192.0.2.11/");
  assert.equal(standbyAddress("192.0.2.11", "8443"), "https://192.0.2.11:8443/");
  assert.equal(standbyAddress("", "443"), "");
});
