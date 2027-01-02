// Run: npm --prefix web test. The additional PLMNs' helpers and explanations.
import { test } from "node:test";
import assert from "node:assert/strict";
import type { CoreSite as Site } from "./api.ts";
import {
  dnnChoices,
  EDITOR_INTRO,
  gutiNote,
  imsAvailable,
  imsDNNsOf,
  imsDomainOf,
  imsNote,
  maxExtraPLMNs,
  newExtraPLMN,
  noneText,
  NOT_COVERED,
  PLMN_TERMS,
  plmnID,
  REVIEW_INTRO,
  servedPLMNs,
  setExtraIMS,
  SUBSCRIBERS_NOTE,
  taiTotal,
  tacLabel,
} from "./plmn.ts";
import { canon } from "./core.ts";

function site(over: Partial<Site> = {}): Site {
  return {
    core_type: "both",
    identity: {
      mcc: "001", mnc: "01", tacs: [1], network_full: "EasyOpen5GS", network_short: "EO5GS",
      mme_gid: 2, mme_code: 1, amf_region: 2, amf_set: 1, amf_pointer: 0, slices: [{ sst: 1, sd: "" }],
    },
    network: { mode: "l3", nat_interface: "" },
    dnns: [
      { name: "internet", subnet: "10.45.0.0/16", gateway: "", dns: [], mtu: 1400, nat: true, announce: false },
      { name: "ims", subnet: "10.46.0.0/16", gateway: "", dns: [], mtu: 1380, nat: false, announce: true, purpose: "ims" },
      { name: "xcap", subnet: "10.47.0.0/16", gateway: "", dns: [], mtu: 1400, nat: true, announce: false, purpose: "ut" },
      { name: "iot", subnet: "10.48.0.0/16", gateway: "", dns: [], mtu: 1400, nat: true, announce: false },
    ],
    ims: { enabled: true, dnn: "ims" },
    ...over,
  } as Site;
}

test("a new additional PLMN preselects internet, IMS off, the primary's TACs", () => {
  const x = newExtraPLMN(site());
  assert.deepEqual(x, { mcc: "", mnc: "", tacs: [], ims: false, dnns: ["internet"] });
  const noInternet = site({ dnns: site().dnns.filter((d) => d.name !== "internet") });
  assert.deepEqual(newExtraPLMN(noInternet).dnns, ["iot"]);
});

test("the IMS and XCAP data networks are offered to an additional PLMN only with IMS on", () => {
  assert.deepEqual(dnnChoices(site()), { data: ["internet", "iot"], ims: ["ims", "xcap"] });
});

test("IMS on an additional PLMN adds the ims (and xcap) data networks, off takes them away", () => {
  const s = site({ ims: { enabled: true, dnn: "ims", xcap: true } as Site["ims"] });
  const x = newExtraPLMN(s);
  setExtraIMS(s, x, true);
  assert.equal(x.ims, true);
  assert.deepEqual(x.dnns, ["internet", "ims", "xcap"]);
  setExtraIMS(s, x, true); // twice: no duplicates
  assert.deepEqual(x.dnns, ["internet", "ims", "xcap"]);
  setExtraIMS(s, x, false);
  assert.equal(x.ims, false);
  assert.deepEqual(x.dnns, ["internet"]);
  assert.deepEqual(imsDNNsOf(site()), ["ims"]); // no xcap while the EasyIMS settings leave it out
  assert.equal(imsAvailable(site()), true);
  assert.equal(imsAvailable(site({ ims: { enabled: false, dnn: "ims" } as Site["ims"] })), false);
});

test("the IMS home domain of a PLMN, and what the switch says", () => {
  assert.equal(imsDomainOf("315", "010"), "ims.mnc010.mcc315.3gppnetwork.org");
  assert.equal(imsDomainOf("001", "01"), "ims.mnc001.mcc001.3gppnetwork.org");
  assert.equal(imsDomainOf("31", "010"), "");
  const x = { mcc: "315", mnc: "010", tacs: [], ims: true, dnns: ["internet", "ims"] };
  assert.match(imsNote(site(), x), /ims\.mnc010\.mcc315\.3gppnetwork\.org in EasyIMS too \(IMS setup, Network identity, Additional Home Domains\)/);
  assert.match(imsNote(site(), { ...x, ims: false }), /^Off: /);
  assert.match(imsNote(site({ ims: { enabled: false, dnn: "ims" } as Site["ims"] }), x), /EasyIMS settings are off/);
});

