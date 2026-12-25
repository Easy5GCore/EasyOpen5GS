// Additional PLMNs of the core plan (identity.extra_plmns): the helpers and
// every explanation the Core setup editor and the review show. The server
// side (rendering, limits, validation) is internal/core/plmn.go. Tested by
// plmn.test.ts.
import type { CoreDNN as DNN, CoreExtraPLMN as ExtraPLMN, CoreSite as Site } from './api.ts'
import { has4G, has5G } from './core.ts'

/** The PLMN limits of Globex5GS (internal/core/plmn.go). */
export const MAX_PLMNS_MME = 32 // the PLMNs of the MME's one GUMMEI (OGS_MAX_NUM_OF_PLMN_PER_MME)
export const MAX_PLMNS_AMF = 12 // plmn_support and the NRF's serving list (OGS_MAX_NUM_OF_PLMN)
export const MAX_TACS_PER_PLMN = 16
export const MAX_TAIS = 16 // one tracking area list (TS 24.301 9.9.3.33)

/** How many additional PLMNs a core of this type takes. */
export function maxExtraPLMNs(coreType: string): number {
  return (has5G(coreType) ? MAX_PLMNS_AMF : MAX_PLMNS_MME) - 1
}

/** A PLMN as MCC-MNC (001-01); "…" stands for a code not typed yet. */
export function plmnID(mcc: string, mnc: string): string {
  return `${mcc || '…'}-${mnc || '…'}`
}

/** One PLMN the MME and AMF serve, with its tracking areas. */
export type ServedPLMN = { mcc: string; mnc: string; tacs: number[]; primary: boolean; ownTACs: boolean }

/** The primary PLMN, then the additional ones; one without TACs takes the primary's. */
export function servedPLMNs(site: Site): ServedPLMN[] {
  const id = site.identity
  const out: ServedPLMN[] = [{ mcc: id.mcc, mnc: id.mnc, tacs: id.tacs ?? [], primary: true, ownTACs: true }]
  for (const x of id.extra_plmns ?? []) {
    const own = (x.tacs ?? []).length > 0
    out.push({ mcc: x.mcc, mnc: x.mnc, tacs: own ? (x.tacs ?? []) : (id.tacs ?? []), primary: false, ownTACs: own })
  }
  return out
}

/** The DNN names that belong to IMS (the IMS and XCAP ones): an additional PLMN offers them only with IMS on. */
export function isIMSDNN(site: Site, d: DNN): boolean {
  const n = d.name.toLowerCase()
  return !!d.purpose || n === (site.ims?.dnn || 'ims').toLowerCase() || n === 'ims' || n === 'xcap'
}

/** The data networks an additional PLMN may offer, and the IMS ones it offers only with IMS on. */
export function dnnChoices(site: Site): { data: string[]; ims: string[] } {
  const data: string[] = []
  const ims: string[] = []
  for (const d of site.dnns ?? []) (isIMSDNN(site, d) ? ims : data).push(d.name)
  return { data, ims }
}

/** Whether an additional PLMN can turn IMS on: the core's EasyIMS settings are on. */
export function imsAvailable(site: Site): boolean {
  return !!site.ims?.enabled
}

/** The data networks IMS on an additional PLMN adds: the IMS one, and xcap when the EasyIMS settings add it. */
export function imsDNNsOf(site: Site): string[] {
  const names = (site.dnns ?? []).map((d) => d.name)
  const find = (n: string) => names.find((m) => m.toLowerCase() === n.toLowerCase())
  const out: string[] = []
  const ims = find(site.ims?.dnn || 'ims')
  if (ims) out.push(ims)
  const xcap = site.ims?.xcap ? find('xcap') : undefined
  if (xcap) out.push(xcap)
  return out
}

/**
 * Turns IMS on or off for an additional PLMN: on adds the IMS data network
 * (and xcap), off takes every IMS and XCAP one away, as the server requires.
 */
export function setExtraIMS(site: Site, x: ExtraPLMN, on: boolean): void {
  const { ims } = dnnChoices(site)
  const isIMS = (n: string) => ims.some((m) => m.toLowerCase() === n.toLowerCase())
  const rest = (x.dnns ?? []).filter((n) => !isIMS(n))
  x.ims = on
  x.dnns = on ? [...rest, ...imsDNNsOf(site)] : rest
}

/** The IMS home domain of a PLMN (TS 23.003 13.2), "" while its codes are not typed. */
export function imsDomainOf(mcc: string, mnc: string): string {
  if (!/^\d{3}$/.test(mcc) || !/^\d{2,3}$/.test(mnc)) return ''
  return `ims.mnc${mnc.padStart(3, '0')}.mcc${mcc}.3gppnetwork.org`
}

