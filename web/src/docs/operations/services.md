---
title: Services
summary: Every systemd unit EasyOpen5GS manages, grouped by role, with its state, uptime, automatic restarts and memory, and how to start, stop, restart, reload and enable each one safely.
order: 2.5
routes: [/services]
tags: [services, systemd, unit, start, stop, restart, reload, enable, disable, start at boot, active, inactive, failed, activating, auto-restart, NRestarts, memory, open5gs, mongod, chrony, named, BIND, FRR, Prometheus, Grafana, exporter, agent, service.restart]
---

The **Services** page (System → **Services**) lists every systemd unit that EasyOpen5GS manages: the Open5GS network functions, MongoDB, the host services the core relies on, and EasyOpen5GS itself. For each it shows what systemd reports, and it lets you start, stop, restart, reload and enable or disable it.

## Concepts

**Units.** On Linux, systemd starts and supervises long-running programs, each described by a *unit* (`open5gs-amfd.service`, `mongod.service`). For every unit systemd tracks whether it is installed, whether it runs (its *active state* and a more detailed *sub-state*), whether it starts at boot (its *unit file state*), since when it runs, how often it restarted itself and how much memory it uses.

**One service per function.** Open5GS runs each network function (NF) as its own program, so each NF is one unit: `open5gs-mmed.service` for the MME (Mobility Management Entity), `open5gs-amfd.service` for the AMF (Access and Mobility Management Function), and so on. Restarting one NF restarts only that function, but every function that talks to it notices: base stations reconnect, sessions are rebuilt, requests are retried. That is why the page asks before a restart or a stop.

**Restart versus reload.** A *restart* stops the program and starts it again, which re-reads its configuration and drops whatever it held in memory (associations with radios, sessions). A *reload* asks the running program to do something without stopping; what that is depends on the program. For the Open5GS functions a reload only makes them reopen their log file: it does **not** apply configuration changes. Configuration is applied through the component pages, which restart what is needed and check that it comes back healthy (see [Configuration and deploy](/docs/operations/configuration-and-deploy)).

## How EasyOpen5GS does it

- **Which units.** The list is fixed by EasyOpen5GS: the units of every managed component (the Open5GS NFs, MongoDB, BIND, Chrony, Prometheus and its exporters, Grafana), plus FRR and its exporter, and EasyOpen5GS's own API and agent. Every listed unit is always shown, even when it isn't installed or not in use, so the page looks the same on every appliance.
- **How it reads them.** The privileged agent (EasyOpen5GS's root helper) asks systemd directly over D-Bus (the system's message bus), not by running `systemctl`. The page reads the list every 5 seconds, again when you return to the browser tab, and right after every action.
- **How it acts.** An action goes from the API to the agent, which asks systemd to start, stop, restart or reload the unit and waits for the result (up to 120 seconds). It is not a job: the page waits for the answer, and nothing appears under [Jobs](/jobs).
- **What is used.** Which Open5GS functions run depends on the core type chosen in [Core setup](/core): a 4G-only core uses the MME, SGW-C, SGW-U, SMF, UPF, HSS, PCRF, NRF and SCP; a 5G-only core the SMF, UPF, AMF, NRF, SCP, AUSF, UDM, UDR, PCF, NSSF and BSF; a core with both uses all sixteen. Deploying the core stops and disables the functions it doesn't use. Before the first deployment every Open5GS function and BIND are stopped. FRR and its exporter stay off until dynamic routing is turned on (layer 3 mode).
- **Audit.** Every action that reaches systemd is written to the [audit log](/audit), successful or not, as `service.start`, `service.stop`, `service.restart`, `service.reload`, `service.enable` or `service.disable`, with the unit, the result and any error.

## Using the page

### Title row

**Refresh** reads the list again at once; it shows as busy during each automatic 5-second refresh too. The book icon opens this guide. If the list can't be read, a red box says why, for example "the EasyOpen5GS agent is not running (easyopen5gs-agent.service)".

### Groups

Units are grouped by what they do in the core, in the same groups as the sidebar's **Components**. Each group's header shows how many of its units are running out of all of them (units not in use count in the total), and one line on what the group does.

