// The Chrony page's Settings view: the directive table (GET /chrony/spec)
// turned into forms, and the configuration (GET /chrony/config) into the
// lines of each directive. Pure functions: tested in chrony.test.ts.
import type { components } from '@/api/schema'

export type ChronySpec = components['schemas']['ChronySpec']
export type DirectiveDoc = components['schemas']['ChronyDirectiveDoc']
export type ArgSpec = components['schemas']['Arg']
export type OptionSpec = components['schemas']['OptionSpec']
export type DriverSpec = components['schemas']['Driver']
export type ManualOption = components['schemas']['Option']
export type ChronyConfig = components['schemas']['ChronyConfigView']
export type ConfEntry = components['schemas']['ConfEntry']
export type ChronyLine = components['schemas']['Line']
export type ChronyOpt = components['schemas']['Opt']
export type LineChange = components['schemas']['LineChange']

/** What a repeat rule means to the reader. */
export const REPEAT_TEXT: Record<string, { label: string; tip: string }> = {
  once: { label: 'one value', tip: 'Given more than once, chronyd keeps the last line it reads.' },
  add: { label: 'one per line', tip: 'Every line adds one more (a source, a directory, a certificate).' },
  family: { label: 'one per address family', tip: 'The last line per address family (IPv4, IPv6; for bindcmdaddress also the socket) counts.' },
  order: { label: 'rules in order', tip: 'Every line adds a rule; for the same network the later rule wins.' },
  flags: { label: 'adds what it names', tip: 'Every line adds the items it names.' },
}

/** byGroup lists the directives of each group (aliases and obsolete
 * directives only when the configuration uses them). */
export function byGroup(spec: ChronySpec, cfg?: ChronyConfig): Map<string, DirectiveDoc[]> {
  const used = new Set((cfg?.entries ?? []).map((e) => e.parsed?.directive).filter(Boolean))
  const out = new Map<string, DirectiveDoc[]>(spec.groups.map((g) => [g, []]))
  for (const d of spec.directives) {
    if ((d.alias || d.obsolete) && !used.has(d.name)) continue
    if (!out.has(d.group)) out.set(d.group, [])
    out.get(d.group)!.push(d)
  }
  return out
}

/** firstWord is the directive a line names (lower case), also when chronyd
 * would reject it. */
