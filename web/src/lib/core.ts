// Pure helpers for the core setup wizard and the overview: the network
// functions, the RAN interfaces each core type needs, IPv4 arithmetic for
// address suggestions, and problem routing. Tested by core.test.ts.
import type {
  CoreBinding as Binding,
  CoreDNN as DNN,
  CoreHostFacts as HostFacts,
  CoreL2 as L2,
  CoreProblem as Problem,
  CoreSite as Site,
} from './api.ts'
import { ospfNeighborUp } from './routing.ts'

export type CoreType = '4g' | '5g' | 'both'

/* ---------- Network functions ---------- */

export interface NFInfo {
  nf: string
  /** Short name as 3GPP writes it (MME, SGW-C …). */
  title: string
  /** The name spelled out. */
  name: string
  /** One line: what it does in this core. */
  what: string
  in4g: boolean
  in5g: boolean
}

/** The NFs in start/allocation order (internal/core nfTable). */
export const NFS: NFInfo[] = [
  { nf: 'mme', title: 'MME', name: 'Mobility Management Entity', what: '4G control plane: attaches phones, tracks them and talks to the eNodeBs over S1-MME.', in4g: true, in5g: false },
  { nf: 'sgwc', title: 'SGW-C', name: 'Serving Gateway, control part', what: 'Sets up the 4G user-data tunnels on the SGW-U for every session.', in4g: true, in5g: false },
  { nf: 'sgwu', title: 'SGW-U', name: 'Serving Gateway, user part', what: 'Carries 4G user data between the eNodeBs (S1-U) and the UPF.', in4g: true, in5g: false },
  { nf: 'smf', title: 'SMF', name: 'Session Management Function', what: 'Creates data sessions, hands out UE addresses from the pools and steers the UPF.', in4g: true, in5g: true },
  { nf: 'upf', title: 'UPF', name: 'User Plane Function', what: 'Forwards user data between the RAN and the data network (the internet).', in4g: true, in5g: true },
  { nf: 'hss', title: 'HSS', name: 'Home Subscriber Server', what: '4G subscriber front end: authenticates SIMs for the MME.', in4g: true, in5g: false },
  { nf: 'pcrf', title: 'PCRF', name: 'Policy and Charging Rules Function', what: '4G policy: the QoS and charging rules of each session.', in4g: true, in5g: false },
  { nf: 'amf', title: 'AMF', name: 'Access and Mobility Management Function', what: '5G control plane: registers phones and talks to the gNodeBs over N2.', in4g: false, in5g: true },
  { nf: 'nrf', title: 'NRF', name: 'Network Repository Function', what: 'The directory: every network function registers here so the others can find it.', in4g: true, in5g: true },
  { nf: 'scp', title: 'SCP', name: 'Service Communication Proxy', what: 'Relays the HTTP/2 calls (SBI) the network functions make to each other.', in4g: true, in5g: true },
  { nf: 'ausf', title: 'AUSF', name: 'Authentication Server Function', what: 'Runs 5G SIM authentication for the AMF.', in4g: false, in5g: true },
  { nf: 'udm', title: 'UDM', name: 'Unified Data Management', what: '5G subscriber data and authentication vectors.', in4g: false, in5g: true },
  { nf: 'udr', title: 'UDR', name: 'Unified Data Repository', what: 'Reads and writes 5G subscriber data in MongoDB.', in4g: false, in5g: true },
  { nf: 'pcf', title: 'PCF', name: 'Policy Control Function', what: '5G policy: the QoS rules of each session.', in4g: false, in5g: true },
  { nf: 'nssf', title: 'NSSF', name: 'Network Slice Selection Function', what: 'Picks the network slice a 5G phone uses.', in4g: false, in5g: true },
  { nf: 'bsf', title: 'BSF', name: 'Binding Support Function', what: 'Tells other functions which PCF serves a session (used by voice over IMS).', in4g: false, in5g: true },
]

