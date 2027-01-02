---
title: Managed by EasyManager
summary: What it means when an EasyManager owns this core, which pages become read-only here, how to open EasyManager from them, and how to release the core.
order: 5.5
routes: [/owner]
tags: [easymanager, owner, ownership, owner code, release, managed, read-only, sso, 409, manager]
---

EasyManager manages the whole EasyCore cluster, on one VM or as an active/standby pair. An EasyOpen5GS core can be **owned** by it. The core keeps running by itself; ownership decides who may change its configuration.

## Concepts

While EasyManager owns the core, it alone changes the **owned areas**: the core plan and deployment, networking, high availability, the EasyIMS link, DNS and EasyDNS, backups, every configuration page and the host settings. The pages of those areas show a **Managed by EasyManager** banner with an **Open EasyManager** button, and their controls are off for a normal sign-in. The same changes made through the API answer `409 managed_by_easymanager`.

EasyManager changes the pages with its owner token, or with a sign-in it opens for one of its users (shown in the audit log as "<user> via EasyManager"). Those sessions edit the pages normally.

Not owned, so still yours here: subscribers, local users and passwords, alert acknowledgement, maintenance mode, and the diagnostics and tools (iperf, speed tests, logs, traces).

## Give the core to an EasyManager

1. Open **Administration → Owner** and choose **Make Owner Code**. The code is shown once; it works once, for one hour.
2. Paste it into EasyManager (Adopt and Own). EasyManager proves the code, claims the core and receives its owner token.

An HA pair is claimed once: the standby shares the record.

## Release the core

Open **Administration → Owner** and choose **Release**. The owner's token and sign-ins end at once, the code goes, and **every setting stays**. The core runs standalone and its pages are editable here again. Release is audited.

## Reference

The endpoints and exact request and response shapes are in the guide docs/guides/easymanager-ownership.md and in the [API reference](/docs/api).

## Embedded in EasyManager's console

EasyManager can show this core's pages inside its own console. The page then has no sidebar or top bar: the console draws them from `GET /api/v1/ui/nav`. A sign-in EasyManager opens takes the role it names (an administrator is a full administrator) but can never change the `easymanager-owner` account.