export function firstWord(text: string): string {
  return text.trim().replace(/^[!;#%]+\s*/, '').split(/\s+/)[0]?.toLowerCase() ?? ''
}

/** entriesOf are the lines of one directive in chronyd's reading order:
 * the ones it reads first, then commented-out ones and lines of files it
 * doesn't read. */
export function entriesOf(cfg: ChronyConfig | undefined, d: DirectiveDoc): ConfEntry[] {
  const names = new Set([d.name])
  const list = (cfg?.entries ?? []).filter((e) => names.has(e.parsed?.directive ?? firstWord(e.text)))
  return [...list].sort((a, b) => {
    const ra = a.enabled && a.read ? 0 : 1
    const rb = b.enabled && b.read ? 0 : 1
    if (ra !== rb) return ra - rb
    if (ra === 0) return (a.order ?? 0) - (b.order ?? 0)
    return a.file.localeCompare(b.file) || a.line - b.line
  })
}

/** activeCount is how many lines of a directive chronyd uses. */
export function activeCount(entries: ConfEntry[]): number {
  return entries.filter((e) => e.enabled && e.read && e.effective).length
}

/** emptyLine starts a new line of a directive in one of its forms. */
export function emptyLine(d: DirectiveDoc, form = 0): ChronyLine {
  if (d.name === 'refclock') return { directive: d.name, form: 0, args: [d.drivers?.[0]?.name ?? '', ''], options: [], driver_options: [] }
  const f = d.forms?.[form] ?? []
  return { directive: d.name, form, args: f.map(() => ''), options: [], driver_options: [] }
}

/** normalized fills a parsed line's args to its form's length. */
export function normalized(d: DirectiveDoc, l: ChronyLine): ChronyLine {
  const base = emptyLine(d, l.form ?? 0)
  const args = base.args.map((_, i) => l.args?.[i] ?? '')
  return { ...l, form: l.form ?? 0, args: d.name === 'refclock' ? [l.args?.[0] ?? '', l.args?.[1] ?? ''] : args, options: l.options ?? [], driver_options: l.driver_options ?? [] }
}

/** renderLine writes a line as chronyd reads it (the server's Render). */
export function renderLine(l: ChronyLine): string {
  const parts = [l.directive]
  if (l.directive === 'refclock') {
    let p = l.args?.[1] ?? ''
    for (const o of l.driver_options ?? []) p += `:${o.name}${o.value ? `=${o.value}` : ''}`
    parts.push(l.args?.[0] ?? '', p)
  } else {
    for (const a of l.args ?? []) {
      const v = a.trim().split(/\s+/).filter(Boolean).join(' ')
      if (v) parts.push(v)
    }
  }
  for (const o of l.options ?? []) {
    parts.push(o.name)
    if (o.value) parts.push(o.value)
  }
  return parts.filter((p) => p !== '').join(' ')
}

/** manualDoc finds the manual's text of an option, driver or driver option
 * (case is ignored: the manual writes drivers in capitals). */
export function manualDoc(docs: ManualOption[] | null | undefined, name: string, driver?: string): ManualOption | undefined {
  const list = driver ? manualDoc(docs, driver)?.sub ?? [] : docs ?? []
  return list.find((o) => o.name.toLowerCase() === name.toLowerCase())
}

/** formLabel names a form by its arguments ("hostname", "file interval"). */
export function formLabel(form: ArgSpec[]): string {
  if (!form.length) return 'no arguments'
  return form.map((a) => (a.type === 'keyword' ? a.literal : a.name) + (a.optional ? '?' : '')).join(' ')
}

/** argHint is what the form says under an argument: its type, range, unit
 * and where a path may point. */
export function argHint(a: ArgSpec): string {
  const bits: string[] = []
  const range = a.min !== undefined && a.min !== null && a.max !== undefined && a.max !== null ? `${a.min} to ${a.max}` : a.min !== undefined && a.min !== null ? `at least ${a.min}` : a.max !== undefined && a.max !== null ? `at most ${a.max}` : ''
  switch (a.type) {
    case 'int':
      bits.push(`whole number${range ? ` ${range}` : ''}`)
      break
    case 'float':
      bits.push(`number${range ? ` ${range}` : ''}`)
      break
    case 'port':
      bits.push('UDP/TCP port (0 to 65535)')
      break
    case 'host':
      bits.push('hostname or IP address')
      break
    case 'ip':
      bits.push('IP address')
      break
    case 'subnet':
      bits.push('address or network (CIDR, or a short form like 192.168)')
      break
    case 'interface':
      bits.push('network interface name')
      break
    case 'refid':
      bits.push('reference ID (up to 4 characters, or 8 hex digits)')
      break
    case 'timezone':
      bits.push('timezone name (e.g. right/UTC)')
      break
    case 'email':
      bits.push('mail address or local user')
      break
    case 'cmdaddress':
      bits.push('IP address, or the command socket path under /run/chrony')
      break
    case 'path':
      bits.push(a.dir ? 'directory' : a.glob ? 'file or pattern' : 'file')
      break
  }
  if (a.unit) bits.push(`in ${a.unit === 's' ? 'seconds' : a.unit === 'ppm' ? 'ppm' : a.unit}`)
  if (a.paths?.length) bits.push(`allowed: ${a.paths.join(', ')}`)
  if (a.repeat) bits.push('several values separated by spaces')
  if (a.optional) bits.push('optional')
  return bits.join('; ')
}

/** setOpt sets, adds (on) or removes (off) an option; a repeatable option
 * keeps one entry per value. */
export function setOpt(opts: ChronyOpt[], name: string, on: boolean, value = ''): ChronyOpt[] {
  const i = opts.findIndex((o) => o.name === name)
  if (!on) return opts.filter((o) => o.name !== name)
  if (i < 0) return [...opts, { name, value }]
  const out = [...opts]
  out[i] = { name, value }
  return out
}

/** fieldErrors maps a 422's details (body.changes[0].value.args.1) to the
 * form's fields ("args.1", "options.minpoll", "driver_options.perm", "" for
 * the line as a whole). */
export function fieldErrors(err: unknown): Record<string, string> {
  const out: Record<string, string> = {}
  const e = err as { detail?: string; errors?: { location?: string; message?: string }[] } | undefined
  for (const x of e?.errors ?? []) {
    const m = /^body\.changes\[\d+\]\.value\.?(.*)$/.exec(x.location ?? '')
    const k = m ? m[1] : ''
    out[k] = out[k] ? `${out[k]}; ${x.message ?? ''}` : (x.message ?? '')
  }
  if (!Object.keys(out).length && e?.detail) out[''] = e.detail
  return out
}

/** entryWhere says where a line is and how chronyd treats it. */
export function entryState(e: ConfEntry): { label: string; tone: 'ok' | 'neutral' | 'warn' | 'err' | 'info'; tip: string } {
  if (e.error) return { label: 'rejected', tone: 'err', tip: `chronyd would refuse this line: ${e.error}` }
  // A commented-out line is never read: say why first.
  if (!e.enabled) return { label: 'commented out', tone: 'neutral', tip: 'The line is commented out: chronyd ignores it. Enable brings it back.' }
  if (!e.read) return { label: 'not read', tone: 'neutral', tip: 'chronyd does not read this file (nothing includes it).' }
  if (e.overridden_by) return { label: 'overridden', tone: 'warn', tip: `A later line counts instead: ${e.overridden_by.file}:${e.overridden_by.line}.` }
  return { label: 'in use', tone: 'ok', tip: 'chronyd uses this line.' }
}

/** shortPath shows a chrony file relative to /etc/chrony. */
export function shortPath(p: string): string {
  return p.startsWith('/etc/chrony/') ? p.slice('/etc/chrony/'.length) : p
}

/** pollSeconds turns chronyc's log2 interval into seconds. */
export function pollSeconds(log2?: number | null): number | undefined {
  if (log2 === undefined || log2 === null) return undefined
  return 2 ** log2
}
