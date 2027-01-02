# Installation guide

This guide takes a fresh Ubuntu server to a running EasyOpen5GS appliance: requirements, building the
release, running the installer, the first sign-in, the first setup, upgrades, ports, file locations
and troubleshooting.

EasyOpen5GS installs and runs everything on the packet-core side: Open5GS with every 4G and 5G
network function, the subscriber database, routing, DNS, the firewall and monitoring. After the
installer finishes, everything else is done in the web GUI. To see a complete worked setup, follow
the [reference lab guide](reference-lab.md).

> [!NOTE]
> **Status (December 2026):** EasyOpen5GS is under active development. There is no package
> repository: you download a release tarball from
> [GitHub Releases](https://github.com/Easy5GCore/EasyOpen5GS/releases) (or build it from this
> repository) and install it with `install.sh`.

## Contents

- [How installation works](#how-installation-works)
- [The full stack](#the-full-stack)
- [Requirements](#requirements)
- [What your router provides](#what-your-router-provides)
- [Site inputs](#site-inputs)
- [Get the release tarball](#get-the-release-tarball)
- [Run the installer](#run-the-installer)
- [What the installer installs](#what-the-installer-installs)
- [First sign-in and the setup token](#first-sign-in-and-the-setup-token)
- [Trust the appliance CA](#trust-the-appliance-ca)
- [First setup](#first-setup)
- [L2, the alternative](#l2-the-alternative)
- [Upgrading](#upgrading)
- [Where things live on disk](#where-things-live-on-disk)
- [Backups](#backups)
- [Removing EasyOpen5GS](#removing-easyopen5gs)
- [Troubleshooting the installation](#troubleshooting-the-installation)

## How installation works

```mermaid
flowchart LR
  A["GitHub Release<br/>(or make dist)"] -->|"easyopen5gs-VERSION-linux-amd64.tar.gz"| B["Target host<br/>sudo ./install.sh"]
  B --> C["Installer prints<br/>web UI address + setup token"]
  C --> D["Browser: create the<br/>first administrator"]
  D --> E["Core setup wizard<br/>review and deploy"]
  E --> F["Subscribers, SUCI keys,<br/>radios"]
```

The installer does no core configuration of its own. It installs and bootstraps the software, builds
the core from source, starts the EasyOpen5GS API and agent, and prints the web address and a one-time
setup token. The network functions stay stopped until you deploy a core from the wizard. Everything
else (networking, PLMN, data networks, subscribers) is done in the web GUI.

## The full stack

EasyOpen5GS is deployed as part of one cluster, each product an active/standby pair (or a single host):

| Host | Product | Role |
|---|---|---|
| Manager | [EasyManager](https://github.com/Easy5GCore/EasyManager) | The start point: one console and API that owns every pair |
| Core | **EasyOpen5GS** (this guide) | 4G and 5G core, subscribers, routing, the records EasyDNS serves |
| DNS | [EasyDNS](https://github.com/Easy5GCore/EasyDNS) | ns1 and ns2 for the phones and the core, fed by the core |
| IMS | [EasyIMS](https://github.com/Easy5GCore/EasyIMS) | Voice and messaging: VoLTE, VoNR, SMS |
| ePDG | [EasyCore-ePDG](https://github.com/Easy5GCore/EasyCore-ePDG) (EasyCore's fork of VectorCore's ePDG) and VectorCore's AAA | Wi-Fi calling (VoWiFi): the phones' IPsec tunnels end here, and the AAA authenticates them against the core's HSS |

The order: EasyManager, the core pair (this guide), EasyDNS (adopted by the core), EasyIMS, the ePDG, the links
and subscribers, then EasyManager takes ownership. Every step, and why in that order, is in EasyManager's
[deployment workflows](https://github.com/Easy5GCore/EasyManager/blob/main/docs/guides/deployment-workflows.md). The
[reference lab guide](reference-lab.md) builds a standalone core, EasyIMS and ePDG by hand, including the ePDG's host
setup and the core's side of the Wi-Fi calling connection (the AAA peers, the ePDG address and the DNS names).

## Requirements

### The host

| Item | Requirement | Notes |
|---|---|---|
| Operating system | **Ubuntu 26.04 LTS** with systemd | The installer refuses any other release unless you pass `--force-os` (unsupported). |
| Architecture | **amd64** | The installer refuses other architectures. |
| Memory | **4 GB** minimum | The installer stops below about 3.5 GB of `MemTotal`. The reference lab uses 8 vCPU and 16 GB. |
| Disk | **8 GB free on `/`** at install time | The installer checks this. The core is compiled on the host, and logs, metrics and crash dumps need room afterwards. The reference lab uses 64 GB. |
| CPU | No installer check | The native UPF backend pins worker threads to CPUs; the reference lab gives the UPF four of its eight. |
| Virtualisation | A VM is fine | The reference lab runs the core in a Proxmox VM. |
| Internet access during install | Required | The installer uses the Ubuntu archive, MongoDB's package repository (`repo.mongodb.org`), GitHub (the pinned Open5GS source and its build dependencies) and `apt.grafana.com`. |
| Host role | A dedicated host | EasyOpen5GS takes over the host's network configuration, its nftables firewall, BIND, chrony, MariaDB and FRR. Treat it as an appliance. |

#### CPUs, NUMA and virtual machines

**System → CPU & NUMA** in the GUI shows the host's sockets, NUMA nodes, physical cores and logical CPUs, each NIC on its
NUMA node, per-CPU load and where the UPF's workers, the SGW-U's relays and the control plane run. There you can drag
the workers onto other CPUs; **Use suggested layout** puts one worker per physical core on the NIC's NUMA node. The change
goes into the core plan and is deployed like any other (the UPF and SGW-U restart for a few seconds).

Inside a VM the page shows the topology the hypervisor presents: pinning a worker to a vCPU only helps when that vCPU stays
on one host core. Pin the VM's vCPUs, give it the host's NUMA layout (or one host node) and place its NICs on the
hypervisor; EasyOpen5GS reads only its own `/sys` and `/proc` and never calls the hypervisor.

### Network interfaces and addresses

| Address | Purpose | Requirement |
|---|---|---|
| Management address | Web GUI and API (HTTPS, port 8443 by default), SSH | One explicit address. EasyOpen5GS never listens on `0.0.0.0` or `::`. |
| Transit address | OSPF to your router | A dedicated interface on the transit VLAN: an OSPF mistake then cannot cut off your access to the GUI. |
| Service /32s | One per network function (S1-MME, S1-U, N2, N3 and the rest) | A block you give the stack, for example a /24 per product handed out from `.30` upwards. |

### What your router provides

The deployed design is **routed (L3)**: a site only adds the stack as an OSPF neighbour. The router
(or router pair) must:

- have an interface on one **transit VLAN** shared with the stack's hosts (the examples:
  192.0.2.0/24, router address 192.0.2.1);
- run **OSPF area 0** on it as a **broadcast** network, hello 10, dead 40, no authentication, and
  hold the DR and BDR roles (the stack's hosts run priority 0 and never become DR);
- use the same **MTU** on the VLAN as the hosts' transit NICs (the lab: 9000);
- be able to reach your radios, your Wi-Fi network and the upstream network, and forward toward the
  stack's /32s as it learns them over OSPF.

Nothing else is needed: the UE pools are never routed by your routers, because the core announces them
to EasyIMS over BGP. If you cannot run OSPF, or have a single LAN, the [L2
alternative](#l2-the-alternative) needs no router at all.

### Site inputs

Everything below is a value you choose for your site. The reference lab's values are the example
that the [reference lab guide](reference-lab.md) uses.

| Input | Where you enter it | Reference lab |
|---|---|---|
| PLMN (MCC, MNC), TAC, slices | Core setup, step 1 | 001 / 01, TAC 1, SST 1 SD 19cde1 and SST 1 |
| Transit interface, address, area | Core setup, step 2 | `ens19`, 192.0.2.11/24, area 0.0.0.0 |
| Service block and per-function /32s | Core setup, step 2 | 10.10.51.0/26, from 10.10.51.30 |
| UE pools and gateways | Core setup, step 3 | 10.45.0.0/24, 10.46.0.0/24, 10.47.0.0/24 |
| EasyIMS addresses and the ePDG | Core setup, step 4 | 10.10.50.30 to .36, 10.10.52.30 and .31 |
| BGP AS numbers and loopbacks | Core setup step 4, Network | 65030 / 65010 (the defaults), 10.10.51.47 / 10.10.50.36 |
| Radio addresses | The radios | eNodeB to the MME 10.10.51.30, gNodeB to the AMF 10.10.51.32 |
| Wi-Fi phone subnet and its DNS | The Wi-Fi network's DHCP, Core DNS | 203.0.113.0/24, DNS 10.10.51.39 |
| Passwords, subscriber keys, SUCI keys | Sign-in, Subscribers, SUCI keys | yours; never reuse an example |

## Get the release tarball

> [!IMPORTANT]
> Build from `main` ([Build it from source](#build-it-from-source)) until the next release. The only release,
> `v0.1.0`, predates the HA pairs, EasyDNS and EasyManager.

### Download a release

Each release on [GitHub Releases](https://github.com/Easy5GCore/EasyOpen5GS/releases) has the tarball
`easyopen5gs-<version>-linux-amd64.tar.gz` and a `SHA256SUMS` file. Download both onto the target
host, check the tarball, then extract it:

```sh
sha256sum --check --ignore-missing SHA256SUMS
tar -xzf easyopen5gs-<version>-linux-amd64.tar.gz
cd easyopen5gs-<version>-linux-amd64
sudo ./install.sh
```

`sha256sum` must print `OK` for the tarball. If it does not, download it again and do not install it.
The tarball is the application only: the installer builds Open5GS on the host from the commit pinned
in `packaging/open5gs/source.env`. Then go on with [Run the installer](#run-the-installer).

### Build it from source

On a build machine with **Go 1.27 or later** and **Node.js 22 or later**, from a checkout of this
repository:

```sh
make dist
```

`make dist` builds the web GUI and the three binaries, then assembles
`dist/easyopen5gs-<version>-linux-amd64.tar.gz` (the version comes from `git describe --tags --match "v*"`). It contains
the binaries, the installer, the systemd units, the default configuration and the packaging scripts
for FRR, BIND, coredump handling, observability and the core build.

Copy the tarball to the target host:

```sh
scp dist/easyopen5gs-*-linux-amd64.tar.gz admin@core-server:
```

## Run the installer

Extract the tarball on the target and run the installer as root from the extracted directory:

```sh
tar -xzf easyopen5gs-*-linux-amd64.tar.gz
cd easyopen5gs-*-linux-amd64
sudo ./install.sh
```

For an unattended install on a given address:

```sh
sudo ./install.sh --yes --listen 192.0.2.30
```

### Options

| Option | Default | What it does |
|---|---|---|
| `--listen ADDRESS` | The address of the interface that holds the default route (IPv4 first, then IPv6) | The one address the web GUI listens on. `0.0.0.0`, `::` and `[::]` are refused, and the address must exist on the host. On a rerun without it, the address already configured is kept. |
| `--port PORT` | `8443` | The web GUI's HTTPS port. |
| `--yes`, `-y` | Off | Doesn't ask for confirmation. Without a terminal the installer doesn't ask anyway. |
| `--force-os` | Off | Installs on a release other than Ubuntu 26.04. Unsupported; it skips only the OS release check. |
| `--answers FILE` | None | Unattended install from a JSON answer file (address, host name, time zone, a preseeded setup token hash, the owner preseed for claim at birth). Implies `--yes`; flags win. See [Unattended install](unattended-install.md). |
| `--keep-answers` | Off | Keeps the answer file; by default one with an owner preseed is shredded once its contents are in place. |
| `-h`, `--help` | | Prints the options. |

The installer logs every command it runs to `/var/log/easyopen5gs-install.log`. When a command fails,
it stops and says what to look at. It waits up to 900 seconds for the dpkg lock, for example while
unattended-upgrades runs on a freshly booted host.

### What you see

The installer prints one line per stage:

1. **Checking the host**: root, systemd, Ubuntu 26.04, amd64, memory, free disk, the web GUI address.
2. **Installing host services (MariaDB, chrony, nftables)**.
3. **Setting up crash recording (systemd-coredump, size caps)**.
4. **Installing MongoDB 8.0 (the subscriber store)**.
5. **Building the core (Open5GS/EasyCore-gOpen5GS from source; the first time takes several minutes)**.
6. **Installing FRR (L3 networking, off until set up)**.
7. **Installing BIND (names the core's NFs, off until the core is deployed)**.
8. **Installing EasyOpen5GS `<VERSION>`**.
9. **Installing Prometheus and Grafana (dashboards)**.
10. **Waiting for the web UI**: up to 60 seconds for `https://<listen>/api/v1/setup/status` to answer.

It ends with:

```text
EasyOpen5GS is installed.
  Web UI:  https://192.0.2.30:8443/
  Setup token (enter it in the web UI to create the first administrator):
           <token>
  It is also in /var/lib/easyopen5gs/setup-token and is removed once the administrator exists.
  The browser warns about the certificate until you trust the appliance CA:
  download it from System > Certificate after signing in.
  Install log: /var/log/easyopen5gs-install.log
  Next: sign in and run Core > Setup (L2 or L3 networking, PLMN, the NF addresses).
```

> [!NOTE]
> The Open5GS network functions are installed but not running. They start, in dependency order, when
> you deploy from the Core setup wizard.

## What the installer installs

| What | Where it comes from | Purpose |
|---|---|---|
| `mariadb-server`, `chrony`, `nftables`, `iproute2`, `ca-certificates`, `curl`, `gnupg`, `tcpdump`, `software-properties-common`, `sqlite3` | Ubuntu archive | EasyOpen5GS's database, time, firewall and tools. `sqlite3` makes consistent copies of Grafana's database in full backups. |
| `systemd-coredump` setup | Ubuntu archive | Crashes recorded in the journal, cores kept compressed within size caps. |
| `mongodb-org` 8.0 | `repo.mongodb.org` (the `noble` suite: MongoDB publishes none for 26.04, and it runs fine) | The subscriber store every Open5GS function reads. |
| Open5GS (the EasyCore-gOpen5GS fork) | Built on the host from one pinned commit | The 16 network functions, `open5gs-<nf>d`, under `/usr/lib/easyopen5gs/open5gs`. |
| FRR and its exporter | Ubuntu archive | OSPF, BGP and BFD. Installed stopped; it starts when routing is set up. |
| BIND | Ubuntu archive | DNS for the core's network function names, phones and Wi-Fi networks. Installed off until the core is deployed. |
| Prometheus, exporters, Grafana and the dashboards | Ubuntu archive and `apt.grafana.com` | Metrics and dashboards. They listen on loopback only; the GUI serves Grafana behind its own login. |
| EasyOpen5GS | The tarball | See below. |

### The core build

The installer compiles the core on the target, once per version, from **one pinned commit** of the
[EasyCore-gOpen5GS](https://github.com/Easy5GCore/EasyCore-gOpen5GS) fork of Open5GS 2.8 (the pin is in
`packaging/open5gs/source.env`). The fork carries four fixes Wi-Fi calling needs, listed in
[packaging/open5gs/README.md](../../packaging/open5gs/README.md), which also explains the build, the
paths and how to bump the pin. Build dependencies are removed again after the build. Running
`install.sh` a second time costs seconds because an up-to-date build is detected and kept.

### EasyOpen5GS itself

| What | Where |
|---|---|
| `easyopen5gs-api`, `easyopen5gs-agent`, `easyopen5gsctl` | `/usr/bin/` |
| `easyopen5gs-api.service` | The API and web GUI, as the unprivileged `easyopen5gs` user |
| `easyopen5gs-agent.service` | The privileged agent: writes allow-listed files and controls allow-listed units, over a Unix socket |
| `easyopen5gs-net-guard.service` | At boot, reverts a network change that wasn't confirmed before a restart |
| `easyopen5gs-firewall.service` | Loads EasyOpen5GS's nftables table once a ruleset exists |
| `/etc/easyopen5gs/easyopen5gs.yaml` | The few settings the API needs before it reaches its database: listen address, TLS paths, database socket, agent socket, log level |
| `/etc/easyopen5gs/credentials/easyopen5gs-kek.cred` | The key that encrypts secrets in the database, sealed with `systemd-creds` (to the TPM when there is one) |

The API applies its database migrations itself when it starts.

## First sign-in and the setup token

1. Open the address the installer printed, for example `https://192.0.2.30:8443/`.
2. The certificate is self-signed on first start, so the browser warns. [Trust the appliance
   CA](#trust-the-appliance-ca) after signing in, or accept the warning for now.
3. While no user exists, the page is **Welcome to EasyOpen5GS**. Fill in:

   | Field | Rule |
   |---|---|
   | Setup token | The token the installer printed |
   | Username | At least 2 characters; `admin` is proposed |
   | Display name | Optional |
   | Password | At least 12 characters |
   | Repeat password | Must match |

4. **Create administrator** signs you in. The token file is deleted once the user exists.

If you lost the token, it is in a root-only file until the first administrator exists:

```sh
sudo cat /var/lib/easyopen5gs/setup-token
```

**Change the password later** under your profile (**Profile & security → Change password**: current
password, new password, repeat; it signs out your other sessions). If you are locked out, reset it
from the host with `sudo easyopen5gsctl user reset-password USER`.

> [!TIP]
> Turn on two-step sign-in (an authenticator app or a passkey) for the administrator under your
> profile once you are in. See
> [Users, roles and tokens](../../web/src/docs/operations/users-roles-and-tokens.md).

## Trust the appliance CA

The appliance makes its own certificate authority and serves the GUI with a certificate it issues.
After signing in, open **System → Certificate**, find **Appliance CA**, download the CA and install it
as a trusted authority on your computer or browser. The browser warning then goes away. On the same
page you can issue a certificate for more DNS names or IP addresses (**Issue from the appliance CA**)
or **Upload your own** certificate and key.

## First setup

This is the path from a new installation to a working core. The in-app guide
[First setup](../../web/src/docs/getting-started/first-setup.md) covers every field.

1. **Network** (recommended first). On a fresh host the Network page says **EasyOpen5GS doesn't manage
   this host's network yet** and shows what it read from netplan. Review and apply: it writes
   equivalent systemd-networkd files. Every network change is confirmed or reverted
   ([Changes and rollback](../../web/src/docs/network/changes-and-rollback.md)).
2. **Core setup**. The wizard has six steps: **Core**, **Networking**, **Data networks**, **EasyIMS**,
   **Review** and **Deploy**. In **Networking** choose **L3 — routed**, fill in the transit link and
   the service block (see [Site inputs](#site-inputs)), review and deploy.
3. **Subscribers**: add SIMs one by one, generate a batch or import a CSV.
4. **Radio access** shows the values to enter on your eNodeBs and gNodeBs.
5. **EasyIMS and the ePDG**: in the wizard's **EasyIMS** step, give the P-CSCF, the EasyIMS DNS, the
   Rx and N5 settings, the AAA server and the ePDG address, then bring up EasyIMS and the ePDG
   (reference lab guide, steps [8](reference-lab.md#8-the-easyims-vm) and [9](reference-lab.md#9-the-epdg-vm)).

The [reference lab guide](reference-lab.md) walks the whole wizard with a routed (L3) example.

### L2, the alternative

For a single LAN with no router running OSPF, choose **L2 — simple** in the Networking step: the
RAN-facing interfaces (S1-MME, S1-U, N2, N3) use addresses on the host's own interfaces and the
radios reach the core on the attached networks. Give N3 its own address in 4G + 5G (S1-U and N3 both
receive GTP-U on UDP 2152). Voice and BGP then need an IMS-facing address. See [L2 or L3
networking](../../web/src/docs/getting-started/l2-vs-l3.md) for every field. Switching later is one
deploy.

## Upgrading

The way to upgrade is by API: push the release to the node and start the install
([Upgrade by API](upgrade.md); EasyManager does it standby first). Running the installer again from
the extracted release is the break-glass way, for a node whose API is down (check the tarball
against `SHA256SUMS` first, see [Get the release tarball](#get-the-release-tarball)). The short
version, with rollback, is in [Upgrade and roll back](upgrading.md).

```sh
tar -xzf easyopen5gs-NEW-linux-amd64.tar.gz && cd easyopen5gs-NEW-linux-amd64
sudo ./install.sh --yes
```

- It upgrades EasyOpen5GS in place. The configuration, the database, the encryption key and a
  deployed core are kept.
- It restarts **the API and the agent** only. Your network functions keep running.
- If the release pins a **different core build** (`packaging/open5gs/source.env`), the installer
  rebuilds the core once, then restarts each running network function once. Phones attach again; an
  airplane-mode toggle may be needed.
- Database migrations are applied automatically when the API starts.
- Back up first ([Backups](#backups)) if the core is in use.

## Where things live on disk

| Path | Contents |
|---|---|
| `/etc/easyopen5gs/` | EasyOpen5GS's settings and the sealed encryption key |
| `/var/lib/easyopen5gs/` | State: TLS certificates, the setup token (until used), the core build stamp |
| `/var/lib/easyopen5gs-backups/` | Full backups made on the host |
| `/etc/open5gs/<nf>.yaml`, `/etc/freeDiameter/<nf>.conf` | Network function configuration, written by deploys |
| `/etc/open5gs/tls/`, `/etc/open5gs/hnet/` | Core TLS material and SUCI keys |
| `/var/log/open5gs/<nf>.log` | Network function logs (rotated daily, 14 kept) |
| `/usr/lib/easyopen5gs/open5gs/` | The active core build (a symlink to a build directory) |
| `/var/log/easyopen5gs-install.log` | The installer's log |

Configuration is changed in the GUI, not in these files; hand edits are shown as drift or overwritten
by the next deploy.

## Backups

**System → Backup & restore** makes encrypted full backups of the appliance, schedules them and copies
them off the host. The command line does the same:

```sh
sudo easyopen5gsctl backup create             # asks for a passphrase; stored in /var/lib/easyopen5gs-backups
sudo easyopen5gsctl backup inspect FILE       # decrypt, verify every checksum, show what it holds
sudo easyopen5gsctl backup restore FILE       # restore on this or a new host
```

See [Backup and restore](../../web/src/docs/operations/backup-and-restore.md) for what a backup holds,
scheduled and off-host targets, and restoring onto a new host.

## Removing EasyOpen5GS

There is no uninstaller. EasyOpen5GS is built to own its host: reinstall the operating system, or
stop and disable `easyopen5gs-api`, `easyopen5gs-agent`, `easyopen5gs-net-guard`,
`easyopen5gs-firewall` and the `open5gs-*d` services and remove the packages and files listed above by
hand. Back up your subscribers first (**Subscribers → Export CSV**, or a full backup).

## Troubleshooting the installation

| Symptom | Cause and fix |
|---|---|
| `EasyOpen5GS supports Ubuntu 26.04; this is …` | Wrong release. Use Ubuntu 26.04 LTS, or `--force-os` at your own risk. |
| `at least 4 GB of memory is needed` or `8 GB free on / is needed` | The host is too small. |
| `no default route to pick the web UI address from` | Pass `--listen ADDRESS`. |
| `<address> is not an address of this host` | `--listen` must be an address the host holds. |
| The core build fails | Read `/var/log/easyopen5gs-install.log`. The host needs GitHub and the Ubuntu archive. Rerun `sudo ./install.sh --yes`; `packaging/open5gs/install-open5gs.sh --force` rebuilds. |
| `the web UI did not come up` | `journalctl -u easyopen5gs-api -u easyopen5gs-agent`. |
| Locked out after an L3 or routing change | An unconfirmed change reverts at its deadline. For routing that was kept, run `sudo easyopen5gsctl routing disable` on the host console. |
| Forgot the administrator's password | `sudo easyopen5gsctl user reset-password USER`. |
