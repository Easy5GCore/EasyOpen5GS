// Pure helpers for the subscriber pages: the editable form (every field of
// an Open5GS 2.8 subscriber), its checks, the body POST/PUT /subscribers
// take, the profile templates, the SIM generator and CSV. Tested by
// subscribers.test.ts.
import type { Schemas, Subscriber, SubscriberInput } from './api.ts'

export type Bitrate = Schemas['Bitrate']
export type AMBR = Schemas['AMBR']
export type PCCRule = Schemas['PCCRule']
export type PCCFlow = Schemas['PCCFlow']
export type SubscriberSummary = Schemas['SubscriberSummary']

/* ---------- Bit rates ---------- */

/** Open5GS's units (lib/core/ogs-3gpp-types.h): value × 1000^unit bit/s. */
export const UNITS = [
  { value: 0, label: 'bps' },
  { value: 1, label: 'Kbps' },
  { value: 2, label: 'Mbps' },
  { value: 3, label: 'Gbps' },
  { value: 4, label: 'Tbps' },
] as const

export const rate = (value: number, unit = 2): Bitrate => ({ value, unit })
export const ambr = (ul: Bitrate, dl: Bitrate = ul): AMBR => ({ uplink: { ...ul }, downlink: { ...dl } })
export const zeroAMBR = (): AMBR => ambr(rate(0, 2))

/** rateOfMbps is a Mbps figure as an Open5GS rate (whole Mbps, else Kbps). */
export function rateOfMbps(m: number): Bitrate {
  if (Number.isInteger(m)) return m >= 1000 && m % 1000 === 0 ? rate(m / 1000, 3) : rate(m, 2)
  return rate(Math.round(m * 1000), 1)
}

/** ambrOf reads a rate pair, falling back to the older Mbps fields. */
export function ambrOf(x: { ambr?: AMBR | null; ambr_ul_mbps?: number; ambr_dl_mbps?: number }): AMBR {
  if (x.ambr?.uplink && x.ambr?.downlink) return structuredClone(x.ambr)
  return ambr(rateOfMbps(x.ambr_ul_mbps ?? 1000), rateOfMbps(x.ambr_dl_mbps ?? 1000))
}

/** A rate as people read it: "1 Gbps", "512 Kbps". */
export function fmtRate(b?: Bitrate): string {
  if (!b) return '—'
  return `${b.value.toLocaleString()} ${UNITS[b.unit]?.label ?? '?'}`
}

/** Bits per second (for sorting and comparing). */
export const bps = (b: Bitrate) => b.value * 1000 ** b.unit

export function checkRate(b: Bitrate, positive: boolean): string {
  if (!Number.isInteger(b.value) || b.value < 0 || b.value > 2147483647) return 'A whole number up to 2147483647.'
  if (b.unit < 0 || b.unit > 4) return 'Pick a unit.'
  if (positive && b.value === 0) return 'Must be more than 0.'
  return ''
}

/* ---------- Subscription values (TS 29.272) ---------- */

export const STATUS = [
  { value: 0, label: 'Service granted', help: 'The SIM may attach and use every service its profile allows.' },
  {
    value: 1,
    label: 'Operator determined barring',
    help: 'The SIM is restricted by the barring bits below (TS 29.272 7.3.30). With no bit set it still attaches.',
  },
] as const

export const ACCESS_MODE = [
  { value: 0, label: 'Packet and circuit', help: 'Data, plus voice and SMS by circuit-switched fallback (CSFB, to a 2G/3G network) where the network offers it.' },
  { value: 2, label: 'Only packet', help: 'Data only. The MME answers an attach as "EPS only" (4G data, no circuit-switched fallback and no SMS over SGs, the MME-to-MSC link).' },
] as const

/** Operator-Determined-Barring bits (TS 29.272 7.3.30). */
export const ODB_BITS = [
  { bit: 0, label: 'All packet oriented services barred', help: 'No data at all: attach is refused.' },
  { bit: 1, label: 'Roamer access HPLMN-AP barred', help: 'When roaming, no sessions to APNs of the home network.' },
  { bit: 2, label: 'Roamer access to VPLMN-AP barred', help: 'When roaming, no sessions to APNs of the visited network.' },
  { bit: 3, label: 'All outgoing calls barred', help: 'Circuit-switched outgoing calls (sent to the MSC; Open5GS carries the bit only).' },
  { bit: 4, label: 'All outgoing international calls barred', help: 'Circuit-switched (carried only).' },
  { bit: 5, label: 'Outgoing international calls except to the home country barred', help: 'Circuit-switched (carried only).' },
  { bit: 6, label: 'All outgoing inter-zonal calls barred', help: 'Circuit-switched (carried only).' },
  { bit: 7, label: 'Outgoing inter-zonal calls except to the home country barred', help: 'Circuit-switched (carried only).' },
  { bit: 8, label: 'Outgoing international except home country, and inter-zonal, barred', help: 'Circuit-switched (carried only).' },
] as const

