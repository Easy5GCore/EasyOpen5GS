// Run: npm --prefix web test.
import { test } from "node:test";
import assert from "node:assert/strict";
import { STATUS, hexCase, routingIndicatorHex, keyActions, liveSummary, profileOf, pySimJSON, pySimSteps, ueransimYaml, type KeyLike } from "./suci.ts";

const key = (id: number, status: string, retired: boolean, extra: Partial<KeyLike> = {}): KeyLike => ({
  id,
  scheme: 1,
  status,
  retired,
  stored: true,
  ...extra,
});

test("every status the API sends has words", () => {
  for (const s of ["active", "new", "retiring", "retired", "reinstating", "deleting"]) {
    assert.ok(STATUS[s as keyof typeof STATUS].help.length > 20, s);
  }
});

test("profiles", () => {
  assert.equal(profileOf(1).letter, "A");
  assert.equal(profileOf(2).curve, "secp256r1");
  assert.equal(profileOf(7).letter, "?");
});

test("the last loaded key can't be retired on 5G", () => {
  const only = key(1, "active", false);
  assert.equal(keyActions(only, [only], true).retire, false);
  assert.match(keyActions(only, [only], true).retireWhyNot, /replacement/);
  assert.equal(keyActions(only, [only], false).retire, true, "4G-only core");
  const other = key(2, "new", false);
  assert.equal(keyActions(only, [only, other], true).retire, true);
});

test("delete needs a deployed retirement", () => {
  const retiring = key(1, "retiring", true);
  const retired = key(2, "retired", true);
  const active = key(3, "active", false);
  const keys = [retiring, retired, active];
  assert.equal(keyActions(retiring, keys, true).delete, false);
  assert.match(keyActions(retiring, keys, true).deleteWhyNot, /Deploy the retirement/);
  assert.equal(keyActions(retired, keys, true).delete, true);
  assert.equal(keyActions(active, keys, true).delete, false);
  assert.equal(keyActions(retired, keys, true).reinstate, true);
  assert.equal(keyActions(key(4, "retired", true, { stored: false }), keys, true).reinstate, false);
  assert.equal(keyActions(key(5, "retired", true, { published: "a sample key" }), keys, true).reinstate, false);
  assert.equal(keyActions(key(6, "deleting", true), keys, true).label, false);
});

test("text forms", () => {
  const ci = { prot_scheme_id_list: [{ priority: 0, identifier: 2, key_index: 1 }], hnet_pubkey_list: [{ hnet_pubkey_identifier: 2, hnet_pubkey: "02ab" }] };
  assert.equal(pySimJSON(ci), '{"prot_scheme_id_list":[{"priority":0,"identifier":2,"key_index":1}],"hnet_pubkey_list":[{"hnet_pubkey_identifier":2,"hnet_pubkey":"02ab"}]}');
  assert.ok(pySimJSON(ci, true).includes("\n"));
  const steps = pySimSteps(ci, "0000");
  assert.ok(steps.some((s) => s.cmd.includes("ust_service_activate 124")));
  assert.ok(steps.some((s) => s.cmd.startsWith("update_binary_decoded '{\"prot_scheme_id_list\"")));
  assert.ok(steps.every((s) => s.why.length > 10));
  assert.equal(
    ueransimYaml({ protectionScheme: 2, homeNetworkPublicKey: "02ab", homeNetworkPublicKeyId: 2, routingIndicator: "0000" }),
    "protectionScheme: 2\nhomeNetworkPublicKey: '02ab'\nhomeNetworkPublicKeyId: 2\nroutingIndicator: '0000'",
  );
  assert.equal(hexCase("aB", true), "AB");
  assert.equal(routingIndicatorHex("0000"), "0000ffff");
  assert.equal(routingIndicatorHex("123"), "21f3ffff");
  assert.equal(routingIndicatorHex("1"), "f1ffffff");
  assert.ok(steps.some((s) => s.cmd === "update_binary 0000ffff"));
});

test("live summary", () => {
  assert.equal(liveSummary({ keys: [], published_in_use: false }).tone, "neutral");
  assert.equal(liveSummary({ keys: [{ loads: true, planned: false, published: "x" }], published_in_use: true }).tone, "err");
  assert.equal(liveSummary({ keys: [{ loads: false, planned: true }], published_in_use: false }).tone, "warn");
  assert.equal(liveSummary({ keys: [{ loads: true, planned: true }], published_in_use: false }).text, "1 key loaded");
});
