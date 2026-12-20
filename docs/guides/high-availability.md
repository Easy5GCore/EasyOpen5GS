# High availability

> **Being built.** The API's standby mode, the High availability page, the controller, the
> replication and command-line pairing are in place; the pairing wizard follows. A host without a
> node identity is a single node and behaves exactly as before. A pair needs a routed (L3)
> installation: the nodes decide from their OSPF database.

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

On a node that is part of a pair, **System > High availability** shows both nodes side by side:
role, term and floating cost, data term, this node's OSPF reading (attached to the upstream
router, the DR, who announces the service addresses, exclusive), whether a standby can take over
and why not, the action in progress, health and the units that are failing, the watchdog, the
heartbeat on each path with its age, the replication position and how far apart the two copies
are, maintenance mode, the last role change with its reason, and the controller's alerts. On a
single node the tab is not shown. `easyopen5gs-agent ha status` prints the same on the command
line.

| Control | Does | Needs |
|---|---|---|
| Switch over | The active node releases (MME and AMF stop last) and the standby takes over once it is eligible and exclusive. Every UE re-attaches; the standby takes over in about 15 seconds. Works in maintenance mode too. | `ha.write` |
| Maintenance on / off | Stops automatic failover decisions while you work on the pair. | `ha.write` |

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

`ha.read` (viewer and up) shows the page; `ha.write` is admin only. Every action is written to the
audit log (`ha.switchover`, `ha.maintenance`) and appears in the System page's
History.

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

Both are refused through the API: only root on the node can run them. The controller logs each
with the caller, and an overriding promotion raises a critical alert.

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

Pairing from the GUI is **being built**. Until it ships, a pair is made on the command line, as
root, with `easyopen5gs-agent ha`. Every command is idempotent (run it again after a failure and
it goes on from where it stopped) and takes `--dry-run`, which changes nothing and prints every
step. No command prints a secret: the files that hold one are named, never shown.

Both nodes run the same EasyOpen5GS version, have the same interface names (management and
transit), and reach each other on the transit network (WireGuard, UDP 51844) and on management
(heartbeats, UDP 7843). Node **a** is the node the pair is made from; node **b** is a freshly
installed host. Adopt and join record each node's own network cards (name and MAC address) as
`macs` in its `node.yaml`: the pair shares one network configuration, and each node pins those
names to its own cards. A pair made with an older version records them with
`easyopen5gs-agent ha set-upstream --upstream-rid <its current upstream router ID>` on each node.

| # | Where | Command | What it does |
|---|---|---|---|
| 1 | node b | `easyopen5gs-agent ha keygen` | Makes node b's WireGuard key and prints its public key. |
| 2 | node a | `easyopen5gs-agent ha adopt --upstream-rid ROUTER-ID --management … --transit … --loopback … --link … --peer-management … --peer-transit … --peer-loopback … --peer-link … --peer-wireguard-key KEY` | Converts the live single node into node a while it keeps serving (below). `--upstream-rid` is the upstream router's OSPF router ID, for example `198.51.100.1`. |
| 3 | node a | `easyopen5gs-agent ha bundle --out FILE` | Writes the pair bundle for node b (mode 0600): the pair key, the replication passwords, the key-encryption key, the core CA, both identities, the upstream router and the service /32s. |
| 4 | | `scp FILE root@node-b:` | The bundle travels only over SSH. |
| 5 | node b | `easyopen5gs-agent ha join --bundle FILE` | Makes node b the standby (below). Delete every copy of the bundle afterwards. |
| 6 | both | `easyopen5gs-agent ha status` | Shows the role, the peer, health, the OSPF reading, the watchdog, alerts and the replication position. |

To change the upstream router later, run `easyopen5gs-agent ha set-upstream --upstream-rid
ROUTER-ID` on both nodes, maintenance mode on. It refuses a router the node's OSPF walk does not
reach. Until both nodes carry the same value, neither takes over from the other.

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

There is no `ha leave` yet. To turn the active node back into a single node, as root:

1. `systemctl disable --now easyopen5gs-ha.service easyopen5gs-ha-render.timer` (stopping the
   controller changes nothing on the host). Then `nft delete table inet easyopen5gs-ha-guard` if
   the table exists, and remove the softdog and unattended-upgrades files listed under
   [Watchdogs](#watchdogs).
2. Remove `/etc/easyopen5gs/node.yaml` and `/etc/easyopen5gs/ha/`.
3. Remove the HA unit drop-ins (`/etc/systemd/system/*.service.d/20-easyopen5gs-ha.conf`),
   `/etc/systemd/system/easyopen5gs-ha-active.target` and its `.wants` directory, then
   `systemctl daemon-reload`.
4. Deploy the core plan again from **Core setup**: the persistent files get the service addresses
   back, the services are enabled at boot again and the NFs return to the default MongoDB address.
5. Reboot, so nothing under `/run` remains. The databases keep their pair settings (binary log,
   replica set `rs0` with one member), which is harmless on one node.

Do the same on the standby, or reinstall it.
