---
title: Radio access
summary: The eNodeBs and gNodeBs connected to the core, their S1 and NG setup, tracking areas and slices, every phone on them, and the values to type into a radio so it connects.
order: 2
routes: [/ran]
tags: [RAN, radio, IMS home domain, Additional Home Domains, eNodeB, gNodeB, eNB, gNB, base station, S1, S1-MME, S1-U, S1AP, NG, N2, N3, NGAP, SCTP, GTP-U, S1 Setup, NG Setup, TAC, tracking area, PLMN, MCC, MNC, cell, S-NSSAI, GUMMEI, GUAMI, MME group, MME code, AMF region, AMF set, AMF pointer, UE context, connected, idle, paging, info API]
---

The **Radio access** page shows the radios connected to this core now, the phones on each, and what to set in a radio so it connects. It reads live data and changes nothing; the values it lists are edited in [Core settings](/core).

## Concepts

### Radios and their links

The **RAN** (radio access network) is the base stations. A 4G base station is an **eNodeB** (evolved Node B, eNB); a 5G one is a **gNodeB** (next-generation Node B, gNB). Each has two links to the core:

| Link | From | To | Carries | Transport |
|---|---|---|---|---|
| **S1-MME** | eNodeB | MME (Mobility Management Entity) | Signalling, **S1AP** (S1 application protocol) | SCTP, port 36412 |
| **S1-U** | eNodeB | SGW-U (serving gateway, user plane) | The phones' data | GTP-U, UDP port 2152 |
| **N2** | gNodeB | AMF (Access and Mobility Management Function) | Signalling, **NGAP** (NG application protocol) | SCTP, port 38412 |
| **N3** | gNodeB | UPF (User Plane Function) | The phones' data | GTP-U, UDP port 2152 |

**SCTP** (Stream Control Transmission Protocol) is a message transport like TCP with several streams per **association** (its word for a connection). **GTP-U** (GPRS tunnelling protocol, user plane; GPRS is the general packet radio service) carries each phone's packets in a tunnel per bearer or QoS flow.

### S1 Setup and NG Setup

Once the SCTP association is up, the radio sends an **S1 Setup Request** (4G, TS 36.413) or **NG Setup Request** (5G, TS 38.413) with:

- its **Global eNB ID** or **Global gNB ID**: the radio's ID and the **PLMN** (public land mobile network: **MCC**, mobile country code, plus **MNC**, mobile network code) it belongs to;
- its name, if configured;
- the **tracking areas** it serves: each a **TAC** (tracking area code) with the PLMNs broadcast in it and, in 5G, the slices (**S-NSSAI**: slice/service type **SST** and optional slice differentiator **SD**) it supports there.

The MME or AMF accepts only when it serves one of those PLMNs and TACs. It answers with its own identity: in 4G the **GUMMEI** (globally unique MME identifier: PLMN, **MMEGI** MME group ID, **MMEC** MME code), in 5G the **GUAMI** (globally unique AMF identifier: PLMN, AMF region ID, AMF set ID, AMF pointer). A failed setup leaves the association up but the radio unusable: it can't carry phones.

### Phones

A **UE** (user equipment: the phone or modem) known to the core has a context in the MME or AMF:

- **Registered**: 4G **EMM-REGISTERED** (EPS mobility management, EPS being the evolved packet system: attached), 5G **RM-REGISTERED** (registration management).
- **Connected** or **idle**: 4G **ECM**, 5G **CM** (connection management). Connected means a signalling connection through a radio now. Idle phones keep their sessions; the core **pages** them (asks the radios of their tracking area to call them) when data arrives.

The **cell** a phone is in is a **cell identity**: 28 bits in 4G (the eNB ID, then the cell), 36 bits in 5G (the gNB ID, then the cell).

## How EasyOpen5GS does it

