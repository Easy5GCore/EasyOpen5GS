// Run: npm --prefix web test. Speed-test results helpers.
import { test } from "node:test";
import assert from "node:assert/strict";
import {
  EMPTY_FILTER,
  cellLabel,
  exportURL,
  filterActive,
  filterQuery,
  fmtDuration,
  fmtLocal,
  fmtMbps,
  fmtMs,
  pctChange,
  ratView,
  resultRow,
  setupLabel,
  summaryRows,
  validateRetention,
  validateSpeedSearch,
  type SpeedGroup,
  type SpeedResult,
} from "./speedtests.ts";

const plane = (backend: string, workers = 0, rb = 0, tb = 0) => ({
  backend,
  workers,
  cpu_affinity: [],
  receive_batch: rb,
  transmit_batch: tb,
});

const result = (x: Partial<SpeedResult> = {}): SpeedResult =>
  ({
    id: 7,
    time: "2026-12-18T10:00:00Z",
    client_ip: "192.0.2.5",
    server_addr: "198.51.100.1:80",
    user_agent: "Mozilla/5.0",
    down_mbps: 95.123,
    up_mbps: 20.5,
    ping_ms: 31.2,
    jitter_ms: 4.1,
    duration_ms: 31600,
    rat_start: "5g",
    down_phase_ms: 15000,
    up_phase_ms: 15100,
    ping_phase_ms: 1500,
    ue: {
      known: true,
      imsi: "001010000000001",
      msisdn: ["15555550101"],
      device_name: "Pixel 9",
      dnn: "internet",
      rat: "5g",
      session_id: 1,
      cell_id: 4660,
      tac: 7,
      plmn: "00101",
      radio_name: "gnb-1",
      pei: "",
    },
    user_plane: {
      upf: plane("native", 4, 16, 16),
      sgwu: plane("socket"),
      core_version: "2.7.6-test",
      key: "UPF native w4 b16/16, SGW-U socket, core 2.7.6-test",
    },
    ...x,
  }) as SpeedResult;

test("the table row shows the UE, access, cell, speeds and setup", () => {
  const r = resultRow(result(), "UTC");
  assert.equal(r.time, "18 Dec 2026, 10:00:00");
  assert.equal(r.ueName, "Pixel 9");
  assert.equal(r.ueDetail, "15555550101 · 001010000000001");
  assert.equal(r.rat, "5G NR");
  assert.equal(r.ratMixed, false);
  assert.equal(r.dnn, "internet");
  assert.equal(r.cell, "TAC 7 · cell 4660");
  assert.equal(r.down, "95.1 Mbit/s");
  assert.equal(r.up, "20.5 Mbit/s");
  assert.equal(r.ping, "31.2 ms");
  assert.equal(r.jitter, "4.1 ms");
  assert.equal(r.setup, "UPF native w4 b16/16, SGW-U socket");
  assert.equal(r.setupKey, "UPF native w4 b16/16, SGW-U socket, core 2.7.6-test");
});

test("times are shown in the viewer's zone", () => {
  assert.equal(fmtLocal("2026-12-18T10:00:00Z", "America/New_York"), "18 Dec 2026, 05:00:00");
  assert.equal(fmtLocal("2026-12-18T10:00:00Z", "Asia/Tokyo"), "18 Dec 2026, 19:00:00");
  assert.equal(fmtLocal("nonsense"), "—");
});

test("an unknown UE names the client address; missing numbers are dashes", () => {
  const r = resultRow(
    result({
      rat_start: "",
      down_mbps: 1234.5,
      up_mbps: null,
      ping_ms: null,
      jitter_ms: null,
      ue: { known: false, imsi: "", msisdn: [], device_name: "", dnn: "", rat: "", session_id: 0, cell_id: 0, tac: 0, plmn: "", radio_name: "", pei: "" },
    }),
    "UTC",
  );
  assert.equal(r.ueName, "Unknown UE");
  assert.equal(r.ueDetail, "192.0.2.5");
  assert.equal(r.imsi, "");
  assert.equal(r.rat, "—");
  assert.equal(r.cell, "—");
  assert.equal(r.down, "1235 Mbit/s");
  assert.equal(r.up, "—");
  assert.equal(fmtMbps(undefined), "—");
  assert.equal(fmtMs(0), "0.0 ms");
});

