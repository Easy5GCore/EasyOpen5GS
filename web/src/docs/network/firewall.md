---
title: Firewall
summary: EasyOpen5GS's nftables firewall, its appliance and scoped modes, the management, UE and core address sets, generated service rules and custom rules.
order: 3
routes: [/network]
tags: [firewall, nftables, nft, appliance mode, scoped mode, management sources, UE pools, core peers, RAN, allow-list, exposure, SSH, ping, drop log, ufw, firewalld]
---

EasyOpen5GS generates the host firewall from what it runs. Every service it exposes gets an allow rule limited to the kind of peer that should reach it, and in the default mode everything else is dropped. You decide who belongs to each kind of peer.

## Concepts

A 4G/5G core has several audiences with different trust. eNodeBs and gNodeBs should reach the RAN-facing ports (S1-MME and N2 over SCTP, S1-U and N3 over GTP-U) but nothing else. Administrators should reach the web UI and SSH. And the interfaces between the NFs (SBI, PFCP, Diameter, MongoDB) should be reachable by nobody outside the host.

The firewall expresses this with **address sets**, one per audience, and **service rules** that say "this port, from this set". When a service moves, the rules follow automatically.

## How EasyOpen5GS does it

- **Its own table.** The rules live in an nftables table of their own, `inet easyopen5gs`, loaded by `easyopen5gs-firewall.service` from `/etc/easyopen5gs/firewall.nft`. EasyOpen5GS never flushes the whole ruleset, so other software's nftables tables keep working.
- **Priority.** The input chain runs just before the standard filter priority. A drop in it is final. An accept is not final across tables, so other tables still apply their own rules.
- **Base rules**, always: established and related traffic, loopback, invalid packets dropped, the ICMP and ICMPv6 messages IPv4 and IPv6 need to work (including IPv6 neighbour discovery), and DHCP client replies.
- **Service rules**, generated from the addresses and ports EasyOpen5GS's services listen on (the web UI, and the deployed core's RAN-facing listeners) and shown read-only on the Firewall tab with their service, protocol, ports, address and allowed sources. When the core plan has an NTP address, the rules include UDP 123 (NTP) and TCP 4460 (NTS key establishment, used once the Chrony page sets an NTS server certificate) on that address only, to any source (base stations are wherever the RAN is; chrony's `allow` and `deny` decide who is answered). Loopback-only services get no rule; loopback traffic is always allowed and can't come from outside.
<!-- verify: only the web UI's rule is generated so far; the core's listeners (S1-MME SCTP 36412, N2 SCTP 38412, GTP-U UDP 2152) come with the core provisioner -->
- **Applied like any network change.** Firewall edits go through the same review, apply and confirm-or-revert flow, so a rule that blocks your own browser is undone automatically (see [Changes and rollback](/docs/network/changes-and-rollback)). When a core deployment moves an NF to a new address, EasyOpen5GS refreshes the generated rules at once (`network.firewall_refresh`), keeping your management and SSH rules as confirmed.
<!-- verify: the refresh on core deployment comes with the core provisioner -->

![Network zones and firewall sets](img/network-zones.svg "Each kind of peer reaches only its own services, through its address set")

## Firewall settings

Network page, **Firewall** section.

### Mode

| Mode | What it does | When to use it |
|---|---|---|
| **Appliance** (default) | Everything is dropped unless a rule allows it | A dedicated core host. Recommended |
| **Scoped** | Only EasyOpen5GS's own ports are restricted to their sources; other ports are left as they are | A host that also runs other services you firewall some other way |
| **Off** | EasyOpen5GS loads no rules | Only behind a separate firewall that does the same job |

The card shows whether the ruleset is loaded. If ufw or firewalld is active, a warning says so: packets must pass both rule sets, so disable the other tool.

### General

| Setting | What it does | Default |
|---|---|---|
| **SSH port** | The SSH port allowed from the management sources | `22`. `0` blocks SSH |
| **Answer ping** | Answers ICMP echo, rate-limited to 20 per second | On |
| **Log dropped packets** | Logs dropped packets (5 per second at most) with the prefix `easyopen5gs-drop:`. Appliance mode only | Off |

Dropped-packet logs appear in the central logs under the **Firewall** function. See [Logs](/docs/operations/logs).

### Address sets

| Set | Who it is | Used for | Empty means |
|---|---|---|---|
| **Management sources** (`@mgmt`) | Administrators' networks, such as `192.0.2.0/24` | Web UI and SSH | Anywhere |
| **UE pools** (`@ue`) | The UEs' address pools, such as `10.45.0.0/16` | Services the UEs reach on the host (such as the [speed test](/docs/packet-core/speed-test) and the [iperf3 server](/docs/packet-core/iperf)), and custom rules | Anywhere. The deployed core's UE pools are added automatically |
| **Core peers** (`@core`) | Other packet-core hosts that talk to the NFs | Services limited to core peers, and custom rules | Anywhere. Peers known from the core setup are added automatically |
<!-- verify: the automatic core peers come with the core provisioner (UI label: "Added from Core setup") -->

Under **UE pools**, **Use the UE pool routes** copies the pools you route to the packet core (see [Routing](/docs/network/routing)) into the set.

Entries are addresses or CIDRs, IPv4 or IPv6.

### Custom rules

Checked after the service rules, in the order listed.

| Setting | What it does |
|---|---|
| **Action** | Accept or drop |
| **Protocol** | TCP, UDP, TCP and UDP, SCTP, ICMP, or any |
| **Ports** | Such as `161`, `8000-8100`, `80,443`; empty for all |
| **Incoming interface** | Limit the rule to one interface; empty for any |
| **From** | Addresses or CIDRs, or `@mgmt`, `@ue`, `@core`; empty for anywhere |
| **Description** | Shown in the ruleset as the rule's comment |

### Exposure and ruleset

- **Exposure** lists every TCP, UDP and SCTP port a program on the host listens on (S1-MME, NGAP and Diameter over SCTP included), by the program's full name, the service it belongs to, and whether it is reachable under the rules in force. Check it after every change.
- **Ruleset in force** shows the nftables ruleset as loaded.

## Best practices

- **Use appliance mode** on a dedicated host.
- **Always fill in Management sources.** Empty means the web UI and SSH are open to anyone who can route to the host. Never let the RAN, the data network or the UE pools reach management.
- **Fill in UE pools and Core peers.** An empty set means anywhere: any host that can route to the address reaches the services that use it. Use **Use the UE pool routes** to keep the UE pools in step.
- **Keep the RAN-facing addresses off the internet.** The S1-MME, N2, S1-U and N3 addresses belong on the RAN network; check **Exposure** to see who can reach them.
- **Avoid broad custom accepts.** A custom rule that accepts a port from anywhere bypasses the sets. Scope it with **From** and **Incoming interface**.
- **Turn on Log dropped packets** while you bring up a new peer, then off again.
- **Don't run ufw or firewalld alongside.** Two rule sets make failures hard to diagnose.

## Common mistakes

| Mistake | Effect |
|---|---|
| Management sources that don't include your own address | The review warns that the firewall will block the page; without a confirm the change is reverted |
| Changing the SSH port to 0 without another way in | SSH is blocked. The web UI still works from the management sources |
| UE pools set, but missing a new DNN/APN pool | UEs on the new pool can't reach the services limited to `@ue` |
| A custom accept from anywhere | The port is open to every network that can route to the host; scope it with **From** |

## See also

- [Changes and rollback](/docs/network/changes-and-rollback)
- [Routing](/docs/network/routing): the UE pool routes
- [Dynamic routing](/docs/network/dynamic-routing): the OSPF, BGP and BFD rules
- [Security best practices](/docs/operations/security-best-practices)
