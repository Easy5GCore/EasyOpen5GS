# Reference network architecture

The reference lab is the design the repository deploys: eight VMs on one routed network: an
active/standby pair each for the EasyOpen5GS core, EasyIMS, the VoWiFi ePDG and EasyDNS (ns1 and ns2). Every service is a /32 on a dummy interface, carried by OSPF to
a router. The UE pools never enter OSPF: the core announces them to EasyIMS alone over eBGP.

This page presents the design as diagrams. An interactive version, with tooltips, is
[reference-architecture.html](../images/reference-architecture.html) (download it and open it in a
browser; GitHub does not render HTML). To build it by hand, follow the [reference lab
guide](reference-lab.md).

Eight VMs and 36 routed /32s (28 services, 4 BGP loopbacks and 4 node loopbacks). The service /32s float to the
active node of each pair; every node also announces its own loopback, and the ha0 WireGuard link between the nodes is not announced. Each product has its own /24 for its
service /32s, handed out from `.30` upwards (`.1` to `.29` stay free for the site).

## L3 · logical: who routes what

![L3 logical: OSPF for every service /32, BGP for the UE pools](../images/architecture-logical.png)

Every VM is an OSPF host on the transit that advertises only its own /32s; the router (a Nexus
in the lab) learns all 36 and reaches the Wi-Fi network, the radios and the internet. The UE
pools never enter OSPF: the core pair announces them to the EasyIMS pair alone over eBGP with BFD, each core
node to each EasyIMS node (four sessions), between dedicated loopbacks (`dummy-bgp`: `10.0.51.47` and
`10.0.53.30` on the core, `10.0.50.36` and `10.0.54.30` on EasyIMS), which OSPF advertises like every other
/32. The sessions are multihop 2 and each side's loopback is its update source. The diagram draws them as one
labelled bundle, "BGP: 4 Sessions, Loopback to Loopback".

| Piece | Value |
|---|---|
| Transit | `192.168.253.0/24`, VLAN 253, OSPF area 0, MTU 9000; the router is `.1` (DR) |
| VMs on the transit | EasyIMS `.220`, core `.229`, ePDG `.223`, node b of each pair (EasyIMS `.221`, core `.222`, ePDG `.219`) and the EasyDNS nodes (`.234`, `.218`); OSPF priority 0 |
| Management | `172.16.0.0/24`, every VM's `eth0`; web GUIs on port 8443; never advertised |
| Wi-Fi phones | `172.16.4.0/24`, reaching the ePDG `10.0.52.30` |
| RAN | eNodeB `10.0.2.47` to the MME `10.0.51.30`; gNodeB `10.0.2.48` to the AMF `10.0.51.32` |
| BGP | core AS 65030 (`10.0.51.47`, `10.0.53.30`) to EasyIMS AS 65010 (`10.0.50.36`, `10.0.54.30`), four sessions, multihop 2, BFD |
| UE pools | `10.45.0.0/24` internet, `10.46.0.0/24` ims, `10.47.0.0/24` xcap: on `ogstun`, never in OSPF |

## L3 · routed: every service address

![L3 routed: every service is a /32 on a dummy interface, carried by OSPF](../images/architecture-routed.png)

**L2 alternative, logical:** the same addresses, each product's range a flat subnet with the router as .1; UE pools by static route, no OSPF or BGP.

![L2 logical: the same addresses on flat subnets, UE pools by static route on the router](../images/architecture-l2-logical.png)

**L2 alternative, physical:** every service is a plain host address on its product's VLAN.

