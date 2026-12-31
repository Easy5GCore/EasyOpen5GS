---
title: Dashboards and metrics
summary: Prometheus and Grafana on the appliance, what each dashboard shows and where every figure comes from, the scrape targets, and how to change retention or add your own dashboards.
order: 3
routes: [/dashboards]
tags: [dashboards, metrics, Prometheus, Grafana, monitoring, scrape, exporter, node exporter, BIND exporter, MongoDB, FRR, ogstun, throughput, KPI, TS 28.552, retention]
---

The **Dashboards** page shows the core's metrics over time: the network functions, the RAN they serve, attaches and registrations, sessions, the user plane, routing, DNS, MongoDB and the host. Prometheus collects the figures on the appliance and Grafana draws them, inside the EasyOpen5GS web UI and behind its sign-in.

## Concepts

- **Metrics** are numbers sampled over time: a *gauge* is a current value (UEs connected, sessions), a *counter* only goes up (registrations requested since the function started) and is shown as a rate per second or an increase over a window.
- **Prometheus** reads (*scrapes*) each metrics endpoint every 15 seconds and keeps the samples on disk. Each endpoint is a *scrape target*; a target is *up* when the last scrape worked.
- **Grafana** turns the samples into dashboards. Its panels are queries in PromQL, Prometheus's query language.
- The Open5GS functions name their counters after the 3GPP performance measurements of TS 28.552, so `fivegs_amffunction_rm_reginitreq` is *RM.RegInitReq*, initial registration requests at the AMF. The functions expose their counters without the usual `_total` suffix; Prometheus stores them with it (`fivegs_amffunction_rm_reginitreq_total`), so look for that name in Grafana's Explore view.

## How EasyOpen5GS does it

