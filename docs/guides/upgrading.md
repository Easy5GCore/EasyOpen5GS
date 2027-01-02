# Upgrade and roll back

How to move an EasyOpen5GS host to a new release, what the upgrade restarts, and how to go back. The
installer's behaviour is also summarised in the [installation guide](installation.md#upgrading).

## Upgrade

The way to upgrade is **by API**: push the release to the node and start the install
([Upgrade by API](upgrade.md)). EasyManager does it for you, standby first, and the node needs no
shell:

```sh
curl -sk -H "Authorization: Bearer $TOKEN" -H "X-Release-SHA256: $(sha256sum easyopen5gs-<version>-linux-amd64.tar.gz | cut -d' ' -f1)" \
  -H "Content-Type: application/gzip" --data-binary @easyopen5gs-<version>-linux-amd64.tar.gz https://NODE:8443/api/v1/system/releases
curl -sk -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"version": "<version>"}' https://NODE:8443/api/v1/system/upgrade        # 202 {job_id}
curl -sk -H "Authorization: Bearer $TOKEN" https://NODE:8443/api/v1/system/upgrade   # progress
```

The release is checked (signature, sha256, every file) before anything is unpacked, a local safety
backup is taken, and a release that does not come up healthy is rolled back by the node itself.

## Break-glass: install over SSH

Use this only when the node's API cannot be reached (it is down, or nothing can sign in):

1. Back up first if the core is in use: `sudo easyopen5gsctl backup create` (see
   [Backups](installation.md#backups)). Keep the file and its passphrase off the host.
2. Download the new `easyopen5gs-<version>-linux-amd64.tar.gz` and `SHA256SUMS` from
   [GitHub Releases](https://github.com/Easy5GCore/EasyOpen5GS/releases) and check them:

   ```sh
   sha256sum --check --ignore-missing SHA256SUMS
   ```

3. Extract and run the installer again:

   ```sh
   tar -xzf easyopen5gs-<version>-linux-amd64.tar.gz
   cd easyopen5gs-<version>-linux-amd64
   sudo ./install.sh --yes --upgrade
   ```

   `--upgrade` refuses a host with no EasyOpen5GS on it. Add `--offline` to use only what the release
   carries (an `OFFLINE=1` release).

The configuration, the database, the encryption key and a deployed core are kept. Database
migrations run when the API starts. On a node of a pair the installer puts the pair in maintenance
mode for the upgrade; upgrade the standby first and do not leave the pair half upgraded.

## What an upgrade restarts

| Release changes | Restarted | Effect |
|---|---|---|
| Only the application | `easyopen5gs-api` and `easyopen5gs-agent` | The GUI and API are unavailable for a few seconds. The network functions keep running; phones and data sessions are not affected. |
| The core pin (`packaging/open5gs/source.env`) | The API and agent, **and every running network function**, once each, after the installer rebuilds the core | Phones lose their attachment and attach again. **Toggle airplane mode on the phones** if they do not come back. Plan a maintenance window. |

A release that changes a kernel setting in `/etc/sysctl.d/90-easyopen5gs.conf` applies it when you
deploy the core (deploying runs `systemd-sysctl` before it starts the network functions), but a
socket keeps the values it was created with. Sockets are only recreated when the function restarts,
so restart `open5gs-mmed` and `open5gs-amfd` once to pick up the SCTP path-MTU probing setting
(`net.sctp.plpmtud_probe_interval`) added in this release. The upgrade never restarts them for you.

The release notes say when the core pin changed. You can also compare `packaging/open5gs/source.env`
in the new tarball with the one on the host.

## Roll back

By API: `POST /system/upgrade/rollback` reinstalls the previous release ([Upgrade by API](upgrade.md#rollback)).
By hand (break-glass): database migrations only go forward, so going back to an older release means going back to the data
from before the upgrade too:

1. Install the old release's tarball (checked against its `SHA256SUMS`) with `sudo ./install.sh --yes`.
   If the core pin differs, this rebuilds the older core and restarts every network function, with the
   same airplane-mode toggle on the phones.
2. Restore the backup from step 1 of the upgrade: `sudo easyopen5gsctl backup restore FILE`.
3. Open the core page and review and deploy the configuration again if it shows differences.

If the new release only misbehaves and the data is fine, installing the old tarball without the
restore can work when the release notes list no database migration. When in doubt, restore.

## OS updates

Ubuntu's own automatic updates (`unattended-upgrades`, run daily by `apt-daily-upgrade.timer`) stay on:
security fixes install by themselves. What EasyOpen5GS changes is what happens after an update, because a
restart of MongoDB or the network functions drops every attached phone.

- **No automatic restarts.** `install.sh` drops `/etc/needrestart/conf.d/50-easyopen5gs.conf`. It sets
  needrestart to list-only (`$nrconf{restart} = 'l'`), and also lists the units EasyOpen5GS owns
  (`open5gs-*`, `mongod`, `mariadb`, `chrony`, BIND, FRR, the monitoring stack, `easyopen5gs-*`) in
  `override_rc`, so they are never restarted even if someone later switches needrestart to automatic mode.
- **No automatic reboots.** `/etc/apt/apt.conf.d/52easyopen5gs-os-updates` sets
  `Unattended-Upgrade::Automatic-Reboot "false"`. Ubuntu's own files are never edited.
- **Idempotent.** Re-running `install.sh` rewrites both files with the same content. The files are written
  before any package is installed, because apt runs needrestart after every install.

When an update leaves something waiting, **System > Host > Operating system updates** shows it, and the
**Overview** shows a notice. The page runs `needrestart -b -r l` (list only) and reads
`/var/run/reboot-required`, and shows the services running on outdated libraries and why, the kernel that is
installed versus running, and the packages that asked for a reboot. It also warns if the two policy files are
missing or were changed.

**Restart affected services now** restarts the listed services you manage, one by one, databases before the
functions that use them (MongoDB, then NRF/SCP, the data-layer functions, the Diameter functions, the
session functions, then the user plane) and stops at the first failure. It needs `services.control`, asks for
confirmation (every phone drops and must re-attach), runs as a job and is audited as `os.restart`. FRR,
the host network and firewall units and EasyOpen5GS's own services are listed but left out: restart FRR
yourself on Services when dropping OSPF is acceptable; `install.sh` restarts the API and agent. Services
EasyOpen5GS does not manage (dbus, logind) pick up their updates at the next reboot.

**Reboot host** sits in the same card (and beside the pending-reboot notice when a reboot is pending). It needs
the `system.power` permission, which only the admin role holds; without it the button is hidden. The dialog
says why a reboot is pending (or that none is), shows the connected UEs, the active sessions and the connected
eNBs and gNBs, and enables **Reboot now** only after you type `reboot`; a reason is optional. Every UE loses its
data sessions and calls, every eNB and gNB reconnects, and the web UI is unavailable until the host is back,
usually one to two minutes. The API writes the audit entry `os.reboot` (reason and whether a reboot was
pending) and answers first: the root agent then schedules the reboot five seconds out with a transient systemd
unit (`systemd-run --unit=easyopen5gs-reboot --on-active=5s /usr/bin/systemctl reboot`). A second request while
that unit is pending schedules nothing more. The page shows a "Rebooting the host" overlay that polls
`/healthz` every 3 seconds until the host has gone down and come back, then reloads. The host never reboots
by itself. A scheduled maintenance window and alerts for a pending restart are not built yet.

Re-running `install.sh` for an upgrade restarts only the EasyOpen5GS API and agent, never the core's services.
