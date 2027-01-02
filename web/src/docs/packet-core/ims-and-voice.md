---
title: IMS and voice
summary: Running the core next to EasyIMS for VoLTE, VoNR and VoWiFi: the ims and xcap data networks, the P-CSCF, Rx and N5 policy, BGP and DNS, the EasyIMS checklist, and pairing the two appliances end to end, from the pairing link to approvals, take-over and unlinking, and pairing EasyDNS for central DNS.
order: 4
routes: [/ims]
tags: [ePDG address, IMS, EasyIMS, voice, VoLTE, VoNR, VoWiFi, P-CSCF, SIP, Rx, N5, PCRF, PCF, SCP, Gx, Diameter, dedicated bearer, QCI 1, 5QI 1, ims DNN, xcap, Ut, XCAP, BGP, DNS, delegation, SMS over IMS, SMSC, ePDG, AAA, SWx, S6b, pairing, pairing link, pairing code, link token, pin, heartbeat, take over, unlink, detach, link changes, approval, EasyDNS, DNS manifest, dns-link]
---

The **IMS & voice** page connects this core to EasyIMS, the IMS appliance, for voice: VoLTE, VoNR and VoWiFi. It sets this core's side (the `ims` and `xcap` data networks, the P-CSCF handed to phones, Rx and N5 policy, BGP and DNS), checks EasyIMS's requirements against the live core, and pairs the two appliances so EasyIMS keeps these settings in step with its own. Changes made here go to the core draft; nothing is live until you deploy.

## Concepts

### Voice over a packet core

Mobile voice today is SIP (Session Initiation Protocol) calls handled by an **IMS** (IP Multimedia Subsystem, TS 23.228), carried as data by the packet core: **VoLTE** (voice over LTE, 4G), **VoNR** (voice over New Radio, 5G) and **VoWiFi** (voice over Wi-Fi). The packet core doesn't handle calls; it gives phones the path and the quality of service (QoS) the IMS asks for.

1. The phone opens a session on the **`ims` data network** (APN, access point name, in 4G; DNN, data network name, in 5G) with a **QCI 5 / 5QI 5** default bearer or QoS flow: the QoS class (QoS class identifier; 5G QoS identifier) for IMS signalling.
2. With the session, the **SMF** (session management function, the 4G PGW-C) gives it the address of the **P-CSCF** (proxy call session control function), the IMS's SIP entry point: in the **PCO** (protocol configuration options) in 4G, in the session's NAS message (non-access stratum) in 5G.
3. The phone sends SIP REGISTER to the P-CSCF from its `ims` address. The IMS authenticates it against its own **HSS** (home subscriber server) with the same SIM credentials as the core.
4. For each call the P-CSCF asks the core's policy function for a voice bearer: over **Rx** (Diameter, TS 29.214) to the **PCRF** (policy and charging rules function) in 4G, or over **N5** (Npcf_PolicyAuthorization, TS 29.514) to the **PCF** (policy control function) through the **SCP** (service communication proxy) in 5G. The PCRF tells the SMF over **Gx** (a Re-Auth-Request, RAR); the SMF sets up a dedicated **QCI 1 / 5QI 1** bearer (conversational voice, guaranteed bit rate) to the radio.

Around that:

- **Ut / XCAP**: phones change call settings (forwarding, barring, caller ID) over Ut, XCAP (XML configuration access protocol) to the IMS. They use the **`xcap`** data network for it; iPhones drop IMS without it.
- **Routing without NAT**: the IMS must see each phone's (each UE's, user equipment's) own address, because it ties the SIP registration to it and sends media back to it. So the `ims` pool is **routed** and announced to EasyIMS over **BGP** (Border Gateway Protocol), never hidden behind NAT (network address translation).
- **DNS**: the IMS domain, `ims.mnc001.mcc001.3gppnetwork.org` for PLMN 001/01 (public land mobile network), is EasyIMS's. This core's DNS server delegates it to EasyIMS's.
- **IMS voice over PS**: the MME (Mobility Management Entity, 4G) and the AMF (Access and Mobility Management Function, 5G) tell phones in the attach or registration accept that IMS voice over the packet-switched domain is supported. Open5GS always does unless its global `no_ims` parameter is set; EasyOpen5GS never sets it.
- **SMS over IMS**: the HSS names the **SMSC** (short message service centre) phones use.
- **VoWiFi**: the phone reaches the core over Wi-Fi through an **ePDG** (evolved packet data gateway), authenticated by an **AAA** server (authentication, authorization and accounting) that talks to the HSS over **SWx** and to the SMF over **S6b**.

### Two appliances, one link

EasyIMS and EasyOpen5GS each own their own host. The **link** between them lets EasyIMS keep this core's IMS settings in step with its own, under rules both sides follow:

