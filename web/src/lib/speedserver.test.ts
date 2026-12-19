import test from 'node:test'
import assert from 'node:assert/strict'
import type { CoreSite as Site, CoreSpeedTest } from './api.ts'
import { changedParams, effective, speedTestNetworks, speedTestOf, speedTestURLs } from './speedserver.ts'

const site = {
  dnns: [
    { name: 'internet', subnet: '10.45.0.0/24', gateway: '', purpose: '' },
    { name: 'ims', subnet: '10.46.0.0/24', gateway: '10.46.0.1', purpose: 'ims' },
    { name: 'corp', subnet: '10.47.0.0/24', gateway: '', purpose: '' },
  ],
} as unknown as Site

test('no data network named: the first plain one serves, on the pool gateway', () => {
  const st = speedTestOf(site)
  assert.deepEqual(speedTestNetworks(site, st).map((d) => d.name), ['internet'])
  assert.deepEqual(speedTestURLs(site, st), [{ dnn: 'internet', address: '10.45.0.1', url: 'http://10.45.0.1' }])
})

test('named networks (any case) serve, a non-default port is in the URL', () => {
  const st = { ...speedTestOf(site), dnns: ['CORP', 'ims'], port: 8080 }
  assert.deepEqual(
    speedTestURLs(site, st).map((u) => u.url),
    ['http://10.47.0.1:8080', 'http://10.46.0.1:8080'],
  )
})

test('a plan saved before the parameters existed shows LibreSpeed defaults and sends nothing', () => {
  const st = speedTestOf({ ...site, speedtest: { disabled: false, dnns: null, port: 0 } as CoreSpeedTest })
  assert.equal(effective(st, 'download_seconds'), 15)
  assert.equal(effective(st, 'overhead_compensation'), 1.06)
  assert.equal(effective(st, 'port'), 80)
  assert.deepEqual(changedParams(st), [])
})

test('only parameters that differ from the defaults are sent, in the page names', () => {
  const st = { ...speedTestOf(site), download_seconds: 15, upload_seconds: 5, download_streams: 8, overhead_compensation: 1.1, chunk_mib: 25, log_disabled: true }
  assert.deepEqual(changedParams(st), ['time_ul_max=5', 'xhr_dlMultistream=8', 'garbagePhp_chunkSize=25', 'overheadCompensationFactor=1.1', 'telemetry_level=0'])
})
