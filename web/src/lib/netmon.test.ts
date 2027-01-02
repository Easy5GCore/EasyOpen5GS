// Run: npm --prefix web test. The Monitor start request, the history→points
// mapping and the state badge.
import { test } from "node:test";
import assert from "node:assert/strict";
import { EMPTY_MONITOR, monitorBadge, seriesPoints, startRequest, type MonitorForm, type NetSeries } from "./netmon.ts";

const lim = { max_duration_s: 3600, max_rate_mbit: 100, max_streams: 8, max_concurrent: 2 };
const form = (o: Partial<MonitorForm> = {}): MonitorForm => ({ ...EMPTY_MONITOR, ip: "192.0.2.5", ...o });

test("builds the default (continuous) request with no duration", () => {
  const r = startRequest(form(), lim);
  assert.deepEqual(r.errors, []);
  assert.deepEqual(r.body, { ip: "192.0.2.5", direction: "download", protocol: "tcp" });
  assert.equal("duration_s" in r.body!, false);
});

test("optional rate, streams and length pass through", () => {
  const r = startRequest(form({ rateMbit: "20", streams: "4", length: "1200" }), lim);
  assert.deepEqual(r.errors, []);
  assert.equal(r.body?.rate_mbit, 20);
  assert.equal(r.body?.streams, 4);
  assert.equal(r.body?.length, 1200);
});

test("validates UE, rate limit, UDP rate, streams and length", () => {
  assert.match(startRequest(form({ ip: "" }), lim).errors.join(), /connected UE/);
  assert.match(startRequest(form({ rateMbit: "101" }), lim).errors.join(), /above the limit of 100/);
  assert.match(startRequest(form({ protocol: "udp" }), lim).errors.join(), /UDP needs a rate/);
  assert.equal(startRequest(form({ protocol: "udp", rateMbit: "50" }), lim).errors.length, 0);
  assert.match(startRequest(form({ streams: "9" }), lim).errors.join(), /1 to 8/);
  assert.match(startRequest(form({ length: "10" }), lim).errors.join(), /64 to/);
});

test("seriesPoints maps history onto the x-axis in seconds, ending at elapsed_s", () => {
  const s: NetSeries = { current: 3, history: [1, 2, 3] };
  assert.deepEqual(seriesPoints(s, 10), [
    { t: 8, v: 1 },
    { t: 9, v: 2 },
    { t: 10, v: 3 },
  ]);
  assert.deepEqual(seriesPoints(undefined, 5), []);
  assert.deepEqual(seriesPoints({ current: 0, history: [] }, 5), []);
});

test("monitorBadge reflects the state", () => {
  assert.deepEqual(monitorBadge({ state: "running", status: "" }), { label: "Running", tone: "info" });
  assert.deepEqual(monitorBadge({ state: "stopping", status: "" }), { label: "Stopping", tone: "info" });
  assert.deepEqual(monitorBadge({ state: "done", status: "ok" }), { label: "Finished", tone: "ok" });
  assert.deepEqual(monitorBadge({ state: "done", status: "aborted" }), { label: "Aborted", tone: "warn" });
  assert.deepEqual(monitorBadge({ state: "done", status: "failed" }), { label: "Failed", tone: "err" });
});
