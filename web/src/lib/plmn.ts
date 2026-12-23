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

/** The DNN names that belong to the primary PLMN's IMS (the IMS and XCAP ones). */
export function isIMSDNN(site: Site, d: DNN): boolean {
  const n = d.name.toLowerCase()
  return !!d.purpose || n === (site.ims?.dnn || 'ims').toLowerCase() || n === 'ims' || n === 'xcap'
}

/** The data networks an additional PLMN may offer, and the IMS ones it may not. */
export function dnnChoices(site: Site): { data: string[]; ims: string[] } {
  const data: string[] = []
  const ims: string[] = []
  for (const d of site.dnns ?? []) (isIMSDNN(site, d) ? ims : data).push(d.name)
  return { data, ims }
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
  "Add the SIMs of an additional PLMN on the Subscribers page as usual (their IMSIs start with its MCC and MNC) and give them only the data networks picked here, not ims or xcap: each subscriber's profile decides what a SIM may use. The base stations must broadcast the PLMN in their PLMN list with its TACs, or the MME and AMF refuse their phones."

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
    help: "The MCC and MNC of Network identity: the core's own PLMN. Its names (the 3GPP zones), its Diameter realm and IMS belong to it.",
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
    help: 'IP Multimedia Subsystem: VoLTE, VoNR, VoWiFi and SMS over IMS through EasyIMS. Only the primary PLMN carries it here, so it stays off on an additional PLMN and its data networks (IMS and XCAP) cannot be picked.',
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
  dns: { label: 'DNS', help: "Domain Name System: here the core's 3GPP names (EasyDNS), kept for the primary PLMN only." },
  ip: { label: 'IP', help: 'Internet Protocol: the addresses phones and network functions use.' },
  xml: { label: 'XML', help: 'Extensible Markup Language: the text format XCAP documents are written in.' },
  ue: { label: 'UE', help: 'User Equipment: a phone or modem. The UE pools are the address ranges phones get on each data network.' },
}

/** What the note under the editor says is not covered yet. */
export const NOT_COVERED =
  'DNS and IMS for additional PLMNs are not covered yet: the core\'s 3GPP zones (EasyDNS) and EasyIMS stay on the primary PLMN only.'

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
