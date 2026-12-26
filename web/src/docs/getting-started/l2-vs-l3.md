---
title: L2 or L3 networking
summary: The two ways base stations reach the core, L2 with an address per function on one subnet or L3 with a /32 per function advertised into OSPF, and every field of each.
order: 3
routes: [/core]
tags: [L2, L3, address per function, per-NF, start address, subnet, secondary address, static route, ePDG, VoWiFi, S2b, SWx, S6b, networking mode, S1-MME, S1-U, N2, N3, GTP-U, transit, OSPF, area, router ID, service block, /32, dummy interface, DR, hello, dead, MTU ignore, MD5, UE pool, NAT]
---

The core's RAN-facing interfaces (S1-MME, S1-U, N2, N3) must be reachable by your eNodeBs and gNodeBs. The **Networking** step of [Core settings](/core) offers two ways to do that. Both run the same Open5GS network functions; they differ in which addresses those functions use and how the rest of the network finds them.

## Which one

| | L2 — simple | L3 — routed |
|---|---|---|
| Addresses | **An address per function (recommended):** every function gets its own address in one subnet on one interface of this host, the same addresses L3 would give it, but as plain host addresses (no dummy interfaces). *Older layout:* only the four RAN interfaces use host addresses; everything else stays on loopback (`127.0.0.x`). | Every network function gets its own /32 on its own dummy interface (`dummy-mme`, `dummy-amf`, ...; `dummy-dns` for BIND and `dummy-ntp` for the optional time server), and listens there for everything. |
| Routing | None on this host (no OSPF, no BGP). Your router holds the subnet as a connected network and one static route per UE pool via the UPF's address. | OSPF over a transit link to your router advertises every /32. |
| Needs | A subnet on a LAN or VLAN your router already routes, and a free range of addresses in it. | A router running OSPF, a transit link and a free block of addresses. |
| Good for | A first core, a lab on one LAN, a small site. | Networks that route everything, several cores, separating signalling and user data by address. |

**L3 is the default** for a new core: it is the layout the reference lab uses, and it needs an OSPF router on a transit link. Choose **L2** instead when you have no OSPF router (a first core, a lab on one LAN). Switching either way later is one deploy: the listeners move and the review shows exactly what changes.

## L2 (simple)

New L2 plans give **every function its own address**; plans saved before keep the **older layout** until you switch (the **How the functions are addressed** card). Only the per-function layout lets other hosts reach the SMF, UPF and HSS, which the external **ePDG** (Wi-Fi calling) needs.

### An address per function

- **Interface**: the NIC or VLAN interface that faces the router, the base stations, EasyIMS and the ePDG. It may be the management interface.
- **Subnet**: the network with its prefix length (for example `10.10.51.0/24`). Every address is added to the interface with this prefix. Your router already routes it (it holds the gateway, usually `.1`).
- **First function address**: where the allocation starts. It is never assumed to be `.1`; the router and other hosts use addresses in the subnet. Functions, BIND and the optional NTP address take consecutive free addresses from here, in the same order as L3. The field's help shows how many addresses are used and the range they span.
- The **table** fills itself once the subnet and the start are valid: one address per function plus BIND (`DNS 53`) and, when you add it, the NTP address (`NTP 123`). Edit any address; **Re-assign** hands them out again from the start. Each address must be a host address of the subnet, unique, not inside a UE pool, and not already on another interface.
- S1-MME, S1-U, N2 and N3 follow the functions: the MME's, the SGW-U's, the AMF's and the UPF's addresses. S1-U and N3 differ because the SGW-U and UPF are different functions (see below).

**The NTP address (optional).** Base stations often need a time server they can reach. The plan can carry one more service address, `network.l2.per_nf.ntp_address` (L3: `network.l3.ntp_address`, a /32 on `dummy-ntp` advertised into OSPF like the function /32s). In L2 it is one more address on the same interface, taken as the first free address after the functions' and BIND's. It is checked like BIND's address (IPv4, not a duplicate, not in the transit subnet or a UE pool, not already on a host interface; outside the service block is a warning). An existing plan does not get one on upgrade: add it in the planner (one click) and deploy. The firewall opens UDP 123 (and TCP 4460 for NTS) on that address only, to any source; chrony serves time on it (see [Chrony](/docs/packet-core/components#chrony-the-time-view)). Point the base stations' time-server setting at it.

**On your router:** the subnet is connected; for each UE pool add a static route via the UPF's address (the card lists them, for example `10.45.0.0/24 via 10.10.51.33`). NATed pools leave through this host and need no route back.

