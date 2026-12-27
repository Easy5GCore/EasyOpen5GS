// Run: npm --prefix web test. The IMS & voice checklist.
import { test } from "node:test";
import assert from "node:assert/strict";
import type { Schemas } from "./api.ts";
import { checkCounts, checklistMarkdown, imsChecklist } from "./imscheck.ts";

const dnn = (name: string, x: Partial<Schemas["CoreDNN"]> = {}): Schemas["CoreDNN"] =>
  ({ name, subnet: "10.46.0.0/16", gateway: "", dns: [], mtu: 1400, nat: false, announce: true, ...x }) as Schemas["CoreDNN"];

const site = (dnns: Schemas["CoreDNN"][], ct = "both") => ({ core_type: ct, dnns }) as unknown as Schemas["CoreSite"];

const ims = (x: Partial<Schemas["CoreIMS"]> = {}) =>
  ({
    enabled: true,
    dnn: "ims",
    pcscf: ["192.0.2.10"],
    pcscf_identity: "pcscf.ims.mnc001.mcc001.3gppnetwork.org",
    pcscf_address: "192.0.2.10",
    pcscf_port: 3871,
    n5: true,
    xcap: true,
    dns: "192.0.2.12",
    networks: [],
    ...x,
  }) as Schemas["CoreIMS"];

const status = (state: string) =>
  ({
    bgp: { enabled: true, asn: 65001, neighbors: [{ address: "192.0.2.1", description: "", remote_as: 65010, state, up_ms: 1, received: 0, accepted: 0, sent: 2 }] },
    diameter: { rx_aar: 3 },
  }) as unknown as Schemas["CoreStatus"];

const by = (cs: ReturnType<typeof imsChecklist>) => Object.fromEntries(cs.map((c) => [c.key, c.state]));

test("a linked core meets the core-side requirements", () => {
  const cs = imsChecklist({
    applied: ims(),
    site: site([dnn("internet", { nat: true, announce: false }), dnn("ims"), dnn("xcap", { purpose: "ut" })]),
    view: { scp_reachable: true, pcrf_reachable: true, scp_name: "scp.5gc" } as Schemas["CoreIMSView"],
    status: status("Established"),
    withIMS: 2,
    subscribers: 3,
  });
  const s = by(cs);
  for (const k of ["ims_apn", "pcscf", "routing", "ims_voice", "rx", "freediameter", "n5", "xcap", "dns"]) assert.equal(s[k], "met", k);
  assert.equal(s.ran_qci1, "manual");
  assert.equal(s.sim_keys, "manual");
  assert.equal(s.wifi, "na");
  assert.match(cs.find((c) => c.key === "rx")!.detail, /AA-Requests since the PCRF started: 3/);
  assert.match(cs.find((c) => c.key === "ims_apn")!.detail, /2 of 3 subscribers/);
});

test("what is missing is an action, with where to fix it", () => {
  const cs = imsChecklist({
    applied: ims({ enabled: false, pcscf: [], pcscf_identity: "", n5: false }),
    site: site([dnn("internet", { nat: true, announce: false })]),
    view: undefined,
    withIMS: 0,
  });
  const s = by(cs);
  assert.equal(s.ims_apn, "action");
  assert.equal(s.pcscf, "action");
  assert.equal(s.rx, "action");
  assert.equal(s.n5, "action");
  assert.equal(s.xcap, "action");
  assert.equal(cs.find((c) => c.key === "ims_apn")!.link?.to, "/ims");
});

test("a NATed IMS pool and a down BGP session", () => {
  const nat = imsChecklist({ applied: ims(), site: site([dnn("ims", { nat: true, announce: false })]), view: undefined });
  assert.equal(by(nat).routing, "action");
  const down = imsChecklist({ applied: ims(), site: site([dnn("ims")]), view: undefined, status: status("Active") });
  assert.equal(by(down).routing, "warn");
  const g5 = imsChecklist({ applied: ims(), site: site([dnn("ims")], "5g"), view: undefined });
  assert.equal(by(g5).rx, "na");
  assert.equal(by(g5).freediameter, "na");
  const c = checkCounts(down);
  assert.equal(c.warn, 1);
  assert.match(checklistMarkdown(down), /^# EasyIMS core requirements/);
});

test("Wi-Fi calling lists what the ePDG must reach, and asks for addresses it cannot reach", () => {
  const need = (interface_: string, nf: string, reachable: boolean) =>
    ({ interface: interface_, nf, proto: "udp", port: 2123, address: reachable ? "10.10.51.33" : "", from: "the ePDG", reachable }) as Schemas["CoreEPDGNeed"];
  const run = (needs: Schemas["CoreEPDGNeed"][]) =>
    imsChecklist({
      applied: ims({ epdg: "10.10.52.30", aaa_peers: [{ identity: "aaa.epc.mnc001.mcc001.3gppnetwork.org", address: "10.10.52.31", port: 0 }] }),
      site: site([dnn("ims")]),
      view: { epdg_needs: needs } as Schemas["CoreIMSView"],
    }).find((c) => c.key === "wifi")!;
  const ok = run([need("S2b (GTP-C)", "smf", true)]);
  assert.equal(ok.state, "met");
  assert.match(ok.detail, /S2b \(GTP-C\): UDP 2123 on 10\.10\.51\.33 \(SMF\), open to the ePDG/);
  const stuck = run([need("S2b (GTP-C)", "smf", false)]);
  assert.equal(stuck.state, "action");
  assert.match(stuck.todo ?? "", /An address per function/);
});
