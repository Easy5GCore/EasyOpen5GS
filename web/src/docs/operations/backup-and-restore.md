---
title: Backup and restore
summary: Full backups of EasyOpen5GS (the plan, users, secrets and SUCI keys, the MongoDB subscribers, the configuration with hand edits, the TLS CA and Diameter certificates), made by hand or on a schedule and copied to SFTP, S3 or a mounted folder, how a restore works on the same or a new host, and easyopen5gsctl backup for the command line.
order: 7.7
routes: [/system]
tags: [backup, restore, schedule, scheduled, off-host, sftp, s3, minio, retention, disaster recovery, migrate, move, new host, safety copy, passphrase, age, encryption, kek, easyopen5gsctl, mongodump, mongorestore, subscribers, suci, tls, diameter, download, upload]
---

A **full backup** (`.easyopen5gs-backup`) holds everything needed to rebuild this EasyOpen5GS on the
same host or on a new one: it is made under System, **Backup & restore**, by hand or on a schedule,
and is always encrypted (with a passphrase you choose, or on a schedule to a stored passphrase or an
age public key).

Everything here needs the `backup.full` permission, which only the built-in `admin` role has (see
[Users, roles and tokens](/docs/operations/users-roles-and-tokens)): a backup holds every secret.

## What a full backup holds

| Part | What it is | On restore |
|---|---|---|
| MariaDB `easyopen5gs` | Users, roles, API tokens, the core plan and every version of it, settings and their history, the configuration history (with the hand edits recorded), jobs, the audit log, and the **secret store**: the SUCI home-network private keys (`core.suci.<id>`), generated passwords, target secrets. Dumped with `mariadb-dump --single-transaction`, a consistent copy taken while the services keep running. | Replaced; every sign-in session ends |
| MongoDB `open5gs` | Every subscriber with its SIM keys (K, OPc or OP, AMF, SQN), slices, sessions and QoS, and the profiles. A `mongodump --archive --gzip` of the database, taken while the core runs. | The database is dropped and loaded from the archive (`mongorestore --drop`), so it holds exactly the backup's subscribers |
| `/etc/open5gs` | Every network function's YAML **as it is on disk, hand edits included**, the core TLS CA and the Diameter and SBI certificates and keys (`tls/`), the SUCI key files the UDM loads (`hnet/`). The package defaults (`pkg-default/`) are left out. | Restored, then rendered again by the redeploy (edits kept) |
| `/etc/freeDiameter` | The Diameter configuration of the MME, HSS, PCRF and SMF | Restored |
| Other managed files | `/etc/mongod.conf`; Chrony (`chrony.conf`, `conf.d/*.conf`, `sources.d/*.sources`); BIND (`named.conf.options`, `named.conf.local`, `zones/db.*`) and the resolver drop-in; Prometheus (`prometheus.yml`, `/etc/default/prometheus*`); `/etc/grafana/grafana.ini`. Every file the [configuration engine](/docs/operations/configuration-and-deploy) manages is in the backup (a test keeps the list complete). | Restored; a running service whose file changed restarts |
| `/etc/easyopen5gs`, `/var/lib/easyopen5gs` | The UE NAT rules, the web UI's certificate and the appliance CA (`tls/`) | Restored, except the host's own files below |
| Grafana's database | Grafana's users, dashboards and settings, copied with SQLite's online backup | Restored |
| The key-encryption key (KEK) | Opens the secret store. On the host it is sealed with `systemd-creds` and can only be opened there; the backup carries it in the clear, inside the encrypted archive, so the backup restores onto another host. | Sealed again for this host |

Never in a backup: Prometheus metrics, the sealed copy of the key, sign-in sessions, and what
describes the host's installed software (`/var/lib/easyopen5gs/open5gs-build`, `open5gs-version`,
`build/`, `observability-installed`): the software comes from `install.sh`, not from a backup.

> [!IMPORTANT]
> A full backup holds every secret EasyOpen5GS has: every subscriber's K and OPc, the SUCI private
> keys, the core CA's private key, the KEK. Anyone with the file and the passphrase has all of
> them. Keep the passphrase in a password manager, apart from the file, and keep downloaded backups
> as safe as the host itself.

### Options

