// The iperf3 page: filters, the query they become, the table's cells, the RAT
// badge, the summary's rows, chart series and the phone commands. Pure
// functions only (tested in iperf.test.ts).
import type { Schemas, CoreIPerf } from './api.ts'
import { dash, fmtLocal, fmtNum, localToISO, ratWord } from './speedtests.ts'
import { withBase } from "./base.ts";

export { dash, fmtLocal, RANGES, validateRetention } from './speedtests.ts'

export type IPerfResult = Schemas['IPerfResult']
export type IPerfInterval = Schemas['IPerfInterval']
export type IPerfSummary = Schemas['IPerfSummaryView']
export type IPerfGroup = Schemas['IPerfGroup']
export type IPerfLive = Schemas['IPerfLive']
export type IPerfRunning = Schemas['IPerfRunning']

export type IPerfRange = '' | '1h' | '24h' | '7d' | '30d' | 'custom'

const RANGE_MS: Record<string, number> = { '1h': 3600e3, '24h': 86400e3, '7d': 7 * 86400e3, '30d': 30 * 86400e3 }

/** The defaults the core plan card starts from (a plan saved before the feature has no iperf block). */
export const IPERF_DEFAULTS: CoreIPerf = {
  enabled: false,
  dnns: [],
  base_port: 5201,
  instances: 4,
  receive_timeout: 0,
  idle_timeout: 0,
  bitrate_limit: 0,
  max_duration: 0,
}

/** The first port of the instances: 5201 when unset. */
export const basePort = (c: Pick<CoreIPerf, 'base_port'>) => (c.base_port && c.base_port > 0 ? c.base_port : 5201)
/** The instance count: 4 when unset. */
export const instanceCount = (c: Pick<CoreIPerf, 'instances'>) => (c.instances && c.instances > 0 ? c.instances : 4)

/** iperfPortRange is "5201-5204", or one port. */
export function iperfPortRange(c: CoreIPerf): string {
  const lo = basePort(c)
  const n = instanceCount(c)
  return n <= 1 ? String(lo) : `${lo}-${lo + n - 1}`
}

/** iperfEndpoints are the gateway address of each data network that serves iperf3: the named ones, else the first plain one. */
export function iperfEndpoints(
  dnns: { name: string; purpose?: string; gateway?: string; subnet?: string }[],
  c: CoreIPerf,
  gateway: (d: { gateway?: string; subnet?: string }) => string,
): { dnn: string; address: string }[] {
  const named = (c.dnns ?? []).map((n) => dnns.find((d) => d.name.toLowerCase() === n.toLowerCase())).filter((d) => !!d)
  const list = named.length ? named : dnns.filter((d) => !d.purpose).slice(0, 1)
  const out: { dnn: string; address: string }[] = []
  for (const d of list) {
    const address = gateway(d)
    if (address && !out.some((o) => o.address === address)) out.push({ dnn: d.name, address })
  }
  return out
}

/** What the filter bar edits. Dates are <input type="datetime-local"> values (the browser's local time). */
export interface IPerfFilter {
  range: IPerfRange
  from: string
  to: string
  imsi: string
  msisdn: string
  rat: '' | '4g' | '5g' | 'wifi' | 'unknown'
  dnn: string
  setup: string
  protocol: '' | 'tcp' | 'udp'
  direction: '' | 'upload' | 'download' | 'bidir'
  status: '' | 'ok' | 'aborted' | 'failed'
  /** who started the test: the phone (its client) or the core (Run test) */
  initiated: '' | 'phone' | 'core'
}

export const EMPTY_FILTER: IPerfFilter = {
  range: '', from: '', to: '', imsi: '', msisdn: '', rat: '', dnn: '', setup: '', protocol: '', direction: '', status: '', initiated: '',
}

/** filterQuery is the API query of a filter: only the fields that are set. `now` is for tests. */
export function filterQuery(f: IPerfFilter, now: Date = new Date()): Record<string, string> {
  const q: Record<string, string> = {}
  if (f.range === 'custom') {
    const from = localToISO(f.from)
    const to = localToISO(f.to)
    if (from) q.from = from
    if (to) q.to = to
  } else if (RANGE_MS[f.range]) {
    q.from = new Date(now.getTime() - RANGE_MS[f.range]).toISOString()
  }
  if (f.imsi.trim()) q.imsi = f.imsi.trim()
  const msisdn = f.msisdn.trim().replace(/^\+/, '')
  if (msisdn) q.msisdn = msisdn
  if (f.rat) q.rat = f.rat
  if (f.dnn.trim()) q.dnn = f.dnn.trim()
  if (f.setup) q.setup = f.setup
  if (f.protocol) q.protocol = f.protocol
  if (f.direction) q.direction = f.direction
  if (f.status) q.status = f.status
  if (f.initiated) q.initiated_by = f.initiated
  return q
}

