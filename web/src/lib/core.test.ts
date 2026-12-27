// Run: npm --prefix web test. The core setup wizard's pure helpers.
import { test } from "node:test";
import assert from "node:assert/strict";
import type { CoreHostFacts as HostFacts, CoreSite as Site } from "./api.ts";
import {
  blockSize,
  canon,
  count,
  enabledNFs,
  firstHost,
  hostAddresses,
  imsDNN,
  inPrefix,
  l2Clash,
  listenerTerm,
  neededRan,
  newDNN,
  nfRoles,
  ospfTone,
  parseCIDR,
  problemsAt,
  stepOfField,
  suggestAddress,
  TERMS,
  toBody,
  withRanBindings,
} from "./core.ts";

const facts: HostFacts = {
  default_interface: "ens18",
  mgmt_address: "198.51.100.232/24",
  interfaces: [
    { name: "lo", kind: "loopback", mac: "", addresses: ["127.0.0.1/8"], up: true },
    { name: "ens18", kind: "ethernet", mac: "aa", addresses: ["198.51.100.232/24", "198.51.100.233/24"], up: true },
    { name: "ens19", kind: "ethernet", mac: "bb", addresses: [], up: true },
  ],
};

function site(over: Partial<Site> = {}): Site {
  return {
    core_type: "both",
    identity: {
      mcc: "999", mnc: "70", tacs: [1], network_full: "EasyOpen5GS", network_short: "EO5GS",
      mme_gid: 2, mme_code: 1, amf_region: 2, amf_set: 1, amf_pointer: 0, slices: [{ sst: 1, sd: "" }],
    },
    network: {
      mode: "l2",
      l2: {
        s1mme: { interface: "ens18", address: "198.51.100.232/24" },
        s1u: { interface: "ens18", address: "198.51.100.232/24" },
        n2: { interface: "ens18", address: "198.51.100.232/24" },
        n3: { interface: "ens18", address: "" },
      },
      nat_interface: "ens18",
    },
    dnns: [{ name: "internet", subnet: "10.45.0.0/16", gateway: "", dns: ["8.8.8.8"], mtu: 1400, nat: true }],
    ...over,
  };
}

test("enabled NFs per core type match the server's table", () => {
  assert.equal(enabledNFs("4g").length, 9);
  assert.equal(enabledNFs("5g").length, 11);
  assert.equal(enabledNFs("both").length, 16);
  assert.deepEqual(enabledNFs("both").slice(0, 3), ["mme", "sgwc", "sgwu"]);
  assert.ok(!enabledNFs("4g").includes("amf"));
  assert.ok(!enabledNFs("5g").includes("mme"));
});

test("RAN interfaces per core type", () => {
  assert.deepEqual(neededRan("4g").map((r) => r.key), ["s1mme", "s1u"]);
  assert.deepEqual(neededRan("5g").map((r) => r.key), ["n2", "n3"]);
  assert.equal(neededRan("both").length, 4);
});

test("every role shown has an explanation", () => {
  for (const ct of ["4g", "5g", "both"] as const) {
    for (const nf of enabledNFs(ct)) {
      for (const r of nfRoles(nf, ct)) assert.ok(TERMS[r]?.help, `${nf} ${r}`);
    }
  }
  assert.equal(listenerTerm("mme", "s1ap").label, "S1-MME");
  assert.equal(listenerTerm("amf", "ngap").label, "N2");
  assert.equal(listenerTerm("upf", "gtpu", "N3").label, "N3");
  assert.equal(listenerTerm("nrf", "sbi").label, "SBI");
  // Every role internal/core can report has a label and an explanation.
  const roles = ["sbi", "gtpc", "gtpu", "pfcp", "s1ap", "ngap", "diameter", "diameter-tls", "metrics"];
  for (const nf of enabledNFs("both")) {
    for (const r of roles) {
      const t = listenerTerm(nf, r);
      assert.ok(t.help && t.help !== r, `${nf} ${r}`);
    }
  }
});