test("a UE without a phone name shows its IMSI", () => {
  const r = resultRow(result({ ue: { ...result().ue, device_name: "", msisdn: [] } }), "UTC");
  assert.equal(r.ueName, "001010000000001");
  assert.equal(r.ueDetail, "001010000000001");
});

test("cell label and setup label", () => {
  assert.equal(cellLabel({ ...result().ue, tac: 0 }), "cell 4660");
  assert.equal(cellLabel({ ...result().ue, tac: 0, cell_id: 0 }), "—");
  assert.equal(setupLabel({ upf: plane("socket"), sgwu: plane(""), core_version: "", key: "" }), "UPF socket, SGW-U socket");
  assert.equal(setupLabel({ upf: plane("native"), sgwu: plane("native", 2, 8, 8), core_version: "", key: "" }), "UPF native auto, SGW-U native w2 b8/8");
  assert.equal(setupLabel({ upf: plane(""), sgwu: plane(""), core_version: "", key: "" }), "—");
});

test("filters become the API query", () => {
  const now = new Date("2026-12-18T12:00:00Z");
  assert.deepEqual(filterQuery(EMPTY_FILTER, now), {});
  assert.equal(filterActive(EMPTY_FILTER), false);
  assert.deepEqual(filterQuery({ ...EMPTY_FILTER, range: "24h" }, now), { from: "2026-12-17T12:00:00.000Z" });
  assert.deepEqual(filterQuery({ ...EMPTY_FILTER, range: "1h" }, now), { from: "2026-12-18T11:00:00.000Z" });
  assert.deepEqual(
    filterQuery(
      { ...EMPTY_FILTER, imsi: " 0010100000 ", msisdn: "+1555", rat: "5g", dnn: "internet", setup: "UPF socket, SGW-U socket" },
      now,
    ),
    { imsi: "0010100000", msisdn: "1555", rat: "5g", dnn: "internet", setup: "UPF socket, SGW-U socket" },
  );
  // A custom range reads the browser's local time and sends UTC.
  const q = filterQuery({ ...EMPTY_FILTER, range: "custom", from: "2026-12-18T10:00", to: "" }, now);
  assert.equal(q.from, new Date("2026-12-18T10:00").toISOString());
  assert.equal(q.to, undefined);
  assert.deepEqual(filterQuery({ ...EMPTY_FILTER, range: "custom", from: "garbage" }, now), {});
  assert.equal(filterActive({ ...EMPTY_FILTER, rat: "unknown" }), true);
});

test("the CSV export carries the same filter", () => {
  const now = new Date("2026-12-18T12:00:00Z");
  assert.equal(exportURL(EMPTY_FILTER, now), "/api/v1/speedtests/export");
  assert.equal(
    exportURL({ ...EMPTY_FILTER, rat: "4g", imsi: "001010000000002", setup: "UPF native w4 b16/16, SGW-U socket" }, now),
    "/api/v1/speedtests/export?imsi=001010000000002&rat=4g&setup=UPF+native+w4+b16%2F16%2C+SGW-U+socket",
  );
});

test("the URL search keeps a valid UE filter and tab only", () => {
  assert.deepEqual(validateSpeedSearch({ imsi: "001010000000001", tab: "summary" }), { imsi: "001010000000001", tab: "summary" });
  assert.deepEqual(validateSpeedSearch({ imsi: "abc", tab: "other", setup: "" }), {});
  assert.deepEqual(validateSpeedSearch({ tab: "settings", setup: "UPF socket, SGW-U socket" }), { tab: "settings", setup: "UPF socket, SGW-U socket" });
});

