// IMS & voice: EasyIMS's "Core requirements" (its Packet core page), checked
// from this side against the core in force, the live status and the
// subscribers. Pure (tested in imscheck.test.ts).
import type { Schemas } from './api.ts'

type IMS = Schemas['CoreIMS']
type Site = Schemas['CoreSite']
type View = Schemas['CoreIMSView']
type Status = Schemas['CoreStatus']
type RAN = Schemas['RANState']

/** met: EasyOpen5GS set it and it holds; action: something to do here;
 * warn: set, but the live state disagrees; manual: outside the core (the
 * radio, the phones, EasyIMS), not checkable from here; na: not used. */
export type CheckState = 'met' | 'action' | 'warn' | 'manual' | 'na'

export interface IMSCheck {
  key: string
  title: string
  /** What it is needed for (VoLTE, VoNR, both, QoS, ...). */
  neededFor: string
  state: CheckState
  /** What EasyOpen5GS set or saw. */
  detail: string
  /** What to do when not met. */
  todo?: string
  /** Where to do it. */
  link?: { to: string; label: string }
}

export interface IMSCheckInput {
  /** The IMS settings in force (null before the first deployment). */
  applied: IMS | null | undefined
  site: Site | null | undefined
  view: View | undefined
  status?: Status
  ran?: RAN
  /** Subscribers with the IMS DNN, and all of them (GET /subscribers/facets). */
  withIMS?: number
  subscribers?: number
}

const has4G = (ct: string) => ct === '4g' || ct === 'both'
const has5G = (ct: string) => ct === '5g' || ct === 'both'