/** What the IMS switch of an additional PLMN says under it. */
export function imsNote(site: Site, x: ExtraPLMN): string {
  if (!imsAvailable(site)) {
    return 'The EasyIMS settings are off (IMS & voice): an additional PLMN carries IMS only next to EasyIMS, so turn them on first.'
  }
  const d = imsDomainOf(x.mcc, x.mnc) || 'ims.mnc<MNC>.mcc<MCC>.3gppnetwork.org'
  if (!x.ims) return `Off: SIMs of this PLMN get data only. On offers IMS with the ims data network; its home domain ${d} is then added in EasyIMS (IMS setup, Network identity, Additional Home Domains).`
  return `On: the PLMN offers the ims data network. Add its home domain ${d} in EasyIMS too (IMS setup, Network identity, Additional Home Domains): EasyIMS serves it, and the core takes its DNS zones only while IMS is on here.`
}

/** A new additional PLMN: no codes yet, the primary's TACs, IMS off, internet (else the first data DNN). */
export function newExtraPLMN(site: Site): ExtraPLMN {
  const { data } = dnnChoices(site)
  const internet = data.find((n) => n.toLowerCase() === 'internet') ?? data[0]
  return { mcc: '', mnc: '', tacs: [], ims: false, dnns: internet ? [internet] : [] }
}

/** The TAIs every PLMN lists together (they share one tracking area list). */
export function taiTotal(site: Site): number {
  return servedPLMNs(site).reduce((n, p) => n + p.tacs.length, 0)
}

/** "TAC: 1, 2" or "TACs: Same as the primary (1)". */
export function tacLabel(p: ServedPLMN): string {
  const list = p.tacs.join(', ') || '—'
  if (!p.ownTACs) return `TACs: Same as the primary (${list})`
  return `${p.tacs.length === 1 ? 'TAC' : 'TACs'}: ${list}`
}

/** What the editor says about the feature, under its title. */
export const EDITOR_INTRO =
  'More PLMNs this core serves next to the primary one, for test SIMs of another network: the MME and AMF announce each to the base stations and accept its SIMs, on the same functions, user plane, UE pools and slices. The base stations must broadcast the PLMN with its TACs.'

/** The editor's note on subscribers and base stations. */
export const SUBSCRIBERS_NOTE =
  "Add the SIMs of an additional PLMN on the Subscribers page as usual (their IMSIs start with its MCC and MNC) and give them only the data networks picked here, ims and xcap only when IMS is on for the PLMN: each subscriber's profile decides what a SIM may use. The base stations must broadcast the PLMN in their PLMN list with its TACs, or the MME and AMF refuse their phones."

/** What the review's PLMN card says it changes. */
export const REVIEW_INTRO =
  'The PLMNs the MME and AMF announce to the base stations and accept SIMs of. A change rewrites mme.yaml, amf.yaml and nrf.yaml, which restarts those functions: their phones attach or register again.'

/** The editor's text while no additional PLMN is set. */
export function noneText(site: Site): string {
  const max = maxExtraPLMNs(site.core_type)
  const why = has5G(site.core_type)
    ? "with the 5G core: the AMF and NRF take 12 PLMNs, the primary one included"
    : "with the 4G core only: the MME's GUMMEI lists 32 PLMNs, the primary one included"
  return `None: the core serves its primary PLMN ${plmnID(site.identity.mcc, site.identity.mnc)} only. Up to ${max} more ${why}.`
}