const group = (key: string, down: number, n = 3): SpeedGroup =>
  ({
    key,
    label: key,
    tests: n,
    down_mbps: { count: n, median: down, min: down - 10, max: down + 10 },
    up_mbps: { count: n, median: 20, min: 10, max: 30 },
    ping_ms: { count: 0, median: 0, min: 0, max: 0 },
    first: "",
    last: "",
  }) as SpeedGroup;

test("the summary rows show median, min and max and flag the best setup", () => {
  const rows = summaryRows([group("A", 100), group("B", 300), group("C", 200)]);
  assert.equal(rows[1].best, true);
  assert.equal(rows[0].best, false);
  assert.deepEqual([rows[0].down, rows[0].downMin, rows[0].downMax], ["100", "90.0", "110"]);
  assert.equal(rows[0].ping, "—");
  // A single group is not "best" of anything.
  assert.equal(summaryRows([group("A", 100)])[0].best, false);
  assert.deepEqual(summaryRows([]), []);
});

test("percentage change between setups", () => {
  assert.equal(pctChange(100, 150), "+50%");
  assert.equal(pctChange(100, 92), "-8.0%");
  assert.equal(pctChange(0, 5), "—");
});

test("the retention form is validated", () => {
  assert.equal(validateRetention("10000", "90"), "");
  assert.equal(validateRetention("0", "0"), "");
  assert.match(validateRetention("-1", "90"), /Results to keep/);
  assert.match(validateRetention("1e3", "90"), /Results to keep/);
  assert.match(validateRetention("10", "4000"), /Days to keep/);
  assert.match(validateRetention("10", ""), /Days to keep/);
});

test('fmtDuration shows a dash for unknown timings', () => {
  assert.equal(fmtDuration(0), '—')
  assert.equal(fmtDuration(15500), '15.5 s')
})

test("the RAT badge: one access, or start and end when it changed", () => {
  assert.deepEqual([ratView("4g", "4g").text, ratView("4g", "4g").mixed], ["4G LTE", false]);
  assert.equal(ratView("5g", "5g").text, "5G NR");
  const m = ratView("4g", "5g");
  assert.deepEqual([m.text, m.mixed, m.tone], ["4G → 5G", true, "warn"]);
  assert.match(m.detail, /Started on 4G LTE, ended on 5G NR/);
  assert.equal(ratView("5g", "4g").text, "5G → 4G");
  // Only one end known: that one is shown, not flagged.
  assert.equal(ratView("", "5g").text, "5G NR");
  assert.equal(ratView("4g", "").text, "4G LTE");
  assert.equal(ratView("", "").text, "—");
  assert.equal(ratView("wifi", "wifi").text, "Wi-Fi");
});

test("a result that changed access shows the change in its row", () => {
  const r = resultRow(result({ rat_start: "4g" }), "UTC");
  assert.equal(r.rat, "4G → 5G");
  assert.equal(r.ratMixed, true);
});

test("a UE has one summary row per RAT, and mixed tests are counted", () => {
  const g = (rat: string, label: string, mixed = 0) =>
    ({ ...group("x", 100), key: "001010000000001", rat, label, mixed_tests: mixed }) as SpeedGroup;
  const rows = summaryRows([g("4g", "UE · 4G (LTE)"), g("5g", "UE · 5G (NR)"), g("4g>5g", "UE · 4G → 5G (mixed)", 2)]);
  assert.equal(new Set(rows.map((r) => r.rowKey)).size, 3);
  assert.deepEqual(rows.map((r) => r.key), ["001010000000001", "001010000000001", "001010000000001"]);
  assert.deepEqual(rows.map((r) => r.mixed), [0, 0, 2]);
});

test("the mixed filter goes to the API", () => {
  assert.deepEqual(filterQuery({ ...EMPTY_FILTER, rat: "mixed" }), { rat: "mixed" });
});