const byNF = new Map(NFS.map((n) => [n.nf, n]))

export function nfInfo(nf: string): NFInfo {
  return byNF.get(nf) ?? { nf, title: nf.toUpperCase(), name: nf, what: '', in4g: false, in5g: false }
}

/** EnabledNFs on the server: the NFs a core type runs, in order. */
export function enabledNFs(ct: string): string[] {
  return NFS.filter((n) => ct === 'both' || (ct === '4g' ? n.in4g : n.in5g)).map((n) => n.nf)
}

export const has4G = (ct: string) => ct === '4g' || ct === 'both'
export const has5G = (ct: string) => ct === '5g' || ct === 'both'

export const coreTypes: { value: CoreType; title: string; text: string }[] = [
  { value: '4g', title: '4G (EPC)', text: 'LTE phones and eNodeBs. Runs the MME, SGW-C/U, SMF, UPF, HSS, PCRF, NRF and SCP.' },
  { value: '5g', title: '5G standalone', text: '5G SA phones and gNodeBs. Runs the AMF, SMF, UPF, AUSF, UDM, UDR, PCF, NSSF, BSF, NRF and SCP.' },
  { value: 'both', title: '4G + 5G', text: 'Both at once, sharing one SMF and UPF and one subscriber database. The usual choice.' },
]

/* ---------- Interfaces and roles ---------- */

export interface Term {
  label: string
  help: string
}

/** Every interface or protocol name the wizard and the overview show. */
export const TERMS: Record<string, Term> = {
  's1-mme': { label: 'S1-MME', help: 'eNodeB ↔ MME signalling: S1AP over SCTP port 36412.' },
  's1-u': { label: 'S1-U', help: 'eNodeB ↔ SGW-U user data: GTP-U tunnels over UDP port 2152.' },
  n2: { label: 'N2', help: 'gNodeB ↔ AMF signalling: NGAP over SCTP port 38412.' },
  n3: { label: 'N3', help: 'gNodeB ↔ UPF user data: GTP-U tunnels over UDP port 2152.' },
  s11: { label: 'S11', help: 'MME ↔ SGW-C session control: GTP-C over UDP port 2123.' },
  's5-c': { label: 'S5-C', help: 'SGW-C ↔ SMF session control: GTP-C over UDP port 2123.' },
  's5-u': { label: 'S5-U', help: 'SGW-U ↔ UPF user data: GTP-U over UDP port 2152.' },
  s6a: { label: 'S6a', help: 'MME ↔ HSS subscriber data and authentication: Diameter, TCP/SCTP port 3868.' },
  gx: { label: 'Gx', help: 'SMF ↔ PCRF policy and charging rules: Diameter, TCP/SCTP port 3868.' },
  's6a-tls': { label: 'S6a TLS', help: 'S6a (MME ↔ HSS) over TLS-protected Diameter, TCP/SCTP port 5868. freeDiameter opens it next to the plain port 3868.' },
  'gx-tls': { label: 'Gx TLS', help: 'Gx (SMF ↔ PCRF) over TLS-protected Diameter, TCP/SCTP port 5868. freeDiameter opens it next to the plain port 3868.' },
  'diameter-tls': { label: 'Diameter TLS', help: 'Diameter over TLS, TCP/SCTP port 5868.' },
  pfcp: { label: 'PFCP', help: 'Control part ↔ user part (SGW-C → SGW-U, SMF → UPF): PFCP over UDP port 8805, called Sxa/Sxb in 4G and N4 in 5G.' },
  sbi: { label: 'SBI', help: 'Service-based interface: the HTTP/2 calls network functions make to each other through the SCP, TCP port 7777.' },
  'gtp-c': { label: 'GTP-C', help: 'Session control between 4G gateways (GPRS Tunnelling Protocol, control plane), UDP port 2123.' },
  diameter: { label: 'Diameter', help: 'The 4G signalling protocol for subscriber data (S6a) and policy (Gx), TCP/SCTP port 3868.' },
  'gtp-u': { label: 'GTP-U', help: 'User data tunnels (GPRS Tunnelling Protocol, user plane), UDP port 2152.' },
  metrics: { label: 'Metrics', help: 'Prometheus counters on 127.0.9.x port 9090; they never leave this host.' },
}

