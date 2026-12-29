import assert from "node:assert/strict";
import { test } from "node:test";
import { navigateTarget, routePath } from "./embed.ts";

const o = "https://manager.example.com";

test("only a same-origin navigate message with a local path is followed", () => {
  const ok = { source: "easymanager", type: "navigate", path: "/network" };
  assert.equal(navigateTarget(o, o, ok), "/network");
  assert.equal(navigateTarget("https://evil.example.com", o, ok), "");
  assert.equal(navigateTarget(o, o, { ...ok, source: "other" }), "");
  assert.equal(navigateTarget(o, o, { ...ok, type: "route" }), "");
  assert.equal(navigateTarget(o, o, { ...ok, path: "//evil.example.com" }), "");
  assert.equal(navigateTarget(o, o, { ...ok, path: "https://evil.example.com" }), "");
  assert.equal(navigateTarget(o, o, { ...ok, path: "/a\\b" }), "");
  assert.equal(navigateTarget(o, o, null), "");
  assert.equal(navigateTarget(o, o, "navigate"), "");
});

test("a route message carries the query, so the console can highlight a section", () => {
  assert.equal(routePath({ pathname: "/system", searchStr: "?tab=tls" }), "/system?tab=tls");
  assert.equal(routePath({ pathname: "/system", searchStr: "tab=tls" }), "/system?tab=tls");
  assert.equal(routePath({ pathname: "/system", searchStr: "" }), "/system");
  assert.equal(routePath({ pathname: "/system" }), "/system");
});
