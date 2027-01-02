---
title: Components
summary: The component pages (every Open5GS function, Diameter, MongoDB, DNS (BIND), Chrony, Prometheus and Grafana) - the file list, the Settings and Advanced views, drafts, review and apply, history, and Chrony's Time view.
order: 5
routes: [/config/$component]
tags: [components, configuration, settings, settings catalog, Advanced, Monaco, editor, autocomplete, Insert option, YAML, freeDiameter, Diameter, MongoDB, mongod, BIND, named, DNS, chrony, time, NTP, NTS, timezone, Prometheus, Grafana, wizard, secret, draft, rebase, review, apply, history, rollback, side-nav]
---

Each item under **Components** in the sidebar opens the page of one piece of software EasyOpen5GS manages: an Open5GS network function, the Diameter configuration, MongoDB, BIND, Chrony, Prometheus or Grafana. The page shows every configuration file of that component, lets you change it setting by setting or as text, and applies the change safely. The life cycle every change goes through (draft, review, apply job, history, rollback) is explained in [Configuration and deploy](/docs/operations/configuration-and-deploy); this guide explains the page itself.

## Concepts

**A component** is one program, or a few that belong together, plus its configuration files and its systemd units (the services systemd runs). For the AMF the component is `/etc/open5gs/amf.yaml` and `open5gs-amfd.service`; for Prometheus it is four files and three units.

**The live files are the truth.** EasyOpen5GS doesn't keep a private copy of the configuration that it renders into files: it reads and edits the files on disk, so a change made over SSH shows up here, and a change made here is a normal edit you can read in the file. Everything you see is parsed from the file as it is (or from your draft of it).

**Two views of one file.** The **Settings** view lists the file's settings as a form. The **Advanced** view is the file itself in a code editor. Both edit the same draft, so you can switch freely.

**The settings catalog.** To show settings that are *not* in the file yet, with their default and an explanation, EasyOpen5GS ships a catalog generated from each project's own source code and documentation: the Open5GS functions (from the EasyCore-gOpen5GS fork EasyOpen5GS installs), freeDiameter, chrony, BIND and MongoDB. Prometheus, Grafana and the small `/etc/default` and resolver files have no catalog: their pages list only the settings already in the file.

**Core setup comes first.** The [Core setup](/core) wizard describes the whole core (PLMN, addresses, which functions run) and renders the functions' files from it. The component pages are for everything else, and for fine-tuning. Values the wizard owns are marked **wizard** (see [Wizard values](#wizard-values)).

## How EasyOpen5GS does it

### The components

| Sidebar name | What it is | Files | Applying restarts or reloads | Checked before apply with |
|---|---|---|---|---|
| **MME**, **AMF** (Access & mobility) | MME: Mobility Management Entity (4G signalling with eNodeBs, the 4G base stations). AMF: Access and Mobility Management Function (5G signalling with gNodeBs, the 5G base stations) | `/etc/open5gs/<nf>.yaml` | `open5gs-<nf>d.service`, restarted | YAML syntax check |
| **SMF**, **UPF**, **SGW-C**, **SGW-U** (Sessions & user plane) | SMF: Session Management Function (the PGW-C, the control part of the 4G PDN Gateway, PDN being Packet Data Network). UPF: User Plane Function (the PGW-U). SGW-C, SGW-U: the 4G Serving Gateway's control and user parts | same | same | same |
| **HSS**, **UDM**, **UDR**, **AUSF**, **PCRF**, **PCF** (Subscriber data & policy) | HSS: Home Subscriber Server (4G). UDM: Unified Data Management, UDR: Unified Data Repository, AUSF: Authentication Server Function (5G). PCRF: Policy and Charging Rules Function (4G), PCF: Policy Control Function (5G) | same | same | same |
| **NRF**, **SCP**, **NSSF**, **BSF** (Service framework) | NRF: Network Repository Function. SCP: Service Communication Proxy. NSSF: Network Slice Selection Function. BSF: Binding Support Function | same | same | same |
| **Diameter** (Diameter & data stores) | The freeDiameter configuration of the four functions that speak Diameter (the 4G signalling protocol for subscriber data and policy) | `/etc/freeDiameter/mme.conf`, `hss.conf`, `pcrf.conf`, `smf.conf` | Only the function that reads the changed file: the MME, HSS, PCRF or SMF, restarted | Nothing |
| **MongoDB** | The subscriber database | `/etc/mongod.conf` | `mongod.service`, restarted | Nothing |
| **DNS (BIND)** (Platform) | The DNS (Domain Name System) server that answers the core's 3GPP (3rd Generation Partnership Project) names, and the host resolver's pointer to it | `/etc/bind/named.conf.options`, `named.conf.local`, the zone files `zones/db.*`, `/etc/systemd/resolved.conf.d/easyopen5gs-dns.conf` | `named.service`, reloaded | `named-checkconf -z` |
| **Chrony** | The time service | `/etc/chrony/chrony.conf`, `conf.d/*.conf`, `sources.d/*.sources` | `chrony.service`, restarted | `chronyd -p` |
| **Prometheus** | The metrics database and two of its exporters | `/etc/prometheus/prometheus.yml`, `/etc/default/prometheus`, `/etc/default/prometheus-node-exporter`, `/etc/default/prometheus-bind-exporter` | `prometheus-node-exporter`, `prometheus-bind-exporter` and `prometheus`, restarted | `promtool check config` |
| **Grafana** | The dashboards | `/etc/grafana/grafana.ini` | `grafana-server.service`, restarted | Nothing |

