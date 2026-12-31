<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/logo/easyopen5gs-dark.png">
  <img src="docs/images/logo/easyopen5gs-light.png" alt="EasyOpen5GS" width="440">
</picture>

**A complete Open5GS 4G EPC and 5G SA core, installed on one Ubuntu server and run entirely from a web GUI.**

![Ubuntu 26.04](https://img.shields.io/badge/Ubuntu-26.04%20LTS-E95420?logo=ubuntu&logoColor=white)
![Open5GS 2.8](https://img.shields.io/badge/Open5GS-2.8%20(EasyCore-gOpen5GS%20build)-0B7A75)
![4G + 5G SA](https://img.shields.io/badge/core-4G%20EPC%20%2B%205G%20SA-2D7FC1)
![L3 routed](https://img.shields.io/badge/networking-L2%20or%20L3%20(OSPF%2FBGP)-2E8B57)
![Status](https://img.shields.io/badge/status-active%20development-orange)

[Install](docs/guides/installation.md) ·
[Build the reference lab](docs/guides/reference-lab.md) ·
[Reference architecture](docs/guides/reference-architecture.md) ·
[All guides](docs/guides/README.md) ·
[Built-in docs](web/src/docs/README.md)

![EasyOpen5GS overview dashboard](docs/images/screenshots/overview.png)

</div>

## What EasyOpen5GS is

EasyOpen5GS turns a plain Ubuntu server into a private LTE and 5G standalone packet core. It installs
[Open5GS](https://open5gs.org) with every 4G and 5G network function, the subscriber store (MongoDB),
and the host around them: interfaces, routing, firewall, time, DNS, logs, monitoring and TLS. You
set the core up with a wizard and keep running it from a web GUI and an HTTP API.

- **One wizard builds the whole core.** Core type (4G, 5G or both), PLMN, tracking areas, slices,
  networking, data networks and the IMS link are collected in one draft. A review shows every file,
  every listener and every service restart before anything is applied.
- **Every change is reviewed, deployed as one job and versioned.** Any deployed version can be
  previewed and rolled back. Host network changes are reverted automatically unless you confirm
  that the host is still reachable.
- **Every setting is in the GUI.** Configuration files can still be opened in a code editor
  (Advanced mode), and every token is explained.
- **Routed (L3) by default.** Every network function gets its own /32 on a dummy interface, and the
  built-in FRR advertises them into OSPF. A site only adds the stack as an OSPF neighbour on its
  router (area 0 on one transit VLAN) and everything is reachable. The UE pools are announced over
  BGP to EasyIMS and EasyDNS alone. A simple **L2** mode (the host's own addresses, no routing) is the
  alternative for a single LAN.

EasyOpen5GS is the packet-core sister of [EasyIMS](https://github.com/Easy5GCore/EasyIMS), the IMS
appliance. They look and work alike, and they can be linked so that voice (VoLTE, VoNR and Wi-Fi
calling) is set up on both sides from one place. The full stack is deployed together, each part as
an active/standby pair ([High availability](docs/guides/high-availability.md)): **EasyOpen5GS** (the core), **EasyIMS** (voice and messaging), an **ePDG with
its AAA** ([EasyCore-ePDG](https://github.com/Easy5GCore/EasyCore-ePDG), EasyCore's fork of VectorCore's
ePDG, for Wi-Fi calling) and **[EasyDNS](https://github.com/Easy5GCore/EasyDNS)** (two DNS servers, ns1
and ns2, that the core adopts and feeds with its records), with
**[EasyManager](https://github.com/Easy5GCore/EasyManager)** above them. EasyManager is the start point: it
owns every pair by API, and the core keeps feeding EasyDNS as EasyManager's delegate. Without EasyManager the
core is the cluster's hub: it owns EasyDNS and switches every pair. The order of a deployment, for every
setup, is in EasyManager's [deployment workflows](https://github.com/Easy5GCore/EasyManager/blob/main/docs/guides/deployment-workflows.md).

> **Status (December 2026):** under active development and not yet released. The reference lab
> ([guide](docs/guides/reference-lab.md)) runs it as the live 4G and 5G core for real radios and
> phones, with EasyIMS and the ePDG next to it.

## What your site provides

L3 needs very little from your network. The router (or router pair) must:

- have an interface on one **transit VLAN** shared with the stack's hosts;
- run **OSPF area 0** on it as a broadcast network (hello 10, dead 40, no authentication; the stack
  never becomes the designated router) and win the DR and BDR roles;
- carry a matching **MTU** on that VLAN (the reference lab uses 9000);
- reach your radios, your Wi-Fi network and your upstream network, and send the stack's /32s
  (learned over OSPF) on to them.

Nothing else: the UE pools are never routed by your routers, because the core announces them to
EasyIMS over BGP. The values you fill in are your own; the reference lab's are the example (its
management, transit and Wi-Fi networks shown as documentation ranges):

| Input | Reference lab |
|---|---|
| PLMN (MCC / MNC), TAC, slices | 001 / 01, TAC 1, SST 1 SD 19cde1 and SST 1 |
| Transit VLAN and router address | a tagged VLAN, 192.0.2.0/24, router 192.0.2.1 |
| Management network | 198.51.100.0/24 |
| Service /32 blocks (one /24 per product, from .30) | core 10.10.51.0/24, EasyIMS 10.10.50.0/24, ePDG 10.10.52.0/24, EasyDNS 10.10.57.0/24, EasyManager 10.10.59.0/24 |
| UE pools | 10.45.0.0/24 internet, 10.46.0.0/24 ims, 10.47.0.0/24 xcap |
| BGP AS numbers and loopbacks | core 65030 (10.10.51.47), EasyIMS 65010 (10.10.50.36): the products' default AS numbers |
| Radios | eNodeB and gNodeB on their own subnet, routed to the core's /32s |
| Wi-Fi phone subnet | 203.0.113.0/24 |
| Admin passwords, subscriber keys, SUCI keys | yours: never reuse an example |

## Highlights

| | |
|---|---|
| **4G and 5G in one** | MME, SGW-C, SGW-U, SMF, UPF, HSS, PCRF (4G) and AMF, AUSF, UDM, UDR, PCF, NSSF, BSF, NRF, SCP (5G): all 16 network functions, 4G only, 5G only or both. |
| **Routed networking** | L3 with one /32 per network function on its own dummy interface, advertised over OSPF (the deployed design). L2, on the host's own addresses, is the alternative for a single LAN. |
| **Dynamic routing** | OSPF and BGP through FRR with BFD, authentication, an always-on import guard and review, confirm and rollback. UE pools are announced over BGP only, never into OSPF. |
| **Subscribers** | The SIM list in the GUI: add from a template, generate batches, import and export CSV, slices, data networks with QoS, static IPs, live attach state. |
| **SUCI keys** | Home-network keys for 5G SUCI concealment (profiles A and B): generate, import, retire, delete, and the values to program into SIMs. |
| **Data networks** | `internet`, `ims` and `xcap` with their own UE pools, NAT or routed, MTU and DNS. A native multithreaded UPF backend for throughput. |
| **DNS** | The core feeds the EasyDNS pair its records (phones' and Wi-Fi networks' names, the IMS zone delegated to EasyIMS, local records such as an ePDG name) and hands its DNS /32 over to it. Until that handover BIND on the core answers itself; after it, BIND stays as a forward-only cache for the core. |
| **EasyManager** | One console and API above the whole cluster: EasyManager owns the core by its owner code and runs every page of it. Without EasyManager the core is the cluster's hub. |
| **EasyIMS link** | Voice settings (the `ims` and `xcap` networks, P-CSCF, Rx and N5 policy, BGP, SMS over IMS) can be set by hand or kept in step by a paired EasyIMS. |
| **ePDG and Wi-Fi calling** | The ePDG and its AAA are part of the stack. The core peers with the AAA (SWx, S6b), answers the ePDG's names in DNS, and its build carries the fixes Wi-Fi calling needs. |
| **Radio access** | Connected eNodeBs, gNodeBs and phones, and the exact values to enter on the radios. |
| **Observability** | Live logs from every function, Prometheus and Grafana dashboards, health and service pages, crash recording. |
| **Backups** | Encrypted full backups, scheduled and copied off the host, restore onto the same or a new host. |
| **Security** | Roles and permissions, two-factor sign-in and passkeys, API tokens, service accounts, an audit log and an encrypted secret store. |

## Reference architecture

EasyCore deploys as one HA cluster on one routed network: an active/standby pair each for the core,
EasyIMS, the ePDG and EasyDNS, and EasyManager, nine hosts (ten with an EasyManager pair). Every
EasyCore repository shows the same two HA diagrams.

**HA, L3 logical.** Every service is a /32 on a dummy interface, announced over OSPF, and the /32s
float on the active node of each pair. The core announces the UE pools to EasyIMS and EasyDNS alone,
over eBGP from loopback to loopback, and accepts nothing back.

![HA L3 logical: four active/standby pairs, OSPF for every service /32, eBGP for the UE pools](docs/images/architecture/ha-l3-logical.png)

**HA, L3 physical.** Every host has a management NIC and a transit NIC.

![HA L3 physical: nine hosts, each with a management NIC and a transit NIC](docs/images/architecture/ha-l3-physical.png)

**Standalone.** A single EasyOpen5GS host, in L3 (OSPF) or L2 (a shared subnet with the router as
gateway). The rest of the stack is drawn as external boxes. Select an image to see it at full size.

| L3 | L2 |
|---|---|
| ![EasyOpen5GS standalone L3 logical](docs/images/architecture/standalone-l3-logical.png)<br>**L3 logical** | ![EasyOpen5GS standalone L2 logical](docs/images/architecture/standalone-l2-logical.png)<br>**L2 logical** |
| ![EasyOpen5GS standalone L3 physical](docs/images/architecture/standalone-l3-physical.png)<br>**L3 physical** | ![EasyOpen5GS standalone L2 physical](docs/images/architecture/standalone-l2-physical.png)<br>**L2 physical** |

The full explanation is in the [reference architecture guide](docs/guides/reference-architecture.md).
The diagrams are generated and checked by [docs/diagrams](docs/diagrams/README.md).

## Screenshots

| | |
|---|---|
| ![Core setup](docs/images/screenshots/core-setup-l3.png)<br>**Core setup:** the wizard, here with L3 routed addressing. | ![Review](docs/images/screenshots/core-review.png)<br>**Review:** every file, listener and restart before deploy. |
| ![Network](docs/images/screenshots/network-routing.png)<br>**Network:** OSPF and BGP neighbours, advertised /32s. | ![Subscribers](docs/images/screenshots/subscribers.png)<br>**Subscribers:** SIMs with live attach state. |
| ![Radio access](docs/images/screenshots/radio-access.png)<br>**Radio access:** connected eNodeBs, gNodeBs and phones. | ![SUCI keys](docs/images/screenshots/suci-keys.png)<br>**SUCI keys:** home-network keys and SIM values. |
| ![IMS and voice](docs/images/screenshots/ims-and-voice.png)<br>**IMS & voice:** the core next to EasyIMS. | ![Dashboards](docs/images/screenshots/dashboards.png)<br>**Dashboards:** built-in Grafana. |
| ![Block 4G confirmation](docs/images/screenshots/ran-block-confirm.png)<br>**Block 4G / 5G / all:** the header buttons ask first and say who loses service. | ![BGP to EasyIMS](docs/images/screenshots/wizard-bgp.png)<br>**BGP to EasyIMS:** multihop and update source, set in the wizard. |
| ![Speed test](docs/images/screenshots/speed-test.png)<br>**Speed test:** a built-in page phones open to measure the radio and the core. | |

## Architecture

```mermaid
flowchart LR
  subgraph RAN["Radio"]
    ENB["eNodeB"]
    GNB["gNodeB"]
  end
  subgraph CORE["EasyOpen5GS host"]
    EPC["MME · SGW-C · SGW-U<br/>HSS · PCRF"]
    FGC["AMF · AUSF · UDM · UDR<br/>PCF · NSSF · BSF · NRF · SCP"]
    SESS["SMF · UPF"]
    MONGO["MongoDB<br/>(subscribers)"]
    FRR["FRR<br/>OSPF · BGP"]
    BIND["BIND<br/>(cache after the EasyDNS handover)"]
    GUI["Web GUI · API · agent<br/>Prometheus · Grafana"]
  end
  IMS["EasyIMS<br/>(P-CSCF)"]
  EPDG["ePDG + AAA"]
  EDNS["EasyDNS<br/>(ns1, ns2)"]
  EM["EasyManager"]
  NET["Your routers"]

  ENB -- "S1-MME / S1-U" --> EPC
  GNB -- "N2 / N3" --> FGC
  EPC --- SESS
  FGC --- SESS
  EPC --- MONGO
  FGC --- MONGO
  IMS -- "Rx (Diameter)" --> EPC
  IMS -- "N5 (HTTP/2)" --> FGC
  EPDG -- "S2b · S6b · SWx" --> SESS
  FRR -- "OSPF: every /32" --> NET
  FRR -- "BGP: UE pools" --> IMS
  GUI -- "records (HTTPS)" --> EDNS
  FRR -- "BGP: UE pools" --> EDNS
  EM -- "owner API (HTTPS)" --> GUI
```

`easyopen5gs-api` serves the GUI and the REST API and runs unprivileged. `easyopen5gs-agent` is a small
privileged agent on a Unix socket: it writes only allow-listed files and controls only allow-listed
units. State is kept in MariaDB, and secrets are encrypted with a key sealed by `systemd-creds`.
The reference network (the HA cluster, and a standalone host in L3 and L2) is in the
[reference architecture](docs/guides/reference-architecture.md).

## Quick start

On a fresh **Ubuntu 26.04 LTS (amd64)** server with at least **4 GB of memory** and **8 GB free on `/`**:

```sh
# On a build machine (Go 1.27+, Node.js 22+)
make dist
scp dist/easyopen5gs-*-linux-amd64.tar.gz admin@core-server:

# On the server
tar -xzf easyopen5gs-*-linux-amd64.tar.gz && cd easyopen5gs-*-linux-amd64
sudo ./install.sh                 # --listen ADDRESS, --port PORT, --yes
```

The installer sets up everything:
- Open5GS 2.8 as the EasyCore-gOpen5GS fork, built on the host from a pinned commit (the first run takes
  several minutes; every network function stays stopped until you deploy a core);
- MongoDB 8.0, MariaDB, chrony, nftables, FRR and BIND;
- Prometheus and Grafana;
- EasyOpen5GS itself.

It then prints the web GUI's address and a one-time setup token. Open the address, create the first
administrator and run **Core setup**. Running the installer again upgrades EasyOpen5GS in place and
keeps the configuration, the database, the encryption key and a deployed core.

Build from `main` as above until the next release: the `v0.1.0` tarball on
[Releases](https://github.com/Easy5GCore/EasyOpen5GS/releases) predates the HA pairs, EasyDNS and
EasyManager. Full walkthrough: **[Installation guide](docs/guides/installation.md)**. A whole cluster,
EasyManager first: **[Deployment workflows](https://github.com/Easy5GCore/EasyManager/blob/main/docs/guides/deployment-workflows.md)**.

## Guides

| Guide | What it covers |
|---|---|
| [Deployment workflows](https://github.com/Easy5GCore/EasyManager/blob/main/docs/guides/deployment-workflows.md) (EasyManager) | The start point for a whole cluster: every setup, the order, the API calls |
| [Installation](docs/guides/installation.md) | Requirements, building, installing, first sign-in, the appliance CA, upgrades, ports, backups, troubleshooting |
| [Upgrade and roll back](docs/guides/upgrading.md) | Updating to a new release, what restarts, rolling back |
| [Build the reference lab](docs/guides/reference-lab.md) | The whole lab by hand: three VMs, OSPF to a router, a /32 per network function, BGP to EasyIMS, DNS, the ePDG's addresses, radios, subscribers and SUCI keys |
| [Reference architecture](docs/guides/reference-architecture.md) | The HA cluster and a standalone core as diagrams: who routes what, every service address, the nine hosts (four active/standby pairs and EasyManager), L3 and L2 |
| [Built-in documentation](web/src/docs/README.md) | The full manual shipped in the GUI: first setup, L2 and L3, network, subscribers, SUCI, backups |

## Components

| Component | Role | Version |
|---|---|---|
| [Open5GS](https://open5gs.org) (EasyCore-gOpen5GS fork) | The 4G and 5G network functions | 2.8, built from a pinned commit ([packaging/open5gs](packaging/open5gs/README.md)) |
| [MongoDB](https://www.mongodb.com/) | Subscriber store | 8.0 |
| [FRRouting](https://frrouting.org/) | OSPF, BGP and BFD | Ubuntu 26.04 package |
| [BIND](https://www.isc.org/bind/) | DNS for phones and the core's names | Ubuntu 26.04 package |
| MariaDB, chrony, nftables | EasyOpen5GS state, time, firewall | Ubuntu 26.04 packages |
| Prometheus, Grafana | Metrics and dashboards | installed and set up by EasyOpen5GS ([packaging/observability](packaging/observability)) |
| EasyOpen5GS | Go API and privileged agent; React/TypeScript GUI | this repository |

## Repository layout

| Path | Contents |
|---|---|
| `cmd/` | Entry points: the API server (`easyopen5gs-api`), the privileged agent (`easyopen5gs-agent`), the `easyopen5gsctl` CLI and the settings-catalog generator |
| `internal/` | Go packages: the core plan and its rendering, network, routing, subscribers, SUCI, backups, logs, auth, jobs, secrets |
| `migrations/` | MariaDB schema (goose) |
| `web/` | The React GUI and the built-in documentation (`web/src/docs`) |
| `packaging/` | The installer, systemd units, default configuration, and how each component is built and installed |
| `api/openapi.json` | The REST API description (also served by the GUI, with a browser) |
| `docs/` | Deployment guides (`docs/guides`) and images |

## Development

```sh
make build        # web UI (web/dist) + bin/easyopen5gs-{api,agent} + bin/easyopen5gsctl
make test         # go test ./...
make dist         # dist/easyopen5gs-<version>-linux-amd64.tar.gz
make openapi      # regenerate api/openapi.json and web/src/api/schema.d.ts
cd web && npm ci && npm run lint && npm run build && npm test   # GUI only
```

`scripts/dev-deploy.sh user@host` builds the project and installs it on a development host over SSH
(run `packaging/install.sh` on that host once first).

## Contributing

Work on feature branches and open pull requests into `main`. Use
[Conventional Commits](https://www.conventionalcommits.org/) for commit messages.
