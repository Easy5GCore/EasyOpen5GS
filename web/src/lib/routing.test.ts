// Run: npm --prefix web test. The Dynamic routing tab's logic; the secret
// names mirror agentapi.RoutingSecretName.
import { test } from "node:test";
import assert from "node:assert/strict";
import {
  advertiseOptions,
  alsoText,
  collapseRIB,
  corePoolReturn,
  corePoolsLine,
  fmtUptime,
  generateKey,
  masked,
  neighborHint,
  newRouting,
  ospfNeighborUp,
  overlaps,
  page,
  secretName,
  secretTarget,
  stateTone,
  summary,
  transitBadge,
} from "./routing.ts";

test("neighbor states are coloured as the plan says", () => {
  // 2-Way/DROther is healthy: on a broadcast link two routers that are
  // neither DR nor BDR stop at 2-Way by design (RFC 2328 §10.4, no
  // adjacency between DROthers; their routes come through the DR). The
  // inherited rule called it amber, so the Dynamic routing tab said
  // "OSPF 2 / 7" while the Overview said 7/7.
  for (const s of ["Full/DR", "Full/-", "2-Way/DROther", "Established", "Up"]) assert.equal(stateTone(s), "ok", s);
  // 2-Way toward the DR or BDR, and with no role known, is still on the way up.
  for (const s of ["Init/DROther", "2-Way/DR", "2-Way/Backup", "2-Way", "ExStart/-", "Loading/-", "Active", "Connect", "OpenSent"])
    assert.equal(stateTone(s), "warn", s);
  for (const s of ["Idle", "Down", "Idle (PfxCt)", "Idle (Admin)"]) assert.equal(stateTone(s), "err", s);
  // The routing status sends the role in its own field.
  assert.equal(stateTone("2-Way", "DROther"), "ok");
  assert.equal(stateTone("2-Way", "DR"), "warn");
});

test("one OSPF 'up' rule: Full, or 2-Way between two DROthers", () => {
  for (const [s, r] of [["Full", "DR"], ["Full/Backup", ""], ["2-Way", "DROther"], ["2-Way/DROther", ""], ["TwoWay", "DROther"]])
    assert.equal(ospfNeighborUp(s, r), true, `${s} ${r}`);
  for (const [s, r] of [["2-Way", "DR"], ["2-Way", "Backup"], ["2-Way/DR", ""], ["2-Way", ""], ["Init", "DROther"], ["ExStart/DROther", ""], ["Loading", "DROther"], ["Down", ""]])
    assert.equal(ospfNeighborUp(s, r), false, `${s} ${r}`);
});

test("hints come from FRR's reset reasons and stuck states", () => {
  assert.match(neighborHint("bgp", "Idle", "Reached received prefix count"), /max-prefix/);
  assert.match(neighborHint("bgp", "Active", ""), /port 179/);
  // A wrong MD5 password, live: Connect, with an old notification as the reason.
  assert.match(neighborHint("bgp", "Connect", "BGP Notification received"), /password on both ends/);
  assert.match(neighborHint("ospf", "ExStart/-"), /MTU/);
  assert.match(neighborHint("ospf", "Init/DROther"), /area, link type, timers and authentication/);
  assert.equal(neighborHint("bgp", "Established", ""), "");
});

test("uptime", () => {
  assert.equal(fmtUptime(0), "—");
  assert.equal(fmtUptime(12_400), "12s");
  assert.equal(fmtUptime(250_000), "4m 10s");
  assert.equal(fmtUptime(5 * 3600_000 + 12 * 60_000), "5h 12m");
  assert.equal(fmtUptime(3 * 86400_000 + 4 * 3600_000), "3d 4h");
});

test("secret names match the server's", () => {
  assert.equal(secretName("ospf", "vlan100"), "network.routing.ospf.vlan100");
  assert.equal(secretName("bgp", "10.0.100.1"), "network.routing.bgp.10.0.100.1");
  assert.equal(secretName("bgp", "2001:db8::1"), "network.routing.bgp.2001-db8--1");
  const r = newRouting("10.250.0.1");
  r.transits.push({ interface: "vlan100", ospf: { area: "0.0.0.0", network: "point-to-point", auth: "hmac-sha-256", key_id: 1, key_set: true, cost: 0, hello: 0, dead: 0, bfd: false, mtu_ignore: false, priority: 0 } });
  r.bgp = { asn: 65010, graceful_restart: "helper", neighbors: [{ address: "10.0.100.1", remote_asn: 65001, auth: "md5", password_set: true, bfd: false, bfd_strict: false, hold: 0, keepalive: 0, max_prefix: 1000, max_prefix_mode: "restart", max_prefix_retry: 15, multihop: 0, shutdown: false }] };
  assert.deepEqual(secretTarget(r, "network.routing.ospf.vlan100"), { kind: "ospf", index: 0, iface: "vlan100" });
  assert.deepEqual(secretTarget(r, "network.routing.bgp.10.0.100.1"), { kind: "bgp", index: 0, address: "10.0.100.1" });
  assert.equal(secretTarget(r, "network.routing.bgp.10.0.100.9"), null);
});