| Option | Default | What it does |
|---|---|---|
| Include job logs and Overview trends | Off | Each job's step lines and file changes (`job_events`, `job_files`) and the Overview's minute samples (`overview_samples`) are often most of the database, and a restore rarely needs them. When off, those tables are backed up empty: the job list keeps its entries without their logs and the trends start again. The audit log, the plan versions and the configuration history are always included. |
| Passphrase | none | At least 12 characters. **Generate** makes a random one (30 characters, about 148 bits) to copy into your password manager. The backup can't be made until you confirm you saved it: EasyOpen5GS does not keep it, and nothing can open the backup without it. |

### Settings

| Setting | Default | What it does |
|---|---|---|
| Full backups to keep | 5 | When a new full backup is made, older ones beyond this many are deleted from the host. 0 keeps all. Safety copies made before a restore don't count: the last two are kept. |
| Largest upload (MB) | 2048 | The largest backup file the web UI accepts for a restore. The host also needs about eight times the file's size free to verify it. |

## Where backups are kept

Backups are stored on the host in `/var/lib/easyopen5gs-backups`, readable by root only, and listed
with their size, what they hold (subscribers, users, SUCI keys, files) and the SHA-256 of the file
(to check a downloaded copy with `sha256sum`). **Download** a copy to keep it off the host: a backup
on the host doesn't survive losing the host.

Backups that only exist on an off-host target can be downloaded too: open **Backups on the target**
in **Scheduled backups** and **Download** the file; it is streamed from the target, still
encrypted. Use **Upload and restore…** with it. Downloads, uploads, previews and restores each
leave an entry in the audit log (`backup.download`, `backup.upload`, `backup.inspect`,
`backup.restore`).

The file format is open: a gzip-compressed tar, encrypted with [age](https://age-encryption.org)
to your passphrase (scrypt), or for scheduled backups to an age public key.
`age -d backup.easyopen5gs-backup | tar -tz` lists it on any machine (`age -d -i identity.txt ...`
for a key). Inside, `manifest.json` comes first and describes the contents; `SHA256SUMS` comes last
and every file is checked against it when a backup is read. A backup from a newer format is
refused.

## Scheduled and off-host backups

Under **Backup & restore → Schedules and encryption**, EasyOpen5GS makes full backups on a
schedule, with nobody present, and copies them to places off the host. The job of each run is on
the [Jobs page](/jobs).

### Schedule

A switch, **Daily** or **Weekly** (and the weekday), and a time on the host's clock (its time zone
is shown on the page). Job logs can be included, as for a manual backup. Choose which targets the
backup is copied to; with none, backups stay on the host (and **Full backups to keep** applies).

A schedule that is switched on never runs for a time that has already passed. If EasyOpen5GS was
down at the scheduled time, the backup is made once when it starts again; a restart never makes the
same backup twice. **Run now** makes one at once with the same settings. A failed run waits for the
next scheduled time; the page shows it.

### Encryption without a person

