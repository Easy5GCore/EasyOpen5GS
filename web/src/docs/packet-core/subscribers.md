---
title: Subscribers
summary: The SIM cards the core accepts: identity, authentication keys, subscription, rates, slices and data networks with their QoS, the live state of each SIM, CSV import and export, the SIM generator, and when to restart the MME and AMF.
order: 1
routes: [/subscribers, /subscribers/$imsi]
tags: [subscribers, SIM, IMSI, MSISDN, IMEISV, K, OPc, OP, AMF, SQN, Milenage, HSS, UDM, UDR, MongoDB, subscriber status, ODB, barring, network access mode, access restriction, RAU, TAU, UE-AMBR, APN-AMBR, slice, S-NSSAI, SST, SD, DNN, APN, QCI, 5QI, ARP, PCC rule, static IP, framed route, CSV import, export, SIM generator, restart MME AMF]
---

The **Subscribers** page lists every SIM card the core accepts and opens each one in full. A subscriber is one SIM: who it is, the keys that prove it, and the profile the core applies when it attaches: its rates, slices and the data networks it may use. Changes are saved straight into the subscriber database; there is no draft and nothing to deploy.

## Concepts

### Identity

- **IMSI** (International Mobile Subscriber Identity, TS 23.003 §2.2): the SIM's permanent number, usually 15 digits. It is the **MCC** (mobile country code, 3 digits), the **MNC** (mobile network code, 2 or 3 digits) and the **MSIN** (mobile subscription identification number, the rest). `001010000000001` is MCC `001`, MNC `01`, MSIN `0000000001` on the test **PLMN** (public land mobile network, the MCC + MNC pair) 001/01. The core finds a subscriber by its IMSI; in 5G the same value is the **SUPI** (subscription permanent identifier).
- **MSISDN** (Mobile Station International Subscriber Directory Number, TS 23.003 §3.3): the SIM's phone number, country code first, without `+`. Data works without one; voice over IMS and SMS need it.
- **IMEISV** (International Mobile Equipment Identity and Software Version, TS 23.003 §6.2.2): the phone, not the SIM. 16 digits: the 14-digit IMEI without its check digit, plus a 2-digit software version.

### Authentication

A SIM and the core share a secret and prove themselves to each other with the **Milenage** algorithm (TS 35.206) at every attach (4G **AKA**, authentication and key agreement, TS 33.401; 5G-AKA, TS 33.501).

- **K**: the subscriber key, 128 bits (32 hexadecimal characters). It exists only in the SIM and in the core.
- **OP** and **OPc**: OP is the operator's 128-bit variant key, often the same for a whole batch of SIMs. OPc is OP mixed with one SIM's K (TS 35.206 §4.1). SIM sheets list one or the other; Open5GS stores OPc.
- **AMF** here is the **Authentication Management Field** (TS 33.102 §6.3.2): 16 bits (4 hexadecimal characters) mixed into each authentication. `8000` marks an EPS (evolved packet system, 4G) or 5G authentication. It has nothing to do with the 5G **AMF** network function, the **Access and Mobility Management Function**.
- **SQN**: the sequence number, a 48-bit counter the core raises at every authentication so the SIM can reject a replayed challenge. When the SIM finds it out of step it reports a synchronisation failure and the core re-synchronises by itself.

In 4G the **HSS** (Home Subscriber Server) authenticates the SIM for the **MME** (Mobility Management Entity) over the **S6a** Diameter interface. In 5G the **AUSF** (Authentication Server Function) and **UDM** (Unified Data Management) do it for the **AMF**; the UDM reads subscriptions through the **UDR** (Unified Data Repository). In Open5GS the HSS and the UDR read the same MongoDB collection, so one record serves both.

### Subscription

What the HSS sends the MME in the subscription data (TS 29.272 §7.3): the subscriber status, **ODB** (operator determined barring), the **network access mode**, **access restriction data** and the periodic **RAU/TAU** timer (routing area update / tracking area update). These are 4G attributes; the 5G core uses the slices and data networks.

### Rates, slices and data networks

