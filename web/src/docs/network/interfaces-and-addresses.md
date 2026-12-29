---
title: Interfaces and addresses
summary: How EasyOpen5GS manages the host's interfaces (physical, VLAN, bond, bridge, dummy), addresses, gateways and per-link DNS, and how it takes over an existing server.
order: 1
routes: [/network]
tags: [interface, ethernet, VLAN, bond, LACP, 802.3ad, bridge, dummy, MTU, DHCP, IPv6, SLAAC, gateway, netplan, systemd-networkd, takeover, DNS, search domain]
---

The **Network** page manages the host's own networking: its interfaces, the addresses on them, default gateways, routes, per-link DNS and the firewall. Every change goes through the same review, apply and confirm-or-revert flow, so a mistake can't strand the appliance (see [Changes and rollback](/docs/network/changes-and-rollback)).

## Concepts

A 4G/5G core host usually faces several networks with very different trust levels:

- the **management** network, where administrators reach the web UI and SSH;
- the **RAN** network, where eNodeBs reach the MME (S1-MME) and SGW-U (S1-U), and gNodeBs reach the AMF (N2) and UPF (N3);
- the **data network** (SGi/N6), where the UPF sends the UEs' traffic, often toward the internet;
- in L3 mode, a **transit** link to the routers that exchange routes with the host over OSPF.

They can share one interface in a lab, but in production they should be separate interfaces or VLANs, so the firewall and routing can tell them apart.

The [Core setup](/core) wizard decides which addresses the NFs use. In **L2** mode you give the S1-MME, S1-U, N2 and N3 addresses, and they must be addresses on the host's interfaces, set here. In **L3** mode each NF gets a `/32` on a loopback interface that FRR advertises over OSPF (see [Dynamic routing](/docs/network/dynamic-routing)).
<!-- verify: the core setup wizard is still being built; check how L2 addresses and L3 /32s are picked and where the /32s live -->

Linux offers several kinds of interface to build that:

| Kind | What it is | Typical use |
|---|---|---|
| **Ethernet** | A physical port | Each network on its own port, or the parent of VLANs |
| **VLAN** | An 802.1Q tagged sub-interface of a parent | Several networks over one cable to a switch trunk port |
| **Bond** | Several ports acting as one (LACP or active-backup) | Link redundancy and capacity |
| **Bridge** | A software switch joining ports | Rare on a core host; for VMs or containers |
| **Dummy** | A virtual interface with no link, always up | A stable service address that doesn't depend on any one port, typically advertised by a routing protocol |

## How EasyOpen5GS does it

EasyOpen5GS keeps the desired network in its database and writes it as **systemd-networkd** files (`/etc/systemd/network/05-easyopen5gs-*`), which sort before netplan's own files. It reads the live state (links, addresses, routes, counters) straight from the kernel. Some rules it follows:

- Interface matches are by exact name, never wildcards. An ethernet interface can be pinned to its card's permanent MAC address, so its name survives hardware changes.
- `lo`, Docker networks (`docker*`, `br-*`, `veth*`) and libvirt bridges (`virbr*`) are never managed.
- networkd is told not to remove routes and policy rules that belong to other software.
- Removed virtual interfaces (VLANs, bonds, bridges, dummies) are deleted explicitly, because networkd won't delete them by itself.

### Taking over an existing server

On a fresh install the host's network was set up by netplan (and perhaps cloud-init). The Network page then shows **EasyOpen5GS doesn't manage this host's network yet**, with the settings it read from netplan or from the running interfaces. Review them and apply: EasyOpen5GS writes equivalent networkd files, moves the netplan files aside, and stops cloud-init from changing the network. This first change uses the full confirm-or-revert flow, so if anything was lost in the translation you simply don't confirm, and the old configuration comes back.

## The Interfaces section

The table lists every link with its kind, state, addresses and live traffic rates. Physical ports EasyOpen5GS doesn't configure appear under **Other network ports**; choose to manage one to give it addresses or use it in a bond, bridge or VLAN. Edits are collected and applied together when you choose **Review and apply**.

### Common settings

