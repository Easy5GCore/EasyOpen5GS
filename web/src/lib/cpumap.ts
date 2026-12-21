// System > CPU & NUMA: the grid templated from this host's topology
// (GET /system/cpu), where the user plane's workers sit in the core draft,
// the drag-and-drop edits of the draft's upf/sgwu cpu_affinity and workers,
// and the checks shown on the grid. Pure functions only (cpumap.test.ts).
//
// The errors are the core plan's own rules for the UPF and SGW-U cards
// (internal/core/validate.go: validateUPF, validateSGWU), so the grid says
// what the server says; the warnings about NUMA nodes, SMT siblings, the
// control plane and CPU 0 are the grid's own (warnings, never errors).
import type { Schemas } from './api.ts'

export type CpuMap = Schemas['CPUMapView']
export type CpuNIC = Schemas['CpuNIC']
export type CpuThread = Schemas['CpuThread']

/** The two data-plane functions whose workers the grid places. */
export type Fn = 'upf' | 'sgwu'
export const FN_LABEL: Record<Fn, string> = { upf: 'UPF', sgwu: 'SGW-U' }
/** What one worker of the function is called. */
export const WORKER_NOUN: Record<Fn, string> = { upf: 'worker', sgwu: 'relay' }

/* ---------- The grid template ---------- */

/** How much fits in a CPU cell: roomy up to 32 CPUs, compact up to 128, dense above. */
export type Density = 'roomy' | 'compact' | 'dense'

export interface GridCore {
  /** Stable key: socket, node and first CPU. */
  key: string
  coreId: number
  /** Its logical CPUs (SMT siblings), ascending. */
  cpus: number[]
}

export interface GridNode {
  node: number
  socket: number
  cores: GridCore[]
  /** Its online CPUs (in this socket). */
  cpus: number[]
  memTotal: number
  memFree: number
  /** NICs whose device is on this node (a single-node host takes the NICs whose node is unknown). */
  nics: CpuNIC[]
}

export interface GridSocket {
  id: number
  nodes: GridNode[]
}

export interface GridTemplate {
  sockets: GridSocket[]
  /** Present CPUs that are offline: shown apart, never a drop target. */
  offline: number[]
  /** NICs whose NUMA node is unknown on a host with several nodes. */
  unplacedNics: CpuNIC[]
  /** Present CPUs (online and offline): the "CPU n does not exist" check counts these. */
  cpuCount: number
  online: number
  threadsPerCore: number
  nodeCount: number
  density: Density
}

/** density picks the cell size from the number of online CPUs. */
export function density(online: number): Density {
  if (online <= 32) return 'roomy'
  if (online <= 128) return 'compact'
  return 'dense'
}

/**
 * gridTemplate turns the API's topology into the grid: sockets, then the
 * NUMA nodes inside each, then physical cores (SMT siblings together),
 * then logical CPUs. NICs go on their device's node.
 */
export function gridTemplate(m: CpuMap): GridTemplate {
  const t = m.topology
  const nodeInfo = new Map(t.nodes.map((n) => [n.id, n]))
  const single = t.nodes.length <= 1
  const nics = m.nics ?? []
  const placed = new Set<string>()
  const sockets: GridSocket[] = t.sockets.map((s) => ({
    id: s.id,
    nodes: s.nodes.map((sn) => {
      const info = nodeInfo.get(sn.node)
      const cores = sn.cores.map((c) => ({ key: `${s.id}-${sn.node}-${c.cpus[0]}`, coreId: c.core_id, cpus: [...c.cpus].sort((a, b) => a - b) }))
      const here = nics.filter((n) => !placed.has(n.name) && (n.node === sn.node || (single && n.node < 0)))
      for (const n of here) placed.add(n.name)
      return {
        node: sn.node,
        socket: s.id,
        cores,
        cpus: cores.flatMap((c) => c.cpus).sort((a, b) => a - b),
        memTotal: info?.mem_total ?? 0,
        memFree: info?.mem_free ?? 0,
        nics: here,
      }
    }),
  }))
  return {
    sockets,
    offline: [...(t.offline ?? [])].sort((a, b) => a - b),
    unplacedNics: nics.filter((n) => !placed.has(n.name)),
    cpuCount: t.cpus.length,
    online: t.online.length,
    threadsPerCore: Math.max(1, t.threads_per_core),
    nodeCount: t.nodes.length,
    density: density(t.online.length),
  }
}

