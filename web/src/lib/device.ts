// The device behind a SIM. The core knows the IMEISV (the MME or AMF learned
// it live, or the HSS/UDM stored it on the last attach): TAC (8 digits) +
// serial (6) + software version (2). The TAC alone names no model, so the
// name comes from EasyIMS, which reads it from the User-Agent of the phone's
// SIP REGISTER and reports it over the link (GET /subscribers/devices): per
// IMSI, and per TAC so another SIM in the same model is named too. Without a
// name the label is the TAC. Pure (tested in device.test.ts).

import { pei } from './labels.ts'

export interface DeviceRec {
  imsi: string
  name: string
  tac?: string
  registered?: boolean
  last_seen: string
  source: string
}

export interface TACRec {
  tac: string
  name: string
  last_seen?: string
  source: string
}

/** What GET /subscribers/devices returns, as far as the page needs it. */
export interface DevicesView {
  devices: DeviceRec[]
  tacs: TACRec[]
  source: { name: string; link: string; stale: boolean; since?: string }
}

export interface DeviceNames {
  byImsi: Map<string, DeviceRec>
  byTac: Map<string, TACRec>
  source: DevicesView['source']
}

export function indexNames(v?: DevicesView | null): DeviceNames | undefined {
  if (!v) return undefined
  return {
    byImsi: new Map(v.devices.map((d) => [d.imsi, d])),
    byTac: new Map(v.tacs.map((t) => [t.tac, t])),
    source: v.source,
  }
}

export interface DeviceID {
  /** What the row shows: the name from EasyIMS, else "TAC 35555501". */
  label: string
  /** True when the label is a name (not the TAC fallback). */
  named: boolean
  /** True when the name comes from a link that is not live now. */
  stale: boolean
  /** Tooltip text. */
  tip: string
}

function when(iso?: string): string {
  if (!iso) return ''
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? '' : d.toISOString().replace('T', ' ').slice(0, 16) + ' UTC'
}

/** deviceOf names the equipment of a SIM. stored is the IMEISV the HSS/UDM
 * kept, livePei the PEI the MME/AMF holds now (it wins), names what EasyIMS
 * reported and imsi the SIM. Undefined when there is neither a name nor an
 * IMEI TAC. */
export function deviceOf(stored?: string | null, livePei?: string | null, names?: DeviceNames, imsi?: string): DeviceID | undefined {
  const live = pei(livePei)
  const fromLive = !!live && /^(IMEISV|IMEI)$/.test(live.kind)
  const digits = (fromLive ? live!.value : (stored ?? '')).replace(/\D/g, '')
  const coreTac = digits.length >= 8 ? digits.slice(0, 8) : ''
  const svn = digits.length === 16 ? digits.slice(14) : ''
  const dev = imsi ? names?.byImsi.get(imsi) : undefined
  const tac = coreTac || dev?.tac || ''
  const byTac = tac ? names?.byTac.get(tac) : undefined
  const stale = !!names?.source.stale
  const lines: string[] = []
  let label = tac ? `TAC ${tac}` : ''
  let named = false
  if (dev) {
    label = dev.name
    named = true
    lines.push(`${dev.name}`)
    lines.push(`From EasyIMS${names?.source.name ? ` (${names.source.name})` : ''}, SIP registration, last seen ${when(dev.last_seen)}.`)
  } else if (byTac) {
    label = byTac.name
    named = true
    lines.push(`${byTac.name}`)
    lines.push(`From EasyIMS${byTac.source ? ` (${byTac.source})` : ''}: another SIM with TAC ${tac} registered as this model${byTac.last_seen ? `, last seen ${when(byTac.last_seen)}` : ''}.`)
  }
  if (!label) return undefined
  if (named && stale) {
    lines.push(`Stale: the link to EasyIMS is ${names?.source.link === 'unlinked' ? 'removed' : 'not answering'}; this is the last known name.`)
  }
  if (digits.length >= 8) {
    lines.push(`${digits.length === 16 ? 'IMEISV' : 'IMEI'} ${digits}`)
    lines.push(`TAC ${tac}${svn ? `, software version ${svn}` : ''}.`)
    lines.push(fromLive ? 'Learned by the core now.' : 'Stored by the core on the last attach.')
  } else if (tac) {
    lines.push(`TAC ${tac} (from EasyIMS's SIP registration).`)
  }
  if (!named) lines.push('No name yet: EasyIMS names a phone from its SIP User-Agent once it registers to the IMS.')
  return { label, named, stale: named && stale, tip: lines.join('\n') }
}
