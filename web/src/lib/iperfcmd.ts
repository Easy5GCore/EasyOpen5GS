// iperf3 command builder (Help tab) and the Run test form's request: pure
// functions, so the page only draws them. Every flag of a command carries its
// explanation (explainCommand), which the tests check covers every token.
import type { components } from '../api/schema'

type Schemas = components['schemas']
export type IPerfRunTargets = Schemas['IPerfRunTargets']
export type IPerfTarget = Schemas['IPerfTarget']
export type IPerfRunInfo = Schemas['IPerfRun']
export type IPerfRunRequest = Schemas['IPerfRunRequest']
export type IPerfRunLimits = Schemas['IPerfRunLimits']

export type Proto = 'tcp' | 'udp'

/** One flag (with its value) of a command and what it does. */
export interface CmdToken {
  text: string
  explain: string
}

/** Flags that take a value, and what each does (the Run test's flags included). */
const VALUE_FLAGS: Record<string, (v: string) => string> = {
  '-c': (v) => `Client mode: connect to the iperf3 server at ${v}.`,
  '-p': (v) => `The server's port, ${v}. Each server instance listens on its own port.`,
  '-B': (v) => `Bind to the local address ${v}, the core's gateway address for the phone's data network, so the traffic leaves through the user plane.`,
  '-b': (v) => `Target bit rate ${v}: the rate the sender holds (K, M and G mean thousand, million and billion bit/s). With -R the phone's server is the sender and takes this rate from the client.`,
  '-t': (v) => `Test duration, ${v} seconds.`,
  '-P': (v) => `${v} parallel streams. The rate set with -b applies to each stream.`,
  '-l': (v) => `Bytes per read or write, ${v}. For UDP this is the datagram size (keep it under the path MTU to avoid fragments).`,
  '-i': (v) => `Report interval, ${v} second(s): one throughput line per interval.`,
  '--connect-timeout': (v) => `Give up after ${v} ms if the phone's iperf3 server does not answer.`,
}

/** Flags without a value. */
const BOOL_FLAGS: Record<string, string> = {
  '-u': 'UDP instead of TCP. UDP needs a rate (-b); iperf3 would otherwise send only 1 Mbit/s.',
  '-R': 'Reverse: the server sends and the client receives (the client sets the rate with -b).',
  '--bidir': 'Both directions at once.',
  '-4': 'IPv4 only.',
  '--json-stream': 'Machine-readable output, one JSON event per line, which the core reads to show the test live and store it.',
  '--forceflush': 'Flush the output after every line so the live view is not delayed.',
}

/** explainCommand splits an iperf3 command line into flags (with their values) and explains each; an unknown token is returned with an empty explanation. */
export function explainCommand(command: string): CmdToken[] {
  const parts = command.trim().split(/\s+/).filter(Boolean)
  const out: CmdToken[] = []
  for (let i = 0; i < parts.length; i++) {
    const p = parts[i]
    if (p === 'iperf3') {
      out.push({ text: p, explain: 'The iperf3 program.' })
    } else if (VALUE_FLAGS[p] && i + 1 < parts.length) {
      out.push({ text: `${p} ${parts[i + 1]}`, explain: VALUE_FLAGS[p](parts[i + 1]) })
      i++
    } else if (BOOL_FLAGS[p]) {
      out.push({ text: p, explain: BOOL_FLAGS[p] })
    } else {
      out.push({ text: p, explain: '' })
    }
  }
  return out
}

/** The phone-command builder's form; numbers are text so empty means "default". */
export interface CmdForm {
  address: string
  port: string
  protocol: Proto
  direction: 'upload' | 'download' | 'bidir'
  rateMbit: string
  duration: string
  streams: string
  length: string
  interval: string
}

export const EMPTY_CMD: CmdForm = { address: '', port: '5201', protocol: 'tcp', direction: 'upload', rateMbit: '', duration: '10', streams: '', length: '', interval: '' }

/** What the server enforces (0: none). */
export interface ServerLimits {
  maxDuration: number
  bitrateLimit: number
}

export interface CmdResult {
  command: string
  tokens: CmdToken[]
  errors: string[]
  warnings: string[]
}

const num = (s: string): number | undefined => {
  const t = s.trim()
  if (t === '') return undefined
  const n = Number(t)
  return Number.isFinite(n) ? n : NaN
}

/** rateArg writes Mbit/s as iperf3's -b value (K and M multiply by 1000). */
export function rateArg(mbit: number): string {
  const kbit = Math.round(mbit * 1000)
  return kbit % 1000 === 0 ? `${kbit / 1000}M` : `${kbit}K`
}

const IPV4 = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/