/** cpuFacts indexes each online CPU's node, socket and physical core (its sibling list). */
export interface CpuFacts {
  node: Map<number, number>
  socket: Map<number, number>
  siblings: Map<number, number[]>
  online: Set<number>
  isolated: Set<number>
}

export function cpuFacts(m: CpuMap): CpuFacts {
  const f: CpuFacts = { node: new Map(), socket: new Map(), siblings: new Map(), online: new Set(m.topology.online), isolated: new Set(m.topology.isolated) }
  for (const s of m.topology.sockets)
    for (const n of s.nodes)
      for (const c of n.cores)
        for (const cpu of c.cpus) {
          f.node.set(cpu, n.node)
          f.socket.set(cpu, s.id)
          f.siblings.set(cpu, c.cpus)
        }
  return f
}

/** heatLevel buckets a CPU's utilisation for its colour: 0 idle (<5 %), 1 <25 %, 2 <50 %, 3 <75 %, 4 from 75 %. */
export function heatLevel(busy: number | undefined): 0 | 1 | 2 | 3 | 4 {
  if (busy === undefined || busy < 5) return 0
  if (busy < 25) return 1
  if (busy < 50) return 2
  if (busy < 75) return 3
  return 4
}

/** The heat scale's legend, by level. */
export const HEAT_LEGEND = ['idle, under 5 %', '5-25 %', '25-50 %', '50-75 %', '75 % and more'] as const

/** irqsByCpu lists, per CPU, the NIC queue IRQs that fire there (effective affinity, else a single-CPU smp_affinity). */
export function irqsByCpu(nics: CpuNIC[]): Map<number, { nic: string; irq: number; name: string }[]> {
  const out = new Map<number, { nic: string; irq: number; name: string }[]>()
  for (const n of nics) {
    if (n.via) continue // a VLAN, bond or bridge repeats its device's IRQs
    for (const q of n.irqs ?? []) {
      const where = q.effective?.length ? q.effective : q.affinity?.length === 1 ? q.affinity : []
      for (const c of where) {
        const l = out.get(c) ?? []
        l.push({ nic: n.name, irq: q.irq, name: q.name })
        out.set(c, l)
      }
    }
  }
  return out
}

/** The control plane's processes (and MongoDB) by the CPU their main thread last ran on. */
export function controlByCpu(threads: CpuThread[]): Map<number, CpuThread[]> {
  const out = new Map<number, CpuThread[]>()
  for (const t of threads) {
    if (t.role !== 'control' && t.role !== 'database') continue
    if (t.last_cpu < 0) continue
    const l = out.get(t.last_cpu) ?? []
    l.push(t)
    out.set(t.last_cpu, l)
  }
  return out
}

/** The live worker threads of a function, by worker number. */
export function liveWorkers(threads: CpuThread[], fn: Fn): Map<number, CpuThread> {
  const role = fn === 'upf' ? 'upf-worker' : 'sgwu-worker'
  return new Map(threads.filter((t) => t.role === role).map((t) => [t.worker, t]))
}

/** pinnedCpu is the one CPU a live thread is pinned to (-1: it may run on several). */
export function pinnedCpu(t: CpuThread | undefined): number {
  return t && t.allowed?.length === 1 ? t.allowed[0] : -1
}

/**
 * livePlan is a function's workers as they run now (for a reader without
 * access to the core plan): one per live worker thread, on the CPU it is
 * pinned to; undefined when none runs.
 */
export function livePlan(threads: CpuThread[], fn: Fn): FnPlan | undefined {
  const w = [...liveWorkers(threads, fn).values()].sort((a, b) => a.worker - b.worker)
  if (w.length === 0) return undefined
  const cpus = w.map(pinnedCpu)
  return { backend: 'native', workers: w.length, cpu_affinity: cpus.every((c) => c >= 0) ? cpus : [] }
}

/* ---------- The draft's workers and their edits ---------- */

/** One function's data-plane fields of the draft (CoreUPF / CoreSGWU). */
export interface FnPlan {
  backend: string
  workers: number
  cpu_affinity?: number[] | null
}

/** Slots: worker i is pinned to cpus[i]; unpinned workers come after. */
export interface Slots {
  cpus: number[]
  unpinned: number
  /** Native with no workers and no CPUs: the function picks up to four itself. */
  auto: boolean
}

