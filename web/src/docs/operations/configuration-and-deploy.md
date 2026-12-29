---
title: Configuration and deploy
summary: How the Open5GS NF files and the other managed files are edited, reviewed, validated and applied, what drafts and conflicts are, Advanced mode, and version history with rollback.
order: 1
routes: [/config, /config/$component, /jobs, /core]
tags: [configuration, draft, review, apply, deploy, validation, YAML, open5gs, freeDiameter, mongod, chrony, diff, conflict, drift, Advanced mode, Monaco, revision, history, rollback, secret placeholder, wizard, core.deploy, core.rollback]
---

Every file EasyOpen5GS manages can be seen and changed in the GUI, either as individual settings or as the file itself. Changes never go live directly: they collect in a draft, are reviewed and validated, and are applied by a job that rolls itself back if the service doesn't come up healthy.

![Configuration lifecycle](img/operations-config-lifecycle.svg "Draft, review and apply, the apply job, outside edits, and revision history")

## Concepts

**Two layers.** The **Core setup** wizard describes the whole core (networking mode, PLMN, NF addresses) and its deploy *renders* the files of every NF from it, as a `core.deploy` job. The **Configuration** pages then give you every individual setting and file of each component, including those the wizard doesn't cover.
<!-- verify: the core setup wizard and its core.deploy job are still being built -->

**Draft, then apply.** Nothing you type changes a running service. You build a draft, review exactly what will change, let the component's checker validate it, then apply it. This is the same discipline as a change ticket, built into the tool.

**The appliance owns the files.** EasyOpen5GS records every version of every file it manages. Edits made outside EasyOpen5GS (with an editor over SSH, or by a package upgrade) are detected and recorded too, never silently overwritten or reverted.

## How EasyOpen5GS does it

### Components

| Component | Files | Applied by | Checked with |
|---|---|---|---|
| One per Open5GS NF: NRF, SCP, MME, SGW-C, SGW-U, HSS, PCRF, SMF, UPF, AMF, AUSF, UDM, UDR, PCF, NSSF, BSF | `/etc/open5gs/<nf>.yaml` | Restart of `open5gs-<nf>d.service` | YAML parsing of the file |
| Diameter | `/etc/freeDiameter/mme.conf`, `hss.conf`, `pcrf.conf`, `smf.conf` | Restart of only the NF that reads the changed file | None |
| MongoDB | `/etc/mongod.conf` | Restart of `mongod.service` | None |
| DNS (BIND) | `/etc/bind/named.conf.options`, `named.conf.local`, `zones/db.*`, the resolver drop-in `/etc/systemd/resolved.conf.d/easyopen5gs-dns.conf` | Reload of `named.service` | `named-checkconf -z` |
| Chrony | `chrony.conf`, `conf.d`, `sources.d` | Restart | `chronyd -p` on the whole configuration; the Chrony page's **Time** view's `easyopen5gs.conf` and `easyopen5gs.sources` also keep to the directives that view writes |
| Prometheus | `/etc/prometheus/prometheus.yml` and the `/etc/default` files of Prometheus and its node and BIND exporters | Restart of the exporters and `prometheus.service` | `promtool check config` |
| Grafana | `/etc/grafana/grafana.ini` | Restart of `grafana-server.service` | None |

For example, the AMF is the component `amf` ([/config/amf](/config/amf)): its file is `/etc/open5gs/amf.yaml`, and applying it restarts `open5gs-amfd.service`. SEPP is not managed.

Under **Components** in the navigation they are grouped as Access & mobility, Sessions & user plane, Subscriber data & policy, Service framework, Diameter & data stores, and Platform; [Components](/docs/packet-core/components) explains their pages. In the sidebar an amber dot marks a component with unapplied changes, and a pulsing blue dot one being applied.

### The draft

Each component has **one draft, shared by all users**, stored in the EasyOpen5GS database. Settings edits and Advanced edits change the same draft, so two administrators working on the same component see each other's changes. **Discard draft** throws it away.

### Review & apply

**Review & apply · N files** opens **Review changes**. It:

1. **runs the validator** first. "Validation passed" shows the command and how long it took. "Validation failed — this change can't be applied" lists the problems as `file:line` links that open the line in Advanced mode. Components without a checker say "No native validator for this component";
2. **shows the impact**: which units restart, with what that means for the network (for example "Restarting the AMF drops every NGAP association: gNodeBs reconnect and UEs re-register"), or "No service restart needed";
3. **shows a diff** of every file, live on the left and draft on the right, with badges for **new file**, **deleted** and **changed on disk**;
4. **asks for a reason** ("Reason for this change (recorded in the audit log)"), optional but recommended;
5. **applies** with a button that says what will happen: **Apply & restart**, **Apply & reload** or **Apply**.

### The apply job

Applying runs a job (kind `config.apply`) you can follow on the **Jobs** page:

1. Check that the live files are unchanged
2. Snapshot the current configuration
3. Write the new files
4. Reload systemd unit definitions (only if unit files changed)
5. Restart or reload the units
6. Verify the services are healthy: units active, no unexpected restarts, within 10 seconds
7. Record the new revision

If any step fails, the previous files are restored and the services restarted automatically. The job ends as succeeded, failed, rolled back or partially rolled back, with a link to the full log and file diffs. Only one apply per component runs at a time.

### Conflicts and outside edits

Your hand edits are respected: EasyOpen5GS never writes back the old content of a file that was changed outside your draft.

**Hand edits that are only comments.** A deployment never stops for an edit that only adds or changes comments or blank lines. If your file and the new rendering hold the same settings and differ only in comments, the rendering's comments are used. If your comment sits next to a line the plan changed, it is kept where its line (or the line before it) still exists; otherwise it is dropped and the review lists it in the file's notes. Only a changed value that the new plan also changes to something else is a conflict.

**A file changed after you started editing.** When the live file changes under an unapplied draft (a hand edit in a terminal, a core deployment that rendered it again, a rollback), the draft follows it. EasyOpen5GS compares three versions, line by line: the file your draft started from (taken from the revision history), your draft, and the live file. A line only one side changed takes that side's version. So a draft that changes `backend` merges cleanly with a hand edit of the `workers` and `cpu_affinity` lines next to it. The draft is saved with the new live file as its base, and the file page and Review show "This file was changed outside EasyOpen5GS after you started editing; your edits were merged onto it." with a link to the revision history. Nothing needs confirming.

**A real conflict** is a line that both your draft and the live file changed, differently. The draft is then left as it was, the file is marked, and Review lists each such place with two choices:

- **Keep the live line** (the default) keeps the hand edit.
- **Use my edit** replaces the hand edit with your line. It is never chosen for you.

Review shows the result of your choices, and Apply stays disabled until every conflict has an answer (through the API: `resolutions` on `POST /config/components/{component}/review/resolved` and `/apply`). The old `force` field of the apply request is ignored. Rebase on the file page tries the merge again, and Discard drops the file's draft. If the version the draft started from is no longer in the history, the whole file is one conflict: keep the live file (drop the draft) or use the draft.

**Core deployments protect hand edits in every file they write.** A core deployment merges your edits the same way, for component files and for the other files it writes (systemd network files, drop-ins): the rendering and your edit on different lines merge, a file the rendering doesn't change keeps your edit as it is, and a line both changed blocks the deployment until you choose. A line both set to the same thing is no conflict, even when your copy adds a comment after it (`receive_buffer: 4194304   # raised by hand` against the rendered `receive_buffer: 4194304`): your line, comment included, is kept. The first deployment after an upgrade has no record of what it wrote to the files without a component, so it replaces them as before and records the rendering; the protection starts with the next one.

Before a core deployment, its review lists every open component draft, and warns about those the deployment will make stale (and those that already are).

EasyOpen5GS checks managed files every 20 seconds. An outside change is recorded as a revision marked "outside EasyOpen5GS", raises a notice, is written to the audit log (`config.external_change`), and the file shows "This file was changed outside EasyOpen5GS. The change is being recorded as a revision; EasyOpen5GS never reverts it automatically."

## The Settings view

The default view of a component file lists its settings, and where the settings catalogue covers the software, every setting it supports, not only those in the file.

- **Search** settings and their documentation. Filter by **All settings**, **Set in this file**, **Not set** or **Changed in draft**.
- Each row shows the value, or "not set" with the default. Badges mark **new**, **off**, **restart** (applying this draft restarts the service) and **wizard**.
- **wizard** marks a value projected from the core setup wizard. You can change it here, but running the wizard again writes the wizard's value back. Change core-wide values in Core setup instead.
- The info button (**Show help**) opens a panel with the description, an example, type, default, allowed values, unit, the value EasyOpen5GS ships, what happens on apply (**Service restarts**, **Service reloads** or **No restart**), other names for the setting, and its source. **Open the upstream documentation** links to the project's own docs, and **Show in Advanced mode** jumps to the line.
- Add settings, sections and keys with the **Add…** buttons.
- An **empty block** (a YAML key whose settings are all commented out, such as the UPF's `pfcp.client` or the MME's `time`) has no value box: its keys are listed as rows of their own, where you set them, and the block itself is changed in Advanced mode. A save from the Settings view never replaces a block or a list with a single value and never removes keys it didn't show; such an edit is refused with a message.

Files without a parser open in Advanced mode.

## Advanced mode

**Advanced** opens the file itself in a full code editor (Monaco), with syntax highlighting. Every managed file can be edited, up to 4 MiB.