- **EasyIMS drives.** After pairing, only EasyIMS calls the other side: it reads this core's manifest, sends its own, plans, asks for changes and reports every minute. This core never calls EasyIMS.
- **Neither writes the other's files.** Each sends a **manifest** (a description of its side), and each turns the other's manifest into its own plan and deploys it with its own tools, review and history.
- **The core's administrator keeps control** of everything except the IMS settings, decides what EasyIMS may do and what it may apply without a person, and can take the settings back or unlink at any time.

## How EasyOpen5GS does it

The IMS settings are one part of the core plan, `ims` (shown as `site.ims` in the API), with the data networks they name. Three ways change it:

- by hand on the **Settings** section, then **Review & deploy**;
- by EasyIMS through the API (`PUT /core/ims`), without a link;
- by EasyIMS through the **link**, once paired. While linked the Settings section is read-only.

Turning the IMS settings on and deploying changes this core as follows:

| What | Where |
|---|---|
| The `ims` data network (and `xcap` when Ut is on) is added if missing: its own pool, not NATed, announced over BGP; `ims` gets MTU 1380 (maximum transmission unit) and EasyIMS's DNS server | The SMF and the UPF (user plane function), the `ogstun` interface |
| The SMF hands out the P-CSCF addresses on the IMS data network | `smf.yaml` |
| The PCRF peers with the P-CSCF for Rx (4G cores) | The PCRF's freeDiameter configuration |
| The PCF gets a voice profile for N5 (5G cores) | `pcf.yaml` |
| EasyIMS becomes a BGP neighbour; the announced pools go to it, nothing is accepted from it | FRR (FRRouting, the routing daemon) |
| The IMS domains are delegated to EasyIMS's DNS with NS (name server) records | BIND (the appliance's DNS server) |
| Traffic from the phones to EasyIMS's addresses is never NATed | The UE NAT rules |
| SMS over IMS, the AAA servers, metrics for EasyIMS | The HSS, SMF and the NF metrics listeners |

In **L2** mode with **an address per function** (the default for new plans) every function, the PCRF, SCP and DNS included, has its own address on the host's interface and EasyIMS reaches them directly, as in L3; no IMS-facing address is needed. In the **older L2 layout** (functions on host-local addresses) the PCRF, SCP and DNS can be reached only through an **IMS-facing address** (`network.l2.ims_facing`, set through the API); without it the review warns that EasyIMS can't reach them. See [L2 or L3 networking](/docs/getting-started/l2-vs-l3).

## Using the page

### Title row and bottom bar

- A badge says who manages the IMS settings: **managed by EasyIMS · name** (linked), **linked to name · paused** (taken over locally), **pairing open**, or **managed here** (by hand). None when nothing is set.
- **History**: the core's versions, shared with Core settings and [Data networks](/docs/packet-core/data-networks), each with a diff and one-click rollback. Every change EasyIMS applies is a version here too.
- The bottom bar: `deployed` or `not deployed`, **IMS on** or **IMS off** in the core in force, `read-only`, `unsaved changes`, **Discard**, **Save draft** and **Review & deploy**.

The sections: **Status**, **EasyIMS checklist** (with the number of items to fix), **Settings**, **Review**, **Deploy**.

### Status section