test("IPv4 helpers", () => {
  assert.deepEqual(parseCIDR("10.10.50.96/27"), { ip: 0x0a0a3260, bits: 27 });
  assert.equal(parseCIDR("10.10.50.96"), null);
  assert.equal(parseCIDR("300.0.0.1/24"), null);
  assert.equal(firstHost("10.45.0.0/16"), "10.45.0.1");
  assert.equal(firstHost("10.10.50.96/27"), "10.10.50.97");
  assert.ok(inPrefix("10.10.50.100", "10.10.50.96/27"));
  assert.ok(!inPrefix("10.10.50.128", "10.10.50.96/27"));
  assert.equal(blockSize("10.10.50.96/27"), 30);
  assert.equal(hostAddresses(facts).length, 2);
});

test("suggestAddress skips the host's own and avoided addresses", () => {
  assert.equal(suggestAddress(facts, "ens18"), "198.51.100.234/24");
  assert.equal(suggestAddress(facts, "ens18", ["198.51.100.234/24"]), "198.51.100.235/24");
  assert.equal(suggestAddress(facts, "ens19"), "");
});

test("a fresh 4G+5G L2 draft gets a second address for N3", () => {
  const s = withRanBindings(site(), facts);
  assert.equal(s.network.l2?.n3?.address, "198.51.100.234/24");
  assert.equal(l2Clash(s), "");
  const clash = site();
  clash.network.l2!.n3 = { interface: "ens18", address: "198.51.100.232/24" };
  assert.match(l2Clash(clash), /UDP port 2152/);
  // 5G only: N3 may share the management address.
  const five = withRanBindings(site({ core_type: "5g" }), facts);
  assert.equal(five.network.l2?.n3?.address, "198.51.100.232/24");
});

test("toBody drops bindings and /32s the core type doesn't use", () => {
  const s = site({ core_type: "4g" });
  s.network.l3 = {
    transit_interface: "ens19", transit_address: "", area: "0.0.0.0", block: "10.10.50.96/27",
    nf_addresses: { mme: "10.10.50.97", amf: "10.10.50.104" }, ospf_priority: 0, hello: 10, dead: 40,
    mtu_ignore: false, auth: "none", source_nf: "scp",
  };
  const b = toBody({ ...s, $schema: "x" } as Site);
  assert.deepEqual(Object.keys(b.network.l2!), ["s1mme", "s1u"]);
  assert.deepEqual(b.network.l3!.nf_addresses, { mme: "10.10.50.97" });
  assert.equal(b.dnns[0].gateway, "10.45.0.1");
  assert.ok(!("$schema" in b));
  assert.equal(canon(s), canon(structuredClone(s)));
});

test("DNN helpers pick a free pool", () => {
  const d = newDNN([{ name: "internet", subnet: "10.45.0.0/16", gateway: "", dns: [], mtu: 1400, nat: true }]);
  assert.equal(d.subnet, "10.46.0.0/16");
  assert.equal(d.gateway, "10.46.0.1");
  assert.deepEqual(imsDNN([]).pcscf, []);
  assert.equal(imsDNN([]).name, "ims");
});

test("problems route to their step and field", () => {
  const ps = [
    { field: "network.l2.n3.address", message: "x", severity: "error" },
    { field: "dnns[0].subnet", message: "y", severity: "error" },
  ];
  assert.equal(problemsAt(ps, "network.l2").length, 1);
  assert.equal(problemsAt(ps, "dnns").length, 1);
  assert.equal(problemsAt(ps, "network.l").length, 0);
  assert.equal(stepOfField("identity.mcc"), "core");
  assert.equal(stepOfField("core_type"), "core");
  assert.equal(stepOfField("network.l3.block"), "networking");
  assert.equal(stepOfField("network.nat_interface"), "dnns");
  assert.equal(stepOfField("dnns[1].pcscf[0]"), "dnns");
});

test("overview helpers", () => {
  assert.equal(count(-1), "—");
  assert.equal(count(0), "0");
  assert.equal(ospfTone("Full/DROther"), "ok");
  assert.equal(ospfTone("ExStart/DROther"), "warn");
  assert.equal(ospfTone("2-Way/DROther"), "info");
  // 2-Way toward the DR or BDR (or with no role) is not up yet: same rule
  // as the Dynamic routing tab (routing.ts ospfNeighborUp).
  assert.equal(ospfTone("2-Way/DR"), "warn");
  assert.equal(ospfTone("2-Way/Backup"), "warn");
  assert.equal(ospfTone("2-Way"), "warn");
  assert.equal(ospfTone("Down"), "err");
});
