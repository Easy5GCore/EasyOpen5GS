import { test } from "node:test";
import assert from "node:assert/strict";
import { avoidQuery, cpuListNeedsHelp, socketNote, whySuggest } from "./cpusuggest.ts";

test("the avoid parameter lists the other function's CPUs", () => {
  assert.equal(avoidQuery([4, 5, 6, 7]), "4,5,6,7");
  assert.equal(avoidQuery(undefined), "");
});

test("the suggestion is offered for an empty, impossible, repeated or shared CPU list", () => {
  assert.equal(cpuListNeedsHelp([], 12, []), true);
  assert.equal(cpuListNeedsHelp([8, 9, 10, 11], 12, [4, 5, 6, 7]), false);
  assert.equal(cpuListNeedsHelp([8, 9, 10, 11], 8, []), true, "the VM shrank to 8 CPUs");
  assert.equal(cpuListNeedsHelp([8, 8], 12, []), true);
  assert.equal(cpuListNeedsHelp([7, 8], 12, [4, 5, 6, 7]), true);
  assert.equal(cpuListNeedsHelp([2, 3], 0, []), false, "host CPU count unknown");
});

test("the reason names the problem", () => {
  assert.match(whySuggest([11], 8, []), /doesn't exist/);
  assert.match(whySuggest([], 8, []), /No CPUs/);
  assert.match(whySuggest([4], 12, [4]), /other data-plane/);
});

test("socket explains why workers and pinning disappear", () => {
  assert.match(socketNote("SGW-U"), /one thread.*workers and CPU pinning don't apply/);
});