export function filterActive(f: IPerfFilter): boolean {
  return Object.keys(filterQuery(f)).length > 0
}

/** exportURL is the CSV download for a filter (the API sets the file name). */
export function exportURL(f: IPerfFilter, now: Date = new Date()): string {
  const s = new URLSearchParams(filterQuery(f, now)).toString()
  return withBase('/api/v1/iperf/export') + (s ? '?' + s : '')
}

export type IPerfTab = 'results' | 'live' | 'run' | 'summary' | 'server' | 'help'

/** validateIPerfSearch keeps the tab and a UE filter in the URL (/speedtests/iperf?imsi=...), so the subscriber page can link to it. */
export function validateIPerfSearch(s: Record<string, unknown>): { tab?: Exclude<IPerfTab, 'results'>; imsi?: string; setup?: string } {
  const out: { tab?: Exclude<IPerfTab, 'results'>; imsi?: string; setup?: string } = {}
  if (s.tab === 'live' || s.tab === 'run' || s.tab === 'summary' || s.tab === 'server' || s.tab === 'help') out.tab = s.tab
  if (typeof s.imsi === 'string' && /^[0-9]{1,15}$/.test(s.imsi)) out.imsi = s.imsi
  if (typeof s.setup === 'string' && s.setup.length > 0 && s.setup.length <= 255) out.setup = s.setup
  return out
}

const RAT_LABEL: Record<string, string> = { '4g': '4G LTE', '5g': '5G NR', wifi: 'Wi-Fi' }

export interface RatBadge {
  label: string
  tone: 'info' | 'ok' | 'warn' | 'neutral'
  changed: boolean
}

/** ratBadge is the RAT of a test: "4G LTE", "5G NR", or "4G → 5G" when the phone moved during it. */
export function ratBadge(start: string | undefined, end: string | undefined): RatBadge {
  const a = start || end || ''
  const b = end || start || ''
  if (!a) return { label: 'Unknown', tone: 'neutral', changed: false }
  if (a !== b) {
    const short = (r: string) => (RAT_LABEL[r] ?? r).split(' ')[0]
    return { label: `${short(a)} → ${short(b)}`, tone: 'warn', changed: true }
  }
  return { label: RAT_LABEL[a] ?? ratWord(a), tone: a === '5g' ? 'ok' : 'info', changed: false }
}

export const DIRECTION_LABEL: Record<string, string> = {
  upload: 'Upload',
  download: 'Download',
  bidir: 'Both ways',
}

export const DIRECTION_HINT: Record<string, string> = {
  upload: 'The phone sends (the iperf3 default)',
  download: 'The core sends (iperf3 -R)',
  bidir: 'Both at once (iperf3 --bidir)',
}

/** fmtBps shows bits per second as Kbit/s, Mbit/s or Gbit/s; a missing value is a dash. */
export function fmtBps(v: number | null | undefined): string {
  if (v === null || v === undefined || !isFinite(v)) return dash
  const a = Math.abs(v)
  if (a >= 1e9) return `${fmtNum(v / 1e9)} Gbit/s`
  if (a >= 1e6) return `${fmtNum(v / 1e6)} Mbit/s`
  return `${fmtNum(v / 1e3)} Kbit/s`
}

/** fmtBytes shows a byte count in binary units. */
export function fmtBytes(v: number | null | undefined): string {
  if (v === null || v === undefined || !isFinite(v)) return dash
  const u = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let i = 0
  let x = v
  while (x >= 1024 && i < u.length - 1) {
    x /= 1024
    i++
  }
  return `${i === 0 ? x : fmtNum(x)} ${u[i]}`
}

/** fmtRtt shows microseconds as milliseconds. */
export function fmtRtt(us: number | null | undefined): string {
  return us === null || us === undefined ? dash : `${fmtNum(us / 1000)} ms`
}

