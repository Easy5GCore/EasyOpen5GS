// Combined attach as EPS only (identity.eps_only_combined_attach): the
// texts of its switch on the Core setup's identity step. On, the MME's
// mme.yaml gets combined_attach_without_sgsap: eps_only (EasyCore-gOpen5GS), and a
// combined attach or TAU without an SGs link is accepted for EPS only with
// EMM cause #18 (TS 24.301 5.5.1.3.4.3, 5.5.3.3.4.3).

/** The card's title. */
export const COMBINED_ATTACH_TITLE = 'Circuit-switched domain (4G)'

/** What the card says, under its title: why the switch exists. */
export const COMBINED_ATTACH_INTRO =
  'This core has no SGs link to an MSC/VLR, the circuit-switched (CS) core of 2G and 3G, so CS fallback (CSFB) cannot work: a call or SMS a phone tries over CS fails. Most phones still attach combined, asking for EPS (LTE data) and CS together, and by default the MME accepts that as combined, so the phone believes CS is there.'

/** The switch's label. */
export const COMBINED_ATTACH_LABEL = 'Combined attach as EPS only'

/** The switch's explanation: what each position does. */
export const COMBINED_ATTACH_HINT =
  'Off by default: the MME accepts a combined attach or tracking area update (TAU) as combined, as stock Open5GS does. On: it accepts them for EPS only, with EMM cause #18 (CS domain not available); the phone stops asking for CS on this network until it is switched off and uses IMS for calls and SMS. A voice-centric phone without IMS voice turns LTE off instead and looks for 2G or 3G, so turn this on once phones get IMS voice. Applying it rewrites mme.yaml, which restarts the MME: its phones attach again.'

/** "Combined Attach: EPS Only" or "Combined Attach: Combined": the setting as a status line. */
export function combinedAttachStatus(on: boolean | undefined): string {
  return `Combined Attach: ${on ? 'EPS Only' : 'Combined'}`
}

/** Every term the card shows, with its explanation (each upper-case token of its texts is one). */
export const COMBINED_ATTACH_TERMS: Record<string, { label: string; help: string }> = {
  eps: {
    label: 'EPS',
    help: 'Evolved Packet System: the 4G packet core and its data services, the LTE side of a phone.',
  },
  cs: {
    label: 'CS',
    help: 'Circuit-switched: the 2G and 3G domain for calls and SMS, served by an MSC/VLR.',
  },
  sgs: {
    label: 'SGs',
    help: 'The link between the MME and an MSC/VLR that 4G phones need for CS fallback and for SMS over SGs. This core has none.',
  },
  msc: {
    label: 'MSC/VLR',
    help: 'Mobile Switching Centre with its Visitor Location Register: the circuit-switched core that routes 2G and 3G calls and SMS.',
  },
  csfb: {
    label: 'CSFB',
    help: 'CS fallback: an LTE phone moves to 2G or 3G for a call, which needs an SGs link from the MME to an MSC/VLR.',
  },
  emm: {
    label: 'EMM',
    help: 'EPS Mobility Management: the 4G attach and tracking area procedures between a phone and the MME; its cause codes tell the phone why a request was refused or only partly accepted.',
  },
  tau: {
    label: 'TAU',
    help: 'Tracking area update: a 4G phone registering again with the MME, periodically or after moving; a combined one also asks for CS.',
  },
  ims: {
    label: 'IMS',
    help: 'IP Multimedia Subsystem: voice (VoLTE) and SMS over the data network, through EasyIMS.',
  },
  ip: { label: 'IP', help: 'Internet Protocol: the packet network phones and network functions use.' },
  sms: { label: 'SMS', help: 'Short Message Service: text messages.' },
  mme: { label: 'MME', help: 'Mobility Management Entity: the 4G function that attaches phones.' },
  lte: { label: 'LTE', help: 'Long Term Evolution: the 4G radio between phones and eNodeBs.' },
}