- **The source is the core itself.** The Open5GS MME, AMF and SMF serve a JSON info API on their metrics listener: `/enb-info` and `/ue-info` on the MME, `/gnb-info` and `/ue-info` on the AMF, `/pdu-info` on the SMF (session management function). EasyOpen5GS reads them every 5 seconds and joins them: radios, the UEs on each, and each session's address.
- **When it connected.** The info API doesn't say when a radio or phone arrived. EasyOpen5GS takes it from the MME's or AMF's log; failing that, from when it first saw it (it looks every 10 seconds); failing that, the function's start time, shown as "(at most)".
- **The values for a radio** come from the core in force, the last deployed core settings, and the listeners the deployed functions really have open.
- **Read-only.** Nothing on this page changes the core or a radio.

### Permissions

| What | Permission |
|---|---|
| The page, radios, counts and values | `config.read` |
| The phones (IMSIs and addresses) | `subscribers.read`; without it the **Phones** section is disabled and phones show as "needs subscribers.read" |

## Using the page

### Title row and notices

- **Refresh** reads everything again now.
- **The core is not deployed**: radios can connect only once the MME or AMF runs. Deploy the core in [Core settings](/core).
- **Some of the core didn't answer**: names each function and info API path that failed (`MME /ue-info: connection refused`). The figures leave those out. The functions serve the info API on their metrics listener: check them on [Health](/health).

### Summary cards

| Card | What it counts |
|---|---|
| **4G radios** | eNodeBs with an S1 association to the MME; below, how many are **set up** (their S1 Setup succeeded) and how many **phones connected** through them now. "not part of this core" when the core is 5G-only |
| **5G radios** | gNodeBs with an NG association to the AMF, set up, and phones connected. "not part of this core" when the core is 4G-only |
| **Phones** | UEs the MME and AMF hold a context for: **attached (4G)**, **registered (5G)**, and how many are **connected** (the rest are idle) |
| **Data sessions** | **PDN connections** (4G, packet data network) and **PDU sessions** (5G, protocol data unit) the SMF holds now, per data network. Click it for [Data networks](/dnn) |

Hover a card for where its figure comes from.

### Connected radios section

One row per radio; click a row to list the phones whose last message came through it.

| Column | What it shows |
|---|---|
| **Access** | **4G** (LTE, through an eNodeB and the MME) or **5G** (5G NR standalone, through a gNodeB and the AMF). NR is New Radio; LTE is Long Term Evolution |
| **Radio** | Its name from its setup (else `eNB <id>` or `gNB <id>`), then its ID in decimal and hex and the PLMN of that ID, such as `ID 1 (0x1) · PLMN 001-01` |
| **Address** | Where its SCTP association comes from, the port, the number of SCTP **streams**, and which function it connects to |
| **Tracking areas** | Each TAC it sent, in decimal and hex (4 hex digits in 4G, 6 in 5G), with the PLMNs broadcast there and, in 5G, their slices in brackets: `TAC 1 (0x000001) · 001-01 [SST 1]`. "none sent" when its setup listed none |
| **Setup** | `set up`: the S1 or NG Setup succeeded. `not set up`: the association is up but the setup failed or is still running |
| **Phones** | UEs with a signalling connection through it now |
| **Connected** | When the radio connected (wide screens only); hover for the exact time and its source |

The expanded row lists its phones with **IMSI**, **State**, **Cell · TAC** and **Sessions**. Idle phones keep the radio they last used, so a radio can show phones after they move.

"No radio connected" means no eNodeB has an S1 association and no gNodeB an NG association. The **How radios connect** section has what to set.

### Phones section

Every UE the MME or AMF holds, with its serving radio and each session's address. A phone on 4G and 5G at once has two rows.

| Column | What it shows |
|---|---|
| **IMSI** | The SIM (International Mobile Subscriber Identity), linking to its [subscriber page](/subscribers); below it the **PEI** (permanent equipment identifier: the phone's IMEI, international mobile equipment identity, or IMEISV with its software version) when the phone sent one |
| **State** | A dot, the access badge, and the state: `attached · connected`, `attached · idle` (4G) or `registered · …` (5G); during a procedure `authenticating`, `security mode`, `setting up`, `leaving`, `exception` (a warning sign); `sessions only` when the SMF has sessions but the MME or AMF didn't report the UE. Then how long ago it attached |
| **Radio** | The radio's name and address |
| **Cell · TAC** | The cell identity in hex and the tracking area of its last location report |
| **Sessions** | Each data network and address, `ims` highlighted; "address not reported" when the SMF gave none |

### How radios connect section

**Where base stations connect** lists the RAN-facing listeners of the deployed core:

| Column | What it shows |
|---|---|
| **Interface** | **S1-MME**, **S1-U**, **N2** or **N3** |
| **Function** | The network function listening |
| **Address** | Address, protocol and port |
| **State** | `listening`, or `not bound` when the function doesn't hold that address (it isn't running, or the address is missing from the host) |

