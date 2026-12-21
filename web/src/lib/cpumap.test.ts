// Run: npm --prefix web test. System > CPU & NUMA: the grid template, the
// drag-and-drop edits of the draft and the checks.
import { test } from "node:test";
import assert from "node:assert/strict";
import {
  addWorker,
  applyLayout,
  checkPlacement,
  controlByCpu,
  cpuFacts,
  cpuLabel,
  density,
  dropOnto,
  fmtList,
  gridTemplate,
  heatLevel,
  irqsByCpu,
  livePlan,
  moveWorker,
  nicNodesFor,
  perfChanged,
  pinnedCpu,
  removeWorker,
  slots,
  type CheckInput,
  type CpuMap,
  type CpuNIC,
  type FnPlan,
} from "./cpumap.ts";

type Layout = { socket: number; node: number; cores: number[][] }[];

const nic = (name: string, node: number, extra: Partial<CpuNIC> = {}): CpuNIC => ({
  name,
  node,
  via: "",
  device: "",
  driver: "",
  rx_queues: 1,
  tx_queues: 1,
  roles: [],
  irqs: [],
  ...extra,
});

/** mapOf builds a GET /system/cpu answer from sockets, nodes and cores. */
function mapOf(layout: Layout, opts: { offline?: number[]; isolated?: number[]; nics?: CpuNIC[]; ifs?: Partial<CpuMap["interfaces"]> } = {}): CpuMap {
  const sockets = new Map<number, { id: number; nodes: { node: number; cores: { core_id: number; cpus: number[] }[] }[] }>();
  const nodes = new Map<number, number[]>();
  const cpus: CpuMap["topology"]["cpus"] = [];
  let tpc = 1;
  for (const l of layout) {
    const s = sockets.get(l.socket) ?? { id: l.socket, nodes: [] };
    sockets.set(l.socket, s);
    s.nodes.push({ node: l.node, cores: l.cores.map((c, i) => ({ core_id: i, cpus: c })) });
    for (const c of l.cores) {
      tpc = Math.max(tpc, c.length);
      nodes.set(l.node, [...(nodes.get(l.node) ?? []), ...c]);
      for (const cpu of c) cpus.push({ id: cpu, online: true, isolated: (opts.isolated ?? []).includes(cpu), socket: l.socket, die: 0, node: l.node, core_id: 0, siblings: c });
    }
  }
  for (const c of opts.offline ?? []) cpus.push({ id: c, online: false, isolated: false, socket: -1, die: 0, node: -1, core_id: -1, siblings: [] });
  cpus.sort((a, b) => a.id - b.id);
  const online = cpus.filter((c) => c.online).map((c) => c.id);
  return {
    topology: {
      cpus,
      sockets: [...sockets.values()],
      nodes: [...nodes.entries()].map(([id, c]) => ({ id, cpus: c, mem_total: 8 << 30, mem_free: 4 << 30, distances: [] })),
      online,
      offline: opts.offline ?? [],
      isolated: opts.isolated ?? [],
      threads_per_core: tpc,
    },
    virtualization: { vm: false, kind: "", vendor: "", product: "" },
    nics: opts.nics ?? [],
    threads: [],
    usage: [],
    problems: [],
    interfaces: { s1u: "", n3: "", n6: "", plan: "applied", ...opts.ifs },
    reserved_cpus: [],
    control_pinned: [],
  };
}

const range = (a: number, b: number) => Array.from({ length: b - a }, (_, i) => a + i);
// A 16-vCPU VM, one node, no SMT.
const vm16 = () => mapOf([{ socket: 0, node: 0, cores: range(0, 16).map((c) => [c]) }], { nics: [nic("ens19", -1), nic("eth0", -1)] });
// Two E5-2670 v2: node 0 = even CPUs (socket 0), node 1 = odd (socket 1), siblings n and n+20.
const xeon = (nics: CpuNIC[] = []) =>
  mapOf(
    [0, 1].map((s) => ({ socket: s, node: s, cores: range(0, 10).map((i) => [2 * i + s, 2 * i + s + 20]) })),
    { nics, ifs: { s1u: "ens1f0", n3: "ens1f0", n6: "eno1" } },
  );
// Two sockets x 4 NUMA nodes x 8 cores x 2 threads (node k: CPUs 8k..8k+7 and +64).
const amd = () => mapOf(range(0, 8).map((k) => ({ socket: k < 4 ? 0 : 1, node: k, cores: range(8 * k, 8 * k + 8).map((c) => [c, c + 64]) })));

