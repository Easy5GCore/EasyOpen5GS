// Run: npm --prefix web test. Radio access helpers.
import { test } from "node:test";
import assert from "node:assert/strict";
import {
  dnnLive,
  liveSessions,
  liveStatus,
  fmtBps,
  mmWord,
  nullCiphering,
  plmnLabel,
  poolSize,
  radioIDTag,
  radioLabel,
  radioName,
  radioUEs,
  sinceTip,
  sliceLabel,
  sourcesDown,
  tacLabel,
  ueIPs,
  ueState,
  uesByIMSI,
  type RANUE,
} from "./ran.ts";

const ue = (x: Partial<RANUE>): RANUE =>
  ({
    imsi: "001010000000001",
    rat: "5g",
    mm_state: "registered",
    connected: true,
    pei: "",
    msisdn: [],
    guti: "",
    radio_id: 100,
    cell_id: 1,
    plmn: "00101",
    tac: 1,
    located_at: "",
    ciphering: "nea2",
    integrity: "nia2",
    ambr_ul: 0,
    ambr_dl: 0,
    slices: [],
    sessions: [],
    activity: "",
    since: "",
    since_source: "",
    ...x,
  }) as RANUE;

test("plmn, slice, tac and radio labels", () => {
  assert.equal(plmnLabel("00101"), "001-01");
  assert.equal(plmnLabel("310410"), "310-410");
  assert.equal(plmnLabel(""), "—");
  assert.equal(sliceLabel(1, "ffffff"), "SST 1");
  assert.equal(sliceLabel(1, ""), "SST 1");
  assert.equal(sliceLabel(2, "000001"), "2:000001");
  assert.equal(tacLabel(1, "4g"), "1 (0x0001)");
  assert.equal(tacLabel(256, "5g"), "256 (0x000100)");
  assert.equal(radioLabel({ name: "", id: 264040, rat: "4g" }), "eNB 264040");
  assert.equal(radioLabel({ name: "gnb-1", id: 1, rat: "5g" }), "gnb-1");
});

test("UE states read as words with tones", () => {
  assert.equal(mmWord("4g", "registered"), "attached");
  assert.equal(mmWord("5g", "registered"), "registered");
  assert.deepEqual(
    [ueState(ue({})).word, ueState(ue({})).tone],
    ["registered · connected", "ok"],
  );
  assert.deepEqual(
    [ueState(ue({ rat: "4g", connected: false })).word, ueState(ue({ rat: "4g", connected: false })).tone],
    ["attached · idle", "info"],
  );
  assert.equal(ueState(ue({ mm_state: "authentication" })).tone, "warn");
  assert.equal(ueState(ue({ mm_state: "unknown" })).word, "sessions only");
});

test("index, addresses, radios and sources", () => {
  const a = ue({ sessions: [{ dnn: "internet", id: 1, ipv4: "10.45.0.2", ipv6: "", sst: 1, sd: "", qos: 9, flows: 1, state: "active", radio_gtp: "" }] });
  const b = ue({ rat: "4g", radio_id: 7 });
  const m = uesByIMSI([a, b]);
  assert.equal(m.get("001010000000001")?.length, 2);
  assert.deepEqual(ueIPs(a), [{ dnn: "internet", ip: "10.45.0.2" }]);
  assert.equal(radioUEs({ rat: "5g", id: 100 }, [a, b]).length, 1);
  assert.equal(radioUEs({ rat: "4g", id: 0 }, [ue({ rat: "4g", radio_id: 0 })]).length, 0);
  assert.deepEqual(
    sourcesDown({ sources: [{ nf: "amf", path: "/ue-info", ok: false, error: "", items: 0 }, { nf: "smf", path: "/pdu-info", ok: true, error: "", items: 1 }] }),
    ["AMF /ue-info: no answer"],
  );
  assert.equal(dnnLive([{ dnn: "IMS", sessions: 2, sessions_4g: 1, sessions_5g: 1, ipv4: 2, ipv6: 0 }], "ims")?.sessions, 2);
});

