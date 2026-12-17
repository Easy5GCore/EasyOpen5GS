// Pure helpers for the Overview and Health pages: what is wrong with the
// core (problems), per-NF health, and number formatting for the figures
// (-1 means unknown). Tested by corehealth.test.ts.
import type { Schemas } from './api.ts'
import { ospfNeighborUp } from './routing.ts'

type CoreStatus = Schemas['CoreStatus']
type NF = Schemas['CoreNFStatus']

export type Health = 'ok' | 'warn' | 'err' | 'off'

/** NF titles as 3GPP writes them (the server sends them too). */
const listenerRole: Record<string, string> = {
  sbi: 'SBI',
  gtpc: 'GTP-C',
  gtpu: 'GTP-U',
  pfcp: 'PFCP',
  s1ap: 'S1AP',
  ngap: 'NGAP',
  diameter: 'Diameter',
  'diameter-tls': 'Diameter TLS',
  metrics: 'metrics',
}

export const roleName = (role: string) => listenerRole[role] ?? role.toUpperCase()

/** nfHealth: off (not used by this core), err (down), warn (up but not
 * listening everywhere, or starting), ok. */
export function nfHealth(n: NF): Health {
  if (!n.enabled && n.active_state !== 'active') return 'off'
  if (n.active_state === 'failed') return 'err'
  if (n.active_state === 'activating' || n.active_state === 'reloading' || n.active_state === 'deactivating') return 'warn'
  if (n.active_state !== 'active') return 'err'
  if ((n.listeners ?? []).some((l) => !l.listening)) return 'warn'
  return 'ok'
}

export const healthWord: Record<Health, string> = {
  ok: 'healthy',
  warn: 'attention',
  err: 'down',
  off: 'not used',
}

export interface Problem {
  /** Where: an NF title, "OSPF" or "BGP". */
  where: string
  text: string
  tone: 'warn' | 'err'
  /** The NF key, for NF problems. */
  nf?: string
}

// One rule with the Dynamic routing tab: Full, or 2-Way between two
// DROthers (state "2-Way/DROther").
const isOSPFUp = (state: string) => ospfNeighborUp(state)

/** coreProblems lists what needs attention in a deployed core, worst first. */
export function coreProblems(s: CoreStatus | undefined): Problem[] {
  if (!s || !s.deployed) return []
  const out: Problem[] = []
  for (const n of s.nfs ?? []) {
    const h = nfHealth(n)
    if (h === 'off') continue
    if (n.active_state === 'unknown') {
      out.push({ where: n.title, nf: n.nf, tone: 'warn', text: 'state unknown (the agent did not answer)' })
      continue
    }
    if (h === 'err') {
      out.push({ where: n.title, nf: n.nf, tone: 'err', text: n.active_state === 'failed' ? 'failed' : 'not running' })
      continue
    }
    if (!n.enabled) out.push({ where: n.title, nf: n.nf, tone: 'warn', text: 'running but not enabled at boot' })
    const bad = (n.listeners ?? []).filter((l) => !l.listening)
    if (n.active_state === 'active' && bad.length > 0) {
      const l = bad[0]
      out.push({
        where: n.title,
        nf: n.nf,
        tone: 'warn',
        text:
          `not listening on ${roleName(l.role)} ${l.address} ${l.proto.toUpperCase()} ${l.port}` +
          (bad.length > 1 ? ` (+${bad.length - 1} more)` : ''),
      })
    }
  }
  if (s.ospf?.enabled) {
    const nbs = s.ospf.neighbors ?? []
    if (nbs.length === 0) out.push({ where: 'OSPF', tone: 'warn', text: 'no neighbour: the service /32s are not advertised' })
    for (const nb of nbs)
      if (!isOSPFUp(nb.state)) out.push({ where: 'OSPF', tone: 'warn', text: `neighbour ${nb.id} is ${nb.state}` })
  }
  if (s.bgp?.enabled) {
    for (const nb of s.bgp.neighbors ?? [])
      if (nb.state !== 'Established')
        out.push({ where: 'BGP', tone: 'warn', text: `${nb.description || nb.address} is ${nb.state}: UE pools not exchanged` })
  }
  return out.sort((a, b) => (a.tone === b.tone ? 0 : a.tone === 'err' ? -1 : 1))
}

/** known: a figure the server knows (-1 = unknown). */
export const known = (n: number | undefined | null): n is number => typeof n === 'number' && n >= 0

/** num formats a count; unknown as an em dash. */
export const num = (n: number | undefined | null) => (known(n) ? Math.round(n).toLocaleString('en-US') : '—')

/** pct is n of total as a whole percentage; "—" when total is 0 or unknown. */
export function pct(n: number | undefined | null, total: number | undefined | null): string {
  if (!known(n) || !known(total) || total === 0) return '—'
  return `${Math.round((Math.min(n, total) / total) * 100)}%`
}

/** sum adds known figures; unknown when none is known. */
export function sum(...xs: (number | undefined | null)[]): number {
  const k = xs.filter(known)
  return k.length === 0 ? -1 : k.reduce((a, b) => a + b, 0)
}

/** bitrate formats bytes per second as bits per second. */
export function bitrate(bytesPerSec: number | undefined | null): string {
  if (!known(bytesPerSec)) return '—'
  const b = bytesPerSec * 8
  const units = ['bit/s', 'kbit/s', 'Mbit/s', 'Gbit/s', 'Tbit/s']
  let i = 0
  let v = b
  while (v >= 1000 && i < units.length - 1) {
    v /= 1000
    i++
  }
  return `${v >= 100 || i === 0 ? Math.round(v) : v.toFixed(1)} ${units[i]}`
}

/** volume formats bytes (decimal units, as operators count traffic). */
export function volume(bytes: number | undefined | null): string {
  if (!known(bytes)) return '—'
  const units = ['B', 'kB', 'MB', 'GB', 'TB', 'PB']
  let i = 0
  let v = bytes
  while (v >= 1000 && i < units.length - 1) {
    v /= 1000
    i++
  }
  return `${v >= 100 || i === 0 ? Math.round(v) : v.toFixed(1)} ${units[i]}`
}

/** windowText: "24 h", or less while the window is still filling. */
export function windowText(covered: number, window: number): string {
  const s = Math.min(covered, window)
  // No history at all (an API without the sampler): name the window the
  // figures will cover; they show "—" meanwhile.
  if (s <= 0 || s >= window - 120) return `${Math.round(window / 3600)} h`
  // Round to whole minutes first, then split: 3 h 59.6 min is "4 h", never
  // "3 h 60 min".
  const m = Math.max(1, Math.round(s / 60))
  if (m < 60) return `${m} min`
  return m % 60 ? `${Math.floor(m / 60)} h ${m % 60} min` : `${m / 60} h`
}

/** addTrends adds two trends point by point (same buckets). */
export function addTrends(a: { t: number; v: number }[] = [], b: { t: number; v: number }[] = []) {
  const m = new Map<number, number>()
  for (const p of [...a, ...b]) m.set(p.t, (m.get(p.t) ?? 0) + p.v)
  return [...m.entries()].sort((x, y) => x[0] - y[0]).map(([t, v]) => ({ t, v }))
}