export function fmtSeconds(s: number | null | undefined): string {
  return s === null || s === undefined || !isFinite(s) ? dash : `${s.toFixed(s >= 100 ? 0 : 1)} s`
}

export function fmtPct(v: number | null | undefined): string {
  return v === null || v === undefined || !isFinite(v) ? dash : `${v.toFixed(v >= 10 ? 1 : 2)}%`
}

/** The throughput a test is known by: the phone's sending rate, the core's, or both added for bidir. */
export function headlineBps(r: Pick<IPerfResult, 'direction' | 'up_bps' | 'down_bps'>): number | null {
  const up = r.direction !== 'download' ? r.up_bps : null
  const down = r.direction !== 'upload' ? r.down_bps : null
  if (up == null && down == null) return null
  return (up ?? 0) + (down ?? 0)
}

/** One table row, as the cells show it. */
export interface IPerfRow {
  id: number
  time: string
  ueName: string
  ueDetail: string
  imsi: string
  known: boolean
  rat: RatBadge
  dnn: string
  protocol: string
  direction: string
  streams: number
  rate: string
  up: string
  down: string
  extra: string
  status: string
  statusTone: 'ok' | 'warn' | 'err'
  reason: string
  elapsed: string
  /** Phone: the phone's client ran against the core's server. Core: the core's client (Run test) ran against the phone's server. */
  initiator: 'Phone' | 'Core'
  startedBy: string
  /** the rate asked for (-b) of a core-started test, else empty */
  asked: string
}

export function resultRow(r: IPerfResult, timeZone?: string): IPerfRow {
  const ue = r.ue
  const detail = [ue.msisdn?.length ? ue.msisdn.join(', ') : '', ue.imsi].filter(Boolean).join(' · ')
  const extra: string[] = []
  if (r.retransmits != null) extra.push(`${r.retransmits} retr`)
  if (r.lost_percent != null) extra.push(`${fmtPct(r.lost_percent)} loss`)
  if (r.jitter_ms != null) extra.push(`${fmtNum(r.jitter_ms)} ms jitter`)
  if (r.rtt_mean_us != null) extra.push(`${fmtRtt(r.rtt_mean_us)} RTT`)
  return {
    id: r.id,
    time: fmtLocal(r.time, timeZone),
    ueName: ue.known ? ue.device_name || ue.imsi : 'Unknown UE',
    ueDetail: ue.known ? detail : r.client_ip,
    imsi: ue.known ? ue.imsi : '',
    known: ue.known,
    rat: ratBadge(r.rat_start, r.rat_end),
    dnn: ue.dnn || dash,
    protocol: r.protocol.toUpperCase(),
    direction: DIRECTION_LABEL[r.direction] ?? r.direction,
    streams: r.streams,
    rate: fmtBps(headlineBps(r)),
    up: fmtBps(r.up_bps),
    down: fmtBps(r.down_bps),
    extra: extra.join(' · '),
    status: r.status === 'ok' ? 'Finished' : r.status === 'aborted' ? 'Aborted' : 'Failed',
    statusTone: r.status === 'ok' ? 'ok' : r.status === 'aborted' ? 'warn' : 'err',
    reason: r.reason,
    elapsed: fmtSeconds(r.elapsed_s),
    initiator: r.initiated_by === 'core' ? 'Core' : 'Phone',
    startedBy: r.started_by ?? '',
    asked: r.initiated_by === 'core' && r.target_bps > 0 ? fmtBps(r.target_bps) : '',
  }
}

/** A chart series: points as (seconds, value). */
export interface Series {
  key: string
  label: string
  unit: string
  points: { t: number; v: number }[]
}

/** chartSeries builds the charts of a test from its intervals; a series with no points is left out. */
export function chartSeries(ivs: IPerfInterval[]): Series[] {
  const mk = (key: string, label: string, unit: string, f: (i: IPerfInterval) => number | null | undefined, k = 1): Series => ({
    key,
    label,
    unit,
    points: ivs.flatMap((i) => {
      const v = f(i)
      return v == null ? [] : [{ t: i.end, v: v / k }]
    }),
  })
  return [
    mk('up', 'Upload throughput (phone to core)', 'Mbit/s', (i) => i.up_bps, 1e6),
    mk('down', 'Download throughput (core to phone)', 'Mbit/s', (i) => i.down_bps, 1e6),
    mk('rtt', 'Round-trip time', 'ms', (i) => i.rtt_us, 1000),
    mk('cwnd', 'Congestion window', 'KiB', (i) => i.cwnd_bytes, 1024),
    mk('retr', 'Retransmits per interval', 'segments', (i) => i.retransmits),
    mk('loss', 'UDP loss', '%', (i) => i.lost_percent),
    mk('jitter', 'UDP jitter', 'ms', (i) => i.jitter_ms),
  ].filter((s) => s.points.length > 0)
}