/** The interface names an NF answers on, for the L3 address table. */
export function nfRoles(nf: string, ct: string): string[] {
  const four = has4G(ct)
  const five = has5G(ct)
  switch (nf) {
    case 'mme':
      return ['s1-mme', 's11', 's6a']
    case 'sgwc':
      return ['s11', 's5-c', 'pfcp']
    case 'sgwu':
      return ['s1-u', 's5-u', 'pfcp']
    case 'smf':
      return [...(five ? ['sbi'] : []), ...(four ? ['s5-c', 'gx'] : []), 'pfcp']
    case 'upf':
      return [...(five ? ['n3'] : []), ...(four ? ['s5-u'] : []), 'pfcp']
    case 'hss':
      return ['s6a']
    case 'pcrf':
      return ['gx']
    case 'amf':
      return ['n2', 'sbi']
    default:
      return ['sbi']
  }
}

const listenerTerms: Record<string, Record<string, string>> = {
  mme: { s1ap: 's1-mme', gtpc: 's11', diameter: 's6a', 'diameter-tls': 's6a-tls' },
  sgwc: { gtpc: 's11', pfcp: 'pfcp' },
  sgwu: { gtpu: 's1-u', pfcp: 'pfcp' },
  smf: { gtpc: 's5-c', pfcp: 'pfcp', gtpu: 'gtp-u', diameter: 'gx', 'diameter-tls': 'gx-tls' },
  upf: { gtpu: 'n3', pfcp: 'pfcp' },
  hss: { diameter: 's6a', 'diameter-tls': 's6a-tls' },
  pcrf: { diameter: 'gx', 'diameter-tls': 'gx-tls' },
  amf: { ngap: 'n2' },
}

const roleTerms: Record<string, string> = { gtpc: 'gtp-c', gtpu: 'gtp-u', s1ap: 's1-mme', ngap: 'n2' }

/** The term a listener stands for (nf mme + role s1ap → S1-MME). */
export function listenerTerm(nf: string, role: string, ran?: string): Term {
  if (ran) {
    const t = TERMS[ran.toLowerCase()]
    if (t) return t
  }
  const key = listenerTerms[nf]?.[role] ?? roleTerms[role] ?? role
  if (nf === 'upf' && role === 'gtpu') {
    return { label: 'N3 / S5-U', help: 'GTP-U user data from the gNodeBs (N3) and the SGW-U (S5-U), UDP port 2152.' }
  }
  return TERMS[key] ?? { label: role.toUpperCase(), help: role }
}

export type RanKey = 's1mme' | 's1u' | 'n2' | 'n3'

export interface RanIf {
  key: RanKey
  label: string
  nf: string
  gen: '4g' | '5g'
  proto: string
  what: string
}

/** The RAN-facing interfaces, in wizard order. */
export const RAN_IFS: RanIf[] = [
  { key: 's1mme', label: 'S1-MME', nf: 'mme', gen: '4g', proto: 'SCTP 36412', what: 'Signalling from the eNodeBs (4G base stations) to the MME.' },
  { key: 's1u', label: 'S1-U', nf: 'sgwu', gen: '4g', proto: 'GTP-U, UDP 2152', what: 'User data between the eNodeBs and the SGW-U.' },
  { key: 'n2', label: 'N2', nf: 'amf', gen: '5g', proto: 'SCTP 38412', what: 'Signalling from the gNodeBs (5G base stations) to the AMF.' },
  { key: 'n3', label: 'N3', nf: 'upf', gen: '5g', proto: 'GTP-U, UDP 2152', what: 'User data between the gNodeBs and the UPF.' },
]