/** Access-Restriction-Data bits (TS 29.272 7.3.31): radio accesses the SIM may NOT use. */
export const ARD_BITS = [
  { bit: 0, label: 'UTRAN (3G) not allowed' },
  { bit: 1, label: 'GERAN (2G) not allowed' },
  { bit: 2, label: 'GAN not allowed' },
  { bit: 3, label: 'I-HSPA-Evolution not allowed' },
  { bit: 4, label: 'WB-E-UTRAN (LTE) not allowed' },
  { bit: 5, label: 'Handover to non-3GPP access not allowed' },
  { bit: 6, label: 'NB-IoT not allowed' },
  { bit: 7, label: 'Enhanced coverage not allowed' },
  { bit: 8, label: 'NR as secondary RAT in E-UTRAN not allowed' },
  { bit: 9, label: 'Unlicensed spectrum as secondary RAT not allowed' },
  { bit: 10, label: 'NR in 5GS not allowed' },
  { bit: 11, label: 'LTE-M not allowed' },
] as const

export const hasBit = (mask: number, bit: number) => ((mask >>> bit) & 1) === 1
export const setBit = (mask: number, bit: number, on: boolean) => (on ? mask | (1 << bit) : mask & ~(1 << bit)) >>> 0

export const SESSION_TYPES = [
  { value: 1, label: 'IPv4' },
  { value: 2, label: 'IPv6' },
  { value: 3, label: 'IPv4v6' },
] as const

/** The standardized QCI / 5QI values (TS 23.203 6.1.7, TS 23.501 5.7.4). */
export const QCIS: { value: number; gbr: boolean; label: string }[] = [
  { value: 1, gbr: true, label: 'Conversational voice' },
  { value: 2, gbr: true, label: 'Conversational video (live)' },
  { value: 3, gbr: true, label: 'Real-time gaming, V2X' },
  { value: 4, gbr: true, label: 'Non-conversational video (buffered)' },
  { value: 65, gbr: true, label: 'Mission-critical push-to-talk voice' },
  { value: 66, gbr: true, label: 'Non mission-critical push-to-talk voice' },
  { value: 67, gbr: true, label: 'Mission-critical video' },
  { value: 75, gbr: true, label: 'V2X messages (4G)' },
  { value: 71, gbr: true, label: 'Live uplink streaming' },
  { value: 72, gbr: true, label: 'Live uplink streaming' },
  { value: 73, gbr: true, label: 'Live uplink streaming' },
  { value: 74, gbr: true, label: 'Live uplink streaming' },
  { value: 76, gbr: true, label: 'Live uplink streaming' },
  { value: 5, gbr: false, label: 'IMS signalling' },
  { value: 6, gbr: false, label: 'Video (buffered), TCP apps, premium' },
  { value: 7, gbr: false, label: 'Voice, live video, interactive gaming' },
  { value: 8, gbr: false, label: 'Video (buffered), TCP apps' },
  { value: 9, gbr: false, label: 'Default bearer: internet' },
  { value: 69, gbr: false, label: 'Mission-critical signalling' },
  { value: 70, gbr: false, label: 'Mission-critical data' },
  { value: 79, gbr: false, label: 'V2X messages' },
  { value: 80, gbr: false, label: 'Low-latency eMBB, AR' },
  { value: 82, gbr: true, label: 'Delay-critical GBR: discrete automation' },
  { value: 83, gbr: true, label: 'Delay-critical GBR: discrete automation' },
  { value: 84, gbr: true, label: 'Delay-critical GBR: intelligent transport' },
  { value: 85, gbr: true, label: 'Delay-critical GBR: electricity distribution' },
  { value: 86, gbr: true, label: 'Delay-critical GBR: V2X' },
]

export const qciLabel = (q: number) => QCIS.find((x) => x.value === q)?.label ?? 'non-standard'

/** The standardized slice/service types (TS 23.501 5.15.2.2). */
export const SSTS: Record<number, string> = { 1: 'eMBB', 2: 'URLLC', 3: 'MIoT', 4: 'V2X', 5: 'HMTC' }

/* ---------- The form ---------- */

export interface FlowForm {
  direction: number
  description: string
}

