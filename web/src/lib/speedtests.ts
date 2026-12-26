// The speed-test results page: filters, the query they become, the table's
// cells, the summary's rows and the CSV export link. Pure functions only
// (tested in speedtests.test.ts).
import type { Schemas } from './api.ts'
import { withBase } from "./base.ts";

export type SpeedResult = Schemas['SpeedTestResult']
export type SpeedSummary = Schemas['SpeedTestSummaryView']
export type SpeedGroup = Schemas['SpeedTestGroup']
export type SpeedStat = Schemas['SpeedTestStat']
export type SpeedSettings = Schemas['SpeedTestSettings']

export type SpeedRange = '' | '1h' | '24h' | '7d' | '30d' | 'custom'

export const RANGES: { value: SpeedRange; label: string }[] = [
  { value: '', label: 'All time' },
  { value: '1h', label: 'Last hour' },
  { value: '24h', label: 'Last 24 hours' },
  { value: '7d', label: 'Last 7 days' },
  { value: '30d', label: 'Last 30 days' },
  { value: 'custom', label: 'Custom' },
]

const RANGE_MS: Record<string, number> = { '1h': 3600e3, '24h': 86400e3, '7d': 7 * 86400e3, '30d': 30 * 86400e3 }

/** What the filter bar edits. Dates are <input type="datetime-local"> values (the browser's local time). */
export interface SpeedFilter {
  range: SpeedRange
  from: string
  to: string
  imsi: string
  msisdn: string
  rat: '' | '4g' | '5g' | 'wifi' | 'mixed' | 'unknown'
  dnn: string
  setup: string
}

export const EMPTY_FILTER: SpeedFilter = { range: '', from: '', to: '', imsi: '', msisdn: '', rat: '', dnn: '', setup: '' }

/** localToISO turns a datetime-local value (browser local time) into an RFC 3339 UTC time; '' when unset or invalid. */
export function localToISO(v: string): string {
  if (!v) return ''
  const d = new Date(v)
  return isNaN(d.getTime()) ? '' : d.toISOString()
}

/** filterQuery is the API query of a filter: only the fields that are set. `now` is for tests. */
export function filterQuery(f: SpeedFilter, now: Date = new Date()): Record<string, string> {
  const q: Record<string, string> = {}
  if (f.range === 'custom') {
    const from = localToISO(f.from)
    const to = localToISO(f.to)
    if (from) q.from = from
    if (to) q.to = to
  } else if (RANGE_MS[f.range]) {
    q.from = new Date(now.getTime() - RANGE_MS[f.range]).toISOString()
  }
  const imsi = f.imsi.trim()
  if (imsi) q.imsi = imsi
  const msisdn = f.msisdn.trim().replace(/^\+/, '')
  if (msisdn) q.msisdn = msisdn
  if (f.rat) q.rat = f.rat
  if (f.dnn.trim()) q.dnn = f.dnn.trim()
  if (f.setup) q.setup = f.setup
  return q
}

/** filterActive reports whether any filter narrows the results. */
export function filterActive(f: SpeedFilter): boolean {
  return Object.keys(filterQuery(f)).length > 0
}

/** exportURL is the CSV download for a filter (the API sets the file name). */
export function exportURL(f: SpeedFilter, now: Date = new Date()): string {
  const p = new URLSearchParams(filterQuery(f, now))
  const s = p.toString()
  return withBase('/api/v1/speedtests/export') + (s ? '?' + s : '')
}

/** validateSpeedSearch keeps a UE filter in the URL (/speedtests?imsi=...), so the subscriber page can link to it. */
export function validateSpeedSearch(s: Record<string, unknown>): { tab?: 'summary' | 'server' | 'settings'; imsi?: string; setup?: string } {
  const out: { tab?: 'summary' | 'server' | 'settings'; imsi?: string; setup?: string } = {}
  if (s.tab === 'summary' || s.tab === 'server' || s.tab === 'settings') out.tab = s.tab
  if (typeof s.imsi === 'string' && /^[0-9]{1,15}$/.test(s.imsi)) out.imsi = s.imsi
  if (typeof s.setup === 'string' && s.setup.length > 0 && s.setup.length <= 255) out.setup = s.setup
  return out
}

export const dash = '—'

