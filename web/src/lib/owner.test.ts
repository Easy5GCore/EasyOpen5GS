import assert from "node:assert/strict";
import { test } from "node:test";
import { OWNED_AREAS, OWNED_AREA_TERMS, areaOfPath, codeTimeLeft, managedBy, managerURL, ownedNote, type OwnerStatus } from "./owner.ts";

const owned = {
  owned: true,
  owner: { name: "mgr-west", url: "https://manager.example.com", nodes: [{ url: "https://198.51.100.5" }] },
  areas: [...OWNED_AREAS],
} as unknown as OwnerStatus;

test("every area has words", () => {
  for (const a of OWNED_AREAS) assert.ok(OWNED_AREA_TERMS[a].label && OWNED_AREA_TERMS[a].help, a);
});

test("pages map to their area", () => {
  assert.equal(areaOfPath("/network"), "network");
  assert.equal(areaOfPath("/network/routing"), "network");
  assert.equal(areaOfPath("/config/amf"), "config");
  assert.equal(areaOfPath("/ha"), "ha");
  assert.equal(areaOfPath("/subscribers"), undefined);
  assert.equal(areaOfPath("/users"), undefined);
  assert.equal(areaOfPath("/health"), undefined);
  assert.equal(areaOfPath("/hazard"), undefined);
});

test("the note appears only for owned pages and non-owner sessions", () => {
  assert.equal(managedBy(owned), "Managed by EasyManager mgr-west");
  assert.equal(managedBy({ owned: false } as OwnerStatus), "");
  assert.match(ownedNote(owned, "/network", false), /^Managed by EasyManager mgr-west: change network there\.$/);
  assert.equal(ownedNote(owned, "/network", true), "");
  assert.equal(ownedNote(owned, "/subscribers", false), "");
  assert.equal(ownedNote({ owned: false } as OwnerStatus, "/network", false), "");
});

test("the manager's URL falls back to its first node", () => {
  assert.equal(managerURL(owned), "https://manager.example.com");
  const o = structuredClone(owned);
  o.owner!.url = "";
  assert.equal(managerURL(o), "https://198.51.100.5");
  assert.equal(managerURL(undefined), "");
});

test("code time left", () => {
  const now = Date.parse("2026-12-26T10:00:00Z");
  assert.equal(codeTimeLeft({ state: "waiting", expires_at: "2026-12-26T10:30:10Z" }, now), "30 Min Left");
  assert.equal(codeTimeLeft({ state: "waiting", expires_at: "2026-12-26T10:00:20Z" }, now), "20 S Left");
  assert.equal(codeTimeLeft({ state: "waiting", expires_at: "2026-12-26T09:00:00Z" }, now), "Expired");
  assert.equal(codeTimeLeft({ state: "used", expires_at: "2026-12-26T11:00:00Z" }, now), "");
});