test("generated keys are long and from the typeable alphabet", () => {
  const a = generateKey();
  const b = generateKey();
  assert.equal(a.length, 32);
  assert.match(a, /^[A-HJ-NP-Za-km-z2-9]+$/);
  assert.notEqual(a, b);
});

test("prefix arithmetic", () => {
  assert.equal(masked("10.0.100.2/30"), "10.0.100.0/30");
  assert.ok(overlaps("198.51.100.0/24", "198.51.100.128/25"));
  assert.ok(overlaps("0.0.0.0/0", "10.0.0.0/8"));
  assert.ok(!overlaps("10.0.0.0/8", "11.0.0.0/8"));
});

const model = () => ({
  interfaces: [
    { name: "eth0", kind: "ethernet" as const, enabled: true, dhcp4: false, dhcp6: false, accept_ra: false, addresses: ["198.51.100.220/24"], gateway4: "198.51.100.1" },
    { name: "vlan100", kind: "vlan" as const, enabled: true, dhcp4: false, dhcp6: false, accept_ra: false, addresses: ["10.0.100.2/30"], parent: "eth1", vlan_id: 100 },
    { name: "ims0", kind: "dummy" as const, enabled: true, dhcp4: false, dhcp6: false, accept_ra: false, addresses: ["10.250.0.1/32", "10.250.0.2/32", "127.0.0.53/32"] },
    { name: "vlan30", kind: "vlan" as const, enabled: true, dhcp4: false, dhcp6: false, accept_ra: false, addresses: ["10.20.30.1/24"], parent: "eth1", vlan_id: 30 },
    { name: "vlan45", kind: "vlan" as const, enabled: true, dhcp4: false, dhcp6: false, accept_ra: false, addresses: ["10.45.0.1/24"], parent: "eth1", vlan_id: 45 },
  ],
  routes: [{ destination: "10.45.0.0/16", gateway: "198.51.100.168", interface: "eth0", purpose: "ue_pool" as const }],
  firewall: { mgmt_sources: ["198.51.100.0/24"], ue_pools: ["10.45.0.0/16"] } as never,
});

test("the advertise checklist (plan §9.3 step 3)", () => {
  const bindings = [
    { address: "10.250.0.1", used_by: "AMF (N2)", from: "ue" as const },
    { address: "10.250.0.1", used_by: "Media", from: "ue" as const },
    { address: "10.250.0.2", used_by: "HSS Diameter", from: "local" as const },
  ];
  const opts = advertiseOptions(model(), bindings, ["vlan100"]);
  const by = Object.fromEntries(opts.map((o) => [o.prefix, o]));
  assert.deepEqual(opts.map((o) => o.group), ["service", "service", "service", "subnet", "subnet", "subnet", "subnet"]);
  assert.equal(by["10.250.0.1/32"].suggested, true);
  assert.deepEqual(by["10.250.0.1/32"].usedBy, ["AMF (N2)", "Media"]);
  assert.equal(by["10.250.0.2/32"].suggested, false, "loopback-only bindings aren't pre-ticked");
  assert.match(by["127.0.0.53/32"].disabled!, /host-local/);
  assert.match(by["198.51.100.0/24"].disabled!, /management/);
  assert.match(by["10.0.100.0/30"].disabled!, /transit/);
  assert.match(by["10.45.0.0/24"].disabled!, /UE pools/);
  assert.equal(by["10.20.30.0/24"].disabled, undefined);
});