The **EasyIMS link** card comes first; see [Pairing with EasyIMS](#pairing-with-easyims). One line below it points to the [DNS page](/docs/network/dns), where the EasyDNS link and the EasyDNS servers this core owns are (see [Pairing with EasyDNS](#pairing-with-easydns)). Below them, "EasyIMS settings are off in the core in force" when the core runs without IMS.

**Core status for IMS**, with a badge "N met · N to fix · N outside the core" that opens the checklist:

| Cell | What it shows |
|---|---|
| **IMS sessions** | Sessions on the IMS data network now, 4G and 5G: phones that can register with EasyIMS |
| **XCAP sessions** | Sessions on `xcap`: phones reaching EasyIMS's XCAP server |
| **P-CSCF handed out** | How many P-CSCF addresses the SMF gives, and which |
| **Rx requests** | Rx AA-Requests (authorization-authentication) from EasyIMS's P-CSCF to the PCRF since it started, one per call leg asking for a voice or video bearer, and how many failed. 0 until the first VoLTE call |
| **Policy pushes** | Gx Re-Auth-Requests from the PCRF to the SMF since it started: a voice bearer added or removed in a running session |
| **BGP to EasyIMS** | The BGP session's state (`Established` is up; `Active`, `Connect`, `Idle` are not), how long it has been up and how many pools it sends |

**This side of the connection**: what EasyIMS sets on its side for this core, the same values EasyIMS's Packet core page asks for.

| Row | What it is |
|---|---|
| **P-CSCF address (for the SMF)** | EasyIMS's P-CSCF as phones get it |
| **P-CSCF Diameter identity** | The Rx peer the PCRF accepts, with its port |
| **Rx peer (PCRF)** | Where the P-CSCF opens Rx: the PCRF's Diameter identity, address and port. "(connects out)": in L2 without an IMS-facing address the PCRF listens host-locally and connects out to the P-CSCF |
| **Rx realm** | The core's Diameter realm, the P-CSCF's Destination-Realm |
| **N5 (SCP)** | Where the P-CSCF reaches the PCF through the SCP; "(host-local)" when EasyIMS can't reach it |
| **UE pools announced** | The pools this core announces over BGP |
| **BGP** | This core's AS (autonomous system) number and the address EasyIMS's BGP session comes to |
| **DNS** | Where EasyIMS asks this core's DNS for the core's names (`host-local` when it can't), and the IMS domain forwarded to EasyIMS |

**Phones on the IMS data network**: **IMSI** (International Mobile Subscriber Identity), **Access** (4G or 5G), **Address** (the one its SIP REGISTER comes from), **QoS** (QCI or 5QI) and **Since**. EasyIMS maps a SIP source address to its subscriber through the link's lookup by address. Listing phones needs `subscribers.read`.

### EasyIMS checklist section

**EasyIMS core requirements**: what EasyIMS needs from the packet core, checked against the core in force (or the draft, before the first deployment) and the live state. **Expand all**, **Copy as Markdown** and **Download** hand it to whoever runs EasyIMS. Each item has its state, what it is needed for (VoLTE, VoNR, QoS, SMS…) and, opened, the detail, what to do and a link.

| State | Meaning |
|---|---|
| **met** | EasyOpen5GS set it and the live state agrees |
| **needs action** | Change it here |
| **check** | Set, but the live state disagrees |
| **outside the core** | The radio, the phones or EasyIMS; not checkable from here |
| **not used** | Doesn't apply to this core type or setup |

The items: an `ims` APN/DNN with a QCI/5QI 5 default bearer in every voice subscriber's profile; the P-CSCF handed out; IP routing between the IMS pool and EasyIMS without NAT; "IMS voice over PS supported"; a QCI 1 / 5QI 1 bearer on the radios; a PCRF that accepts the P-CSCF over Rx (4G); freeDiameter's message dump extension off; a PCF reachable over N5 (5G); the same SIM credentials in the core and EasyIMS; an `xcap` APN/DNN; the IMS domain resolved through EasyIMS; Wi-Fi calling's AAA peers; SMS over IMS.

### Settings section

Off, the section offers **Work next to EasyIMS**, which turns the settings on with their defaults. While linked it is read-only, headed **Managed by EasyIMS**: the API answers `409 link.managed`.

**Next to EasyIMS** (with the **Work next to EasyIMS** switch to turn it off):

| Field | What it does | Default |
|---|---|---|
| **IMS data network** | The data network phones use for IMS. Saving adds it when missing | `ims` |
| **P-CSCF addresses** | EasyIMS's P-CSCF, IPv4 (the PCO carries addresses), comma-separated, such as `192.0.2.10`. Without one, phones aren't told where the IMS is | Empty |
| **EasyIMS DNS** | EasyIMS's DNS server; BIND delegates the IMS domains (private, and public for XCAP) to it. Without it, phones and the PCRF can't resolve IMS names through this core | Empty |
| **xcap data network (Ut)** | Adds and routes `xcap` | On |

**Policy: Rx and N5**:

| Field | What it does | Default |
|---|---|---|
| **P-CSCF Diameter identity (Rx)** | The P-CSCF the PCRF peers with, a host name. 4G cores only (Rx needs the PCRF) | `pcscf.` + the IMS domain |
| **P-CSCF Rx address** | Where the PCRF connects. Empty: resolved through EasyIMS's DNS; Rx stays off without either | Empty |
| **Rx port** | The P-CSCF's Diameter port, 1 to 65535 | 3871 |
| **N5 (5G voice QoS)** | The P-CSCF reaches the PCF through the SCP; the PCF gets the `qosVoNR` profile (5QI 1). 5G cores only | On in 5G cores |
| **Metrics for EasyIMS** | The MME, AMF, SMF, UPF and PCF Prometheus metrics on their service addresses (L3), for EasyIMS's status pages | On |

**BGP to EasyIMS** (switch): the announced pools go to EasyIMS over BGP only, never into OSPF (Open Shortest Path First, the routing inside your network); nothing is accepted from it; NAT never applies toward EasyIMS. The card lists the pools announced.

| Field | What it does |
|---|---|
| **EasyIMS address** | EasyIMS's BGP address, such as `198.51.100.2` |
| **EasyIMS AS** | EasyIMS's AS number, such as `64513`. The form pre-fills a default: use your own numbering |
| **BFD** | Bidirectional forwarding detection: notices a dead neighbour in under a second. On by default |
| **Multihop (hops)** | `0`: EasyIMS is on a subnet this host is connected to. `2` to `255`: EasyIMS is that many routed hops away (eBGP multihop, the session's TTL); it needs an update source. The lab uses `2` |
| **Update source** | The local IPv4 address the session comes from, and the address EasyIMS peers with. A pick list of this host's addresses (including a loopback such as `dummy-bgp` you added on the [Network page](/network)) with free entry. Required with multihop. To create the loopback, add a dummy interface with a /32 address on the Network page and advertise it in OSPF |
| **Local AS** | This core's AS, read-only: set under [Dynamic routing](/docs/network/dynamic-routing) |

**Advanced: SMS, VoWiFi and EasyIMS networks**:

| Field | What it does |
|---|---|
| **SMSC SIP URI** | The HSS's `sms_over_ims`, such as `sip:smsc.ims.mnc001.mcc001.3gppnetwork.org:7090;transport=tcp`. Empty: SMS over IMS not offered. 4G cores (the HSS) |
| **AAA servers (VoWiFi)** | Every AAA server of the ePDG, one row each (up to 4): **Add AAA server**, edit a row, or **Remove** it. The HSS (SWx) and the SMF (S6b) peer with each. Per row: **identity** (its Diameter host name, such as `aaa.epc.mnc001.mcc001.3gppnetwork.org`), **Address** (its IPv4 address) and **Port** (Diameter port, `0` means 3868) |
| **What the ePDG must reach** | Listed on the requirements sheet (Wi-Fi calling) once an ePDG or AAA server is set: the SMF's GTP-C (S2b, UDP 2123), the UPF's GTP-U (S2b-U, UDP 2152; N3 with 5G), the HSS's Diameter (SWx, 3868), the SMF's Diameter (S6b, 3868) and BIND (DNS), each with its address and who the firewall lets in: S2b ports from the ePDG's address only, Diameter from the AAA servers only. In L3, and in L2 with an address per function, every function has its own reachable address. In the older L2 layout they are host-local: the sheet shows "needs action" until you give every function its own address (see [L2 or L3 networking](/docs/getting-started/l2-vs-l3)) |
| **ePDG address (VoWiFi)** | The ePDG's SWu address (IPv4, empty: none). BIND answers `epdg.epc.mnc<MNC>.mcc<MCC>.pub.3gppnetwork.org` (TS 23.003) with it, so phones find the ePDG; it applies while the EasyIMS settings are on. To let phones ask this core's BIND, add their networks under **DNS clients** on [Data networks](/dnn) |
| **EasyIMS networks** | Extra prefixes phones reach without NAT; EasyIMS's addresses above always are |

**What EasyIMS configures on its side** sums up the realm, the PCRF, N5 and BGP values EasyIMS needs.

### TWAG / Hotspot 2.0 section

Trusted Wi-Fi (Hotspot 2.0, Passpoint) reaches the core through a TWAG over S2a. This section is the core's side of it. It sits in the core plan's own `twag` block (not in `ims`, which EasyIMS owns while paired):

- **Serve Trusted Wi-Fi** turns it on. The firewall then lets the TWAG nodes reach the SMF's GTP-C (UDP 2123) and the UPF's GTP-U (UDP 2152), the same addresses the ePDG uses for S2b, and nobody else.
- **TWAG Node Addresses** are the nodes' own addresses (the node loopbacks), one per node.
- **Advanced options** (replace a session across nodes, clean up after a restart, path failure hold, echo interval) render the SMF's `smf.s2a` block with the same four keys as `smf.s2b`. All off by default; with all off there is no `s2a` key in `smf.yaml`, and the `s2b` block never changes.
- **Wi-Fi Data Network** is the APN `wifi` with a pool of its own (proposed: the first free /24 from 10.64.0.0). Its gateway, the pool's `.1`, is the TWAG's virtual gateway on the access points' VLAN: the SMF never hands it out, so the first phone gets `.2`. It is NATed like the internet APN, is never advertised into OSPF and is not announced over BGP (EasyIMS does not need to reach these phones; Wi-Fi calling goes through the ePDG).

A subscriber uses the APN once its profile has a session on `wifi` (add it on the subscriber's page, in a CSV import, or through the link's IMS access call with `wifi` in its `dnns`).

### Review and Deploy sections

The same review and deployment as [Data networks](/docs/packet-core/data-networks#review-and-deploy-sections). An IMS change restarts the SMF when the P-CSCF list changes (every data session drops for a moment) and the PCRF or PCF when Rx or N5 changes.

## Pairing with EasyIMS

<!-- verify: EasyIMS's half of the link (its Packet core page labels below) is not built yet; labels follow the link design -->

### Before you start

- The core is deployed, with the same PLMN as EasyIMS.
- Both appliances' clocks agree (the link checks fail beyond 5 seconds).
- EasyIMS can reach this core's web UI over HTTPS, and in L3 (routed: one /32 per function) the service addresses, or in L2 the IMS-facing address.
- You hold the `link.manage` permission (the **admin** role).

### 1. Make a pairing link (on EasyOpen5GS)

On **IMS & voice** → **Status**, the **EasyIMS link** card reads `not linked`. **Pair with EasyIMS** opens the dialog:

| Choice | What it does | Default |
|---|---|---|
| **What EasyIMS may do** | The grants (scopes) the link token gets, on top of the link API itself (read this core's manifest, send its IMS settings, report status) | See below |
| **What EasyIMS may apply without a person** | **Nothing**, **Hitless changes** or **Hitless and brief changes**: up to this impact class, EasyIMS's sync applies a change on its own; above it a person on EasyIMS must accept it. Disruptive changes always need a person | Hitless and brief |
| **Ask me first** | Every change EasyIMS applies also waits here as "waits for you" until a core administrator approves it. Changes touching this core's management address or transit always wait | Off |
| **Share metrics** | Lets EasyIMS scrape the MME, AMF, SMF, UPF and PCF metrics (open to EasyIMS's addresses only). Off: never shared | On |
| **Valid for (minutes)** | 1 to 60; an unused link stops working after this | 15 |
| **Address EasyIMS reaches this core at** | `host` or `host:port` put in the link. Empty: the address your browser uses; give one EasyIMS can reach | Empty |

The grants:

| Grant | What EasyIMS may do | Default |
|---|---|---|
| **Read subscribers** (`subscribers.read`) | List the subscribers (IMSI, MSISDN, data networks and a digest that changes with each subscriber; never keys) to import them into its HSS, and find the subscriber behind a SIP source address | On |
| **Copy SIM keys** (`subscribers.keys`) | Read K and OPc, at most 100 per call, every read audited on both sides, so its HSS authenticates with the same SIM credentials | Off |
| **Give subscribers IMS access** (`subscribers.ims_access`) | Add the `ims` and `xcap` sessions to subscribers it provisions for voice (`ims` with QCI 5, ARP 1, the allocation and retention priority, and voice bearer templates), at most 500 per call; it never changes existing sessions | On |
| **Restart the MME and AMF** (`core.restart_mobility`) | After changing subscribers' data networks, restart the MME and AMF so phones pick it up. It always asks its own user first; at most one restart every 5 minutes | On |

**Make the pairing link** shows it **once**, with a countdown, **Copy link**, **Revoke this link** and **Done**:

```text
eo5glink://core.example.net?v=1&code=…&pin=sha256:…&exp=2026-12-17T10:15:00Z
```

| Part | What it is |
|---|---|
| **Address** | Where EasyIMS connects (HTTPS, the web UI's port) |
| **Code** | 24 characters, 120 random bits, single use. Stored only as a hash, so the dialog is the only place it appears. Five wrong attempts from anywhere close every open link; attempts are rate-limited per address |
| **Pin** | The SHA-256 fingerprint of this appliance's own certificate authority, the CA that issues and renews the web certificate. EasyIMS checks that the certificate it is shown comes from exactly this CA and names this address before it sends the code, and from then on trusts only this CA for this core, so nobody in between can pose as it |
| **Grants** | The grants chosen |

<!-- verify: an spki- pin (a public-CA web certificate's key fingerprint) is explained by the dialog but not emitted by the core in v1 -->

While the link is open the card reads `waiting for EasyIMS` with the time left, and offers **Revoke pairing link** and **New pairing link**. Pairing needs the appliance's own CA (`409 link.no_appliance_ca` otherwise) and works with one EasyIMS at a time (`409 link.already_linked`).

### 2. Paste it on EasyIMS

On EasyIMS, **Packet core**, choose the core type **EasyOpen5GS (linked)**, paste the link under **Link an EasyOpen5GS core** and choose **Connect**. <!-- verify: EasyIMS labels from the link design -->

EasyIMS then asks this core for its hello (product, version, link API versions, the CA), checks the pin, and pairs with the code and its own IMS manifest. In return it gets:

- the **link token**: held by a service account named `link:<EasyIMS name>` with the `ims-link` role, stored on this core only as a hash, with no expiry. It works only on the link API (`403 link.scope_missing` elsewhere), only for the grants chosen, and only from the address EasyIMS paired from (`401 link.source_not_allowed` from anywhere else). EasyIMS can rotate it; the old token works 10 more minutes;
- this core's **manifest**: its domains, DNS, the Rx and N5 endpoints, the HSS, data networks, BGP, the addresses its traffic comes from, metrics endpoints, a pending restart, its time and its build.

**Nothing changes on either side at pairing.** EasyIMS's settings are stored here as its **intent** (a numbered revision), and the pair dialog says "EasyIMS paired".

### 3. Review and apply

EasyIMS shows the plan for both sides, what changes on EasyOpen5GS and on EasyIMS, with its impact, and applies it when accepted. <!-- verify: EasyIMS review labels (On EasyOpen5GS, On EasyIMS, Apply both) -->

Every change has an **impact class**:

| Impact | What applying it does |
|---|---|
| **no impact** | Nothing restarts; the settings are only recorded |
| **hitless** | Reloads only (BIND, FRR's routes, the firewall): no session or call is affected |
| **brief** | Restarts a policy or service-framework function (PCRF, PCF, SCP, NRF the NF repository function, BSF the binding support function): policy sessions reset, a call may lose its dedicated bearer until the next SIP re-INVITE. No phone detaches |
| **disruptive** | Restarts a function every session depends on (SMF, UPF, SGW the serving gateway, MME, AMF, HSS, UDM the unified data management, UDR the unified data repository, AUSF the authentication server function) or FRR: every data session drops, or attaches fail while it runs. Any P-CSCF change restarts the SMF |

Up to the link's **What EasyIMS may apply without a person** level, EasyIMS's sync applies a change on its own; above it a person on EasyIMS must accept it; a disruptive change always needs a person there. With **Ask me first**, or when the change touches this core's management address or transit, it also waits here for you.

An applied change runs this core's normal deployment job (written files, restarts, checks), becomes a core version in **History** with one-click rollback, and the core draft is rebased on it. It changes only the IMS settings and the data networks they name: the P-CSCF list, the Rx peer, N5, `xcap`, SMS over IMS, the AAA servers, the BGP neighbour **EasyIMS (link)**, the `ims` data network (no NAT, announced, MTU 1380, EasyIMS's DNS), the NAT exemption and firewall sources, and the metrics when shared. Linking announces every pool to EasyIMS.

### 4. Linked

The **EasyIMS link** card then shows:

| Cell | What it shows |
|---|---|
| **EasyIMS** | The paired EasyIMS's name, its version and the link API versions it speaks; **Open EasyIMS** opens its web UI |
| **Last heartbeat** | EasyIMS reports every 60 seconds (± 10) with its status and its checks; "late" when overdue |
| **EasyIMS settings** | The revision of the intent EasyIMS sent, and "applied on this core" when the core runs that revision |
| **Applies on its own** | The policy: **nothing**, **hitless** or **hitless, brief**; whether it asks you first; whether metrics are shared |
| **Grants** | How many, and which. Change them by pairing again |
| **Token works from** | The address (or the first of several) the link token is accepted from |

The badges read the link state and **managed by EasyIMS** (or **managed here** when taken over):

| State | Meaning |
|---|---|
| **not linked** | No EasyIMS manages the IMS settings |
| **waiting for EasyIMS** | A pairing link is open |
| **linked** | EasyIMS reports and its settings are applied |
| **out of step** | One side changed and the other's half isn't applied yet: a change is running, waits for approval or failed |
| **not heard from** | No heartbeat for 3 minutes or more. Nothing is undone: the core keeps the settings in force |
| **taken over locally** | This core's administrator manages the IMS settings; EasyIMS's changes are refused (`link.overridden`) |

**Link checks** lists this core's checks of its side (`this core`) and EasyIMS's checks of its side from its last heartbeat (`EasyIMS`), with the pass, warn and fail counts. **Show all N** / **Show problems only**; **Run now** runs this core's checks again. This core checks: the core is deployed, the link API version, the same PLMN, the clocks (within 0.5 seconds passes, up to 5 warns), the IMS data network, the `xcap` data network, no NAT toward EasyIMS, the HSS's `sms_over_ims`, the PCF's QoS references, the IMS-facing address (L2), BGP to EasyIMS, whether subscriber changes reached the MME and AMF, and whether the core still matches the link.

**Link changes** lists what EasyIMS applied or asked to apply, newest first: **Change** (**Apply EasyIMS's settings**, **Remove the IMS settings (unlink)** or **Restart the MME and AMF**, with its ID), **Impact**, **Status**, **Revision** and **When**, with **Details** or **Review**.

| Status | Meaning |
|---|---|
| **waits for you** | Approve or reject it here; it expires after 24 hours |
| **running** | The deployment job is applying it |
| **applied** | Done, and recorded in History |
| **failed** | The core kept or restored the settings in force; open the job |
| **rolled back** | A failed step or an unconfirmed network change undid it |
| **partial** | Some steps applied; open the job |
| **rejected** | You rejected it; EasyIMS sees that on its next sync |
| **expired** | The core changed since the plan, or nobody approved it within 24 hours; EasyIMS plans again |

### Approving a change

A change that waits for you shows "N changes from EasyIMS wait for you" above the card, with **Review and approve**. The dialog shows why it was held, its impact, **What changes** (each field, before and after), the **Files** (click one for its diff), the **Services** and **Network** steps, and anything **Not applied in this version**. Tick each item under **Acknowledge**, then **Approve and apply** to run the deployment, followed live in the dialog. **Reject** asks first: nothing is applied and the link shows out of step until EasyIMS sends a plan you approve. "Your draft was left untouched" means your own unsaved core draft conflicts with EasyIMS's data networks.

### Link settings, take-over and drift

- **Link settings**: **Applied without a person**, **Ask me first**, **Share metrics** (turning it off changes the metrics addresses on EasyIMS's next plan, which is disruptive) and **Where the link token works from** (one address or CIDR block, address/prefix length, per line; add EasyIMS's second management address if it has one). Takes effect at once; nothing is deployed.
- **Take over locally**: for an emergency on the core. The Settings section unlocks, you edit and deploy the IMS settings yourself, and the link stays paired but paused: EasyIMS's changes get `link.overridden` and it shows the settings as managed on the core. **Give back** (or **Give back to EasyIMS** in the notice) returns them: EasyIMS's next sync sends its settings as a plan, and whatever you changed that differs is replaced when that plan is applied.
- **The core no longer matches the link** appears when a rollback in History or a hand edit changed the IMS settings. EasyIMS sees it on its next heartbeat and offers **Re-apply** (a new plan) or **Accept** (it adopts the core's values). <!-- verify: EasyIMS's Re-apply and Accept -->

### Unpairing

**Unlink** on this core asks how:

| Mode | On this core | On EasyIMS |
|---|---|---|
| **Detach (keep the settings)** (the default) | The IMS settings, the `ims` and `xcap` data networks, BGP, DNS and the firewall stay exactly as they are and voice keeps working; they become ordinary settings you edit on the Settings section. Nothing restarts | EasyIMS stops managing this core; its Rx, N5, BGP and DNS settings stay as they were, now manual |
| **Remove (turn the IMS settings off)** | **Review the removal** shows a plan that removes the P-CSCF list, the Rx peer and BGP neighbour, the IMS DNS delegation, the NAT exemption, SMS over IMS, the AAA servers and metrics sharing. The SMF restarts: every data session drops and VoLTE and VoNR stop. Tick the acknowledgement, then **Remove and unlink**; the job runs in the dialog | EasyIMS offers to remove its own half with its own review |

The link token is revoked (EasyIMS gets `401 link.token_revoked`): at once with Detach, when the removal job finishes with Remove. History keeps every version. EasyIMS can also unpair from its side (**Unlink** on its Packet core page). <!-- verify: EasyIMS's Unlink --> To pair again, make a new pairing link; EasyIMS's settings come back as a plan to review.

## Pairing with EasyDNS

EasyDNS, the DNS appliance, can serve this core's DNS centrally. It pairs with the same kind of one-time pairing link, on its own link beside EasyIMS's: a core has at most one EasyIMS link and one EasyDNS link at a time (a second of the same kind gets `409 link.already_linked`), and each has its own token, status and unlink.

1. **Make the pairing link.** The **EasyDNS link** card on the **DNS** page's **EasyDNS Servers** section reads `not linked`; **Pair with EasyDNS** opens the pairing dialog with EasyDNS chosen (the dialog's **Pair with** switch picks EasyIMS or EasyDNS). There is nothing to choose for EasyDNS: it only reads, so its one grant, **Read the DNS manifest** (`dns.read`), is always given and there is no policy. **Valid for** and **Address EasyDNS reaches this core at** work as for EasyIMS.
2. **Paste it on EasyDNS** (add this core as a source). EasyDNS checks the pin, pairs, and gets a link token held by a service account named `link:dns-<EasyDNS name>` with the `dns-link` role. The token works only from the address EasyDNS paired from, and only for the heartbeat, status, token rotation, unpairing, this core's manifest and the DNS manifest; every EasyIMS operation answers `403 link.scope_missing`. A pairing link made for EasyIMS doesn't pair EasyDNS, nor the other way round (`401 link.code_invalid`).
3. **Linked.** The card shows the EasyDNS name and version, the **Last heartbeat**, the **DNS manifest** revision and ETag, the **Grants**, where the token works from, and the link checks (the core is deployed, the DNS manifest, the clocks agree, and EasyDNS's own checks from its heartbeat). **Link settings** changes only where the token works from.

The DNS manifest (`GET /link/dns`) is what EasyDNS reads: every zone this core's BIND serves, in BIND's order, with its SOA and every record (absolute names, the rule that made it and the plan field behind it), BIND's listen addresses, the recursion clients, the DNS servers each data network hands to UEs, the IMS delegations, the plan facts and the addresses this core asks from. It describes the core in force only: before the first deployment it says `deployed: false` and has no zones. Its revision changes whenever a deployment changes any of it; EasyDNS long-polls it and gets each new revision within seconds. Nothing in it is secret: no keys, TSIG secrets or subscribers. Anyone on this core with **config.read** can read it too.

**The IMS zones on EasyDNS.** EasyIMS publishes the records of the IMS zones it serves to this core over its link (`PUT /link/ims/dns`, schema `easyims.dns/v1`: absolute names; A, AAAA, CNAME, SRV, NAPTR, TXT, MX and PTR; the SOA and NS are EasyDNS's). Only the IMS domain and the ims subdomains of the PLMN zones are taken (`422 link.dns_zone_foreign` for any other zone, this core's own above all). While this core owns EasyDNS the zones go into the DNS manifest (purpose `ims`, rule `ims.zone`) with EasyDNS as their name server, the PLMN zones' ims delegation points at EasyDNS instead of EasyIMS's DNS, and the core manifest's `dns.easydns` says `ims_zones: true` with the name servers. EasyIMS checks the answers through the core (`POST /link/dns/lookup` at ns1 and ns2) and then hands its own DNS over: its BIND becomes a forward-only cache for its host, like this core's. `GET /link/ims/dns` shows what was stored.

**Unlink** on the EasyDNS card revokes EasyDNS's token at once and changes nothing on this core: its BIND keeps serving its zones. EasyDNS can also unpair from its side. Neither touches the EasyIMS link.

## Troubleshooting

| Symptom | Likely cause | What to do |
|---|---|---|
| Phones never register for voice | No P-CSCF handed out; the phone isn't using `ims`; its subscriber lacks the `ims` data network | **P-CSCF handed out**; the checklist; the subscriber's profile |
| Registers, calls fail after ringing | No dedicated bearer: Rx not connected (4G) or N5 unreachable (5G), or the radio has no QCI 1 profile | **Rx requests** failures; **Rx peer (PCRF)**; the radio's QoS profiles |
| EasyIMS can't reach the phones | NAT on toward EasyIMS, or the IMS pool isn't announced | **BGP to EasyIMS** must be `Established`; the `ims` row on [Data networks](/dnn) must read **BGP · up** |
| IMS names don't resolve | No **EasyIMS DNS**, or in L2 no IMS-facing address | Set them, deploy |
| iPhones drop IMS | No `xcap` data network | Turn on **xcap data network (Ut)** |
| `link.code_invalid` on EasyIMS | The code is wrong, expired or used, or five wrong attempts closed it | Make a new pairing link |
| `link.code_invalid` on EasyDNS | As for EasyIMS, or the pairing link was made for EasyIMS | Make a new pairing link with **Pair with** set to EasyDNS |
| `link.source_not_allowed` | EasyIMS calls from an address the token doesn't accept | Add it under **Link settings** |
| `link.plmn_mismatch` | The two appliances use different PLMNs | Align them |
| **not heard from** | EasyIMS is down, or the path between the two is broken | Check EasyIMS and the route; nothing on the core is undone |
| **Clocks agree** fails | More than 5 seconds apart | Fix the time source on both ([Chrony](/config/chrony)) |
| A change keeps waiting | **Ask me first** is on, or it touches the management address or transit | Review it here |

## Best practices

- **Pair rather than copy values by hand**: the link keeps both sides in step and shows drift.
- **Keep Copy SIM keys off** unless EasyIMS must authenticate with the core's SIMs and you can't load them into it another way.
- **Leave disruptive changes to a quiet hour**: a P-CSCF change restarts the SMF.
- **Use Take over locally only for emergencies**, and give the settings back soon.
- **Detach, don't remove,** when you unpair to re-pair or move EasyIMS: voice keeps working.

## See also

- [Subscribers](/docs/packet-core/subscribers): the Data + IMS voice template
- [Data networks](/docs/packet-core/data-networks): the `ims` and `xcap` pools
- [Dynamic routing](/docs/network/dynamic-routing): BGP to EasyIMS
- [Users, roles and tokens](/docs/operations/users-roles-and-tokens): service accounts
- [Configuration and deploy](/docs/operations/configuration-and-deploy)
