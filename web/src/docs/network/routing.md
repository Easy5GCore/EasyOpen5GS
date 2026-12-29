---
title: Routing
summary: Routing the UEs' traffic and the RAN, UE pool routes, static routes, the live routing table, and where dynamic routing fits.
order: 5
routes: [/network]
tags: [routing, UE pool, static route, default route, metric, on-link, routing table, route source, floating route, RAN, data network]
---

The core must be able to reach the RAN and the data network, and the UEs' traffic must find its way back. This page covers that, the UE pool routes, ordinary static routes and the live routing table; [Dynamic routing](/docs/network/dynamic-routing) covers OSPF and BGP.

![Routing: the RAN, the UE pools, and OSPF or BGP neighbours](img/network-routing.svg "Static routing on top; dynamic routing over a transit link below")

## Concepts

### UE pools live on the UPF

When a UE attaches (LTE) or opens a PDU session (5G), the SMF gives it an address from a **UE pool** for that APN or DNN, such as `10.45.0.0/16`. The UPF tunnels the UE's packets over GTP-U from the eNodeB or gNodeB and sends them on to the data network. On EasyOpen5GS the UPF runs on this host, so the replies must come back **to this host**.

Each data network's pool, with its NAT and BGP choices, is set in the core plan ([Data networks](/dnn)). Unless the UEs' traffic is translated (NAT) on the way out, replies need a way back to the host: a pool marked for BGP is announced to the core's BGP neighbours (EasyIMS), never into OSPF; for any other destination, set a route to the pool via the host on your routers. Without one, UEs attach but get no data: their packets leave, and the replies are lost. Pools declared for packet cores on other hosts are never announced: the host is not a transit router.

### The RAN path

eNodeBs and gNodeBs must reach the S1-MME, N2, S1-U and N3 addresses, and the host must have a route back to the RAN's subnets. If they share a subnet, that is automatic; otherwise add a static route, or learn one with dynamic routing. Without it, S1 Setup or NG Setup never completes.

### Static and dynamic routing

Static routes are simple and predictable, and enough for most installations: one RAN network, one data network, one gateway. Dynamic routing lets the host learn routes from your routers and announce the NFs' addresses, with failover across two links. In **L3** mode the core setup relies on it: each NF's `/32` is advertised over OSPF.
<!-- verify: the core setup wizard (L2/L3 mode) is still being built -->

## How EasyOpen5GS does it

Routes are part of the host network model, written as systemd-networkd files and applied through the [confirm-or-rollback transaction](/docs/network/changes-and-rollback). The **Routes** section on the Network page has four cards.

### This core's UE pools

Read-only: each data network's pool from the core plan in force, with its gateway on `ogstun` (the UPF's tunnel interface) and how replies reach the phones: **NAT** toward the internet, **BGP** (announced to the core's BGP neighbours, EasyIMS), both, or neither (then your routers need a route to the pool via this host). They are edited in [Data networks](/dnn) and need no route on this host. The Dynamic routing section lists them too.

### UE pools on other packet cores

Routes a UE pool to the packet core host that owns it, for a pool whose UPF is on another host; this core's own pools are on the card above. Declared pools also fill the firewall's **UE pools** set in one click, and are what the dynamic-routing choices that name the UE pools refer to.

| Setting | What it does |
|---|---|
| **UE pool** | The pool in CIDR form, such as `10.45.0.0/16`: the session subnet of the SMF and UPF that own it |
| **Packet core host** | The address of the host (UPF or PGW) that owns the pool, reachable from this host |
| **Interface** | Shown when no interface is on that host's subnet: pick the one to send through, and the route is marked on-link |
| **Route source** | **Static** (the default), **Learned (OSPF/BGP)**, or **Learned, static fallback** (a learned route wins; this static route, at distance 250, is used while none is learned). The learned choices need [dynamic routing](/docs/network/dynamic-routing) |
| **Description** | Free text |

The card shows each pool's **live next hop** and whether it is static or learned right now (see [Firewall](/docs/network/firewall) for the UE pools set).

### Static routes

"Routes EasyOpen5GS configures. Default gateways are set on each interface."

| Setting | What it does | Notes |
|---|---|---|
| **Destination** | The network, in CIDR form, such as `192.168.50.0/24` | UE pools have their own card. `0.0.0.0/0` or `::/0` is a default route |
| **Gateway** | The next hop | Empty for a directly connected route |
| **Interface** | The interface to send through | |
| **Metric** | Preference among routes to the same destination | Lower wins; empty for the default |
| **Routing table** | The table the route goes in | Empty for the main table. Other tables need policy rules |
| **Gateway is on-link** | The gateway is reachable without a matching subnet | For point-to-point and provider setups |

There can be at most one default route per address family per table.

### Routing table (live)

What the kernel is using now, from every source: connected subnets, static routes, DHCP and router advertisements, and routing protocols. Use it to check that a route you added is in place and has the next hop you expect.

## Dynamic routing: OSPF and BGP

EasyOpen5GS can also learn routes (a default route, the RAN's subnets, remote UE pools) over OSPF or BGP, and announce the NFs' addresses, with FRR. It stays a host: it never forwards traffic for others, never re-announces what it learns, and an always-on guard rejects any learned route toward the management network, the host's subnets or its own prefixes. Static routes stay primary unless you choose otherwise. Set it up on the **Dynamic routing** section; [Dynamic routing](/docs/network/dynamic-routing) explains every setting.

A UE pool on another host can be reached in one of three ways: a static route via its packet core (the default); a route learned over OSPF or BGP where your routers already carry the pools; or a direct BGP session in which that core announces only its pools to EasyOpen5GS while OSPF keeps rejecting them (see [BGP from the packet core for the UE pools only](/docs/network/dynamic-routing#bgp-from-the-packet-core-for-the-ue-pools-only)). For the learned ways, set the pool's **Route source**; with **Learned, static fallback** the static route is used while nothing is learned.

## Best practices

- **Route every UE pool back to the host** on the data network's routers, for every APN and DNN, unless the traffic is NATed.
- **Make the RAN path work both ways.** Check that the eNodeBs and gNodeBs reach the NF addresses and that the host routes back to their subnets.
- **Prefer explicit routes** to the RAN subnets over relying on the default gateway; they are easier to read and to debug.
- **Use metrics, not duplicate routes**, when you have a primary and a backup path.
- **For dynamic routing, use authentication** (HMAC-SHA-256 for OSPF, a password for BGP) and a maximum-prefix limit, and keep the management link separate from the transit link.
- **Check the live routing table** after every change, and attach a test UE.

## Common mistakes

| Symptom | Cause |
|---|---|
| UEs attach but get no data | The data network's routers have no route back to the UE pool, or the route points to the wrong host |
| An eNodeB or gNodeB never completes S1 Setup or NG Setup | No route from the host back to the RAN subnet, or a route via the wrong interface |
| Works for one APN/DNN, not another | Only one pool is routed back |
| A gateway "not in any of its subnets" | Use **Gateway is on-link**, or add the right address to the interface |
| (Dynamic) a neighbor stays down | See [Dynamic routing: common mistakes](/docs/network/dynamic-routing#common-mistakes) |

## See also

- [Interfaces and addresses](/docs/network/interfaces-and-addresses)
- [Firewall](/docs/network/firewall): the UE pools set
- [Changes and rollback](/docs/network/changes-and-rollback)
- [Dynamic routing](/docs/network/dynamic-routing): OSPF, BGP and BFD with FRR
- [Core setup](/core): L2 or L3 networking for the NFs
