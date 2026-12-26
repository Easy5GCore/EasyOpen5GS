import assert from "node:assert/strict";
import { test } from "node:test";

test("without window.__EASY__ nothing is prefixed", async () => {
  const { BASE, EMBED, withBase } = await import("./base.ts");
  assert.equal(BASE, "");
  assert.equal(EMBED, false);
  assert.equal(withBase("/api/v1/x"), "/api/v1/x");
});

test("a valid X-Forwarded-Prefix becomes the base, an invalid one is ignored", async () => {
  const g = globalThis as unknown as { window?: unknown };
  g.window = { __EASY__: { base: "/p/core-a/", embed: true } };
  const m1 = await import("./base.ts?valid");
  assert.equal(m1.BASE, "/p/core-a");
  assert.equal(m1.EMBED, true);
  assert.equal(m1.withBase("/api/v1/x"), "/p/core-a/api/v1/x");
  g.window = { __EASY__: { base: "//evil.example.com", embed: false } };
  const m2 = await import("./base.ts?invalid");
  assert.equal(m2.BASE, "");
  delete g.window;
});

test("the live socket's URL carries the EasyManager prefix", async () => {
  const { wsUrl } = await import("./ws.ts");
  assert.equal(wsUrl({ protocol: "https:", host: "mgr.example" }, "/p/core-a"), "wss://mgr.example/p/core-a/api/v1/ws");
  assert.equal(wsUrl({ protocol: "http:", host: "h:8080" }, ""), "ws://h:8080/api/v1/ws");
});
