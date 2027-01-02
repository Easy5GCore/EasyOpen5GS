import assert from "node:assert/strict";
import { test } from "node:test";
import { attachLive, FALLBACK_MS, type LiveSocket } from "./live.ts";
import type { WsEvent } from "./ws.ts";

function fakeSocket() {
  const subs = new Map<string, Set<(e: WsEvent) => void>>();
  const s: LiveSocket & { emit(topic: string, type: string, data?: unknown): void; count(topic: string): number } = {
    up: true,
    subscribe(topic, h) {
      if (!subs.has(topic)) subs.set(topic, new Set());
      subs.get(topic)!.add(h);
      return () => subs.get(topic)!.delete(h);
    },
    onStatus: () => () => {},
    emit(topic, type, data) {
      subs.get(topic)?.forEach((h) => h({ topic, type, ts: "", data }));
    },
    count: (topic) => subs.get(topic)?.size ?? 0,
  };
  return s;
}

function fakeClient() {
  const calls: { set: [unknown, unknown][]; inv: unknown[] } = { set: [], inv: [] };
  return {
    calls,
    client: {
      setQueryData: (k: unknown, d: unknown) => void calls.set.push([k, d]),
      invalidateQueries: (f: unknown) => {
        calls.inv.push(f);
        return Promise.resolve();
      },
    } as never,
  };
}

test("an update event puts the data in the query cache", () => {
  const sock = fakeSocket();
  const { client, calls } = fakeClient();
  attachLive({ client, queryKey: ["ha-status"], topic: "status:ha", socket: sock });
  sock.emit("status:ha", "update", { role: "active" });
  assert.deepEqual(calls.set, [[["ha-status"], { role: "active" }]]);
  assert.equal(calls.inv.length, 0);
});

test("a changed event invalidates the query", () => {
  const sock = fakeSocket();
  const { client, calls } = fakeClient();
  attachLive({ client, queryKey: ["k"], topic: "status:x", socket: sock });
  sock.emit("status:x", "changed");
  assert.equal(calls.inv.length, 1);
  assert.equal(calls.set.length, 0);
});

test("invalidate mode skips the first update and reloads on later ones", () => {
  const sock = fakeSocket();
  const { client, calls } = fakeClient();
  attachLive({ client, queryKey: ["jobs", "recent"], topic: "status:jobs", mode: "invalidate", socket: sock });
  sock.emit("status:jobs", "update", [1]);
  assert.equal(calls.inv.length, 0);
  sock.emit("status:jobs", "update", [2]);
  assert.equal(calls.inv.length, 1);
  assert.equal(calls.set.length, 0);
});

test("denied tells the caller, other types are ignored, unsubscribing stops events", () => {
  const sock = fakeSocket();
  const { client, calls } = fakeClient();
  const seen: string[] = [];
  const off = attachLive({ client, queryKey: ["k"], topic: "status:ran", socket: sock, onHealth: (h) => seen.push(h) });
  sock.emit("status:ran", "denied", "forbidden");
  sock.emit("status:ran", "error", { message: "x" });
  sock.emit("status:ran", "subscribed");
  sock.emit("status:ran", "update", 1);
  assert.deepEqual(seen, ["denied", "error", "ok"]);
  assert.equal(calls.set.length, 1);
  off();
  assert.equal(sock.count("status:ran"), 0);
  sock.emit("status:ran", "update", 2);
  assert.equal(calls.set.length, 1);
});

test("the fallback poll is never slower than 5 s", () => {
  assert.ok(FALLBACK_MS <= 5000);
});