/** One line of the summary tables. */
export interface SummaryLine {
  key: string
  label: string
  tests: number
  failed: number
  direction: string
  protocol: string
  count: number
  median: string
  p10: string
  p90: string
  best: string
  extra: string
  /** The group's best median of this direction and protocol is flagged. */
  top: boolean
}

const n1 = (v: number | undefined, c: number) => (c > 0 && v !== undefined ? fmtNum(v) : dash)

/** summaryLines flattens groups into one line per group, direction and protocol; the highest median of a direction and protocol is flagged. */
export function summaryLines(groups: IPerfGroup[]): SummaryLine[] {
  const best = new Map<string, number>()
  for (const g of groups)
    for (const c of g.cells ?? []) {
      const k = `${c.direction}/${c.protocol}`
      if (c.mbps.count > 0 && c.mbps.median > (best.get(k) ?? -Infinity)) best.set(k, c.mbps.median)
    }
  const out: SummaryLine[] = []
  for (const g of groups) {
    const cells = g.cells ?? []
    if (!cells.length) {
      out.push({ key: g.key, label: g.label, tests: g.tests, failed: g.failed, direction: dash, protocol: dash, count: 0, median: dash, p10: dash, p90: dash, best: dash, extra: '', top: false })
    }
    cells.forEach((c, i) => {
      const extra: string[] = []
      if (c.median_retransmits != null) extra.push(`${fmtNum(c.median_retransmits)} retr`)
      if (c.median_loss_percent != null) extra.push(`${fmtPct(c.median_loss_percent)} loss`)
      if (c.median_rtt_ms != null) extra.push(`${fmtNum(c.median_rtt_ms)} ms RTT`)
      out.push({
        key: g.key,
        label: i === 0 ? g.label : '',
        tests: i === 0 ? g.tests : 0,
        failed: i === 0 ? g.failed : 0,
        direction: DIRECTION_LABEL[c.direction] ?? c.direction,
        protocol: c.protocol.toUpperCase(),
        count: c.mbps.count,
        median: n1(c.mbps.median, c.mbps.count),
        p10: n1(c.mbps.p10, c.mbps.count),
        p90: n1(c.mbps.p90, c.mbps.count),
        best: n1(c.mbps.best, c.mbps.count),
        extra: extra.join(' · '),
        top: groups.length > 1 && c.mbps.count > 0 && c.mbps.median === best.get(`${c.direction}/${c.protocol}`),
      })
    })
  }
  return out
}

/** A copy-ready phone command. */
export interface PhoneCommand {
  label: string
  command: string
}

/** phoneCommands are the iperf3 client commands for one address and port, as any iperf3 client app takes them. */
export function phoneCommands(address: string, port: number): PhoneCommand[] {
  const base = `iperf3 -c ${address} -p ${port}`
  return [
    { label: 'Upload, 10 seconds (the phone sends)', command: `${base} -t 10` },
    { label: 'Download (the core sends)', command: `${base} -t 10 -R` },
    { label: 'Both directions at once', command: `${base} -t 10 --bidir` },
    { label: 'Four parallel streams', command: `${base} -t 10 -P 4` },
    { label: 'UDP upload at 50 Mbit/s', command: `${base} -t 10 -u -b 50M` },
    { label: 'UDP download at 50 Mbit/s', command: `${base} -t 10 -u -b 50M -R` },
    { label: 'Longer test, reports every 2 seconds', command: `${base} -t 60 -i 2` },
  ]
}

/** liveLabel is one line for a running test: "198.51.100.7 · upload TCP · 42 Mbit/s". */
export function liveRate(r: IPerfRunning): string {
  const l = r.last
  if (!l) return dash
  const parts: string[] = []
  if (l.up_bps != null) parts.push(`↑ ${fmtBps(l.up_bps)}`)
  if (l.down_bps != null) parts.push(`↓ ${fmtBps(l.down_bps)}`)
  return parts.join('  ') || dash
}