| Setting | What it does | Notes |
|---|---|---|
| **Name** | The interface name | A letter, then up to 14 letters, digits, `.`, `_` or `-` (15 characters at most, a kernel limit) |
| **Description** | Free text | |
| **MTU** | The link MTU | Empty keeps the default. 576 to 9216. A VLAN's MTU can't exceed its parent's |
| **State** | Whether EasyOpen5GS brings the interface up | |
| **Keep this name for MAC** | Ethernet only: pins the name to the card's permanent MAC address | Use it on hosts whose NIC naming may change |

### VLAN, bond and bridge settings

| Setting | Applies to | What it does |
|---|---|---|
| **Parent interface** | VLAN | The ethernet, bond or bridge carrying the tagged traffic |
| **VLAN ID** | VLAN | 1 to 4094; unique per parent |
| **Ports** | Bond, bridge | The member interfaces. Bond members must be ethernet interfaces, and a port can be in only one bond or bridge. Addresses and VLANs belong on the bond or bridge, not on its members |
| **Mode** | Bond | `balance-rr`, `active-backup`, `balance-xor`, `broadcast`, `802.3ad` (LACP), `balance-tlb`, `balance-alb` |
| **Link monitor interval (ms)** | Bond | How often member links are checked |
| **LACP rate** | Bond, 802.3ad only | How fast LACP partners exchange messages |
| **Transmit hash policy** | Bond | How traffic is spread over members |
| **Primary port** | Bond | The preferred member in active-backup mode |
| **Spanning tree (STP)** | Bridge | Turns on STP for the bridge |

### Addresses

| Setting | What it does | Notes |
|---|---|---|
| **DHCPv4**, **DHCPv6** | Get addresses from DHCP | Fine for management; avoid for NF addresses (see below) |
| **IPv6 autoconfiguration (RA)** | Accept router advertisements (SLAAC) | |
| **Static addresses** | One per line, with prefix length, such as `192.0.2.10/24` or `2001:db8::10/64` | Several per interface are fine. Not a network or broadcast address, not loopback, and each address on one interface only |
| **IPv4 default gateway**, **IPv6 default gateway** | The default route for the family | Must be inside one of the interface's subnets. One default per family |
| **DNS servers** | Name servers learned for this link | One per line |
| **Search domains** | Search domains for this link | One per line. Prefix with `~` (`~example.org`) to route that domain's lookups to this link's servers without adding it to the search list |

Upstream name servers per interface are shown on the **DNS** section.

## Best practices

- **Separate the networks.** Put management, RAN, data-network and transit traffic on separate interfaces or VLANs. It makes the firewall precise and keeps a flood on one network from starving another.
- **Never expose management to the data network.** The interface that faces the internet for the UEs' traffic must not carry the web UI or SSH. Restrict management to its own network with the firewall's management sources.
- **Use static addresses for the NFs.** The S1-MME, S1-U, N2 and N3 addresses end up in the NF configuration and in every eNodeB and gNodeB. A DHCP address that changes breaks all of them.
- **Use a bond for the RAN link** if the switch supports LACP. A failed port then doesn't take down every cell.
- **Match MTUs end to end.** GTP-U adds overhead to every user-plane packet. If the path between the RAN and the host has a smaller MTU, large packets fragment or are lost. Keep the default 1500 unless the whole path supports jumbo frames, and size the UEs' MTU for the tunnel overhead.
- **Pin names to MACs** on hosts where NICs may be replaced or reordered.

## Common mistakes

| Mistake | Effect |
|---|---|
| Removing the address you are connected to | The review warns that your browser will lose the page. Confirm from the new address in time, or the change is reverted |
| A default gateway outside the interface's subnets | Saving is refused. Use a static route with **Gateway is on-link** if you really need it |
| An address on a bond member | Refused: addresses belong on the bond |
| Removing an address a service listens on | The review warns that the service will stop working until its address is changed |
| Another firewall tool (ufw, firewalld) active | The review warns: packets must pass both rule sets. Disable the other tool |

## See also

- [Firewall](/docs/network/firewall)
- [Changes and rollback](/docs/network/changes-and-rollback)
- [Routing](/docs/network/routing)
- [Dynamic routing](/docs/network/dynamic-routing): advertising the NFs' `/32`s over OSPF
