// Radio access, live: helpers for GET /core/ran (radios, UEs, sessions per
// data network), GET /core/ran/ues/{imsi} and the subscriber pages. Pure
// functions only (tested in ran.test.ts).
import type { Schemas } from './api.ts'

export type RANState = Schemas['RANState']
export type RANRadio = Schemas['RANRadio']
export type RANUE = Schemas['RANUE']
export type RANSession = Schemas['RANSession']
export type RANDNN = Schemas['RANDNN']

export type Rat = '4g' | '5g' | 'wifi'

/** RAT words, one set everywhere (badge, tips, headers). */
export const RAT: Record<Rat, { label: string; tone: 'info' | 'accent' | 'violet'; tip: string; radio: string; radios: string; core: string }> = {
  '4g': {
    label: '4G',
    tone: 'info',
    tip: 'LTE, through an eNodeB and the MME',
    radio: 'eNodeB',
    radios: 'eNodeBs',
    core: 'MME',
  },
  '5g': {
    label: '5G',
    tone: 'accent',
    tip: '5G NR standalone, through a gNodeB and the AMF',
    radio: 'gNodeB',
    radios: 'gNodeBs',
    core: 'AMF',
  },
  wifi: {
    label: 'VoWiFi',
    tone: 'violet',
    tip: 'Wi-Fi Calling through the ePDG over S2b: the phone reaches the core over any Wi-Fi or internet link, so there is no radio and no MME/AMF context',
    radio: 'ePDG',
    radios: 'ePDGs',
    core: 'SMF',
  },
}

export const ratOf = (r: string): Rat => (r === '5g' ? '5g' : r === 'wifi' ? 'wifi' : '4g')

/** ratTip is a RAT's badge tooltip; for Wi-Fi it names the ePDG. */
export function ratTip(rat: string, epdg?: string | null): string {
  const r = RAT[ratOf(rat)]
  if (ratOf(rat) === 'wifi') {
    return `Wi-Fi Calling through the ePDG${epdg ? ' ' + epdg : ''}; no radio. ${r.tip}.`
  }
  return r.tip
}

/** isWifi tells a Wi-Fi Calling (S2b) UE from an LTE/NR one. */
export const isWifi = (u: Pick<RANUE, 'rat'>) => u.rat === 'wifi'

/** wifiUEs are the UEs on Wi-Fi Calling, and wifiEPDG the ePDG they came through. */
export const wifiUEs = (ues: RANUE[] | null | undefined): RANUE[] => (ues ?? []).filter(isWifi)
export const wifiEPDG = (ues: RANUE[] | null | undefined): string => wifiUEs(ues).find((u) => u.epdg)?.epdg ?? ''

/** wifiSourceTip says how a session was recognised as Wi-Fi. */
export function wifiSourceTip(src: string | undefined | null): string {
  return src === 'smf'
    ? 'The SMF reported RAT type WLAN for the session (GTP-C Create Session Request on S2b).'
    : "Recognised by elimination: the SMF holds a 4G-style PDN connection that the MME has no bearer for, which is how a session from the ePDG looks (this core is too old to report the RAT type)."
}

/** plmnLabel turns the info API's "00101" (MCC then MNC) into "001-01";
 * mncDigits says how long the MNC is when the string is 6 digits long. */
export function plmnLabel(p: string | undefined | null): string {
  if (!p) return '—'
  const d = p.replace(/\D/g, '')
  if (d.length === 5) return `${d.slice(0, 3)}-${d.slice(3)}`
  if (d.length === 6) return `${d.slice(0, 3)}-${d.slice(3)}`
  return p
}

/** sliceLabel is "SST 1" or "1:000001". */
export function sliceLabel(sst: number, sd?: string | null): string {
  const x = (sd ?? '').toLowerCase()
  return x && x !== 'ffffff' ? `${sst}:${x}` : `SST ${sst}`
}

/** tacLabel shows a TAC in decimal with its hex form (how radios show it). */
export function tacLabel(tac: number, rat: Rat): string {
  const hex = tac.toString(16).padStart(rat === '5g' ? 6 : 4, '0')
  return `${tac} (0x${hex})`
}

/** radioLabel names a radio: its setup name, else "eNB 264040". */
export function radioLabel(r: Pick<RANRadio, 'name' | 'id' | 'rat'>): string {
  if (r.name) return r.name
  return `${r.rat === '5g' ? 'gNB' : 'eNB'} ${r.id}`
}

/** radioName is the RAN node's own name (an eNodeB's from its S1 Setup, a
 * gNodeB's from its NG Setup), or null when it sent none. The same rule for
 * 4G and 5G: the name column never shows a made-up name. */