/** fmtNum formats a measurement with one decimal below 100 and none above; a missing one is a dash. */
export function fmtNum(v: number | null | undefined, unit = ''): string {
  if (v === null || v === undefined || !isFinite(v)) return dash
  const s = Math.abs(v) >= 100 ? v.toFixed(0) : v.toFixed(1)
  return unit ? `${s} ${unit}` : s
}

export const fmtMbps = (v: number | null | undefined) => fmtNum(v, 'Mbit/s')
export const fmtMs = (v: number | null | undefined) => fmtNum(v, 'ms')

/** fmtLocal shows a time in the browser's local time zone (timeZone is for tests). */
export function fmtLocal(ts: string, timeZone?: string): string {
  const d = new Date(ts)
  if (isNaN(d.getTime())) return dash
  return d.toLocaleString('en-GB', {
    year: 'numeric',
    month: 'short',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
    timeZone,
  })
}

export function fmtDuration(ms: number): string {
  if (!ms) return dash
  return ms >= 60000 ? `${Math.floor(ms / 60000)}m ${Math.round((ms % 60000) / 1000)}s` : `${(ms / 1000).toFixed(1)} s`
}

export const RAT_WORD: Record<string, string> = { '4g': '4G', '5g': '5G', wifi: 'Wi-Fi' }

/** The access names a badge shows: "4G LTE", "5G NR", "Wi-Fi". */
export const RAT_BADGE: Record<string, string> = { '4g': '4G LTE', '5g': '5G NR', wifi: 'Wi-Fi' }

/** How a test's RAT is shown: the badge text, whether the RAT changed during the test, and the badge tone. */
export interface RatView {
  text: string
  mixed: boolean
  tone: 'info' | 'violet' | 'accent' | 'neutral' | 'warn'
  /** Spelled out for a tooltip or the detail view. */
  detail: string
}

const RAT_TONE: Record<string, RatView['tone']> = { '4g': 'info', '5g': 'violet', wifi: 'accent' }

/**
 * ratView turns the access when the test began (rat_start) and when it ended
 * (ue.rat) into one badge: "4G LTE", "5G NR", or "4G → 5G" when it changed.
 * Only one end known shows that end; none shows a dash.
 */
export function ratView(start: string | undefined, end: string | undefined): RatView {
  const s = start && RAT_BADGE[start] ? start : ''
  const e = end && RAT_BADGE[end] ? end : ''
  if (s && e && s !== e) {
    return {
      text: `${RAT_WORD[s]} → ${RAT_WORD[e]}`,
      mixed: true,
      tone: 'warn',
      detail: `Started on ${RAT_BADGE[s]}, ended on ${RAT_BADGE[e]}: the phone changed access during the test`,
    }
  }
  const one = e || s
  if (!one) return { text: dash, mixed: false, tone: 'neutral', detail: 'The RAT is unknown: no session held the address' }
  return { text: RAT_BADGE[one], mixed: false, tone: RAT_TONE[one], detail: `Ran on ${RAT_BADGE[one]}` }
}

export function ratWord(rat: string | undefined): string {
  return (rat && RAT_WORD[rat]) || dash
}

/** cellLabel names where the UE was: "TAC 7 · cell 4660" or a dash. */
export function cellLabel(ue: SpeedResult['ue']): string {
  const parts: string[] = []
  if (ue.tac) parts.push(`TAC ${ue.tac}`)
  if (ue.cell_id) parts.push(`cell ${ue.cell_id}`)
  return parts.length ? parts.join(' · ') : dash
}

/** One table row, as the cells show it. */
export interface SpeedRow {
  id: number
  time: string
  /** The UE's name lines: the phone name (or "Unknown UE"), then MSISDN and IMSI. */
  ueName: string
  ueDetail: string
  imsi: string
  known: boolean
  rat: string
  /** True when the RAT changed during the test (rat reads "4G → 5G"). */
  ratMixed: boolean
  ratTone: RatView['tone']
  ratDetail: string
  dnn: string
  cell: string
  down: string
  up: string
  ping: string
  jitter: string
  setup: string
  setupKey: string
  clientIP: string
}

