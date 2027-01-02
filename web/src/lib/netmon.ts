// The network monitor (Monitor tool under Speed tests): a continuous one-way
// iperf3 throughput test plus a ping for round-trip time, jitter and loss,
// toward a connected phone, with live per-second charts until it is stopped.
// Pure functions only (tested in netmon.test.ts); the component only draws them.
import type { components } from '../api/schema'

type Schemas = components['schemas']
export type NetMonView = Schemas['NetMonView']
export type NetMonLive = Schemas['Live']
export type NetMonRequest = Schemas['StartRequest']
export type NetSeries = Schemas['Series']
export type IPerfRunLimits = Schemas['IPerfRunLimits']

export type Proto = 'tcp' | 'udp'

/** The Monitor form; numbers are text so empty means "default" (no duration: it runs until you stop it). */
export interface MonitorForm {
  ip: string
  port: string
  direction: 'download' | 'upload'
  protocol: Proto
  rateMbit: string
  streams: string
  length: string
}

export const EMPTY_MONITOR: MonitorForm = { ip: '', port: '', direction: 'download', protocol: 'tcp', rateMbit: '', streams: '', length: '' }

const num = (s: string): number | undefined => {
  const t = s.trim()
  if (t === '') return undefined
  const n = Number(t)
  return Number.isFinite(n) ? n : NaN
}

/** startRequest validates the Monitor form against the core's limits and returns the API body (no duration: the monitor is continuous). */
export function startRequest(f: MonitorForm, lim: IPerfRunLimits): { body?: NetMonRequest; errors: string[] } {
  const errors: string[] = []
  if (!f.ip) errors.push('Pick a connected UE.')
  const body: NetMonRequest = { ip: f.ip, direction: f.direction, protocol: f.protocol }
  const port = num(f.port)
  if (port !== undefined) {
    if (Number.isNaN(port) || !Number.isInteger(port) || port < 1 || port > 65535) errors.push('The port must be 1 to 65535.')
    else body.port = port
  }
  const rate = num(f.rateMbit)
  if (rate !== undefined) {
    if (Number.isNaN(rate) || rate < 0) errors.push('The rate must be a number of Mbit/s, 0 or more.')
    else if (rate > lim.max_rate_mbit) errors.push(`The rate is above the limit of ${lim.max_rate_mbit} Mbit/s.`)
    else if (rate > 0 && Math.round(rate * 1000) < 1) errors.push('The rate is below 0.001 Mbit/s.')
    else body.rate_mbit = rate
  }
  if (f.protocol === 'udp' && !(body.rate_mbit && body.rate_mbit > 0)) errors.push('UDP needs a rate.')
  const streams = num(f.streams)
  if (streams !== undefined) {
    if (Number.isNaN(streams) || !Number.isInteger(streams) || streams < 1 || streams > lim.max_streams) errors.push(`Streams must be 1 to ${lim.max_streams}.`)
    else body.streams = streams
  }
  const len = num(f.length)
  if (len !== undefined) {
    const top = f.protocol === 'udp' ? 65507 : 1 << 20
    if (Number.isNaN(len) || !Number.isInteger(len) || len < 64 || len > top) errors.push(`The length must be 64 to ${top} bytes.`)
    else body.length = len
  }
  return errors.length ? { errors } : { body, errors }
}

/** A point of a live chart: (seconds on the x-axis, value). */
export interface Point {
  t: number
  v: number
}

/** seriesPoints maps a series' per-second history to chart points, the x-axis in seconds up to elapsed_s; empty history gives no points. */
export function seriesPoints(s: NetSeries | undefined, elapsedS: number): Point[] {
  const h = s?.history ?? []
  return h.map((v, i, a) => ({ t: elapsedS - (a.length - 1 - i), v }))
}

/** monitorBadge is the state shown for a monitor. */
export function monitorBadge(live: Pick<NetMonLive, 'state' | 'status'>): { label: string; tone: 'ok' | 'warn' | 'err' | 'info' } {
  if (live.state === 'done') {
    if (live.status === 'ok') return { label: 'Finished', tone: 'ok' }
    if (live.status === 'aborted') return { label: 'Aborted', tone: 'warn' }
    return { label: 'Failed', tone: 'err' }
  }
  if (live.state === 'stopping') return { label: 'Stopping', tone: 'info' }
  return { label: 'Running', tone: 'info' }
}