export const radioName = (r: Pick<RANRadio, 'name'>): string | null => r.name?.trim() || null

/** radioIDTag is the node ID as radios print it, "eNB 0x32 / 50" or
 * "gNB 0x1e240 / 123456": the kind, hex, then decimal; the same for both. */
export const radioIDTag = (r: Pick<RANRadio, 'id' | 'rat'>) => `${r.rat === '5g' ? 'gNB' : 'eNB'} 0x${r.id.toString(16)} / ${r.id}`

/** radioIDHex is the radio ID as radios print it. */
export const radioIDHex = (id: number) => `0x${id.toString(16)}`

/** mmWord is a sentence-case reading of the EMM/5GMM state. */
export function mmWord(rat: Rat, mm: string): string {
  switch (mm) {
    case 'registered':
      return rat === '5g' ? 'registered' : 'attached'
    case 'deregistered':
      return rat === '5g' ? 'deregistered' : 'detached'
    case 'authentication':
      return 'authenticating'
    case 'security_mode':
      return 'security mode'
    case 'initial_context_setup':
      return 'setting up'
    case 'ue_context_will_remove':
      return 'leaving'
    case 'exception':
      return 'exception'
    case 'unknown':
      return 'sessions only'
    default:
      return mm || 'unknown'
  }
}

export type UETone = 'ok' | 'warn' | 'neutral' | 'info'

/** ueState is the one-word live state of a UE and its tone: attached and
 * connected (ok), attached and idle (info), in a procedure (warn). */
export function ueState(u: Pick<RANUE, 'rat' | 'mm_state' | 'connected'>): { word: string; tone: UETone; tip: string } {
  const rat = ratOf(u.rat)
  const core = RAT[rat].core
  if (rat === 'wifi') {
    return {
      word: 'connected',
      tone: 'ok',
      tip: 'The phone has a session at the SMF that came in through the ePDG (S2b): it is on Wi-Fi Calling. There is no radio or MME/AMF state for it.',
    }
  }
  if (u.mm_state === 'registered') {
    return u.connected
      ? {
          word: `${mmWord(rat, u.mm_state)} · connected`,
          tone: 'ok',
          tip: `The ${core} holds the UE ${rat === '5g' ? 'RM-REGISTERED' : 'EMM-REGISTERED'} with a signalling connection through a radio now (${rat === '5g' ? 'CM' : 'ECM'}-CONNECTED).`,
        }
      : {
          word: `${mmWord(rat, u.mm_state)} · idle`,
          tone: 'info',
          tip: `The ${core} holds the UE ${rat === '5g' ? 'RM-REGISTERED' : 'EMM-REGISTERED'} without a signalling connection (${rat === '5g' ? 'CM' : 'ECM'}-IDLE): it keeps its sessions and is paged when data arrives for it.`,
        }
  }
  if (u.mm_state === 'unknown') {
    return {
      word: 'sessions only',
      tone: 'warn',
      tip: `The SMF has sessions for this IMSI but the ${core} didn't report the UE (its info API didn't answer).`,
    }
  }
  return {
    word: mmWord(rat, u.mm_state),
    tone: u.mm_state === 'deregistered' ? 'neutral' : 'warn',
    tip: `The ${core}'s state for the UE is ${u.mm_state.replace(/_/g, ' ')}: it is in the middle of a procedure or leaving.`,
  }
}

/** uesByIMSI indexes the live UEs (a UE on 4G and 5G appears twice). */
export function uesByIMSI(ues: RANUE[] | null | undefined): Map<string, RANUE[]> {
  const m = new Map<string, RANUE[]>()
  for (const u of ues ?? []) {
    const l = m.get(u.imsi)
    if (l) l.push(u)
    else m.set(u.imsi, [u])
  }
  return m
}

/** ueIPs lists the UE's addresses as "dnn ip" pairs. */
export function ueIPs(u: Pick<RANUE, 'sessions'>): { dnn: string; ip: string }[] {
  const out: { dnn: string; ip: string }[] = []
  for (const s of u.sessions ?? []) {
    if (s.ipv4) out.push({ dnn: s.dnn, ip: s.ipv4 })
    if (s.ipv6) out.push({ dnn: s.dnn, ip: s.ipv6 })
  }
  return out
}

/** liveStatus is the short pill for a UE context in the Subscribers list:
 * "Attached" (4G) or "Registered" (5G) while connected, "Idle" without a
 * signalling connection, "Wi-Fi" for an ePDG session, else the core's own
 * word. No context at all reads "Detached". */