export function resultRow(r: SpeedResult, timeZone?: string): SpeedRow {
  const ue = r.ue
  const rv = ratView(r.rat_start, ue.rat)
  const detail = [ue.msisdn?.length ? ue.msisdn.join(', ') : '', ue.imsi].filter(Boolean).join(' · ')
  return {
    id: r.id,
    time: fmtLocal(r.time, timeZone),
    ueName: ue.known ? ue.device_name || ue.imsi : 'Unknown UE',
    ueDetail: ue.known ? detail : r.client_ip,
    imsi: ue.known ? ue.imsi : '',
    known: ue.known,
    rat: rv.text,
    ratMixed: rv.mixed,
    ratTone: rv.tone,
    ratDetail: rv.detail,
    dnn: ue.dnn || dash,
    cell: cellLabel(ue),
    down: fmtMbps(r.down_mbps),
    up: fmtMbps(r.up_mbps),
    ping: fmtMs(r.ping_ms),
    jitter: fmtMs(r.jitter_ms),
    setup: setupLabel(r.user_plane),
    setupKey: r.user_plane.key,
    clientIP: r.client_ip,
  }
}

type Plane = SpeedResult['user_plane']['upf']

function planeWord(name: string, p: Plane): string {
  if (p.backend !== 'native') return `${name} socket`
  const batch = p.receive_batch || p.transmit_batch ? ` b${p.receive_batch || 16}/${p.transmit_batch || 16}` : ''
  return `${name} native ${p.workers ? `w${p.workers}` : 'auto'}${batch}`
}

/** setupLabel is the short user-plane setup for a table cell; the full key is the tooltip. */
export function setupLabel(u: SpeedResult['user_plane']): string {
  if (!u.upf.backend && !u.sgwu.backend) return dash
  return `${planeWord('UPF', u.upf)}, ${planeWord('SGW-U', u.sgwu)}`
}

/** One line of the summary tables. */
export interface SummaryRow {
  key: string
  /** Unique per row (a UE has one row per RAT). */
  rowKey: string
  label: string
  tests: number
  down: string
  downMin: string
  downMax: string
  up: string
  upMin: string
  upMax: string
  ping: string
  best: boolean
  /** Tests in the group whose RAT changed while they ran. */
  mixed: number
}

const num = (v: number | undefined, n: number) => (n > 0 && v !== undefined ? fmtNum(v) : dash)

/** summaryRows turns groups into rows; the group with the highest median download is flagged. */
export function summaryRows(groups: SpeedGroup[]): SummaryRow[] {
  let best = -1
  let bestMedian = -Infinity
  groups.forEach((g, i) => {
    if (g.down_mbps.count > 0 && g.down_mbps.median > bestMedian) {
      best = i
      bestMedian = g.down_mbps.median
    }
  })
  return groups.map((g, i) => ({
    key: g.key,
    rowKey: g.key + '|' + (g.rat ?? ''),
    label: g.label,
    tests: g.tests,
    down: num(g.down_mbps.median, g.down_mbps.count),
    downMin: num(g.down_mbps.min, g.down_mbps.count),
    downMax: num(g.down_mbps.max, g.down_mbps.count),
    up: num(g.up_mbps.median, g.up_mbps.count),
    upMin: num(g.up_mbps.min, g.up_mbps.count),
    upMax: num(g.up_mbps.max, g.up_mbps.count),
    ping: num(g.ping_ms.median, g.ping_ms.count),
    best: groups.length > 1 && i === best,
    mixed: g.mixed_tests ?? 0,
  }))
}

/** pctChange is the change of b against a, in percent ("+12%", "-8%"); a dash when a is not positive. */
export function pctChange(a: number, b: number): string {
  if (!(a > 0) || !isFinite(b)) return dash
  const p = ((b - a) / a) * 100
  return `${p >= 0 ? '+' : ''}${p.toFixed(Math.abs(p) >= 10 ? 0 : 1)}%`
}

/** validateRetention checks the Settings form; it returns the problem or ''. */
export function validateRetention(maxResults: string, maxAgeDays: string): string {
  const ok = (s: string, max: number) => /^[0-9]+$/.test(s.trim()) && Number(s) <= max
  if (!ok(maxResults, 1_000_000)) return 'Results to keep: a whole number from 0 to 1000000 (0: no limit by count).'
  if (!ok(maxAgeDays, 3650)) return 'Days to keep: a whole number from 0 to 3650 (0: no limit by age).'
  return ''
}
