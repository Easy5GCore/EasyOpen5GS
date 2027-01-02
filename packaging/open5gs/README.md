# The core build: Open5GS from EasyCore-gOpen5GS, at a pinned commit

EasyOpen5GS no longer installs Open5GS from `ppa:open5gs/latest`. The installer
builds the core on the target, once per version, from **one pinned commit of
one git repository**, and installs it under EasyOpen5GS's own paths. The source
is [EasyCore-gOpen5GS](https://github.com/Easy5GCore/EasyCore-gOpen5GS), the
EasyCore fork of EasyCore-gOpen5GS (itself an Open5GS 2.8 fork), and EasyOpen5GS builds
from no other repository. Its `main` branch carries the four fixes EasyIMS VoWiFi needs and the
PPA lacks:

1. the last E-UTRAN PDN connection may hand over to WLAN;
2. a WLAN to E-UTRAN handover keeps the UE's IPv4 address;
3. a Delete Bearer Response for the default bearer releases the session even
   without the LBI;
4. the PCRF keeps a Framed-IP binding that belongs to another Gx session.

The decision and the alternatives are in
[ADR-0033](../../docs/decisions/0033-core-built-from-pinned-source.md).
The precedent is EasyIMS: the appliance owns every component, and anything
compiled is compiled by the installer on the target from pinned sources
(EasyIMS ADR-0024, `packaging/kamailio`).

## Files

| File | What it is |
|---|---|
| `source.env` | **The pin**: `SOURCE_NAME`, `SOURCE_REPO`, `SOURCE_REF` (a full commit sha) and `PROFILE`. |
| `mirrors.env` | **Where the subprojects come from**: the Easy5GCore mirrors of freeDiameter and prometheus-client-c. Transport only (the commit is the profile's pin and is checked), so it is not part of the build ID. |
| `profiles/<name>.env` | **The distribution profile**: everything specific to the fork. That is the daemon file names, the layout below the install root, the meson options, the subproject pins, the Ubuntu build dependencies, the fixes the daemons must contain, and per-NF systemd drop-ins. |
| `patches/` | Optional hotfixes on top of the pin (empty today; see its README). |
| `install-open5gs.sh` | Builds, installs, migrates and restarts. Run by `install.sh`; also runs standalone. |
| `systemd/` | Our units: `open5gs-<nf>d.service` for the 16 NFs, plus `easyopen5gs-dns-ready` and `easyopen5gs-mongo-ready`. |
| `dns-ready`, `mongo-ready` | The readiness checks those two units run (installed to `/usr/lib/easyopen5gs/`). |
| `diameter-cert` | `diameter-cert NF IDENTITY`: issues the NF's freeDiameter certificate for its Diameter Identity from the core CA. Installed to `/usr/lib/easyopen5gs/`; the core deployment runs it. |

## What stays the same, whatever the source

EasyOpen5GS and the operator keep the following, so a different fork or a pin
bump changes nothing else:

| What | Where |
|---|---|
| Units | `open5gs-<nf>d.service` (amf, ausf, bsf, hss, mme, nrf, nssf, pcf, pcrf, scp, sgwc, sgwu, smf, udm, udr, upf; no SEPP, no EIR) |
| Configuration | `/etc/open5gs/<nf>.yaml` and `/etc/freeDiameter/<nf>.conf`, passed with `-c` |
| TLS, SUCI keys | `/etc/open5gs/tls/`, `/etc/open5gs/hnet/` |
| Logs | `/var/log/open5gs/<nf>.log` (rotated daily, 14 kept) |
| Account | `open5gs:open5gs` |
| Daemons | `/usr/lib/easyopen5gs/open5gs/bin/open5gs-<nf>d`, also on the PATH as `/usr/bin/open5gs-<nf>d` |
| freeDiameter extensions | `/usr/lib/easyopen5gs/open5gs/lib/freeDiameter/*.fdx` |
| Build stamp | `/var/lib/easyopen5gs/open5gs-build` (and `open5gs-version`, the one-line display string) |

`/usr/lib/easyopen5gs/open5gs` is a symlink to the active build,
`/usr/lib/easyopen5gs/open5gs-builds/<sha12>-<inputs8>/`. The previous build
is kept next to it. EasyCore-gOpen5GS names its daemons `easycore-<nf>d`, and the
build adds `open5gs-<nf>d` links to them. The daemons find their libraries
through a DT_RPATH to `/usr/lib/easyopen5gs/open5gs/lib`. Nothing goes into
the global library path, so the build's `libogs*`, `libfdcore` and
`libfdproto` never clash with another copy (Ubuntu's freediameter packages,
or the PPA's during a migration). The build checks with `ldd` that every
daemon resolves them from the build.

## The build

`install-open5gs.sh` (as root; `--test` also runs the source's `unit` test
suite, and `--force` rebuilds):

1. **Up to date?** The inputs are `source.env`, the profile, `patches/` and
   the script's build schema. If the build of these inputs exists and every
   file matches its checksum in `BUILD_INFO`, nothing is built. Re-running
   `install.sh` therefore costs seconds.
2. **Build dependencies**: installs the profile's `BUILD_DEPS` from Ubuntu
   26.04 and removes, after the build, the packages this run added. The
   shared libraries the daemons link are marked as manually installed and
   kept.
3. **Source**: `git fetch --depth 1` of exactly `SOURCE_REF`, then a check
   that `HEAD` is that commit.
4. **Subprojects**: the meson wraps point at moving branches, so the build
   fetches the profile's pinned commits (freeDiameter, prometheus-client-c)
   itself, from the Easy5GCore mirrors in `mirrors.env`, checks each commit,
   and runs meson with `--wrap-mode=nodownload`. `BUILD_INFO` records where
   each one came from (`subproject_sources`).
5. **Patches**: `git apply --check`, then `git apply`. A patch the source
   already contains is skipped.
6. **meson/ninja**: a release build, with prefix `/usr/lib/easyopen5gs/open5gs`,
   sysconfdir `/etc` and localstatedir `/var`. It uses up to one job per CPU,
   bounded by about 1.2 GB of memory per job. Then `meson install --strip`
   into a staging directory, so the build never writes to `/etc`.
7. **Checks**: every NF daemon exists, the freeDiameter extensions exist, and
   each `REQUIRED_STRINGS` entry (the four fixes' log messages) is in its
   daemon. Every daemon resolves its libraries from the build.
8. **Activate**: the build moves to `open5gs-builds/<id>`. The
   `open5gs` link switches atomically. The NFs that were running are
   restarted once.

The script also sets up the host every time it runs. Each step is
idempotent:
- the `open5gs` account and `/var/log/open5gs`;
- the core TLS CA (`/etc/open5gs/tls/ca.key`, root only), and a
  certificate per NF that it signed (named `<nf>.localdomain` until the
  deployment issues the Identity's), and
  `/etc/open5gs/hnet` (root:open5gs, 0750) for the SUCI keys the agent
  generates at deploy (no sample keys are installed);
- `/etc/open5gs/pkg-default` and `/etc/freeDiameter/pkg-default` (the
  build's stock configuration, for reference);
- the units, the readiness helpers, the profile's drop-ins and
  `/etc/logrotate.d/open5gs`.

Measured on a 4-vCPU, 8 GB VM (Ubuntu 26.04): see "Measured" below.
The stamp, `/var/lib/easyopen5gs/open5gs-build` (0644, `key=value`),
holds the keys below. The agent and the API read it; the web UI shows
"Core build: EasyCore-gOpen5GS @ <sha12>".

| Key | Example |
|---|---|
| `source_name` | EasyCore-gOpen5GS |
| `source_repo` | https://github.com/Easy5GCore/EasyCore-gOpen5GS |
| `source_ref` | the full sha |
| `version` | 2.8.0 (meson project version) |
| `profile` | easycore |
| `build_id` | `<sha12>-<inputs8>` |
| `inputs` | the inputs hash |
| `subprojects` | the pinned subproject commits |
| `patches` | the patches applied |
| `built` | the build time (UTC) |
| `build_seconds` | how long the build took |
| `prefix` | `/usr/lib/easyopen5gs/open5gs` |
| `bin_dir` | `/usr/lib/easyopen5gs/open5gs/bin` |
| `fd_ext_dir` | `/usr/lib/easyopen5gs/open5gs/lib/freeDiameter` |

`/var/lib/easyopen5gs/open5gs-version` is the one-line display string:
`EasyCore-gOpen5GS 2.8.0 @ 2c5579575ce6`.

## Readiness units

- **`easyopen5gs-dns-ready`**: every NF has `Wants`/`After` on it. It waits up
  to 60 s until the names in the configuration resolve through the system
  resolver (the appliance's BIND), since an NF whose peer's FQDN does not
  resolve aborts. The names are every `*.3gppnetwork.org` in
  `/etc/open5gs/*.yaml` and `/etc/freeDiameter/*.conf`, except on Realm
  lines. When `/etc/easyopen5gs/dns-ready.names` exists, its lines are used
  instead.
- **`easyopen5gs-mongo-ready`**: the HSS, PCRF, PCF and UDR have
  `Requires`/`After` on it. It waits up to 120 s until MongoDB answers a
  ping on the configured `db_uri`. Those NFs exit with status 0 when the
  database is not there yet.

Both stay active once satisfied (`RemainAfterExit`). The core deployment
restarts `easyopen5gs-dns-ready` after a BIND change and checks that it is
active. `dns-ready` fails after its timeout, so its state is a real verdict;
the NFs only `Want` it and start anyway. `mongo-ready` gives up after its
timeout without failing (with a warning in the journal), so its `Requires`
never blocks an NF. The NF units use `Restart=always`, `RestartSec=3` and
`StartLimitIntervalSec=0`, so systemd keeps starting an NF until its peers
are there.

## Diameter certificates

freeDiameter refuses to start when its certificate's owner is not its
Diameter Identity ("TLS: The certificate owner does not match the
hostname"). Identities are 3GPP FQDNs that depend on the PLMN, so the
installer cannot issue the final certificates. Instead:

- `install-open5gs.sh` makes a per-host core CA once.
- The core deployment runs
  `/usr/lib/easyopen5gs/diameter-cert <nf> <identity>` for the MME, HSS, SMF
  and PCRF. The helper prints `kept` when the certificate already chains to
  the core CA and names the Identity. Otherwise it issues a new key and
  certificate (CN and subjectAltName DNS = the Identity, 10 years) and
  prints `issued`.
- A host migrated from the Ubuntu packages has their public sample CA. It
  gets its own CA, and its certificates are issued again under the same
  names.

## The fork's rename (globex5gs to easycore)

The fork's technical names changed with its pin: the profile is `easycore` (was `globex5gs`), its daemons
are `easycore-<nf>d` (linked as `open5gs-<nf>d`), its stock configuration is staged under `etc/easycore`, its
metrics are `easycore_*` (were `globex5gs_*`) and its worker threads `ecg-fwd-N` and `ecg-relay-N` (were
`glbx-*`). The installed names a node uses do not change: units, `/etc/open5gs`, `/var/log/open5gs` and the
`open5gs` account stay. On a pin bump to a commit with the new names, `source.env` and the profile move
together (one build), the NFs restart once on the new build, and the installer stops and disables any
`globex5gs-*` unit left from a package or hand install of the fork. Metrics history under the old names stays
in Prometheus; the dashboards use the new names from the restart on. To go back, use the previous build
(Rollback); a build from an old pin needs the old profile name, which that pin's own tree carries.

## Upgrading the core (pin bump)

New fixes land as commits on EasyCore-gOpen5GS `main`. Globex5GS releases are merged
from `globex-main` into `main`. To take them:

1. Set `SOURCE_REF` in `source.env` to the new full sha of `main`
   (`gh api repos/Easy5GCore/EasyCore-gOpen5GS/commits/main --jq .sha`).
2. Ship it as an EasyOpen5GS release (or copy `packaging/open5gs` to the
   host), and run `install.sh` (or `install-open5gs.sh`).

The NFs keep running on the old build while the new one compiles. Each
running NF is then restarted once on the new build. The stamp records the
new sha, and the web UI shows "Core build: EasyCore-gOpen5GS @ <sha12>".

**Switching to another fork** is the same three lines in `source.env`
(`SOURCE_REPO`, `SOURCE_REF`, `PROFILE`), plus a profile for that fork (copy
`profiles/easycore.env` and adjust the names and layout).

## Rollback

The previous build stays in `/usr/lib/easyopen5gs/open5gs-builds/`. To go
back:

```
sudo ln -sfn /usr/lib/easyopen5gs/open5gs-builds/<previous id> /usr/lib/easyopen5gs/open5gs.new
sudo mv -Tf /usr/lib/easyopen5gs/open5gs.new /usr/lib/easyopen5gs/open5gs
sudo systemctl restart 'open5gs-*d.service'
```

Then restore the previous `SOURCE_REF` in `source.env`. The next
`install.sh` run finds that build intact and only re-points the stamp; it
does not rebuild.

## Moving a host off the Open5GS Ubuntu packages

On a host installed from `ppa:open5gs/latest`, `install-open5gs.sh` runs the
steps below. The NFs are down for one restart only.

1. It builds and activates the new build while the PPA's daemons keep
   running.
2. It installs our units to `/etc/systemd/system`, where they shadow the
   packages' units.
3. It removes the packages with `apt-get remove`, never purge (a purge
   deletes `/etc/open5gs`, the logs and the TUN device). A `policy-rc.d`
   guard keeps the services running through the removal.
4. It deletes the PPA's apt source.
5. It re-enables the NFs that were enabled, now on our unit files, and
   restarts each NF that was running.

Configuration rendered for the packages names the packages' freeDiameter
extension directory. The script links
`/usr/lib/x86_64-linux-gnu/freeDiameter` to the build's directory, so that
configuration keeps loading until EasyOpen5GS renders the core again with
the build's path (`fd_ext_dir` in the stamp). The packages' configuration
files, TLS certificates and SUCI keys stay where they are. `pkg-default` is replaced by the build's stock configuration.
MongoDB stays installed from MongoDB's own repository.

## Tests

`install-open5gs.sh --test` runs the source's `unit` suite: core, crypt,
sctp, unit, ausf-unit, udm-unit and upf-unit. The handover and VoLTE
integration suites (`non3gpp`, `volte`) need MongoDB and run the NFs in
place. They are run by hand from a kept build tree; see "Measured".

## Measured

On a test host (4 vCPU, 8 GB, Ubuntu 26.04.1), 2026-12-17,
EasyCore-gOpen5GS `c3315f995e64`:

| | |
|---|---|
| First build, standalone, with `--test` | 5 min 50 s wall. Includes the build dependencies (installed and removed again), the fetch, 4,732 ninja steps and the unit suite (7 of 7 passed). |
| Moving a running PPA host | 5 min 55 s. The NFs kept running through the build and were down only for one restart. |
| Full `install.sh` on a fresh host | 8 min 01 s, core build included. The whole appliance then uses 6.8 GB of `/`, starting from 2.2 GB for the OS. |
| Rerun with nothing to do | 6 s |
| Installed build | 26 MB |
| Peak extra disk during the build | about 1.0 GB, freed after the build |
| Peak memory of a compile job | about 0.4 GB |

The four VoWiFi log messages are each present once in `open5gs-smfd` and
`open5gs-pcrfd`. A core deployed through the API (L2, 4G+5G) ran all 16 NFs
on the build, with no restarts. S6a (MME–HSS) and Gx (SMF–PCRF) came up
CONNECTED, and PFCP associated.

The source's integration suites also passed, run by hand in a private
network namespace with a scratch mongod (the fork's
`docs/easycore/run-baseline-tests.sh` set-up):
- `non3gpp` (the ePDG, i.e. S2b/WLAN, test);
- `volte` (bearer, session, simple, rx, video and cx tests). These cover the
  SMF and PCRF paths the fixes touch. Every daemon resolves `libogs*`, `libfdcore`, `libfdproto`
and `libprom` from the build (DT_RPATH).