export interface PCCForm {
  key: string
  qci: number
  arp_priority: number
  arp_capability: number
  arp_vulnerability: number
  mbr: AMBR
  gbr: AMBR
  flows: FlowForm[]
}

export interface SessionForm {
  key: string
  dnn: string
  type: number
  qci: number
  arp_priority: number
  arp_capability: number
  arp_vulnerability: number
  ambr: AMBR
  static_ipv4: string
  static_ipv6: string
  smf_ipv4: string
  smf_ipv6: string
  /** One network per line or comma-separated. */
  ipv4_framed_routes: string
  ipv6_framed_routes: string
  lbo_roaming_allowed: boolean
  pcc_rules: PCCForm[]
}

export interface SliceForm {
  key: string
  sst: number
  sd: string
  default: boolean
  sessions: SessionForm[]
}

export interface SubForm {
  imsi: string
  /** Comma-separated (Open5GS keeps two). */
  msisdn: string
  imeisv: string
  k: string
  /** OPc, or OP when useOp is set. */
  opc: string
  useOp: boolean
  amf: string
  /** The SQN as text; sent only when it differs from sqnStored. */
  sqn: string
  sqnStored: string
  ambr: AMBR
  subscriber_status: number
  network_access_mode: number
  operator_determined_barring: number
  subscribed_rau_tau_timer: number
  access_restriction_data: number
  slices: SliceForm[]
}

let seq = 0
/** newKey is a React key for a list item of the form. */
export const newKey = (p: string) => `${p}${++seq}`

/** The server's session defaults (GET /subscribers/session-defaults): per
 * DNN of the core plan, its purpose and what a new session gets. The API and
 * the CSV import apply the same values to fields a session leaves out. */
export type ServerSessionDefault = {
  type: number
  qci: number
  arp_priority: number
  arp_capability: number
  arp_vulnerability: number
  ambr: AMBR
}
export type ServerSessionDefaults = {
  default: ServerSessionDefault
  dnns: Record<string, { purpose: string; session: ServerSessionDefault }>
}

let serverDefaults: ServerSessionDefaults | undefined
/** setServerSessionDefaults installs the server's defaults (useCoreOffer). */
export function setServerSessionDefaults(d: ServerSessionDefaults | undefined) {
  serverDefaults = d
}

/** sessionDefaultOf is the server's defaults for dnn, when loaded. */
function sessionDefaultOf(dnn: string): { purpose: string; session: ServerSessionDefault } | undefined {
  if (!serverDefaults) return undefined
  const k = Object.keys(serverDefaults.dnns).find((n) => n.toLowerCase() === dnn.toLowerCase())
  if (k) return serverDefaults.dnns[k]
  if (dnn.toLowerCase() === 'ims') return undefined // the built-in IMS values below
  return { purpose: '', session: serverDefaults.default }
}

export function sessionDefaults(dnn: string, ue: AMBR = ambr(rate(1, 3))): SessionForm {
  const srv = sessionDefaultOf(dnn)
  const ims = srv ? srv.purpose === 'ims' : dnn.toLowerCase() === 'ims'
  return {
    key: newKey('s'),
    dnn,
    type: srv?.session.type ?? 3,
    qci: srv?.session.qci ?? (ims ? 5 : 9),
    arp_priority: srv?.session.arp_priority ?? (ims ? 1 : 8),
    arp_capability: srv?.session.arp_capability ?? 1,
    arp_vulnerability: srv?.session.arp_vulnerability ?? 1,
    // Data sessions follow the UE-AMBR the form holds; IMS signalling has its own.
    ambr: ims ? structuredClone(srv?.session.ambr ?? ambr(rate(10, 2))) : structuredClone(ue),
    static_ipv4: '',
    static_ipv6: '',
    smf_ipv4: '',
    smf_ipv6: '',
    ipv4_framed_routes: '',
    ipv6_framed_routes: '',
    lbo_roaming_allowed: false,
    pcc_rules: [],
  }
}

export function pccDefaults(): PCCForm {
  return {
    key: newKey('p'),
    qci: 1,
    arp_priority: 2,
    arp_capability: 2,
    arp_vulnerability: 1,
    mbr: ambr(rate(128, 1)),
    gbr: ambr(rate(128, 1)),
    flows: [
      { direction: 1, description: 'permit out udp from any 1-65535 to any 1-65535' },
      { direction: 2, description: 'permit out udp from any 1-65535 to any 1-65535' },
    ],
  }
}

export function sliceDefaults(sst = 1, sd = '', dnns: string[] = ['internet'], ue?: AMBR): SliceForm {
  return { key: newKey('l'), sst, sd, default: true, sessions: dnns.map((d) => sessionDefaults(d, ue)) }
}