export function slots(p: FnPlan | undefined): Slots {
  const cpus = [...(p?.cpu_affinity ?? [])]
  const workers = p?.workers ?? 0
  return { cpus, unpinned: Math.max(0, workers - cpus.length), auto: workers === 0 && cpus.length === 0 }
}

/** The most workers a function may have (validate.go). */
export const MAX_WORKERS = 32

/** withList sets the CPU list; workers follows it (0 stays 0: one per CPU). */
function withList(p: FnPlan, list: number[], workers: number): FnPlan {
  return { ...p, cpu_affinity: list, workers }
}

/**
 * moveWorker pins worker i to cpu. A pinned worker moves (another worker of
 * the same function on that CPU swaps places with it); an unpinned one is
 * pinned (it becomes the next listed worker). The worker count stays.
 */
export function moveWorker(p: FnPlan, i: number, cpu: number): FnPlan {
  const list = [...(p.cpu_affinity ?? [])]
  if (i < list.length) {
    const j = list.indexOf(cpu)
    if (j === i) return p
    if (j >= 0) list[j] = list[i]
    list[i] = cpu
    return withList(p, list, p.workers)
  }
  if (list.includes(cpu)) return p
  list.push(cpu)
  return withList(p, list, p.workers)
}

/** addWorker adds a worker pinned to cpu (an unpinned one is pinned first). null: at the limit or the CPU is already the function's. */
export function addWorker(p: FnPlan, cpu: number): FnPlan | null {
  const s = slots(p)
  if (s.cpus.includes(cpu)) return null
  if (s.unpinned > 0) return moveWorker(p, s.cpus.length, cpu)
  if (s.cpus.length >= MAX_WORKERS) return null
  const list = [...s.cpus, cpu]
  return withList(p, list, p.workers === 0 ? 0 : list.length)
}

/** removeWorker drops worker i (later workers move up one number). null: it is the last worker. */
export function removeWorker(p: FnPlan, i: number): FnPlan | null {
  const s = slots(p)
  const total = s.auto ? 0 : Math.max(p.workers, s.cpus.length)
  if (total <= 1) return null
  const list = [...s.cpus]
  if (i < list.length) list.splice(i, 1)
  const workers = p.workers === 0 ? 0 : p.workers - 1
  return withList(p, list, workers)
}

/** applyLayout sets a function's workers and CPUs from the suggestion's layout. */
export function applyLayout(p: FnPlan, workers: number, cpus: number[]): FnPlan {
  if (workers <= 0 || cpus.length === 0) return p
  return withList(p, [...cpus], workers)
}

/** A thing being dragged or selected: a worker (its number) or a new worker. */
export type Source = { fn: Fn; worker: number } | { fn: Fn; worker: 'new' }

/** dropOnto applies a drop of src on cpu to the function's plan (null: nothing changes). */
export function dropOnto(p: FnPlan, src: Source, cpu: number): FnPlan | null {
  if (src.worker === 'new') return addWorker(p, cpu)
  const n = moveWorker(p, src.worker, cpu)
  return n === p ? null : n
}

/** sameNumbers compares two CPU lists as the plan stores them. */
export function sameList(a: number[] | null | undefined, b: number[] | null | undefined): boolean {
  const x = a ?? []
  const y = b ?? []
  return x.length === y.length && x.every((v, i) => v === y[i])
}

/** perfChanged says whether a function's workers or CPUs differ between the draft and the plan in force (its deploy restarts it). */
export function perfChanged(draft: FnPlan | undefined, applied: FnPlan | undefined): boolean {
  if (!applied) return !!draft && draft.backend === 'native'
  return (draft?.backend ?? '') !== (applied.backend ?? '') || (draft?.workers ?? 0) !== (applied.workers ?? 0) || !sameList(draft?.cpu_affinity, applied.cpu_affinity)
}

/* ---------- Checks ---------- */

export interface Finding {
  severity: 'error' | 'warning'
  /** A short stable kind, for tests and keys. */
  kind: string
  fn?: Fn
  /** The CPUs it is about: the grid marks them. */
  cpus: number[]
  message: string
}

export interface CheckInput {
  upf?: FnPlan
  /** The SGW-U's plan; undefined without 4G. */
  sgwu?: FnPlan
  /** Present CPUs (the server's "this host has N CPUs"). */
  cpuCount: number
  facts: CpuFacts
  /** CPUs kept for the control plane (reserved_cpus) and the ones it is pinned to (control_pinned). */
  reserved: number[]
  controlPinned: number[]
  /** NUMA nodes of each function's NICs (unknown ones left out). */
  nicNodes: Record<Fn, { nic: string; node: number }[]>
  /** The host has more than one NUMA node. */
  multiNode: boolean
}