export function imsChecklist(x: IMSCheckInput): IMSCheck[] {
  const ims = x.applied
  const site = x.site
  const on = !!ims?.enabled && !!site
  const ct = site?.core_type ?? 'both'
  const both = has4G(ct) && has5G(ct) ? 'VoLTE and VoNR' : has5G(ct) ? 'VoNR' : 'VoLTE'
  const dnnName = ims?.dnn || 'ims'
  const dnn = site?.dnns.find((d) => d.name.toLowerCase() === dnnName.toLowerCase())
  const xcap = site?.dnns.find((d) => d.purpose === 'ut' || d.name.toLowerCase() === 'xcap')
  const liveIMS = x.ran?.dnns.find((d) => d.dnn.toLowerCase() === dnnName.toLowerCase())?.sessions ?? 0
  const setup = { to: '/ims', label: 'IMS & voice settings' }
  const out: IMSCheck[] = []

  // 1. The ims DNN with QCI/5QI 5 in every voice subscriber's profile.
  {
    const subs = x.withIMS ?? -1
    const c: IMSCheck = {
      key: 'ims_apn',
      title: `An ${dnnName} APN/DNN with a QCI/5QI 5 default bearer in every voice subscriber's profile`,
      neededFor: both,
      state: 'action',
      detail: '',
    }
    if (!dnn) {
      c.detail = `The core in force has no ${dnnName} data network.`
      c.todo = 'Turn on the EasyIMS settings: saving them adds the ims data network (and xcap). Then deploy.'
      c.link = setup
    } else if (subs === 0) {
      c.state = 'action'
      c.detail = `The ${dnn.name} data network runs (pool ${dnn.subnet}), but no subscriber has a session on it.`
      c.todo = 'Give voice subscribers the "Data + IMS voice" profile: it adds the ims session with QCI/5QI 5, ARP 1 (and xcap).'
      c.link = { to: '/subscribers', label: 'Subscribers' }
    } else {
      c.state = 'met'
      c.detail = `The ${dnn.name} data network runs (pool ${dnn.subnet})${subs > 0 ? `; ${subs} of ${x.subscribers ?? '?'} subscribers have it` : ''}${liveIMS ? `; ${liveIMS} session${liveIMS === 1 ? '' : 's'} on it now` : ''}. New sessions on it default to QCI/5QI 5, ARP 1.`
    }
    out.push(c)
  }

  // 2. The SMF hands out the P-CSCF.
  {
    const p = on ? (ims?.pcscf ?? []) : (dnn?.pcscf ?? [])
    out.push(
      p.length > 0
        ? {
            key: 'pcscf',
            title: 'The PGW/SMF hands out the EasyIMS P-CSCF address',
            neededFor: both,
            state: 'met',
            detail: `The SMF gives phones on ${dnnName} the P-CSCF ${p.join(', ')} (PCO in 4G, NAS in 5G).`,
          }
        : {
            key: 'pcscf',
            title: 'The PGW/SMF hands out the EasyIMS P-CSCF address',
            neededFor: both,
            state: 'action',
            detail: 'No P-CSCF address is set: phones open the ims session but don\'t know where to register.',
            todo: 'Enter EasyIMS\'s P-CSCF address (an IP: phones get it in PCO/NAS, no name allowed).',
            link: setup,
          },
    )
  }

  // 3. Routing without NAT.
  {
    const c: IMSCheck = { key: 'routing', title: 'IP routing between the UE IMS pool and EasyIMS, without NAT', neededFor: both, state: 'action', detail: '' }
    const nbs = x.status?.bgp.neighbors ?? []
    const est = nbs.filter((n) => n.state === 'Established')
    if (!dnn) {
      c.detail = 'No IMS data network yet.'
      c.link = setup
    } else if (dnn.nat) {
      c.detail = `The ${dnn.name} pool ${dnn.subnet} is NATed: EasyIMS would see this host's address, not the phone's, and can't reach phones.`
      c.todo = 'Turn NAT off for the IMS data network and announce its pool over BGP to EasyIMS.'
      c.link = { to: '/dnn', label: 'Data networks' }
    } else if (dnn.announce && est.length > 0) {
      c.state = 'met'
      c.detail = `The ${dnn.name} pool ${dnn.subnet} is announced over BGP, not NATed; ${est.map((n) => `${n.address} (AS ${n.remote_as})`).join(', ')} established, ${est.reduce((a, n) => a + n.sent, 0)} prefixes sent.`
    } else if (dnn.announce) {
      c.state = 'warn'
      c.detail = `The ${dnn.name} pool ${dnn.subnet} is to be announced over BGP, but ${nbs.length ? 'no BGP session is established' : 'the core has no BGP neighbour'}.`
      c.todo = 'Set EasyIMS as BGP neighbour (EasyIMS settings) and check its side; Network → Dynamic routing shows the session.'
      c.link = { to: '/network', label: 'Network' }
    } else {
      c.state = 'warn'
      c.detail = `The ${dnn.name} pool ${dnn.subnet} is neither NATed nor announced: EasyIMS needs a static route to it through this host.`
      c.todo = 'Announce the pool over BGP to EasyIMS, or add the static route on EasyIMS\'s side.'
      c.link = { to: '/dnn', label: 'Data networks' }
    }
    out.push(c)
  }

  // 4. IMS voice over PS supported (Open5GS advertises it unless no_ims).
  out.push({
    key: 'ims_voice',
    title: 'The MME/AMF advertise "IMS voice over PS supported"',
    neededFor: both,
    state: 'met',
    detail:
      'Open5GS sets the IMS voice over PS indicator in every Attach/Registration Accept unless the global parameter no_ims is true; EasyOpen5GS never sets it.',
  })

  // 5. RAN QCI 1.
  out.push({
    key: 'ran_qci1',
    title: 'The RAN supports a QCI 1 / 5QI 1 voice bearer',
    neededFor: `${both} QoS`,
    state: 'manual',
    detail: 'Voice runs on a dedicated QCI 1 / 5QI 1 bearer the core asks the radio for at call setup. The radio must have a QCI 1 DRB profile.',
    todo: 'Check the eNodeB/gNodeB configuration; a radio without it rejects the bearer and calls fail after ringing.',
    link: { to: '/ran', label: 'Radio access' },
  })

  // 6. Rx: the PCRF accepts the P-CSCF.
  if (has4G(ct)) {
    const id = on ? ims?.pcscf_identity : ''
    const aar = x.status?.diameter?.rx_aar ?? -1
    out.push(
      id
        ? {
            key: 'rx',
            title: 'A PCRF with Rx that accepts the EasyIMS P-CSCF as a Diameter peer',
            neededFor: 'VoLTE QoS',
            state: 'met',
            detail: `The PCRF (${x.view?.pcrf_identity || 'pcrf'}${x.view?.pcrf_address ? `, ${x.view.pcrf_address}:${x.view.pcrf_port}` : ''}) peers with ${id}${ims?.pcscf_address ? ` at ${ims.pcscf_address}:${ims.pcscf_port}` : ''}.${aar >= 0 ? ` Rx AA-Requests since the PCRF started: ${aar}.` : ''}${x.view && !x.view.pcrf_reachable ? ' Its Diameter listens host-locally (L2), so the PCRF connects out to the P-CSCF.' : ''}`,
          }
        : {
            key: 'rx',
            title: 'A PCRF with Rx that accepts the EasyIMS P-CSCF as a Diameter peer',
            neededFor: 'VoLTE QoS',
            state: 'action',
            detail: 'No P-CSCF Diameter identity: the PCRF has no Rx peer, so calls get no voice bearer (QCI 1).',
            todo: 'Enter the P-CSCF Diameter identity (EasyIMS: pcscf.ims.mnc<MNC>.mcc<MCC>.3gppnetwork.org) and port 3871.',
            link: setup,
          },
    )
  } else {
    out.push({ key: 'rx', title: 'A PCRF with Rx that accepts the EasyIMS P-CSCF as a Diameter peer', neededFor: 'VoLTE QoS', state: 'na', detail: 'A 5G-only core has no PCRF: N5 replaces Rx.' })
  }

  // 7. freeDiameter dbg_msg_dumps off.
  out.push({
    key: 'freediameter',
    title: "Open5GS: freeDiameter's message-dump extension (dbg_msg_dumps) off",
    neededFor: 'Reliability',
    state: has4G(ct) ? 'met' : 'na',
    detail: has4G(ct)
      ? 'EasyOpen5GS renders hss.conf, mme.conf, pcrf.conf and smf.conf without dbg_msg_dumps: it holds a lock while it logs and stalls Diameter under load.'
      : 'A 5G-only core runs no freeDiameter.',
  })

  // 8. N5 reachable.
  if (has5G(ct)) {
    out.push(
      on && ims?.n5
        ? {
            key: 'n5',
            title: 'A PCF with N5 (Npcf_PolicyAuthorization) reachable from EasyIMS',
            neededFor: 'VoNR QoS',
            state: x.view?.scp_reachable === false ? 'warn' : 'met',
            detail:
              x.view?.scp_reachable === false
                ? `N5 is on, but the SCP (${x.view?.scp_name}) listens only host-locally: EasyIMS can't reach it. In L2 mode give the core an IMS-facing address.`
                : `EasyIMS's P-CSCF reaches the PCF through the SCP ${x.view?.scp_name || ''}${x.view?.scp_address ? ` (${x.view.scp_address})` : ''}.`,
            link: x.view?.scp_reachable === false ? { to: '/core', label: 'Core setup' } : undefined,
          }
        : {
            key: 'n5',
            title: 'A PCF with N5 (Npcf_PolicyAuthorization) reachable from EasyIMS',
            neededFor: 'VoNR QoS',
            state: 'action',
            detail: 'N5 is off: the P-CSCF can\'t ask the PCF for a 5QI 1 flow, so VoNR calls run without voice QoS.',
            todo: 'Turn N5 on in the EasyIMS settings.',
            link: setup,
          },
    )
  } else {
    out.push({ key: 'n5', title: 'A PCF with N5 (Npcf_PolicyAuthorization) reachable from EasyIMS', neededFor: 'VoNR QoS', state: 'na', detail: 'A 4G-only core has no PCF.' })
  }

  // 9. Same SIM credentials.
  out.push({
    key: 'sim_keys',
    title: 'The same SIM credentials in the core and in EasyIMS',
    neededFor: both,
    state: 'manual',
    detail: 'Without an ISIM the phone uses its USIM for IMS-AKA: EasyIMS needs the same IMSI, K, OPc/OP and AMF as this core. EasyIMS imports them from Open5GS.',
    todo: 'Import the subscribers into EasyIMS (its Subscribers page, from Open5GS), or add them there with the same keys.',
    link: { to: '/subscribers', label: 'Subscribers' },
  })

  // 10. xcap for Ut.
  out.push(
    xcap
      ? {
          key: 'xcap',
          title: 'An xcap APN/DNN for Ut (supplementary services)',
          neededFor: 'Call settings on phones, iPhones above all',
          state: 'met',
          detail: `The ${xcap.name} data network runs (pool ${xcap.subnet}); the voice profile adds it to subscribers.`,
        }
      : {
          key: 'xcap',
          title: 'An xcap APN/DNN for Ut (supplementary services)',
          neededFor: 'Call settings on phones, iPhones above all',
          state: 'action',
          detail: 'No xcap data network: iPhones open an xcap session for Ut and drop IMS registration without it.',
          todo: 'Turn on XCAP in the EasyIMS settings (adds the xcap data network), deploy, then give subscribers the voice profile.',
          link: setup,
        },
  )

  // 11. DNS: the IMS domain.
  out.push(
    on && ims?.dns
      ? {
          key: 'dns',
          title: 'The core resolves the IMS domain through EasyIMS',
          neededFor: 'P-CSCF by name, Rx peer by name',
          state: 'met',
          detail: `BIND forwards ${x.view?.ims_domain || 'the IMS domain'} to EasyIMS's DNS ${ims.dns}${x.view?.dns_address ? `; EasyIMS asks this core's BIND at ${x.view.dns_address} for the epc/5gc names` : ''}.`,
        }
      : {
          key: 'dns',
          title: 'The core resolves the IMS domain through EasyIMS',
          neededFor: 'P-CSCF by name, Rx peer by name',
          state: on && ims?.pcscf_address ? 'na' : 'action',
          detail:
            on && ims?.pcscf_address
              ? 'No EasyIMS DNS forwarder; the PCRF reaches the P-CSCF by its address instead.'
              : 'No EasyIMS DNS forwarder and no P-CSCF address: the PCRF can\'t find the P-CSCF.',
          todo: on && ims?.pcscf_address ? undefined : "Enter EasyIMS's DNS server (BIND forwards the IMS domain to it) or the P-CSCF's Rx address.",
          link: on && ims?.pcscf_address ? undefined : setup,
        },
  )

  // 12. Wi-Fi calling (ePDG AAA, and what the ePDG must reach).
  const aaa = on ? (ims?.aaa_peers ?? []) : []
  const needs = on ? (x.view?.epdg_needs ?? []) : []
  const wifiTitle = 'Wi-Fi calling (ePDG): reaches the SMF (S2b), the UPF, the HSS (SWx) and the SMF (S6b)'
  const where = (n: (typeof needs)[number]) =>
    `${n.interface}: ${n.proto.toUpperCase()} ${n.port} on ${n.address || 'a host-local address'} (${n.nf.toUpperCase()}), open to ${n.from}`
  const stuck = needs.filter((n) => !n.reachable)
  if (aaa.length === 0 && !ims?.epdg) {
    out.push({
      key: 'wifi',
      title: wifiTitle,
      neededFor: 'VoWiFi',
      state: 'na',
      detail: "No ePDG or AAA server set: Wi-Fi calling is not in use. Enter the ePDG's address and its AAA identity and address to use it.",
    })
  } else if (stuck.length > 0) {
    out.push({
      key: 'wifi',
      title: wifiTitle,
      neededFor: 'VoWiFi',
      state: 'action',
      detail: `The ePDG can't reach: ${stuck.map(where).join('; ')}.`,
      todo: 'In L2 mode give every function its own address (Core settings, Networking: "An address per function"), or use L3 mode.',
      link: { to: '/core', label: 'Core settings' },
    })
  } else {
    out.push({
      key: 'wifi',
      title: wifiTitle,
      neededFor: 'VoWiFi',
      state: 'met',
      detail:
        (aaa.length ? `The HSS (SWx) and SMF (S6b) peer with ${aaa.map((a) => `${a.identity}${a.address ? ` at ${a.address}` : ''}`).join(', ')}. ` : '') +
        (needs.length ? `The ePDG reaches: ${needs.map(where).join('; ')}.` : ''),
    })
  }

  // 13. SMS over IMS.
  out.push(
    on && ims?.sms_over_ims
      ? { key: 'smsc', title: 'SMS over IMS: the HSS names the SMSC', neededFor: 'SMS', state: 'met', detail: `The HSS gives ${ims.sms_over_ims} as SMS over IMS.` }
      : { key: 'smsc', title: 'SMS over IMS: the HSS names the SMSC', neededFor: 'SMS', state: 'na', detail: 'No SMSC set: SMS over IMS is not offered.' },
  )

  return out
}

/** checkCounts sums the states for the header badge. */
export function checkCounts(cs: IMSCheck[]): Record<CheckState, number> {
  const out: Record<CheckState, number> = { met: 0, action: 0, warn: 0, manual: 0, na: 0 }
  for (const c of cs) out[c.state]++
  return out
}

const stateWord: Record<CheckState, string> = {
  met: 'met',
  action: 'needs action',
  warn: 'check',
  manual: 'outside the core',
  na: 'not used',
}

export const checkWord = (s: CheckState) => stateWord[s]

/** checklistMarkdown is the list as Markdown (Copy as Markdown). */
export function checklistMarkdown(cs: IMSCheck[]): string {
  const lines = ['# EasyIMS core requirements (EasyOpen5GS)', '']
  cs.forEach((c, i) => {
    lines.push(`${i + 1}. **${c.title}** (${c.neededFor}): ${stateWord[c.state]}`)
    lines.push(`   ${c.detail}`)
    if (c.todo) lines.push(`   To do: ${c.todo}`)
  })
  return lines.join('\n') + '\n'
}
