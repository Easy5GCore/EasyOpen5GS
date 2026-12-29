---
title: Data networks
summary: The data networks (DNNs in 5G, APNs in 4G) phones ask for: their UE address pools, gateway, DNS, MTU, the return path by NAT or BGP, the P-CSCF for IMS, the live sessions on each, and how a change is reviewed and deployed.
order: 3
routes: [/dnn]
tags: [Core DNS, DNS clients, DNS records, BIND, Wi-Fi, recursion, data network, DNN, APN, UE pool, IP pool, ogstun, gateway, DNS, MTU, NAT, masquerade, BGP, announce, return path, P-CSCF, ims, xcap, Ut, PDN connection, PDU session, SMF, UPF, SGi, N6, PCO, sessions, draft, review, deploy]
---

The **Data networks** page lists the data networks this core offers, the sessions on each now, and edits them. Edits go to the core draft, the same one [Core settings](/core) edits: nothing is live until you review and deploy it.

## Concepts

- **Data network**: what a phone asks for to get an address and reach a network: the internet, an enterprise LAN, the IMS. 4G names it with an **APN** (access point name), 5G with a **DNN** (data network name); the same string serves both, such as `internet` or `ims`. The phone's APN setting must match one of the names here, and the subscriber's profile must list it (see [Subscribers](/docs/packet-core/subscribers)).
- **Session**: a phone's connection to one data network, with one address: a **PDN connection** (packet data network, 4G) or a **PDU session** (protocol data unit, 5G). A phone can hold several, one per data network.
- **SMF and UPF**: the **SMF** (session management function, also the 4G **PGW-C**, packet gateway control plane) sets sessions up and hands out the addresses; the **UPF** (user plane function, also the 4G **PGW-U**) carries the packets between the radio tunnels and the data network over **SGi** (4G) or **N6** (5G).
- **UE pool**: the addresses phones (**UE**, user equipment) get on a data network, as an IPv4 prefix such as `10.45.0.0/16`. In Open5GS the pool lives on the UPF's `ogstun` interface, where the core holds the pool's **gateway** address and answers for the phones.
- **Return path**: replies to a phone must come back to this host. Either **NAT** (network address translation, here masquerade): traffic leaves with this host's address, so the far end never sees the phone's own address. Or the pool is **routed**: the routers next to the core send the pool to it, learnt over **BGP** (Border Gateway Protocol) or by a static route, and the phones keep their own addresses end to end.
- **DNS servers** and the **MTU** (maximum transmission unit, the largest packet) are handed to the phone at session setup: in the **PCO** (protocol configuration options) in 4G, in the NAS session messages (non-access stratum) in 5G. The MTU must leave room for the GTP-U tunnel headers (GPRS tunnelling protocol, user plane, from GPRS, the general packet radio service: about 40 to 50 bytes of outer IP, UDP and GTP) on the radio side.
- **P-CSCF** (proxy call session control function): the SIP (Session Initiation Protocol) entry point of an IMS (IP Multimedia Subsystem, the voice core, such as EasyIMS). On the IMS data network the SMF tells phones its address so they can register for voice.

## How EasyOpen5GS does it

- **One plan, one draft.** The data networks are part of the core plan. This page and step **Data networks** of Core settings edit the same draft; **Review & deploy** renders the Open5GS files from it and deploys them as one job with undo (see [Configuration and deploy](/docs/operations/configuration-and-deploy)).
- **What a deployment changes.** `smf.yaml` (the pools, DNS, MTU, P-CSCF), `upf.yaml` (the pools), the `ogstun` network files (the gateway addresses) and the UE NAT rules. Only functions whose files changed restart: the SMF and the UPF (every session on the core drops and the phones reconnect), and the network and NAT services reload. The MME (Mobility Management Entity, 4G) and AMF (Access and Mobility Management Function, 5G) don't restart.
- **What Open5GS shares between data networks.** Its SMF has one MTU, one DNS list and one P-CSCF list for every data network. EasyOpen5GS gives the SMF the **smallest MTU** of all data networks and **all the DNS servers combined**; the review warns when they differ.
- **IPv4 pools.** A pool is an IPv4 prefix from /8 to /30. This build has no IPv6 pools.
- **NAT.** Every pool with NAT on is masqueraded behind the **NAT interface**'s address, toward the internet only: traffic to EasyIMS is never NATed.
- **BGP announcements.** A pool marked **Announce over BGP** is announced to the core's BGP neighbours (EasyIMS, a provider edge) and never into OSPF (Open Shortest Path First, the routing inside your network), because the routers next to the core may reuse those prefixes. Turning on the EasyIMS settings makes the `ims` and `xcap` pools routed (NAT off, announced); linking EasyIMS announces every pool to it. See [Dynamic routing](/docs/network/dynamic-routing).
- **Live figures.** The sessions per data network come from the SMF's info API (`/pdu-info`), read every 5 seconds.