export function neededRan(ct: string): RanIf[] {
  return RAN_IFS.filter((r) => (r.gen === '4g' ? has4G(ct) : has5G(ct)))
}

/* ---------- IPv4 ---------- */

export function parseIPv4(s: string): number | null {
  const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(s.trim())
  if (!m) return null
  const o = m.slice(1).map(Number)
  if (o.some((x) => x > 255)) return null
  return ((o[0] << 24) >>> 0) + (o[1] << 16) + (o[2] << 8) + o[3]
}

export function formatIPv4(n: number): string {
  return [n >>> 24, (n >>> 16) & 255, (n >>> 8) & 255, n & 255].join('.')
}

export function parseCIDR(s: string): { ip: number; bits: number } | null {
  const [a, b, extra] = s.trim().split('/')
  if (extra !== undefined || b === undefined || !/^\d{1,2}$/.test(b)) return null
  const ip = parseIPv4(a)
  const bits = Number(b)
  if (ip === null || bits > 32) return null
  return { ip, bits }
}

/** The address without its prefix length. */
export const cidrIP = (s: string) => s.split('/')[0].trim()

/** The network of a CIDR with its prefix length ("10.10.51.30/24" -> "10.10.51.0/24"); "" when it is not one. */
export function maskedCIDR(s: string): string {
  const p = parseCIDR(s)
  if (!p) return ''
  const n = (p.ip & mask(p.bits)) >>> 0
  return `${n >>> 24}.${(n >>> 16) & 255}.${(n >>> 8) & 255}.${n & 255}/${p.bits}`
}

const mask = (bits: number) => (bits === 0 ? 0 : (0xffffffff << (32 - bits)) >>> 0)

export function inPrefix(ip: string, cidr: string): boolean {
  const a = parseIPv4(cidrIP(ip))
  const p = parseCIDR(cidr)
  if (a === null || !p) return false
  return ((a & mask(p.bits)) >>> 0) === ((p.ip & mask(p.bits)) >>> 0)
}

/** The first usable host of a prefix: 10.45.0.0/16 → 10.45.0.1. */
export function firstHost(cidr: string): string {
  const p = parseCIDR(cidr)
  if (!p) return ''
  const net = (p.ip & mask(p.bits)) >>> 0
  return formatIPv4(p.bits >= 31 ? net : net + 1)
}

/** How many /32s a service block holds (its network address skipped). */
export function blockSize(cidr: string): number {
  const p = parseCIDR(cidr)
  if (!p) return 0
  return Math.max(0, 2 ** (32 - p.bits) - (p.bits >= 31 ? 0 : 2))
}

export interface HostAddress {
  iface: string
  cidr: string
  ip: string
  up: boolean
}

/** The host's IPv4 addresses (loopback and link-local left out). */
export function hostAddresses(f: HostFacts | undefined): HostAddress[] {
  const out: HostAddress[] = []
  for (const i of f?.interfaces ?? []) {
    if (i.name === 'lo') continue
    for (const a of i.addresses ?? []) {
      const p = parseCIDR(a)
      if (!p) continue
      const ip = cidrIP(a)
      if (ip.startsWith('127.') || ip.startsWith('169.254.')) continue
      out.push({ iface: i.name, cidr: a, ip, up: i.up })
    }
  }
  return out
}

/**
 * suggestAddress proposes a new address on iface for a listener that needs
 * its own IP (N3 beside S1-U): the next address after the interface's
 * first IPv4 address, inside its subnet, not on the host and not in avoid.
 */
