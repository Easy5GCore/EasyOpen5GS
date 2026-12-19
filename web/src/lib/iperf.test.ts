// Run: npm --prefix web test. iperf3 page helpers.
import { test } from "node:test";
import assert from "node:assert/strict";
import {
  EMPTY_FILTER,
  chartSeries,
  exportURL,
  filterActive,
  filterQuery,
  fmtBps,
  fmtBytes,
  headlineBps,
  iperfEndpoints,
  iperfPortRange,
  phoneCommands,
  ratBadge,
  resultRow,
  summaryLines,
  validateIPerfSearch,
  type IPerfGroup,
  type IPerfResult,
} from "./iperf.ts";

const ue = { known: true, imsi: "001010000000001", msisdn: ["15555550101"], device_name: "Test phone", dnn: "internet", rat: "5g", session_id: 1, cell_id: 0, tac: 0, plmn: "00101", radio_name: "", pei: "" };
const result = (o: Partial<IPerfResult> = {}): IPerfResult =>
  ({
    id: 7, time: "2026-12-19T10:00:00Z", instance: 1, client_ip: "198.51.100.7", client_port: 4000, server_addr: "192.0.2.1", server_port: 5201,
    protocol: "tcp", direction: "upload", streams: 1, duration_s: 10, elapsed_s: 10, block_size: 131072, target_bps: 0, omit_s: 0, status: "ok", reason: "",
    up_bps: 50e6, up_bytes: 62_500_000, down_bps: null, down_bytes: null, retransmits: null, rtt_mean_us: null, rtt_min_us: null, rtt_max_us: null,
    cwnd_max_bytes: null, jitter_ms: null, lost_packets: null, packets: null, lost_percent: null, out_of_order: null, cpu_server_pct: null,
    cpu_client_pct: null, congestion: "cubic", iperf_version: "iperf 3.20", intervals: [], rat_start: "5g", rat_end: "5g", ue,
    user_plane: { key: "UPF socket, SGW-U socket", core_version: "", upf: { backend: "socket" }, sgwu: { backend: "socket" } },
    ...o,
  }) as unknown as IPerfResult;

test("RAT badge: 4G LTE, 5G NR, a change, unknown", () => {
  assert.deepEqual(ratBadge("4g", "4g"), { label: "4G LTE", tone: "info", changed: false });
  assert.deepEqual(ratBadge("5g", "5g"), { label: "5G NR", tone: "ok", changed: false });
  assert.deepEqual(ratBadge("4g", "5g"), { label: "4G → 5G", tone: "warn", changed: true });
  assert.equal(ratBadge("", "").label, "Unknown");
  assert.equal(ratBadge("5g", "").label, "5G NR");
  assert.equal(ratBadge(undefined, "wifi").label, "Wi-Fi");
});

test("filters become the query; RAT is a filter", () => {
  const now = new Date("2026-12-19T12:00:00Z");
  assert.deepEqual(filterQuery(EMPTY_FILTER, now), {});
  assert.equal(filterActive(EMPTY_FILTER), false);
  const q = filterQuery({ ...EMPTY_FILTER, range: "1h", imsi: "00101", msisdn: "+1555", rat: "5g", protocol: "udp", direction: "bidir", status: "failed" }, now);
  assert.deepEqual(q, { from: "2026-12-19T11:00:00.000Z", imsi: "00101", msisdn: "1555", rat: "5g", protocol: "udp", direction: "bidir", status: "failed" });
  assert.equal(exportURL({ ...EMPTY_FILTER, rat: "4g" }, now), "/api/v1/iperf/export?rat=4g");
});

test("search validation keeps a tab and a UE", () => {
  assert.deepEqual(validateIPerfSearch({ tab: "live", imsi: "001010000000001", junk: 1 }), { tab: "live", imsi: "001010000000001" });
  assert.deepEqual(validateIPerfSearch({ tab: "nope", imsi: "abc" }), {});
});

test("formatting", () => {
  assert.equal(fmtBps(50e6), "50.0 Mbit/s");
  assert.equal(fmtBps(1.5e9), "1.5 Gbit/s");
  assert.equal(fmtBps(null), "—");
  assert.equal(fmtBytes(1536), "1.5 KiB");
  assert.equal(fmtBytes(10), "10 B");
});

test("headline rate: upload, download, both added", () => {
  assert.equal(headlineBps(result()), 50e6);
  assert.equal(headlineBps(result({ direction: "download", up_bps: null, down_bps: 80e6 })), 80e6);
  assert.equal(headlineBps(result({ direction: "bidir", up_bps: 10e6, down_bps: 20e6 })), 30e6);
  assert.equal(headlineBps(result({ up_bps: null })), null);
});

