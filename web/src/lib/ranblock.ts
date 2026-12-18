// The radio block (PUT /core/ran/block): pure helpers for the header buttons,
// the confirm dialog and the Radio access banner. Tested in ranblock.test.ts.
import type { Schemas } from './api.ts'
import type { RANRadio, RANState } from './ran.ts'

export type RANBlock = Schemas['BlockState']
export type BlockRat = '4g' | '5g'

/** BLOCK says, per RAT, what is cut and what it does to the radios. */
export const BLOCK: Record<BlockRat, { label: string; link: string; nf: string; radio: string; port: string }> = {
  '4g': { label: '4G', link: 'S1AP', nf: 'MME', radio: 'eNodeB', port: 'SCTP 36412' },
  '5g': { label: '5G', link: 'NGAP', nf: 'AMF', radio: 'gNodeB', port: 'SCTP 38412' },
}

/** isBlocked reads one RAT's flag (false while the state is unknown). */
export function isBlocked(b: RANBlock | undefined | null, rat: BlockRat): boolean {
  return !!(rat === '4g' ? b?.['4g']?.blocked : b?.['5g']?.blocked)
}

/** blockedRats lists the blocked RATs, 4G first. */
export function blockedRats(b: RANBlock | undefined | null): BlockRat[] {
  return (['4g', '5g'] as BlockRat[]).filter((r) => isBlocked(b, r))
}

export type BlockAction = { id: string; label: string; rats: BlockRat[]; to: boolean; tip: string }

/** blockActions are the header buttons for a core that serves `rats`: one
 * per RAT (Block/Unblock) and "all" when more than one RAT is served. All is
 * "Unblock all" only when every served RAT is blocked, else "Block all". */
export function blockActions(b: RANBlock | undefined | null, rats: BlockRat[]): BlockAction[] {
  const out: BlockAction[] = rats.map((r) => {
    const x = BLOCK[r]
    const on = isBlocked(b, r)
    return {
      id: r,
      label: `${on ? 'Unblock' : 'Block'} ${x.label}`,
      rats: [r],
      to: !on,
      tip: on
        ? `${x.label} is blocked: the ${x.radio}s' ${x.link} link to the ${x.nf} is being dropped. Unblock removes the rule; the radios set the link up again on their own retry timers.`
        : `Cut the ${x.radio}s' ${x.link} link to the ${x.nf} (${x.port}) and hold it down so they stop transmitting 4G/5G cells that depend on it. The ${x.nf} restarts once. Phones on ${x.label} lose service.`.replace('4G/5G cells', `${x.label} cells`),
    }
  })
  if (rats.length > 1) {
    const all = rats.every((r) => isBlocked(b, r))
    out.push({
      id: 'all',
      label: all ? 'Unblock all' : 'Block all',
      rats: all ? rats : rats.filter((r) => !isBlocked(b, r)),
      to: !all,
      tip: all
        ? 'Everything is blocked. Unblock all removes both rules: the radios set their links up again on their own.'
        : 'Block 4G and 5G together: every radio loses its link to the core and stops transmitting. The MME and AMF restart once; every phone loses service.',
    })
  }
  return out
}

export type BlockImpact = { phones: number; radios: { name: string; address: string; phones: number }[]; known: boolean }

/** blockImpact says what blocking `rats` takes down now: the phones the MME
 * (4G) / AMF (5G) hold registered, and the radios connected. known is false
 * when the caller can't see phones. */
export function blockImpact(ran: Pick<RANState, 'radios' | 'ues' | 'ues_hidden'> | undefined, rats: BlockRat[]): BlockImpact {
  const radios = (ran?.radios ?? []).filter((r) => rats.includes(r.rat as BlockRat))
  const known = !!ran && !ran.ues_hidden
  const phones = (ran?.ues ?? []).filter((u) => rats.includes(u.rat as BlockRat) && u.mm_state === 'registered')
  return {
    phones: phones.length,
    known,
    radios: radios.map((r: RANRadio) => ({
      name: r.name || `${r.rat === '5g' ? 'gNB' : 'eNB'} ${r.id}`,
      address: r.address,
      phones: phones.filter((u) => u.rat === r.rat && u.radio_id === r.id).length,
    })),
  }
}

/** blockSince words a block's age for badges and tooltips. */
export function blockWho(x: { since?: string; by?: string } | undefined): string {
  if (!x?.since && !x?.by) return ''
  return [x?.by ? `by ${x.by}` : '', x?.since ? `since ${new Date(x.since).toLocaleString()}` : ''].filter(Boolean).join(' ')
}
