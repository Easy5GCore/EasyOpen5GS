// The Services page's groups: by role, as the sidebar's component groups
// and the Health page (Access & mobility, Sessions & user plane, ...), not by
// generation. Pure (tested in servicegroups.test.ts).

export interface ServiceGroup {
  key: string
  title: string
  /** One line on what the group's units do. */
  description: string
}

export const SERVICE_GROUPS: ServiceGroup[] = [
  {
    key: 'access',
    title: 'Access & mobility',
    description:
      'Where phones and radios sign in: the MME (4G: eNodeBs over S1-MME, attach and tracking-area updates) and the AMF (5G: gNodeBs over N2, registration and mobility).',
  },
  {
    key: 'sessions',
    title: 'Sessions & user plane',
    description:
      'Data sessions and the traffic itself: the SMF sets sessions up (it is the PGW-C in 4G), the UPF forwards user data (PGW-U, N3/S5-U); the SGW-C and SGW-U sit between the eNodeBs and them in 4G.',
  },
  {
    key: 'subscriber',
    title: 'Subscriber data & policy',
    description:
      'Who may attach and with which rights: the HSS (4G, Diameter S6a) and the UDM, UDR and AUSF (5G) hold the SIM keys and profiles from MongoDB; the PCRF (4G, Gx/Rx) and PCF (5G) decide QoS, such as voice bearers.',
  },
  {
    key: 'framework',
    title: 'Service framework',
    description:
      'The 5G core\'s plumbing: the NRF registers every 5G function, the SCP relays their HTTP/2 (SBI) requests, the NSSF picks slices, the BSF binds sessions to their PCF.',
  },
  {
    key: 'data',
    title: 'Diameter & data stores',
    description: 'MongoDB holds the subscribers the HSS, UDR, PCRF and PCF read.',
  },
  {
    key: 'platform',
    title: 'Platform',
    description:
      'Host services the core relies on: BIND answers the core\'s 3GPP names, Chrony keeps time (and serves it to radios), FRR routes, Prometheus and Grafana keep the metrics.',
  },
  {
    key: 'management',
    title: 'EasyOpen5GS',
    description: 'This appliance: the API and web interface, and the root agent that applies changes.',
  },
  { key: 'other', title: 'Other', description: 'Units EasyOpen5GS manages that fit none of the groups above.' },
]

const NF_GROUP: Record<string, string> = {
  mme: 'access',
  amf: 'access',
  smf: 'sessions',
  upf: 'sessions',
  sgwc: 'sessions',
  sgwu: 'sessions',
  hss: 'subscriber',
  udm: 'subscriber',
  udr: 'subscriber',
  ausf: 'subscriber',
  pcrf: 'subscriber',
  pcf: 'subscriber',
  nrf: 'framework',
  scp: 'framework',
  nssf: 'framework',
  bsf: 'framework',
  sepp: 'framework',
}

/** serviceGroup is a unit's group key, from its name (open5gs-<nf>d) and
 * the agent's group (epc, 5gc, data, host, management). */
export function serviceGroup(name: string, group?: string | null): string {
  const nf = /^open5gs-([a-z]+?)d(\.service)?$/.exec(name)?.[1]
  if (nf && NF_GROUP[nf]) return NF_GROUP[nf]
  if (/^(mongod|mongodb)(\.service)?$/.test(name)) return 'data'
  if (group === 'management' || name.startsWith('easyopen5gs-')) return 'management'
  if (group === 'data') return 'data'
  if (group === 'host' || /^(named|bind9|chrony|chronyd|frr|grafana-server|prometheus.*)(\.service)?$/.test(name)) return 'platform'
  return 'other'
}

/** UNIT_TITLES name the units that share a component's title (the
 * Prometheus component runs Prometheus and two exporters) or have none
 * (FRR, the appliance's own units). */
const UNIT_TITLES: Record<string, string> = {
  'prometheus.service': 'Prometheus',
  'prometheus-node-exporter.service': 'Node exporter',
  'prometheus-bind-exporter.service': 'BIND exporter',
  'prometheus-frr-exporter.service': 'FRR exporter',
  'prometheus-mongodb-exporter.service': 'MongoDB exporter',
  'frr.service': 'FRR (routing)',
  'easyopen5gs-api.service': 'EasyOpen5GS API',
  'easyopen5gs-agent.service': 'EasyOpen5GS agent',
}

/** unitTitle is a unit's name as shown: its own title when several units
 * share a component (the exporters), else the component's title, else the
 * unit name without ".service". */
export function unitTitle(u: { name: string; title?: string | null }): string {
  return UNIT_TITLES[u.name] ?? (u.title || u.name.replace(/\.service$/, ''))
}

/** NF_ORDER sorts the functions inside a group as the sidebar does. */
const NF_ORDER = ['mme', 'amf', 'smf', 'upf', 'sgwc', 'sgwu', 'hss', 'udm', 'udr', 'ausf', 'pcrf', 'pcf', 'nrf', 'scp', 'nssf', 'bsf']

/** groupServices groups and orders units for the page. */
export function groupServices<T extends { name: string; group?: string | null }>(units: T[]): { group: ServiceGroup; units: T[] }[] {
  const by = new Map<string, T[]>()
  for (const u of units) {
    const k = serviceGroup(u.name, u.group)
    by.set(k, [...(by.get(k) ?? []), u])
  }
  const rank = (n: string) => {
    const nf = /^open5gs-([a-z]+?)d/.exec(n)?.[1] ?? ''
    const i = NF_ORDER.indexOf(nf)
    return i < 0 ? 100 : i
  }
  return SERVICE_GROUPS.filter((g) => by.has(g.key)).map((g) => ({
    group: g,
    units: [...by.get(g.key)!].sort((a, b) => rank(a.name) - rank(b.name) || a.name.localeCompare(b.name)),
  }))
}
