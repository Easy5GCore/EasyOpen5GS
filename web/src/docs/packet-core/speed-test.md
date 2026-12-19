---
title: Speed test
summary: A LibreSpeed page on the UE pools' gateway addresses, so a phone measures its download, upload, ping and jitter through the radio, UPF and core; every field of the Speed test card, the address to type, and how it is kept off the management network.
order: 7
routes: [/core]
tags: [speed test, speedtest, LibreSpeed, throughput, download, upload, ping, jitter, gateway, ogstun, UE pool, port 80, firewall]
---

The **Speed test** card (on by default) in the **Data networks** step of [Core settings](/core) turns the core into its own speed-test server. A phone with a data session opens `http://<gateway>` in its browser (for the default internet pool, `http://10.45.0.1`), presses **Start**, and gets download, upload, ping and jitter measured **through the radio, the UPF and the core**, with no internet path or third party in between. Use it to check what a radio, a UPF backend (see [UPF data plane](/docs/packet-core/upf-data-plane)) or a pool really delivers.

## How the phone reaches it

Each data network's **gateway** address (the first host of its UE pool, such as `10.45.0.1`) sits on the **ogstun** interface the UPF uses. A packet from a phone to its gateway goes up GTP-U to the UPF, which hands it to the host over ogstun; the host sees a packet for one of its own addresses and delivers it to the speed-test service listening there. Replies take the reverse path. The speed-test service binds the gateway address itself, so it answers on that address and no other.

## Fields

| Field | Meaning |
|---|---|
| **Speed test** | **On by default**, for new cores and for plans saved before the feature existed; a plan you turned it off in stays off. On: the core runs `easyopen5gs-speedtest.service` and the firewall opens its port to the UE pools. Turning it off stops and disables the service at the next deployment. |
| **Port** | TCP port, 1–65535. 0 or empty: 80, so phones need type no port. If you pick another port, the phone must add it (`http://10.45.0.1:8080`). |
| **Address phones open** | Read-only: the URL for each chosen data network. Plain `http` (there is no certificate for an address like 10.45.0.1). |
| **Data networks** | The data networks whose gateway serves the page. None selected: the first data network that is not for IMS or XCAP (the internet one). A phone sees only the gateway of the network its own session is on, so select every network you want to test over. |

## Security

- The page is open to the **UE pools only**: the firewall rule matches the gateway address as destination and the core's UE pools as source. The management network and every other interface get nothing, and no listener binds a management address.
- It runs as an unprivileged throwaway user that can only bind a low port, with a read-only file system.
- Each finished test is saved with the UE that ran it: see [Speed test results](/docs/packet-core/speed-test-results). Only results from the core's own UE pools are accepted, and the speed-test service itself has no database access: it hands the result to the management service on a local socket.

## Notes

- Download and upload use many parallel streams and send random data, so the numbers show what the path can carry. A UE pool with NAT off still reaches its gateway: the gateway is the core itself.
- The page, `speedtest.js` and `speedtest_worker.js` are the LibreSpeed web client (LGPL-3.0); the licence is served next to them at `/LICENSE.librespeed-LGPL-3.0`. The server side is EasyOpen5GS's own.