The YAML check of the function files is syntax only: a key the function doesn't know, or a value it refuses, is found when it starts. The apply job then sees it fail and puts the previous files back.

### What a change affects

Review and apply say what applying will do. The texts per component:

| Component | Applying the change |
|---|---|
| MME | Drops every S1 association (S1: the 4G radio-to-core interface): eNodeBs reconnect and UEs (User Equipment: phones, modems) attach again |
| AMF | Drops every NGAP (NG Application Protocol) association: gNodeBs reconnect and UEs register again |
| SMF | Drops every PDU (Protocol Data Unit) session and 4G default bearer it controls |
| UPF | Interrupts all user traffic until the sessions are rebuilt |
| SGW-C, SGW-U | Drops the 4G bearers they handle; user traffic stops until they are rebuilt |
| HSS, PCRF | Their Diameter peers (the MME; the SMF) disconnect until they reconnect; new attaches wait |
| NRF | Every 5G function registers again; sessions in progress continue |
| SCP, AUSF, UDM, UDR, PCF, NSSF, BSF | Their requests fail or wait for a few seconds |
| Diameter | Restarts the function whose file changed (see its row) |
| MongoDB | Subscriber lookups stop briefly: new attaches and registrations wait |
| DNS (BIND) | BIND reloads its zones; functions resolve names only when they start, so running sessions are not affected |
| Chrony | chrony restarts and re-synchronises the clock; sessions are not affected |
| Prometheus | The dashboards show a gap of a few seconds; the core is not affected |
| Grafana | Open dashboards reload; the core is not affected |

## Using the page

### Title row