export function liveStatus(u: Pick<RANUE, 'rat' | 'mm_state' | 'connected'> | undefined): { label: string; tone: 'ok' | 'info' | 'warn' | 'neutral' } {
  if (!u) return { label: 'Detached', tone: 'neutral' }
  const rat = ratOf(u.rat)
  if (rat === 'wifi') return { label: 'Wi-Fi', tone: 'ok' }
  if (u.mm_state === 'registered') {
    const w = rat === '5g' ? 'Registered' : 'Attached'
    return u.connected ? { label: w, tone: 'ok' } : { label: 'Idle', tone: 'info' }
  }
  const st = ueState(u)
  const w = mmWord(rat, u.mm_state)
  return { label: w.charAt(0).toUpperCase() + w.slice(1), tone: st.tone === 'ok' ? 'ok' : st.tone }
}

/** liveSessions flattens the contexts' sessions into one line each (APN,
 * IPv4 first then IPv6), without repeats across contexts or sessions that
 * hold no address yet. */
export function liveSessions(ues: Pick<RANUE, 'sessions'>[]): { dnn: string; ipv4: string; ipv6: string }[] {
  const seen = new Set<string>()
  const out: { dnn: string; ipv4: string; ipv6: string }[] = []
  for (const u of ues) {
    for (const s of u.sessions ?? []) {
      if (!s.ipv4 && !s.ipv6) continue
      const k = `${s.dnn.toLowerCase()}|${s.ipv4}|${s.ipv6}`
      if (seen.has(k)) continue
      seen.add(k)
      out.push({ dnn: s.dnn, ipv4: s.ipv4, ipv6: s.ipv6 })
    }
  }
  return out
}

/** sinceTip explains where a "since" time comes from. */
export function sinceTip(src: string | undefined | null, what: 'radio' | 'ue', core: string): string {
  if (core === 'SMF') {
    return src === 'observed'
      ? 'When EasyOpen5GS first saw the session in the SMF (it looks every 10 seconds); the SMF does not date S2b sessions.'
      : 'Not known yet: EasyOpen5GS records it when the SMF reports the session.'
  }
  const ev = what === 'radio' ? 'connected' : 'attached or registered'
  switch (src) {
    case 'log':
      return `When it ${ev}: the ${core}'s log line for it.`
    case 'observed':
      return `When EasyOpen5GS first saw it in the ${core}'s list (it looks every 10 seconds).`
    case 'nf_start':
      return `The ${core}'s log has no line for it, so this is the ${core}'s start: it ${ev} at some point after.`
    default:
      return `Not known yet: EasyOpen5GS records it when the ${core} reports it.`
  }
}

/** ciphering warns about null ciphering (nea0/eea0: the radio and NAS
 * traffic is readable). */
export function nullCiphering(alg: string | undefined | null): boolean {
  return /^(nea|eea)0$/i.test(alg ?? '')
}

/** fmtBps shows a rate in bit/s with a unit. */
export function fmtBps(bps: number | undefined | null): string {
  if (bps === undefined || bps === null || bps <= 0) return '—'
  const u = ['bit/s', 'kbit/s', 'Mbit/s', 'Gbit/s', 'Tbit/s']
  let v = bps
  let i = 0
  while (v >= 1000 && i < u.length - 1) {
    v /= 1000
    i++
  }
  return `${Number.isInteger(v) ? v : v.toFixed(1)} ${u[i]}`
}

/** sourcesDown lists the info API lists that didn't answer, as
 * "MME /ue-info: connection refused". */
export function sourcesDown(st: Pick<RANState, 'sources'> | undefined): string[] {
  return (st?.sources ?? []).filter((s) => !s.ok).map((s) => `${s.nf.toUpperCase()} ${s.path}: ${s.error || 'no answer'}`)
}

/** radioUEs lists the UEs a radio serves now. */
export function radioUEs(r: Pick<RANRadio, 'rat' | 'id'>, ues: RANUE[] | null | undefined): RANUE[] {
  return (ues ?? []).filter((u) => u.rat === r.rat && u.radio_id === r.id && r.id !== 0)
}

/** dnnLive finds a data network's live figures (names compare without case). */
export function dnnLive(dnns: RANDNN[] | null | undefined, name: string): RANDNN | undefined {
  return (dnns ?? []).find((d) => d.dnn.toLowerCase() === name.toLowerCase())
}

/** poolSize is how many UE addresses an IPv4 pool holds (network, gateway
 * and broadcast excluded); 0 when it isn't IPv4 CIDR. */
export function poolSize(cidr: string): number {
  const m = /^\s*(\d+)\.(\d+)\.(\d+)\.(\d+)\/(\d+)\s*$/.exec(cidr)
  if (!m) return 0
  const bits = Number(m[5])
  if (bits < 0 || bits > 32) return 0
  const n = 2 ** (32 - bits)
  return Math.max(0, n - 3)
}
