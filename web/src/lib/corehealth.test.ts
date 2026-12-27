// Run: npm --prefix web test. The Overview and Health pages' helpers.
import { test } from "node:test";
import assert from "node:assert/strict";
import type { Schemas } from "./api.ts";
import { addTrends, bitrate, coreProblems, known, nfHealth, num, pct, sum, volume, windowText } from "./corehealth.ts";

type NF = Schemas["CoreNFStatus"];
type Status = Schemas["CoreStatus"];

const nf = (p: Partial<NF>): NF =>
  ({
    nf: "amf",
    title: "AMF",
    unit: "open5gs-amfd.service",
    enabled: true,
    active_state: "active",
    sub_state: "running",
    since: "",
    addresses: [],
    listeners: [{ role: "ngap", proto: "sctp", port: 38412, address: "10.10.50.104", listening: true }],
    ...p,
  }) as NF;

const status = (p: Partial<Status>): Status =>
  ({
    deployed: true,
    mode: "l3",
    nfs: [],
    ran: {},
    ospf: { enabled: false, router_id: "", neighbors: [], advertised: [] },
    bgp: { enabled: false, asn: 0, neighbors: [] },
    ...p,
  }) as Status;

test("nfHealth", () => {
  assert.equal(nfHealth(nf({})), "ok");
  assert.equal(nfHealth(nf({ enabled: false, active_state: "inactive" })), "off");
  assert.equal(nfHealth(nf({ active_state: "failed" })), "err");
  assert.equal(nfHealth(nf({ active_state: "inactive" })), "err");
  assert.equal(nfHealth(nf({ active_state: "activating" })), "warn");
  assert.equal(
    nfHealth(nf({ listeners: [{ role: "ngap", proto: "sctp", port: 38412, address: "10.10.50.104", listening: false }] })),
    "warn",
  );
});

test("coreProblems", () => {
  assert.deepEqual(coreProblems(undefined), []);
  assert.deepEqual(coreProblems(status({ deployed: false, nfs: [nf({ active_state: "failed" })] })), []);
  const ps = coreProblems(
    status({
      nfs: [
        nf({}),
        nf({
          nf: "upf",
          title: "UPF",
          listeners: [
            { role: "gtpu", proto: "udp", port: 2152, address: "10.10.50.101", listening: false },
            { role: "pfcp", proto: "udp", port: 8805, address: "10.10.50.101", listening: false },
          ],
        }),
        nf({ nf: "smf", title: "SMF", active_state: "failed" }),
        nf({ nf: "mme", title: "MME", enabled: false, active_state: "inactive" }),
      ],
      ospf: { enabled: true, router_id: "1.1.1.1", neighbors: [{ id: "2.2.2.2", address: "", interface: "", state: "Init/DROther" }], advertised: [] },
      bgp: { enabled: true, asn: 65001, neighbors: [{ address: "192.0.2.9", description: "EasyIMS", remote_as: 65002, state: "Active", up_ms: 0, received: 0, accepted: 0, sent: 0 }] },
    }),
  );
  assert.deepEqual(
    ps.map((p) => `${p.tone} ${p.where}: ${p.text}`),
    [
      "err SMF: failed",
      "warn UPF: not listening on GTP-U 10.10.50.101 UDP 2152 (+1 more)",
      "warn OSPF: neighbour 2.2.2.2 is Init/DROther",
      "warn BGP: EasyIMS is Active: UE pools not exchanged",
    ],
  );
  const lonely = coreProblems(status({ ospf: { enabled: true, router_id: "", neighbors: [], advertised: [] } }));
  assert.equal(lonely.length, 1);
  assert.match(lonely[0].text, /no neighbour/);
  // 2-Way between two DROthers is final by design (RFC 2328 §10.4), not a
  // problem; 2-Way toward the DR is (same rule as the Dynamic routing tab).
  const nb = (id: string, state: string) => ({ id, address: "", interface: "ens19", state });
  const twoWay = coreProblems(
    status({ ospf: { enabled: true, router_id: "", neighbors: [nb("2.2.2.2", "Full/DR"), nb("3.3.3.3", "2-Way/DROther"), nb("4.4.4.4", "2-Way/DR")], advertised: [] } }),
  );
  assert.deepEqual(
    twoWay.map((p) => p.text),
    ["neighbour 4.4.4.4 is 2-Way/DR"],
  );
});

test("figures", () => {
  assert.equal(known(-1), false);
  assert.equal(known(0), true);
  assert.equal(num(-1), "—");
  assert.equal(num(12345), "12,345");
  assert.equal(pct(3, 4), "75%");
  assert.equal(pct(3, 0), "—");
  assert.equal(pct(-1, 4), "—");
  assert.equal(pct(5, 4), "100%");
  assert.equal(sum(-1, -1), -1);
  assert.equal(sum(-1, 2, 3), 5);
  assert.equal(bitrate(-1), "—");
  assert.equal(bitrate(0), "0 bit/s");
  assert.equal(bitrate(125_000), "1.0 Mbit/s");
  assert.equal(bitrate(1_500_000_000), "12.0 Gbit/s");
  assert.equal(volume(999), "999 B");
  assert.equal(volume(1_234_567), "1.2 MB");
  assert.equal(windowText(86400, 86400), "24 h");
  assert.equal(windowText(5400, 86400), "1 h 30 min");
  assert.equal(windowText(30, 86400), "1 min");
  assert.equal(windowText(0, 86400), "24 h");
  // Minutes never round up to 60 (was "3 h 60 min" and "60 min").
  assert.equal(windowText(3 * 3600 + 59 * 60 + 40, 86400), "4 h");
  assert.equal(windowText(3 * 3600 + 47 * 60 + 10, 86400), "3 h 47 min");
  assert.equal(windowText(3590, 86400), "1 h");
  assert.equal(windowText(3600, 86400), "1 h");
  assert.equal(windowText(7220, 86400), "2 h");
  assert.equal(windowText(3 * 3600 + 29, 86400), "3 h");
  assert.deepEqual(addTrends([{ t: 2, v: 1 }, { t: 1, v: 1 }], [{ t: 2, v: 3 }]), [
    { t: 1, v: 1 },
    { t: 2, v: 4 },
  ]);
});
