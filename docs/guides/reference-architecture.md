# Reference network architecture

EasyCore deploys as one HA cluster on one routed network: an active/standby pair each for the
EasyOpen5GS core, EasyIMS, the VoWiFi ePDG and EasyDNS (ns1 and ns2), and EasyManager, which owns them
all: nine hosts, ten with an EasyManager pair. Every service is a /32 on a dummy interface, carried by
OSPF to a router. The UE pools never enter OSPF: the core announces them to EasyIMS and EasyDNS alone
over eBGP. The order to deploy it is in EasyManager's
[deployment workflows](https://github.com/Easy5GCore/EasyManager/blob/main/docs/guides/deployment-workflows.md).

This page shows the design as diagrams. To build it by hand, follow the
[reference lab guide](reference-lab.md).

The same diagram set is published in every EasyCore repository: EasyManager, EasyOpen5GS, EasyIMS,
EasyDNS, EasyCore-ePDG and EasyCore-HA. The two HA images are byte-identical everywhere, and `HASHES.txt` next
to them holds their SHA-256. A generator draws every diagram from one model and checks that no two
lines cross and no text overlaps. See [docs/diagrams](../diagrams/README.md) for how to regenerate
them.

The addresses follow the service plan. Each product has its own /24 for its service /32s, handed out
from `.30` upwards, so `.1` to `.29` stay free for the site. The transit, management and Wi-Fi
networks use documentation ranges (RFC 5737); use your own.

## HA, L3 logical: who routes what

![HA L3 logical: four active/standby pairs, OSPF for every service /32, eBGP for the UE pools](../images/architecture/ha-l3-logical.png)

Every host is an OSPF host on the transit and advertises only its own /32s. The router learns all
of them, and also reaches the Wi-Fi network, the radios and the internet. The service /32s float to
the active node of each pair (Node A in the diagram). Every node also announces its own loopback.
The ha0 WireGuard link between the two nodes of a pair is not announced.

The UE pools never enter OSPF. The core pair announces them over eBGP with BFD to two pairs alone,
EasyIMS and EasyDNS, and accepts nothing back from either. Each core node peers with each node of
the other pair, so each pair has four sessions, drawn as one bundle. The core's sessions run from
its dedicated loopbacks (`dummy-bgp`), `10.10.51.47` and `10.10.53.30`. EasyIMS peers from its own,
`10.10.50.36` and `10.10.54.30`, and EasyDNS from its node loopbacks, ns1 and ns2 (see the address
table below). OSPF advertises these like every other /32. The sessions are multihop 2, and
each side's loopback is its update source.

| Piece | Value |
|---|---|
| Transit | `192.0.2.0/24`, OSPF area 0, MTU 9000 (the ePDG uses 3000); the router is `.1` (DR) |
| Hosts on the transit | core `.11` and `.12`, EasyIMS `.21` and `.22`, ePDG `.31` and `.32`, EasyDNS `.41` and `.42`; OSPF priority 0 |
| Management | `198.51.100.0/24`, every host's management NIC with the same host numbers; web GUIs and APIs on HTTPS 8443; never advertised |
| Wi-Fi phones | `203.0.113.0/24`, reaching the ePDG `10.10.52.30` over IKEv2 and ESP (UDP 500 and 4500) |
| RAN | eNodeB to the MME `10.10.51.30` (S1-MME) and the SGW-U `10.10.51.31` (S1-U); gNodeB to the AMF `10.10.51.32` (N2) and the UPF `10.10.51.33` (N3) |
| BGP | the core loopbacks (`10.10.51.47`, `10.10.53.30`) to the EasyIMS loopbacks (`10.10.50.36`, `10.10.54.30`) and to the EasyDNS node loopbacks (ns1, ns2): four sessions each, multihop 2, BFD, UE pools only, nothing accepted back |
| UE pools | `10.45.0.0/24` internet, `10.46.0.0/24` ims, `10.47.0.0/24` xcap: on `ogstun`, never in OSPF |
| Policy | EasyIMS reaches the PCRF `10.10.51.34` (Rx) and the SCP `10.10.51.35` (N5) |
| ePDG to the core | S2b to the SMF and UPF, SWx and S6b to the HSS and SMF |
| SIP trunk | the carrier reaches the EasyIMS PSTN gateway on port 5080, media `10.10.50.35` |

### Inside each pair

All four pairs use the same HA controller (EasyCore-HA):

- **ha0** is a WireGuard link between the two transit addresses, on UDP 51844 (the ePDG pair uses
  UDP 51852). It carries the heartbeat, the replication and the file sync.
- **The heartbeat** runs on UDP 7843 over two paths: inside ha0, and between the management
  addresses.
- **Replication** depends on the product. The core uses MariaDB (GTID) and MongoDB (`rs0`). EasyIMS
  uses MariaDB and file sync (TCP 7845). The ePDG uses file sync only. EasyDNS uses MariaDB, which
  holds the zone data.
- **No hypervisor fencing.** A node promotes only when the OSPF link-state database shows no other
  routed holder of the floating /32s. An active node that is isolated for 30 seconds, outranked or
  unhealthy gives the service up by itself.

## HA, L3 physical: hosts, NICs and switches

![HA L3 physical: nine hosts, each with a management NIC and a transit NIC](../images/architecture/ha-l3-physical.png)

Every host has two NICs. The management NIC carries the web GUI, the API and the second heartbeat
path. The transit NIC carries OSPF, every service /32 and ha0. The transit switch trunks the
transit VLAN to the router.

| Host | Product | Role | Recommended size |
|---|---|---|---|
| `EASYOPEN5GS-00101`, `EASYOPEN5GS-00101-B` | EasyOpen5GS | MME, SGW-C/U, SMF/PGW-C, native UPF, AMF, PCRF/PCF, HSS, NRF, SCP, AUSF, UDM, UDR, NSSF, BSF, NTP, MongoDB | 16 vCPU, 16 GB RAM |
| `EASYIMS-00101`, `EASYIMS-00101-B` | EasyIMS | Kamailio P-, I- and S-CSCF, pyHSS, rtpengine, IMS DNS, SMSC, MMTel/Ut, Asterisk PSTN gateway | 8 vCPU, 16 GB RAM |
| `EPDG-00101`, `EPDG-00101-B` | ePDG and AAA | EasyCore-ePDG with vectorcore-aaa, from the EasyCore-ePDG deploy kit; transit MTU 3000 | 8 vCPU, 16 GB RAM |
| `EASYDNS-00101`, `EASYDNS-00101-B` | EasyDNS | BIND 9, authoritative and recursive, ns1 and ns2 | 4 vCPU, 6 GB RAM |
| `EASYMANAGER-00101` (and `EASYMANAGER-00101-B` for a pair) | EasyManager | The manager: owns every pair, the single console; never in the data path | 4 vCPU, 4 GB RAM |

## Every service address

| Node | /32s |
|---|---|
| Core Node A (`10.10.51.0/24`) | floating `.30` MME, `.31` SGW-U, `.32` AMF, `.33` UPF, `.34` PCRF, `.35` SCP, `.36` HSS, `.37` SMF, `.38` SGW-C, `.39` DNS (adopted by EasyDNS), `.40` to `.46` NRF, AUSF, UDM, UDR, PCF, NSSF and BSF, `.49` NTP; `.47` BGP loopback; ha0 `.48` |
| Core Node B (`10.10.53.0/24`) | `.30` BGP loopback; ha0 `.31` |
| EasyIMS Node A (`10.10.50.0/24`) | floating `.30` P-CSCF, `.31` media, `.32` IMS DNS, `.33` XCAP, `.34` Rx and N5, `.35` PSTN media; `.36` BGP loopback; ha0 `.37` |
| EasyIMS Node B (`10.10.54.0/24`) | `.30` BGP loopback; ha0 `.31` |
| ePDG Node A (`10.10.52.0/24`) | floating `.30` ePDG, `.31` AAA; `.34` node loopback; ha0 `.33` |
| ePDG Node B (`10.10.55.0/24`) | `.31` node loopback; ha0 `.30` |
| EasyDNS Node A, ns1 (`10.10.57.0/24`) | floating `.30` authoritative, `.31` recursive; `.32` node loopback (ns1, also its BGP end); ha0 `.33` |
| EasyDNS Node B, ns2 (`10.10.58.0/24`) | `.30` node loopback (ns2, also its BGP end); ha0 `.31` |
| EasyManager (`10.10.59.0/24`) | floating `.30` web GUI and API; node loopbacks `.31` (Node A) and `.32` (Node B); ha0 `169.254.59.1` and `.2` |

The core's traffic toward the routed network leaves from the SCP address `10.10.51.35`. The ePDG host
routes the Wi-Fi network via the router with source `10.10.52.30`, because the ePDG builds each ESP
security association on the source address of its route to the phone.

## DNS: the EasyDNS pair

EasyDNS replaces the packet core's own BIND as the stack's DNS. Two servers form an active/standby
pair, and both always answer:

| Piece | Value |
|---|---|
| ns1 (Node A) | node loopback `10.10.57.32`, ha0 `10.10.57.33` |
| ns2 (Node B) | node loopback `10.10.58.30`, ha0 `10.10.58.31` |
| Floating, on the active node | `10.10.57.30` authoritative (also used by nsupdate and zone transfers), `10.10.57.31` recursive |
| Pair link | ha0 WireGuard between the transits, UDP 51844; heartbeat UDP 7843; pairing TCP 8443 |
| Clients | ns1 and ns2: the UEs (through the core's DNN DNS settings) and the core's resolvers |
| Owner | without EasyManager, the packet core claims both servers with owner codes; with EasyManager, the core hands them over and stays as EasyManager's delegate. Either way the core feeds them its records over the link (`GET /link/dns`); the API runs on HTTPS 8443 in both directions |
| Core DNS `10.10.51.39` | adopted by EasyDNS in a handover: the core's BIND is replaced, so the address is no longer a core service (drawn dashed) |

## EasyManager

EasyManager sits below the lower transit run in the logical diagram. It reads the cluster through the core and owns
every pair by API over the management network (HTTPS 8443): the core and EasyIMS with their owner codes, EasyDNS by a
transfer from the core, and each ePDG node through the kit's management API. Its own service /32 is announced over
OSPF like any other host's. It is never in the data path: the pairs serve traffic and fail over while it is down. A
second node makes it an active/standby pair. See [EasyManager](https://github.com/Easy5GCore/EasyManager).

A single host per product, all L3 and owned by EasyManager, is the single-node managed cluster: its diagrams are in
the [EasyManager repository](https://github.com/Easy5GCore/EasyManager#architecture).

## Standalone: one EasyOpen5GS host

A single core host works as well, in L3 or in L2. In the standalone diagrams the core is the host in
focus. The rest of the stack sits in the same places as in the HA diagrams and is drawn as external
boxes. Each of those can be a pair or a single host.

**L3, logical.** This is the same routed design with one host: every network function is a /32 on a
dummy interface, announced over OSPF, and the UE pools go to EasyIMS over eBGP.

![EasyOpen5GS standalone L3 logical](../images/architecture/standalone-l3-logical.png)

**L3, physical.** A management NIC and a transit NIC.

![EasyOpen5GS standalone L3 physical](../images/architecture/standalone-l3-physical.png)

**L2, logical.** Every network function is a plain host address on one subnet and one interface,
with no dummy interfaces, no OSPF and no BGP. The router holds the subnet as connected and is its
gateway `.1`. It reaches the UE pools by static routes via the UPF address. This is the "address per
function" layout, the default for new plans. Only this layout lets the ePDG reach the SMF, the UPF
and the HSS directly.

![EasyOpen5GS standalone L2 logical](../images/architecture/standalone-l2-logical.png)

**L2, physical.** A management NIC and a service NIC on the shared subnet.

![EasyOpen5GS standalone L2 physical](../images/architecture/standalone-l2-physical.png)

An HA pair is always L3: the pair refuses an L2 plan. The EasyIMS and EasyDNS repositories carry
their own standalone L3 and L2 sets. EasyCore-ePDG carries only L3, because the ePDG host network is
routed.