/** buildPhoneCommand builds the client command a phone runs against the core and checks it against the server's limits. */
export function buildPhoneCommand(f: CmdForm, lim: ServerLimits): CmdResult {
  const errors: string[] = []
  const warnings: string[] = []
  const parts: string[] = ['iperf3']
  const addr = f.address.trim()
  const m = IPV4.exec(addr)
  if (!addr) errors.push('Choose the address of the data network the phone is on.')
  else if (!m || m.slice(1).some((x) => Number(x) > 255)) errors.push('The address must be an IPv4 address.')
  parts.push('-c', addr || '<address>')
  const port = num(f.port)
  if (port !== undefined && (Number.isNaN(port) || !Number.isInteger(port) || port < 1 || port > 65535)) errors.push('The port must be 1 to 65535.')
  parts.push('-p', String(port ?? 5201))
  if (f.protocol === 'udp') parts.push('-u')
  const rate = num(f.rateMbit)
  if (rate !== undefined && (Number.isNaN(rate) || rate < 0)) errors.push('The rate must be a number of Mbit/s, 0 or more.')
  else if (rate !== undefined && rate > 0) {
    if (Math.round(rate * 1000) < 1) errors.push('The rate is below 0.001 Mbit/s.')
    else {
      parts.push('-b', rateArg(rate))
      if (lim.bitrateLimit > 0 && rate > lim.bitrateLimit) errors.push(`The server limits one instance to ${lim.bitrateLimit} Mbit/s: a higher rate is cut off.`)
    }
  } else if (f.protocol === 'udp') errors.push('UDP needs a rate: without -b iperf3 sends only 1 Mbit/s.')
  if (f.direction === 'download') parts.push('-R')
  if (f.direction === 'bidir') parts.push('--bidir')
  const dur = num(f.duration)
  if (dur !== undefined) {
    if (Number.isNaN(dur) || !Number.isInteger(dur) || dur < 1) errors.push('The duration must be a whole number of seconds, 1 or more.')
    else {
      parts.push('-t', String(dur))
      if (lim.maxDuration > 0 && dur > lim.maxDuration) errors.push(`The server refuses tests longer than ${lim.maxDuration} seconds.`)
    }
  }
  const streams = num(f.streams)
  if (streams !== undefined) {
    if (Number.isNaN(streams) || !Number.isInteger(streams) || streams < 1 || streams > 128) errors.push('Streams must be 1 to 128.')
    else if (streams > 1) parts.push('-P', String(streams))
  }
  const len = num(f.length)
  if (len !== undefined) {
    const top = f.protocol === 'udp' ? 65507 : 1 << 20
    if (Number.isNaN(len) || !Number.isInteger(len) || len < 64 || len > top) errors.push(`The length must be 64 to ${top} bytes.`)
    else {
      parts.push('-l', String(len))
      if (f.protocol === 'udp' && len > 1472) warnings.push('A UDP length above 1472 bytes is fragmented on a 1500-byte path.')
    }
  }
  const iv = num(f.interval)
  if (iv !== undefined) {
    if (Number.isNaN(iv) || iv < 0.1 || iv > 60) errors.push('The interval must be 0.1 to 60 seconds.')
    else parts.push('-i', String(iv))
  }
  if (f.direction !== 'upload' && f.protocol === 'udp') warnings.push('For a UDP download or both-ways test, loss and jitter are measured by the phone: read them in the app.')
  if (f.protocol === 'tcp' && rate !== undefined && rate > 0) warnings.push('A TCP rate (-b) is an upper bound: TCP may run slower if the path is slower.')
  const command = parts.join(' ')
  return { command, tokens: explainCommand(command), errors, warnings }
}

/** The Run test form. */
export interface RunForm {
  ip: string
  port: string
  protocol: Proto
  direction: 'download' | 'upload'
  rateMbit: string
  duration: string
  streams: string
  length: string
}

export const EMPTY_RUN: RunForm = { ip: '', port: '5201', protocol: 'tcp', direction: 'download', rateMbit: '', duration: '10', streams: '1', length: '' }

/** runRequest validates the form against the core's limits and returns the API body. */
export function runRequest(f: RunForm, lim: IPerfRunLimits): { body?: IPerfRunRequest; errors: string[] } {
  const errors: string[] = []
  if (!f.ip) errors.push('Pick a connected UE.')
  const body: IPerfRunRequest = { ip: f.ip, protocol: f.protocol, direction: f.direction }
  const port = num(f.port)
  if (port !== undefined) {
    if (port !== undefined && (Number.isNaN(port) || !Number.isInteger(port) || port < 1 || port > 65535)) errors.push('The port must be 1 to 65535.')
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
  const dur = num(f.duration)
  if (dur !== undefined) {
    if (Number.isNaN(dur) || !Number.isInteger(dur) || dur < 1) errors.push('The duration must be a whole number of seconds, 1 or more.')
    else if (dur > lim.max_duration_s) errors.push(`The duration is above the limit of ${lim.max_duration_s} seconds.`)
    else body.duration_s = dur
  }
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

/** targetLabel is one line for a UE in the picker. */
export function targetLabel(t: IPerfTarget): string {
  const who = t.device_name || t.msisdn?.[0] || t.imsi
  return `${who} · ${t.dnn} · ${t.ip} · ${t.rat.toUpperCase()}`
}
