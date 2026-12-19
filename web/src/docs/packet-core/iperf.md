---
title: iperf3 server
summary: A built-in iperf3 server on the UE pools' gateway addresses; every test a phone runs is logged with full statistics, the UE that ran it, its RAT (4G or 5G) and the user-plane setup, with live view, summary and history; every setting, column and field explained.
order: 9
routes: [/iperf]
tags: [iperf, iperf3, throughput, UDP, TCP, bidir, reverse, retransmits, RTT, cwnd, jitter, loss, RAT, 4G, 5G, LTE, NR, live, instances, ports, 5201, firewall, gateway, ogstun, UE pool, speed test]
---

The **iperf3** page (under **Packet core**, after **Speed tests**) is a built-in [iperf3](https://iperf.fr) server for phones. A phone with a data session runs any iperf3 client app against the core's gateway address (for the default internet pool, `10.45.0.1`) and measures what the radio, the UPF and the core carry. Unlike the [speed test](/docs/packet-core/speed-test) page it gives you the full iperf3 toolbox: TCP and UDP, upload, download and both ways at once, several streams, a fixed UDP rate. **Every test is logged** with its statistics, the UE that ran it and the RAT it ran on, so results compare themselves.

The server is **off until you turn it on**. Everything about it is part of the core plan, so it is set in **Data networks** (the **iperf3 server** card) or on the page's **Server** tab: both edit the same settings. Applying them restarts only the iperf3 service and opens or closes its firewall ports; the Open5GS functions are never touched.

## How the phone reaches it

Each data network's **gateway** address (the first host of its UE pool) sits on the **ogstun** interface the UPF uses. A packet from a phone to its gateway goes up GTP-U to the UPF, which hands it to the host over ogstun; the host delivers it to the iperf3 server listening on that address. Replies take the reverse path. Every server process binds exactly one gateway address, so nothing listens on a management address, and the firewall opens the ports to the UE pools only.

iperf3 serves **one test at a time**. The core therefore runs several **instances** on consecutive ports, on every gateway address: with the defaults, ports 5201 to 5204, so four phones can test at once. A phone that finds its port busy gets an error from iperf3; it uses the next port. The Help tab lists the exact commands for every address and port.

## Fields (the iperf3 server card and the Server tab)

| Field | Meaning |
|---|---|
| **iperf3 server** | Off by default. On: the core runs `easyopen5gs-iperf3.service` and the firewall opens the ports (TCP and UDP) to the UE pools. Turning it off stops and disables the service at the next deployment. |
| **First port** | TCP and UDP port of the first instance, 1024 to 65535. 0 or empty: 5201, iperf3's own default. Instance *n* listens on this port plus *n* − 1. |
| **Instances** | Server processes per address, 1 to 32; 0 or empty: 4. Each serves one test at a time, so this is how many phones can test at once on one address. |
| **Receive timeout (s)** | Seconds a running test may receive no data before the instance ends it (`--rcv-timeout`). 0 or empty: iperf3's default, 120. A test ended this way is logged as **Aborted**. |
| **Idle timeout (s)** | Seconds an instance may sit with a stuck connection before it restarts itself (`--idle-timeout`). 0: never. |
| **Longest test (s)** | The longest test a phone may request (`--server-max-duration`): a longer request is refused. 0: no limit. A refused request never starts a test, so it is only written to the unit's log. |
| **Bit rate limit (Mbit/s)** | Limit of one instance's total bit rate (`--server-bitrate-limit`), so one phone cannot take the whole link. 0: none. |
| **Address phones connect to** | Read-only: the gateway of each chosen data network and the instance ports. |
| **Data networks** | The data networks whose gateway serves iperf3. None selected: the first data network that is not for IMS or XCAP (the internet one). A phone reaches only the gateway of the network its own session is on, so select every network you want to test over. |

The Server tab also holds **Retention** (see below). The settings are saved as part of the core draft: **Save draft**, then **Review & deploy**. Retention applies at once.

> [!NOTE]
> The speed test and iperf3 must not share a port on the same address. The plan check refuses a first port range that contains the speed test's port.

## Security

- The ports are open to the **UE pools only**: the rules match the gateway address as destination and the core's UE pools as source. The management network and every other interface get nothing.
- The service runs as an unprivileged throwaway user with a read-only file system and no capabilities (the ports are above 1024).
- Only results from the core's own UE pools are accepted. The service has no database access: it hands what it sees to the management service on a local socket.

## Results

The **Results** tab is a table, newest first, with times in your browser's local time zone.

| Column | Meaning |
|---|---|
| **Time** | When the test started. Click it for the detail view. |
| **UE** | The phone's name (when EasyIMS reports it over the link), MSISDN and IMSI; click the name for all tests of that UE. **Unknown UE** shows the client address. |
| **RAT** | The radio access technology the test ran on: **4G LTE** or **5G NR** (or **Wi-Fi**). A test is long enough for a phone to move, so the RAT is recorded **at the start and at the end**: **4G → 5G** means the phone changed during the test. |
| **Data network** | The data network (APN/DNN) of the session. |
| **Test** | Protocol (TCP or UDP) and direction, then the number of streams and how long the test ran. |
| **Throughput** | The average rate: the phone's sending rate for an upload, the core's for a download, both added for a both-ways test (with each shown below). |
| **Details** | TCP retransmits, UDP loss and jitter, mean TCP round-trip time, where iperf3 reports them. |
| **Outcome** | **Finished**; **Aborted** (the phone left, the path broke or a timeout ended it) or **Failed** (iperf3 reported an error). The reason is shown on hover and in the detail view; what was measured until then is kept. |

**Direction** is always from the phone's view:

| Direction | iperf3 client option | Meaning |
|---|---|---|
| **Upload** | none (the default) | The phone sends, the core receives. |
| **Download** | `-R` | The core sends, the phone receives. |
| **Both ways** | `--bidir` | Both at once. |

### The detail view

Click a time for everything iperf3 told the server, with per-second charts (throughput per direction; TCP round-trip time, congestion window and retransmits when present; UDP loss and jitter when present):

| Field | Meaning |
|---|---|
| **RAT** | As in the table, with the start and end access. |
| **UE** and **Session** | The UE that held the phone's address when the test ran, copied into the result because addresses are reused later; its data network, serving radio, tracking area and cell. |
| **Phone** and **Server** | The phone's address and control-connection port; the gateway address, port and instance that served it. |
| **Test** | Protocol, direction, streams (`-P`), block size (`-l`) and the target bit rate (`-b`; for UDP, iperf3 defaults to 1 Mbit/s). |
| **Duration** | How long the test ran, of how long the phone asked (`-t`); the seconds omitted at the start (`-O`). |
| **Upload** and **Download** | Average bits per second and bytes. A direction the test did not use is absent. |
| **TCP retransmits** | Segments the core retransmitted. iperf3 reports them on the sending side only, so this is for downloads and both-ways tests. |
| **TCP round-trip time** | Mean, smallest and largest, in ms, and the largest congestion window, again from the core's sending side. |
| **UDP loss**, **jitter**, **out of order** | Measured by the receiver. The core sees them for the phone's UDP **upload**; for a UDP download the phone measures them, so read them in the app. |
| **CPU** | Percent of one core the iperf3 server process used, and the phone's when iperf3 reports it (the server usually cannot see it). |
| **Congestion control** | The TCP algorithm iperf3 reported, such as `cubic`. |
| **iperf3** | The server's iperf3 version. |
| **User-plane setup** | The UPF and SGW-U backend, workers and batch sizes plus the core build in force when the test ran. |
| **Raw JSON** | The server's `--json-stream` events of the test, capped at 256 KiB. |

### Filters

Shared by Results and Summary: **Time** (all time, the last hour, 24 hours, 7 or 30 days, or a custom range), **IMSI** (the start of one), **MSISDN** (part of one of the UE's numbers), **RAT** (4G LTE, 5G NR, Wi-Fi or **UE not found**; a test that moved matches both of its RATs), **Protocol**, **Direction**, **Outcome**, **Data network** (exact) and **User-plane setup**. **Export CSV** downloads the matching tests, one row each, times in UTC, with `rat_start`, `rat_end` and `rat_change`.

## Live

The **Live** tab shows each running test with its client, UE, RAT, protocol and direction, its current rate and a chart of the intervals so far, refreshed every second or two, and every server instance with its state: **listening** (ready for a test), **busy**, or **waiting** (its address does not exist yet, or it is restarting). The live state is kept in memory only; a test is stored when it ends.

## Summary

The **Summary** tab shows, for the finished tests the filter selects, **median**, **p10**, **p90** and **best** throughput in Mbit/s (p10 and p90 are the 10th and 90th percentile), split by direction and protocol, in three tables:

- **By RAT**: 4G LTE against 5G NR, and tests that moved between them (4G → 5G).
- **By user-plane setup**: tests of the same UPF and SGW-U backend, workers, batch sizes and core build, so an A/B comparison groups itself. The best median of each direction and protocol is marked.
- **By UE**: one block per phone, most tests first.

Aborted and failed tests are counted ("not finished") but left out of the numbers. The last column shows the median TCP retransmits, UDP loss and round-trip time.

## Help

The **Help** tab lists, for each data network and instance, the exact client commands:

| Command | Meaning |
|---|---|
| `iperf3 -c 10.45.0.1 -p 5201 -t 10` | TCP upload for 10 seconds. `-c` is the server address, `-p` its port, `-t` the duration in seconds. |
| `iperf3 -c 10.45.0.1 -p 5201 -t 10 -R` | Download: `-R` makes the core send. |
| `iperf3 -c 10.45.0.1 -p 5201 -t 10 --bidir` | Both directions at once. |
| `iperf3 -c 10.45.0.1 -p 5201 -t 10 -P 4` | Four parallel streams (`-P`). |
| `iperf3 -c 10.45.0.1 -p 5201 -t 10 -u -b 50M` | UDP (`-u`) at 50 Mbit/s (`-b`; `K`, `M` and `G` suffixes). |
| `iperf3 -c 10.45.0.1 -p 5201 -t 60 -i 2` | A longer test reporting every 2 seconds (`-i`). |

## Retention

Tests are kept until a limit is reached, then the oldest are deleted: **Tests to keep** (default 10000) and **Days to keep** (default 90). 0 turns a limit off. Saving applies the limits at once; they are applied again every hour.

## Logs

The iperf3 service's own log (each test started and finished with its client, rate and outcome, refused requests, restarts) is in the central [Logs](/logs) page under the **iperf3 server** function.

## Permissions

| Permission | Allows |
|---|---|
| `iperf.read` | See the page, the live view and the summaries, and export CSV. In **viewer**, **operator** and **admin**. |
| `iperf.write` | Delete tests and change the retention. In **operator** and **admin**. Changing the server's settings needs `config.write`, as the rest of the core plan. |

## API

The page uses `GET /api/v1/iperf` (filters `from`, `to`, `imsi`, `msisdn`, `rat`, `dnn`, `setup`, `client_ip`, `protocol`, `direction`, `status`), `GET /iperf/{id}`, `DELETE /iperf/{id}`, `POST /iperf/delete`, `GET /iperf/summary`, `GET /iperf/export` (CSV), `GET /iperf/live`, `GET /iperf/server` (what the plan in force serves) and `GET`/`PUT /iperf/settings` (retention); see the API reference. The server's own settings are `site.iperf` of `GET`/`PUT /core/site`.

## Notes

- The numbers are what the server saw: the radio, the phone and the iperf3 app all take part. Compare tests of the same phone and place.
- A client that cannot be told from a UE (an address outside the UE pools) is refused by the firewall and, if it reaches the service some other way, by the result check.
- A request that never became a test (a refused duration, a port scan) has no client to tie to a UE, so it is not stored; it appears in the unit's log.
- iperf3's `-O` (omit) seconds are drawn in the charts but are not in the totals.
