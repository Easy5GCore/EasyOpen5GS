// The speed test server settings (the Server tab of the Speed tests page and
// the Speed test card of Core setup edit the same plan fields): LibreSpeed's
// defaults, the data networks that serve the page and the URLs phones open.
// Pure functions only (tested in speedserver.test.ts).
import type { CoreDNN as DNN, CoreSite as Site, CoreSpeedTest as SpeedTest } from './api.ts'
import { firstHost } from './core.ts'

/** LibreSpeed's defaults: what a 0 or empty field means (internal/core/speedtest.go). */
export const SPEED_DEFAULTS = {
  download_seconds: 15,
  upload_seconds: 15,
  download_streams: 6,
  upload_streams: 3,
  ping_count: 10,
  chunk_mib: 100,
  overhead_compensation: 1.06,
  port: 80,
} as const

/** The plan's speed test with absent fields filled in (a plan saved before they existed has none). */
export function speedTestOf(site: Site): SpeedTest {
  return { disabled: false, dnns: [], port: 80, ...site.speedtest }
}

/** The value a numeric field shows: the plan's, or LibreSpeed's default when 0 or absent. */
export function effective(st: SpeedTest, key: keyof typeof SPEED_DEFAULTS): number {
  return (st[key] as number | undefined) || SPEED_DEFAULTS[key]
}

/** The data network's gateway: its own, else the first host of its UE pool. */
export function gatewayOf(d: DNN): string {
  return d.gateway || (d.subnet ? firstHost(d.subnet) : '')
}

/** The data networks that serve the page: the named ones, else the first plain (non-IMS, non-XCAP) one. */
export function speedTestNetworks(site: Site, st: SpeedTest): DNN[] {
  const named = (st.dnns ?? [])
    .map((n) => site.dnns.find((d) => d.name.toLowerCase() === n.toLowerCase()))
    .filter((d): d is DNN => !!d)
  if (named.length) return named
  const first = site.dnns.find((d) => !d.purpose)
  return first ? [first] : []
}

/** What phones open on each serving data network (plain http: no certificate for an address like 10.45.0.1). */
export function speedTestURLs(site: Site, st: SpeedTest): { dnn: string; address: string; url: string }[] {
  const port = st.port || SPEED_DEFAULTS.port
  return speedTestNetworks(site, st).flatMap((d) => {
    const address = gatewayOf(d)
    return address ? [{ dnn: d.name, address, url: `http://${address}${port === 80 ? '' : `:${port}`}` }] : []
  })
}

/** The parameters that differ from LibreSpeed's defaults, as the speed-test service is told them. */
export function changedParams(st: SpeedTest): string[] {
  const out: string[] = []
  const num = (name: string, key: keyof typeof SPEED_DEFAULTS) => {
    const v = (st[key] as number | undefined) ?? 0
    if (v > 0 && v !== SPEED_DEFAULTS[key]) out.push(`${name}=${v}`)
  }
  num('time_dl_max', 'download_seconds')
  num('time_ul_max', 'upload_seconds')
  num('xhr_dlMultistream', 'download_streams')
  num('xhr_ulMultistream', 'upload_streams')
  num('count_ping', 'ping_count')
  num('garbagePhp_chunkSize', 'chunk_mib')
  num('overheadCompensationFactor', 'overhead_compensation')
  if (st.log_disabled) out.push('telemetry_level=0')
  return out
}
