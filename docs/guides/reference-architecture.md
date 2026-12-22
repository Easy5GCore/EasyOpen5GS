# Reference network architecture

The reference lab is the design the repository deploys: three VMs (the EasyOpen5GS core, EasyIMS and
a VoWiFi ePDG) on one routed network. Every service is a /32 on a dummy interface, carried by OSPF to
a router. The UE pools never enter OSPF: the core announces them to EasyIMS alone over eBGP.

This page presents the design as diagrams. An interactive version, with tooltips, is
[reference-architecture.html](../images/reference-architecture.html) (download it and open it in a
browser; GitHub does not render HTML). To build it by hand, follow the [reference lab
guide](reference-lab.md).

Three VMs and 28 routed /32s (26 services and 2 BGP loopbacks). Each product has its own /24 for its
service /32s, handed out from `.30` upwards (`.1` to `.29` stay free for the site).

## L3 · logical: who routes what

![L3 logical: OSPF for every service /32, BGP for the UE pools](../images/architecture-logical.png)

Every VM is an OSPF host on the transit that advertises only its own /32s; the router (a Nexus
in the lab) learns all 28 and reaches the Wi-Fi network, the radios and the internet. The UE
pools never enter OSPF: the core announces them to EasyIMS alone over an eBGP session with BFD between
dedicated loopbacks (`dummy-bgp`: `10.0.51.47` on the core, `10.0.50.36` on EasyIMS), which OSPF
advertises like every other /32. The session is multihop 2, each side's loopback is its update source,
and EasyIMS keeps a static route to the core (via `192.168.253.229`) as a fallback.

| Piece | Value |
|---|---|
| Transit | `192.168.253.0/24`, VLAN 253, OSPF area 0, MTU 9000; the router is `.1` (DR) |
| VMs on the transit | EasyIMS `.220`, core `.229`, ePDG `.223`; OSPF priority 0 |
| Management | `172.16.0.0/24`, every VM's `eth0`; web GUIs on port 8443; never advertised |
| Wi-Fi phones | `172.16.4.0/24`, reaching the ePDG `10.0.52.30` |
| RAN | eNodeB `10.0.2.47` to the MME `10.0.51.30`; gNodeB `10.0.2.48` to the AMF `10.0.51.32` |
| BGP | core AS 65030 (`10.0.51.47`) to EasyIMS AS 65010 (`10.0.50.36`), multihop 2, BFD |
| UE pools | `10.45.0.0/24` internet, `10.46.0.0/24` ims, `10.47.0.0/24` xcap: on `ogstun`, never in OSPF |

## L3 · routed: every service address

![L3 routed: every service is a /32 on a dummy interface, carried by OSPF](../images/architecture-routed.png)

**L2 alternative, logical:** the same addresses, each product's range a flat subnet with the router as .1; UE pools by static route, no OSPF or BGP.

![L2 logical: the same addresses on flat subnets, UE pools by static route on the router](../images/architecture-l2-logical.png)

**L2 alternative, physical:** every service is a plain host address on its product's VLAN.

![L2 physical: every service is a host address on its product's subnet, router .1 on each](../images/architecture-l2-physical.png)

Each VM advertises its service /32s over the transit VLAN, and the router learns all 28. The UE
pools never enter OSPF: the core announces them to EasyIMS alone over BGP between the two purple
loopbacks.

## The virtual machines

![The three virtual machines](../images/architecture-vms.png)

| VM | Product | Role | Service /32s |
|---|---|---|---|
| 125 | EasyIMS (`10.0.50.0/24`) | P-, I- and S-CSCF, HSS, rtpengine media, IMS DNS, SMSC, MMTel/Ut, PSTN gateway | `.30` P-CSCF, `.31` media, `.32` IMS DNS, `.33` XCAP, `.34` Rx and N5, `.35` PSTN media, `.36` BGP loopback |
| 124 | EasyOpen5GS (`10.0.51.0/24`) | MME, SGW-C/U, SMF/PGW-C, native UPF, AMF, PCRF/PCF, HSS, NRF, SCP, AUSF, UDM, UDR, NSSF, BSF, MongoDB, DNS for phones | `.30` MME, `.31` SGW-U, `.32` AMF, `.33` UPF, `.34` PCRF, `.35` SCP, `.36` HSS, `.37` SMF, `.38` SGW-C, `.39` DNS, `.40` to `.46` NRF, AUSF, UDM, UDR, PCF, NSSF, BSF, `.47` BGP loopback |
| 126 | ePDG and AAA (`10.0.52.0/24`) | EasyCore-ePDG and VectorCore's 3GPP AAA in containers (osmo-epdg switchable); transit MTU 3000 | `.30` ePDG, `.31` AAA, `.32` osmo-epdg |

The core's plan can also carry an optional NTP /32 (`dummy-ntp`) for the base stations, advertised like the other service /32s and floating with the active node on a pair.

The core's traffic toward the routed network leaves from the SCP address `10.0.51.35`. The ePDG VM routes
the Wi-Fi network (`172.16.4.0/24`) via the router `.1` with source `10.0.52.30`, because VectorCore
builds each ESP security association on the source address of its route to the phone.
