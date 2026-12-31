// Run: npm --prefix web test. The Wi-Fi pool helpers and the TWAG card's explanations.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import type { CoreDNN as DNN } from "./api.ts";
import { newWifiDNN, previewText, previewWifiPool, proposeWifiPool, wifiDNN } from "./twag.ts";

const inet: DNN = { name: "internet", subnet: "10.45.0.0/16", gateway: "10.45.0.1", dns: ["9.9.9.9"], mtu: 1450, nat: true, announce: false };

test("the proposed pool is the first free /24 from 10.64.0.0", () => {
  assert.equal(proposeWifiPool([inet]), "10.64.0.0/24");
  assert.equal(proposeWifiPool([inet, { ...inet, name: "x", subnet: "10.64.0.0/22" }]), "10.64.4.0/24");
  assert.equal(proposeWifiPool(undefined), "10.64.0.0/24");
});

test("a new Wi-Fi DNN is NATed like internet, never announced, gateway .1", () => {
  const d = newWifiDNN([inet]);
  assert.deepEqual([d.name, d.subnet, d.gateway, d.nat, d.announce, d.purpose, d.mtu, d.dns], ["wifi", "10.64.0.0/24", "10.64.0.1", true, false, "wifi", 1450, ["9.9.9.9"]]);
  assert.equal(newWifiDNN([{ ...inet, nat: false }]).nat, false);
});

test("the preview excludes the gateway: phones start at .2", () => {
  assert.deepEqual(previewWifiPool("10.64.0.0/24"), { gateway: "10.64.0.1", first: "10.64.0.2", last: "10.64.0.254", phones: 253 });
  assert.equal(previewWifiPool("10.64.0.0/30"), null);
  assert.equal(previewWifiPool("nope"), null);
  assert.match(previewText("10.64.0.0/24"), /Gateway 10\.64\.0\.1 .*phones get 10\.64\.0\.2 to 10\.64\.0\.254 \(253 addresses\)/);
});

test("the Wi-Fi DNN is found by purpose or by name", () => {
  assert.equal(wifiDNN([inet]), undefined);
  assert.equal(wifiDNN([inet, { ...inet, name: "WiFi" }])?.name, "WiFi");
  assert.equal(wifiDNN([inet, { ...inet, name: "w", purpose: "wifi" }])?.name, "w");
});

// Explain coverage: every field of the card says what it does.
test("every field of the TWAG card has an explanation", () => {
  const src = readFileSync(new URL("../components/core/TwagStep.tsx", import.meta.url), "utf8");
  const fields = [...src.matchAll(/<Field\b([\s\S]*?)>\s*\n/g)].map((m) => m[1]);
  assert.ok(fields.length >= 9, `only ${fields.length} fields`);
  for (const f of fields) {
    assert.match(f, /label=/, f);
    assert.match(f, /hint=/, `no explanation: ${f}`);
    const label = /label="([^"]+)"/.exec(f)?.[1] ?? "";
    assert.match(label, /^([A-Z0-9][A-Za-z0-9\/-]*)( [A-Za-z0-9\/()-]+)*$/, label);
    assert.ok(!label.includes(" · "), label);
  }
});
