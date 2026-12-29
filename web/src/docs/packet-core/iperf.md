---
title: iperf3 server
summary: A built-in iperf3 server on the UE pools' gateway addresses, a phone command builder, and Run test (the core's own iperf3 client toward a phone's iperf3 server, with the rate under your control in both directions); every test is logged with full statistics, the UE that ran it, its RAT (4G or 5G) and the user-plane setup, with live view, summary and history; every setting, column and field explained.
order: 9
routes: [/speedtests/iperf]
tags: [iperf, run test, command builder, bitrate, rate, -b, core-initiated, iperf3, throughput, UDP, TCP, bidir, reverse, retransmits, RTT, cwnd, jitter, loss, RAT, 4G, 5G, LTE, NR, live, instances, ports, 5201, firewall, gateway, ogstun, UE pool, speed test]
---

The **iperf3** tool of **Speed tests** (under **Packet core**; pick **iperf3** at the top of the page, next to **Browser test**) is a built-in [iperf3](https://iperf.fr) server for phones. A phone with a data session runs any iperf3 client app against the core's gateway address (for the default internet pool, `10.45.0.1`) and measures what the radio, the UPF and the core carry. Unlike the [speed test](/docs/packet-core/speed-test) page it gives you the full iperf3 toolbox: TCP and UDP, upload, download and both ways at once, several streams, a fixed UDP rate. **Every test is logged** with its statistics, the UE that ran it and the RAT it ran on, so results compare themselves.

The server is **off until you turn it on**. Everything about it is part of the core plan, so it is set in **Data networks** (the **iperf3 server** card) or on the page's **Server** section: both edit the same settings. Applying them restarts only the iperf3 service and opens or closes its firewall ports; the Open5GS functions are never touched.

## How the phone reaches it

Each data network's **gateway** address (the first host of its UE pool) sits on the **ogstun** interface the UPF uses. A packet from a phone to its gateway goes up GTP-U to the UPF, which hands it to the host over ogstun; the host delivers it to the iperf3 server listening on that address. Replies take the reverse path. Every server process binds exactly one gateway address, so nothing listens on a management address, and the firewall opens the ports to the UE pools only.

iperf3 serves **one test at a time**. The core therefore runs several **instances** on consecutive ports, on every gateway address: with the defaults, ports 5201 to 5204, so four phones can test at once. A phone that finds its port busy gets an error from iperf3; it uses the next port. The Help section lists the exact commands for every address and port.

## Fields (the iperf3 server card and the Server section)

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

The Server section also holds **Retention** (see below). The settings are saved as part of the core draft: **Save draft**, then **Review & deploy**. Retention applies at once.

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
| **Test** | Protocol (TCP or UDP) and direction, then the number of streams and how long the test ran, and who started it: **Phone-initiated**, or **Core-initiated at 2 Mbit/s** (a Run test, with the rate asked for). |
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

Shared by Results and Summary: **Time** (all time, the last hour, 24 hours, 7 or 30 days, or a custom range), **IMSI** (the start of one), **MSISDN** (part of one of the UE's numbers), **RAT** (4G LTE, 5G NR, Wi-Fi or **UE not found**; a test that moved matches both of its RATs), **Protocol**, **Direction**, **Outcome**, **Started by** (**Phone**: its own client against the core's server; **Core**: a Run test), **Data network** (exact) and **User-plane setup**. **Export CSV** downloads the matching tests, one row each, times in UTC, with `rat_start`, `rat_end` and `rat_change`.

## Who sets the rate

In iperf3 the **client** sets the rate (`-b`), the number of streams, the duration, the direction and the protocol. A phone that runs the client controls them; the core's server can only cap the rate (**Bit rate limit**). Two tools give you control:

- the **command builder** on the Help section builds the exact command the phone runs;
- **Run test** lets the core be the client toward a phone that runs an iperf3 **server** app, so the UI sets the rate in both directions.

## Command builder (Help section)

Pick the data network (its gateway address is the server) and the instance port, then set the test; the command appears with a **Copy** button and every flag explained. It is checked against the server's limits (longest test, bit rate limit); an error disables Copy.

| Control | Flag | Meaning |
|---|---|---|
| **Data network**, **Instance port** | `-c <address> -p <port>` | The server: the gateway address of the network the phone's session is on, and one of the instance ports (each serves one test at a time). |
| **Protocol** | `-u` for UDP | TCP finds its own rate; UDP holds a fixed rate and measures loss and jitter. |
| **Direction** | none, `-R`, `--bidir` | **Phone upload** (the default: the phone sends), **phone download** (`-R`: the core sends), **both at once** (`--bidir`). |
| **Rate (Mbit/s)** | `-b <n>M` | The rate the sender holds, per stream. Required for UDP (iperf3 sends only 1 Mbit/s without it); optional for TCP, where it is an upper bound. Fractions are written in K (0.5 Mbit/s is `500K`). |
| **Duration** | `-t <s>` | Test length in seconds; the server refuses more than **Longest test**. |
| **Streams** | `-P <n>` | Parallel streams; the rate applies to each. |
| **Length** | `-l <bytes>` | Bytes per read or write; for UDP the datagram size (above 1472 bytes it fragments on a 1500-byte path). |
| **Report interval** | `-i <s>` | One throughput line per interval in the app. |

For example `iperf3 -c 10.45.0.1 -p 5201 -u -b 2M -t 20` is a UDP upload at 2 Mbit/s for 20 seconds.

## Run test (the core as the client)

The **Run test** section starts an iperf3 client **on the core** toward a phone that runs an iperf3 server app. In iperf3's reverse mode the client's `-b` sets the server's sending rate, so the core controls the rate both ways:

- **Phone download**: the core sends at the rate (`-b`).
- **Phone upload**: the phone's server sends at the rate the core asks for (`-R -b`).

Start an iperf3 server app on the phone first and note its port (default 5201). Several Android iperf3 apps have a server mode; most iOS apps cannot listen for incoming connections, so use the command builder with them. The phone (or a firewall on its Wi-Fi) must accept incoming connections on that port from the core's gateway address.

| Control | Meaning |
|---|---|
| **UE** | A connected UE from the live sessions: device name or MSISDN, data network, address and RAT. Only an IPv4 address inside a UE pool that a live session holds can be a target. A UE with a test already running is marked. |
| **Phone's server port** | The port the phone's iperf3 server listens on; default 5201. |
| **Protocol**, **Direction**, **Rate**, **Duration**, **Streams**, **Length** | As in the command builder. Direction is the phone's: download (core sends) or upload (phone sends). |
| **Start**, **Stop** | Start runs the test; Stop interrupts it and the test is stored as **Aborted** (stopped by you). |

While a test runs the card shows the rate each second with charts (the same data as the Live section, where a core-started test carries a **core-initiated** badge and a Stop button). The card lists the exact command, with every flag explained, for example `iperf3 -c 198.51.100.7 -p 5201 -B 10.45.0.1 -4 --json-stream --forceflush -i 1 -t 20 --connect-timeout 5000 -u -b 2M -R`:

| Flag | Meaning |
|---|---|
| `-c <UE address> -p <port>` | Connect to the phone's server. |
| `-B <gateway>` | Bind the core's gateway address of the UE's data network, so the traffic goes through the UPF and the radio like a real session. |
| `-4` | IPv4. |
| `--json-stream --forceflush` | One JSON event per line, flushed at once; the core reads it for the live view and the result. |
| `-i 1`, `-t <s>`, `--connect-timeout 5000` | One interval per second; the duration; give up after 5 seconds if the phone's server does not answer. |
| `-u`, `-b`, `-R`, `-P`, `-l` | UDP, the rate, reverse (phone upload), streams and length, when set. |

### Limits and safety

- The command is built from validated numbers and the UE's address; **no text typed in the page reaches a shell or the command line**. The core starts iperf3 directly, with no shell.
- The target must be an IPv4 address in a UE pool of the plan in force **and** held by a live session; anything else is refused. The client binds only the gateway address of that session's data network.
- **Longest test** and **Bit rate limit** of the iperf3 plan apply to Run test too when set; otherwise the built-in bounds do: 3600 seconds, 10000 Mbit/s, 32 streams. Length is 64 to 1 MiB (65507 for UDP).
- **One test per UE** at a time, and at most **8 tests at once** over all UEs.
- A test whose phone does not answer (no server app, wrong port, blocked) is stored as **Failed** with iperf3's reason, so you can see it happened.
- The result is stored with the others as **Core-initiated**, with the user who started it, the rate asked for, the UE, and the RAT at the start and the end. In the stored result the phone's address is still the client address and the core's gateway address is the server address. For a core-started test, **CPU** is the core's iperf3 client. A UDP download's loss and jitter come from the phone's report at the end of the test.
- The firewall needs no rule: it filters traffic **to** the core and accepts the replies of connections the core opened, so the phone's answers are admitted as return traffic. The phone's port is never opened inbound.
- Every start and stop is written to the audit log (`iperf.run`, `iperf.run.stop`) with the target, the settings and the user.

## Live

The **Live** section shows each running test with its client, UE, RAT, protocol and direction, its current rate and a chart of the intervals so far, refreshed every second or two, and every server instance with its state: **listening** (ready for a test), **busy**, or **waiting** (its address does not exist yet, or it is restarting). The live state is kept in memory only; a test is stored when it ends.

## Summary

The **Summary** section shows, for the finished tests the filter selects, **median**, **p10**, **p90** and **best** throughput in Mbit/s (p10 and p90 are the 10th and 90th percentile), split by direction and protocol, in these tables:

- **By RAT**: 4G LTE against 5G NR, and tests that moved between them (4G → 5G).
- **By who started the test**: phone-initiated against core-initiated tests (shown when both exist); a core-started test holds the rate you set, so compare like with like.
- **By user-plane setup**: tests of the same UPF and SGW-U backend, workers, batch sizes and core build, so an A/B comparison groups itself. The best median of each direction and protocol is marked.
- **By UE**: one block per phone, most tests first.

Aborted and failed tests are counted ("not finished") but left out of the numbers. The last column shows the median TCP retransmits, UDP loss and round-trip time.

## Help

The **Help** section holds the command builder above, then lists, for each data network and instance, ready-made client commands:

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
| `iperf.run` | Start and stop Run test: the core sends traffic through the user plane to a phone. In **operator** and **admin** only. |

## API

The page uses `GET /api/v1/iperf` (filters `from`, `to`, `imsi`, `msisdn`, `rat`, `dnn`, `setup`, `client_ip`, `protocol`, `direction`, `status`, `initiated_by`), `GET /iperf/{id}`, `DELETE /iperf/{id}`, `POST /iperf/delete`, `GET /iperf/summary`, `GET /iperf/export` (CSV), `GET /iperf/live`, `GET /iperf/server` (what the plan in force serves) `GET`/`PUT /iperf/settings` (retention), and for Run test `GET /iperf/run/targets` (connected UEs, limits, runs), `POST /iperf/run`, `GET /iperf/run/{id}` and `POST /iperf/run/{id}/stop`; see the API reference. The server's own settings are `site.iperf` of `GET`/`PUT /core/site`.

## Notes

- The numbers are what the server saw: the radio, the phone and the iperf3 app all take part. Compare tests of the same phone and place.
- A client that cannot be told from a UE (an address outside the UE pools) is refused by the firewall and, if it reaches the service some other way, by the result check.
- A request that never became a test (a refused duration, a port scan) has no client to tie to a UE, so it is not stored; it appears in the unit's log.
- Run test needs the `iperf3` package on the core (the iperf3 server needs it too); the page says so when it is missing.
- iperf3's `-O` (omit) seconds are drawn in the charts but are not in the totals.