- **UE-AMBR** (UE aggregate maximum bit rate, TS 23.401 §4.7.3, TS 23.501 §5.7.2.6): the most all of a **UE**'s (user equipment: the phone or modem) non-guaranteed traffic may use, uplink and downlink, over all its sessions.
- **Slice**: a 5G network slice, identified by an **S-NSSAI** (single network slice selection assistance information): an **SST** (slice/service type, 1 to 255) and an optional **SD** (slice differentiator, 6 hexadecimal characters). SST 1 is **eMBB** (enhanced mobile broadband), 2 **URLLC** (ultra-reliable low-latency communication), 3 **MIoT** (massive IoT), 4 **V2X** (vehicle to everything), 5 **HMTC** (high-performance machine-type communication); 128 to 255 are operator-specific.
- **Data network**: the network a session reaches, named by an **APN** (access point name) in 4G and a **DNN** (data network name) in 5G; the same string serves both. Each data network a SIM may use is a **session** in its profile: in 4G a **PDN connection** (packet data network) with its default bearer, in 5G a **PDU session** (protocol data unit) with its default QoS flow.
- **QCI** / **5QI** (quality of service, QoS, class identifier, TS 23.203 §6.1.7; 5G QoS identifier, TS 23.501 §5.7.4): the class of a bearer or QoS flow, which sets its priority, delay budget and loss rate. 9 is ordinary internet, 5 IMS signalling, 1 conversational voice. **GBR** classes (guaranteed bit rate) reserve capacity; **non-GBR** classes don't.
- **ARP** (allocation and retention priority): a priority level from 1 (most important) to 15, and two flags, **pre-emption capability** (may this session take resources from lower-priority ones?) and **pre-emption vulnerability** (may higher-priority ones take its resources?). It decides who gets resources when a cell is full.
- **Session AMBR** (APN-AMBR in 4G): the most one data network's sessions may use. The lower of the UE-AMBR and the session AMBR applies.
- **PCC rule** (policy and charging control, TS 29.212): a policy rule that sets up a dedicated bearer (4G) or QoS flow (5G) with its own QCI and rates for the traffic its flows match.

## How EasyOpen5GS does it

- **Storage.** Subscribers live in Open5GS's MongoDB database `open5gs`, collection `subscribers`, in the Open5GS 2.8 document shape. A save reads the stored document, changes the fields the page edits and writes it back, so fields written by other tools stay.
- **Saved at once.** Unlike the core settings, a subscriber change is not a draft: **Save** writes it to the database and the HSS, UDM and PCRF read it at the next attach or session. There is no version history; export a CSV first if you may want the old values back.
- **The MME and AMF cache profiles.** An attached phone keeps the profile it attached with. When a save changes a subscriber's slices, data networks or fixed addresses, the page offers to restart the MME and AMF (see [After changing data networks](#after-changing-data-networks)).
- **Keys stay hidden.** The page never shows K, OP or OPc unless someone with the `subscribers.keys` permission chooses **Reveal**, and every reveal and every export with keys is recorded in the [audit log](/docs/operations/audit).
- **Live state.** The **Attached** column and the **Live** card read the Open5GS info API on the MME, AMF and SMF metrics listeners (the same source as [Radio access](/docs/packet-core/radio-access)), every 5 seconds.
- **Last save wins.** The page doesn't lock a subscriber: when two people edit the same SIM, the second save replaces the first. API clients can send the `If-Match` header with the subscriber's ETag (entity tag, a version stamp) to get `412 Precondition Failed` instead.

### Permissions

| Action | Permission |
|---|---|
| List, open, filter, export without keys, see the live state | `subscribers.read` (the live state also needs `config.read`) |
| Add, edit, delete, import, generate and add SIMs | `subscribers.write` |
| Reveal keys, export with keys | `subscribers.keys` |
| Restart the MME and AMF | `config.write` |

The built-in **viewer** role reads only; **provisioning** reads and writes without keys; **operator** has all three subscriber permissions. See [Users, roles and tokens](/docs/operations/users-roles-and-tokens).

## The Subscribers list

### Title row