| Group | Units |
|---|---|
| **Access & mobility** | `open5gs-mmed` (MME: 4G, eNodeBs, the 4G base stations, over S1-MME) and `open5gs-amfd` (AMF: 5G, gNodeBs, the 5G base stations, over N2) |
| **Sessions & user plane** | `open5gs-smfd` (SMF, Session Management Function; the PGW-C, the control part of the PDN (Packet Data Network) Gateway, in 4G), `open5gs-upfd` (UPF, User Plane Function; the PGW-U in 4G), `open5gs-sgwcd` and `open5gs-sgwud` (SGW-C and SGW-U, the Serving Gateway's control and user parts, 4G only) |
| **Subscriber data & policy** | `open5gs-hssd` (HSS, Home Subscriber Server, 4G), `open5gs-udmd`, `open5gs-udrd`, `open5gs-ausfd` (UDM, Unified Data Management; UDR, Unified Data Repository; AUSF, Authentication Server Function; 5G), `open5gs-pcrfd` (PCRF, Policy and Charging Rules Function, 4G) and `open5gs-pcfd` (PCF, Policy Control Function, 5G) |
| **Service framework** | `open5gs-nrfd` (NRF, Network Repository Function: where 5G functions register), `open5gs-scpd` (SCP, Service Communication Proxy: relays their HTTP/2 requests), `open5gs-nssfd` (NSSF, Network Slice Selection Function), `open5gs-bsfd` (BSF, Binding Support Function) |
| **Diameter & data stores** | `mongod` (MongoDB, the subscriber database the HSS, UDR, PCRF and PCF read). Diameter (the 4G signalling protocol for subscriber data and policy) has no unit of its own: it runs inside the MME, HSS, SMF and PCRF |
| **Platform** | `chrony` (the time service), `frr` (FRR, the routing daemon for OSPF, Open Shortest Path First, and BGP, Border Gateway Protocol), `grafana-server` (Grafana dashboards), `named` (BIND, the DNS (Domain Name System) server that answers the core's 3GPP (3rd Generation Partnership Project) names), `prometheus` (the metrics database) and its exporters `prometheus-bind-exporter`, `prometheus-frr-exporter` and `prometheus-node-exporter` (programs that turn BIND's, FRR's and the host's statistics into Prometheus metrics) |
| **EasyOpen5GS** | `easyopen5gs-api` (the API and this web interface) and `easyopen5gs-agent` (the root helper that applies changes) |

Within a group the Open5GS functions keep the order above; other units are in alphabetical order.

### Columns

| Column | What it shows |
|---|---|
| **Service** | A status dot (it pulses while the unit is starting), the unit name, and the unit's own description from systemd (for example "Open5GS MME Daemon") |
| **State** | The state badge (below) |
| **Since** | How long ago the unit last became active ("just now", "5m ago", "3h ago"); "—" when it isn't running. A reload doesn't reset it |
| **Restarts** | How many times systemd restarted the unit by itself, under its restart policy (after a crash or an unexpected exit). Amber when above 0. Restarts you make from this page don't count |
| **Memory** | Memory the unit uses now (its control group's current memory), for example `22 MiB`; "—" when it isn't running |
| **Boot** | Whether it starts at boot, as systemd says: `enabled`, `disabled`, `static` (started only as a dependency of another unit), `masked` (blocked from starting at all) or `enabled-runtime` (enabled until the next reboot); "—" when not installed |
| **Actions** | The **Logs** icon opens [Logs](/logs) filtered to this unit (needs `logs.read`). The **⋯** menu holds the actions below (needs `services.control`, and only for installed units) |

### State badges

| Badge | Meaning | Colour |
|---|---|---|
| **active (running)** | Running normally. **active (exited)** is a one-shot unit that finished its work | green |
| **activating (auto-restart)** | It stopped and systemd is waiting to start it again: a function crashing in a loop shows this | amber, dot pulsing |
| **activating**, **deactivating**, **reloading** (with a sub-state) | In the middle of starting, stopping or reloading | amber |
| **failed** | It exited with an error or crashed too often; systemd gave up | red |
| **inactive (dead)** | Stopped, although it is enabled at boot: someone stopped it, or it isn't started yet | grey |
| **idle (not in use)** | Stopped and not enabled at boot: off by design, such as a function this core type doesn't use, or FRR in layer 2 mode | grey |
| **not installed** | systemd doesn't know the unit on this host | grey |

A stopped unit that should be running is grey **inactive (dead)**, not red: check the **Boot** column to tell a deliberate stop from a function the core doesn't use.

### Actions

| Item | Shown when | Asks first? | What systemd does |
|---|---|---|---|
| **Start** | The unit isn't active | No | Starts it |
| **Restart** | Always (on a stopped unit it just starts it) | Yes | Stops and starts it |
| **Reload** | The unit is active and supports reloading (never for FRR) | No | Asks it to reload; for the Open5GS functions this only reopens the log file |
| **Stop** | The unit is active | Yes | Stops it; it stays stopped until started again, or until the next boot if it is enabled |
| **Don't start at boot** | The unit is `enabled` | Yes ("Disable *name*?") | Disables it at boot; it keeps running now |
| **Start at boot** | Any other boot state | No | Enables it at boot; it doesn't start it now |

The confirmation for **Restart** and **Stop** names the unit and warns that calls and registrations it handles may be interrupted. After an action a message says "*action unit*: done", or the result systemd gave instead: `failed`, `canceled`, `timeout`, `dependency` or `skipped`. "done" means systemd finished the job: a program that crashes right after starting shows "done" and turns amber or red on the next refresh, so look at the badge a few seconds later.

Two actions are refused, with a message after you confirm:

- **Stop** or **Don't start at boot** on `easyopen5gs-api` or `easyopen5gs-agent` ("EasyOpen5GS can't stop its own services from the UI"): you would lose the interface you need to start them again. Restart is allowed.
- **Reload** of `frr` ("FRR is never reloaded (it can drop routes); restart it instead"). The menu doesn't offer it, and the API refuses it.

The [Health](/docs/operations/health#restarting-a-function) page's function cards have the same **Restart** for the Open5GS functions.

## What a restart or a stop affects

A stop lasts until you start the unit again; a restart lasts a few seconds. Either way, these are the effects to plan for:

| Unit | Effect |
|---|---|
| MME | Drops every S1 association (S1: the 4G radio-to-core interface): eNodeBs reconnect and UEs (User Equipment: phones, modems) attach again |
| AMF | Drops every NGAP (NG Application Protocol) association: gNodeBs reconnect and UEs register again |
| SMF | Drops every PDU (Protocol Data Unit) session and 4G default bearer it controls; data stops until UEs set them up again |
| UPF | Interrupts all user traffic until the sessions are rebuilt |
| SGW-C | Drops the 4G bearers it controls; UEs attach again |
| SGW-U | Interrupts 4G user traffic until the bearers are rebuilt |
| HSS | Its Diameter peer (the MME) disconnects until it reconnects; new attaches wait |
| PCRF | Its Diameter peer (the SMF) disconnects until it reconnects |
| NRF | Every 5G function registers again; sessions in progress continue |
| SCP | Requests between 5G functions fail for a few seconds |
| AUSF, UDM, UDR, PCF, NSSF, BSF | New 5G authentications, registrations, subscriber lookups, policy decisions, slice selections or binding lookups fail or wait for a few seconds |
| MongoDB | Subscriber lookups stop: new attaches and registrations wait |
| BIND (`named`) | Running functions are not affected (they resolve names when they start), but a function started while BIND is down can't find its peers |
| Chrony | The clock re-synchronises; sessions are not affected. While it is stopped, devices that take their time from this host lose it |
| FRR | The OSPF and BGP sessions drop and are rebuilt: the functions' service addresses and the subscriber address pools are withdrawn from the neighbouring routers until they are up again. In layer 3 mode, stopping it makes the core unreachable |
| Prometheus and its exporters | The dashboards show a gap; the core is not affected |
| Grafana | Open dashboards reload; the core is not affected |
| EasyOpen5GS API | This page loses its connection for a few seconds; the core is not affected |
| EasyOpen5GS agent | Actions and live status fail for a few seconds; the core is not affected |

## Permissions

| Action | Permission |
|---|---|
| See the page | `services.read` |
| Start, stop, restart, reload, start or don't start at boot | `services.control` |
| The Logs icon | `logs.read` |

The built-in **operator** role has all three; **viewer** can see the page and the logs but has no **⋯** menu.

## Best practices

- **Change configuration on the component pages, not by restarting here.** Applying a change there restarts exactly what is needed, checks that it comes back healthy and rolls back if not; a restart here does none of that.
- **Restart, don't stop**, when a function misbehaves. A stopped function stays down until someone starts it.
- **Restart in a quiet period.** Restarting the MME, AMF, SMF or UPF disconnects radios or drops sessions.
- **Read the log before restarting** a failed unit: the reason it failed is in its last lines.
- **Don't disable a function the core uses.** It keeps running, but won't come back after a reboot. To stop using a function, change the core type in Core setup instead, which disables it for you.
- **Watch Restarts.** A number above 0 means a function crashed and systemd restarted it; the [Health](/health) page shows the crash and its cause.

## Troubleshooting

| Symptom | Likely cause | What to do |
|---|---|---|
| **activating (auto-restart)** that keeps coming back | The function crashes at start, usually on a configuration value or an address it can't bind | Open its **Logs**; fix the setting on its component page (the last apply can be rolled back from **History**) |
| **failed** | It crashed too often in a short time and systemd stopped trying | Read the log, fix the cause, then **Start** |
| A function the core needs shows **idle (not in use)** | It was stopped and disabled by hand | **Start at boot**, then **Start**, or deploy the core again from Core setup |
| "restart …: timeout" | The unit didn't stop or start within 120 seconds | It may still finish: check the badge after a refresh, then the log |
| "the EasyOpen5GS agent is not running" | The agent is down; nothing can be read or changed | On the host, as root: `systemctl start easyopen5gs-agent` |
| The Logs icon of an exporter opens an error | Not every exporter is a source of the central log | On the host: `journalctl -u <unit>` |

## See also

- [Health](/docs/operations/health): whether each function also listens where it should, and its crashes
- [Logs](/docs/operations/logs): what a unit said before it stopped
- [Configuration and deploy](/docs/operations/configuration-and-deploy): applying configuration changes safely
- [Audit](/docs/operations/audit): every service action is recorded
