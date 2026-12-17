// Run: npm --prefix web test. The subscriber form, its body, templates and
// the SIM generator.
import { test } from "node:test";
import assert from "node:assert/strict";
import type { Subscriber } from "./api.ts";
import {
  checkForm,
  csvRows,
  deriveOPc,
  emptyForm,
  fieldErrors,
  fmtRate,
  formFrom,
  fromTemplate,
  hasBit,
  imsiRange,
  isIPv6,
  isPrefix,
  maskKey,
  msisdnRange,
  profileOf,
  randomHex,
  sessionDefaults,
  setBit,
  setServerSessionDefaults,
  simCsv,
  sliceLabel,
  toInput,
} from "./subscribers.ts";

const K = "465b5ce8b199b49faa5f0a2ee238a6bc";
const OPC = "e8ed289deba952e4283b54e88e6183ca";

test("a new subscriber needs IMSI, K and OPc", () => {
  const f = emptyForm(["internet", "ims"]);
  assert.deepEqual(
    f.slices[0].sessions.map((s) => s.dnn),
    ["internet"],
  );
  const e = checkForm(f, true);
  assert.ok(e.imsi && e.k && e.opc);
  const ok = { ...f, imsi: "999700000000001", k: K, opc: OPC, msisdn: "0123456789" };
  assert.deepEqual(checkForm(ok, true), {});
  assert.ok(checkForm({ ...ok, msisdn: "12ab" }, true).msisdn);
  assert.ok(checkForm({ ...ok, msisdn: "111, 222, 333" }, true).msisdn, "Open5GS keeps two numbers");
  assert.ok(checkForm({ ...ok, imeisv: "12" }, true).imeisv);
  const badSd = structuredClone(ok);
  badSd.slices[0].sd = "12";
  assert.ok(checkForm(badSd, true)["slices.0.sd"]);
  const none = structuredClone(ok);
  none.slices[0].sessions = [];
  assert.ok(checkForm(none, true)["slices.0.sessions"]);
});

test("session and PCC checks name the field", () => {
  const f = { ...emptyForm(["internet"]), imsi: "999700000000001", k: K, opc: OPC };
  const s = f.slices[0].sessions[0];
  s.static_ipv4 = "10.0.0.300";
  s.static_ipv6 = "2001:db8::1";
  s.ipv4_framed_routes = "192.168.1.0/24\n10.0.0.0/33";
  s.ambr.uplink.value = 0;
  s.pcc_rules = [
    { key: "p", qci: 1, arp_priority: 2, arp_capability: 2, arp_vulnerability: 1, mbr: { uplink: { value: 1, unit: 2 }, downlink: { value: 1, unit: 2 } }, gbr: { uplink: { value: 0, unit: 2 }, downlink: { value: 0, unit: 2 } }, flows: [{ direction: 1, description: "deny all" }] },
  ];
  const e = checkForm(f, true);
  assert.ok(e["slices.0.sessions.0.static_ipv4"]);
  assert.equal(e["slices.0.sessions.0.static_ipv6"], undefined);
  assert.ok(e["slices.0.sessions.0.ipv4_framed_routes"]?.includes("10.0.0.0/33"));
  assert.ok(e["slices.0.sessions.0.ambr.uplink"]);
  assert.ok(e["slices.0.sessions.0.pcc_rules.0.flows.0"]);
});

test("editing keeps the stored keys when left empty, and the SQN unless edited", () => {
  const f = { ...emptyForm(["internet"]), imsi: "999700000000001", sqn: "4321", sqnStored: "4321" };
  assert.deepEqual(checkForm(f, false), {});
  const b = toInput(f);
  assert.equal(b.k, "");
  assert.equal(b.opc, "");
  assert.equal(b.op, "");
  assert.equal(b.sqn, undefined);
  assert.equal(b.imeisv, "", "an emptied IMEISV is sent to clear it");
  assert.equal(toInput({ ...f, sqn: "1" }).sqn, 1);
  const c = toInput({ ...f, imeisv: "" }, true);
  assert.equal(c.imeisv, undefined, "a new SIM without IMEISV leaves it out");
});

