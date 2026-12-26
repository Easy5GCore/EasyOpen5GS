# Build the reference lab by hand

This guide rebuilds the reference lab step by step, the way a person would do it in the web GUI: a
hypervisor with three Ubuntu VMs, a routed (L3) network with OSPF to a router, one /32 per
network function, BGP for the UE pools, DNS, an ePDG for Wi-Fi calling, real radios, subscribers and
SUCI keys. The lab itself is described in the [reference architecture](reference-architecture.md);
read that first if you want the picture.

The service addresses (`10.10.5x`, the published plan), names and test identities are examples you can
copy. The management, transit and Wi-Fi networks use documentation ranges (RFC 5737): use your own. Use
your own admin password and keep your own keys: this guide never contains either.

> [!IMPORTANT]
> This guide builds a **standalone** core, EasyIMS and ePDG by hand, one host each, to show every step in the
> GUI. The deployed design is the HA cluster with EasyManager (or the single-node managed cluster), built
> through the APIs in the order of EasyManager's
> [deployment workflows](https://github.com/Easy5GCore/EasyManager/blob/main/docs/guides/deployment-workflows.md).
> Section 7 uses the core's own BIND; in the cluster EasyDNS answers instead
> ([reference architecture](reference-architecture.md#dns-the-easydns-pair)).

> [!NOTE]
> **Status (December 2026):** this is the lab that carries real VoLTE, VoNR and Wi-Fi calls on real
> radios and phones. Where a step has no GUI yet, the guide says so and gives the shell or API
> command.

## Contents

- [What you build](#what-you-build)
- [1. The router](#1-the-router)
- [2. Create the three VMs](#2-create-the-three-vms)
- [3. Install EasyOpen5GS on the core VM](#3-install-easyopen5gs-on-the-core-vm)
- [4. Core setup, step by step](#4-core-setup-step-by-step)
- [5. Review and deploy](#5-review-and-deploy)
- [6. BGP for the UE pools: loopback to loopback](#6-bgp-for-the-ue-pools-loopback-to-loopback)
- [7. DNS for phones and Wi-Fi](#7-dns-for-phones-and-wi-fi)
- [8. The EasyIMS VM](#8-the-easyims-vm)
- [9. The ePDG VM](#9-the-epdg-vm)
- [10. Radios](#10-radios)
- [11. SUCI keys](#11-suci-keys)
- [12. Subscribers](#12-subscribers)
- [13. Verify](#13-verify)
- [Reference: every plan value and where it is set](#reference-every-plan-value-and-where-it-is-set)

## What you build

| Host | Role | MGMT (untagged) | Transit (tagged VLAN) | Service /32s |
|---|---|---|---|---|
| `EASYOPEN5GS-00101` | EasyOpen5GS: the 4G and 5G core (native UPF) | 198.51.100.11 | 192.0.2.11 | 10.10.51.30 to .47 |
| `EASYIMS-00101` | EasyIMS: P-, I- and S-CSCF, HSS, SMSC, MMTel, PSTN gateway | 198.51.100.21 | 192.0.2.21 | 10.10.50.30 to .36 |
| `EPDG-00101` | ePDG for Wi-Fi calling (required): EasyCore-ePDG with vectorcore-aaa | 198.51.100.31 | 192.0.2.31 | 10.10.52.30 and .31 |

![The HA cluster: who routes what](../images/architecture/ha-l3-logical.png)

- **Hypervisor:** Proxmox VE. All three VMs have 8 vCPU, 16 GB RAM and a 64 GB disk,
  Ubuntu 26.04 with `qemu-guest-agent`.
- **Routed design:** OSPF area 0 on the transit VLAN (192.0.2.0/24). The router is the designated
  router (`192.0.2.1`, DR). The VMs are OSPF hosts with priority 0 and
  advertise only their own /32s.
- **UE pools never enter OSPF.** The core announces 10.45.0.0/24 (`internet`), 10.46.0.0/24 (`ims`) and
  10.47.0.0/24 (`xcap`) to EasyIMS alone over eBGP.
- **PLMN 001/01**, TAC 1, slices SST 1 SD `19cde1` and SST 1 without SD.
- **Radios:** an eNodeB and a gNodeB on their own subnet reach the core through the router.
- **Wi-Fi phones** are on 203.0.113.0/24 and use the core's DNS, 10.10.51.39.

### The core's service addresses

Every network function gets its own /32 from 10.10.51.0/24, handed out from `.30` (keep `.1` to `.29`
of each /24 free for yourself).

| Address | Network function | What it carries |
|---|---|---|
| 10.10.51.30 | MME | S1AP (SCTP 36412): eNodeB S1-MME |
| 10.10.51.31 | SGW-U | GTP-U (UDP 2152): eNodeB S1-U |
| 10.10.51.32 | AMF | NGAP (SCTP 38412): gNodeB N2 |
| 10.10.51.33 | UPF | GTP-U (UDP 2152): gNodeB N3, ePDG S2b-U |
| 10.10.51.34 | PCRF | Diameter (TCP 3868): Rx from EasyIMS |
| 10.10.51.35 | SCP | SBI (TCP 7777): N5 from EasyIMS; also the source of the core's routed traffic |
| 10.10.51.36 | HSS | Diameter (TCP 3868): SWx from the AAA |
| 10.10.51.37 | SMF / PGW-C | GTP-C (UDP 2123) S2b from the ePDG; Diameter S6b |
| 10.10.51.38 | SGW-C | GTP-C (UDP 2123) |
| 10.10.51.39 | DNS (BIND) | DNS (53) for phones and the lab |
| 10.10.51.40 to .46 | NRF, AUSF, UDM, UDR, PCF, NSSF, BSF | SBI (7777), metrics (9090) |
| 10.10.51.47 | `dummy-bgp` | The core's BGP loopback (added by hand in [step 6](#6-bgp-for-the-ue-pools-loopback-to-loopback)) |

## 1. The router

The lab needs a router that must:

- carry the transit VLAN to the hypervisor's trunk (MGMT is untagged, the transit VLAN tagged), with an interface
  address of `192.0.2.1/24` and **MTU 9000** exactly matching
  the VM's transit NIC;
- run OSPF area `0.0.0.0` on that interface as a **broadcast** network, **no authentication**, hello
  10 and dead 40, and win the DR election (the VMs run with priority 0);
- know how to reach the radios' subnet, the Wi-Fi network (203.0.113.0/24) and the internet.

Nothing else is needed on the router: the VMs' /32s arrive through OSPF. The UE pools are not routed
by the router at all.

## 2. Create the three VMs

On the hypervisor, create each VM from the Ubuntu 26.04 cloud image. This is the core VM; `VMID` is any
free VM ID, and `TRANSIT_VLAN` is your transit VLAN. Change the ID, name, memory and address for the others. `vmbr0` is VLAN-aware.

```sh
qm create VMID --name EASYOPEN5GS-00101 --memory 16384 --cores 8 --cpu host \
  --net0 virtio,bridge=vmbr0 \
  --net1 virtio,bridge=vmbr0,tag=TRANSIT_VLAN,queues=8 \
  --scsihw virtio-scsi-single --agent 1 --ostype l26 --serial0 socket --vga serial0
qm set VMID --scsi0 VMSTORE:0,import-from=/var/lib/vz/import/ubuntu-26.04-server-cloudimg-amd64.img,discard=on,iothread=1
qm resize VMID scsi0 64G
qm set VMID --ide2 VMSTORE:cloudinit --boot order=scsi0 --ciuser YOUR_USER \
  --sshkeys YOUR_PUBLIC_KEY_FILE --ipconfig0 ip=198.51.100.11/24,gw=198.51.100.1 \
  --nameserver 8.8.8.8 --ciupgrade 0
qm start VMID
```

Why each choice:

| Setting | Value | Why |
|---|---|---|
| `net0` | `vmbr0`, untagged | MGMT: SSH, apt and the web GUI. Never advertised. |
| `net1` | `vmbr0`, `tag=TRANSIT_VLAN`, `queues=8` | The OSPF transit. It becomes `ens19` inside the VM. Set the NIC's MTU to 9000 to match the router (the transit VLAN must carry jumbo frames end to end). |
| `--agent 1` | on | The QEMU guest agent, so Proxmox sees the VM's addresses and can shut it down cleanly. |
| CPU | 8 cores, `host` | The core's native UPF pins four workers (CPUs 4 to 7). |

Create the EasyIMS VM (`EASYIMS-00101`, MGMT 198.51.100.21) and the ePDG VM (`EPDG-00101`, MGMT 198.51.100.31) the same
way.

On each VM, after first boot:

```sh
sudo apt-get update && sudo apt-get install -y qemu-guest-agent
sudo systemctl enable --now qemu-guest-agent
```

Name the VM's transit NIC: it must be `ens19` for the guide's addresses to match (Proxmox gives the
second virtio NIC that name on a q35 or i440fx machine; check with `ip -br link`). On the core and EasyIMS
VMs you set the transit address in each product's GUI. The ePDG VM is configured by hand in [step 9](#9-the-epdg-vm).

## 3. Install EasyOpen5GS on the core VM

Follow the [installation guide](installation.md): build the tarball with `make dist`, copy it to
the core VM and run:

```sh
sudo ./install.sh --yes --listen 198.51.100.11
```

Open `https://198.51.100.11:8443`, create the first administrator with the setup token, and use your
own password (at least 12 characters). Then [trust the appliance
CA](installation.md#trust-the-appliance-ca).

## 4. Core setup, step by step

Open **Core setup** in the left navigation (**Core settings** after the first deployment). The wizard
has six steps in the strip at the top: **1 Core**, **2 Networking**, **3 Data networks**, **4 EasyIMS**,
**5 Review**, **6 Deploy**. Everything you enter is kept in a draft until you deploy; **Save draft** in
the bottom bar stores it.

### Step 1: Core

![Core setup: core type and network identity](../images/screenshots/core-setup-identity.png)

| Where | Field | Value |
|---|---|---|
| Core type | | **4G + 5G** |
| Network identity | MCC | `001` |
| | MNC | `01` |
| | Tracking area codes (TAC) | `1` |
| | Network name | `DHI` |
| | Short network name | `DHI` |
| Circuit-switched domain (4G) | Combined attach as EPS only | off (turn it on once phones get IMS voice: the core has no SGs link, so CS fallback fails) |
| Advanced: core identifiers and slices | MME group ID | `2` |
| | MME code | `1` |
| | AMF region ID | `2` |
| | AMF set ID | `1` |
| | AMF pointer | `0` |
| | Network slices (S-NSSAI) | slice 1: SST `1`, SD `19cde1`; slice 2: SST `1`, SD empty |

The MNC `01` must match your SIMs: it is the digits after the MCC in every IMSI.

### Step 2: Networking

![Core setup: L3 addressing](../images/screenshots/core-setup-l3.png)

Choose **L3 — routed** under **How the base stations reach the core**.

| Card | Field | Value |
|---|---|---|
| Transit link to your router | Transit interface | `ens19` |
| | Transit address | `192.0.2.11/24` (also the OSPF router ID) |
| | OSPF area | `0.0.0.0` |
| Network function addresses | Service block | `10.10.51.0/26` |
| Advanced: OSPF details | OSPF priority | `0` (the router stays DR) |
| | Hello interval | `10` |
| | Dead interval | `40` |
| | Authentication | none |
| | Ignore MTU mismatch | off |

The **Network function addresses** table fills itself from the start of the block (`10.10.51.1`
upwards). The lab starts at `.30`, so edit each row's address: type the address from the table in
[The core's service addresses](#the-cores-service-addresses). Edit the rows in this order, each
network function with its own /32:

| Row | Address | Row | Address |
|---|---|---|---|
| MME | 10.10.51.30 | NRF | 10.10.51.40 |
| SGW-U | 10.10.51.31 | AUSF | 10.10.51.41 |
| AMF | 10.10.51.32 | UDM | 10.10.51.42 |
| UPF | 10.10.51.33 | UDR | 10.10.51.43 |
| PCRF | 10.10.51.34 | PCF | 10.10.51.44 |
| SCP | 10.10.51.35 | NSSF | 10.10.51.45 |
| HSS | 10.10.51.36 | BSF | 10.10.51.46 |
| SMF | 10.10.51.37 | DNS (BIND) | 10.10.51.39 |
| SGW-C | 10.10.51.38 | | |

(Avoid **Re-assign**: it hands the addresses out again from the start of the block.) The RAN-facing
addresses follow: S1-MME is the MME's /32, S1-U the SGW-U's, N2 the AMF's and N3 the UPF's. The block
`10.10.51.0/26` covers `.30` to `.47`, including the BGP loopback you add in step 6.

An optional **NTP address** for the base stations is not part of this table. To add one, press its button in the planner (it proposes the first free address after the functions' and BIND's, here beyond the table above; make sure it does not collide with the BGP loopback), then deploy. It becomes `dummy-ntp` and is advertised by OSPF; the firewall opens UDP 123 (and TCP 4460 for NTS) on it and chrony serves time on it. Point the radios' time-server setting at it, and check with `chronyc -n clients` on the core.

The core's own traffic toward the routed network leaves from the **SCP** address (`10.10.51.35`).

### Step 3: Data networks

![Core setup: data networks](../images/screenshots/core-setup-dnns.png)

Below the cards, **Speed test** serves a LibreSpeed page on the data networks' gateway addresses (for example `http://10.45.0.1`); a phone opens it to measure download, upload, ping and jitter through the radio, the UPF and the core. Every finished test is saved automatically and tied to the UE that ran it (IMSI, MSISDN, data network, 4G or 5G, cell) and to the user-plane setup in force; the **Speed tests** page under **Packet core** lists, filters, summarises and exports them as CSV, **Server** there sets the port, the data networks and the test parameters (duration, streams, overhead) without the wizard, and **Settings** sets how many results and how many days are kept (10000 and 90 by default). See *Speed test results* in the built-in documentation.

![Core settings: the Speed test card](../images/screenshots/speed-test.png)

Three data networks, each with its own UE pool. They are all handed `10.10.51.39` as the DNS server,
have MTU 1380 and are announced over BGP.

| Name | UE address pool | Gateway | DNS servers | NAT to the internet | Announce over BGP | Purpose |
|---|---|---|---|---|---|---|
| `internet` | `10.45.0.0/24` | `10.45.0.1` | `10.10.51.39` | on | on | general data |
| `ims` | `10.46.0.0/24` | `10.46.0.1` | `10.10.51.39` | **off** | on | voice (the P-CSCF is handed out here) |
| `xcap` | `10.47.0.0/24` | `10.47.0.1` | `10.10.51.39` | **off** | on | Ut / XCAP for phones that open a separate network (iPhone) |

`ims` and `xcap` are created for you by **step 4** when you turn EasyIMS on; adjust their pool
and gateway here. Under **Internet access → NAT interface** pick `eth0`, the interface that carries the
internet traffic.

**Core DNS** (further down this step; [step 7](#7-dns-for-phones-and-wi-fi) has the values) and the
**UPF data plane** card:

| Field | Value |
|---|---|
| Backend | **Native (multithreaded)** |
| Workers | `4` |
| Worker CPUs | `4, 5, 6, 7` |
| N6 steering | Fixed (default) |
| Receive batch | `16` |
| Transmit batch | `16` |

### Step 4: EasyIMS

![Core setup: the EasyIMS step](../images/screenshots/core-setup-ims.png)

Turn on **Work next to EasyIMS** and fill in (these are the lab's EasyIMS service addresses; see
[step 8](#8-the-easyims-vm)):

| Card | Field | Value |
|---|---|---|
| Next to EasyIMS | IMS data network | `ims` |
| | P-CSCF addresses | `10.10.50.30` |
| | EasyIMS DNS | `10.10.50.32` |
| | xcap data network (Ut) | on |
| Policy: Rx and N5 | P-CSCF Diameter identity (Rx) | `pcscf.ims.mnc001.mcc001.3gppnetwork.org` |
| | P-CSCF Rx address | `10.10.50.34` |
| | Rx port | `3871` |
| | N5 (5G voice QoS) | on |
| | Metrics for EasyIMS | on |
| BGP to EasyIMS | EasyIMS address | `10.10.50.36` |
| | EasyIMS AS | `65010` |
| | BFD | on |
| | Local AS | `65030` (read-only) |
| Advanced: SMS, VoWiFi and EasyIMS networks | SMSC SIP URI | `sip:smsc.ims.mnc001.mcc001.3gppnetwork.org:7090;transport=tcp` |
| | AAA server identity (VoWiFi) | `aaa.epc.mnc001.mcc001.3gppnetwork.org` |
| | AAA server address | `10.10.52.31` |
| | ePDG address (VoWiFi) | `10.10.52.30` |
| | EasyIMS networks | `10.10.50.0/24`, `10.10.52.0/24` |

## 5. Review and deploy

Open **Review** (or **Review & deploy** in the bottom bar, which saves the draft first).

![Review: network risks to acknowledge](../images/screenshots/core-review.png)

1. **Problems** must be empty (errors stop the deployment; each links to the step that fixes it).
2. **Network** lists what changes on the host: the transit address on `ens19`, the dummy interfaces
   (`dummy-mme`, `dummy-amf`, ..., `dummy-dns`), OSPF, the UE NAT. Tick every risk checkbox to confirm
   you expect them.
3. **Listeners** shows every socket the network functions will open; check that each RAN-facing one is
   on its own /32.
4. **Files** shows every Open5GS and host file; **Services** shows what starts.
5. Press **Deploy** and confirm.

The deployment is one job (**Deploy** step, or **Jobs**). Partway through it applies the network
change and **waits for you to keep it**: a pending panel appears (on the Network page too) with a
countdown, about **180 seconds**. Wait until the OSPF neighbour `192.0.2.1` shows **Full** on the
Overview, then press **Keep**. If you don't, the change is reverted and the deployment fails.

When the job finishes, every network function is running and listening on its own /32. On the router, `show ip route 10.10.51.30` should now point at `192.0.2.11`.

## 6. BGP for the UE pools: loopback to loopback

The BGP session to EasyIMS runs between two dedicated loopback /32s that OSPF advertises, not between
the transit addresses. This survives a transit change and lets either side move its link.

**On the core (EasyOpen5GS):**

1. **Network → Interfaces → Add interface → Dummy.** Name `dummy-bgp`, static address
   `10.10.51.47/32`. **Review and apply**, then **Keep**.
2. **Network → Dynamic routing → Advertised networks → Add**: prefix `10.10.51.47/32`, announced over
   **OSPF**. Review and apply, Keep. (The prefix is listed as a service address on `dummy-bgp`.)
3. The BGP neighbour itself is the **BGP to EasyIMS** card of the wizard ([step 4](#step-4-easyims)):
   address `10.10.50.36`, AS `65010`, BFD on. Multihop and the update source are set below.

![Core setup: BGP to EasyIMS with multihop and update source](../images/screenshots/wizard-bgp.png)

**Multihop 2 and the update source `10.10.51.47`.** The session goes loopback to loopback, which is two
hops away, so the neighbour needs **eBGP multihop TTL 2** and **Update source** `10.10.51.47`. The
wizard card does not show these two fields yet; the lab sets them through the core plan's API
(`ims.bgp.multihop` and `ims.bgp.update_source`), or EasyIMS sets them when the two are
[linked](../../web/src/docs/packet-core/ims-and-voice.md). Do it after the dummy interface exists
(the update source must be one of the host's addresses):

```sh
# 1. read the draft, 2. change the two fields, 3. save it (an API token from Users > Service accounts)
curl -sk -H "Authorization: Bearer $TOKEN" https://198.51.100.11:8443/api/v1/core/site > site.json
python3 - <<'PY'
import json
s = json.load(open("site.json")); s = s.get("draft") or s.get("site") or s
s["ims"]["bgp"].update({"multihop": 2, "update_source": "10.10.51.47"})
json.dump(s, open("site-new.json", "w"))
PY
curl -sk -X PUT -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  --data @site-new.json https://198.51.100.11:8443/api/v1/core/site
```

Then **Review & deploy** again, tick the risks, **Deploy** and **Keep**.

**On EasyIMS:** in **Network**, add a dummy interface `dummy-bgp` with `10.10.50.36/32`,
announce it over OSPF, and add a BGP neighbour `10.10.51.47`, remote AS `65030` (local AS `65010`), eBGP
multihop `2`, update source `10.10.50.36`, BFD on, with **its own import policy: UE pools only**. Keep
the three UE pools as static routes via `192.0.2.11` with route source **Learned, static
fallback**. See EasyIMS's [Open5GS integration guide](https://github.com/Easy5GCore/EasyIMS/blob/main/docs/guides/open5gs-integration.md).

**Check it:** on the core, **Network → Dynamic routing → Neighbors** shows the BGP neighbour
`10.10.50.36` **Established** with 3 prefixes sent and none accepted, and a BFD session **Up**. On
EasyIMS the neighbour shows 3 accepted.

![Network: OSPF and BGP neighbours](../images/screenshots/network-routing.png)

## 7. DNS for phones and Wi-Fi

The core's BIND at `10.10.51.39` is the DNS server Wi-Fi phones use (set it in the Wi-Fi network's
DHCP, for 203.0.113.0/24). It resolves any name for those phones, forwards the IMS zone to EasyIMS
(`10.10.50.32`, set in step 4) and answers the ePDG's names.

In **Core setup → step 3 Data networks → Core DNS**:

| Field | Value |
|---|---|
| DNS clients | `198.51.100.0/24`, `203.0.113.0/24`, `10.10.50.0/24`, `10.10.51.0/24`, `10.10.52.0/24`, `192.0.2.0/24` |
| Local DNS records | name `wo.vzwwo.com`, address `10.10.52.30` |

The data networks that hand out `10.10.51.39` are added as clients automatically. The ePDG's own name,
`epdg.epc.mnc001.mcc001.pub.3gppnetwork.org`, is answered from **ePDG address (VoWiFi)** in step 4. The
record `wo.vzwwo.com` is the Wi-Fi calling name some carrier profiles use.

On the ePDG's AAA peers: the core's HSS (`10.10.51.36`) and SMF (`10.10.51.37`) talk to the AAA servers
at `10.10.52.31` on TCP 3868; the identities are those of step 4.

## 8. The EasyIMS VM

EasyIMS is built from its own guide: [EasyIMS installation](https://github.com/Easy5GCore/EasyIMS/blob/main/docs/guides/installation.md).
Its addresses in the lab:

| Address | Role |
|---|---|
| 10.10.50.30 | P-CSCF (SIP toward phones; the address the core hands out) |
| 10.10.50.31 | rtpengine media |
| 10.10.50.32 | IMS DNS (BIND), queried by the core |
| 10.10.50.33 | Ut / XCAP |
| 10.10.50.34 | Rx to the PCRF (3871) and N5 to the SCP (7777) |
| 10.10.50.35 | PSTN gateway media |
| 10.10.50.36 | BGP loopback (`dummy-bgp`) |

Transit `192.0.2.21/24` on `ens19`, OSPF area `0.0.0.0` broadcast, priority 0, no authentication.
EasyIMS's **Packet core** page lists what to set on the core; this guide's [step 4](#step-4-easyims) is
exactly that.

## 9. The ePDG VM

The ePDG is a required part of the stack: Wi-Fi calling (VoWiFi) needs it, and it is deployed with the
core and EasyIMS every time. The ePDG VM runs EasyCore-ePDG with vectorcore-aaa and is
built by hand. Its host
network is the one part of the lab with no GUI. Apply the following on the ePDG VM.

**1. The service /32s on a dummy interface.**

```ini
# /etc/systemd/network/10-svc0.netdev
[NetDev]
Name=svc0
Kind=dummy
```

```ini
# /etc/systemd/network/10-svc0.network
[Match]
Name=svc0

[Network]
ConfigureWithoutCarrier=yes
Address=10.10.52.30/32
Address=10.10.52.31/32
```

**2. The transit, with the Wi-Fi route and the source-based rules.** The Wi-Fi phones' network is not
in OSPF. VectorCore builds each ESP security association on the source address of its route to the
phone; without the route below that is the MGMT address, and no ESP packet ever matches. The route
therefore carries a preferred source of the ePDG's own /32.

```ini
# /etc/systemd/network/20-ens19.network
[Match]
Name=ens19

[Network]
Address=192.0.2.31/24
LinkLocalAddressing=no
IPv6AcceptRA=no

# Traffic sourced from a service /32 leaves on transit (table 200)
[Route]
Gateway=192.0.2.1
Table=200

# The Wi-Fi phones, with the ePDG's /32 as source
[Route]
Destination=203.0.113.0/24
Gateway=192.0.2.1
PreferredSource=10.10.52.30

[RoutingPolicyRule]
To=10.10.50.0/24
Table=main
Priority=90

[RoutingPolicyRule]
To=10.10.51.0/24
Table=main
Priority=90

[RoutingPolicyRule]
To=10.10.52.0/24
Table=main
Priority=90

[RoutingPolicyRule]
To=192.0.2.0/24
Table=main
Priority=91

[RoutingPolicyRule]
From=10.10.52.30/32
Table=200
Priority=100

[RoutingPolicyRule]
From=10.10.52.31/32
Table=200
Priority=100
```

```ini
# /etc/systemd/network/20-ens19.network.d/40-mtu.conf
# VectorCore's native XDP refuses larger MTUs on virtio-net
[Link]
MTUBytes=3000
```

```ini
# /etc/systemd/networkd.conf.d/10-keep-foreign.conf
# networkd must never flush FRR's routes or the ePDG's rules
[Network]
ManageForeignRoutes=no
ManageForeignRoutingPolicyRules=no
```

```sh
sudo systemctl restart systemd-networkd
```

**3. FRR (OSPF).** `sudo apt-get install -y frr`, set `ospfd=yes` in `/etc/frr/daemons`, and use:

```text
frr version 10.5.1
frr defaults traditional
hostname EPDG-00101
log syslog informational
service integrated-vtysh-config
!
ip prefix-list UE-POOLS seq 5 permit 10.45.0.0/16 le 32
ip prefix-list UE-POOLS seq 10 permit 10.46.0.0/16 le 32
ip prefix-list UE-POOLS seq 15 permit 10.47.0.0/16 le 32
ip prefix-list LAB-SVC seq 5 permit 10.10.50.0/24 ge 32
ip prefix-list LAB-SVC seq 10 permit 10.10.51.0/24 ge 32
ip prefix-list LAB-SVC seq 15 permit 10.10.52.0/24 ge 32
!
route-map OSPF-IMPORT deny 10
 match ip address prefix-list UE-POOLS
exit
route-map OSPF-IMPORT permit 20
 match ip address prefix-list LAB-SVC
 set src 10.10.52.30
exit
route-map OSPF-IMPORT deny 30
exit
!
ip protocol ospf route-map OSPF-IMPORT
!
interface ens19
 ip ospf area 0.0.0.0
 ip ospf mtu-ignore
 ip ospf network broadcast
 ip ospf priority 0
exit
!
interface svc0
 ip ospf area 0.0.0.0
 ip ospf passive
exit
!
router ospf
 ospf router-id 192.0.2.31
exit
```

Then `sudo systemctl enable frr && sudo systemctl restart frr`. **Never `systemctl reload frr`** on
Ubuntu 26.04 with FRR 10.5: it replaces `watchfrr` and systemd kills FRR two minutes later. Restart
it instead. After network changes, compare `vtysh -c 'show ip route ospf'` with
`ip route show proto ospf`: if the kernel lost a route, a FRR restart puts it back.

The `set src 10.10.52.30` line makes every OSPF-learned route carry the ePDG's /32 as source, which the
same SA problem needs. The `mtu-ignore` is for the 3000 versus 9000 MTU mismatch with the router.

**4. The ePDG and AAA** ([EasyCore-ePDG](https://github.com/Easy5GCore/EasyCore-ePDG) and VectorCore's AAA in containers):
EasyCore-ePDG's [`deploy/` guide](https://github.com/Easy5GCore/EasyCore-ePDG/blob/main/deploy/README.md) builds both
from source and installs them (`deploy/install.sh`, `--ha` on a pair node). The addresses to give it (the site file's
`EPDG_IP`, `AAA_IP` and `PGW_GTPC_IP`):

| Service | Address | Ports |
|---|---|---|
| EasyCore-ePDG | 10.10.52.30 | UDP 500 and 4500 (SWu), UDP 2123 and 2152 (S2b), TCP 8080 (API) |
| VectorCore's AAA | 10.10.52.31 | TCP 3868 (SWm, SWx, S6b), identity `aaa.epc.mnc001.mcc001.3gppnetwork.org` |

The ePDG's S2b peer is the core's SMF at `10.10.51.37` and its user plane the UPF at `10.10.51.33`; the
AAA's SWx peer is the core's HSS at `10.10.51.36`. EasyIMS's
[Wi-Fi calling guide](https://github.com/Easy5GCore/EasyIMS/blob/main/docs/guides/wifi-calling.md)
covers the ePDG side.

## 10. Radios

![Radio access: values for the radio](../images/screenshots/radio-access.png)

The table lists each connected eNodeB and gNodeB and, as a **VoWiFi** row, the ePDG (`10.10.52.30`) that carries Wi-Fi calling sessions to the SMF.
The **Block 4G**, **Block 5G** and **Block all** buttons in the header cut the radios' link to the core after a confirmation that names who loses service; **Cancel** leaves everything as it was.

![Block 4G confirmation dialog](../images/screenshots/ran-block-confirm.png)

Open **Radio access → How radios connect** (it shows the live values). Enter on the radios:

| Setting | Value |
|---|---|
| MME (S1-MME) | `10.10.51.30`, SCTP 36412 |
| AMF (N2) | `10.10.51.32`, SCTP 38412 |
| S1-U and N3 | `10.10.51.31` and `10.10.51.33`, UDP 2152 (sent by the core; nothing to set on most radios) |
| PLMN | `001` / `01` |
| TAC | `1` |
| Slices | SST 1 with SD `19cde1`; SST 1 without SD |
| Voice bearers | QCI 1 (LTE), 5QI 1 (NR) |
| Data networks on the phone | `internet` first, then `ims` (and `xcap` where the phone asks for it) |

Point the eNodeB at the MME `10.10.51.30` and the gNodeB at the AMF `10.10.51.32`. Both reach the core's /32s through the router. When a radio
connects, **Radio access → Connected radios** lists it, and the 4G and 5G radio cards count it.

## 11. SUCI keys

![SUCI keys](../images/screenshots/suci-keys.png)

5G SIMs conceal their identity with a home-network key (SUCI). A fresh install creates **profile A
key 1** and **profile B key 2**, using fresh private keys. To use keys you already programmed into
SIMs, restore them into the **same key IDs** (open **SUCI keys**):

1. On key **1**: **Retire**, then **Delete**. Both are deployed through **Review & deploy** (the
   deployment is what stops the UDM loading the key and what removes its file).
2. **Import key** with the **Key ID** `1`, the **Protection scheme** of that key (profile A or B), an
   optional label, and the **Private key** (PEM, or 64 hex digits). Deploy.
3. Do the same for key **2**: **Retire**, **Delete**, deploy; **Import key** with ID `2`; deploy.

Two rules explain the order: the import refuses a key ID that is in use, and the **last key the UDM
loads cannot be retired**, so keep one loaded while you replace the other (that is why you do 1 then
2, not both at once). The page's **Program SIMs with** card shows the scheme, key ID and public key
to give your SIM vendor. Keep the private keys out of anything you publish.

## 12. Subscribers

![Subscribers](../images/screenshots/subscribers.png)

Open **Subscribers**. A subscriber is one SIM: its IMSI, its keys (K and OPc) and the data networks
it may use. Changes are saved straight into the subscriber database; there is nothing to deploy.

The lab's test SIMs use the test PLMN: IMSIs start with `00101`. A subscriber that should have voice
has an MSISDN too.

- **Add one:** **Add subscriber** offers templates. Fill in **IMSI**, **MSISDN**, **K**, **OPc** (or
  **OP**), **AMF** (`8000`) and the data networks (`internet`, `ims`, and `xcap` for iPhones), then
  **Add subscriber**.
- **Generate a batch:** **Generate SIMs** (PLMN `00101`, first MSIN, how many, first MSISDN, AMF,
  random OPc) makes keys you then program into blank SIMs.
- **Import:** **Import CSV** takes the header `imsi,k,opc,amf,msisdn,dnns,sst,sd`.

```csv
imsi,k,opc,amf,msisdn,dnns,sst,sd
001010000000001,<32 hex digits>,<32 hex digits>,8000,1000,internet;ims;xcap,1,
```

(The `dnns` list separator and exact rules are in the page's import dialog; the SIM generator's CSV,
header `imsi,k,opc,amf,msisdn`, imports as it is.) Use your own keys; never paste a real K or OPc
into a document that gets published.

After you change a subscriber's data networks, restart the MME and AMF (the page offers **Restart the
MME and AMF?**): they cache subscriber profiles, and an airplane-mode toggle on the phone is not
enough. If EasyIMS serves voice, the same subscribers (those with an MSISDN) exist in EasyIMS too:
import them there from the core.

## 13. Verify

| Check | Where | Expect |
|---|---|---|
| OSPF | Overview, Network → Dynamic routing | neighbour `192.0.2.1` **Full**; 17 or 18 /32s advertised |
| Network functions | Services, Health | all 16 running, listening on their /32s |
| Router | the router | `10.10.51.30` to `.47` learned from `192.0.2.11` |
| BGP | Network → Dynamic routing | neighbour `10.10.50.36` **Established**, BFD up, 3 prefixes sent |
| DNS | from a Wi-Fi phone or any listed client | `dig @10.10.51.39 wo.vzwwo.com` answers `10.10.52.30`; `dig @10.10.51.39 ims.mnc001.mcc001.3gppnetwork.org` is answered through EasyIMS |
| Radios | Radio access | eNodeB and gNodeB connected |
| Phones | Subscribers, Radio access → Phones | attached; sessions on `internet` and `ims` |
| Voice | EasyIMS | registration and a call, with a QCI 1 or 5QI 1 bearer |
| Wi-Fi calling | EasyIMS, the ePDG | a phone on 203.0.113.0/24 resolves the ePDG name through `10.10.51.39`, builds its IKE tunnel to `10.10.52.30`, and registers over Wi-Fi |

## Reference: every plan value and where it is set

The lab's core plan was first applied as one API call. This table maps each value to this guide's GUI
step so you can reproduce it by hand or compare.

| Plan field | Value | GUI |
|---|---|---|
| `core_type` | `both` | Step 1: Core type |
| `identity.mcc`, `mnc`, `tacs` | `001`, `01`, `[1]` | Step 1: Network identity |
| `identity.network_full`, `network_short` | `DHI` | Step 1: Network name |
| `identity.eps_only_combined_attach` | off (absent) | Step 1: Circuit-switched domain (4G) |
| `identity.mme_gid`, `mme_code` | `2`, `1` | Step 1: Advanced |
| `identity.amf_region`, `amf_set`, `amf_pointer` | `2`, `1`, `0` | Step 1: Advanced |
| `identity.slices` | SST 1 SD `19cde1`; SST 1 | Step 1: Advanced |
| `network.mode` | `l3` | Step 2: L3 — routed |
| `network.nat_interface` | `eth0` | Step 3: Internet access |
| `l3.transit_interface`, `transit_address`, `area` | `ens19`, `192.0.2.11/24`, `0.0.0.0` | Step 2: Transit link |
| `l3.ntp_address` | optional, an unused address of the block | Step 2: the planner's NTP address |
| `l3.block`, `nf_addresses`, `dns_address` | `10.10.51.0/26`, the table in step 2, `10.10.51.39` | Step 2: Network function addresses |
| `l3.ospf_priority`, `hello`, `dead`, `auth`, `mtu_ignore` | `0`, `10`, `40`, none, off | Step 2: Advanced: OSPF details |
| `l3.source_nf` | `scp` | Fixed by the wizard (the core's routed traffic leaves from the SCP's /32) |
| `dnns[]` | `internet`, `ims`, `xcap` | Step 3 and step 4 |
| `bgp.asn` | `65030` | Step 4: Local AS (read-only) |
| `ims.enabled`, `dnn`, `pcscf`, `dns` | on, `ims`, `10.10.50.30`, `10.10.50.32` | Step 4: Next to EasyIMS |
| `ims.pcscf_identity`, `pcscf_address`, `pcscf_port` | as in step 4 | Step 4: Policy: Rx and N5 |
| `ims.n5`, `ims.xcap`, `ims.share_metrics` | on | Step 4 |
| `ims.sms_over_ims` | the SMSC SIP URI | Step 4: Advanced |
| `ims.aaa_peers[0]` | `aaa.epc…` at `10.10.52.31:3868` | Step 4: Advanced |
| `ims.epdg` | `10.10.52.30` | Step 4: Advanced |
| `ims.networks` | `10.10.50.0/24`, `10.10.52.0/24` | Step 4: Advanced |
| `ims.sources` | EasyIMS's and the ePDG's addresses (the sources the firewall lets in) | Derived from the addresses above; extra sources through the API |
| `ims.bgp.address`, `remote_asn`, `bfd` | `10.10.50.36`, `65010`, on | Step 4: BGP to EasyIMS |
| `ims.bgp.multihop`, `update_source` | `2`, `10.10.51.47` | API only, [step 6](#6-bgp-for-the-ue-pools-loopback-to-loopback) |
| `dns.clients`, `dns.records` | as in step 7 | Step 3: Core DNS |
| `upf.backend`, `workers`, `cpu_affinity`, `n6_steering`, batches | `native`, `4`, `[4,5,6,7]`, fixed, `16`, `16` | Step 3: UPF data plane |
| `dummy-bgp` (10.10.51.47/32) | | Network → Interfaces, then Dynamic routing → Advertised networks |
