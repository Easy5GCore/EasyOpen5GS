// The URL search validators the router needs up front. They live here, not
// in the pages, so that the router can load every page lazily (the pages
// pull in Monaco and other large modules) and still check ?tab=, ?board= and
// the log filters synchronously.

/* ---------- Logs ---------- */

export const LOGS_SEARCH_KEYS = [
  'tab',
  'fn',
  'unit',
  'prio',
  'q',
  're',
  'callid',
  'sub',
  'ip',
  'range',
  'since',
  'until',
] as const
export type LogsSearch = Partial<Record<(typeof LOGS_SEARCH_KEYS)[number], string>>

/** validateLogsSearch keeps the log filter in the URL (shareable views). */
export function validateLogsSearch(s: Record<string, unknown>): LogsSearch {
  const out: LogsSearch = {}
  for (const k of LOGS_SEARCH_KEYS) {
    const v = s[k]
    if ((typeof v === 'string' && v !== '') || typeof v === 'number') {
      out[k] = String(v)
    }
  }
  return out
}

/* ---------- System ---------- */

export type SystemTab = 'host' | 'os' | 'tls' | 'cpu' | 'diag' | 'backup' | 'ha' | 'about'
// "time" is the tab that moved to the Chrony page: old links go there.
export const SYSTEM_TABS: (SystemTab | 'time')[] = ['host', 'os', 'tls', 'cpu', 'diag', 'backup', 'ha', 'about', 'time']

/** validateSystemSearch keeps a known tab (/system?tab=tls), so docs and other pages can link to it. */
export function validateSystemSearch(s: Record<string, unknown>): {
  tab?: SystemTab | 'time'
} {
  return typeof s.tab === 'string' && SYSTEM_TABS.includes(s.tab as SystemTab) ? { tab: s.tab as SystemTab } : {}
}

/* ---------- Dashboards ---------- */

/** validateDashboardsSearch keeps ?board=<uid>, so other pages can link to a dashboard (lib/dashboards.ts). */
export function validateDashboardsSearch(s: Record<string, unknown>): {
  board?: string
} {
  return typeof s.board === 'string' && /^[a-z0-9-]{1,40}$/.test(s.board) ? { board: s.board } : {}
}