test("served PLMNs: primary first, empty TACs take the primary's", () => {
  const s = site();
  s.identity.extra_plmns = [
    { mcc: "315", mnc: "010", tacs: [], dnns: ["internet"] },
    { mcc: "999", mnc: "70", tacs: [2, 3], dnns: ["internet"] },
  ];
  const ps = servedPLMNs(s);
  assert.deepEqual(ps.map((p) => plmnID(p.mcc, p.mnc)), ["001-01", "315-010", "999-70"]);
  assert.deepEqual(ps[1].tacs, [1]);
  assert.equal(tacLabel(ps[1]), "TACs: Same as the primary (1)");
  assert.equal(tacLabel(ps[2]), "TACs: 2, 3");
  assert.equal(tacLabel(ps[0]), "TAC: 1");
  assert.equal(taiTotal(s), 4);
});

test("limits follow EasyCore-gOpen5GS: 31 with the MME only, 11 once 5G is on", () => {
  assert.equal(maxExtraPLMNs("4g"), 31);
  assert.equal(maxExtraPLMNs("both"), 11);
  assert.equal(maxExtraPLMNs("5g"), 11);
});

test("every token the editor shows is explained", () => {
  for (const [key, t] of Object.entries(PLMN_TERMS)) {
    assert.ok(t.help.length > 30 && t.help.endsWith("."), `${key}: ${t.help}`);
  }
  // Every upper-case token in the editor's texts (its intro, the terms, the
  // notes) is the label of a term with its explanation.
  const labels = new Set(Object.values(PLMN_TERMS).flatMap((t) => t.label.split(/[ /]+/)));
  const texts = [
    EDITOR_INTRO,
    NOT_COVERED,
    SUBSCRIBERS_NOTE,
    REVIEW_INTRO,
    noneText(site()),
    noneText(site({ core_type: "5g" })),
    ...Object.values(PLMN_TERMS).map((t) => t.help),
    ...gutiNote(site()),
    imsNote(site(), { mcc: "315", mnc: "010", tacs: [], ims: true, dnns: [] }),
    imsNote(site(), { mcc: "", mnc: "", tacs: [], ims: false, dnns: [] }),
    imsNote(site({ ims: { enabled: false, dnn: "ims" } as Site["ims"] }), { mcc: "", mnc: "", tacs: [], dnns: [] }),
  ].join(" ");
  const tokens = new Set(texts.match(/\b[A-Z][A-Z0-9]+\b/g) ?? []);
  for (const tk of tokens) assert.ok(labels.has(tk), `${tk} has no explanation`);
  assert.ok(tokens.size >= 10);
  assert.match(NOT_COVERED, /IMS home domain added in EasyIMS \(Additional Home Domains\)/);
});

test("the GUTI note says what each core type does", () => {
  const both = gutiNote(site());
  assert.equal(both.length, 2);
  assert.match(both[0], /4G: the MME gives a phone a GUTI of the PLMN of the cell it attached on/);
  assert.match(both[0], /A phone that attached on 001-01 gets 001-01\./);
  assert.match(both[1], /5G: the AMF gives a phone a 5G-GUTI of the PLMN of the cell it registered on/);
  for (const t of both) assert.match(t, /tracking area list holds only that PLMN's areas/);
  assert.equal(gutiNote(site({ core_type: "4g" })).length, 1);
  assert.match(gutiNote(site({ core_type: "5g" }))[0], /^5G:/);
});

test("no additional PLMN is the same plan as an empty list", () => {
  const a = site();
  const b = site();
  b.identity.extra_plmns = [];
  assert.equal(canon(a), canon(b));
  b.identity.extra_plmns = [newExtraPLMN(b)];
  assert.notEqual(canon(a), canon(b));
});