test("grid: a 16-vCPU VM is one socket, one node, 16 one-thread cores; NICs of unknown node go on it", () => {
  const g = gridTemplate(vm16());
  assert.equal(g.sockets.length, 1);
  assert.equal(g.sockets[0].nodes.length, 1);
  const n = g.sockets[0].nodes[0];
  assert.equal(n.cores.length, 16);
  assert.ok(n.cores.every((c) => c.cpus.length === 1));
  assert.deepEqual(n.nics.map((x) => x.name), ["ens19", "eth0"]);
  assert.deepEqual(g.unplacedNics, []);
  assert.equal(g.density, "roomy");
  assert.equal(g.threadsPerCore, 1);
  assert.equal(g.cpuCount, 16);
});

test("grid: a Xeon pair keeps SMT siblings n and n+20 together, node 0 even, node 1 odd", () => {
  const g = gridTemplate(xeon([nic("ens1f0", 1), nic("eno1", 0), nic("ens9", -1)]));
  assert.deepEqual(g.sockets.map((s) => s.nodes.map((n) => n.node)), [[0], [1]]);
  assert.deepEqual(g.sockets[0].nodes[0].cores[0].cpus, [0, 20]);
  assert.deepEqual(g.sockets[1].nodes[0].cores[0].cpus, [1, 21]);
  assert.deepEqual(g.sockets[0].nodes[0].cpus.slice(0, 3), [0, 2, 4]);
  assert.deepEqual(g.sockets[1].nodes[0].nics.map((n) => n.name), ["ens1f0"]);
  assert.deepEqual(g.sockets[0].nodes[0].nics.map((n) => n.name), ["eno1"]);
  // Several nodes: a NIC of unknown node isn't guessed onto one.
  assert.deepEqual(g.unplacedNics.map((n) => n.name), ["ens9"]);
  assert.equal(g.threadsPerCore, 2);
  assert.equal(g.density, "compact");
});

test("grid: an AMD pair with 4 nodes per socket, compact", () => {
  const g = gridTemplate(amd());
  assert.deepEqual(g.sockets.map((s) => s.nodes.map((n) => n.node)), [[0, 1, 2, 3], [4, 5, 6, 7]]);
  assert.equal(g.sockets[1].nodes[1].cores.length, 8);
  assert.deepEqual(g.sockets[1].nodes[1].cores[0].cpus, [40, 104]);
  assert.equal(g.density, "compact");
  assert.equal(g.nodeCount, 8);
});

test("grid: density from 1 to 256 CPUs", () => {
  assert.equal(density(1), "roomy");
  assert.equal(density(32), "roomy");
  assert.equal(density(33), "compact");
  assert.equal(density(128), "compact");
  assert.equal(density(256), "dense");
});

test("grid: a 1-CPU box and offline CPUs", () => {
  const one = gridTemplate(mapOf([{ socket: 0, node: 0, cores: [[0]] }]));
  assert.equal(one.online, 1);
  assert.deepEqual(one.sockets[0].nodes[0].cpus, [0]);
  const off = gridTemplate(mapOf([{ socket: 0, node: 0, cores: range(0, 6).map((c) => [c]) }], { offline: [6, 7], isolated: [4, 5] }));
  assert.deepEqual(off.offline, [6, 7]);
  assert.equal(off.cpuCount, 8);
  assert.ok(!off.sockets[0].nodes[0].cpus.includes(6));
});

const plan = (workers: number, cpus: number[] | null, backend = "native"): FnPlan => ({ backend, workers, cpu_affinity: cpus });

test("dnd: moving a worker changes its cpu_affinity entry; onto its own sibling worker they swap", () => {
  assert.deepEqual(moveWorker(plan(4, [4, 5, 6, 7]), 1, 9), plan(4, [4, 9, 6, 7]));
  assert.deepEqual(moveWorker(plan(4, [4, 5, 6, 7]), 0, 7), plan(4, [7, 5, 6, 4]));
  const same = plan(2, [4, 5]);
  assert.equal(moveWorker(same, 0, 4), same);
  // Workers 0 (one per CPU) stays 0.
  assert.deepEqual(moveWorker(plan(0, [2, 3]), 1, 8), plan(0, [2, 8]));
});

test("dnd: unpinned workers are pinned one by one; the count stays", () => {
  const p = plan(3, []);
  assert.deepEqual(slots(p), { cpus: [], unpinned: 3, auto: false });
  const p1 = dropOnto(p, { fn: "upf", worker: 2 }, 5)!;
  assert.deepEqual(p1, plan(3, [5]));
  assert.deepEqual(slots(p1).unpinned, 2);
  assert.deepEqual(slots(plan(0, [])).auto, true);
});