/** Every term the editor, its notes and the review show, with its explanation (each upper-case token among them is one). */
export const PLMN_TERMS: Record<string, { label: string; help: string }> = {
  plmn: {
    label: 'PLMN',
    help: 'Public Land Mobile Network: one operator network, named by its MCC and MNC (001-01). A SIM belongs to the PLMN its IMSI starts with.',
  },
  primary: {
    label: 'Primary PLMN',
    help: "The MCC and MNC of Network identity: the core's own PLMN. Its names (the 3GPP zones) and its Diameter realm belong to it, and it carries IMS whenever the EasyIMS settings are on.",
  },
  additional: {
    label: 'Additional PLMN',
    help: 'Another PLMN the same core serves, as in a shared radio network (MOCN): the MME and AMF announce it to the base stations and accept its SIMs, on the same functions, user plane, UE pools and slices.',
  },
  mcc: { label: 'MCC', help: 'Mobile Country Code: 3 digits, the start of the IMSI.' },
  mnc: {
    label: 'MNC',
    help: 'Mobile Network Code: 2 or 3 digits after the MCC. Leading zeros count: 010 and 10 are different networks, so type it exactly as on the SIMs.',
  },
  tac: {
    label: 'TAC',
    help: "Tracking area code: the area number a base station broadcasts with this PLMN. Empty: the primary PLMN's TACs. Every PLMN's areas go into the one tracking area list phones get, 16 at most in all.",
  },
  dnn: {
    label: 'APN / DNN',
    help: "Access Point Name (4G) or Data Network Name (5G): the data network a phone asks for, from the Data networks step. Pick the ones this PLMN offers; each subscriber's own profile still decides which of them a SIM may use.",
  },
  ims: {
    label: 'IMS',
    help: "IP Multimedia Subsystem: VoLTE, VoNR, VoWiFi and SMS over IMS through EasyIMS. An additional PLMN carries it when its IMS switch is on, which needs the EasyIMS settings on: the PLMN then offers the ims data network (and xcap), and EasyIMS serves its IMS home domain, added there under Additional Home Domains. Off, the ims and xcap data networks cannot be picked.",
  },
  xcap: {
    label: 'XCAP',
    help: 'XML Configuration Access Protocol: the data network phones use for supplementary services (call forwarding, showing the caller\'s number) next to IMS.',
  },
  sms: { label: 'SMS', help: 'Short Message Service: text messages, carried over IMS here.' },
  imsi: {
    label: 'IMSI',
    help: 'International Mobile Subscriber Identity: the SIM\'s number, the MCC and MNC of its PLMN followed by the subscriber digits (315010… for PLMN 315-010).',
  },
  sim: { label: 'SIM', help: 'Subscriber Identity Module: the card (or eSIM) holding the IMSI and the keys a phone authenticates with.' },
  suci: {
    label: 'SUCI',
    help: 'Subscription Concealed Identifier: the IMSI as a 5G phone sends it, its PLMN in clear and the rest concealed.',
  },
  guti: {
    label: 'GUTI',
    help: 'Globally Unique Temporary Identity: the temporary identity the MME (GUTI) or the AMF (5G-GUTI) gives a phone. It carries a PLMN, and the phone takes that PLMN as the one it is registered on.',
  },
  gummei: {
    label: 'GUMMEI',
    help: "Globally Unique MME Identifier: a PLMN with the MME's group identifier and code; the MME has one, listing every PLMN it serves.",
  },
  mme: { label: 'MME', help: 'Mobility Management Entity: the 4G function that attaches phones.' },
  nrf: { label: 'NRF', help: 'Network Repository Function: the 5G directory of functions; it tells them which PLMNs are home.' },
  amf: { label: 'AMF', help: 'Access and Mobility Management Function: the 5G function that registers phones.' },
  mocn: {
    label: 'MOCN',
    help: 'Multi-Operator Core Network: radio network sharing where base stations broadcast several PLMNs.',
  },
  dns: {
    label: 'DNS',
    help: "Domain Name System: the core's own 3GPP names (EasyDNS) stay on the primary PLMN; the IMS zones of an additional PLMN with IMS on come from EasyIMS.",
  },
  ip: { label: 'IP', help: 'Internet Protocol: the addresses phones and network functions use.' },
  xml: { label: 'XML', help: 'Extensible Markup Language: the text format XCAP documents are written in.' },
  ue: { label: 'UE', help: 'User Equipment: a phone or modem. The UE pools are the address ranges phones get on each data network.' },
}

/** What the note under the editor says about names and IMS. */
export const NOT_COVERED =
  "The core's own 3GPP zones (EasyDNS) stay on the primary PLMN only. IMS on an additional PLMN is its IMS switch here, with its IMS home domain added in EasyIMS (Additional Home Domains); no network function file changes with it."

/**
 * What the GUTI the core gives a phone of an additional PLMN means, from
 * the Globex5GS sources: the MME always uses the first PLMN of its GUMMEI (the primary
 * PLMN); the AMF picks the GUAMI of the SIM's home PLMN when the phone
 * registers with its SUCI, else the first one.
 */
export function gutiNote(site: Site): string[] {
  const primary = plmnID(site.identity.mcc, site.identity.mnc)
  const out: string[] = []
  const ct = site.core_type
  if (has4G(ct)) {
    out.push(
      `4G: the MME gives every phone a GUTI of the primary PLMN ${primary}, whatever PLMN it attached on (Globex5GS uses the first PLMN of its GUMMEI). Phones then count ${primary} as the PLMN they are registered on: one that also sees a cell broadcasting ${primary} may pick it after a restart and attach as a roamer (data roaming must then be on). Keep a test PLMN on its own cells for now; a core patch (a GUTI of the PLMN the phone attached on) is the lasting fix.`,
    )
  }
  if (ct === '5g' || ct === 'both') {
    out.push(
      `5G: the AMF gives a phone a 5G-GUTI of the SIM's home PLMN when it registers with its SUCI (concealed IMSI), so a SIM of an additional PLMN gets one of its own PLMN. A phone that registers with an older 5G-GUTI the AMF no longer knows gets one of ${primary}.`,
    )
  }
  return out
}
