---
title: Health
summary: The live state of every core network function (systemd state, the sockets it should listen on, its key metrics and its crashes), the host, the radio-facing addresses and the routing neighbours, on one page.
order: 2
routes: [/health]
tags: [health, status, network function, NF, systemd, listening, not bound, sockets, metrics, Prometheus, crash, core dump, systemd-coredump, acknowledge, restart, OSPF, BGP, neighbour, eNodeB, gNodeB, S1-MME, N2, N3, S1-U, chrony, load, memory, disk, uptime]
---

The **Health** page (Monitoring → **Health**) answers one question: is every part of the core running and reachable right now? It shows each network function of the deployed core as a card, with its systemd state, the sockets it should be listening on, a few live counters and its recent crashes, above a summary of the host, the addresses base stations must use, and the routing neighbours.

## Concepts

**Network functions.** An Open5GS core is a set of separate programs, each a *network function* (NF) in 3GPP (3rd Generation Partnership Project) terms, each running as its own systemd service. In 4G (the EPC, Evolved Packet Core) these are the MME (Mobility Management Entity), SGW-C and SGW-U (Serving Gateway, control and user part), SMF and UPF (Session Management Function and User Plane Function, which play the PGW-C and PGW-U, the control and user part of the PDN (Packet Data Network) Gateway), HSS (Home Subscriber Server) and PCRF (Policy and Charging Rules Function). In 5G (the 5GC, 5G Core) they are the AMF (Access and Mobility Management Function), SMF, UPF, AUSF (Authentication Server Function), UDM (Unified Data Management), UDR (Unified Data Repository), PCF (Policy Control Function), NRF (Network Repository Function), SCP (Service Communication Proxy), NSSF (Network Slice Selection Function) and BSF (Binding Support Function). A core that runs both uses all sixteen.

**Running is not enough.** A function can be "active" in systemd and still be useless: if it failed to bind one of its addresses, the radios or the other functions can't reach it. So the page checks three things per function: that systemd runs it, that every socket the core plan expects is actually open, and what its own metrics say. A fourth, crashes, catches a function that died and was restarted by systemd, which the first three would no longer show.

**Interfaces.** 3GPP names each link between two functions (S1-MME, S11, N2, N3…). On this page each expected socket is labelled with the interface it serves, so a socket that is "not bound" tells you which neighbour can't connect. Their protocols: SCTP (Stream Control Transmission Protocol) for radio signalling, GTP (GPRS Tunnelling Protocol; GTP-C for session control, GTP-U for user data tunnels) over UDP (User Datagram Protocol), PFCP (Packet Forwarding Control Protocol) between the control and user parts, Diameter over TCP (Transmission Control Protocol) or SCTP for 4G subscriber data and policy, and the SBI (Service-Based Interface: HTTP/2 over TCP) between 5G functions.

## How EasyOpen5GS does it

- **systemd state.** The privileged agent (the EasyOpen5GS root helper) reads each function's unit, `open5gs-<nf>d.service`: whether it is enabled at boot, its state (active, activating, reloading, deactivating, inactive, failed) and when it last started.
- **Sockets.** From the deployed core plan EasyOpen5GS knows which address, protocol and port each function must listen on. The agent finds the unit's processes and the sockets they hold in the kernel's tables: a TCP socket must be listening, a UDP socket bound, an SCTP socket have an endpoint. A socket bound to the wildcard address (all addresses) also counts.
- **Metrics.** Each Open5GS function serves Prometheus metrics (a plain-text page of counters and gauges) on `127.0.9.<n>:9090`, a host-internal address that never leaves the appliance. The page reads them live, with a 1-second timeout, on every refresh. When a function's metrics are shared with EasyIMS in layer 3 mode, the MME, AMF, SMF, UPF and PCF serve them on their service address instead.
- **Crashes.** The installer makes systemd-coredump the host's crash handler. When a function dies on a signal, systemd-coredump records a "process dumped core" entry in the journal and keeps the core file, compressed (processes up to 2 GiB are dumped; stored cores use at most 1 GiB and always leave 4 GiB of disk free, so older ones are removed first). EasyOpen5GS lists those entries for the last 7 days and reads the cause from the core file when it was kept. The crash list is cached for 30 seconds.
- **Routing.** In layer 3 mode the page also shows the OSPF and BGP neighbours of the host's routing daemon (FRR); that status can be up to 30 seconds old.
- **Refresh.** The function data is read every 10 seconds, the host figures every 10 seconds and the time status every 15 seconds. Nothing is stored: every figure is the value at the last refresh. (Trends over the last 24 hours are on the [Overview](/) page and in [Dashboards](/dashboards).)