- Editing needs the `config.advanced` permission; without it the editor is read-only.
- **Save to draft** (or Ctrl/Cmd+S) saves to the same draft. **Revert edits** drops unsaved changes. Switching back to Settings saves automatically.
- The same review, validation and apply apply. For the NF files a YAML syntax error can't reach the running service, but the check is syntax only: a wrong key or value is found when the NF starts, and the apply job's health check then restores the previous files. freeDiameter and `mongod.conf` have no offline checker, so check the service right after applying.

### Secrets in configuration

Passwords and keys never appear in the files you see. They show as placeholders such as `«secret:component.file.key»`, both on screen and in every stored revision; the real value is substituted only when the file is written to disk. A secret field has a **secret** badge and a **Change** button (needs `config.advanced`). See [Security best practices](/docs/operations/security-best-practices).

## Version history and rollback

Every apply, core deployment, outside edit and rollback is recorded, and the history is never rewritten. **History** on a component page has two tabs:

- **Component versions**: each version of the whole component (all its files together) with its author, reason, time, which files changed, and its source: **GUI edit**, **Core deploy**, **Rollback**, **Changed outside EasyOpen5GS**, **First seen** or **Package upgrade**. The live one is marked **current**.
- **The file tab**: the revisions of one file, each marked with its source (EasyOpen5GS, outside EasyOpen5GS, first seen, restored, upgrade, package default) and a diff against the live file.

### One-click rollback

**Roll back the component to this version** (or **Roll back to this version** on a file revision) opens a rollback dialog that:

1. compares the live files with that version, file by file, and says which already match it and which weren't recorded then (those are left as they are);
2. runs the validator on the old version and shows what restarts or reloads;
3. if the draft has unapplied edits to the same files, asks whether to **Discard those edits** or **Keep them in the draft**; draft edits to other files are not affected;
4. if a live file was changed outside EasyOpen5GS since, warns that the change would be overwritten and asks you to confirm;
5. asks for a reason ("Reason for the rollback (recorded in the audit log)") and rolls back.

The rollback runs as a job with the same health check and automatic restore on failure as an apply. It is recorded as a **new version** and in the audit log (`config.rollback`). If something blocks it, the dialog says "This rollback can't run" and why.

To roll back only part of a change, or edit an old version first, use **Load this revision into the draft** instead, then review and apply as usual.

### Settings history

Settings that aren't files keep their own versions, under `/history/{kind}` in the API: `core` (the core setup), `network` (the Network page's **History** button), `logship` (log shipping destinations) and `auth` (the sign-in policy). Putting one back is recorded as `<kind>.rollback`; rolling the core back to an earlier deployment runs as a `core.rollback` job.
<!-- verify: the core setup page and its history are still being built -->

> [!TIP]
> A component rollback restores files, not data or wizard settings. Subscribers and host networking are not part of component versions (the network has its own [confirm-or-revert](/docs/network/changes-and-rollback)), and the core setup stays as it is, so the next core deploy renders the newer values again. To undo a wizard change for good, change it back in the wizard too.

## Permissions

| Permission | Allows |
|---|---|
| `config.read` | Viewing configuration, drafts, history |
| `config.write` | Editing settings, review, apply, discard, loading a revision |
| `config.advanced` | Advanced mode and changing secrets |

See [Users, roles and tokens](/docs/operations/users-roles-and-tokens).

## Best practices

- **Make core-wide changes in Core setup**, and use the Configuration pages for what it doesn't cover. Otherwise the next deploy puts the wizard's value back.
- **Always write a reason.** It is the first thing you will want when reading the audit log months later.
- **Read the impact line before applying.** Restarting the MME or AMF drops every eNodeB or gNodeB association and makes UEs re-attach; restarting the SMF or UPF drops sessions. Do it in a quiet period.
- **Don't edit managed files over SSH.** It works, and EasyOpen5GS records it, but the next apply asks you to overwrite it. Make the change in Advanced mode instead.
- **Keep drafts short-lived.** A shared draft left open collects other people's edits and conflicts with outside changes.
- **After every apply, test**: the RAN reconnects, a test UE attaches and passes traffic, and the NF's log under [Logs](/logs) shows no errors.

## Common mistakes

| Mistake | Effect |
|---|---|
| Editing a wizard value on a Configuration page | The next core deploy writes the wizard's value back |
| Applying over a conflict without reading the diff | The outside change is overwritten (it stays in history) |
| Two people editing the same component | They share one draft; review shows both sets of changes |
| A valid YAML file with a wrong key or value | Not caught before apply; the NF fails to start, the health check fails and the previous files are restored. The NF's log says why |
| Changing a peer in a freeDiameter file without the matching change on the other side | The Diameter connection (for example MME to HSS) doesn't come up; attaches fail |

## See also

- [Audit](/docs/operations/audit): every apply and outside change is recorded
- [Logs](/docs/operations/logs): what a service said when it restarted
- [Changes and rollback](/docs/network/changes-and-rollback): the network has its own confirm-or-revert flow
- [Secret rotation and history masking](/docs/operations/secret-rotation)