**Values for the radio** lists what to type into a radio's core settings. Radios need the same values or their setup fails.

| Value | What it is |
|---|---|
| **PLMN (MCC / MNC)** | What the radio broadcasts and puts in its Global eNB/gNB ID. Must match exactly, MNC length included: `01` and `001` differ |
| **Tracking area codes** | The TACs the MME and AMF serve. A radio broadcasting another TAC fails its setup |
| **MME address (S1-MME)** | Where eNodeBs open their SCTP association, port 36412 (4G cores) |
| **AMF address (N2)** | Where gNodeBs open theirs, port 38412 (5G cores) |
| **Slices (S-NSSAI)** | The slices the AMF serves, as `SST 1` or `1:000001`; a gNodeB lists the ones it supports per tracking area (5G cores) |
| **MME group ID / code** | The MME's GUMMEI parts; some eNodeBs ask for them (4G cores) |
| **AMF region / set / pointer** | The AMF's GUAMI parts; gNodeBs learn them in the NG Setup Response (5G cores) |
| **Network name** | The full and short names the core sends phones for their status bar |

The radio sends its user data to the S1-U or N3 address from the first table; it learns it from the core during each session setup, but its routing and firewall must allow it.

> [!NOTE]
> Radios need accurate time. The [Chrony](/config/chrony) page sets whether this host serves NTP (network time protocol) to them.

### Ranges in Core settings

Set in [Core settings](/core), step **Core**:

