# High availability

> **Being built.** The API's standby mode, the High availability page, the controller, the
> replication and command-line pairing are in place; the pairing wizard follows. A host without a
> node identity is a single node and behaves exactly as before.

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
installed host.

| # | Where | Command | What it does |
|---|---|---|---|
| 1 | node b | `easyopen5gs-agent ha keygen` | Makes node b's WireGuard key and prints its public key. |
| 2 | node a | `easyopen5gs-agent ha adopt --management … --transit … --loopback … --link … --vmid … --peer-management … --peer-transit … --peer-loopback … --peer-link … --peer-vmid … --peer-wireguard-key KEY --fence-env FILE` | Converts the live single node into node a while it keeps serving (below). |
| 3 | node a | `easyopen5gs-agent ha bundle --out FILE` | Writes the pair bundle for node b (mode 0600): the pair key, the replication passwords, the key-encryption key, the core CA, node b's fencing settings and both identities. |
| 4 | | `scp FILE root@node-b:` | The bundle travels only over SSH. |
| 5 | node b | `easyopen5gs-agent ha join --bundle FILE` | Makes node b the standby (below). Delete every copy of the bundle afterwards. |
| 6 | both | `easyopen5gs-agent ha status` | Shows the role, the peer, health, OSPF and the replication position. |

The fencing settings (`--fence-env`) are a `KEY=VALUE` file with `PVE_API_URL`, `PVE_NODE`,
`PVE_TOKEN_ID`, `PVE_TOKEN_SECRET` and `PVE_CERT_SHA256`; the `--fence-*` flags override single
values. The token secret is never a command-line argument. `PVE_CERT_SHA256` pins the Proxmox API
certificate: take it on the Proxmox host itself,
`openssl x509 -in /etc/pve/local/pveproxy-ssl.pem -noout -fingerprint -sha256` (`pve-ssl.pem`
when no custom certificate is installed), rather than only from the network. `ha adopt` and
`ha join` try the settings first (they read the peer VM's state, also in a dry run, and stop
nothing): a wrong address, token, permission or fingerprint stops them before anything changes.

**`ha adopt`** converts a node that serves, in this order:

1. Checks the host (the addresses given are its own; no network change waits for Keep) and the
   fencing settings (it reads the peer VM's state through the hypervisor).
2. Writes the node identity, the WireGuard key, the pair key and the fencing settings.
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

**`ha join`** makes a fresh node the standby: it writes the identity and the secrets from the
bundle, brings up its transit address and the pair link, configures the databases as replicas,
starts the controller as standby and waits until the active node has seeded its databases (a
joined node asks for its first seed in its heartbeats; it never promotes before it has the data),
then renders its files from the replicated data (`easyopen5gs-ha-render.service`; a timer keeps
them current, carrying the active node's hand edits over: see above). Nothing in the active target
starts on the standby. A promotion stops a rendering that is running, before the node takes the
service addresses, and none starts while the node is active.

There is no `ha leave` yet. To turn the active node back into a single node, as root:

1. `systemctl disable --now easyopen5gs-ha.service easyopen5gs-ha-render.timer` (stopping the
   controller changes nothing on the host).
2. Remove `/etc/easyopen5gs/node.yaml` and `/etc/easyopen5gs/ha/`.
3. Remove the HA unit drop-ins (`/etc/systemd/system/*.service.d/20-easyopen5gs-ha.conf`),
   `/etc/systemd/system/easyopen5gs-ha-active.target` and its `.wants` directory, then
   `systemctl daemon-reload`.
4. Deploy the core plan again from **Core setup**: the persistent files get the service addresses
   back, the services are enabled at boot again and the NFs return to the default MongoDB address.
5. Reboot, so nothing under `/run` remains. The databases keep their pair settings (binary log,
   replica set `rs0` with one member), which is harmless on one node.

Do the same on the standby, or reinstall it.