const native = (p: FnPlan | undefined): p is FnPlan => p?.backend === 'native'

/** errorsFor is the core plan's errors for one function's workers and CPUs (validate.go). */
function errorsFor(fn: Fn, p: FnPlan, cpuCount: number, out: Finding[]) {
  const name = FN_LABEL[fn]
  if (p.workers < 0 || p.workers > 32)
    out.push({ severity: 'error', kind: 'workers-range', fn, cpus: [], message: `${name}: workers must be 1 to 32 (0: chosen from the CPU list, else by the ${name}).` })
  const seen = new Set<number>()
  const list = p.cpu_affinity ?? []
  for (const c of list) {
    if (c < 0 || c > 1023) out.push({ severity: 'error', kind: 'not-a-cpu', fn, cpus: [], message: `${name}: CPU ${c} is not a CPU number (0-1023).` })
    else if (cpuCount > 0 && c >= cpuCount)
      out.push({ severity: 'error', kind: 'no-such-cpu', fn, cpus: [c], message: `${name}: CPU ${c} does not exist: this host has ${cpuCount} CPUs (0-${cpuCount - 1}).` })
    else if (seen.has(c)) out.push({ severity: 'error', kind: 'twice', fn, cpus: [c], message: `${name}: CPU ${c} is listed twice: each worker needs its own CPU.` })
    seen.add(c)
  }
  if (list.length > 32) out.push({ severity: 'error', kind: 'too-many', fn, cpus: [], message: `${name}: at most 32 CPUs (one per worker).` })
  if (p.workers > 0 && list.length > 0 && list.length !== p.workers)
    out.push({ severity: 'error', kind: 'count', fn, cpus: [], message: `${name}: list one CPU per worker: ${p.workers} workers, ${list.length} CPUs. Place the unpinned workers on the grid or remove them.` })
}

/**
 * checkPlacement is everything the grid flags: the core plan's errors and
 * warnings for the UPF's and SGW-U's workers, then the grid's own
 * warnings (another NUMA node than the NIC's, SMT siblings, the control
 * plane's CPUs, CPU 0, an offline CPU).
 */
