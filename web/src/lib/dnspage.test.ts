// Run: npm --prefix web test. The DNS page's words and helpers.
import { test } from "node:test";
import assert from "node:assert/strict";
import {
  checkLabel,
  syncState,
  syncStates,
  bgpRouteText,
  nodeLabel,
  bindBanner,
  changeText,
  dnsMode,
  dnsModes,
  handoverState,
  handoverStates,
  handoverStep,
  handoverSteps,
  smfWarning,
  stepState,
  stepStates,
  filterRecords,
  flagsText,
  lookupServers,
  modelChanged,
  netFields,
  netOutcome,
  parseModel,
  purposeInfo,
  rcode,
  recordRules,
  ruleCounts,
  ruleInfo,
  scopes,
  sourceState,
  tabOrder,
  tabs,
  visibleTabs,
  zonePurposes,
} from "./dnspage.ts";

const word = String.raw`(\(?([A-Z0-9][A-Za-z0-9-]*|ns[12]|ePDG)\)?|of|the|and)`;
const titleCase = new RegExp(`^${word}( ${word})*$`);

test("every tab, rule, purpose and scope has Title Case words and an explanation", () => {
  for (const t of tabOrder) {
    assert.match(tabs[t].title, titleCase, t);
    assert.ok(tabs[t].explain.length > 60, t);
  }
  for (const [k, v] of Object.entries({ ...recordRules, ...zonePurposes, ...scopes, ...netFields, ...lookupServers })) {
    assert.match(v.title, titleCase, k);
    assert.ok(v.explain.length > 25, k);
  }
});

test("the BIND tab stays (a cache after the handover); the banner follows the DNS mode", () => {
  assert.deepEqual(visibleTabs("local"), tabOrder);
  assert.deepEqual(visibleTabs("easydns"), tabOrder);
  assert.equal(bindBanner(false, "local"), null);
  assert.equal(bindBanner(true, "easydns"), null);
  assert.equal(bindBanner(true, "local"), "EasyDNS is linked: hand over to make it the only authoritative DNS");
  assert.equal(bindBanner(true, undefined), "EasyDNS is linked: hand over to make it the only authoritative DNS");
});

test("handover words", () => {
  assert.equal(handoverState(undefined).title, "Not Run");
  assert.equal(handoverState("done").tone, "ok");
  assert.equal(handoverState("odd").title, "odd");
  assert.equal(handoverStep("core").title, "Core Deployment");
  assert.equal(stepState("failed").tone, "err");
  assert.equal(smfWarning([]), null);
  assert.match(smfWarning(["192.0.2.53"]) ?? "", /192\.0\.2\.53 is dropped/);
  assert.equal(changeText(["a"], ["a"]), "No Change: a");
  assert.equal(changeText(["a"], ["b", "c"]), "a → b, c");
  assert.equal(changeText(null, []), "No Change: None");
  assert.equal(dnsMode(undefined).title, "Local (Core BIND)");
  assert.equal(dnsMode("easydns").title, "EasyDNS");
  for (const [k, v] of [...Object.entries(handoverStates), ...Object.entries(handoverSteps), ...Object.entries(stepStates), ...Object.entries(dnsModes)]) {
    assert.match(v.title, titleCase, k);
    assert.ok(v.explain.length > 8, k);
  }
});

test("unknown codes fall back to themselves", () => {
  assert.equal(ruleInfo("x.y").title, "x.y");
  assert.equal(purposeInfo("other").title, "other");
  assert.equal(sourceState("weird").title, "weird");
  assert.equal(sourceState(undefined).title, "Unknown");
  assert.equal(netOutcome(undefined).title, "None");
  assert.equal(rcode(undefined).title, "No Answer");
  assert.equal(rcode("NXDOMAIN").tone, "warn");
  assert.deepEqual(flagsText(["qr", "AA", "zz"]), ["QR: a response", "AA: authoritative (the server holds the zone)", "ZZ"]);
});