const stored: Subscriber = {
  imsi: "999700000000001",
  msisdn: ["0100000001"],
  imeisv: "3534900698733201",
  k: "",
  opc: "",
  op: "",
  amf: "8000",
  sqn: 97,
  ambr: { uplink: { value: 1, unit: 3 }, downlink: { value: 2, unit: 3 } },
  ambr_ul_mbps: 1000,
  ambr_dl_mbps: 2000,
  subscriber_status: 1,
  network_access_mode: 2,
  operator_determined_barring: 5,
  subscribed_rau_tau_timer: 54,
  access_restriction_data: 32,
  mme_host: "mme.epc",
  mme_realm: "epc",
  mme_seen: "",
  purge_flag: false,
  has_k: true,
  has_opc: true,
  has_op: false,
  slices: [
    {
      sst: 1,
      sd: "000001",
      default: true,
      sessions: [
        {
          dnn: "internet",
          type: 1,
          qci: 9,
          arp_priority: 8,
          arp_capability: 1,
          arp_vulnerability: 2,
          ambr: { uplink: { value: 100, unit: 2 }, downlink: { value: 200, unit: 2 } },
          ambr_ul_mbps: 100,
          ambr_dl_mbps: 200,
          static_ipv4: "10.45.0.9",
          static_ipv6: "",
          smf_ipv4: "",
          smf_ipv6: "",
          ipv4_framed_routes: ["192.168.9.0/24"],
          ipv6_framed_routes: [],
          lbo_roaming_allowed: true,
          pcc_rules: [
            {
              qci: 1,
              arp_priority: 2,
              arp_capability: 2,
              arp_vulnerability: 1,
              mbr: { uplink: { value: 128, unit: 1 }, downlink: { value: 128, unit: 1 } },
              gbr: { uplink: { value: 64, unit: 1 }, downlink: { value: 64, unit: 1 } },
              flows: [{ direction: 1, description: "permit out udp from any to 10.45.0.9" }],
            },
          ],
        },
      ],
    },
  ],
};

test("a stored subscriber round-trips through the form", () => {
  const f = formFrom(stored);
  assert.deepEqual(checkForm(f, false), {});
  const b = toInput(f);
  assert.deepEqual(b.ambr, stored.ambr);
  assert.equal(b.subscriber_status, 1);
  assert.equal(b.operator_determined_barring, 5);
  const s = b.slices[0].sessions![0];
  assert.equal(s.type, 1);
  assert.equal(s.arp_vulnerability, 2);
  assert.deepEqual(s.ipv4_framed_routes, ["192.168.9.0/24"]);
  assert.deepEqual(s.ipv6_framed_routes, []);
  assert.equal(s.pcc_rules![0].flows[0].description, "permit out udp from any to 10.45.0.9");
  assert.deepEqual(s.pcc_rules![0].gbr, stored.slices[0].sessions[0].pcc_rules[0].gbr);
  assert.equal(b.slices[0].sd, "000001");
});

test("copying a profile drops identity, keys and fixed addresses", () => {
  const f = profileOf(stored);
  assert.equal(f.imsi, "");
  assert.equal(f.msisdn, "");
  assert.equal(f.imeisv, "");
  assert.equal(f.slices[0].sessions[0].static_ipv4, "");
  assert.equal(f.slices[0].sessions[0].pcc_rules.length, 1);
  assert.equal(f.subscriber_status, 1);
  assert.notEqual(f.slices[0].key, formFrom(stored).slices[0].key);
});