test("table row: UE, RAT change, details, outcome", () => {
  const r = resultRow(result({ rat_start: "4g", rat_end: "5g", status: "aborted", reason: "client left", retransmits: 3, lost_percent: 0.5 }), "UTC");
  assert.equal(r.ueName, "Test phone");
  assert.equal(r.rat.label, "4G → 5G");
  assert.equal(r.status, "Aborted");
  assert.equal(r.statusTone, "warn");
  assert.equal(r.rate, "50.0 Mbit/s");
  assert.match(r.extra, /3 retr/);
  assert.match(r.extra, /0\.50% loss/);
  const unknown = resultRow(result({ ue: { ...ue, known: false } }));
  assert.equal(unknown.ueName, "Unknown UE");
  assert.equal(unknown.ueDetail, "198.51.100.7");
});

test("chart series: only what the test has", () => {
  const s = chartSeries([
    { end: 1, seconds: 1, down_bps: 10e6, rtt_us: 2000, cwnd_bytes: 2048 },
    { end: 2, seconds: 1, down_bps: 20e6, rtt_us: 4000, cwnd_bytes: 4096 },
  ]);
  assert.deepEqual(s.map((x) => x.key), ["down", "rtt", "cwnd"]);
  assert.deepEqual(s[0].points, [{ t: 1, v: 10 }, { t: 2, v: 20 }]);
  assert.deepEqual(s[1].points[1], { t: 2, v: 4 });
  assert.deepEqual(chartSeries([]), []);
});

test("summary lines: per direction and protocol, the best median flagged", () => {
  const cell = (direction: string, protocol: string, median: number) => ({
    direction, protocol, tests: 3, mbps: { count: 3, median, p10: median - 1, p90: median + 1, best: median + 2 },
    median_loss_percent: null, median_retransmits: direction === "download" ? 4 : null, median_rtt_ms: null,
  });
  const groups = [
    { key: "a", label: "4G LTE", tests: 6, failed: 1, cells: [cell("upload", "tcp", 20), cell("download", "tcp", 50)], first: "", last: "" },
    { key: "b", label: "5G NR", tests: 3, failed: 0, cells: [cell("upload", "tcp", 90)], first: "", last: "" },
  ] as unknown as IPerfGroup[];
  const l = summaryLines(groups);
  assert.equal(l.length, 3);
  assert.equal(l[0].label, "4G LTE");
  assert.equal(l[1].label, "");
  assert.equal(l[1].extra, "4.0 retr");
  assert.equal(l[0].top, false);
  assert.equal(l[2].top, true);
  assert.equal(l[1].top, true);
  assert.equal(l[0].median, "20.0");
});

test("endpoints and port range follow the plan", () => {
  const dnns = [
    { name: "internet", gateway: "10.45.0.1", subnet: "10.45.0.0/16" },
    { name: "ims", purpose: "ims", gateway: "10.46.0.1", subnet: "10.46.0.0/16" },
  ];
  const gw = (d: { gateway?: string }) => d.gateway ?? "";
  assert.deepEqual(iperfEndpoints(dnns, { enabled: true }, gw), [{ dnn: "internet", address: "10.45.0.1" }]);
  assert.equal(iperfEndpoints(dnns, { enabled: true, dnns: ["ims", "internet"] }, gw).length, 2);
  assert.equal(iperfPortRange({ enabled: true }), "5201-5204");
  assert.equal(iperfPortRange({ enabled: true, base_port: 6000, instances: 1 }), "6000");
});

test("phone commands carry the address and port", () => {
  const c = phoneCommands("10.45.0.1", 5201).map((x) => x.command);
  assert.ok(c.includes("iperf3 -c 10.45.0.1 -p 5201 -t 10"));
  assert.ok(c.includes("iperf3 -c 10.45.0.1 -p 5201 -t 10 -R"));
  assert.ok(c.includes("iperf3 -c 10.45.0.1 -p 5201 -t 10 --bidir"));
  assert.ok(c.includes("iperf3 -c 10.45.0.1 -p 5201 -t 10 -u -b 50M"));
  assert.ok(c.includes("iperf3 -c 10.45.0.1 -p 5201 -t 10 -P 4"));
});

test("initiator: phone by default, core with who and the rate asked; filter and tab", () => {
  assert.equal(resultRow(result()).initiator, "Phone");
  const row = resultRow(result({ initiated_by: "core", started_by: "alice", target_bps: 2_000_000 } as Partial<IPerfResult>));
  assert.equal(row.initiator, "Core");
  assert.equal(row.startedBy, "alice");
  assert.equal(row.asked, fmtBps(2_000_000));
  assert.equal(filterQuery({ ...EMPTY_FILTER, initiated: "core" }).initiated_by, "core");
  assert.equal(filterActive({ ...EMPTY_FILTER, initiated: "phone" }), true);
  assert.deepEqual(validateIPerfSearch({ tab: "run" }), { tab: "run" });
});
