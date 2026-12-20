---
title: High availability
summary: An active/standby pair of EasyOpen5GS nodes, how each node decides from its own OSPF database so two nodes never serve the same addresses (no fencing), what the High availability page shows, switching over, maintenance mode and the alerts.
order: 7.8
routes: [/system]
tags: [ha, high availability, pair, active, standby, failover, switchover, split brain, fencing, ospf, upstream router, floating cost, term, data term, maintenance, watchdog, softdog, egress guard, nftables, alerts]
---

A pair is two EasyOpen5GS hosts: the **active** node runs the core and holds its service
addresses (the floating /32s of the network functions); the **standby** keeps the replicated
configuration and data, with its services stopped. If the active node fails, or you switch over,
the standby takes over and every UE re-attaches. A pair needs a routed (L3) installation.

## Concepts

| Term | Meaning |
|---|---|
| Active, standby | The node that serves; the node that waits with a copy of the data. |
| Promoting, demoting, fault | Taking the role; giving it up; a node that cannot serve and never promotes until it is healthy again. |
| Term | Raised by every promotion. |
| Floating cost | The OSPF cost the active node announces the service addresses with: `60000 − term`, so the newest active node always has the lowest cost. |
| Upstream router | The router both nodes attach to on the transit network (`upstream_rid` in `/etc/easyopen5gs/node.yaml`), ideally the transit network's DR. |
| Attached | The node's own OSPF database has a path from its router-LSA to the upstream router. |
| Exclusive | Attached, and no other router announces a service address. |
| Data term | The newest term whose data the node holds in full. |
| Maintenance | No automatic failover while you work on the pair; a planned switchover still works. |

## How split brain is prevented

There is no fencing: no node powers the other one off. The upstream router is the referee, since
it forwards a service address to one node only, the one announcing it at the lowest cost.

1. Each node reads its own OSPF database every second and walks it from its router-LSA (through
   the DR's network-LSA, both directions, and over point-to-point links). A failed or stale reading
   is *unknown*, and nothing is decided from it.
2. A node takes over only while it is **exclusive**. While it still sees the old active node
   routed with the addresses, it waits, however long the heartbeats have been silent.
3. The trigger (the peer released, was lost on both heartbeat paths, or has not been a routed
   holder for 30 s; or no node is active after a start), eligibility and exclusivity must hold
   together for 6 s, and a fresh reading must still show exclusivity just before the addresses
   come up.
4. If two nodes ever announce the addresses at once, the router already prefers the newest term,
   and the older one stops at once.
5. A node that is not active cannot send from a service address: an nftables egress guard
   (`inet easyopen5gs-ha-guard`) drops such packets. Only the HA controller writes it; the
   firewall never touches it.
6. An active node not attached for 30 s (while the peer is attached) stops its services and
   removes the addresses. A node that is not active but still holds or announces an address does
   the same.
7. Every action has a deadline (promotion 90 s, release 45 s, kill 10 s; a kill past it reboots the
   host), and a watchdog (systemd, 10 s, and the kernel softdog, 45 s) restarts a hung controller
   or reboots the host.

## The High availability page

**System > High availability** shows both nodes: role, term and floating cost, data term, the
OSPF reading (attached, DR, who holds the addresses, exclusive), whether the standby can take over
and why not, the action in progress, health, the watchdog, heartbeats, replication, maintenance
mode, the last change and the alerts. <!-- verify: page rows once the UI is on a pair -->

| Control | Does | Needs |
|---|---|---|
| Switch over | The active node releases (MME and AMF last); the standby takes over once it is eligible and exclusive. Every UE re-attaches. Allowed in maintenance mode. | `ha.write` |
| Maintenance on / off | Freezes automatic failover. | `ha.write` |

An **isolated** active node (not attached to the upstream router) refuses API writes, like a
standby, until it is attached again.

## Alerts

| Alert | What to do |
|---|---|
| A router outside the pair announces a service address | Remove the address on that router: no node takes over while it is there. |
| Isolated | Check the active node's transit link and OSPF adjacency. |
| Own cost | The `ip ospf cost` lines of the service-address interfaces in `frr.conf` belong to the controller (the one exception to "hand edits win"); it puts `60000 − term` back and logs it. |
| Pair degraded, waiting for the routers | The standby cannot take over: see why on the page. |
| DR is not the upstream router | Give the other routers on the transit network OSPF priority 0. |
| Identity differs | The nodes' pair settings differ (`node.yaml`). |
| Watchdog, reboot-loop guard | See `journalctl -u easyopen5gs-ha`. |

## Best practices

- Keep OSPF BFD off on the nodes' transit link until you have measured your hosts' stalls; then
  set `transit_bfd: true` in both nodes' `node.yaml`.
- Upgrade a pair one node at a time with maintenance mode on; unattended-upgrades never touches
  FRR, Docker, MariaDB, MongoDB or the network functions on a pair node.
- Use `easyopen5gs-agent ha promote --force` and `ha release --force` (root on the node) only in
  the exceptional case; both are logged, and `--override-routing` needs the typed confirmation
  `override routing`.

## See also

- [Backup and restore](/docs/operations/backup-and-restore)
- [Dynamic routing](/docs/network/dynamic-routing)
- [Health](/docs/operations/health)