**The ePDG** (Wi-Fi calling, set on the IMS & voice page) then reaches each function directly: the SMF's GTP-C (S2b, UDP 2123), the UPF's GTP-U (S2b-U, UDP 2152; on N3 with 5G), the HSS's Diameter (SWx, port 3868), the SMF's Diameter (S6b, port 3868) and BIND (DNS). The firewall opens the S2b ports to the ePDG's address and the Diameter ports to its AAA servers only. Add the ePDG's and AAA servers' addresses on the IMS & voice page; see [IMS and voice](/docs/packet-core/ims-and-voice).

**Saved plans:** a plan saved with the older layout keeps rendering exactly as before. Choosing **An address per function** moves the listeners on the next deploy; the review lists every address and file that changes.

### The older layout

One row per RAN interface the core type needs:

- **S1-MME**: eNodeB ↔ MME signalling, S1AP over SCTP port 36412.
- **S1-U**: eNodeB ↔ SGW-U user data, GTP-U over UDP port 2152.
- **N2**: gNodeB ↔ AMF signalling, NGAP over SCTP port 38412.
- **N3**: gNodeB ↔ UPF user data, GTP-U over UDP port 2152.

For each, pick the **interface** and one of its addresses, or **Add a new address…** with its prefix length. New addresses are added to the interface at deploy (a systemd-networkd drop-in) and removed again if a later deploy no longer needs them.

### S1-U and N3

In 4G + 5G, S1-U and N3 must be **different addresses**. The SGW-U (4G) and the UPF (5G) both receive GTP-U on UDP port 2152, and two programs can't listen on the same address and port. That is why the wizard proposes a second address for N3. S1-MME and N2 may share an address with each other and with either user-plane address: they use different SCTP ports (36412 and 38412).

In this layout an ePDG cannot reach the SMF, UPF or HSS, and the review warns about it: switch to an address per function, or to L3.

## L3 (routed)

### Transit link

- **Transit interface**: the interface cabled to your OSPF router. A dedicated interface is safer than the management one: an OSPF mistake then can't cut off your access to the web interface.
- **Transit address**: this host's address on the link, with prefix length (for example `198.51.100.2/24`). It is also the OSPF **router ID**. The prefix must be /8 to /31 so the router shares the subnet.
- **OSPF area**: the area the link and the /32s join. `0.0.0.0`, the backbone, is the usual choice.

### Network function addresses

- **Service block**: a prefix routed to nothing else yet (for example `203.0.113.96/27`). Each network function gets one /32 from it, in a fixed order starting at the first host. 4G + 5G runs 16 functions and needs at least a /27; 4G alone runs 9 and 5G alone 11.
- The table fills itself as soon as the block is valid. Each row shows the function, the interfaces it answers on (hover a name for what it carries) and its /32. You can edit any address; **Re-assign** hands them out again from the start of the block.
- RAN-facing addresses follow the functions: S1-MME is the MME's /32, S1-U the SGW-U's, N2 the AMF's and N3 the UPF's.

OSPF advertises exactly these /32s and the transit subnet. **The UE pools are never advertised**: they are NATed behind this host, so your router needs no routes back to the phones.

### Advanced: OSPF details

Match these to the router's side of the link:

- **OSPF priority** (default 0): 0 means this host never becomes the designated router (DR) on the link, so your router stays in charge.
- **Hello interval** (default 10 s) and **Dead interval** (default 40 s): how often hellos are sent and how long without one before the neighbour counts as down. Both must equal the router's.
- **Authentication**: none (default) or MD5, which signs every OSPF packet with a shared key of 1 to 16 characters. The router must use the same key.
- **Ignore MTU mismatch** (default off): form the adjacency even if the two ends' MTUs differ. Turn it on only if the neighbour stays stuck in ExStart.

After the deploy, the [Overview](/) shows the OSPF neighbours and their state: **Full** means routes are exchanged.

## Common mistakes

- **The service block is already routed elsewhere.** Your router then has two paths to the same addresses. Use a block reserved for this core.
- **Hello or dead intervals differ from the router's.** The neighbour never reaches Full.
- **Transit on the management interface.** It works, but a routing mistake can take the web interface down with it.

## See also

- [First setup](/docs/getting-started/first-setup)
- [Dynamic routing](/docs/network/dynamic-routing)
- [Interfaces and addresses](/docs/network/interfaces-and-addresses)