### Permissions

| Action | Permission |
|---|---|
| See the page and the live sessions | `config.read` |
| Edit, save the draft, review and deploy | `config.write` |

## Using the page

### Title row and bottom bar

- **History** (top right): every deployed core version, with a diff and one-click rollback. It is the core's history, shared with Core settings and [IMS and voice](/docs/packet-core/ims-and-voice).
- A notice lists the saved draft's problems; each links to the section or step that fixes it.
- The bottom bar shows `deployed` or `not deployed`, `read-only` without `config.write`, and `unsaved changes`. **Discard** drops the edits not yet saved; **Save draft** keeps them in the draft without deploying; **Review & deploy** saves and opens **Review**.

### Data networks section

**Data networks in force**: the data networks the deployed core runs (not your draft). "The draft differs from what runs" shows when they differ, and each changed row has `changed in draft`.

| Column | What it shows |
|---|---|
| **Name** | The DNN/APN. **IMS**: IMS signalling (SIP and voice to EasyIMS); new subscriber sessions on it default to QCI/5QI 5 (IMS signalling class), ARP 1 (allocation and retention priority, highest), and the SMF hands out the P-CSCF. **Ut / XCAP**: the `xcap` data network for **Ut**, the interface phones use to change call settings (forwarding, barring) on EasyIMS's **XCAP** server (XML configuration access protocol); iPhones open it next to `ims` |
| **UE pool** | The prefix, and the gateway address |
| **Sessions now** | PDN connections and PDU sessions on it, with the 4G and 5G split, and a bar of the pool addresses in use (network, gateway and broadcast excluded) |
| **Return path** | **NAT**; **BGP · up** (announced, a neighbour established), **BGP · down** (announced, no neighbour up) or **BGP · no neighbour** (marked, but the core has none); or **routed · static route needed** (neither: replies arrive only if the routers have a static route to the pool through this host) |
| **DNS** | The DNS servers, and the P-CSCF addresses on the IMS data network (wide screens only) |
| **MTU** | The MTU. When it isn't the smallest, the value used is shown with this one struck through |

### Settings section