- **Import CSV**: see [Importing a CSV file](#importing-a-csv-file).
- **Generate SIMs**: see [Generating SIMs](#generating-sims).
- **Add subscriber**: opens a menu, **Start from a template**, then the new subscriber page with that template filled in.

These three appear only with `subscribers.write`.

### Templates

| Template | What it fills in |
|---|---|
| **Data only** | One data network (`internet`), QCI 9, 1 Gbps each way |
| **Data + IMS voice** | `internet`, plus `ims` (QCI/5QI 5, ARP 1) for **VoLTE**/**VoNR** (voice over LTE / over New Radio) through EasyIMS, plus `xcap` (QCI/5QI 9) when the core has it. `xcap` carries **Ut**, the interface phones use to change call settings (forwarding, barring) over **XCAP** (XML configuration access protocol); iPhones drop IMS without it |
| **IoT, low rate** (Internet of Things) | IPv4 only, 1 Mbps each way, a 54-minute periodic update timer, network access mode "only packet" (no circuit-switched services) |
| **Blank** | The Open5GS defaults: `internet`, QCI 9, 1 Gbps |

The data network names come from the core in force: the template uses the core's `internet` (or its first data network that isn't `ims` or `xcap`), and its `ims` and `xcap` when it has them.

### Summary cards

| Card | What it counts |
|---|---|
| **Subscribers** | Every SIM in the database |
| **Attached now** | SIMs the MME (4G) or AMF (5G) holds a context for now, split 4G / 5G. Shown only when the live state is readable |
| **Barred** | SIMs whose status is operator determined barring. Click it to show only those; click again to clear |
| **With IMS voice** | SIMs with the `ims` data network. Click it to filter on `ims` |
| **Fixed addresses** | SIMs with a static IPv4 or IPv6 address on some data network |

### Search and filters

- **Search IMSI or MSISDN**: digits; matches the start of the IMSI or of an MSISDN.
- **All data networks**: only SIMs with that data network; each choice shows how many SIMs have it.
- **All slices**: only SIMs with that slice (`1`, or `1:000001` with an SD).
- **Any status**: **Service granted** or **Barred**.
- **Clear** resets them. The count on the right reads "N subscribers of M" while a filter is on.

The list refreshes every 15 seconds and shows 50 SIMs per page, sorted by IMSI.

### Columns

| Column | What it shows |
|---|---|
| (checkbox) | Selects the SIM; the header box selects the whole page |
| **IMSI** | Opens the subscriber |
| **MSISDN** | The first number; `+1` when it has a second |
| **Status** | `granted`, or `barred` (hover for the barring bits). `data only` when the network access mode is "only packet" |
| **Attached** | Live: a dot, a **4G** or **5G** badge, the state (`attached`, `registered`, `authenticating`…; see [Live](#live)) and since when, then each session's address. "not attached" when neither the MME nor the AMF holds the SIM |
| **Data networks** | The data networks in the profile, `ims` highlighted, and `static IP` when one is fixed |
| **Slices** | The slices (wide screens only) |
| **UE-AMBR ↑ / ↓** | Uplink and downlink UE-AMBR (medium screens and wider) |
| **…** | **Open**, **Copy profile to a new SIM**, **Export CSV**, **Delete** |

### Working on several SIMs

Select SIMs and a bar appears: **Export CSV** (without keys), **Export with keys** (asks first: the file can clone the SIMs) and **Delete**.

**Delete** removes the SIMs from the database at once. Phones attached now keep working until they detach (or the MME and AMF restart); after that they can't attach. The keys are gone for good: export them first if you may need the SIMs again.

## Importing a CSV file

**Import CSV** takes a file or pasted text, one SIM per line, with the header `imsi,k,opc,amf,msisdn,dnns,sst,sd` (columns in any order).

| Column | Meaning |
|---|---|
| `imsi` | Required |
| `k`, `opc` | 32 hexadecimal characters each, from the SIM sheet. Required for a new SIM; empty keeps the stored keys of an existing one |
| `amf` | Empty for `8000` |
| `msisdn` | Up to two numbers separated by `;`; may be empty |
| `dnns` | Data networks separated by `;`, such as `internet;ims` |
| `sst`, `sd` | The slice; empty means SST 1 without SD |

```text
imsi,k,opc,amf,msisdn,dnns,sst,sd
001010000000001,00112233445566778899aabbccddeeff,ffeeddccbbaa99887766554433221100,8000,,internet,1,
```

- A new IMSI is added with the Open5GS defaults; an existing one is **updated**: its keys (when given), numbers, and that slice's data networks. Data networks already in that slice keep their settings; other slices are untouched.
- Each line succeeds or fails on its own. The result reads "N added, N updated, N skipped", with a **Line** / **Problem** table for the skipped lines.
- Lines starting with `#` are comments. At most 100,000 lines.
- Files from **Generate SIMs** and **Export CSV** import as they are. An export writes one line per slice.

## Generating SIMs

**Generate SIMs** makes a range of new SIM identities to program blank SIM cards with. The keys are made in your browser.

| Field | What it does |
|---|---|
| **PLMN** | MCC + MNC every IMSI starts with. Taken from the core settings, so the SIMs are home SIMs of this core |
| **First MSIN** | The SIM number of the first IMSI; the rest count up from it, zero-padded so each IMSI has 15 digits |
| **How many** | 1 to 1000 at a time |
| **First MSISDN** | Optional: numbers counting up from this one, one per SIM |
| **AMF** | The authentication management field for all: `8000` unless the SIM vendor says otherwise |
| **OP (optional)** | One operator key for all SIMs: each OPc is worked out from it and the SIM's K. Empty: a random OPc per SIM |
| **Also add them to the core** | Adds the SIMs as subscribers too |
| **Profile** | The template the added SIMs get |

When the core runs 5G, a box shows the **5G SUCI** values (subscription concealed identifier: the encrypted IMSI a 5G phone sends) these SIMs need: the protection scheme, key ID and public key of the newest key the UDM loads, and **SUCI data** to download them for every loaded key. See [SUCI keys](/docs/operations/suci-keys).

**Generate** shows the SIMs (the first 50; the rest are in the file). **New keys** draws new keys for the same range. **Download CSV** saves `imsi,k,opc,amf,msisdn`, the file for your SIM programmer. **Add N to the core** adds them, showing "N added, N failed" and why each failure happened.

> [!WARNING]
> The keys exist only in that window until you download the CSV or add the SIMs. Close it first and they are lost.

## A subscriber's page

The title is the IMSI. Below it: the MSISDNs, the default slice's data networks, the slice and the UE-AMBR. **Copy profile** opens a new subscriber with this one's status, rates, slices, data networks, QoS and PCC rules (not its fixed addresses); **Delete** removes it. A `barred` badge shows when the status is operator determined barring.

### Live

What the MME (4G) and AMF (5G) hold for this SIM now, with each session from the SMF (session management function), read every 5 seconds. The badge reads `attached` or `not attached`. "Partly unknown" names a function whose info API didn't answer.

One block per access the SIM is on, headed **4G · MME** or **5G · AMF**, with "user plane active" (its tunnels to the radio are up), "idle" (released until it is paged or sends data) or "unknown":

| Row | What it shows |
|---|---|
| **State** | `attached` (4G) or `registered` (5G), with `connected` (a signalling connection through a radio now: ECM- or CM-CONNECTED, EPS / 5GS connection management) or `idle` (none; it keeps its sessions and is paged when data arrives). During a procedure: `authenticating`, `security mode`, `setting up`, `leaving`, `exception`. `sessions only`: the SMF has sessions but the MME or AMF didn't report the UE |
| **Since** | When it attached: from the MME's or AMF's log, or when EasyOpen5GS first saw it (it looks every 10 seconds). "(at most)" means only the function's start time is known |
| **eNodeB** / **gNodeB** | The radio its last message came through (4G base station: evolved Node B; 5G: next-generation Node B), its ID and address. Links to [Radio access](/ran) |
| **Cell** | The cell identity (28 bits in 4G: eNB ID then cell; 36 bits in 5G), the **TAC** (tracking area code) and PLMN of its last location report |
| **UE-AMBR** | The rate the core enforces, from the subscription |
| **Security** (5G) | NAS (non-access stratum: the signalling between phone and AMF) ciphering `nea0` to `nea3` and integrity `nia1` to `nia3`. `nea0` is no ciphering and is flagged |
| **Device** (5G) | The **PEI** (permanent equipment identifier, the IMEI or IMEISV) the phone sent |
| **Slices** (5G) | The allowed **NSSAI**: the slices the AMF lets it use |

The sessions table: **APN** / **DNN**, **EBI** (EPS bearer ID of the default bearer) or **PSI** (PDU session ID), **Address**, **QCI** / **5QI**, **Slice** (5G) and **State**.

"Not attached now" means neither the MME nor the AMF holds the SIM: the phone is off, out of coverage, detached, or its attach was rejected. [Logs](/logs) filtered by this IMSI says which.

### SIM keys

**K**, **OPc** (or **OP** when it was entered as OP), **AMF** and **SQN**, masked. "not stored" means the key is missing. **Reveal** (permission `subscribers.keys`) shows them and writes an audit entry; **Hide** masks them again.

### Last seen by the HSS

Written by the HSS when the SIM attaches over 4G; read-only. 5G-only SIMs show "never".

| Row | What it shows |
|---|---|
| **Last MME** | The MME that last registered the SIM (S6a Update-Location) |
| **Realm** | That MME's Diameter realm |
| **Seen** | When it did |
| **Purged** | `purged by the MME`: the MME dropped the SIM's context (Purge-UE) after a long detach; the next attach registers it again |
| **IMEISV** | The phone the SIM was last seen in |

### Identity

| Field | What it does | Default |
|---|---|---|
| **IMSI** | 6 to 15 digits; fixed once created (use **Copy profile** for a new IMSI). A warning shows when it doesn't start with this core's PLMN: the phone would see the network as roaming and may refuse it | |
| **MSISDN** | Up to two numbers, comma-separated, 3 to 15 digits each | None |
| **IMEISV** | Filled in by the core on attach; set it by hand only to pre-register a device | Not seen yet |

### Security

| Field | What it does | Default |
|---|---|---|
| **K** | 32 hexadecimal characters. On an existing SIM, empty keeps the stored key | |
| **OPc** / **OP** | 32 hexadecimal characters. Tick **I have OP instead of OPc** to enter OP: the core works out OPc and stores that | |
| **AMF** | 4 hexadecimal characters | `8000` |
| **SQN** | The next sequence number, sent only when you change it. Edit it only to reset a test SIM | 1 |

**Random K and OPc** (new subscribers) fills both with random values, for test SIMs you program yourself.

### Subscription

| Field | What it does | Default |
|---|---|---|
| **Subscriber status** | **Service granted**: the SIM may attach. **Operator determined barring**: the barring bits below apply | Service granted |
| **Network access mode** | **Packet and circuit**: data, plus CS fallback voice and SMS over SGs where the network offers them (CS: circuit-switched; SGs: the MME's interface to a 2G/3G MSC, mobile switching centre). **Only packet**: data only; the MME answers the attach as "EPS only" | Packet and circuit |
| **Periodic RAU/TAU timer** | Minutes between an idle phone's periodic updates (the HSS sends it in seconds). Longer saves battery; shorter finds lost phones sooner. 0 = the MME's own default | 12 |

**Operator determined barring** (TS 29.272 §7.3.30) shows the value as a number and one box per bit. They are stored always but apply only while the status is operator determined barring:

| Bit | Meaning |
|---|---|
| All packet oriented services barred | No data at all: attach is refused |
| Roamer access HPLMN-AP barred | When roaming, no sessions to APNs of the home network (HPLMN-AP: home PLMN access point) |
| Roamer access to VPLMN-AP barred | When roaming, no sessions to APNs of the visited network |
| All outgoing calls barred, and the international and inter-zonal variants | Circuit-switched calls; Open5GS only carries these bits to the MSC |

**Access restriction data** (TS 29.272 §7.3.31): radio accesses the SIM may **not** use, one box per bit: UTRAN (3G, UMTS terrestrial radio access network), GERAN (2G, GSM EDGE radio access network), GAN (generic access network), I-HSPA-Evolution, WB-E-UTRAN (LTE), handover to non-3GPP access, NB-IoT (narrowband IoT), enhanced coverage, NR (New Radio, 5G) as secondary RAT in E-UTRAN, unlicensed spectrum as secondary RAT, NR in 5GS, LTE-M (LTE for machines). RAT is radio access technology. The default, 32, is "handover to non-3GPP access not allowed".

### UE-AMBR

**Uplink** (phone to network) and **Downlink** (network to phone), each a number and a unit (bps, Kbps, Mbps, Gbps, Tbps, in steps of 1000). Must be more than 0. Default: 1 Gbps each way.

### Slices and data networks

Each slice card shows its S-NSSAI, its type, `default`, and `not offered by the core` when the core's settings don't list it (5G phones can't use it then). **Add slice** (up to 8), **Remove slice** (at least one stays).

| Field | What it does | Default |
|---|---|---|
| **SST** | 1 to 255 | 1, or the first core slice not yet used |
| **SD** | Empty, or 6 hexadecimal characters. The hint lists the core's slices | Empty |
| **Default slice** | The slice a 5G phone gets when it asks for none. 4G uses the default slice's data networks | The first slice |

Each data network of a slice (**Add data network**, up to 4 per slice) is a panel headed by its name and a summary (type, QCI, ARP, rates):

| Field | What it does | Default |
|---|---|---|
| **DNN / APN** | The data network's name; the list offers the core's. It must be one of the [core's data networks](/docs/packet-core/data-networks) for the phone to get an address: the page doesn't refuse another name, but the session then fails | |
| **Session type** | **IPv4**, **IPv6** or **IPv4v6**: the address families the phone may get. The data networks in this build have IPv4 pools only | IPv4v6 |
| **QCI / 5QI** | The default bearer's or QoS flow's class, from a list grouped "Non-GBR" and "GBR". Use 9 for internet, 5 for IMS signalling | 9; 5 on an IMS data network |
| **ARP priority** | 1 to 15 | 8; 1 on IMS |
| **Pre-emption capability** | **Disabled (may not pre-empt)** or **Enabled (may pre-empt)** | Disabled |
| **Pre-emption vulnerability** | **Disabled (protected)** or **Enabled (may be pre-empted)** | Disabled |
| **Session AMBR** | Uplink and downlink for this data network | The UE-AMBR; 10 Mbps on IMS |

**Addresses and routes** (folded; the summary shows "addresses from the pool" or what is set):

| Field | What it does |
|---|---|
| **Static IPv4**, **Static IPv6** | A fixed address on this data network instead of one from the pool. Keep it inside the pool and unique |
| **SMF / PGW-C IPv4**, **IPv6** | 4G only: the SMF (acting as **PGW-C**, the packet gateway's control plane) the MME should use for this data network instead of the one it finds by DNS. Leave empty on a single appliance |
| **Framed routes, IPv4**, **IPv6** | Networks behind the SIM (a router with a LAN): the UPF (user plane function) routes them to it. One per line, up to 8, host bits zero. Usually with a static address |
| **Local breakout allowed when roaming** | A visited network may connect this data network itself instead of tunnelling home (TS 23.501 §5.6.4) |

**PCC rules** (folded; "none: no dedicated bearers" when empty), up to 8 per data network. EasyIMS asks for voice bearers itself over **Rx** (4G, to the PCRF, policy and charging rules function) or **N5** (5G, to the PCF, policy control function), so static rules are for other fixed services.

| Field | What it does | Default for a new rule |
|---|---|---|
| **QCI / 5QI** | The dedicated bearer's class | 1 |
| **ARP priority** | 1 to 15; 0 = not set | 2 |
| **Pre-emption capability**, **vulnerability** | As for the session; "Not set" when stored empty | Enabled / Disabled |
| **MBR** | Maximum bit rate, uplink and downlink; 0 = not set | 128 Kbps |
| **GBR** | Guaranteed bit rate; 0 = not set | 128 Kbps |
| **Flows** | Up to 8, each **Downlink** or **Uplink** with an IPFilterRule (RFC 6733 §4.3) starting with `permit out`, such as `permit out udp from any 1-65535 to 198.51.100.0/24` | Two UDP flows, any to any |

### Bottom bar

**Save** writes the subscriber (fields in red must be fixed first); **Discard** puts back the stored values. "unsaved changes" shows while you edit, "read-only" without `subscribers.write`. Leaving with unsaved changes asks first.

### New subscriber

**Add subscriber** opens a new subscriber with centred template tabs (**Data only**, **Data + IMS voice**, **IoT, low rate**, **Blank**). Switching template keeps the identity and keys and replaces the profile. "No core settings yet" warns that the data networks and slices are Open5GS defaults because no core is set up. **Add subscriber** in the bottom bar saves it; **Cancel** returns to the list.

## After changing data networks

The MME and the AMF keep a copy of each attached subscriber's profile and read it again only when the phone registers from scratch; airplane mode on and off is not enough. After a save that changes slices, data networks or fixed addresses, the page shows **Phones attached now keep the old data networks**:

- **Restart MME and AMF now** (permission `config.write`) asks first, then restarts `open5gs-mmed` and `open5gs-amfd` as a job, recorded in the audit log with the reason. Every attached phone, 4G and 5G, loses its connection for a few seconds and attaches again by itself; calls and sessions in progress drop, and the radios reconnect their S1 and NG links. **Follow the job** opens it.
- **Later** hides the notice. Phones pick the change up at their next full attach.

## Troubleshooting

| Symptom | Likely cause | What to do |
|---|---|---|
| Attach or registration rejected, "authentication failure" in [Logs](/logs) | K or OPc doesn't match the SIM; OP entered as OPc; a non-standard AMF | Check the SIM sheet; tick **I have OP instead of OPc** if the sheet gives OP |
| "Synch failure" in the logs, then success | The SQN was out of step; the core re-synchronised | Nothing |
| The phone says "not allowed" or roams | The IMSI doesn't start with the core's PLMN | Use SIMs of this PLMN, or change the PLMN in [Core settings](/core) |
| Attached but no data on a data network | The DNN isn't one of the core's data networks, or the phone's APN setting differs | Compare the phone's APN with [Data networks](/dnn) and the profile |
| A 5G phone can't use a slice | `not offered by the core` on the slice | Add the slice to the core settings, or use one it serves |
| A change doesn't reach an attached phone | The MME/AMF cached the old profile | **Restart MME and AMF now** |
| A 5G SIM fails while 4G works | No home-network key on the SIM, or one the UDM doesn't load | See [SUCI keys](/docs/operations/suci-keys) |
| The **Attached** column is missing | Your role lacks `config.read`, or the phones list needs `subscribers.read` | Ask an administrator |
| `sessions only` | The SMF reports sessions but the MME or AMF info API didn't answer | Check them on [Health](/health) |

## Best practices

- **Import from the SIM vendor's file** rather than typing keys, and keep that file offline.
- **Export with keys only when you must.** The file can clone every SIM in it; it is audited, but delete it when done.
- **Give voice SIMs the Data + IMS voice template**, or let EasyIMS add the `ims` and `xcap` sessions through the link (see [IMS and voice](/docs/packet-core/ims-and-voice)).
- **Restart the MME and AMF in a quiet hour** after bulk changes to data networks; one restart covers every SIM.
- **Back up the appliance.** The subscriber database is part of the backup (see [Backup and restore](/docs/operations/backup-and-restore)).

## See also

- [Radio access](/docs/packet-core/radio-access): the radios and every phone on them
- [Data networks](/docs/packet-core/data-networks): the pools behind the DNNs
- [IMS and voice](/docs/packet-core/ims-and-voice)
- [SUCI keys](/docs/operations/suci-keys)
- [Logs](/docs/operations/logs): filter by IMSI