export function suggestAddress(f: HostFacts | undefined, iface: string, avoid: string[] = []): string {
  const all = hostAddresses(f)
  const base = all.find((a) => a.iface === iface)
  if (!base) return ''
  const p = parseCIDR(base.cidr)!
  if (p.bits >= 31) return ''
  const net = (p.ip & mask(p.bits)) >>> 0
  const bcast = (net + 2 ** (32 - p.bits) - 1) >>> 0
  const taken = new Set([...all.map((a) => a.ip), ...avoid.map(cidrIP)])
  for (let n = p.ip + 1; n < bcast; n++) {
    const ip = formatIPv4(n)
    if (!taken.has(ip)) return `${ip}/${p.bits}`
  }
  for (let n = net + 1; n < p.ip; n++) {
    const ip = formatIPv4(n)
    if (!taken.has(ip)) return `${ip}/${p.bits}`
  }
  return ''
}

/* ---------- Site ---------- */

/** strip removes the response-only $schema property huma adds. */
export function strip<T extends object>(o: T): T {
  const { $schema: _ignored, ...rest } = o as T & { $schema?: string }
  return rest as T
}

/** The interface holding an address, by IP. */
export function ifaceOf(f: HostFacts | undefined, ip: string): string {
  return hostAddresses(f).find((a) => a.ip === cidrIP(ip))?.iface ?? ''
}

/** The management binding: the default-route interface and its address. */
export function mgmtBinding(f: HostFacts | undefined): Binding {
  const all = hostAddresses(f)
  const mgmtIP = cidrIP(f?.mgmt_address ?? '')
  const m = all.find((a) => a.ip === mgmtIP) ?? all.find((a) => a.iface === f?.default_interface) ?? all[0]
  return { interface: m?.iface ?? f?.default_interface ?? '', address: m?.cidr ?? '' }
}

/**
 * withRanBindings makes sure every RAN interface the core type needs has a
 * binding (new ones start on the management address, N3 on a suggested
 * second address when S1-U is on the same IP) and fills an empty N3 the same
 * way, so a fresh L2 draft deploys as it is.
 */
export function withRanBindings(s: Site, f: HostFacts | undefined): Site {
  if (s.network.mode !== 'l2') return s
  const l2: L2 = { ...(s.network.l2 ?? {}) }
  const mgmt = mgmtBinding(f)
  for (const r of neededRan(s.core_type)) {
    const cur = l2[r.key]
    if (cur && cur.address) continue
    const iface = cur?.interface || mgmt.interface
    if (r.key === 'n3' && has4G(s.core_type)) {
      const used = [l2.s1mme?.address, l2.s1u?.address, l2.n2?.address].filter(Boolean) as string[]
      l2.n3 = { interface: iface, address: suggestAddress(f, iface, used) }
    } else {
      const onIface = hostAddresses(f).find((a) => a.iface === iface)
      l2[r.key] = { interface: iface, address: iface === mgmt.interface ? mgmt.address : onIface?.cidr ?? '' }
    }
  }
  return { ...s, network: { ...s.network, l2 } }
}

/** toBody is the site as PUT /core/site takes it: only the RAN bindings the core type uses. */
export function toBody(s: Site): Site {
  const out = strip(structuredClone(s))
  if (out.network.l2) {
    const keep = new Set(neededRan(out.core_type).map((r) => r.key))
    for (const r of RAN_IFS) if (!keep.has(r.key)) delete out.network.l2[r.key]
  }
  if (out.network.l3) {
    const nfs = new Set(enabledNFs(out.core_type))
    const m: Record<string, string> = {}
    for (const [k, v] of Object.entries(out.network.l3.nf_addresses ?? {})) if (nfs.has(k)) m[k] = v
    out.network.l3.nf_addresses = m
  }
  out.dnns = out.dnns.map((d) => ({ ...d, gateway: d.gateway || firstHost(d.subnet) }))
  // No additional PLMN is no field (the server leaves it out too).
  if (!out.identity.extra_plmns?.length) delete out.identity.extra_plmns
  return out
}

/** canon is a stable text form of the site, for "unsaved changes". */
export const canon = (s: Site) => JSON.stringify(toBody(s))