| Mode | How it works | Choose it when |
|---|---|---|
| **Stored passphrase** | You enter a passphrase once. EasyOpen5GS keeps it in its secret store (sealed with the host's key), shows only that one is stored, and uses it for every scheduled backup. It can't be read back from the web UI or the API. | You want the simplest set-up and the host can be trusted with its own backups. Anyone with root on the host can read the passphrase. |
| **Age public key** | You give EasyOpen5GS a public key (`age1...`). Backups are encrypted to it, so the host can make them but **can't open them**. The identity file (the secret key) stays with you. **Generate a key pair** makes one (or `easyopen5gsctl backup keygen`, or `age-keygen`). | An attacker with the host must not be able to read older backups. |

> [!IMPORTANT]
> Keep a copy of the passphrase (or the identity file) away from this host. The stored passphrase
> is lost with the host, and a backup made to an age public key can't be opened by anyone without
> its identity file.

To restore a backup made to a public key, give the identity file where a passphrase is asked for
(**Age identity file** in the restore dialog, or `easyopen5gsctl backup restore --identity-file FILE`).

### Targets

| Type | Fields | Notes |
|---|---|---|
| **SFTP** | Server, port, account, remote directory, login by an SSH key EasyOpen5GS generates or by a password | Fetch the server's host key, compare its fingerprint with the server's own (`ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`) and accept it: EasyOpen5GS only connects to the pinned key and stops if it changes. For key login, add the shown line to the account's `authorized_keys`; the account can be limited to SFTP. |
| **S3-compatible** | Endpoint, bucket, folder (prefix), region, path-style, access key, secret key | AWS S3, MinIO, Ceph, Backblaze B2 and others. MinIO and most self-hosted stores need **path-style**. The secret key is write-only. **Download each upload again** checks the SHA-256 of the object; turn it off to save traffic (the size and the server's checksum are still checked). |
| **Local or mounted path** | Directory | A folder on this host, for example a mounted NFS share or USB disk. The agent writes there as root. System directories and the host's own backup directory are refused. |

Every target has **Full backups to keep**: after each verified upload, this host's older backups
beyond that many are deleted from the target (other hosts' files and anything not named like an
EasyOpen5GS backup are never touched; 0 keeps all). **Test connection** logs in, writes, lists and
deletes a small file. Passwords, SSH keys and secret keys are kept in the secret store and are
write-only: leave a field empty when editing to keep the stored value.

Each copy is checked before it counts: its size and SHA-256 are compared with the backup's, read
back from the target. A copy that doesn't match is deleted and the upload fails. One target failing
doesn't stop the others; the run is marked failed, and **Recent runs**, the job and the audit log
say which target and why.

## Restoring a full backup

Open **Restore…** beside a stored backup, or **Upload and restore…** for a file, and enter the
passphrase (or choose **Age identity file**). The backup is decrypted and every checksum verified
before anything changes. The preview then shows:

- when, where and by which EasyOpen5GS version and core build it was made, and whether it is this
  machine;
- **what changes on this host**: for subscribers, profiles, users, API tokens, SUCI keys, secrets,
  plan versions and audit entries, the count on this host now and after the restore; how many files
  are added, replaced, already identical, kept as this host has them or removed (with the list); the services
  restarted for their restored configuration;
- what the backup holds, and for each item whether it is restored or this host's own is kept;
- warnings: another host, another version or core build, missing addresses, job logs not included.

Type the host's name to confirm, and **Restore this backup**. Then:

1. **Safety copy.** The host is backed up as it is, encrypted with the same passphrase (or to the
   identity's public key), named `...-pre-restore.easyopen5gs-backup`. If that fails, nothing
   changes.
2. **Stop.** easyopen5gs-api, every Open5GS network function and Grafana stop: UEs lose service and
   radios disconnect for a few minutes. MariaDB, MongoDB, BIND, the network and the firewall keep
   running.
3. **Restore.** EasyOpen5GS's database, then the subscriber database, then the files and Grafana's
   database are replaced with the backup's, and the KEK is sealed again with `systemd-creds` for
   this host. Files already identical are left alone, and other files the backup lacks stay, except
   in `/etc/open5gs/hnet`: the key file of a SUCI key made after the backup is removed, so no
   private key outlives its key. Services whose configuration changed (MongoDB, Chrony, BIND,
   Prometheus) restart.
4. **Start**, then **redeploy**: when easyopen5gs-api starts on the restored database it redeploys
   the restored core plan through the usual render, validate and apply steps (a normal deployment
   job, **Redeploy the restored core plan**): every NF's file is rendered again with your hand edits
   merged in, the SUCI key files are written from the restored secret store, and the network
   functions restart. The configuration watcher starts only after that.
5. **Sign in again.** Every session ends; the users are the backup's.

The page you started from follows the restore without a sign-in (easyopen5gs-api restarts during
it) and shows each step. The last restore stays on the **Backup & restore** section.

### Mock restore

Under the preview, **Mock Restore** lists every item a restore would write, with nothing restored:
each file the backup holds against the live file, the subscribers (one block per IMSI, sorted), the
other MongoDB collections, the EasyOpen5GS database in groups (users and roles, API tokens,
settings, core plan versions, the secret store, links, jobs, the audit log), Grafana's database and
the encryption key. Columns: **Item**, **Kind**, **Status** and **Summary**. Status is **Added** (in
the backup, not on this host), **Removed** (on this host, not in the backup: the restore deletes
it, as with a SUCI key file the backup lacks), **Changed**, **Kept** (the restore keeps this
host's own: listen address, firewall, network records) or **Unchanged**. Only changed, added and
removed items show until you turn on **Show All**.

Click an item for a read-only side-by-side diff: **Now** on the left, **Backup** on the right. The
host's databases are only read (a fresh dump made the way a backup is made is parsed and thrown
away, never loaded anywhere). Secrets never show: a key, password, hash, token, K or OPc is
replaced by `«secret 1a2b3c4d»`, the start of a keyed hash made for this preview and held only in
memory, so a changed secret differs and an unchanged one is equal. A certificate shows its subject,
names, expiry and public-key pin; a key file only its type and fingerprint. Each side shows at most
1 MiB, and a binary file only its size and sha256. The API is
`GET /backups/full/inspect/{stage}/items` and `.../items/{id}` (the id URL-escaped); it needs
`backup.full`.

### On a new host

1. Install EasyOpen5GS there with the release's `install.sh` (it builds and stamps the core
   software; a restore is refused until the build stamp exists).
2. Give it the old host's addresses, or plan new ones.
3. Sign in, open System, **Backup & restore**, **Upload and restore…** (or, as root, `easyopen5gsctl
   backup restore`).
4. The redeploy puts the plan's addresses on this host (an L2 N3 address on the management
   interface, say). That is a risky network change, so it waits for **Keep**: the restore page
   says so with the deadline (3 minutes). Sign in, open the [Network page](/network) and keep it,
   or it is rolled back and the redeploy fails (deploy again from Core setup).
5. Review the Network page: the backup's own network settings wait there to be loaded or
   dismissed.

### What stays as this host has it

A restore never changes the host's network: a wrong address could cut it off. These are kept:

- the network settings (interfaces, addresses, routes, dynamic routing). If the backup's differ,
  the [Network page](/network) shows them with **Load into the editor**: review and apply them like
  any change, with the automatic rollback, or **Dismiss** them;
- the web UI's listen address (`/etc/easyopen5gs/easyopen5gs.yaml`) and the firewall rules
  (`/etc/easyopen5gs/firewall.nft`, regenerated);
- the records of this host's own network changes (`/var/lib/easyopen5gs/net`);
- the installed software and its stamps.

On another host, the core plan may use addresses this host lacks: the redeploy then fails its
checks and nothing is applied. Add the addresses (Network page) or change the plan, and deploy again
from Core setup. A redeploy that needs a risky network change waits for **Keep** on the Network
page as usual. The web UI's certificate is the backup's too: if this host's name or address
differs, issue a new one under System, **Certificate**.

### If something goes wrong

- The restore stops at the failing step and starts the services it stopped. Restore the safety copy
  to go back.
- **Restored; redeploy failed**: the data is back but the plan didn't pass its checks on this host.
  Sign in, open the job for the reason, fix it and deploy again from Core setup.
- A different EasyOpen5GS version: the restored database is brought up to this version when
  easyopen5gs-api starts. Restore onto the same or a newer version, not an older one.

## From the command line

`easyopen5gsctl backup` does the same as root on the host, also on a fresh install before any
administrator exists:

```sh
# make a full backup (asks for the passphrase twice)
sudo easyopen5gsctl backup create
sudo easyopen5gsctl backup create --include-history --passphrase-file /root/backup.pass

# decrypt a backup and verify every checksum, and show what it holds
sudo easyopen5gsctl backup inspect /var/lib/easyopen5gs-backups/easyopen5gs-core1-20261217T120000Z.easyopen5gs-backup

# restore: a file, or a stored backup's name; asks for the host's name to confirm
sudo easyopen5gsctl backup restore ./easyopen5gs-core1-20261217T120000Z.easyopen5gs-backup

# a backup made on a schedule to an age public key: open it with the identity file
sudo easyopen5gsctl backup restore --identity-file ./easyopen5gs-backup.age-identity.txt FILE

# make an age key pair (the public key goes into the schedule)
easyopen5gsctl backup keygen --output ./easyopen5gs-backup.age-identity.txt
```

`--passphrase-file` reads the passphrase from the first line of a file (mode 600), for scripts;
without it the passphrase is asked for on the terminal. `--identity-file` reads an age identity
file instead. `--confirm-hostname` confirms a restore without the question.

## Best practices

- **Back up before big changes** (an upgrade, a new core plan, a bulk subscriber import) and
  download the backup.
- **Keep copies off the host**, and check one now and then with `easyopen5gsctl backup inspect`.
- **Store the passphrase apart from the backups.** A lost passphrase means a lost backup.
- **Schedule a backup and copy it off the host**, and test a restore from one of those copies now
  and then, ideally on a spare host.

## See also

- [SUCI keys](/docs/operations/suci-keys)
- [Configuration and deploy](/docs/operations/configuration-and-deploy)
- [Changes and rollback](/docs/network/changes-and-rollback)
- [Security best practices](/docs/operations/security-best-practices)
- [Audit log](/docs/operations/audit)