export function emptyForm(dnns: string[], slice = { sst: 1, sd: '' }): SubForm {
  const ue = ambr(rate(1, 3))
  const first = dnns.includes('internet') ? 'internet' : dnns[0] ?? 'internet'
  return {
    imsi: '',
    msisdn: '',
    imeisv: '',
    k: '',
    opc: '',
    useOp: false,
    amf: '8000',
    sqn: '',
    sqnStored: '',
    ambr: ue,
    subscriber_status: 0,
    network_access_mode: 0,
    operator_determined_barring: 0,
    subscribed_rau_tau_timer: 12,
    access_restriction_data: 32,
    slices: [sliceDefaults(slice.sst, slice.sd, [first], ue)],
  }
}

const lines = (l?: string[] | null) => (l ?? []).join('\n')
const unlines = (s: string) =>
  s
    .split(/[\s,;]+/)
    .map((x) => x.trim())
    .filter(Boolean)

/** formFrom turns a stored subscriber into the form; keys start empty (= keep). */
export function formFrom(s: Subscriber): SubForm {
  return {
    imsi: s.imsi,
    msisdn: (s.msisdn ?? []).join(', '),
    imeisv: s.imeisv ?? '',
    k: '',
    opc: '',
    useOp: s.has_op && !s.has_opc,
    amf: s.amf || '8000',
    sqn: String(s.sqn ?? ''),
    sqnStored: String(s.sqn ?? ''),
    ambr: ambrOf(s),
    subscriber_status: s.subscriber_status ?? 0,
    network_access_mode: s.network_access_mode ?? 0,
    operator_determined_barring: s.operator_determined_barring ?? 0,
    subscribed_rau_tau_timer: s.subscribed_rau_tau_timer ?? 12,
    access_restriction_data: s.access_restriction_data ?? 32,
    slices: (s.slices ?? []).map((sl, i) => ({
      key: `l${i}`,
      sst: sl.sst,
      sd: sl.sd ?? '',
      default: sl.default ?? i === 0,
      sessions: (sl.sessions ?? []).map((x, j) => ({
        key: `s${i}.${j}`,
        dnn: x.dnn,
        type: x.type || 3,
        qci: x.qci || 9,
        arp_priority: x.arp_priority || 8,
        arp_capability: x.arp_capability || 1,
        arp_vulnerability: x.arp_vulnerability || 1,
        ambr: ambrOf(x),
        static_ipv4: x.static_ipv4 ?? '',
        static_ipv6: x.static_ipv6 ?? '',
        smf_ipv4: x.smf_ipv4 ?? '',
        smf_ipv6: x.smf_ipv6 ?? '',
        ipv4_framed_routes: lines(x.ipv4_framed_routes),
        ipv6_framed_routes: lines(x.ipv6_framed_routes),
        lbo_roaming_allowed: !!x.lbo_roaming_allowed,
        pcc_rules: (x.pcc_rules ?? []).map((r, k) => ({
          key: `p${i}.${j}.${k}`,
          qci: r.qci,
          arp_priority: r.arp_priority ?? 0,
          arp_capability: r.arp_capability ?? 0,
          arp_vulnerability: r.arp_vulnerability ?? 0,
          mbr: structuredClone(r.mbr ?? zeroAMBR()),
          gbr: structuredClone(r.gbr ?? zeroAMBR()),
          flows: (r.flows ?? []).map((f) => ({ direction: f.direction, description: f.description })),
        })),
      })),
    })),
  }
}

/** profileOf copies a subscriber's profile into a new form: everything but
 * the SIM's identity, keys and per-SIM addresses. */
export function profileOf(s: Subscriber): SubForm {
  const f = formFrom(s)
  f.imsi = ''
  f.msisdn = ''
  f.imeisv = ''
  f.useOp = false
  f.amf = s.amf || '8000'
  f.sqn = ''
  f.sqnStored = ''
  for (const sl of f.slices) {
    sl.key = newKey('l')
    for (const x of sl.sessions) {
      x.key = newKey('s')
      x.static_ipv4 = ''
      x.static_ipv6 = ''
      x.ipv4_framed_routes = ''
      x.ipv6_framed_routes = ''
    }
  }
  return f
}

/** toInput is the body POST /subscribers and PUT /subscribers/{imsi} take.
 * Every field is explicit, so what the form shows is what is stored; the
 * SQN is sent only when edited (the HSS/UDM advances it on every
 * authentication). */