| Value | Range |
|---|---|
| MCC | 3 digits |
| MNC | 2 or 3 digits |
| TAC | At least one, no repeats; 1 to 65535 when the core runs 4G (16 bits), up to 16777215 for 5G only (24 bits) |
| MME group ID | 0 to 65535 |
| MME code | 0 to 255 |
| AMF region | 0 to 255 |
| AMF set | 0 to 1023 |
| AMF pointer | 0 to 63 |
| Slice | SST 1 to 255, SD empty or 6 hexadecimal characters; a 5G core needs at least one |
| Network names | 1 to 64 printable ASCII characters |
| Additional PLMNs | Up to 31 with the 4G core only (the MME's one GUMMEI lists 32 PLMNs), 11 once 5G is on (the AMF's and NRF's 12 PLMNs); at most 16 TACs per PLMN and 16 TAIs (tracking area identities) for all PLMNs together |

### Additional PLMNs

Step **Core** also takes **Additional PLMNs**: more PLMNs the same core serves, as when base stations broadcast several PLMNs (MOCN, multi-operator core network). Each has its MCC, MNC, TACs (empty: the primary PLMN's) and the data networks (APNs/DNNs) it offers. The MME gets one GUMMEI listing every PLMN (it has one identity, MMEGI and MMEC, for all of them) and a TAI per PLMN, the AMF a GUAMI, a TAI and the slices per PLMN, and the NRF lists every PLMN as a home PLMN (else 5G SIMs of the extra PLMN are treated as roamers). Every PLMN's TAIs go into one list, sent to phones whole.

- **IMS** on an additional PLMN (VoLTE, VoNR, VoWiFi, SMS over IMS through EasyIMS) needs the core's EasyIMS settings on ([IMS & voice](/ims)). With IMS on, the PLMN must offer the ims data network, and should offer xcap too when the EasyIMS settings add it (iPhones need it for Ut); with IMS off, it can't pick either. The PLMN's IMS home domain itself, ims.mnc<MNC>.mcc<MCC>.3gppnetwork.org, is added in EasyIMS (IMS setup → Network identity → Additional Home Domains), and the core takes that domain's DNS zones from EasyIMS only while IMS is on for the PLMN.
- IMS on an additional PLMN changes no network function file: the SMF hands the same P-CSCF list to every session that asks, the PCRF matches the P-CSCF's Rx requests to sessions by the phone's address, and the MME and AMF tell every phone that IMS voice is supported. The core's own 3GPP zones (EPC, 5GC) stay on the primary PLMN.
- The data networks picked are what the PLMN offers; each subscriber's profile still decides what a SIM may use. Give SIMs of an extra PLMN those data networks only, ims (and xcap) included when IMS is on.
- The base stations must broadcast the PLMN in their PLMN list with its TACs.
- 4G: the MME gives every phone a GUTI (globally unique temporary identity) of the primary PLMN, so a phone of an extra PLMN counts the primary PLMN as the one it is registered on. If it also sees a cell of the primary PLMN it may pick that one after a restart and attach as a roamer. Keep a test PLMN on its own cells.
- 5G: the AMF gives a phone that registers with its SUCI (subscription concealed identifier) a 5G-GUTI of the SIM's home PLMN.

## Phones on Wi-Fi Calling (VoWiFi)

A phone on Wi-Fi Calling reaches the core through the ePDG (IPsec from the phone on SWu, GTP-C to the SMF on S2b), so it has no radio and no MME or AMF context. It shows with a **VoWiFi** badge, **connected**, its IMS address and the time EasyOpen5GS first saw it; **Connected radios** lists the ePDG (the address from the core plan's EasyIMS settings) as a row without an S1/NG association. A phone on LTE and Wi-Fi Calling at once shows both lines.

The SMF reports each session's RAT type: **WLAN** for a session from the ePDG (S2b), **EUTRAN** for one from an eNodeB (S5/S8), **NR** for a 5G one. EasyOpen5GS goes by that. Only a core too old to report it falls back to elimination: a 4G-style PDN connection that the SMF holds but the MME has no bearer for is taken to be an S2b session. The tooltip on the badge says which one applied.

## Blocking the radios

The header has **Block 4G**, **Block 5G** and **Block all**. The core cannot switch a radio's transmitter off, so a block cuts the radios' link to the core and holds it down: inbound S1AP (SCTP 36412) to the MME for 4G, NGAP (SCTP 38412) to the AMF for 5G, dropped by its own nftables table (`inet easyopen5gs_ranblock`). The MME or AMF restarts once so the links close at once. Commercial radios take their cell out of service when the link is lost and stay out until it can be set up again; check how yours behaves before relying on it.

- The confirm dialog lists the radios that lose their link and the phones attached on that access technology: they lose service.
- A blocked access technology shows a red **4G blocked** or **5G blocked** badge in the header and a banner here, with who blocked it and since when. The button becomes **Unblock 4G**, **Unblock 5G** or **Unblock all**.
- **Unblock** only removes the rule; nothing restarts. The radios set the link up again on their own retry timers, usually within a minute or two.
- The block is kept by the agent: it survives restarts of the API, agent and functions, core deployments, network applies, upgrades and reboots. The agent checks every 30 seconds that the rule is loaded.
- It needs the `services.control` permission (administrators and operators); everyone who can read the core sees the state. Every block and unblock is in the [audit log](/docs/operations/audit).

## Troubleshooting

| Symptom | Likely cause | What to do |
|---|---|---|
| The radio never appears | Its SCTP association doesn't reach the MME/AMF: wrong address, no route (in L3 the address is a /32 announced over OSPF, Open Shortest Path First), or the firewall | Compare with **Where base stations connect**; check the state reads `listening`; check [Firewall](/docs/network/firewall) **Exposure** and the radio's route |
| Appears, `not set up` | A PLMN or TAC the core doesn't serve; MNC `01` against `001` | Compare with **Values for the radio** |
| Set up, but 5G phones can't register on a slice | The gNodeB doesn't list that slice for its tracking area, or the core doesn't serve it | Align the radio's slices with **Slices (S-NSSAI)** |
| Set up, phones attach, no data | S1-U/N3 unreachable from the radio (GTP-U, UDP 2152) | Check the radio's route and the firewall toward the S1-U/N3 address |
| Phones attach then drop, or calls fail after ringing | Radio time is off, or (voice) the radio has no QCI 1 / 5QI 1 bearer profile | Fix the radio's time source; check its QoS profiles |
| A radio keeps reconnecting | SCTP heartbeats lost on the path, or two radios using the same ID | Check the path; give each radio its own ID |
| eNodeBs reconnect every few minutes, phones detach, the MME log shows `eNB-S1[198.51.100.20] connection refused!!!` then `mme_gtp_send_release_all_ue_in_enb()` | The core's NIC MTU (for example 9000) is larger than the radio's path (1500) and no router sends ICMP frag-needed. S1AP/NGAP SCTP packets with DF set are dropped silently, retransmitted, and the association aborts | See [Radio links drop on a smaller path MTU](#radio-links-drop-on-a-smaller-path-mtu) |
| Figures missing, **Some of the core didn't answer** | A function's metrics listener is down | [Health](/health) |
| Radios stay silent after a deployment | The access technology is blocked (header badge) | Unblock it in the header |
| **Phones** section disabled | No `subscribers.read` | Ask an administrator |

The MME and AMF log every setup and its rejection cause: filter [Logs](/logs) on **MME** or **AMF (N2)**.

### Radio links drop on a smaller path MTU

**Symptom.** One or more eNodeBs reconnect about every five minutes, each time releasing every phone on that radio, so phones detach and calls break. The MME log shows `eNB-S1[198.51.100.20] connection refused!!!` followed by `mme_gtp_send_release_all_ue_in_enb()`. A ping with the do-not-fragment flag shows the break: `ping -M do -s 1472 203.0.113.10` (the radio) answers and `-s 1600` does not.

**Cause.** The core's transit interface can run at a large MTU such as 9000, while the radios sit behind a router on a 1500-byte network. The MME bundles S1AP messages into SCTP packets of several thousand bytes with the DF (do not fragment) bit set. A phone with a large radio capability makes the Initial Context Setup Request big enough to trigger this. A router that cannot forward such a packet should answer with ICMP "fragmentation needed"; when it does not, the packet vanishes, SCTP retransmits it until the association gives up and aborts. NGAP on the AMF behaves the same way.

**Fix.** EasyOpen5GS writes `net.sctp.plpmtud_probe_interval = 5000` to `/etc/sysctl.d/90-easyopen5gs.conf` and loads the `sctp` module at boot. With it, the kernel (5.13 and later) starts each SCTP path at 1200 bytes and probes upward with padded heartbeats (RFC 8899 PLPMTUD), so it finds the real path MTU without relying on ICMP. The setting only applies to sockets created after it is set. A core deployed with this release has it before the functions start; on an existing core, deploy once and then restart `open5gs-mmed` and `open5gs-amfd` in a maintenance window (phones re-attach). Check with `sysctl net.sctp.plpmtud_probe_interval`.

**Network side.** The cleaner fix is to let the router between the core and the radios send ICMP frag-needed (destination unreachable) on the interface facing the core, so the path MTU is also learned for the other traffic. Alternatively, lower the core's transit MTU to match the smallest MTU on the radio path.

## Best practices

- **Give every radio a name** in its configuration: it shows here instead of the bare ID.
- **Use your own PLMN and TACs**, not the defaults, and keep one TAC plan for 4G and 5G.
- **Keep the RAN on its own network**, reaching only S1-MME, N2, S1-U and N3 (see [Firewall](/docs/network/firewall)).
- **Watch "not set up"** after any change to the PLMN, TACs or slices: the radios must change with them.

## See also

- [Subscribers](/docs/packet-core/subscribers): a phone's live state
- [Data networks](/docs/packet-core/data-networks)
- [First setup](/docs/getting-started/first-setup): the PLMN, TACs and slices
- [L2 or L3 networking](/docs/getting-started/l2-vs-l3): where the RAN-facing addresses live
- [Firewall](/docs/network/firewall)