test("dnd: adding and removing workers keeps workers equal to the list", () => {
  assert.deepEqual(addWorker(plan(2, [4, 5]), 6), plan(3, [4, 5, 6]));
  assert.deepEqual(addWorker(plan(0, [4, 5]), 6), plan(0, [4, 5, 6]));
  assert.equal(addWorker(plan(2, [4, 5]), 5), null);
  // An unpinned worker is placed before a new one is made.
  assert.deepEqual(addWorker(plan(3, [4]), 6), plan(3, [4, 6]));
  assert.equal(addWorker(plan(32, range(0, 32)), 40), null);
  assert.deepEqual(dropOnto(plan(2, [4, 5]), { fn: "sgwu", worker: "new" }, 9), plan(3, [4, 5, 9]));
  assert.deepEqual(removeWorker(plan(4, [4, 5, 6, 7]), 1), plan(3, [4, 6, 7]));
  assert.deepEqual(removeWorker(plan(0, [4, 5]), 0), plan(0, [5]));
  assert.deepEqual(removeWorker(plan(3, [4]), 2), plan(2, [4]));
  assert.equal(removeWorker(plan(1, [4]), 0), null);
  assert.equal(removeWorker(plan(0, [4]), 0), null);
});

test("dnd: the suggested layout replaces workers and CPUs", () => {
  assert.deepEqual(applyLayout(plan(4, [4, 5, 6, 7]), 2, [6, 8]), plan(2, [6, 8]));
  const p = plan(4, [4, 5, 6, 7]);
  assert.equal(applyLayout(p, 0, []), p);
});

test("deploy: what restarts", () => {
  assert.equal(perfChanged(plan(4, [4, 5, 6, 7]), plan(4, [4, 5, 6, 7])), false);
  assert.equal(perfChanged(plan(4, [4, 5, 6, 8]), plan(4, [4, 5, 6, 7])), true);
  assert.equal(perfChanged(plan(3, [4, 5, 6]), plan(4, [4, 5, 6, 7])), true);
  assert.equal(perfChanged(plan(4, [4, 5, 6, 7], "socket"), plan(4, [4, 5, 6, 7])), true);
});

function input(m: CpuMap, upf?: FnPlan, sgwu?: FnPlan, extra: Partial<CheckInput> = {}): CheckInput {
  const g = gridTemplate(m);
  return {
    upf,
    sgwu,
    cpuCount: g.cpuCount,
    facts: cpuFacts(m),
    reserved: m.reserved_cpus,
    controlPinned: m.control_pinned,
    nicNodes: nicNodesFor(m),
    multiNode: g.nodeCount > 1,
    ...extra,
  };
}
const kinds = (fs: { kind: string }[]) => fs.map((f) => f.kind).sort();

test("checks: the core plan's errors, as the UPF and SGW-U cards show them", () => {
  const m = vm16();
  const f = checkPlacement(input(m, plan(4, [4, 5, 5, 20]), plan(3, [8, 9])));
  assert.deepEqual(kinds(f.filter((x) => x.severity === "error")), ["count", "no-such-cpu", "twice"]);
  assert.match(f.find((x) => x.kind === "no-such-cpu")!.message, /CPU 20 does not exist: this host has 16 CPUs \(0-15\)/);
  // A socket backend isn't checked; workers 0 with a list is fine.
  assert.deepEqual(checkPlacement(input(m, plan(4, [99], "socket"), plan(0, [8, 9]))), []);
});

test("checks: a CPU shared by the UPF and the SGW-U warns like the server; CPU 0 and the control plane's CPUs warn", () => {
  const m = vm16();
  m.reserved_cpus = [0, 1, 2, 3];
  const f = checkPlacement(input(m, plan(2, [0, 6]), plan(2, [6, 2])));
  assert.deepEqual(kinds(f), ["control", "cpu0", "shared-fn"]);
  assert.ok(f.every((x) => x.severity === "warning"));
  m.reserved_cpus = [];
  m.control_pinned = [9];
  assert.deepEqual(kinds(checkPlacement(input(m, plan(1, [9])))), ["control"]);
});