export function toInput(f: SubForm, creating = false): SubscriberInput {
  const key = f.opc.trim().toLowerCase()
  const sqn = f.sqn.trim()
  const body: SubscriberInput = {
    imsi: f.imsi.trim(),
    msisdn: unlines(f.msisdn).map((m) => m.replace(/^\+/, '')),
    k: f.k.trim().toLowerCase(),
    opc: f.useOp ? '' : key,
    op: f.useOp ? key : '',
    amf: f.amf.trim() || '8000',
    ambr: structuredClone(f.ambr),
    subscriber_status: f.subscriber_status,
    network_access_mode: f.network_access_mode,
    operator_determined_barring: f.operator_determined_barring,
    subscribed_rau_tau_timer: f.subscribed_rau_tau_timer,
    access_restriction_data: f.access_restriction_data,
    slices: f.slices.map((sl) => ({
      sst: sl.sst,
      sd: sl.sd.trim().toLowerCase(),
      default: sl.default,
      sessions: sl.sessions.map((x) => ({
        dnn: x.dnn.trim(),
        type: x.type,
        qci: x.qci,
        arp_priority: x.arp_priority,
        arp_capability: x.arp_capability,
        arp_vulnerability: x.arp_vulnerability,
        ambr: structuredClone(x.ambr),
        static_ipv4: x.static_ipv4.trim(),
        static_ipv6: x.static_ipv6.trim(),
        smf_ipv4: x.smf_ipv4.trim(),
        smf_ipv6: x.smf_ipv6.trim(),
        ipv4_framed_routes: unlines(x.ipv4_framed_routes),
        ipv6_framed_routes: unlines(x.ipv6_framed_routes),
        lbo_roaming_allowed: x.lbo_roaming_allowed,
        pcc_rules: x.pcc_rules.map((r) => ({
          qci: r.qci,
          arp_priority: r.arp_priority,
          arp_capability: r.arp_capability,
          arp_vulnerability: r.arp_vulnerability,
          mbr: structuredClone(r.mbr),
          gbr: structuredClone(r.gbr),
          flows: r.flows.map((fl) => ({ direction: fl.direction, description: fl.description.trim().replace(/\s+/g, ' ') })),
        })),
      })),
    })),
  }
  if (creating) {
    if (f.imeisv.trim()) body.imeisv = f.imeisv.trim()
    if (sqn) body.sqn = Number(sqn)
  } else {
    body.imeisv = f.imeisv.trim()
    if (sqn !== f.sqnStored) body.sqn = Number(sqn || '0')
  }
  return body
}

const hex32 = /^[0-9a-fA-F]{32}$/
const ipv4 = /^(25[0-5]|2[0-4]\d|1?\d?\d)(\.(25[0-5]|2[0-4]\d|1?\d?\d)){3}$/

export function isIPv4(s: string) {
  return ipv4.test(s)
}

export function isIPv6(s: string) {
  if (!s.includes(':') || !/^[0-9a-fA-F:.]+$/.test(s)) return false
  const parts = s.split('::')
  if (parts.length > 2) return false
  const groups = (x: string) => (x ? x.split(':') : [])
  const all = [...groups(parts[0]), ...groups(parts[1] ?? '')]
  const tail = all[all.length - 1]
  const v4tail = tail && tail.includes('.') ? (isIPv4(tail) ? 2 : -99) : 0
  const hex = all.filter((g) => !g.includes('.'))
  if (v4tail < 0 || hex.some((g) => !/^[0-9a-fA-F]{1,4}$/.test(g))) return false
  const n = hex.length + v4tail
  return parts.length === 2 ? n < 8 : n === 8
}

export function isPrefix(s: string, v4: boolean) {
  const [a, l, extra] = s.split('/')
  if (extra !== undefined || l === undefined || !/^\d{1,3}$/.test(l)) return false
  const n = Number(l)
  return v4 ? isIPv4(a) && n <= 32 : isIPv6(a) && n <= 128
}

/**
 * checkForm returns a message per field ('' keys left out); field paths
 * look like "slices.0.sessions.1.dnn". Keys are needed when creating;
 * when editing, empty keys keep the stored ones.
 */
