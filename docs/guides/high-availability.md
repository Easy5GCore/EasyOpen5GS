# High availability

> A host without a node identity is a single node and behaves exactly as before. A pair needs a
> routed (L3) installation: the nodes decide from their OSPF database. No hypervisor takes part:
> there is no fencing through a hypervisor API, only the routers' view and the nodes' own
> watchdogs.

EasyOpen5GS can run as a pair of two hosts: one **active**, one **standby**. The active node runs
the core and holds its service addresses; the standby keeps a copy of the configuration and the
data and keeps its services stopped. If the active node fails, or you switch over on purpose, the
standby takes over.

## The EasyCore cluster

EasyCore is built to run as one cluster of pairs on the same routed network: the EasyOpen5GS core,
EasyIMS and the ePDG ([EasyCore-ePDG](https://github.com/Easy5GCore/EasyCore-ePDG) with its AAA), each an active/standby pair, each deciding
from the same OSPF view. The ePDG pair is run by `easycore-ha` from
[EasyCore-HA](https://github.com/Easy5GCore/EasyCore-HA) (`packaging/epdg`), the library both appliances use
for their own pairs: the ePDG and its AAA run only on the active node, on floating addresses. A Wi-Fi gateway
([EasyAGW](https://github.com/Easy5GCore/EasyAGW), trusted Wi-Fi over S2a) joins the cluster the same way when the
stack has one: `easycore-ha` built for EasyAGW (`packaging/agw`), active/standby, the active node holding the floating
RADIUS address the access points use. A single host of any of them still works.

### Switching any pair from any product

Every product's HA page draws the same cluster diagram, and each node card of a pair offers **Make Active**: from
EasyOpen5GS, EasyIMS or EasyDNS, any pair can be switched so that the chosen node becomes active
(`POST /api/v1/ha/cluster/switchover` with `{"pair": "core"|"ims"|"epdg"|"dns"|"agw", "node": "a"|"b"}`, `ha.write`).
The request names the node to make active, never "the other one": the pair's active node checks that it is its
standby, heard, eligible and caught up, and refuses with the reason otherwise. The node already active answers 200
with `accepted: false` and `already active`; every refusal is a problem with the code `ha.cluster_switchover`.
`GET /api/v1/ha/cluster` says per pair whether this host can switch it now (`switch.available`, and
`switch.reason` when not, for example `Single Node: Nothing To Switch` or `ePDG Switchover Key Not Set`).

The core owns the cluster, so every path goes through it:

| Pair | How the core switches it | Credential |
|---|---|---|
| core | its own HA controller (the control socket) | none: local |
| dns | EasyDNS's `POST /ha/cluster/switchover` on the active EasyDNS node | the owner token the core got when it adopted EasyDNS (pinned TLS). Once EasyManager owns EasyDNS the core is its delegate and still switches it (EasyDNS's delegate scope holds the switchover only) |
| ims | the active EasyIMS node posts its pair state every 3 s over the link (`POST /link/pair-state`, link token, pinned TLS); the answer carries the switchover, once; EasyIMS runs it with its own checks and posts the result (`POST /link/switchover-result`) as soon as its HA controller has accepted it, that is when the release starts, not when the peer has promoted. The core answers then, and waits up to 10 s for the node to pick the command up and 30 s in all. | the existing link: nothing new |
| epdg | a signed `POST /ha/switchover` on the ePDG's public role port (TCP 7846), HMAC-SHA256 with a time (60 s window) and a nonce; the answer is signed back | the ePDG pair's switchover key, which both ePDG nodes derive from their pair key; give it to the core once (below) |
| agw | the same signed call on the Wi-Fi gateway's role port (TCP 7846) | the Wi-Fi gateway pair's own switchover key (not the ePDG's), given to the core once (below) |

EasyIMS switches its own pair itself and sends every other pair to the core; EasyDNS sends every pair to the core
(the core owns its pair). Both use their link to the core (`POST /link/cluster-switchover`, link token, pinned TLS,
a nonce and a time within 2 minutes), after checking their user's `ha.write`. A standby node of any product serves
no signed-in API: its diagram shows every pair as `Standby Node: Use The Active Node`. Every hop writes its audit
log: `ha.cluster_switchover` (pair, node, the user, the product and host it started on, the hop, the result) on the
core, EasyIMS and EasyDNS; a `remote-switchover` line in the ePDG controller's audit file.

With EasyManager, Make Active on any pair also works from EasyManager (`POST /api/v1/cluster/switchover` there): the
core and EasyIMS through this core, an ePDG node EasyManager owns through that node's own management API. See
EasyManager's [Control](https://github.com/Easy5GCore/EasyManager/blob/main/docs/guides/control.md).

The core reads the ePDG and Wi-Fi gateway pairs from their nodes' public role (`GET http://<node>:7846/ha/role`):
tell it the nodes' management addresses once (`PUT /api/v1/ha/cluster/epdg` and `PUT /api/v1/ha/cluster/agw` with
`{"nodes": ["<node a>", "<node b>"]}`, or the HA page's Settings tab; EasyManager sets them when it owns the pairs). The
Wi-Fi gateway is listed in `GET /api/v1/ha/cluster` after the four other pairs only when the stack has one (its nodes
are set, or the core plan serves trusted Wi-Fi), with its service when its active node reports it (`agw`: sessions,
sessions per access mode, STa to the AAA, S2a to the core).

The switchover key, once per pair (as root on either node of the pair; no API returns it yet):

```
easycore-ha switchover-key
# Switchover Key: <64 hex characters>
# Key ID: <16 hex characters>
curl -X PUT https://<core>/api/v1/ha/cluster/epdg/switchover-key -H 'Content-Type: application/json' \
     -d '{"key": "<64 hex characters>"}'    # signed in as an admin; .../cluster/agw/switchover-key for a Wi-Fi gateway
```

The core keeps it in its secret store (replicated to its standby) and shows only its key ID
(`GET /api/v1/ha/cluster/epdg`, `GET /api/v1/ha/cluster/agw`); the pair's role shows the same `switchover.key_id`
when the key is the pair's. `DELETE` on the same path forgets it. The key opens the switchover and nothing else; the
pair key cannot be recovered from it, and a new pair key makes a new switchover key.

## Concepts

| Term | Meaning |
|---|---|
| Active | Holds the core's service addresses, runs every network function, takes writes. |
| Standby | Holds the replicated configuration and data, no service addresses, services stopped, database read-only. |
| Promoting / demoting | The seconds in which a node takes or gives up the active role. |
| Fault | A node that cannot serve; it never promotes until it is healthy again. |
| Term | A counter raised by every promotion; the higher term wins if two nodes ever disagree. |
| Floating cost | The OSPF cost the active node announces its service addresses with: `60000 − term`. A newer term means a lower cost, so the upstream router always prefers the newest active node. |
| Upstream router | The router both nodes attach to on the transit network (its router ID is `upstream_rid` in each node's `node.yaml`). Ideally the transit network's OSPF DR. |
| Attached | This node's own OSPF database shows a path from its router-LSA to the upstream router. |
| Exclusive | Attached, and no other router (neither the peer nor any router outside the pair) announces a service address. A node takes over only while it is exclusive. |
| Data term | The newest term whose data this node holds in full. A node whose data term is older than the newest term that served cannot take over on its own. |
| Maintenance | A mode in which the controller makes no automatic failover decisions (used while upgrading a pair). A planned switchover still works. |

Each node keeps its own management address, certificate and web UI. There is no shared management
address: sign in on the active node. The standby shows a **standby page** that names its role,
links to the active node and shows the pair's status read-only. API clients can ask any node
`GET /api/v1/ha/role` (no sign-in) to find the active one.

## The High availability page

**High availability** is in the sidebar's System group on every node (it needs `ha.read`). A node
that is not active never shows the app: it serves the [standby page](#how-the-api-behaves-on-the-standby)
with the same status, read-only. The old address `/system?tab=ha` leads to the page.
`easyopen5gs-agent ha status` prints the status on the command line. The page has five tabs and,
at the top right, **History**: the audit log's HA actions, filtered by area.

On a single node the page shows Overview (what a pair is and two buttons: make a pair from this
node, or join a pair as standby), Pairing and History.

### Overview

Refreshed every two seconds; readable down to a phone's width.

| Part | Shows |
|---|---|
| The pair at a glance | The upstream router (with the DR when it is another router), node a and node b with their role and whether each is attached, and the service addresses with an arrow to the node that announces them. The lines to the router are dashed red for a node that is not attached; the arrow is red when no node, both nodes or a router outside the pair announces them. |
| Nodes | Both nodes side by side. This node: term and floating cost, data term, health and the failing checks, the watchdog, maintenance mode (with its reason), the action in progress (kind, reason, deadline) and the longest stall. The peer, from its last heartbeat: term, data term, health, attached in its own view, whether its pair settings match, its management address. |
| Can the standby take over? | Yes, or No with every reason: not heard on either path, not standby, not healthy, not attached, pair settings differ, data behind, not eligible, maintenance on. On a standby: its own eligibility. |
| Routing (OSPF) | Attached, the upstream router, the DR, who announces the service addresses and at what cost (this node's and the peer's), exclusive, and any router outside the pair that announces one. |
| Heartbeats | The age of the last valid heartbeat on the pair link and on management (fine within 3 s, late within 10 s), and whether they pass authentication. |
| Replication | Each node's MariaDB position and MongoDB optime, how far apart they are, whether the standby is caught up, and the newest served term. |
| Last role change | From, to, when and why. |

Each active alert is shown above, with what it means and what to do (see [Alerts](#alerts)).

### Settings

| Field | Meaning | Changed |
|---|---|---|
| Pair identity: hostname, management, transit, loopback (router ID), pair link address, WireGuard public key of each node | The two nodes' `node.yaml`. | Read-only once paired: a change would change the pair's identity and neither node would take over from the other. Dissolve and pair again to change them. |
| Upstream router | The OSPF router ID of the router both nodes attach to; this node's value and the peer's, from its heartbeats, with a badge when they differ. | On this page for this node (runs `ha set-upstream`: refuses a router the node's OSPF walk does not reach, restarts the controller, which resumes its role). On the other node as root: `easyopen5gs-agent ha set-upstream --upstream-rid ROUTER-ID`. Maintenance on while the two differ. |
| Transit BFD | This node's switch (`transit_bfd` in `node.yaml`), the routing settings' BFD on the transit interface (Network › Routing) with its intervals and detection time, whether BFD runs on this node (both on), and the peer's switch. | This node's switch on this page (runs `ha transit-bfd`; the controller renders `frr.conf` again); the routing setting on Network › Routing; the peer's on that node. Turn it on only after measuring that the hosts never stall longer than BFD's detection time. |
| Heartbeats and the pair link | Path 1 inside the pair link (`ha0`), path 2 between the management addresses, both UDP 7843; the pair link is WireGuard on UDP 51844 between the transit addresses and carries the heartbeats, the replication and the standby's file sync. | Fixed. |
| Alert delivery | EasyOpen5GS has no notification channel yet: the alerts are on this page, on the standby page, in the controller's journal (`journalctl -u easyopen5gs-ha`, each one logged when raised and cleared) and in `ha status`. | — |
| Fixed timers | Every controller timer with its value, what it does and why it is fixed (heartbeat 0.5 s, peer lost 5 s, confirmation 6 s, peer not routed 30 s, isolated 30 s, start-up waits, data grace, unit failure 10 s, flap hold, liveness, own cost critical, pair degraded, maintenance alert, reconcile, promotion, release and kill deadlines, the unit watchdog and the softdog margin). | Fixed in the build: together they are the failover's safety argument. |
| Files | What the pairing and the controller write, and whose each file is: the controller's (`/run/easyopen5gs/ha/`, the HA drop-ins of networkd, the egress guard nft table) are put back when edited; the pairing's (`node.yaml`, `/etc/easyopen5gs/ha/`, unit drop-ins, softdog and apt files) are changed through the page or the CLI; `frr.conf` is shared (hand edits win except the service addresses' cost). | — |

A change of the upstream router or transit BFD waits in the bottom bar: **Review & apply** runs
each as a dry run first and lists its steps, **Apply** runs them. Both are audited.

### Actions

Each asks for a confirmation that says what it does to the service.

| Action | Does | Needs |
|---|---|---|
| Switch over | The active node releases (MME and AMF stop last) and the standby takes over once it is eligible and exclusive. Every UE re-attaches; the standby takes over in about 15 seconds. Works in maintenance mode too. Disabled, with the reason, while the standby could not take over. | `ha.write` |
| Maintenance on / off | Stops automatic failover decisions on both nodes while you work on the pair. Takes a reason, kept in the audit log and shown while maintenance is on. Time in maintenance never counts towards a failover: when it is turned off, every failover clock starts from zero, so an active node whose FRR was stopped for the work has the full 30 seconds to announce again. | `ha.write` |
| Re-seed the standby | From the active node: the standby archives its data (MariaDB dump and MongoDB's data directory, newest three kept) and the active node seeds it again. No failover is possible until it is done; the active node keeps serving. The request travels in the heartbeats. | `ha.write` |
| Data archives | This node's archives taken before re-seeds (`/var/lib/easyopen5gs/ha/archive/<UTC time>/` with the reason). | `ha.read` |
| Force release | The active node gives the core up now, even with no standby able to take over (the service stops then). Type `release node <id>` to confirm. The agent runs it as root; the controller logs it. | `ha.write` |
| Replace a failed node | Opens Pairing in replace mode (see [Replacing a failed node](#replacing-a-failed-node)). | `ha.write` |
| Dissolve the pair | **Show the steps** runs a dry run; **Dissolve** (type `dissolve the pair`) turns this active node into a single node that keeps serving, while the peer is powered off. See [Dissolving a pair](#dissolving-a-pair). | `ha.write` |

A forced promotion is not offered on the page: the node to promote has no web UI while it is not
active. See [Commands for the exceptional case](#commands-for-the-exceptional-case).

### History

Role changes with their reasons and the controller's alerts raised and cleared (from its journal
on this node), and the HA actions of the audit log with who, the result and the details, newest
first. Filters: kind (role changes, alerts, actions), text (also alert keys and user names) and
how far back (1 to 90 days).

### Alerts

| Alert | Level | Means |
|---|---|---|
| A router outside the pair announces a service address | critical | Neither node takes over while it does: remove the address there. |
| Isolated | critical | The active node is not attached to the upstream router; its API refuses writes. After 30 s, with the peer attached, it stops its services. |
| Own cost | warning, critical after 30 s | The active node's router-LSA does not carry every service address at `60000 − term`; the controller corrects `frr.conf` and logs it. |
| Peer silent but routed | warning | No heartbeat from the peer on either path, but the upstream router still reaches it: no takeover while it is routed. |
| Pair degraded | warning | For 2 minutes the standby could not take over (not eligible, not attached, or not heard). |
| Waiting for the routers | warning | A node that is not active is not attached to the upstream router. |
| DR is not the upstream router | warning | The transit network's DR is another router; check its OSPF priority. |
| Identity differs | critical | The two nodes' pair settings (service addresses, upstream router, router IDs) differ: neither takes over from the other. |
| Promoted with data behind, data archived before a re-seed, archive failed | critical / warning | See [Data after a failover](#data-after-a-failover). |
| Service address outside the active node | critical | A node that is not active still had a service address up, or still announced one: it stopped its services (twice within a minute: it stays in Fault for 10 minutes). |
| Watchdog not fed, reboot-loop guard, node rebooted itself | critical | See [Watchdogs](#watchdogs). |
| Maintenance for over an hour, term over 50000, clock not synchronised | warning | |
| One heartbeat path down | warning | The peer is heard on one path only: failover still works, but a second fault would leave the pair blind. |
| Replication broken | warning | The standby's replication from the active node fails; it falls behind and cannot take over. Re-seed it if it does not recover. |

`ha.read` (viewer and up) shows the page; `ha.write` is admin only. Every action is written to the
audit log (`ha.switchover`, `ha.maintenance`, `ha.reseed`, `ha.force_release`, `ha.dissolve`,
`ha.settings.*`, `ha.pairing.*`) and appears in the page's History.

## How split brain is prevented without fencing

A pair must never have two nodes serving the same service addresses. EasyOpen5GS does not power
off the other node through a hypervisor or a power switch. Each node decides only from what it can
check itself, and the upstream router acts as the referee: it can forward traffic for a service
address to only one node, the one announcing it at the lowest cost.

1. **Each node reads its own OSPF database** every second and walks it from its own
   router-LSA: through each transit network to the routers the DR's network-LSA lists (both
   directions must list each other), and over point-to-point links. A router the walk reaches is
   *routed*; a router whose router-LSA carries one of the pair's service /32s is a *holder*. A
   failed or stale reading is *unknown*, and a node never decides anything from an unknown
   reading.
2. **A node takes over only while it is exclusive**: attached to the upstream router, the peer not
   a routed holder, and no router outside the pair announcing a service address. If it can still
   see the old active node routed with the addresses, it waits, however long the heartbeats have
   been silent. In a partition, the side that keeps the upstream router keeps the service.
3. **The trigger, eligibility and exclusivity must hold together for 6 seconds.** The trigger is
   either that the peer is *gone* (it released, or it was lost on both heartbeat paths for
   3 seconds, or it has not been a routed holder for 30 seconds while this node was attached), or
   that there is *no active node* (after a start, 60 seconds on node a and 90 seconds on node b).
   Just before the service addresses come up, a fresh reading must still show this node
   exclusive.
4. **The newest term wins at the router.** A promotion raises the term and announces the
   addresses at `60000 − term`. If two nodes ever announce them at once (a partition heals), the
   upstream router already forwards to the lower cost, the newest term, and the node with the
   older term sees itself outranked and stops at once.
5. **A node that is not active cannot send from a service address.** Every node that is not active
   carries an nftables egress guard (table `inet easyopen5gs-ha-guard`) that drops any packet
   from a service address leaving through any interface but loopback. Only the controller writes
   it: it removes the guard as the last step of a promotion and puts it back first whenever a
   node stops being active. The product's firewall never touches it.
6. **An active node that loses its routers stops.** Not attached for 30 seconds while the peer is
   attached, it kills its services, removes the addresses and waits until its own router-LSA no
   longer carries them (*isolated*). A node that is not active but still holds a service address,
   or still announces one 10 seconds after the addresses are gone, does the same.
7. **A hung controller cannot hold the addresses.** See [Watchdogs](#watchdogs).

Every step that changes the host (the guard, the addresses, FRR, the units, the databases) runs
under a deadline: a promotion 90 seconds, a release 45 seconds, a kill 10 seconds. A promotion or
release past its deadline is abandoned for a kill; a kill past its deadline reboots the host
(sysrq). An abandoned step that returns late is refused, and if it has not returned by the kill
deadline the controller exits in Fault and systemd restarts it.

### What the upstream router must do

- Run OSPF with both nodes on the transit network, ideally as its DR (the alert *DR is not the
  upstream router* says when it is not).
- Accept the service /32s as stubs from both nodes and prefer the lower cost (any OSPF router does).
- Keep its OSPF graceful-restart helper if you like: the nodes never send grace-LSAs. An HA node's
  `frr.conf` never enables OSPF graceful restart, whatever the routing settings say.
- BFD on the transit link: off on HA nodes until you set `transit_bfd: true` in both nodes'
  `/etc/easyopen5gs/node.yaml` (then the routing settings' BFD applies). Turn it on only after
  you have measured that your hosts never stall longer than its detection time.

### Data after a failover

The data term protects against taking over with old data. A node raises its data term when it
promotes, when the active node re-seeds it, when it has caught up with an active node of a newer
term, and after a clean release once the successor is active. A node whose data term is older than
the newest term known to have served is not eligible (`ha promote --force` can still promote it,
with an alert).

When a node's data cannot follow the active node any more (it wrote transactions the active node
never had, or the active node cannot serve its position), it archives its own data before it asks
for a re-seed: a dump of MariaDB and the MongoDB data directory go to
`/var/lib/easyopen5gs/ha/archive/<UTC time>/` with the reason, and the newest three archives are
kept. If the archive fails, no re-seed is asked for and the node alerts.

After an unplanned failover the old active's MongoDB may abort: it held the only vote, so its last
writes count as committed, and it cannot roll them back to follow the new primary (it aborts again
on every start). A mongod that has failed this way takes no writes: the node gives up the service
without it, then archives its copy and asks for a re-seed like any copy that cannot follow.

### Watchdogs

The controller runs under systemd's unit watchdog (`WatchdogSec=10s`) and arms the kernel's
softdog (`soft_margin=45`). One supervisor feeds both, and only while the decision loop is ticking,
the action in progress is inside its deadline and the OSPF and health readers keep finishing
their attempts (a failed reading still counts as an attempt). A hung controller is killed and
restarted in about 15 seconds and resumes its role; if no controller feeds the softdog for 45
seconds, the host reboots. A clean stop disarms the softdog. After three unclean reboots within
30 minutes the controller does not arm it again, stays in Fault and alerts (reboot-loop guard).

`ha adopt` and `ha join` write `/etc/modules-load.d/easyopen5gs-ha-softdog.conf` and
`/etc/modprobe.d/easyopen5gs-ha-softdog.conf`, and keep unattended-upgrades away from the packages
the pair upgrades itself (`/etc/apt/apt.conf.d/51easyopen5gs-ha-no-auto-upgrade`: FRR, Docker,
MariaDB, MongoDB and the network functions).

### Commands for the exceptional case

| Command (root, on the node) | Does |
|---|---|
| `easyopen5gs-agent ha release --force` | The active node releases now, even with no successor (the service stops if none takes over). |
| `easyopen5gs-agent ha promote --force` | Promotes this node now, past eligibility (old data, failed units), but never while another node holds the service addresses. |
| `easyopen5gs-agent ha promote --force --override-routing --confirm "override routing"` | Also past exclusivity: only for an upstream router that keeps a dead node's router-LSA routed. Make sure the other node is off first. |

A forced promotion is refused through the API and the agent: only root on the node can run it.
A forced release is also offered on the Actions tab (admin, typed confirmation); the agent runs it
as root. The controller logs each with the caller, and an overriding promotion raises a critical
alert.

## What survives a failover

- **The time server address.** The optional NTP /32 (`dummy-ntp`) floats with the active node like the other service addresses, so base stations keep one time-server address. chrony runs on both nodes; the standby stays synced and serves once it holds the address. If a failover comes before the standby's rendering timer (about every 2 minutes) created a new dummy interface, the activation creates that interface's missing networkd files itself, never replacing existing ones. The standby carries the active node's chrony settings over (`chrony.conf`, `conf.d/easyopen5gs.conf`, `sources.d/easyopen5gs.sources`), keeping its own hand edits; NTS certificates are per node, so a setting the standby's agent refuses (such as an NTS certificate it lacks) is reported and its chrony files are left as they are. To add the NTP address to an existing pair, add it in the planner on the active node, review and deploy; the standby follows.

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
terms, health, heartbeat ages, replication positions, the peer's management address). It also
serves the end of a pairing from the web UI: `GET /api/v1/ha/pairing/progress` (the join's steps,
no secret) and `POST /api/v1/ha/pairing/peer/retry` (authenticated by the join code), and
`GET /api/v1/ha/endpoint` (below). Every other API path answers 503 with the code `ha.standby`,
except the **standby node scope**, which only the owner (EasyManager) can use.

### The standby node scope

So that EasyManager can manage a standby node without switching the pair over, the standby serves a
defined set of the active node's own operations to the **owner's API token only** (no session, no
other token however privileged; the caller must be one of the owner record's caller addresses; an
unowned node answers 409 `standby.not_owner`; a wrong token 401 or 403 with a `standby.*` code):

| Area | Operations |
|---|---|
| Status | `GET /system`, `GET /system/versions` |
| Services and logs | `GET /services`, `GET /services/{unit}/logs`, `POST /services/{unit}/action` (restart only, and never of a unit that belongs to the active target: a standby runs none of those) |
| Time, host name, reboot | `GET /system/time`, `PUT /system/time`, `POST /system/time/sync`, `POST /system/time/set`, `GET /system/timezones`, `PUT /system/host`, `POST /system/reboot`, `GET /system/os-updates` |
| TLS | `GET /system/tls`, `POST /system/tls/issue`, `PUT /system/tls`, `GET /system/tls/ca.pem` |
| Leave the pair | `POST /ha/leave` with the owner token (no credentials, no CSRF token) |

Every one of them is marked `x-standby` in the OpenAPI document. The standby writes nothing to its
replica: each audit entry goes to `standby-audit.jsonl` in the state directory and is sent to the active
node over the pair as a MAC-signed batch (`POST /ha/peer/audit`, a MAC under the pair's endpoint key). While the
pair is unreachable the entries stay queued and go in order when it is back; the active node writes them to its
audit log with `details.at`, `details.standby` and `details.forwarded`, and a node promoted first imports its own queue.
Refused requests are audited too (`standby.auth_denied`). A time change made on a standby is not recorded in the
configuration history (it has none to write); its audit entry is.

When the node becomes active the API restarts itself in normal mode, and the other way round.

### A linked EasyIMS follows the active node

Only the active node serves the EasyIMS link API, and each node has its own appliance CA, while
EasyIMS pinned the CA of the node it paired with. So that EasyIMS can reach either node without
pairing again, the pair vouches for both nodes:

- Each node serves `GET /api/v1/ha/endpoint` (no sign-in, in both roles): its API URL, its CA
  certificate and a MAC under a key both nodes derive from the pair key. The pair key itself
  stays with the agent and never goes on the wire.
- The active node reads its peer's record every minute from the peer's management address on the
  same port. It keeps the record only if the MAC checks and the certificate the peer presented
  chains to the CA the record states, so a host on the management network cannot slip in a CA of
  its own. A failed read keeps the last good record.
- The link manifest lists both records in `api_nodes` (node, URL, CA, role; roles are status and
  do not change the revision). EasyIMS reads them over the connection it already trusts, keeps
  them with the link, and tries the node it last saw active first. A `503 ha.standby` or a node
  it cannot connect to sends it to the other node, and it stays with the node that answers.

The link's API token is in the replicated database, so the newly active node accepts it as it
is. Firewalls between the nodes and EasyIMS must allow the API port on both management
addresses.

## Configuration files and hand edits

A hand edit to a live configuration file wins on a pair as on a single node: deployments and
renderings merge onto it, they never replace it wholesale.

- **Edits on the active node reach the standby.** The active node records each file the core
  deployment manages (the network functions' YAML, the Diameter files, the DNS zones and every
  drop-in, unit and NAT file it writes) twice in its replicated database: its rendering and the
  live file. Component files are recorded by the configuration watcher (every 20 seconds), the
  others by the active node's API (every 20 seconds); deployments record both at once. The
  standby's rendering timer (every 2 minutes) carries the active node's edits over onto its own
  rendering with a three-way merge, so the standby's file is the active node's file and only
  values that genuinely differ between the two nodes stay the standby's own (also where an edit
  on the active node touched such a value; the rendering log says so). A file whose record is
  being written while the standby renders is left as it is until the next run.
- **Edits on the standby are kept.** The standby remembers (locally, in its state directory) what
  its rendering last wrote to each file and merges edits made by hand there onto the pair's
  content; where an edit on the standby and a change of the pair touch the same line, the
  standby's line stays and the rendering log names the file. Such an edit exists only on that
  node: make it on the active node too, or it is lost if the standby is reinstalled. Once the
  standby becomes active its edits are in its live files, are recorded like any other, and reach
  the other node.
- The host network (networkd files, firewall) and `frr.conf` follow the replicated network
  configuration and the node's role, as on a single node, where they are not hand-edit merged
  either.
- **Each node runs the pair's settings with its own addresses.** The core plan and the network
  configuration are saved with the addresses of the node they were planned on. Each node checks
  and renders them with its own from `node.yaml`: the other node's management, transit and BGP
  loopback addresses become this node's, so the transit address and router ID, every BGP update
  source and the `set src` of learned routes are always the node's own. The saved plan keeps the
  values it was saved with. On a pair, a transit address that is neither node's is refused, and
  so is the L2 plan (both nodes would hold its addresses). Before `frr.conf` is written, the
  node refuses a router ID other than its transit address, and a BGP update source or `set src`
  on one of the peer's addresses.
- **BGP neighbors see both nodes.** Each node keeps its BGP sessions up from its own loopback in
  both roles, and only the active node announces the UE pools. A neighbor such as EasyIMS needs
  a session to each node's loopback: one that peers with only one node's loopback learns no
  UE pool while the other node is active. A static fallback route to the UE pools must go
  through the UPF's service address (it floats to the active node and OSPF carries it),
  resolved recursively, never through one node's transit address. The link's core manifest says
  both: `bgp.nodes` lists each node's session address, AS and role (`peering_addresses` has the
  same addresses, node a's first), and `ue_routing.next_hop_floating` marks the UPF address as
  floating, so a linked EasyIMS proposes a neighbor per node and the recursive fallback itself.
- **One exception to "hand edits win": the service addresses' OSPF cost.** The `ip ospf cost`
  lines on the service-address interfaces in `frr.conf` belong to the controller: the active node
  must announce every service address at `60000 − term`. If a hand edit (or anything else)
  changes them, the controller puts its value back, logs the correction
  (`journalctl -u easyopen5gs-ha`) and alerts; if its own router-LSA still disagrees after
  30 seconds, the alert turns critical and, with an eligible peer, the node releases.

The rendering log is `journalctl -u easyopen5gs-ha-render`.

## Databases on a pair

MariaDB starts read-only on both nodes (fail-closed): the controller makes the active node's
database writable when it promotes, and keeps it so: on every reconcile (every 5 seconds) it turns
`read_only` off again on the active node (a restart of MariaDB brings the default back) and keeps
it on on the standby. On the active node it also keeps MongoDB the replica set's writable primary
and only voter: a restarted `mongod` elects itself again (it is the only voter), and a standby left
voting is made non-voting again. Each correction is logged when it happens
(`journalctl -u easyopen5gs-ha`, "database role re-asserted").

## Permissions

| Permission | Roles |
|---|---|
| `ha.read` | viewer, operator, admin, automation-readonly |
| `ha.write` | admin |

## Pairing

Both nodes run the same EasyOpen5GS version, have the same interface names (management and
transit), and reach each other on the transit network (WireGuard, UDP 51844) and on management
(heartbeats, UDP 7843; the web UI's port for pairing from the web UI). Node **a** is the node the
pair is made from; node **b** is a freshly installed host. Adopt and join record each node's own
network cards (name and MAC address) as `macs` in its `node.yaml`: the pair shares one network
configuration, and each node pins those names to its own cards. A pair made with an older version
records them with `easyopen5gs-agent ha set-upstream --upstream-rid <its current upstream router
ID>` on each node.

### Pairing from the web UI

1. **On node b** (fresh install, signed in as an admin): High availability › Pairing › **Join a
   pair as standby** › **Make a join code**. The page shows node b's HTTPS certificate fingerprint
   (SHA-256, as on System › Certificate), its WireGuard public key and a one-time join code: 20
   letters and digits, valid 15 minutes, used once, burnt after five wrong attempts. The code is
   shown once; a new code replaces an open one.
2. **On node a**: High availability › Pairing › **Make a pair**.
   - *The joining node*: node b's management IPv4 address (no port: node a always connects to
     the product's web UI port, `http.listen`), **Read its certificate**, the fingerprint node b's
     page shows (pasted, and compared: the page says whether they match) and the code.
   - **Read its certificate** is a bounded probe. Node a's agent connects to that address on the
     web UI port, runs the TLS handshake only (without trusting the certificate), sends nothing
     after it and closes; it returns the leaf certificate's fingerprint and subject, nothing else.
     It gives up after 5 seconds. It refuses loopback, link-local, multicast, unspecified and
     broadcast addresses (and the broadcast address of each local network), node a's own
     addresses and the core's service (floating) addresses; a name or a port is refused too. The
     pairing session itself obeys the same rules. Each session may probe 10 times a minute, and
     every probe is in the audit log (`ha.pairing.peer_certificate`, with its target).
   - *Addresses*: the upstream router ID, and the management, transit, loopback and pair link
     addresses of both nodes (the same fields as `ha adopt`; the page checks they are IPv4 and
     distinct).
   - *Check*: node a greets node b over HTTPS pinned to the confirmed fingerprint and proves the
     code, then runs the pre-checks (same product and version, node b's WireGuard key, node a
     carries its transit address, node b has the transit interface of the same name, the
     management address node b's page was opened at) and `ha adopt --dry-run`, and lists every
     step. Nothing has changed yet.
   - **Start** runs adopt on node a (it keeps serving), makes the pair bundle in memory, sends it to
     node b and follows node b's join. Both pages show the steps as they run; node b's web UI
     restarts into the standby page at the end and shows the join's steps there too.
3. If a step fails, the session stops there and shows the error; **Retry** goes on from that
   stage (a failed join on node b runs again there, within 24 hours of the bundle). **Cancel**
   forgets a session that is not running.

How the bundle travels: node a and node b both derive two keys from the code and node b's
certificate fingerprint (HKDF-SHA256). Node a's messages carry an HMAC with the first key, so the
code itself never crosses the network; node b answers with its own proof and a one-time nonce. The
bundle (the same file as `ha bundle`, with the secrets) is sealed with AES-256-GCM under the second
key, bound to that nonce and to node b's fingerprint, and sent over HTTPS pinned to that
fingerprint. Replays, messages more than two minutes off node b's clock and a second bundle are
refused, and the peer endpoints are rate limited per source address. Node b writes the opened
bundle only under `/var/lib/easyopen5gs/ha/pairing/` (root, 0600) for the join and deletes it once
the join is done. No secret is shown or logged; each step is written to the audit log
(`ha.pairing.offer`, `ha.pairing.check`, `ha.pairing.start`, `ha.pairing.retry`, and on node b
`ha.pairing.peer_hello`, `ha.pairing.peer_bundle`). The pairing runs in the agent, as root, so it
survives the web UI restarts that adopt and join cause.

### Pairing on the command line

As root, with `easyopen5gs-agent ha`. Every command is idempotent (run it again after a failure
and it goes on from where it stopped) and takes `--dry-run`, which changes nothing and prints
every step. No command prints a secret: the files that hold one are named, never shown.

| # | Where | Command | What it does |
|---|---|---|---|
| 1 | node b | `easyopen5gs-agent ha keygen` | Makes node b's WireGuard key and prints its public key. |
| 2 | node a | `easyopen5gs-agent ha adopt --upstream-rid ROUTER-ID --management … --transit … --loopback … --link … --peer-management … --peer-transit … --peer-loopback … --peer-link … --peer-wireguard-key KEY` | Converts the live single node into node a while it keeps serving (below). `--upstream-rid` is the upstream router's OSPF router ID, for example `198.51.100.1`. |
| 3 | node a | `easyopen5gs-agent ha bundle --out FILE` | Writes the pair bundle for node b (mode 0600): the pair key, the replication passwords, the key-encryption key, the core CA, both identities, the upstream router and the service /32s. |
| 4 | | `scp FILE root@node-b:` | The bundle travels only over SSH. |
| 5 | node b | `easyopen5gs-agent ha join --bundle FILE` | Makes node b the standby (below). Delete every copy of the bundle afterwards. |
| 6 | both | `easyopen5gs-agent ha status` | Shows the role, the peer, health, the OSPF reading, the watchdog, alerts and the replication position. |

Other commands:

| Command (root) | Does |
|---|---|
| `easyopen5gs-agent ha set-upstream --upstream-rid ROUTER-ID` | Changes this node's upstream router (run on both nodes, maintenance mode on). It refuses a router the node's OSPF walk does not reach. Until both nodes carry the same value, neither takes over from the other. |
| `easyopen5gs-agent ha transit-bfd --enable\|--disable` | This node's OSPF BFD switch on the transit interface (both nodes). |
| `easyopen5gs-agent ha reseed` | Re-seeds the standby: it archives its data, then the active node rebuilds it (on either node). |
| `easyopen5gs-agent ha archives` | Lists this node's data archives. |
| `easyopen5gs-agent ha replace --peer-wireguard-key KEY [--peer-hostname H]` | (Active node, peer gone) prepares for the replacement of the failed peer. |
| `easyopen5gs-agent ha rekey [--node both\|this\|peer] [--yes]` | Rotates the pair link's WireGuard keys on a running pair (either node). See [Rotating the pair link keys](#rotating-the-pair-link-keys). |
| `easyopen5gs-agent ha dissolve [--yes]` | (Active node, peer gone) turns this node back into a single node. |

**`ha adopt`** converts a node that serves, in this order:

1. Checks the host: the addresses given are its own, no network change waits for Keep, its OSPF
   walk reaches the upstream router, and no router outside the pair announces one of its service
   addresses.
2. Writes the node identity, the WireGuard key and the pair key, the softdog files and the
   unattended-upgrades blacklist.
3. Writes the service (floating) addresses under `/run` exactly as the persistent files carry
   them, and the active marker, before anything takes them out of the persistent files; brings
   up the pair link. Nothing goes down.
4. Configures MariaDB (binary log, GTID) and MongoDB (replica set `rs0`): both restart once, a few
   seconds.
5. Makes both databases primary (MongoDB's one-member replica set is initiated).
6. Starts the HA controller, which resumes as active: an active node without a peer stays active.
7. Restarts the web UI in paired mode, which deploys the core plan in force through the normal
   deployment: the persistent files lose the floating addresses, the services move into
   `easyopen5gs-ha-active.target`, the NFs that read subscribers switch to their own node's
   MongoDB (they restart), and FRR takes the HA rendering through its reload delta. A network
   change with risks waits for **Keep** on the Network page, as every deployment does.

**`ha join`** makes a fresh node the standby: it refuses to start while a router outside the pair
announces one of the service addresses, writes the identity and the secrets from the
bundle, brings up its transit address and the pair link, configures the databases as replicas,
starts the controller as standby and waits until the active node has seeded its databases (a
joined node asks for its first seed in its heartbeats; it never promotes before it has the data),
then renders its files from the replicated data (`easyopen5gs-ha-render.service`; a timer keeps
them current, carrying the active node's hand edits over: see above) and waits up to a minute for
its OSPF to reach the upstream router (a foreign holder seen then fails the join). Nothing in the active target
starts on the standby. A promotion stops a rendering that is running, before the node takes the
service addresses, and none starts while the node is active.

### Replacing a failed node

When one node is gone for good (a dead disk, a lost VM), the active node takes a freshly installed
replacement, which takes the failed node's identity: its node letter and its four addresses.

1. Power the failed node off. Install EasyOpen5GS on the replacement with the failed node's
   management and transit addresses and the same interface names. To reuse the failed node
   itself (it boots again, but must become the replacement), take it out of the pair first:
   **Leave the pair** on its standby page, or `easyopen5gs-agent ha leave --force` (see
   [Leaving a pair](#leaving-a-pair)); it then offers a join code like a fresh node.
2. On the replacement: Pairing › Join a pair as standby › Make a join code.
3. On the active node: Actions › **Replace the peer** (or Pairing): the replacement's address,
   fingerprint and code. The check refuses unless the peer is gone (fresh status, this node
   active and attached, no action running, the peer not announcing anything and silent on both
   heartbeat paths for 10 seconds), then runs `ha replace --dry-run`. **Start** points the pair
   link at the replacement's WireGuard key (only `node.yaml`'s peer key and the link files change;
   the core keeps serving), makes the bundle on this node and sends it; the replacement joins as
   the standby and is seeded.

On the command line: `easyopen5gs-agent ha keygen` on the replacement; on the active node
`easyopen5gs-agent ha replace --peer-wireguard-key KEY` and `ha bundle --out FILE`; copy it over;
`easyopen5gs-agent ha join --bundle FILE` on the replacement.

### Rotating the pair link keys

Settings › **Pair link keys** (`POST /api/v1/ha/rekey`, `ha.write`) or `easyopen5gs-agent ha rekey` as root
replaces the WireGuard keys of the pair link `ha0` on a healthy pair, for example after a private key
showed up in a log. It runs on either node and changes both nodes' keys by default (`--node this` or
`--node peer` changes one).

1. **Check this node and the peer.** The controller must be fresh, the peer must be heard on the
   management path in the last 5 s and not lost, and no network change may wait for Keep.
2. **Make the new keys and stage them on both nodes.** Each node makes its own private key. The public
   keys are exchanged over the management network between the two web UIs; every message carries a proof
   made with a key derived from the pair key, a time within two minutes and a one-time nonce, and so
   does every reply. Nothing changes on the wire yet, and each node keeps its old keys in a root-only
   state file (`/var/lib/easyopen5gs/ha/rekey/state.json`).
3. **Switch the pair link to the new keys.** The initiating node sends *commit*; both nodes then switch
   about 1.5 s later: the key file and `node.yaml`'s peer key change, `ha0` is deleted and networkd makes
   it again (as for a replaced peer). `ha0` is down for about 2 to 5 s.
4. **Confirm the pair link on both nodes.** Each node waits until its controller hears the peer on the
   pair link again; the initiating node then sends *confirm* and the old keys are shredded on both.
   If the link does not come up, or the other node does not confirm, the initiating node puts its old
   keys back and tells the other to do the same. A node that cannot be reached puts its old keys back by
   itself 90 s after its switch (the agent's watchdog).

The management heartbeat keeps the pair up meanwhile: the controller counts the peer lost only when
neither heartbeat path heard it for 3 s, so no failover follows. The `heartbeat-path` warning may show
briefly. Database replication reconnects over the new link by itself. Only the WireGuard keys change; the
pair key and the replication passwords do not. Audited as `ha.rekey` (the request) and
`ha.rekey.finished` (the outcome); the other node audits `ha.rekey.peer`.

## Dissolving a pair

Actions › **Dissolve the pair**, or `easyopen5gs-agent ha dissolve` as root, turns the active node
back into a single node that keeps serving. It runs only on the active node while the peer is
powered off (the same checks as for a replacement: the peer silent on both paths and announcing
nothing). In order, each step safe to run again (a `DISSOLVING` marker lets a failed run resume):

1. Checks this node and the peer.
2. Stops and disables the controller and the rendering timer (the node keeps serving), deletes the
   egress guard table and removes the softdog and unattended-upgrades files.
3. Moves the identity and the pair's keys aside into
   `/var/lib/easyopen5gs/ha/dissolved/<UTC time>/` (nothing is deleted): `node.yaml`,
   `/etc/easyopen5gs/ha/` and the WireGuard key.
4. Removes the HA unit drop-ins, `easyopen5gs-ha-active.target` and its `.wants` directory, and
   the pair link's networkd files; deletes `ha0`.
5. Releases the databases: MariaDB forgets its replication source and is writable, at once and at
   every start (its HA drop-in loses `read_only` and the pair link's bind address); MongoDB's set
   becomes this node alone at `127.0.0.1:27017` (a forced reconfig); the MariaDB
   and mongod units no longer wait for the pair link's address (their drop-ins are set aside as
   `*.old`), and `mongod.conf` no longer binds to it. Nothing restarts. (Before this step a
   dissolved node came back without databases after its next reboot.)
6. Redeploys the plan in force for a single node (the web UI restarts): the persistent files carry
   the service addresses again and the services are enabled at boot. If the deployment's network
   change has risks it waits for **Keep** on the Network page, and the step's notes say so; not
   kept in 3 minutes, it is rolled back and the dissolve stops here.
7. Clears the role's files under `/run`, and prints a summary.

A dissolve that stops after step 3 leaves a node that already reads as a single node. Its High
availability page then shows **The dissolve stopped half-way** with the steps and a **Finish the
dissolve** button (the same as running `ha dissolve` again).

The databases keep their data and binary log. MongoDB keeps its replica set `rs0`, reconfigured
to this node alone at `127.0.0.1:27017` (the release step): the set's old members were the pair
link's addresses, which no client can reach once the link is gone. A new pairing gives the member
its pair-link address again. A node that joins a pair with such a copy has it set aside first
(an archive under `/var/lib/easyopen5gs/ha/archive`, never deleted) and syncs from scratch: the
copy still carries the pair's set id, and the active node would otherwise take its config over. The other node still holds a copy of the core:
before using it again, take it out of the pair (next section) or reinstall it. To pair again,
make a new pair from the web UI or the command line.

### Leaving a pair

Dissolve runs on the node that stays; **leave** runs on the node that goes. On a node that is not
active, its standby page's **Leave the pair** (an administrator's credentials: the page has no
sign-in), or `easyopen5gs-agent ha leave` as root, takes it out of its pair. It never redeploys:
afterwards the node serves nothing, starts no core at boot, and offers a join code again, for a
new pair or as the replacement in a Replace.

It refuses while this node is active, promoting or demoting, while the active target runs here
(even with the controller stopped), and while a network change waits for confirmation. Then it
asks the other node's public role endpoint on the management path and on the pair link:

| The other node answers | Leave |
|---|---|
| a single node (it dissolved the pair), or paired with another WireGuard key (it replaced this node) | runs |
| it counts this node as its peer and reports it lost on both paths for 10 s or more (this node is the failed one) | only with `--force` (on the page: type `leave the pair`); then Replace this node from it, or dissolve the pair there |
| no answer on either path | only with `--force`: the pair is left with no standby, and the other node, when it returns, runs alone (dissolve the pair on it, or Replace this node from it) |
| it counts this node as its peer and hears it, or its controller publishes no status | refused, also with `--force`: stop this node's controller and dissolve the pair on the other node, or wait until it reports this node lost |

In order, each step safe to run again (a `LEAVING` marker lets a failed run resume):

1. Checks this node and the peer (above).
2. Stops and disables the controller and the rendering timer, deletes the egress guard table,
   removes the softdog and unattended-upgrades files, and stops `easyopen5gs-ha-active.target`
   and the core units it owns.
3. Moves the identity, the pair's keys and passwords and the controller's state aside into
   `/var/lib/easyopen5gs/ha/left/<UTC time>/` with a `REASON` (nothing is deleted; `ha archives`
   lists it, and the High availability page's archives).
4. Removes the HA unit drop-ins, the active target and its `.wants` directory, and the pair link's
   networkd files; deletes `ha0` (dissolve's code).
5. Releases the databases as dissolve does: MariaDB stops replicating and is writable, so the
   node's web UI signs administrators in again as a single node. Their contents stay; a new
   pairing or a Replace re-seeds them from the active node.
6. Clears the role's files under `/run`, and prints a summary.

A leave that stops after step 3 leaves a node that already serves its web UI as a single node
(sign in as usual). Its High availability page then shows **The leave stopped half-way** with the
steps and a **Finish the leave** button (the same as running `ha leave` again; the other node is
not asked again).

The web UI on the standby page checks the credentials against the node's read-only copy of the
users with the sign-in's rules (the rate limits per address and per user, the lockout, one
generic error, a one-time code used once), and needs `ha.write`. A passkey-only account uses the
command line. The leave and every refused sign-in are audited (`ha.leave`,
`ha.leave.auth_failed`): to the journal at once, and into the audit log when the node can write
it again (after the leave); the History tab lists them.
