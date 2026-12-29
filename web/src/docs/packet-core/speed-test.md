---
title: Speed test
summary: A LibreSpeed page on the UE pools' gateway addresses, so a phone measures its download, upload, ping and jitter through the radio, UPF and core; every field of the Speed test card and of the Server section on the Speed tests page, the address to type, the test parameters, and how it is kept off the management network.
order: 7
routes: [/core, /speedtests]
tags: [speed test, server section, test duration, streams, overhead compensation, speedtest, LibreSpeed, throughput, download, upload, ping, jitter, gateway, ogstun, UE pool, port 80, firewall]
---

The **Speed test** card (on by default) in the **Data networks** step of [Core settings](/core), or the **Server** tab of the [Speed tests](/speedtests) page (the same settings, see below), turns the core into its own speed-test server. A phone with a data session opens `http://<gateway>` in its browser (for the default internet pool, `http://10.45.0.1`), presses **Start**, and gets download, upload, ping and jitter measured **through the radio, the UPF and the core**, with no internet path or third party in between. Use it to check what a radio, a UPF backend (see [UPF data plane](/docs/packet-core/upf-data-plane)) or a pool really delivers.

## How the phone reaches it

Each data network's **gateway** address (the first host of its UE pool, such as `10.45.0.1`) sits on the **ogstun** interface the UPF uses. A packet from a phone to its gateway goes up GTP-U to the UPF, which hands it to the host over ogstun; the host sees a packet for one of its own addresses and delivers it to the speed-test service listening there. Replies take the reverse path. The speed-test service binds the gateway address itself, so it answers on that address and no other.

## Fields

| Field | Meaning |
|---|---|
| **Speed test** | **On by default**, for new cores and for plans saved before the feature existed; a plan you turned it off in stays off. On: the core runs `easyopen5gs-speedtest.service` and the firewall opens its port to the UE pools. Turning it off stops and disables the service at the next deployment. |
| **Port** | TCP port, 1–65535. 0 or empty: 80, so phones need type no port. If you pick another port, the phone must add it (`http://10.45.0.1:8080`). |
| **Address phones open** | Read-only: the URL for each chosen data network. Plain `http` (there is no certificate for an address like 10.45.0.1). |
| **Data networks** | The data networks whose gateway serves the page. None selected: the first data network that is not for IMS or XCAP (the internet one). A phone sees only the gateway of the network its own session is on, so select every network you want to test over. |

## The Server section

The **Server** section of the **Speed tests** page edits the speed test's plan fields without going through the Core setup wizard. It is the **same plan**, not a copy: it loads and saves the core draft, so a change made here shows in the Speed test card and the other way round. Like every core change it only becomes live when you **Review & deploy** from the bottom bar; **Save draft** keeps it unapplied. The section needs the **config.read** permission to open and **config.write** to change.

Besides the card's fields above (**Enabled**, **Port**, **Data networks**, **Address phones open**), the section shows the **listen address per data network** and the **test parameters**. The page starts with these values on every phone, so all of them run the same test. A value equal to LibreSpeed's default is not sent to the service, so a core that never touched them keeps the unit it had.

| Field | LibreSpeed name | Default | Meaning |
|---|---|---|---|
| **Listen address per data network** | | gateway | Read-only: always the data network's **gateway** (the first address of its UE pool). See below for why it cannot be another address. |
| **Download duration** | `time_dl_max` | 15 s | Longest the download phase runs, 1-300. The test may end sooner on a fast path. |
| **Upload duration** | `time_ul_max` | 15 s | Longest the upload phase runs, 1-300. |
| **Ping count** | `count_ping` | 10 | Ping requests the latency and jitter are taken from, 1-100. |
| **Download streams** | `xhr_dlMultistream` | 6 | Parallel download connections, 1-32. More streams fill a fast path but need more phone memory. |
| **Upload streams** | `xhr_ulMultistream` | 3 | Parallel upload connections, 1-32. |
| **Chunk size** | `garbagePhp_chunkSize` | 100 MiB | Size of each download request, 1-1024. The phone stops a request when the phase time is up. |
| **Overhead compensation** | `overheadCompensationFactor` | 1.06 | Factor the measured speed is multiplied by for TCP, IP and GTP-U headers, 1-2. 1 shows the raw payload rate. |
| **Log results** | `telemetry_level` | on | On: every finished test is saved on the Results section. Off: the page does not post results (`telemetry_level` 0) and the service refuses any it still gets; tests already saved stay. |

The service reads the non-default values as `-set name=value` arguments of its `ExecStart` line and writes them into the page it serves (`index.html`), as `setParameter` calls; only these eight names and numeric values are accepted, nothing else is ever put into the page.

### What applying does

**Review & deploy** shows the files the deployment writes and the services it restarts, as everywhere in the app. A change on the Server section rewrites `/etc/systemd/system/easyopen5gs-speedtest.service` (a parameter or address change) and, for a new port or a data network change, the firewall rule that opens the port to the UE pools. Only **`easyopen5gs-speedtest.service`** is restarted: no Open5GS function is touched and phones stay attached. A speed test running on a phone at that moment is cut short. If the draft holds other core changes they are in the same deployment, and the review lists them. A file you edited by hand is merged where possible and asked about per file, never overwritten without asking.

### Why the listen address is the gateway only

A speed test could in principle listen on another address of the UE pool, but that is refused on purpose. The SMF hands out every address of a pool except the gateway to phones, so a second listen address would be given to a phone as its own address sooner or later and the two would collide. Making that address safe would mean adding it to **ogstun**, the interface the UPF and every UE pool depend on, which the speed test must never disturb. The gateway already is the core's own address on ogstun, so it needs no change to the interface.

## RAT on the page

Next to the address, the page shows which RAT the phone is on: **4G (LTE)** or **5G (NR)** (or Wi-Fi), with the cell and the radio's name when known, for example `5G (NR) · cell 4660 · gnb-1`. The phone asks for it right after it learns its address, at the start of every test, through `backend/rat` on the same speed test server; the server looks the address up through the management service's local socket (`GET /whois?ip=`, read-only, UE pool addresses only and rate-limited). The page never shows the IMSI or MSISDN, and the answer carries neither. If the lookup fails the page shows just the address. The RAT at that moment is also kept as the result's **RAT at the start**: see [Speed test results](/docs/packet-core/speed-test-results).

## Security

- The page is open to the **UE pools only**: the firewall rule matches the gateway address as destination and the core's UE pools as source. The management network and every other interface get nothing, and no listener binds a management address.
- It runs as an unprivileged throwaway user that can only bind a low port, with a read-only file system.
- Each finished test is saved with the UE that ran it: see [Speed test results](/docs/packet-core/speed-test-results). Only results from the core's own UE pools are accepted, and the speed-test service itself has no database access: it hands the result to the management service on a local socket, and asks the same socket which RAT and cell an address is on (never who the subscriber is).

## See also

For TCP and UDP, several streams, a fixed UDP rate and live per-second charts, the core also has a built-in [iperf3 server](/docs/packet-core/iperf) on the same gateway addresses.

## Notes

- Download and upload use many parallel streams and send random data, so the numbers show what the path can carry. A UE pool with NAT off still reaches its gateway: the gateway is the core itself.
- The page, `speedtest.js` and `speedtest_worker.js` are the LibreSpeed web client (LGPL-3.0); the licence is served next to them at `/LICENSE.librespeed-LGPL-3.0`. The server side is EasyOpen5GS's own.