test("checks: SMT siblings and another NUMA node than the NIC's", () => {
  const m = xeon([nic("ens1f0", 1), nic("eno1", 1)]);
  // UPF workers on 5 and 25 (one core of node 1) and on 6 (node 0, away from both NICs).
  const f = checkPlacement(input(m, plan(3, [5, 25, 6])));
  assert.deepEqual(kinds(f), ["numa", "smt"]);
  assert.deepEqual(f.find((x) => x.kind === "smt")!.cpus.sort((a, b) => a - b), [5, 25]);
  assert.match(f.find((x) => x.kind === "numa")!.message, /node 0, but ens1f0 is on node 1 and eno1 is on node 1/);
  // A UPF worker and an SGW-U relay on two siblings warn too.
  assert.deepEqual(kinds(checkPlacement(input(m, plan(1, [7]), plan(1, [27])))), ["smt"]);
  // One node only: no NUMA warning even with a NIC node set.
  const one = vm16();
  one.nics = [nic("ens19", 0)];
  one.interfaces.n3 = "ens19";
  assert.deepEqual(checkPlacement(input(one, plan(1, [5]))), []);
});

test("checks: an offline CPU", () => {
  const m = mapOf([{ socket: 0, node: 0, cores: range(0, 6).map((c) => [c]) }], { offline: [6, 7] });
  assert.deepEqual(kinds(checkPlacement(input(m, plan(2, [4, 7])))), ["offline"]);
});

test("markers: IRQs by CPU, control plane by CPU, heat, labels, lists", () => {
  const nics = [
    nic("ens19", 0, {
      irqs: [
        { irq: 47, name: "virtio3-input.0", affinity: [0, 1], effective: [0] },
        { irq: 49, name: "virtio3-input.1", affinity: [3], effective: [] },
        { irq: 51, name: "virtio3-input.2", affinity: [0, 1, 2], effective: [] },
      ],
    }),
    nic("ens19.253", 0, { via: "ens19", irqs: [{ irq: 47, name: "virtio3-input.0", affinity: [0], effective: [0] }] }),
  ];
  const by = irqsByCpu(nics);
  assert.deepEqual([...by.keys()].sort(), [0, 3]);
  assert.equal(by.get(0)!.length, 1);
  const t = (role: string, nf: string, last: number) => ({ role, nf, pid: 1, tid: 1, name: nf, worker: -1, allowed: [0, 1], last_cpu: last, threads: 3 }) as CpuMap["threads"][number];
  const cp = controlByCpu([t("control", "amf", 2), t("control", "smf", 2), t("database", "mongod", 1), t("upf-main", "upf", 2), t("control", "nrf", -1)]);
  assert.deepEqual(cp.get(2)!.map((x) => x.nf), ["amf", "smf"]);
  assert.equal(cp.size, 2);
  assert.equal(pinnedCpu({ ...t("upf-worker", "upf", 4), allowed: [4] }), 4);
  assert.equal(pinnedCpu(t("upf-worker", "upf", 4)), -1);
  assert.deepEqual([0, 4.9, 5, 24.9, 25, 50, 75, 100].map(heatLevel), [0, 0, 1, 1, 2, 3, 4, 4]);
  assert.equal(heatLevel(undefined), 0);
  const f = cpuFacts(xeon());
  assert.equal(cpuLabel(5, f, 12.4, ["UPF worker 0"]), "CPU 5, NUMA node 1, SMT sibling of CPU 25, 12 % busy, UPF worker 0");
  assert.equal(fmtList([4, 5, 6, 7, 9, 11, 12]), "4-7,9,11-12");
  assert.equal(fmtList([]), "");
});

test("nic nodes: the UPF follows N3 and N6, the SGW-U S1-U", () => {
  const n = nicNodesFor(xeon([nic("ens1f0", 1), nic("eno1", 0)]));
  assert.deepEqual(n.upf, [{ nic: "ens1f0", node: 1 }, { nic: "eno1", node: 0 }]);
  assert.deepEqual(n.sgwu, [{ nic: "ens1f0", node: 1 }]);
});

test("live plan: the workers as they run, for readers without the core plan", () => {
  const w = (worker: number, allowed: number[]) =>
    ({ role: "upf-worker", nf: "upf", pid: 1, tid: 2 + worker, name: `glbx-fwd-${worker}`, worker, allowed, last_cpu: allowed[0], threads: 1 }) as CpuMap["threads"][number];
  assert.deepEqual(livePlan([w(1, [5]), w(0, [4])], "upf"), plan(2, [4, 5]));
  assert.deepEqual(livePlan([w(0, [4, 5])], "upf"), plan(1, []));
  assert.equal(livePlan([w(0, [4])], "sgwu"), undefined);
});