test("formatting and checks", () => {
  assert.equal(fmtBps(1_000_000_000), "1 Gbit/s");
  assert.equal(fmtBps(1_500_000), "1.5 Mbit/s");
  assert.equal(fmtBps(0), "—");
  assert.ok(nullCiphering("nea0"));
  assert.ok(nullCiphering("EEA0"));
  assert.ok(!nullCiphering("nea2"));
  assert.equal(poolSize("10.45.0.0/16"), 65533);
  assert.equal(poolSize("10.45.0.0/30"), 1);
  assert.equal(poolSize("2001:db8::/48"), 0);
  assert.match(sinceTip("log", "radio", "MME"), /log line/);
  assert.match(sinceTip("nf_start", "ue", "AMF"), /some point after/);
});

import { isWifi, ratOf, ratTip, ueState as ueStateW, wifiEPDG, wifiUEs, RAT as RATW } from "./ran.ts";

test("wifi is its own RAT: label, tone, tooltip with the ePDG, state", () => {
  assert.equal(ratOf("wifi"), "wifi");
  assert.equal(RATW.wifi.label, "VoWiFi");
  assert.notEqual(RATW.wifi.tone, RATW["4g"].tone);
  assert.notEqual(RATW.wifi.tone, RATW["5g"].tone);
  assert.match(ratTip("wifi", "192.0.2.50"), /Wi-Fi Calling through the ePDG 192\.0\.2\.50; no radio/);
  assert.equal(ratTip("4g"), RATW["4g"].tip);
  const u = { rat: "wifi", mm_state: "registered", connected: true, epdg: "192.0.2.50" } as never;
  assert.equal(ueStateW(u).word, "connected");
  assert.equal(ueStateW(u).tone, "ok");
  assert.equal(isWifi(u), true);
  assert.deepEqual(wifiUEs([u, { rat: "4g" } as never]).length, 1);
  assert.equal(wifiEPDG([{ rat: "4g" } as never, u]), "192.0.2.50");
});

test("liveStatus names the state as one pill", () => {
  assert.deepEqual(liveStatus(undefined), { label: "Detached", tone: "neutral" });
  assert.deepEqual(liveStatus(ue({ rat: "4g" })), { label: "Attached", tone: "ok" });
  assert.deepEqual(liveStatus(ue({ rat: "5g" })), { label: "Registered", tone: "ok" });
  assert.deepEqual(liveStatus(ue({ rat: "5g", connected: false })), { label: "Idle", tone: "info" });
  assert.deepEqual(liveStatus(ue({ rat: "wifi" })), { label: "Wi-Fi", tone: "ok" });
  assert.equal(liveStatus(ue({ rat: "4g", mm_state: "authentication" })).tone, "warn");
});

test("liveSessions lists one line per session without repeats", () => {
  const s = (dnn: string, ipv4: string) => ({ dnn, ipv4, ipv6: "" }) as RANUE["sessions"][number];
  const a = ue({ rat: "4g", sessions: [s("internet", "192.0.2.10"), s("ims", "192.0.2.11")] });
  const b = ue({ rat: "5g", sessions: [s("internet", "192.0.2.10")] });
  assert.deepEqual(
    liveSessions([a, b]).map((x) => `${x.dnn} ${x.ipv4}`),
    ["internet 192.0.2.10", "ims 192.0.2.11"],
  );
  assert.deepEqual(liveSessions([]), []);
  const c = ue({ rat: "wifi", sessions: [s("IMS", "192.0.2.11"), s("ims", "")] });
  assert.equal(liveSessions([a, c]).length, 2);
});

test('radio name and ID tag follow one rule for 4G and 5G', () => {
  assert.equal(radioName({ name: '' }), null)
  assert.equal(radioName({ name: '  ' }), null)
  assert.equal(radioName({ name: 'gnb-1' }), 'gnb-1')
  assert.equal(radioIDTag({ id: 50, rat: '4g' }), 'eNB 0x32 / 50')
  assert.equal(radioIDTag({ id: 123456, rat: '5g' }), 'gNB 0x1e240 / 123456')
})