/** The binding clash the server refuses: S1-U and N3 on one IP. */
export function l2Clash(s: Site): string {
  if (s.core_type !== 'both' || s.network.mode !== 'l2') return ''
  const a = cidrIP(s.network.l2?.s1u?.address ?? '')
  const b = cidrIP(s.network.l2?.n3?.address ?? '')
  if (!a || a !== b) return ''
  return `S1-U and N3 cannot share ${a}: the SGW-U and the UPF both listen for GTP-U on UDP port 2152, and only one program can own that port on an address. Give N3 a second address.`
}

/* ---------- DNNs ---------- */

export function newDNN(existing: DNN[], name = ''): DNN {
  const used = new Set(existing.map((d) => cidrIP(d.subnet)))
  let n = 45
  while (used.has(`10.${n}.0.0`) && n < 250) n++
  const subnet = `10.${n}.0.0/16`
  return { name, subnet, gateway: firstHost(subnet), dns: ['8.8.8.8', '1.1.1.1'], mtu: existing[0]?.mtu ?? 1400, nat: true, announce: false }
}

/** The ims DNN: routed to EasyIMS, not NATed, announced over BGP, MTU 1380
 * (the server adds the same when the EasyIMS settings are saved). */
export function imsDNN(existing: DNN[]): DNN {
  const d = newDNN(existing, 'ims')
  return { ...d, pcscf: [], nat: false, announce: true, mtu: 1380 }
}

/* ---------- Problems ---------- */

/** The problems at a field or below it (network.l2 → network.l2.s1u.address). */
export function problemsAt(ps: Problem[] | null | undefined, field: string): Problem[] {
  return (ps ?? []).filter((p) => p.field === field || p.field.startsWith(field + '.') || p.field.startsWith(field + '['))
}

/** The first error message for exactly one field, '' when none. */
export function errorAt(ps: Problem[] | null | undefined, field: string): string {
  return (ps ?? []).find((p) => p.field === field && p.severity === 'error')?.message ?? ''
}

export const WIZARD_STEPS = ['core', 'networking', 'dnns', 'ims', 'review', 'deploy'] as const
export type WizardStep = (typeof WIZARD_STEPS)[number]

/** The wizard step where a problem's field is edited. */
export function stepOfField(field: string): WizardStep {
  if (field.startsWith('network.nat_interface') || field.startsWith('dnns')) return 'dnns'
  if (field.startsWith('ims') || field.startsWith('twag') || field.startsWith('bgp')) return 'ims'
  if (field.startsWith('network')) return 'networking'
  return 'core'
}

/* ---------- Overview ---------- */

/** A RAN counter for display: -1 (unknown) shows as a dash. */
export const count = (n: number | undefined | null) => (n === undefined || n === null || n < 0 ? '—' : String(n))

/** The dot tone for a systemd state. */
export function unitTone(active: string, enabled: boolean): 'ok' | 'warn' | 'err' | 'neutral' {
  if (active === 'active') return 'ok'
  if (active === 'activating' || active === 'reloading' || active === 'deactivating') return 'warn'
  if (active === 'failed') return 'err'
  return enabled ? 'err' : 'neutral'
}

/**
 * OSPF neighbour state (FRR "Full/DROther") to a tone. Full: routes are
 * exchanged. 2-Way between two routers that are neither DR nor BDR is
 * normal (they only exchange routes with the DR), so it is not a fault;
 * the rule is shared with the Dynamic routing tab (ospfNeighborUp). 2-Way
 * toward the DR or BDR is still on the way up.
 */
export function ospfTone(state: string): 'ok' | 'info' | 'warn' | 'err' {
  const s = state.toLowerCase()
  if (s.startsWith('full')) return 'ok'
  if (ospfNeighborUp(state)) return 'info'
  if (s.startsWith('2-way') || s.startsWith('twoway') || s.startsWith('exstart') || s.startsWith('exchange') || s.startsWith('loading') || s.startsWith('init') || s.startsWith('attempt')) return 'warn'
  return 'err'
}