![L2 physical: every service is a host address on its product's subnet, router .1 on each](../images/architecture-l2-physical.png)

Each VM advertises its service /32s over the transit VLAN, and the router learns all 36. The UE
pools never enter OSPF: the core announces them to EasyIMS alone over BGP between the two purple
loopbacks.

## The virtual machines

![The eight virtual machines](../images/architecture-vms.png)

Each product is an active/standby pair. The service /32s float to the active node (node a in the diagrams);
each node keeps its own loopback, and ha0 is the WireGuard link between the two nodes (tunnel-internal, not
announced). Failover never depends on the hypervisor.

| VM | Product | Role | /32s |
|---|---|---|---|
| 125 | EasyIMS node a (`10.0.50.0/24`) | P-, I- and S-CSCF, HSS, rtpengine media, IMS DNS, SMSC, MMTel/Ut, PSTN gateway | floating `.30` P-CSCF, `.31` media, `.32` IMS DNS, `.33` XCAP, `.34` Rx and N5, `.35` PSTN media; `.36` BGP loopback; ha0 `.37` |
| 128 | EasyIMS node b (`10.0.54.0/24`) | standby for node a | `.30` BGP loopback; ha0 `.31` |
| 124 | EasyOpen5GS node a (`10.0.51.0/24`) | MME, SGW-C/U, SMF/PGW-C, native UPF, AMF, PCRF/PCF, HSS, NRF, SCP, AUSF, UDM, UDR, NSSF, BSF, MongoDB | floating `.30` MME, `.31` SGW-U, `.32` AMF, `.33` UPF, `.34` PCRF, `.35` SCP, `.36` HSS, `.37` SMF, `.38` SGW-C, `.39` DNS (adopted by EasyDNS), `.40` to `.46` NRF, AUSF, UDM, UDR, PCF, NSSF, BSF, `.49` NTP; `.47` BGP loopback; ha0 `.48` |
| 127 | EasyOpen5GS node b (`10.0.53.0/24`) | standby for node a | `.30` BGP loopback; ha0 `.31` |
| 126 | ePDG node a (`10.0.52.0/24`) | EasyCore-ePDG and vectorcore-aaa in containers; transit MTU 3000 | floating `.30` ePDG, `.31` AAA; `.34` node loopback; ha0 `.33` |
| 129 | ePDG node b (`10.0.55.0/24`) | standby for node a | `.31` node loopback; ha0 `.30` |
| 131 | EasyDNS node a, ns1 (`10.0.57.0/24`) | BIND 9, authoritative and recursive, always answering; holds the floating /32s while it is the active node | floating `.30` authoritative, `.31` recursive; `.32` node loopback; ha0 `.33` |
| 132 | EasyDNS node b, ns2 (`10.0.58.0/24`) | BIND 9, authoritative and recursive, always answering; takes the floating /32s if node a fails | `.30` node loopback; ha0 `.31` |

Both EasyDNS VMs are 4 vCPU and 6 GB.

## DNS: the EasyDNS pair

EasyDNS replaces the packet core's own BIND as the stack's DNS. Two servers form an active/standby pair, and
both always answer:

| Piece | Value |
|---|---|
| ns1 (node a) | node loopback `10.0.57.32`, ha0 `10.0.57.33` |
| ns2 (node b) | node loopback `10.0.58.30`, ha0 `10.0.58.31` |
| Floating, on the active node | `10.0.57.30` authoritative (also used by nsupdate and zone transfers), `10.0.57.31` recursive |
| Pair link | ha0 WireGuard between the transits, UDP 51844; heartbeat UDP 7843; pairing TCP 8443 |
| Clients | ns1 and ns2: the UEs (through the core's DNN DNS settings), the core's resolvers and the lab |
| Owner | the packet core claims both servers with owner codes and feeds them its records over the link (`GET /link/dns`); the API runs on HTTPS 8443 in both directions |
| Core DNS `10.0.51.39` | adopted by EasyDNS in a handover: the core's BIND is replaced, so the address is no longer a core service (drawn dashed) |

In the L2 diagrams every node sits on its own product subnet like the other hosts, with the router as `.1`
(node a on `10.0.50.0/24`, `10.0.51.0/24`, `10.0.52.0/24` and `10.0.57.0/24`; node b on `10.0.54.0/24`,
`10.0.53.0/24`, `10.0.55.0/24` and `10.0.58.0/24`). There are no loopbacks or BGP in L2, so the standby nodes
show no service addresses.

The core's traffic toward the routed network leaves from the SCP address `10.0.51.35`. The ePDG VM routes
the Wi-Fi network (`172.16.4.0/24`) via the router `.1` with source `10.0.52.30`, because the ePDG
builds each ESP security association on the source address of its route to the phone.