- **Title**, for example "AMF (N2)" or "SMF (PGW-C)": the function and the interface or 4G role it stands for.
- **Book icon**: the guides for this page (this one and [Configuration and deploy](/docs/operations/configuration-and-deploy)).
- **Group badge**: `epc` (4G core, the Evolved Packet Core), `5gc` (5G core; the SMF and UPF serve both), `data` (data stores) or `host` (host services). **applying…** shows while a change is being applied.
- Under the title, the configuration directory (`/etc/open5gs`) or the files.
- **Units**: each systemd unit of the component, with a status dot and its state, such as `active (running)`, `idle (not in use)` (stopped and not enabled at boot: this core doesn't use it) or `not installed`. Diameter has no unit of its own.
- **History** opens the component's versions and each file's revisions (see [History and rollback](#history-and-rollback)).

If the component has no files on this host, the page says "No configuration files found": it isn't installed or provisioned yet. The zone files of DNS, for example, appear only after the first core deployment.

### The file list

**Files** on the left lists the component's files, with their count. Files are grouped by directory: files in the component's directory first, then a folder header per sub-directory (`conf.d`, `zones`) or other directory (`/etc/systemd/resolved.conf.d`). Hover a file for its full path.

- A file with a settings form has a code icon; a file that opens only in Advanced has a plain-text icon.
- An **amber dot** marks a file with unapplied changes in the draft.
- An **amber triangle** marks a file changed outside EasyOpen5GS that isn't recorded yet (files are checked every 20 seconds).

The list fits its longest name. Drag its edge to resize it, double-click the edge to fit the names again, or use the arrow keys on the edge; **Collapse the file list** folds it into a narrow rail ("Files · N"). On narrow screens it starts folded and opens over the content. Width and folding are remembered per component in this browser.

### The file toolbar

Above the file: its full path, a **draft** badge when the file has unapplied changes, and **read-only** in Advanced when you may not edit there. **Settings** and **Advanced** are in the page's second navbar, on the left (**Settings** is left out for files without a form, such as zone files). On the right, the bin icon (**Discard this file's draft**) throws away this file's draft at once, without asking; the other files' drafts stay.

If the file was changed outside EasyOpen5GS, a banner says so: the change is recorded as a revision, and EasyOpen5GS never reverts it automatically.

**Stale draft.** If the live file changed after your draft of it was started (typically a core deployment rendered it again), a banner warns that applying the draft as it is would undo that change. **Rebase** puts your edits on top of the current file: it reports which files were rebased, which already had your edits (their draft is dropped), and refuses with "Nothing was changed" when your edits and the new file changed the same lines; then edit the draft in Advanced or discard it. **Discard** drops the file's draft.

## The Settings view

### Toolbar

- **Search** (placeholder "Search *N* settings and their docs…") matches a setting's name, key, value, section, the file's comment on it and its catalog description. When a group's title matches, the whole group is shown.
- **Filter**:

| Option | Shows |
|---|---|
| **All settings** | Everything |
| **Set in this file** | Settings written in the file (on or switched off) |
| **Not set** | Catalog settings the file doesn't have: their default applies (with a catalog only) |
| **Changed from default** | Settings whose value differs from the default (with a catalog only) |
| **Set by Core setup** | Values the wizard writes (only when there are any) |
| **Changed in draft** | Settings your draft changes |

- At the right, the catalog the page uses (for example "chrony 4.8" or the EasyCore-gOpen5GS version); hover it for the upstream sources it was generated from. "Changes go to the draft; nothing is live until you apply."

### Groups

Settings are grouped as the catalog groups them ("Logging", "Capacity limits", "NAS timers"…; NAS is the Non-Access Stratum, the signalling between phone and core), or else by their parent key (YAML), `[section]` (INI files such as `grafana.ini`), "Variables" (`/etc/default` files) or zone (BIND). Each header counts the settings **on**, **off** and **not set**, and shows **changed** when the draft touches it. Groups with nothing switched on start folded; select the header to open it.

### A setting's row

| Part | What it is |
|---|---|
| **Switch** | On: the setting is written in the file. Off: it is commented out (kept in the file as `# key: value`, so the default applies) or not in the file at all. Turning a not-set setting on adds it with the value you typed, else its default, else the first allowed value. A switch that can't be used explains why when you hover it: list items, values inside `{ }` or `[ ]`, empty or multi-line values and settings spanning several lines can only be switched off in Advanced |
| **Name** | The key (for example `global.max.ue`), and under it a one-line summary from the catalog. Select the name for the help panel. **off** follows a commented-out setting |
| **new** | The setting exists only in your draft |
| **wizard** | Core setup writes this value (see below) |
| **restart** | Your draft changes this setting, so applying the draft restarts the service |
| **Value** | A two-button toggle for yes/no settings (true/false, on/off, yes/no), a list for settings with fixed values, a number box (with its unit, such as "seconds" or "count"; red when the number is invalid) or a text box. Enter or leaving the box saves to the draft; Escape cancels. Values shown in blue (decimal numbers, multi-line text) can only be changed in Advanced |
| **Marker** | **default** (green) when the value is the default; **default *value*** when it differs; **not set** when the file doesn't have it, the default applies |
| **L12** | The line in the file; selecting it opens Advanced at that line (**Show in Advanced mode**) |
| **ⓘ** | **Show help** / **Hide help**: the help panel |
| **↗** | **Open the upstream documentation** for this setting |

Changed rows have an amber background. A not-set setting that is set in another file of the component says "set in *file*", with a link to that file.

### The help panel

The description from the catalog, an **Example**, the file's own comment above the setting (**From the file's comments**), and:

| Fact | Meaning |
|---|---|
| **Type** | Text, number, yes/no, list…; "(repeatable)" when it may appear several times, "(secret)" for a password or key |
| **Default** | The value when the setting isn't set ("none" if there is none) |
| **Values** | The allowed values |
| **Unit** | Seconds, bytes, count… |
| **On apply** | **Service restarts**, **Service reloads** or **No restart** |
| **Also named** | Older or alternative names the software also accepts |
| **Source** | Where in the upstream code or documentation the entry comes from |

Settings without catalog documentation say "No documentation for this setting".

### Wizard values

A **wizard** badge marks a value that Core setup writes: the PLMN (Public Land Mobile Network identity: MCC, the mobile country code, and MNC, the mobile network code), TAI (Tracking Area Identity), GUAMI and GUMMEI (the globally unique AMF and MME identifiers), the functions' addresses and ports (SBI, the Service-Based Interface between 5G functions; NGAP; S1AP, the S1 Application Protocol; GTP, the GPRS Tunnelling Protocol; PFCP, the Packet Forwarding Control Protocol; metrics), the NRF and SCP addresses, the network name, the subscriber address pools, DNS and P-CSCF (Proxy Call Session Control Function) addresses, the MTU (Maximum Transmission Unit), the MongoDB address and the freeDiameter file paths. Hover the badge: "Core setup sets this; change it there or it is overwritten the next time the core is deployed", with **Open Core setup**.

You can still change a wizard value here, for a test, but the next core deployment writes the wizard's value back. Change it in Core setup to keep it. **Set by Core setup** in the filter lists them all.

### Secrets

Passwords and keys show a **secret** chip: the file holds only a placeholder (`«secret:…»`) and the real value is stored encrypted and written only when the file is applied; the [Secrets](/secrets) page lists them. **Change** opens a password box with **Save** and **Cancel**. Setting a secret needs `config.advanced`. A secret value can't be empty, longer than 4,096 characters, or contain quotes, backslashes, `«` `»` or control characters (INI files also refuse spaces, `#` and `;`; `/etc/default` files refuse `$`).

### Adding a setting the catalog doesn't list

In YAML, INI and `/etc/default` files you can add keys the catalog doesn't know (not while searching or filtering):

- **Add a key under *parent*** at the end of a group adds a key below that parent (YAML); **Add a setting to [*section*]** in an INI group; **Add a setting** in a `/etc/default` file.
- At the bottom: **Add a top-level key** (YAML) and **Add a section** (INI).
- The form asks for a **name** (in YAML a key or a dotted path such as `parent.key`) and a **value**, then **Add**. A name that looks like a password gets a password box. YAML values are typed by their look: digits become a number, `true`/`false` a yes/no value, anything else text.

New items of a YAML list (a `- item` entry) can't be added here; add them in Advanced. An edit that would change the file's structure (replace a block with a single value, for example) is refused with the reason.

If a file can't be parsed, the view says "This file can't be shown as settings right now" with the parser's error: fix it in Advanced. A file with no settings says "No settings found in this file".

## The Advanced view

The file in Monaco, the code editor of Visual Studio Code, with colours, folding, a minimap, sticky headings and find/replace.

| Files | Language | Help while typing |
|---|---|---|
| Open5GS function files, `mongod.conf` | YAML with the catalog's schema | Key and value completion, hover documentation, problems for unknown keys inside documented blocks and for wrong values, **Format** |
| `prometheus.yml` | YAML | Syntax problems, **Format** |
| freeDiameter, chrony, `named.conf*` | Their own syntax | Directive completion (with type, default and group), allowed values, chrony `server`/`pool` options, freeDiameter `ConnectPeer` parameters, BIND address-match names and the file's own ACLs (access control lists), hover documentation, problems for unknown directives, missing `;` and values not allowed |
| Zone files, `grafana.ini`, resolver and `/etc/default` files | Their syntax | Colours only |

Wherever you type a value, completion also offers the appliance's own 3GPP DNS names (the fully qualified domain names BIND serves for each function, such as `amf.5gc.mnc001.mcc001.3gppnetwork.org`), labelled "EasyOpen5GS DNS name (BIND)". Hovering a secret placeholder explains it.

**Toolbar:**

| Item | What it does |
|---|---|
| Breadcrumb | Where the cursor is in the file; select a part to jump to its line |
| **No problems** / ***N* problems** | The editor's checks; the menu lists each with its line and column. They are hints: they don't stop saving or applying. The component's real checker runs at review |
| **Insert option** (Ctrl+Alt+I) | Search the catalog by name or description and insert a documented option at the cursor; says so if the key is already in the file |
| **Format** (Shift+Alt+F) | Re-indents YAML |
| Search icon | Find and replace (Ctrl+F, Ctrl+H) |
| **Diff vs deployed** | Compares your text with the live file; **Back to editing** returns |

**Saving.** **Save to draft** (or Ctrl/Cmd+S) saves the editor's text to the draft; **Revert edits** drops what you typed since the last save; **unsaved edits** marks pending text. Switching to Settings saves first. Selecting another file drops unsaved text, so save before you switch files. A file can be up to 4 MiB. Editing needs `config.advanced`; without it the editor is **read-only**.

## Draft, review and apply

Every change, from either view, goes into the component's draft, which all users share. The bottom bar shows:

- **Discard draft**: throws the whole draft away after a confirmation ("Discard the whole draft?"); the live files are not touched.
- **Review & apply · *N* files**: opens **Review changes**: the checker's result, what restarts or reloads and what that does, a diff per file, a reason for the audit log, and **Apply & restart**, **Apply & reload** or **Apply**.

Applying runs a job that snapshots the files, writes them, restarts or reloads the units, checks they stay healthy, and restores the previous files if not. All of it is described step by step in [Configuration and deploy](/docs/operations/configuration-and-deploy#review-apply).

## History and rollback

**History** has two sections: **Component versions** (every version of all the component's files together: GUI edit, Core deploy, Rollback, Changed outside EasyOpen5GS, First seen, Package upgrade) and one named after the selected file (its revisions, each with a diff against the live file). From a version or revision: **Roll back the component to this version**, **Roll back to this version** (one file), or **Open in draft** to edit an old revision before applying it. A rollback is validated, applied by the same job and recorded as a new version. See [Version history and rollback](/docs/operations/configuration-and-deploy#version-history-and-rollback).

## Chrony: the Time view

The Chrony page (Settings, Chrony) has a second navbar with **Time**, **Status**, **Settings** and, under **Configuration Files**, **Directives** and **Advanced**. **Time** is a simple form for the host clock; **Status** shows what chrony measures; **Settings** edits every chrony directive; **Configuration Files** shows the usual file list, with each file's directives as a form (**Directives**) or as text (**Advanced**). Each is described below. Accurate time matters in a core: 4G and 5G authentication checks a sequence number (SQN) that depends on it, and so do TLS (Transport Layer Security) certificates, logs and charging records.

**Clock card:**

| Item | Meaning |
|---|---|
| **Host time** | The host's clock now, and the date |
| **Timezone**, **Change** | The host's timezone (search by city, region or country, or pick **UTC**, Coordinated Universal Time, or the browser's). **It is the time zone phones show** (see below). Logs, configurations and Open5GS use UTC either way |
| **Synchronized** / **Not synchronized** / **chrony is stopped** | Whether chrony keeps the clock on a time server |
| **Sync now** | Measures every server now and steps the clock to them at once, instead of chrony's slow, gradual correction (about 10 seconds) |
| **Set manually…** | Sets the date and time by hand, for a host with no reachable time server (an isolated lab). Unavailable while a server is followed: chrony would undo it |
| **Offset** | How far the clock is from the servers (positive: fast) |
| **Stratum** | Steps from an atomic or GPS clock: 1 is a server attached to one, 2 a server following a stratum 1, and so on; 16 means not synchronized |
| **Following** | The server chrony follows now |
| **Last update** | When chrony last corrected the clock |

**The time zone phones show.** Phones set their clock and time zone from the network (NITZ, Network Identity and Time Zone). The MME (4G) sends the host's local time zone in its EMM Information message, and the AMF (5G) in its Configuration Update Command, whenever the network name is set (it is, after Core setup). So a host on UTC makes every phone show UTC. Set the zone where the phones are, for example `America/Chicago`.

- The MME and AMF read the zone only when they start. After you change it, the page offers **Restart MME and AMF now** (a confirmed job, recorded in the audit log). Every phone on the network drops for a few seconds and picks up the new zone when it reconnects. Nothing is offered when the zone did not change (UTC and Etc/UTC count as the same) or when only the hostname changed.
- While the host is on UTC and the browser is not, the page shows **Phones will show UTC** with a button to set the zone.
- **Core setup**, first step, asks for the network's time zone while the host is on UTC. It proposes this browser's zone; **Use this time zone** writes the same host setting as the Time page. Before the first deployment nothing needs restarting: the MME and AMF read the zone when they first start.
- The API: `PUT /system/host` with `{"timezone": "America/Chicago"}`; the answer's `mobility_restart_needed` says whether to call `POST /core/restart-mobility`.

**Time servers.** One good server is enough; three or more let chrony spot a wrong one.

- **Ubuntu's time servers** (`ntp.ubuntu.com`): Ubuntu's default, four servers authenticated with NTS (Network Time Security: the server proves its answers are genuine). They need internet access on TCP (Transmission Control Protocol) port 4460 and UDP (User Datagram Protocol) port 123 (NTP, the Network Time Protocol). The badge says whether they are **answering**.
- Your servers: **Server** (a name or address), **Pool** (a DNS name that stands for several servers, such as `pool.ntp.org`: chrony uses up to four of them), **NTS** (only for servers that offer it), **Prefer** (use this one over the others when it is good), and **Now**: **in use** (followed now), **combined** (good, averaged with the one in use), **standby** (good, left out), **unreachable** (no usable answer yet), **wrong time** (disagrees with the others: ignored), **unstable** (varies too much), or **not applied** (not saved yet).
- **Add server**, or add a preset: **pool.ntp.org**, **Cloudflare (NTS)**, **Google**, or **Gateway** (this host's default gateway, for a router that serves time).
- **Serve time to other devices**: **Networks that may ask this host for the time** (for example `192.0.2.0/24`, so radios can follow the core's clock), and **Keep serving without a source** (the local stratum chrony claims when it has lost all its servers, so devices keep a common time; 0 is off).

**Sources now** lists every server chrony is using, as `chronyc sources` reports it, every 5 seconds: **Server**, **State**, **Stratum**, **Reach** (of the last 8 polls, how many got an answer), **Last sample**, **Offset**, and an **NTS** badge.

**Save** applies the time servers at once, without the draft: chrony checks the new settings, restarts with them, and if it doesn't start the previous settings come back. It is recorded in History as a Chrony version (reason "Time settings"). **Discard** drops unsaved changes. The Time view writes `sources.d/easyopen5gs.sources` and `conf.d/easyopen5gs.conf` (and switches Ubuntu's pool file on or off); put other chrony directives in a file of your own in `conf.d` or `sources.d`, because those two files accept only what the Time view writes. Saving the Time view **merges** into those two files: it changes only the lines it shows, keeps options it does not show (for example `minpoll` or `orphan`) and leaves every other line alone.

Changing time settings needs `system.write`; seeing them `system.read`.

### Serving time to the base stations

When the core plan has an NTP service address (`network.l3.ntp_address` in L3, `network.l2.per_nf.ntp_address` in L2; the planner proposes it as the first free address after the functions' and BIND's), the base stations use it as their time server. The core deployment renders `/etc/chrony/conf.d/easyopen5gs-ntp.conf` (part of the Chrony component) with an `allow` line so chronyd serves NTP; chronyd answers on every address the host has (no `bindaddress`), and a changed file restarts chrony. The firewall opens UDP 123 (NTP) and TCP 4460 (NTS key establishment) on the NTP address only, to any source. To narrow who is answered, add `allow` and `deny` lines on this page; they go to `conf.d/easyopen5gs.conf`, which chrony reads after the NTP file, so they win for the same network.

### Status

**Status** shows `chronyc tracking`, `sources` and source statistics, **NTP clients** (the base stations polling this host, with their last poll and interval) and the server statistics. To check a base station is served, look for it under **NTP clients**.

### Settings: every chrony directive

**Settings** covers every `chrony.conf` directive of the installed chrony (4.8), grouped as in chrony.conf(5): time sources, source selection, system clock, NTP server, command and monitoring access, real-time clock, logging, NTS and so on. Each directive has a form for its arguments and options, with the manual's explanation of every field.

- **All lines, in chronyd's reading order.** It lists every line of the configuration: `chrony.conf`, then the `conf.d` files in name order where `confdir` stands, `sources.d` files after. It marks which line counts and which are **overridden** (chronyd keeps the last of a single-value directive).
- **Change, add, disable or enable, remove.** A change edits the line where it is, so a hand-edited file keeps its shape. New lines go to EasyOpen5GS's own files: `server`, `pool` and `peer` to `sources.d/easyopen5gs.sources`, everything else to `conf.d/easyopen5gs.conf`. Removing a line from a file EasyOpen5GS does not own (Ubuntu's `chrony.conf`) comments it out instead of deleting it.
- **Draft and apply.** Changes go to the shared draft (**Save to draft**); **Review & apply** shows the diff. chronyd checks the staged files (`chronyd -p`) before they are applied, and a failed check applies nothing.
- **Validation.** Fields are checked on the server. Path directives are confined: `keyfile` to `/etc/chrony/*.keys`, `driftfile` under `/var/lib/chrony`, `logdir` to `/var/log/chrony`, `include` and `confdir` under `/etc/chrony`; reference-clock devices to `/dev/pps*`, `/dev/ptp*`, `/dev/rtc*` and chrony sockets.
- **NTS server certificates.** Certificates live in `/etc/chrony/nts`. Add one by uploading a PEM chain and key, or issue one from the appliance CA (clients must trust that CA). A certificate used by an `ntsservercert` or `ntsserverkey` line cannot be removed.

## Permissions

| Permission | Allows |
|---|---|
| `config.read` | The Components section and these pages, every file, the catalog, history and diffs |
| `config.write` | Editing in the Settings view, discarding drafts, review and apply, rebase, **Open in draft**, rollback |
| `config.advanced` | Editing in Advanced, and setting secrets |
| `system.read`, `system.write` | Seeing and changing Chrony's Time view |

The built-in **operator** role has `config.read` and `config.write`, so it can change settings but sees Advanced as read-only; **admin** has everything. See [Users, roles and tokens](/docs/operations/users-roles-and-tokens).

## Best practices

- **Set core-wide values in Core setup.** A **wizard** value changed here is overwritten at the next deployment.
- **Prefer the Settings view.** It writes the key in the right place with a valid value; use Advanced for lists, comments and anything the form can't do.
- **Read a setting's help before changing it**: the default, the unit and what applying does.
- **Write a reason** at review; it is what the audit log and History will show.
- **Apply one component at a time, in a quiet period**, and check the function on [Health](/health) afterwards.
- **Rebase or discard stale drafts** right after a core deployment, before anyone applies them.

## Troubleshooting

| Symptom | Likely cause | What to do |
|---|---|---|
| "Validation failed — this change can't be applied" | The checker (YAML, `named-checkconf`, `chronyd -p`, `promtool`) refused the files | Select the `file:line` link in the review to open the line in Advanced |
| The apply job ends **rolled back** | The function didn't stay up with the new file: a wrong key or value | The job's log and the function's [Logs](/logs) say why; the previous files are already back |
| A switch is greyed out | The setting can't be switched off from the form (list item, multi-line value) | Hover it for the reason; change it in Advanced |
| "… is not in the settings catalog; add it in Advanced mode" | The key isn't documented for this file | Use **Add a key** (YAML, INI) or Advanced |
| Settings view says the file can't be shown | The file doesn't parse | Fix the syntax in Advanced; the problems list points at the line |
| A stale-draft banner after a deployment | The deployment rendered the file again under your draft | **Rebase**, or **Discard** and redo the change |
| Chrony **Save** refused | No time source, or an invalid server or network | Add a server (or turn on Ubuntu's) and check the addresses |

## See also

- [Configuration and deploy](/docs/operations/configuration-and-deploy): drafts, review, the apply job, conflicts and rollback in detail
- [Services](/docs/operations/services): the units behind each component
- [Health](/docs/operations/health): whether each function runs and listens after a change
- [Secret rotation and history masking](/docs/operations/secret-rotation)
