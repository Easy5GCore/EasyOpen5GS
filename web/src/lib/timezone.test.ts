import { test } from "node:test";
import assert from "node:assert/strict";
import { isUtcZone, needsZoneAsk, prefillZone, utcHint } from "./timezone.ts";

test("UTC under its usual names", () => {
  for (const z of ["UTC", "Etc/UTC", "etc/utc", "Zulu", "", undefined]) assert.equal(isUtcZone(z), true, String(z));
  assert.equal(isUtcZone("America/Chicago"), false);
});

test("the wizard prefills the browser's zone when the host knows it", () => {
  const known = ["America/Chicago", "Europe/Paris", "UTC"];
  assert.equal(prefillZone("America/Chicago", known), "America/Chicago");
  assert.equal(prefillZone("America/Chicago", undefined), "America/Chicago");
  assert.equal(prefillZone("Mars/Olympus", known), "");
  assert.equal(prefillZone("UTC", known), "");
  assert.equal(prefillZone("", known), "");
});

test("the wizard asks only while the host is on UTC", () => {
  assert.equal(needsZoneAsk("Etc/UTC"), true);
  assert.equal(needsZoneAsk("UTC"), true);
  assert.equal(needsZoneAsk("Europe/Paris"), false);
  assert.equal(needsZoneAsk(undefined), false);
});

test("the UTC hint shows only for a UTC host and a non-UTC browser", () => {
  assert.match(utcHint("Etc/UTC", "America/Chicago") ?? "", /Phones on this network will show UTC time/);
  assert.equal(utcHint("Etc/UTC", "UTC"), null);
  assert.equal(utcHint("Europe/Paris", "America/Chicago"), null);
  assert.equal(utcHint(undefined, "America/Chicago"), null);
  assert.equal(utcHint("UTC", ""), null);
});