## Using the page

### Title row

**Refresh** reads the functions again at once (its icon also spins briefly during each automatic 10-second refresh). The book icon opens this guide.

### Summary cards

Hover a card for its explanation.

| Card | Shows | Colour |
|---|---|---|
| **Functions healthy** | Functions that run and listen on every address they should, out of all functions shown (for example `16/16`). Below: "all running and listening", "see the cards below" or "no core deployed" | Green when all are healthy, red when one is down, amber otherwise. A function that crashed but runs and listens counts as healthy here |
| **Problems** | How many problems the page found (the **Problems** list below); the first one underneath | Red if any is an error, amber if any is a warning, green for none ("no problems found") |
| **Crashes · 7 days** | Core dumps recorded for the functions over the last 7 days; underneath "all acknowledged", "*n* not acknowledged", "none", or "the agent couldn't list them" (then the value is "—") | Amber while any crash is not acknowledged |
| **Last restart** | How long ago the most recently started function started, and which (for example "UDM started"). A function restarting by itself shows up here first | |

### Host

Shown to users with `system.read`; **System** at the top right opens the [System](/system) page.

| Cell | Shows |
|---|---|
| **Load** | The 1-minute load average (processes running or waiting for the CPU) and the number of CPUs. A load steadily above the CPU count means the host is overloaded |
| **Memory** | Memory in use (total minus what the kernel reports as available), with a bar |
| **Disk** | Space used on the first disk the host reports, with a bar; "not reported" if none |
| **Uptime** | Time since the host booted, and the kernel version |
| **Time sync** | **Synchronised** (green), **Not synced** (amber: chrony runs but hasn't locked onto a source) or **chrony off** (amber), with the current offset from the time source and its stratum (the number of hops from a reference clock). Select the cell to open [Chrony](/config/chrony), where the time is set |

Bars turn amber above 75 % and red above 90 %. The clock matters for more than logs: 4G and 5G authentication checks a sequence number (SQN) that depends on it, and so do TLS (Transport Layer Security) certificates and charging records.

### Problems

Shown only when there is at least one. Each row names where the problem is (select it to jump to the function's card, or to the [Network](/network) page for routing) and what is wrong:

| Text | Meaning | Colour |
|---|---|---|
| **failed** | systemd marked the unit failed: it exited with an error or kept crashing | red |
| **not running** | The unit is enabled at boot but stopped | red |
| **running but not enabled at boot** | It runs now but won't start after a reboot | amber |
| **not listening on** *interface address protocol port* | An expected socket isn't open; "(+N more)" when several are missing | amber |
| **OSPF: no neighbour** | OSPF (Open Shortest Path First, the routing protocol that advertises the functions' /32 service addresses) is on but has no neighbour, so those addresses are not advertised | amber |
| **OSPF: neighbour** *id* **is** *state* | An OSPF neighbour is neither Full nor 2-Way/DROther (see below) | amber |
| **BGP:** *neighbour* **is** *state* | A BGP (Border Gateway Protocol) session, used only to exchange the subscriber address pools with EasyIMS, is not Established, so those pools are not exchanged | amber |

Crashes are not listed as problems; they show on the cards. With no core deployed the list is empty.

### Where base stations connect

The addresses to configure in your radios: eNodeBs (4G base stations) and gNodeBs (5G base stations). Shown when a core is deployed.

| Column | Meaning |
|---|---|
| **Interface** | **S1-MME** (eNodeB to MME signalling: S1AP, the S1 Application Protocol, over SCTP port 36412), **S1-U** (eNodeB to SGW-U user data: GTP-U over UDP port 2152), **N2** (gNodeB to AMF signalling: NGAP, the NG Application Protocol, over SCTP port 38412), **N3** (gNodeB to UPF user data: GTP-U over UDP port 2152; only in a core with 5G) |
| **Function** | The function that answers there |
| **Address** | Its address, protocol and port, for example `192.0.2.10 SCTP 36412` |
| **State** | **listening** (green) or **not bound** (red: radios can't connect) |

### Routing neighbours

The routers this host exchanges routes with. The description gives the router ID (the address that identifies this host in OSPF), how many service /32s it advertises into OSPF and its AS number (Autonomous System number, for example 64512), and repeats the rule that subscriber address pools go to BGP neighbours only, never into OSPF. In layer 2 mode it says no routing protocol runs (the functions use addresses on the host's own interfaces). **Dynamic routing** opens the [Network](/network) page where routing is set up; see [Dynamic routing](/docs/network/dynamic-routing).

| Column | OSPF row | BGP row |
|---|---|---|
| **Protocol** | OSPF | BGP |
| **Neighbour** | The neighbour's router ID | Its address and description |
| **Details** | The neighbour's address and the local interface it was found on | Its AS, how many routes were sent and accepted, and how long the session has been up |
| **State** | The OSPF neighbour state (below) | **Established** (green: routes are exchanged) or the state it is stuck in (amber) |

OSPF states: **Full** (green) means routes are exchanged. **2-Way/DROther** (blue) is normal between two routers on a shared network that are neither the DR nor the backup DR (Designated Router: the one router on a segment everybody exchanges routes with), because they only exchange routes with the DR. Amber states are still on the way up: plain **2-Way** (toward the DR or backup DR), **ExStart**, **Exchange** and **Loading**; an ExStart that stays usually means an MTU (Maximum Transmission Unit, the largest packet size) mismatch. **Init** (amber) and **Down** (red) mean the neighbour isn't answering. Every state other than Full and 2-Way/DROther is also listed under **Problems**. Only IPv4 OSPF neighbours are shown.

### Function cards

Below **Functions**, one card per function, grouped as on the sidebar: **Access & mobility** (MME, AMF), **Sessions & user plane** (SMF, UPF, SGW-C, SGW-U), **Subscriber data & policy** (HSS, UDM, UDR, AUSF, PCRF, PCF) and **Service framework** (NRF, SCP, NSSF, BSF). The heading lists each group with how many of its functions are healthy (green dot when all are). A function the core doesn't use is hidden, unless it crashed in the last 7 days.

**Header.** The group, a status dot (it pulses when healthy), the function's acronym (hover it for what the function does) and full name, its unit name and how long it has been up.

**Status badge:**

| Badge | Condition |
|---|---|
| **healthy** (green) | Active, every expected socket open, no unacknowledged crash |
| **crashed** (amber) | Active and listening, but it crashed in the last 7 days and nobody has acknowledged it. It stays until you acknowledge the crashes or they are older than 7 days |
| **not listening** (amber) | Active, but at least one expected socket isn't open |
| **attention** (amber) | systemd is starting, reloading or stopping it |
| **down** (red) | Failed, or enabled but not running |
| **not used** (grey, card dimmed) | Not enabled and not running: this core doesn't use it |

**⋯ menu.** **Restart** restarts the function's unit (see [Restarting a function](#restarting-a-function)). Shown to users with `services.control`, for functions enabled at boot.

**Figures.** Live values from the function's metrics, for the functions that have useful ones. "—" means unknown: the metrics listener didn't answer. Hover a figure for its exact metric name. Values marked *since start* count from the function's last start, so they return to 0 when it restarts; the others are current values.

| Function | Figure | Meaning |
|---|---|---|
| MME | **eNodeBs** | eNodeBs with an S1 association (S1: the 4G radio-to-core interface) |
| | **UEs** | UEs (User Equipment: phones, modems) with an S1 context |
| | **Sessions** | Sessions the MME holds |
| AMF | **gNodeBs** | gNodeBs with an NG association (NG: the 5G radio-to-core interface) |
| | **Registered** | UEs in the RM-REGISTERED state (Registration Management: registered with the network) |
| | **Connected** | UEs with an NG signalling connection now |
| SMF | **Sessions** | PFCP sessions on the user plane (the UPF's own count when the SMF's metrics don't answer) |
| | **Bearers** | Bearers (4G) and QoS (Quality of Service) flows (5G) |
| | **UEs** | UEs with at least one session |
| UPF | **Sessions** | Sessions the UPF forwards |
| PCF | **Policies** | SM (Session Management) policy associations |
| HSS | **Attached** | Subscribers the HSS holds a 4G context for: attached through an MME now |
| | **Auth requests** | S6a Authentication-Information-Requests (AIR) from the MME, *since start*: one when a SIM (Subscriber Identity Module) attaches |
| | **Location updates** | S6a Update-Location-Requests (ULR), *since start*: the MME registering a SIM and fetching its profile (its APNs, Access Point Names, and AMBR, Aggregate Maximum Bit Rate) |
| | **S6a errors** | Those two requests answered with an error, *since start*: usually an IMSI (International Mobile Subscriber Identity) not in the subscriber database, or a roaming PLMN (Public Land Mobile Network) |
| | **Cancel location** | Cancel-Location-Requests sent to the MME, *since start*: a subscriber deleted or its profile replaced |
| | **Cx requests** | Cx requests (MAR, SAR, UAR, LIR: the IMS's authentication, registration and location queries) from an IMS (IP Multimedia Subsystem), *since start*. EasyIMS uses its own HSS, so 0 is normal |
| PCRF | **Gx requests** | Gx Credit-Control-Requests (CCR) from the SMF, *since start*: one when a 4G session starts, changes or ends |
| | **Policy pushes** | Gx Re-Auth-Requests (RAR) sent to the SMF, *since start*: a rule pushed into a running session, such as a voice bearer for a VoLTE (voice over LTE, Long Term Evolution, the 4G radio) call |
| | **Rx requests** | Rx AA-Requests (AAR) from the P-CSCF (Proxy Call Session Control Function, EasyIMS's first SIP (Session Initiation Protocol) hop), *since start*: a voice or video bearer asked for at call setup. 0 until a VoLTE call |
| | **Errors** | Gx and Rx requests answered with an error, *since start* |

SGW-C, SGW-U, NRF, SCP, AUSF, UDM, UDR, NSSF and BSF show no figures; their health is their state and sockets.

**Listening.** One row per socket the core plan expects: the interface badge (hover for its explanation), the address, protocol and port, and **listening** (the function accepts connections there) or **not bound** (nothing listens there: the function is down or failed to bind the address). "No listener to check" when no core is deployed.

| Badge | Interface |
|---|---|
| **S1-MME** | eNodeB to MME signalling, S1AP over SCTP 36412 |
| **S11** | MME to SGW-C session control, GTP-C over UDP 2123 |
| **S6a** | MME to HSS subscriber data and authentication, Diameter over TCP and SCTP 3868 |
| **S6a TLS**, **Gx TLS** | The same over TLS-protected Diameter, port 5868. freeDiameter (the Diameter library Open5GS uses) always opens it next to 3868 |
| **PFCP** | Control part to user part (SGW-C to SGW-U, SMF to UPF), UDP 8805; called Sxa/Sxb in 4G and N4 in 5G |
| **S1-U** | eNodeB to SGW-U user data, GTP-U over UDP 2152 |
| **S5-C** | SGW-C to SMF session control, GTP-C over UDP 2123 |
| **GTP-U** (on the SMF) | The SMF's own user-data endpoint, UDP 2152 |
| **Gx** | SMF to PCRF policy and charging rules, Diameter over TCP and SCTP 3868 |
| **N2** | gNodeB to AMF signalling, NGAP over SCTP 38412 |
| **N3 / S5-U** | User data from the gNodeBs (N3) and the SGW-U (S5-U) to the UPF, GTP-U over UDP 2152 |
| **SBI** | The HTTP/2 calls 5G functions make to each other through the SCP, TCP 7777 |
| **Metrics** | Prometheus metrics, TCP 9090, host-internal |

**Crashes · 7 days.** Shown when the function crashed in the last 7 days: how many, how many are acknowledged, and the three newest as date and time, signal (for example SIGSEGV, an invalid memory access, or SIGABRT, an abort) and cause:

| Cause | Meaning |
|---|---|
| a fault in the process (the kernel raised the signal) | A bug: for example an invalid memory access |
| raised by the process itself (abort or an assertion) | The function stopped itself on an internal check; its log usually says which |
| sent by another process (PID *n*, user *u*), not a fault | Someone or something killed it (PID: process ID) |
| cause not known (the core file was not kept) | The journal recorded the crash but the core file is gone (too large, disk full, or cleaned up) |

Underneath, the last acknowledgement: up to when, by whom, when, and its note.

**Links.** **Configuration** opens the function's [component page](/docs/packet-core/components) (needs `config.read`); **Logs** opens [Logs](/logs) filtered to its unit (needs `logs.read`).

### Restarting a function

**⋯ → Restart** asks for confirmation ("Restart *name*?") and says what to expect:

- MME, AMF: base stations reconnect and phones attach again;
- SGW-C, SGW-U, SMF, UPF: data sessions through it drop and phones set them up again;
- the others: other functions retry their requests while it starts.

systemd restarts the unit at once (no draft or job); the restart is written to the audit log as `service.restart`. If systemd's restart doesn't finish cleanly, the error is shown. More service actions are on the [Services](/docs/operations/services) page.

### Acknowledging crashes

Once you have looked at a function's crashes, **Acknowledge crash** (or **Acknowledge *n* crashes**, needs `config.write`) opens a dialog that lists the unacknowledged crashes and asks for an optional **Note** (at most 500 characters: why they need no more attention). After that:

- the card stops warning, and its badge goes back to **healthy** if nothing else is wrong;
- the crashes still count under **Crashes · 7 days**, marked acknowledged;
- a crash after the acknowledgement warns again;
- who, when and the note go to the audit log (`core.crash_ack`).

An acknowledgement covers every crash of that unit up to the moment you acknowledge; you can't acknowledge one crash alone or undo it. Acknowledgements are stored apart from the core setup, so rolling the core back doesn't bring old warnings back.

## Permissions

| Action | Permission |
|---|---|
| See the page and the function cards | `config.read` |
| See the Host card | `system.read` |
| Restart a function | `services.control` |
| Acknowledge crashes | `config.write` |

## Troubleshooting

| Symptom | Likely cause | What to do |
|---|---|---|
| A card says **not listening** on one address | The function started before the address was on the host, or another process holds the port | Check the address on the [Network](/network) page, then restart the function. Its log under [Logs](/logs) shows the bind error |
| Every socket of every function shows **not bound** | The agent couldn't read the sockets | Check `easyopen5gs-agent.service` on the [Services](/services) page |
| **down** right after a configuration change | The new file has a value the function refuses | The apply job restores the previous files on a failed health check; see the job on [Jobs](/jobs) and the function's log |
| **crashed** but healthy otherwise | It crashed and systemd restarted it | Read the cause and the log around the crash time; acknowledge once understood |
| Figures show "—" | The function's metrics listener didn't answer: the function is down or still starting | Wait one refresh; if it stays, check the **Metrics** row under Listening |
| HSS or PCRF counters back at 0 | The function restarted | Expected: they count since the last start. Use [Dashboards](/dashboards) for history |
| eNodeBs at 0 though radios are configured | They can't reach **S1-MME** | Check **Where base stations connect**, the radio's MME address and the [Firewall](/docs/network/firewall) |
| OSPF neighbour stuck in ExStart | MTU mismatch on the link | Make the interface MTU equal on both routers |
| **Time sync** amber | chrony is off or has no usable source | Open [Chrony](/config/chrony) and check **Time servers** |

## Alerts API

`GET /api/v1/alerts/active` returns what is wrong on this node now, the same alerts EasyManager reads from every node to raise notifications. Each alert has a rule, a key, a title, a detail, a severity (info, warning, critical) and the time this node first saw it. The rules are `service_down` (a service failed, or is stopped although it starts at boot), `nf_metrics` (an enabled network function is down, or does not listen or export metrics), `health_warn` (the root agent does not answer), `ha_state` (peer not seen, node isolated or unseeded, the pair's health checks failing, alerts of the pair controller), `disk_low` (warning at 85 percent, critical at 95 percent), `cert_expiry` (warning under 30 days, critical under 7 days or expired) and `os_restart_pending` (a reboot or restarts wait). The node sends no notifications itself: EasyManager holds the channels (Telegram, email, webhook), acknowledgements and silences. A standby answers it to EasyManager's owner token.

## See also

- [Services](/docs/operations/services): start, stop and restart every unit, not only the functions
- [Dashboards and metrics](/docs/operations/dashboards-and-metrics): the same metrics over time
- [Logs](/docs/operations/logs): what a function said before it went down
- [Components](/docs/packet-core/components): each function's configuration
- [Dynamic routing](/docs/network/dynamic-routing): OSPF and BGP