One card per data network (headed `voice over IMS` for `ims`), with **Remove** (the only `internet` can't be removed):

| Field | What it does | Default for a new one |
|---|---|---|
| **Name** | What phones request. Letters, digits, `-` and `.`; unique. `internet` is required | |
| **UE address pool** | The pool, as a prefix; the hint says how many phones fit. It must not overlap another pool or an address on a host interface | The first free `10.N.0.0/16` from `10.45.0.0/16` |
| **Gateway** | The core's address in the pool, on `ogstun`; follows the pool while it is the first address | The first address |
| **DNS servers** | Handed to phones, comma-separated; at least one IPv4 address | `8.8.8.8, 1.1.1.1` |
| **MTU** | 576 to 9000 | The first data network's (1400 at setup); 1380 for `ims` |
| **NAT to the internet** | Masquerade the pool behind the NAT interface | On (off for `ims` and `xcap`) |
| **Announce over BGP** | Announce the pool to the BGP neighbours | Off (on for `ims` and `xcap`) |
| **P-CSCF addresses** | `ims` only: the IMS core's SIP entry point, IPv4, comma-separated. While the EasyIMS settings are on, theirs apply instead | Empty |

- **Add data network** adds a card with the defaults above.
- **Add IMS data network** adds `ims` (disabled when there is one): its own pool, not NATed, announced, MTU 1380. Saving the EasyIMS settings on [IMS & voice](/ims) adds it too, and `xcap` when Ut is on.
- **Internet access** → **NAT interface**: where NATed traffic leaves the host. **Default route** follows the interface holding the default route; or pick one.

### Core DNS card

Under **Internet access**: what BIND (the core's DNS server) answers for phones and other networks, beyond the core's own 3GPP names. BIND answers on one address: its own /32 in L3 mode (`network.l3.dns_address`), the IMS-facing address in L2 mode while the EasyIMS settings are on. Without clients, BIND answers this host and EasyIMS only.

| Field | What it does | Default |
|---|---|---|
| **DNS clients** | IPv4 networks (CIDR, such as `198.51.100.0/24`) or single addresses that may ask BIND on its address and have it resolve any name (it recurses for them). Use it for a Wi-Fi network that hands out only this core's DNS address, or a management network. `0.0.0.0/0` is accepted with a warning: it makes an open resolver. The UE pool of every data network whose **DNS servers** include BIND's address is added automatically; the hint lists them | Empty |
| **Local DNS records** | Rows of **name** and **address**: a fully qualified name (labels of `a-z`, `0-9` and `-`, at most 63 characters each and 253 in all, at least one dot; saved in lower case without a trailing dot) and the IPv4 address BIND answers with. A name inside one of the core's zones joins that zone; any other name (a carrier's Wi-Fi calling name, for example) gets a small zone of its own. A name may not repeat or be one of the core's own names. **Add record** adds a row, the bin button removes it | Empty |

With clients (typed or automatic), the firewall opens UDP and TCP 53 on BIND's address to every source, because networks and access points change address; BIND's own access list (`acl "clients"`, in `allow-query` and `allow-recursion`) decides who is answered. In L2 mode without an IMS-facing address there is no address to answer on, and clients are refused.

### Review and Deploy sections

**Review** saves the draft and shows what deploying would do: problems that stop it, warnings, the **Network** changes on this host, the **Listeners**, the **Files** (new, changed, unchanged; click one to compare it with the host) and the **Services** and what happens to each. Network changes that could cut you off must be acknowledged first. **Deploy** asks for confirmation and follows the job; if a step fails, the previous files and addresses are put back. See [First setup](/docs/getting-started/first-setup#step-4-review).

## Troubleshooting

| Symptom | Likely cause | What to do |
|---|---|---|
| A phone attaches but gets no address on a data network | The name isn't here, or the subscriber's profile and the phone's APN setting use another spelling | Compare the three |
| Phones get addresses, no internet | NAT off and no route back; the NAT interface isn't the one with the default route | Turn NAT on, or announce the pool; check **NAT interface** |
| **BGP · down** | The BGP session to EasyIMS or the provider edge isn't established | [Dynamic routing](/docs/network/dynamic-routing) and [Health](/health) |
| **routed · static route needed** | Neither NAT nor an announcement | Add the static route on the next router, or turn one of them on |
| Large pages stall, small ones work | MTU too big for the path | Lower the MTU (all data networks get the smallest) |
| Phones don't register for voice | No P-CSCF on `ims`, or NAT on toward EasyIMS | [IMS and voice](/docs/packet-core/ims-and-voice) checklist |
| A new pool is blocked by the host firewall | The firewall's **UE pools** set doesn't list it | Add it on [Network](/network) → Firewall, or use **Use the UE pool routes** |
| Phones keep their old data networks | The MME/AMF cached the subscriber profile | **Restart MME and AMF** on the subscriber's page |
| The pool bar is full | The pool is too small | A larger prefix; the SMF hands out no address when the pool is empty |

## Best practices

- **Keep `internet` NATed and `ims` routed.** EasyIMS must see the phones' own addresses; the internet must not.
- **Size pools generously**: a /16 costs nothing and avoids renumbering.
- **Never put UE pools into OSPF**: announce them over BGP to EasyIMS or the provider edge only.
- **Rename with care.** A data network's name is in every subscriber that uses it: add the new one, move the subscribers, then remove the old one.
- **Deploy in a quiet hour.** A pool, DNS, MTU or P-CSCF change restarts the SMF and UPF, and every session drops for a moment.

## See also

- [Subscribers](/docs/packet-core/subscribers): which data networks each SIM may use
- [IMS and voice](/docs/packet-core/ims-and-voice)
- [Routing](/docs/network/routing) and [Dynamic routing](/docs/network/dynamic-routing)
- [Firewall](/docs/network/firewall): the UE pools set
- [Configuration and deploy](/docs/operations/configuration-and-deploy)