export function checkForm(f: SubForm, creating: boolean): Record<string, string> {
  const e: Record<string, string> = {}
  if (!/^\d{6,15}$/.test(f.imsi.trim())) e.imsi = 'IMSI is 6 to 15 digits: MCC + MNC + the SIM number (MSIN).'
  const ms = unlines(f.msisdn)
  if (ms.length > 2) e.msisdn = 'Open5GS keeps at most two numbers per SIM.'
  for (const m of ms) {
    if (!/^\+?\d{3,15}$/.test(m)) {
      e.msisdn = `${m} is not a phone number (3 to 15 digits).`
      break
    }
  }
  if (f.imeisv.trim() && !/^\d{14,16}$/.test(f.imeisv.trim())) e.imeisv = 'IMEISV is 16 digits (IMEI without its check digit, plus a 2-digit software version).'
  if ((creating || f.k) && !hex32.test(f.k.trim())) e.k = 'K is 32 hexadecimal characters (128 bits), as printed on the SIM sheet.'
  if ((creating || f.opc) && !hex32.test(f.opc.trim())) e.opc = `${f.useOp ? 'OP' : 'OPc'} is 32 hexadecimal characters.`
  if (!/^[0-9a-fA-F]{4}$/.test(f.amf.trim() || '8000')) e.amf = 'AMF is 4 hexadecimal characters; 8000 is the usual value.'
  if (f.sqn.trim() && (!/^\d{1,15}$/.test(f.sqn.trim()) || Number(f.sqn) > 2 ** 48 - 1)) e.sqn = 'SQN is a whole number below 2^48.'
  for (const d of ['uplink', 'downlink'] as const) {
    const m = checkRate(f.ambr[d], true)
    if (m) e[`ambr.${d}`] = m
  }
  if (!Number.isInteger(f.subscribed_rau_tau_timer) || f.subscribed_rau_tau_timer < 0 || f.subscribed_rau_tau_timer > 35791394)
    e.subscribed_rau_tau_timer = 'Minutes, 0 to 35791394.'
  if (f.slices.length === 0) e.slices = 'Add at least one slice with a data network, or the SIM cannot get a session.'
  if (f.slices.length > 8) e.slices = 'Open5GS supports at most 8 slices per SIM.'
  const seen = new Set<string>()
  f.slices.forEach((sl, i) => {
    const p = `slices.${i}`
    if (!Number.isInteger(sl.sst) || sl.sst < 1 || sl.sst > 255) e[`${p}.sst`] = 'SST is 1 to 255 (1 = ordinary mobile broadband).'
    if (sl.sd && !/^[0-9a-fA-F]{6}$/.test(sl.sd.trim())) e[`${p}.sd`] = 'SD is empty or 6 hexadecimal characters.'
    const k = sliceLabel(sl.sst, sl.sd.trim().toLowerCase())
    if (seen.has(k)) e[`${p}.sst`] = `Slice ${k} is listed twice.`
    seen.add(k)
    if (sl.sessions.length === 0) e[`${p}.sessions`] = 'Add at least one data network to this slice.'
    if (sl.sessions.length > 4) e[`${p}.sessions`] = 'Open5GS supports at most 4 data networks per slice.'
    const dnns = new Set<string>()
    sl.sessions.forEach((x, j) => {
      const q = `${p}.sessions.${j}`
      const dnn = x.dnn.trim()
      if (!dnn) e[`${q}.dnn`] = 'Name the data network (APN), e.g. internet.'
      else if (/[\s/\\$]/.test(dnn) || dnn.length > 100) e[`${q}.dnn`] = 'Letters, digits, "-" and "." only.'
      else if (dnns.has(dnn.toLowerCase())) e[`${q}.dnn`] = `${dnn} is listed twice in this slice.`
      dnns.add(dnn.toLowerCase())
      if (!Number.isInteger(x.qci) || x.qci < 1 || x.qci > 255) e[`${q}.qci`] = 'QCI/5QI is 1 to 255; 9 is ordinary internet traffic.'
      if (!Number.isInteger(x.arp_priority) || x.arp_priority < 1 || x.arp_priority > 15) e[`${q}.arp_priority`] = 'ARP priority is 1 (highest) to 15 (lowest).'
      for (const d of ['uplink', 'downlink'] as const) {
        const m = checkRate(x.ambr[d], true)
        if (m) e[`${q}.ambr.${d}`] = m
      }
      if (x.static_ipv4.trim() && !isIPv4(x.static_ipv4.trim())) e[`${q}.static_ipv4`] = `${x.static_ipv4} is not an IPv4 address.`
      if (x.static_ipv6.trim() && !isIPv6(x.static_ipv6.trim())) e[`${q}.static_ipv6`] = `${x.static_ipv6} is not an IPv6 address.`
      if (x.smf_ipv4.trim() && !isIPv4(x.smf_ipv4.trim())) e[`${q}.smf_ipv4`] = `${x.smf_ipv4} is not an IPv4 address.`
      if (x.smf_ipv6.trim() && !isIPv6(x.smf_ipv6.trim())) e[`${q}.smf_ipv6`] = `${x.smf_ipv6} is not an IPv6 address.`
      for (const [field, v4] of [['ipv4_framed_routes', true], ['ipv6_framed_routes', false]] as const) {
        const rs = unlines(x[field])
        const bad = rs.find((r) => !isPrefix(r, v4))
        if (rs.length > 8) e[`${q}.${field}`] = 'At most 8 networks.'
        else if (bad) e[`${q}.${field}`] = `${bad} is not an ${v4 ? 'IPv4' : 'IPv6'} network (address/length).`
      }
      if (x.pcc_rules.length > 8) e[`${q}.pcc_rules`] = 'At most 8 PCC rules.'
      x.pcc_rules.forEach((r, k) => {
        const rp = `${q}.pcc_rules.${k}`
        if (!Number.isInteger(r.qci) || r.qci < 1 || r.qci > 255) e[`${rp}.qci`] = 'QCI/5QI is 1 to 255.'
        if (r.arp_priority < 0 || r.arp_priority > 15) e[`${rp}.arp_priority`] = 'ARP priority is 1 to 15.'
        for (const b of ['mbr', 'gbr'] as const)
          for (const d of ['uplink', 'downlink'] as const) {
            const m = checkRate(r[b][d], false)
            if (m) e[`${rp}.${b}.${d}`] = m
          }
        if (r.flows.length > 8) e[`${rp}.flows`] = 'At most 8 flows.'
        r.flows.forEach((fl, n) => {
          if (!/^permit out\s/.test(fl.description.trim())) e[`${rp}.flows.${n}`] = 'A flow starts with "permit out", e.g. permit out ip from any to 10.0.0.0/8.'
        })
      })
    })
  })
  return e
}