- **Installed with the appliance.** The installer adds Prometheus, promtool, the node and BIND exporters (Ubuntu packages) and Grafana OSS (Grafana Labs' repository, signing key checked against a pinned fingerprint, held at major version 13). Nothing of it listens beyond `127.0.0.1`; Grafana listens only on a Unix socket.
- **One sign-in.** EasyOpen5GS serves Grafana at `/grafana/` and signs you in with your EasyOpen5GS account. Your Grafana role follows your permissions: whoever manages users is a Grafana Admin, whoever may change settings an Editor, and whoever may view services a Viewer. Grafana's own login, sign-up, anonymous access, plugin downloads, public dashboards and snapshots are off.
- **Targets follow the core plan.** Every core deployment writes Prometheus's list of the Open5GS metrics endpoints (`/etc/prometheus/easyopen5gs-open5gs-targets.json`) from the plan's listeners, so the list is always the functions the core type runs, at the addresses the plan gives them. Prometheus re-reads it by itself; nothing restarts. The network change that turns dynamic routing on or off writes the FRR exporter's list the same way.
- **Dashboards ship with the release.** They are provisioned read-only in the Grafana folder *EasyOpen5GS* and replaced by every upgrade. To change one, save a copy under another name (Editor or Admin).
- **No invented numbers.** Every panel says where its figure comes from in its description (the **i** beside the title). A panel with no source shows *no data*, never zero.

## Scrape targets

| Target | Endpoint | What it gives |
|---|---|---|
| Open5GS (one per function) | each function's metrics listener, port 9090, from the plan | every function in the plan, 127.0.9.N by default (N is the function's position: MME 1, SGW-C 2, SGW-U 3, SMF 4, UPF 5, HSS 6, PCRF 7, AMF 8, NRF 9, SCP 10, AUSF 11, UDM 12, UDR 13, PCF 14, NSSF 15, BSF 16). The SGW-U's server exports the relay counters of its native data plane (`easycore_sgwu_relay_*`, one series per worker). The SGW-C and the SBI-only functions (NRF, SCP, AUSF, UDM, UDR, NSSF, BSF) each serve their own counters and gauges (for example `fivegs_nrffunction_nfregistrations`, `fivegs_ausffunction_ue_auth_req`, `sgwc_s11_create_session_requests`); the service state of every function also comes from the host. |
| Host | node exporter, `127.0.0.1:9100` | CPU, memory, disks, every interface (`ogstun`, the RAN-facing and transit links), clock sync, and the core's systemd services |
| MongoDB | `easyopen5gs-api`, `127.0.0.1:9216` | serverStatus and dbStats of the subscriber store, and the number of provisioned subscribers |
| Cluster hosts | `easyopen5gs-api`, `127.0.0.1:9216/hosts/...`, job `cluster_hosts` | the node exporters of the hosts that have no Prometheus of their own (the ePDG nodes and EasyManager's host). EasyManager reads each exporter through that host's API and pushes it here every few seconds (`PUT /observability/hosts/{host}`); a host it stops pushing for shows `up 0` after a minute. Nothing is opened on the network. |
| DNS (BIND) | BIND exporter, `127.0.0.1:9119` | queries, responses and errors from BIND's statistics channel (`127.0.0.1:8053`) |
| Routing (FRR) | FRR exporter, `127.0.0.1:9342`, only with dynamic routing on | OSPF neighbours, BGP sessions and prefixes, BFD |
| Prometheus | `127.0.0.1:9090` | its own series and storage |

The table at the bottom of the Dashboards page lists every target, its state, the last scrape and the last error.

> [!NOTE]
> Ubuntu's MongoDB exporter is a 2018 build that cannot talk to MongoDB 8.0, so `easyopen5gs-api` reads MongoDB's statistics itself on every scrape.

## The dashboards

| Dashboard | Shows |
|---|---|
| **Core overview** | Each function's service state; eNodeBs, gNodeBs and connected UEs; 4G attached and 5G registered subscribers; PDU and PDN sessions, bearers, UPF sessions; 5G registrations and 4G attaches with their success ratios; authentication failures; registration failures by 5GMM cause; UE traffic on `ogstun` |
| **5GC** | The AMF (registrations by type, failures by cause, authentication, paging, configuration updates, registered subscribers per slice), the SMF (PDU sessions, failures by 5GSM cause, N4, sessions per slice, QoS flows per 5QI) the PCF (AM and SM policy associations), and the SBI functions: the NRF (registered NF instances, registrations, discovery and subscription requests), the SCP (requests received and forwarded, errors), the AUSF (authentications), the UDM (authentication info, AMF registrations, subscription data), the UDR (data queries, subscribers not found), the NSSF (slice selections) and the BSF (bindings, discovery) |
| **EPC** | The MME (eNodeBs, UEs), the HSS (S6a requests, errors and answers; Cx and SWx), the PCRF (Gx with the PGW-C, Rx with the P-CSCF) and the SMF as PGW-C (S5-C sessions), the SGW-C (UEs, sessions, bearers, S11 Create Session requests and failures) and the SGW-U service state |
| **NRF, SCP, AUSF, UDM, UDR, NSSF, BSF** | One board per 5G service-based function, linked from the 5GC board: the NRF (registered NF instances, registrations, discovery and subscriptions), the SCP (requests received and forwarded, errors, error ratio), the AUSF (authentications, success and failure ratio, UE contexts), the UDM (authentication info, AMF registrations, subscription data, failure ratios), the UDR (data queries, subscribers not found), the NSSF (slice selections, success and failure ratio) and the BSF (bindings, discovery, not-found ratio). Each also shows the function's CPU, memory, open files and restarts |
| **SGW-C, SGW-U** | One board per 4G serving gateway function, linked from the EPC board: the SGW-C (UEs, sessions, bearers, S11 Create Session requests and failures) and the SGW-U (relayed packets and throughput, transmit path, send buffer pressure, drops and errors per worker), with the process's CPU, memory, open files and restarts |
| **User plane** | UPF sessions, QoS flows per DNN, PFCP associations, N4 session activity, the UPF's GTP-U datapath (datagrams, drops, datagrams per system call, multicast), the SGW-U relay and the UPF's native workers (packets and bytes, send buffer full, waits, drops and errors, per worker and in total), and throughput: `ogstun` per direction, every interface, drops, UDP errors |
| **Routing** | FRR: BGP neighbour state and the prefixes sent to EasyIMS and the core routers (the UE pools), OSPF adjacencies and their changes, LSAs, BFD, the route table |
| **DNS** | BIND: queries by type, responses, response codes, errors, upstream queries and their time, zone serials, named's memory and CPU |
| **MongoDB** | Connections, operations, documents, memory and cache, network, storage, lock queue, assertions |
| **Host** | CPU, load, memory, file systems, disk I/O, traffic, packets, errors and link state per interface, the core's services and their restarts, Prometheus itself |

Every per-function board has a **Node** picker, so on an HA pair you can look at one node or both. Pick a dashboard in the page's second navbar; **Open in Grafana** opens it full-size in a new tab, where the time range, zoom and panel menus are available.

## What the figures mean, and what they don't

- **User-plane throughput is measured on the host's interfaces.** Open5GS compiles the UPF's per-QoS N3 packet and volume counters out (they slowed the data plane), so the dashboards read the kernel's counters instead. On `ogstun`, *received* is uplink (what UEs send, after GTP-U decapsulation) and *sent* is downlink. The EasyCore-gOpen5GS UPF that EasyOpen5GS builds adds its own GTP-U datapath counters (`easycore_upf_*`): datagrams received and sent, drops, and how many datagrams each system call carries.
- **4G attaches are counted at the HSS.** The MME has no attach counter; every attach makes the MME send an Update Location Request (S6a ULR), so the HSS's ULR count is the attach count (plus tracking area updates to a new MME).
- **Some series appear only after the first event.** A failure counter with a cause label exists from the first failure with that cause; a per-slice or per-DNN gauge from the first UE on it. Until then those panels show *no data*.
- **Connected is not attached.** *4G UEs* and *5G UEs* count UEs with a signalling connection through a base station; idle UEs keep their registration (counted by *UE contexts* and *5G registered*) but drop out of the connected count.
- **Counters restart with their function.** Rates and increases handle a restart; a stat such as *Registrations (1 h)* may briefly read low after one.

## Settings

| Setting | Where | Default |
|---|---|---|
| Retention (how long samples are kept) | `--storage.tsdb.retention.time` in `/etc/default/prometheus` (component **Prometheus**, `/config/prometheus`) | 15 days; add `--storage.tsdb.retention.size=20GB` to cap the disk space too |
| Scrape interval | `scrape_interval` in `/etc/prometheus/prometheus.yml` | 15 s |
| Scrape targets | `/etc/prometheus/prometheus.yml`; the Open5GS and FRR lists are written by deployments | as in the table above |
| Grafana | `/etc/grafana/grafana.ini` (component **Grafana**, `/config/grafana`) | socket only, `auth.proxy` from EasyOpen5GS, nothing public |

Changes to the Prometheus files are checked with `promtool check config` before they are applied. The installer keeps your edits: on an upgrade, a file you changed stays and the release's version is left next to it as `FILE.easyopen5gs-new`.

## Best practices

- Keep the retention within the disk: watch **Host → Storage** and the root file system after the first week, and add a size cap if the disk is small.
- Use **Open in Grafana** and the time picker to look back at an incident; *Save as* a copy to keep a variant of a dashboard.
- When a panel says *no data*, check the scrape target in the table first, then whether the event has happened yet (see above).
- Don't add a second Prometheus that scrapes the appliance from outside: everything listens on loopback. Federate from this one through an SSH tunnel, or ship the logs instead.

## See also

- [Logs and log shipping](/docs/operations/logs)
- [Dynamic routing](/docs/network/dynamic-routing)
- [Configuration and deploy](/docs/operations/configuration-and-deploy)
