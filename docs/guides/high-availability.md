# High availability

> **Being built.** The pieces described here land in stages: the API's standby mode and the
> High availability page come first; the controller, the replication and the pairing wizard
> follow. A host without a node identity is a single node and behaves exactly as before.

EasyOpen5GS can run as a pair of two hosts: one **active**, one **standby**. The active node runs
the core and holds its service addresses; the standby keeps a copy of the configuration and the
data and keeps its services stopped. If the active node fails, or you switch over on purpose, the
standby takes over.

## Concepts

| Term | Meaning |
|---|---|
| Active | Holds the core's service addresses, runs every network function, takes writes. |
| Standby | Holds the replicated configuration and data, no service addresses, services stopped, database read-only. |
| Promoting / demoting | The seconds in which a node takes or gives up the active role. |
| Fault | A node that cannot serve; it never promotes until it is healthy again. |
| Term | A counter raised by every promotion; the higher term wins if two nodes ever disagree. |
| Maintenance | A mode in which the controller makes no automatic failover decisions (used while upgrading a pair). |
| Fencing | Stopping the peer's VM through the hypervisor before a hard failover, so two nodes can never both be active. |

Each node keeps its own management address, certificate and web UI. There is no shared management
address: sign in on the active node. The standby shows a **standby page** that names its role,
links to the active node and shows the pair's status read-only. API clients can ask any node
`GET /api/v1/ha/role` (no sign-in) to find the active one.

## The High availability page

On a node that is part of a pair, **System > High availability** shows both nodes side by side:
role and term, whether OSPF has a Full adjacency, health and the units that are failing, the
heartbeat on each path with its age, the replication position and how far apart the two copies
are, the peer VM's state as the hypervisor reports it, maintenance mode, and the last role change
with its reason. On a single node the tab is not shown.

| Control | Does | Needs |
|---|---|---|
| Switch over | Moves the core to the other node once its data is current. Every UE re-attaches; the standby takes over in about 15 seconds. | `ha.write` |
| Maintenance on / off | Stops automatic failover decisions while you work on the pair. | `ha.write` |
| Test fencing | Checks that this node can read the peer VM's state and may stop it. Nothing is stopped. | `ha.write` |

`ha.read` (viewer and up) shows the page; `ha.write` is admin only. Every action is written to the
audit log (`ha.switchover`, `ha.maintenance`, `ha.fence_test`) and appears in the System page's
History.

## What survives a failover

- **Configuration, subscribers, users, roles, settings and the audit log** are replicated, so the
  new active node has them as of the last replicated change.
- **Phones lose their data sessions and calls.** The new active node starts with no sessions; every
  UE re-attaches (and, with EasyIMS, re-registers) once the service addresses reappear. Plan a
  planned switchover for a quiet moment.
- **The web UI** of the new active node is at its own address: sign in there.
- Anything held only in memory (live counters, the recent Overview samples of the old node) is
  not carried over.

## How the API behaves on the standby

The standby's database is a read-only replica, so its API runs in a reduced **standby mode**: it
runs no migrations and seeds nothing, opens no database connection and starts no background job.
It serves only the web UI's standby page, `GET /healthz`, `GET /api/v1/ha/role` and the read-only
`GET /api/v1/ha/status`; the last two need no sign-in because nothing in them is secret (roles,
terms, health, heartbeat ages, replication positions, the peer's management address). Every other
API path answers 503 with the code `ha.standby`. When the node becomes active the API restarts
itself in normal mode, and the other way round.

## Permissions

| Permission | Roles |
|---|---|
| `ha.read` | viewer, operator, admin, automation-readonly |
| `ha.write` | admin |

## Pairing

Adding a standby node from the GUI (a fresh install, a one-time code, a clone through backup and
restore, keys for the pair link and the replication) is **being built**. This guide will describe
it when it ships.