export function checkPlacement(c: CheckInput): Finding[] {
  const out: Finding[] = []
  const fns: [Fn, FnPlan][] = []
  if (native(c.upf)) fns.push(['upf', c.upf])
  if (native(c.sgwu)) fns.push(['sgwu', c.sgwu])
  for (const [fn, p] of fns) errorsFor(fn, p, c.cpuCount, out)
  // The plan's own warnings.
  for (const [fn, p] of fns) {
    const list = p.cpu_affinity ?? []
    if (fn === 'upf' && c.cpuCount > 0 && list.length >= c.cpuCount)
      out.push({ severity: 'warning', kind: 'all-pinned', fn, cpus: [], message: 'Every CPU of this host is pinned to a UPF worker: the other functions share them with the busy workers. Leave some CPUs out.' })
  }
  if (native(c.sgwu)) {
    const upf = new Set(native(c.upf) ? (c.upf.cpu_affinity ?? []) : [])
    for (const cpu of c.sgwu.cpu_affinity ?? [])
      if (upf.has(cpu))
        out.push({ severity: 'warning', kind: 'shared-fn', fn: 'sgwu', cpus: [cpu], message: `CPU ${cpu} also runs a UPF worker: 4G traffic crosses both, so give them different CPUs.` })
    const pinned = new Set([...upf, ...(c.sgwu.cpu_affinity ?? [])])
    if (c.cpuCount > 0 && (c.sgwu.cpu_affinity ?? []).length > 0 && pinned.size >= c.cpuCount)
      out.push({ severity: 'warning', kind: 'all-pinned', fn: 'sgwu', cpus: [], message: 'Every CPU of this host is pinned to an SGW-U or UPF worker: the other functions share them with the busy workers. Leave some CPUs out.' })
  }
  // The grid's own warnings.
  const reserved = new Set(c.reserved)
  const cp = new Set(c.controlPinned)
  const byCore = new Map<string, { fn: Fn; worker: number; cpu: number }[]>()
  for (const [fn, p] of fns) {
    const name = FN_LABEL[fn]
    const noun = WORKER_NOUN[fn]
    ;(p.cpu_affinity ?? []).forEach((cpu, i) => {
      const who = `${name} ${noun} ${i}`
      if (cpu < 0 || (c.cpuCount > 0 && cpu >= c.cpuCount)) return // an error already
      if (!c.facts.online.has(cpu)) {
        out.push({ severity: 'warning', kind: 'offline', fn, cpus: [cpu], message: `${who} is on CPU ${cpu}, which is offline: the ${name} can't start that worker there.` })
        return
      }
      if (cpu === 0) out.push({ severity: 'warning', kind: 'cpu0', fn, cpus: [0], message: `${who} is on CPU 0, which handles much of the host's own work (timers, many interrupts). Use another CPU.` })
      else if (reserved.has(cpu) || cp.has(cpu))
        out.push({ severity: 'warning', kind: 'control', fn, cpus: [cpu], message: `${who} shares CPU ${cpu} with the control plane${cp.has(cpu) ? ' (a control-plane function is pinned there)' : ' (kept free for it and the rest of the host)'}.` })
      const node = c.facts.node.get(cpu)
      if (c.multiNode && node !== undefined) {
        const away = c.nicNodes[fn].filter((n) => n.node >= 0 && n.node !== node)
        if (away.length > 0)
          out.push({ severity: 'warning', kind: 'numa', fn, cpus: [cpu], message: `${who} is on NUMA node ${node}, but ${away.map((n) => `${n.nic} is on node ${n.node}`).join(' and ')}: every packet crosses between the nodes.` })
      }
      const sib = c.facts.siblings.get(cpu)
      if (sib && sib.length > 1) {
        const key = sib.join(',')
        const l = byCore.get(key) ?? []
        l.push({ fn, worker: i, cpu })
        byCore.set(key, l)
      }
    })
  }
  for (const l of byCore.values()) {
    const cpus = [...new Set(l.map((w) => w.cpu))]
    if (cpus.length < 2) continue
    const names = l.map((w) => `${FN_LABEL[w.fn]} ${WORKER_NOUN[w.fn]} ${w.worker} (CPU ${w.cpu})`)
    out.push({ severity: 'warning', kind: 'smt', cpus, message: `${names.join(' and ')} are SMT siblings of one physical core: they share its execution units. Put them on different cores.` })
  }
  return out
}

/** nicNodesFor lists the NUMA nodes of the NICs a function's traffic uses: the UPF's N3 and N6, the SGW-U's S1-U. */
export function nicNodesFor(m: CpuMap): Record<Fn, { nic: string; node: number }[]> {
  const ifs = m.interfaces
  const node = (name: string) => m.nics.find((n) => n.name === name)?.node ?? -1
  const one = (name: string) => (name ? [{ nic: name, node: node(name) }] : [])
  const uniq = (l: { nic: string; node: number }[]) => l.filter((x, i) => l.findIndex((y) => y.nic === x.nic) === i)
  return { upf: uniq([...one(ifs.n3), ...one(ifs.n6)]), sgwu: one(ifs.s1u) }
}

/** cpuLabel is a CPU cell's accessible name. */
export function cpuLabel(cpu: number, f: CpuFacts, busy: number | undefined, extra: string[]): string {
  const parts = [`CPU ${cpu}`]
  const node = f.node.get(cpu)
  if (node !== undefined) parts.push(`NUMA node ${node}`)
  const sib = f.siblings.get(cpu)
  if (sib && sib.length > 1) parts.push(`SMT sibling of CPU ${sib.filter((c) => c !== cpu).join(', ')}`)
  if (f.isolated.has(cpu)) parts.push('isolated')
  if (busy !== undefined) parts.push(`${Math.round(busy)} % busy`)
  return [...parts, ...extra].join(', ')
}

/** fmtList shows a CPU list the kernel's way: 0-3,8,10-11. */
export function fmtList(cpus: number[] | null | undefined): string {
  const l = [...new Set(cpus ?? [])].sort((a, b) => a - b)
  const out: string[] = []
  for (let i = 0; i < l.length; ) {
    let j = i
    while (j + 1 < l.length && l[j + 1] === l[j] + 1) j++
    out.push(j > i ? `${l[i]}-${l[j]}` : `${l[i]}`)
    i = j + 1
  }
  return out.join(',')
}
