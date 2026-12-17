// Run: npm --prefix web test. The appliance's 3GPP DNS names the Advanced
// editor offers, derived from the PLMN the open files already name.
import { test } from "node:test";
import assert from "node:assert/strict";
import { applianceDnsNames, findPlmns, hostnameBefore, isValuePosition, NF_5GC, NF_EPC } from "./editordns.ts";

test("PLMNs come from the 3GPP names in the texts, most used first", () => {
  const amf = "sbi:\n  server:\n    - address: amf.5gc.mnc070.mcc999.3gppnetwork.org\n  nrf: nrf.5gc.mnc070.mcc999.3gppnetwork.org";
  const mme = 'Identity = "mme.epc.mnc001.mcc001.3gppnetwork.org";';
  assert.deepEqual(findPlmns([amf, mme]), [
    { mcc: "999", mnc: "070" },
    { mcc: "001", mnc: "001" },
  ]);
  assert.deepEqual(findPlmns(["metrics.AMF.5GC.MNC070.MCC999.3GPPNETWORK.ORG"]), [{ mcc: "999", mnc: "070" }]);
  assert.deepEqual(findPlmns(["pcscf.ims.mnc001.mcc001.3gppnetwork.org"]), [{ mcc: "001", mnc: "001" }]);
  assert.deepEqual(findPlmns(["amf.5gc.mnc70.mcc999.3gppnetwork.org", "example.org"]), []);
});

test("the appliance names: every 5GC and EPC function of each PLMN", () => {
  const names = applianceDnsNames([{ mcc: "999", mnc: "070" }]);
  assert.equal(names.length, NF_5GC.length + NF_EPC.length);
  assert.equal(names[0].name, "nrf.5gc.mnc070.mcc999.3gppnetwork.org");
  assert.ok(names.some((n) => n.name === "bsf.5gc.mnc070.mcc999.3gppnetwork.org"));
  assert.ok(names.some((n) => n.name === "pgw.epc.mnc070.mcc999.3gppnetwork.org" && n.domain === "epc"));
  assert.ok(names.some((n) => n.name === "smf.epc.mnc070.mcc999.3gppnetwork.org"));
  assert.equal(applianceDnsNames([]).length, 0);
});

test("the host name being typed", () => {
  assert.deepEqual(hostnameBefore("  - address: amf.5gc"), { start: 13, text: "amf.5gc" });
  assert.deepEqual(hostnameBefore("uri: http://nrf.5"), { start: 12, text: "nrf.5" });
  assert.deepEqual(hostnameBefore("x = "), { start: 4, text: "" });
});

test("values, not keys or comments, get the names", () => {
  assert.equal(isValuePosition("yaml", "    - address: amf"), true);
  assert.equal(isValuePosition("yaml", "      - amf"), true);
  assert.equal(isValuePosition("yaml", "    addr"), false);
  assert.equal(isValuePosition("yaml", "    uri: http://nrf"), true);
  assert.equal(isValuePosition("yaml", "  # address: amf"), false);
  assert.equal(isValuePosition("freediameter", 'Identity = "mme'), true);
  assert.equal(isValuePosition("freediameter", "Ident"), false);
  assert.equal(isValuePosition("freediameter", '# ConnectTo = "x'), false);
  assert.equal(isValuePosition("chrony", "server ntp"), true);
  assert.equal(isValuePosition("chrony", "serv"), false);
  assert.equal(isValuePosition("bind", "    forwarders { 10."), true);
  assert.equal(isValuePosition("bind", "  // zone amf"), false);
  assert.equal(isValuePosition("dns", "amf IN A"), true);
  assert.equal(isValuePosition("dns", "amf"), false);
  assert.equal(isValuePosition("dns", "; amf IN CNAME x"), false);
  assert.equal(isValuePosition("hosts", "10.0.0.1 amf"), true);
});