/** A slice as the list shows it: 1, or 1:000001 with an SD. */
export const sliceLabel = (sst: number, sd?: string) => (sd ? `${sst}:${sd}` : String(sst))

/* ---------- Templates ---------- */

export interface Template {
  id: string
  title: string
  description: string
}

export const TEMPLATES: Template[] = [
  { id: 'data', title: 'Data only', description: 'One data network (internet), QCI 9, 1 Gbps.' },
  {
    id: 'voice',
    title: 'Data + IMS voice',
    description:
      'Internet, the ims data network (QCI/5QI 5, ARP 1) for VoLTE/VoNR through EasyIMS, and xcap (QCI/5QI 9) for supplementary services over Ut when the core has it: iPhones drop IMS without it.',
  },
  { id: 'iot', title: 'IoT, low rate', description: 'IPv4 only, 1 Mbps each way, 54-minute periodic update timer, data only (no CS).' },
  { id: 'blank', title: 'Blank', description: 'The Open5GS defaults: internet, QCI 9, 1 Gbps.' },
]

/** fromTemplate is a new form with a template's profile; dnns are the
 * core's data networks (the first non-IMS one carries internet). */
export function fromTemplate(id: string, dnns: string[], slice = { sst: 1, sd: '' }): SubForm {
  const f = emptyForm(dnns, slice)
  const data = dnns.find((d) => d === 'internet') ?? dnns.find((d) => !['ims', 'xcap'].includes(d.toLowerCase())) ?? 'internet'
  const sl = f.slices[0]
  if (id === 'voice') {
    const ims = dnns.find((d) => d.toLowerCase() === 'ims') ?? 'ims'
    const xcap = dnns.find((d) => d.toLowerCase() === 'xcap')
    sl.sessions = [sessionDefaults(data, f.ambr), sessionDefaults(ims, f.ambr)]
    // Ut (XCAP) for supplementary services: its own session, default QoS.
    if (xcap) sl.sessions.push(sessionDefaults(xcap, f.ambr))
  } else if (id === 'iot') {
    f.ambr = ambr(rate(1, 2))
    f.network_access_mode = 2
    f.subscribed_rau_tau_timer = 54
    const x = sessionDefaults(data, f.ambr)
    x.type = 1
    sl.sessions = [x]
  } else {
    sl.sessions = [sessionDefaults(data, f.ambr)]
  }
  return f
}

/* ---------- SIM generator ---------- */

/** randomHex returns n random bytes as upper-case hex. */
export function randomHex(n: number, rnd: (a: Uint8Array) => Uint8Array = (a) => crypto.getRandomValues(a)): string {
  return Array.from(rnd(new Uint8Array(n)), (b) => b.toString(16).padStart(2, '0'))
    .join('')
    .toUpperCase()
}

/**
 * imsiRange returns count IMSIs PLMN + MSIN, the MSIN counting up from
 * start (padded so the IMSI has 15 digits). It throws when the range
 * leaves the MSIN's digits.
 */