test("records are counted by rule and filtered on every column", () => {
  const recs = [
    { name: "amf.5gc.example.", type: "A", rdata: "192.0.2.8", rule: "nf.address", reason: "AMF address" },
    { name: "smf.5gc.example.", type: "A", rdata: "192.0.2.9", rule: "nf.address", reason: "SMF address" },
    { name: "5gc.example.", type: "NS", rdata: "ns.5gc.example.", rule: "zone.ns", reason: "the zone's name server" },
  ];
  assert.deepEqual(ruleCounts({ records: recs }), [
    { rule: "nf.address", count: 2 },
    { rule: "zone.ns", count: 1 },
  ]);
  assert.equal(filterRecords(recs, "").length, 3);
  assert.equal(filterRecords(recs, "192.0.2.9").length, 1);
  assert.equal(filterRecords(recs, "zone name server").length, 1);
  assert.equal(filterRecords(recs, "NF ADDRESS").length, 2);
});

test("the model editor parses, refuses and compares", () => {
  assert.ok(parseModel('{"interfaces":[]}').model);
  assert.ok(parseModel("[1]").error);
  assert.ok(parseModel("{").error);
  const m = { interfaces: [{ name: "ens18" }] };
  assert.equal(modelChanged(m, JSON.stringify(m, null, 4)), false);
  assert.equal(modelChanged(m, '{"interfaces":[]}'), true);
  assert.equal(modelChanged(m, "{"), true);
});

test("the tab search keeps known tabs only", async () => {
  const { validateDNSSearch } = await import("./dnspage.ts");
  assert.deepEqual(validateDNSSearch({ tab: "records" }), { tab: "records" });
  assert.deepEqual(validateDNSSearch({ tab: "servers" }), {});
  assert.deepEqual(validateDNSSearch({ tab: "nope" }), {});
  assert.deepEqual(validateDNSSearch({}), {});
});

test("the transit editor reads and sets OSPF fields, keeping the rest", async () => {
  const { modelTransits, setTransitOSPF } = await import("./dnspage.ts");
  const m = {
    interfaces: [{ name: "ens18" }],
    routing: { router_id: "192.0.2.30", transits: [{ interface: "ens19", ospf: { area: "0.0.0.0", cost: 10, priority: 0, auth: "md5" } }, { interface: "ens20" }] },
  };
  assert.deepEqual(modelTransits(m), [
    { interface: "ens19", ospf: { cost: 10, priority: 0, hello: 0, dead: 0, bfd: false } },
    { interface: "ens20", ospf: null },
  ]);
  const n = setTransitOSPF(m, 0, "cost", 20);
  assert.equal((n.routing as typeof m.routing).transits[0].ospf!.cost, 20);
  assert.equal((n.routing as typeof m.routing).transits[0].ospf!.auth, "md5");
  assert.equal(m.routing.transits[0].ospf!.cost, 10, "the original is untouched");
  assert.equal(setTransitOSPF(m, 1, "bfd", true), m, "no OSPF: unchanged");
  assert.deepEqual(modelTransits(undefined), []);
});

test("UE DNS reads per data network", async () => {
  const { ueDNSText } = await import("./dnspage.ts");
  assert.equal(ueDNSText([{ dnn: "internet", servers: ["192.0.2.53", "192.0.2.54"] }, { dnn: "ims", servers: [] }]), "internet: 192.0.2.53, 192.0.2.54; ims: None");
  assert.equal(ueDNSText(undefined), "None");
});

test("BGP words", () => {
  assert.equal(nodeLabel("a", "x"), "Node A");
  assert.equal(nodeLabel("", "This Core"), "This Core");
  assert.match(bgpRouteText({ ok: false }), /^No Route/);
  assert.equal(bgpRouteText({ ok: true, next_hops: ["198.51.100.1"] }), "Via BGP: 198.51.100.1");
});

test("the last change's states", () => {
  for (const k of ["checking", "ok", "failed"]) {
    assert.ok(syncStates[k].explain.length > 20, k);
    assert.match(syncStates[k].title, /^[A-Z]/);
  }
  assert.equal(syncState("ok").tone, "ok");
  assert.equal(syncState("failed").tone, "err");
});

test("check names read as labels", () => {
  assert.equal(checkLabel("dns_status"), "DNS Status");
  assert.equal(checkLabel("lookup ns1.dns.example.net"), "Lookup At ns1.dns.example.net");
  assert.equal(checkLabel("phones on internet"), "Phones On Internet");
  assert.equal(checkLabel("this core node at ns2"), "This Core Node At ns2");
  assert.equal(checkLabel("lookup authoritative floating"), "Lookup At Authoritative Floating");
  assert.equal(checkLabel("amf.5gc.example A at ns1"), "amf.5gc.example A at ns1");
});