test("templates", () => {
  const v = fromTemplate("voice", ["internet", "ims"]);
  assert.deepEqual(
    v.slices[0].sessions.map((s) => [s.dnn, s.qci, s.arp_priority]),
    [
      ["internet", 9, 8],
      ["ims", 5, 1],
    ],
  );
  const vx = fromTemplate("voice", ["xcap", "ims", "internet"]);
  assert.deepEqual(
    vx.slices[0].sessions.map((s) => [s.dnn, s.qci, s.arp_priority]),
    [
      ["internet", 9, 8],
      ["ims", 5, 1],
      ["xcap", 9, 8],
    ],
  );
  const iot = fromTemplate("iot", ["data"]);
  assert.equal(iot.slices[0].sessions[0].dnn, "data");
  assert.equal(iot.slices[0].sessions[0].type, 1);
  assert.equal(iot.network_access_mode, 2);
  assert.equal(fmtRate(iot.ambr.uplink), "1 Mbps");
});

test("SIM generator ranges and keys", async () => {
  assert.deepEqual(imsiRange("00101", "1", 3), ["001010000000001", "001010000000002", "001010000000003"]);
  assert.equal(imsiRange("310410", "99", 1)[0], "310410000000099");
  assert.throws(() => imsiRange("00101", "9999999999", 2), /runs past/);
  assert.throws(() => imsiRange("00101", "1", 1001));
  assert.deepEqual(msisdnRange("0100000009", 2), ["0100000009", "0100000010"]);
  assert.deepEqual(msisdnRange("", 2), ["", ""]);
  const k = randomHex(16);
  assert.match(k, /^[0-9A-F]{32}$/);
  assert.notEqual(k, randomHex(16));
  // TS 35.208 test set 1.
  assert.equal(await deriveOPc("465B5CE8B199B49FAA5F0A2EE238A6BC", "CDC202D5123E20F62B6D676AC72CB318"), "CD63CB71954A9F4E48A5994E37A02BAF");
  const csv = simCsv([{ imsi: "001010000000001", k, opc: "AB".repeat(16), amf: "8000", msisdn: "" }]);
  assert.equal(csv.split("\n")[0], "imsi,k,opc,amf,msisdn");
  assert.equal(csvRows(csv), 1);
});

test("helpers", () => {
  assert.equal(maskKey("0123456789abcdef"), "0123••••••••cdef");
  assert.equal(sliceLabel(1, ""), "1");
  assert.equal(sliceLabel(1, "000001"), "1:000001");
  assert.equal(setBit(0, 2, true), 4);
  assert.equal(setBit(5, 0, false), 4);
  assert.ok(hasBit(32, 5));
  assert.ok(isIPv6("2001:db8::1") && isIPv6("::1") && isIPv6("::ffff:10.0.0.1") && !isIPv6("10.0.0.1") && !isIPv6("2001:db8:::1"));
  assert.ok(isPrefix("10.0.0.0/8", true) && !isPrefix("10.0.0.0", true) && isPrefix("2001:db8::/32", false));
  const e = fieldErrors(new Error("the subscriber is not valid: x: body.slices[0].sessions[1].dnn is required; body.k must be 32 hex digits"));
  assert.equal(e["slices.0.sessions.1.dnn"], "is required");
  assert.equal(e.k, "must be 32 hex digits");
});

test("session defaults follow the server's DNN purposes", () => {
  // Before the server answers: a DNN named ims is the IMS one.
  assert.equal(sessionDefaults("ims").qci, 5);
  assert.equal(sessionDefaults("internet").qci, 9);
  const d = { type: 3, qci: 9, arp_priority: 8, arp_capability: 1, arp_vulnerability: 1, ambr: { uplink: { value: 1, unit: 3 }, downlink: { value: 1, unit: 3 } } };
  const ims = { ...d, qci: 5, arp_priority: 1, ambr: { uplink: { value: 10, unit: 2 }, downlink: { value: 10, unit: 2 } } };
  setServerSessionDefaults({ default: d, dnns: { voice: { purpose: "ims", session: ims }, ims: { purpose: "", session: d } } });
  try {
    const v = sessionDefaults("Voice");
    assert.equal(v.qci, 5);
    assert.equal(v.arp_priority, 1);
    assert.deepEqual(v.ambr.downlink, { value: 10, unit: 2 });
    assert.equal(sessionDefaults("ims").qci, 9);
    assert.equal(sessionDefaults("other").arp_priority, 8);
  } finally {
    setServerSessionDefaults(undefined);
  }
});