export function imsiRange(plmn: string, start: string, count: number): string[] {
  if (!/^\d{5,6}$/.test(plmn)) throw new Error('The PLMN is MCC (3 digits) + MNC (2 or 3 digits).')
  const width = 15 - plmn.length
  if (!/^\d+$/.test(start) || start.length > width) throw new Error(`The first MSIN is up to ${width} digits.`)
  if (!Number.isInteger(count) || count < 1 || count > 1000) throw new Error('Generate 1 to 1000 SIMs at a time.')
  const first = BigInt(start)
  const last = first + BigInt(count - 1)
  if (last.toString().length > width) throw new Error(`The range runs past ${'9'.repeat(width)}: start lower or generate fewer.`)
  const out: string[] = []
  for (let i = 0n; i < BigInt(count); i++) out.push(plmn + (first + i).toString().padStart(width, '0'))
  return out
}

/** msisdnRange counts phone numbers up from start ('' = none). */
export function msisdnRange(start: string, count: number): string[] {
  if (!start.trim()) return Array(count).fill('')
  if (!/^\d{3,15}$/.test(start.trim())) throw new Error('The first MSISDN is 3 to 15 digits.')
  const s = start.trim()
  const first = BigInt(s)
  const out: string[] = []
  for (let i = 0n; i < BigInt(count); i++) {
    const v = (first + i).toString().padStart(s.length, '0')
    if (v.length > 15) throw new Error('The MSISDN range runs past 15 digits.')
    out.push(v)
  }
  return out
}

const hexBytes = (h: string) => Uint8Array.from(h.match(/../g)!.map((b) => parseInt(b, 16)))
const toHex = (b: Uint8Array) =>
  Array.from(b, (x) => x.toString(16).padStart(2, '0'))
    .join('')
    .toUpperCase()

/** deriveOPc computes OPc = AES-128_K(OP) XOR OP (TS 35.206 4.1), with
 * WebCrypto (AES-CBC with a zero IV on one block is AES-ECB). */
export async function deriveOPc(k: string, op: string): Promise<string> {
  if (!hex32.test(k) || !hex32.test(op)) throw new Error('K and OP are 32 hexadecimal characters.')
  const key = await crypto.subtle.importKey('raw', hexBytes(k), { name: 'AES-CBC' }, false, ['encrypt'])
  const opb = hexBytes(op)
  const enc = new Uint8Array(await crypto.subtle.encrypt({ name: 'AES-CBC', iv: new Uint8Array(16) }, key, opb)).slice(0, 16)
  return toHex(enc.map((b, i) => b ^ opb[i]))
}

export interface SimRow {
  imsi: string
  k: string
  opc: string
  amf: string
  msisdn: string
}

export const SIM_CSV_HEADER = 'imsi,k,opc,amf,msisdn'

/** simCsv is the generator's CSV; it imports as is (Import CSV). */
export function simCsv(rows: SimRow[]): string {
  return [SIM_CSV_HEADER, ...rows.map((r) => [r.imsi, r.k, r.opc, r.amf, r.msisdn].join(','))].join('\n') + '\n'
}

/* ---------- CSV ---------- */

/** The data rows of a pasted CSV (header and blank lines left out). */
export function csvRows(csv: string): number {
  const ls = csv.split(/\r?\n/).filter((l) => l.trim() && !l.trim().startsWith('#'))
  if (ls[0]?.toLowerCase().startsWith('imsi')) ls.shift()
  return ls.length
}

export const CSV_HEADER = 'imsi,k,opc,amf,msisdn,dnns,sst,sd'

/** Masks a key for display: the first and last 4 characters. */
export function maskKey(k: string): string {
  if (k.length <= 8) return '•'.repeat(k.length)
  return `${k.slice(0, 4)}${'•'.repeat(8)}${k.slice(-4)}`
}

/** download saves text as a file (browser only). */
export function download(name: string, text: string, type = 'text/csv') {
  const url = URL.createObjectURL(new Blob([text], { type }))
  const a = document.createElement('a')
  a.href = url
  a.download = name
  a.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

/** fieldErrors reads the field problems of a 422 out of its message
 * ("…: body.slices[0].sessions[1].dnn is required; …") as the form's paths
 * (slices.0.sessions.1.dnn). */
export function fieldErrors(err: unknown): Record<string, string> {
  const out: Record<string, string> = {}
  const msg = err instanceof Error ? err.message : ''
  for (const m of msg.matchAll(/body\.([\w.[\]]+) ([^;]+)/g)) {
    const path = m[1].replace(/\[(\d+)\]/g, '.$1')
    out[path] ??= m[2].trim()
  }
  return out
}