test("summary and transit badge", () => {
  const m = { ...model(), routing: newRouting("10.250.0.1") } as Parameters<typeof transitBadge>[0];
  const r = m.routing!;
  r.ospf = { graceful_restart: false, ipv6: false };
  r.transits.push({ interface: "vlan100", ospf: { area: "0.0.0.0", network: "point-to-point", auth: "hmac-sha-256", key_id: 1, key_set: false, cost: 0, hello: 0, dead: 0, bfd: false, mtu_ignore: false, priority: 0 } });
  r.bgp = { asn: 65010, graceful_restart: "helper", neighbors: [{ address: "10.0.100.1", remote_asn: 65001, auth: "none", password_set: false, bfd: false, bfd_strict: false, hold: 0, keepalive: 0, max_prefix: 1000, max_prefix_mode: "restart", max_prefix_retry: 15, multihop: 0, shutdown: false }] };
  r.advertise.push({ prefix: "10.250.0.1/32", kind: "service-address", interface: "ims0", via: ["bgp", "ospf"], anchor: false });
  assert.equal(
    summary(r),
    "OSPF on vlan100 area 0; BGP to 10.0.100.1 AS 65001; announce 10.250.0.1/32; learn everything.",
  );
  r.import.reject_ue_pools = true;
  r.import.reject = ["192.0.2.0/24 le 32"];
  assert.equal(
    summary(r),
    "OSPF on vlan100 area 0; BGP to 10.0.100.1 AS 65001; announce 10.250.0.1/32; learn everything except the UE pools, 192.0.2.0/24 le 32.",
  );
  assert.equal(transitBadge(m, "vlan100"), "transit · OSPF/BGP");
  assert.equal(transitBadge(m, "eth0"), null);
  assert.equal(summary(undefined), "Dynamic routing off.");
});

test("the core plan's UE pools say how replies come back", () => {
  // The network pages used to say "UE pools: none configured" while three
  // DNN pools were live and announced: they read only the UE pool routes.
  const pool = (dnn: string, subnet: string, nat: boolean, announced: boolean) => ({ dnn, subnet, gateway: "", interface: "ogstun", nat, announced });
  assert.equal(corePoolReturn(pool("internet", "10.45.0.0/16", true, false)), "NAT toward the internet");
  assert.equal(corePoolReturn(pool("ims", "10.46.0.0/16", false, true)), "announced over BGP");
  assert.equal(corePoolReturn(pool("both", "10.47.0.0/16", true, true)), "NAT toward the internet, announced over BGP");
  assert.match(corePoolReturn(pool("plain", "10.48.0.0/16", false, false)), /route to it via this host/);
  assert.equal(
    corePoolsLine([pool("internet", "10.45.0.0/16", true, false), pool("ims", "10.46.0.0/16", false, true)]),
    "internet 10.45.0.0/16 (NAT toward the internet); ims 10.46.0.0/16 (announced over BGP)",
  );
  assert.match(corePoolsLine([]), /^none/);
});

test("learned routes: one row per prefix, the route in use first", () => {
  type R = Parameters<typeof collapseRIB>[0][number];
  const r = (prefix: string, protocol: string, selected: boolean, installed: boolean): R => ({
    prefix, protocol, selected, installed, distance: 0, metric: 0, next_hops: [], explanation: installed ? "in use" : "not selected",
  });
  // An own /32 came three times: OSPF (not used), local, connected.
  const rows = collapseRIB([
    r("10.10.50.97/32", "ospf", false, false),
    r("10.10.50.97/32", "local", false, true),
    r("10.10.50.97/32", "connected", true, true),
    r("0.0.0.0/0", "kernel", true, true),
    r("0.0.0.0/0", "bgp", false, false),
    r("192.0.2.0/24", "ospf", false, false),
  ]);
  assert.deepEqual(rows.map((x) => [x.prefix, x.main.protocol, alsoText(x.also)]), [
    ["10.10.50.97/32", "connected", "also: OSPF (not used), Local"],
    ["0.0.0.0/0", "kernel", "also: BGP (not used)"],
    ["192.0.2.0/24", "ospf", ""],
  ]);
  // Selected but not installed beats installed but not selected.
  assert.equal(collapseRIB([r("p", "local", false, true), r("p", "bgp", true, false)])[0].main.protocol, "bgp");
});

test("paging clamps to the last page", () => {
  const rows = Array.from({ length: 120 }, (_, i) => i);
  assert.deepEqual(page(rows, 0, 50).rows.length, 50);
  assert.deepEqual(page(rows, 100, 50), { rows: rows.slice(100), offset: 100 });
  // The list shrank under the pager (a filter, a refresh): the last page.
  assert.equal(page(rows.slice(0, 60), 100, 50).offset, 50);
  assert.deepEqual(page([], 50, 50), { rows: [], offset: 0 });
});
