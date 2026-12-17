// Human words for raw identifiers the API passes through: audit actors,
// equipment identifiers (PEI), kernel route origins and the listener names
// the firewall and the interfaces list ("Open5GS AMF sbi (EasyIMS)").
// Pure (tested in labels.test.ts).

/** actorLabel names who did something: the EasyIMS link's principal
 * ("link:<name>") reads "EasyIMS link (<name>)"; users and the system keep
 * their names. */
export function actorLabel(name?: string | null): string {
  if (!name) return ''
  const m = /^link:(.+)$/.exec(name)
  return m ? `EasyIMS link (${m[1]})` : name
}

/** pei splits a permanent equipment identifier (TS 29.571 5.3.2: imei-…,
 * imeisv-…, mac-…, eui64-…) into its kind and bare value. */
export function pei(raw?: string | null): { kind: string; value: string } | undefined {
  if (!raw) return undefined
  const m = /^(imeisv|imei|mac|eui64)-(.+)$/i.exec(raw)
  if (!m) return { kind: '', value: raw }
  const kind = { imeisv: 'IMEISV', imei: 'IMEI', mac: 'MAC', eui64: 'EUI-64' }[m[1].toLowerCase()] ?? m[1]
  return { kind, value: m[2] }
}

/** peiText is "IMEISV 4370816125816151" (or the raw value when it has no
 * known prefix). */
export function peiText(raw?: string | null): string {
  const p = pei(raw)
  if (!p) return ''
  return p.kind ? `${p.kind} ${p.value}` : p.value
}

const ORIGINS: Record<string, { label: string; what: string }> = {
  kernel: { label: 'Connected', what: 'added by the kernel for the subnet of an address on this interface' },
  connected: { label: 'Connected', what: 'the subnet of an address on this interface' },
  local: { label: 'Local', what: 'an address of this host' },
  static: { label: 'Static', what: 'set in the network settings' },
  boot: { label: 'Boot', what: 'added while the host started' },
  dhcp: { label: 'DHCP', what: 'from a DHCP server' },
  ra: { label: 'Router advertisement', what: 'from an IPv6 router advertisement (RA)' },
  ospf: { label: 'OSPF', what: 'learned over OSPF (Open Shortest Path First) from a neighbour' },
  bgp: { label: 'BGP', what: 'learned over BGP (Border Gateway Protocol) from a neighbour' },
  zebra: { label: 'FRR', what: 'installed by FRR, the routing daemon' },
  redirect: { label: 'ICMP redirect', what: 'from an ICMP redirect' },
}

// In FRR's routing table "kernel" is a route FRR found in the kernel, put
// there by something else (the network settings), not a connected subnet.
const FRR_ORIGINS: Record<string, { label: string; what: string }> = {
  kernel: { label: 'Kernel', what: 'a route FRR found in the kernel, set outside FRR (such as the default gateway)' },
}

/** routeOrigin is a route's origin as shown: "ospf" → OSPF, "kernel" →
 * Connected (in the kernel's table; FRR's own "kernel" reads Kernel); tip
 * says where it came from, with the raw protocol. */
export function routeOrigin(protocol?: string | null, table: 'kernel' | 'frr' = 'kernel'): { label: string; tip: string } {
  const p = (protocol ?? '').trim()
  const o = (table === 'frr' ? FRR_ORIGINS[p.toLowerCase()] : undefined) ?? ORIGINS[p.toLowerCase()]
  if (!o) return { label: p ? p[0].toUpperCase() + p.slice(1) : '—', tip: p ? `Route protocol "${p}"` : '' }
  return { label: o.label, tip: `${o.label}: ${o.what} (route protocol "${p}")` }
}

const ROLES: Record<string, string> = {
  sbi: 'SBI (HTTP/2)',
  gtpc: 'GTP-C',
  gtpu: 'GTP-U',
  pfcp: 'PFCP',
  diameter: 'Diameter',
  'diameter-tls': 'Diameter over TLS',
  metrics: 'Metrics',
  s1ap: 'S1AP',
  ngap: 'NGAP',
}

/** roleLabel is a listener role as shown: sbi → SBI (HTTP/2), gtpc →
 * GTP-C; "S1-U (GTPU)" → "S1-U (GTP-U)". */
export function roleLabel(role: string): string {
  const r = role.trim()
  if (ROLES[r.toLowerCase()]) return ROLES[r.toLowerCase()]
  return r.replace(/\(([^)]+)\)/g, (_, x: string) => `(${ROLES[x.toLowerCase()] ?? x})`)
}

/** listener parses a binding's "used by" ("Open5GS AMF sbi (EasyIMS)") into
 * its owner, its role as shown and whether it is opened to EasyIMS. Other
 * text ("BIND DNS (EasyIMS)", "The EasyOpen5GS web UI") is the owner. */
export function listener(usedBy: string): { owner: string; role: string; easyims: boolean } {
  let s = usedBy.trim()
  const easyims = / \(EasyIMS\)$/.test(s)
  if (easyims) s = s.slice(0, -' (EasyIMS)'.length)
  const m = /^Open5GS (\S+) (.+)$/.exec(s)
  if (m) return { owner: m[1], role: roleLabel(m[2]), easyims }
  return { owner: s, role: '', easyims }
}

/** listenerText is a "used by" as one line: "Open5GS AMF SBI (HTTP/2)",
 * "Open5GS PCF SBI (HTTP/2), open to EasyIMS". */
export function listenerText(usedBy?: string | null): string {
  if (!usedBy) return ''
  const l = listener(usedBy)
  // Mid-sentence, a role that is a plain word reads in lower case ("AMF
  // metrics"); protocol names keep their capitals.
  const role = l.role === 'Metrics' ? 'metrics' : l.role
  const head = /^Open5GS /.test(usedBy) ? `Open5GS ${l.owner}${role ? ` ${role}` : ''}` : l.owner
  return l.easyims ? `${head}, open to EasyIMS` : head
}
