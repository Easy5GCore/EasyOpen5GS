// The device behind a SIM, as far as the core knows it: the IMEISV the MME
// or AMF learned (live), or the one the HSS/UDM stored on the last attach.
// An IMEISV is 16 digits: TAC (8) + serial (6) + software version (2). No
// TAC-to-model table is bundled (EasyIMS, which names phones from the SIP
// User-Agent, bundles none either), so the label is the TAC itself.
// Pure (tested in device.test.ts).

import { pei } from './labels.ts'

export interface DeviceID {
  /** What the row shows, e.g. "TAC 35555501". */
  label: string
  /** Tooltip text. */
  tip: string
}

/** deviceOf reads the equipment identity: the live PEI wins over the stored
 * IMEISV. Undefined when neither holds at least a TAC. */
export function deviceOf(stored?: string | null, livePei?: string | null): DeviceID | undefined {
  const live = pei(livePei)
  const raw = live && /^(IMEISV|IMEI)$/.test(live.kind) ? live.value : (stored ?? '')
  const digits = raw.replace(/\D/g, '')
  if (digits.length < 8) return undefined
  const tac = digits.slice(0, 8)
  const svn = digits.length === 16 ? digits.slice(14) : ''
  const src = live && /^(IMEISV|IMEI)$/.test(live.kind) ? 'Learned by the core now.' : 'Stored by the core on the last attach.'
  return {
    label: `TAC ${tac}`,
    tip:
      `${digits.length === 16 ? 'IMEISV' : 'IMEI'} ${digits}\n` +
      `Type Allocation Code ${tac} names the model (the first 8 digits)` +
      (svn ? `; software version ${svn}` : '') +
      `.\n${src} The maker and model need a TAC list; EasyIMS shows them from the SIP User-Agent once the phone registers.`,
  }
}
