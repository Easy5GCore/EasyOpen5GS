---
title: Speed test results
summary: Every test a phone runs on the built-in speed test is saved with the UE that ran it and the user-plane setup in force; the Speed tests page lists, filters, summarises, compares and exports them, and Settings sets how long they are kept.
order: 8
routes: [/speedtests]
tags: [speed test, results, RAT at the start, mixed, 4G LTE, 5G NR, history, UE, IMSI, MSISDN, RAT, 4G, 5G, UPF, SGW-U, native, socket, workers, batch, A/B, median, CSV, export, retention, telemetry, LibreSpeed]
---

The **Speed tests** page (under **Packet core**) keeps the result of every test a phone runs on the core's [speed test](/docs/packet-core/speed-test) page. Nothing is switched on or entered: when a test finishes, the page reports its result and the core stores it. Use it to see what each phone, radio and user-plane setup really delivers, and to compare them.

## What is saved with each result

| Part | Contents |
|---|---|
| **Result** | Time, the phone's address, download and upload in Mbit/s, ping and jitter in ms, the test's duration (the phases summed), the browser's User-Agent, the speed-test address the phone used, and the page's timing log (the time each phase took). |
| **UE** | The UE that held the phone's address **when the test finished**, copied into the result: IMSI, MSISDN, the phone's name when EasyIMS reports it over the link, data network (APN/DNN), RAT (4G, 5G or Wi-Fi) when the test ended, the last cell and tracking area, the serving radio, and the IMEI when the AMF knows it. Addresses are reused later, so the copy is what keeps the result tied to the right UE. When no session holds the address, the result is still stored and shown as **Unknown UE** (filter **UE not found**). |
| **RAT at the start** | The UE's RAT (**4G LTE**, **5G NR** or Wi-Fi) when the test began: the speed test page looks the phone's address up when it asks for it at the start of a test, and the service keeps the answer until the result is sent. Empty when the lookup failed (a result from before this was kept has none). The UE's RAT above is looked up again when the result arrives, so the two ends of the test are both kept. When they differ (a phone that moved from 4G to 5G while the test ran) the result is **mixed**. |
| **User-plane setup** | The UPF and SGW-U backend (socket or native), worker threads, CPU pinning and receive and transmit batch sizes from the core plan in force, and the installed core build. Results with the same setup and build are summarised together, so two runs with different settings compare themselves. |

Only phones on the core's UE pools can report a result: anything else is refused. A test that is aborted before it finishes is not stored. The same phone can report a few results in a row, then one every 10 seconds; the page needs no setting for this.

## Results

The **Results** tab is a table, newest first, with times in your browser's local time zone: the UE (phone name, MSISDN and IMSI), **RAT**, data network, cell, download, upload, ping, jitter and the user-plane setup (hover for the full line with the core build). The **RAT** column is a badge: **4G LTE**, **5G NR**, Wi-Fi, or **4G → 5G** (or **5G → 4G**) in amber when the phone changed RAT during the test; a dash when the UE was not found. Hover it for the explanation. Click a time for the full result and its timing log, or a UE name for all results of that UE. With **speedtests.write** each row has a delete button.

**Filters** (above the table, shared with the Summary):

| Filter | Meaning |
|---|---|
| **Time** | All time, the last hour, 24 hours, 7 or 30 days, or a custom range (**From** and **To** in local time). |
| **IMSI** | The start of an IMSI. |
| **MSISDN** | Part of one of the UE's numbers. |
| **RAT** | **4G LTE**, **5G NR**, **Wi-Fi**, **Changed during the test**, or **UE not found**. A test that changed RAT matches both of its RATs, so the **4G LTE** filter also lists a 4G → 5G test. |
| **Data network** | The APN/DNN name, exactly. |
| **User-plane setup** | One of the setups seen so far. |

**Export CSV** downloads the results the filters select, one row per result with times in UTC. The RAT is three columns: `rat_start` (when the test began), `rat_end` (when it ended) and `rat_changed` (`yes` when they differ, else `no`); `rat_start` is empty when it was not looked up.

## Summary

The **Summary** section shows the median, minimum and maximum download and upload and the median ping, for the filtered results:

- **By user-plane setup**: one row per setup, newest setup first. The right column compares each setup's median download with the oldest setup's. The fastest one is marked.
- **By RAT**: one row per RAT (4G LTE, 5G NR, Wi-Fi), one for each change of RAT (such as 4G → 5G, marked **mixed**) and one for tests whose RAT is unknown.
- **By UE and RAT**: one row per phone and RAT, most tests first. A phone that ran on 4G and on 5G has a row for each, side by side, so its two radios compare themselves.

A group that holds tests whose RAT changed while they ran shows an amber **N mixed** badge; those tests are counted in the group of their change (**4G → 5G**), not in the 4G or 5G row. Click a UE row to see that UE's results (every RAT). The **Speed tests** button on a subscriber's page opens the page filtered to that UE, and its Summary shows the UE's 4G and 5G rows.

## Server

The **Server** section holds the speed test server's own settings (port, data networks, the test duration, streams and other page parameters, and **Log results**, which turns saving off): see [Speed test](/docs/packet-core/speed-test). It edits the core draft and has its own **Save draft** and **Review & deploy** bar; the History button at the top right shows the core's change history.

## Settings

Results are kept until a limit is reached, then the oldest are deleted: **Results to keep** (default 10000) and **Days to keep** (default 90). 0 turns a limit off. Saving applies the limits at once; they are applied again every hour.

## Permissions

| Permission | Allows |
|---|---|
| `speedtests.read` | See the page and its summaries, and export CSV. In **viewer**, **operator** and **admin**. |
| `speedtests.write` | Delete results and change the retention. In **operator** and **admin**. |

## API

The page uses `GET /api/v1/speedtests` (filters `from`, `to`, `imsi`, `msisdn`, `rat` (`4g`, `5g`, `wifi`, `mixed`, `unknown`), `dnn`, `setup`, `client_ip`), `GET /speedtests/{id}`, `DELETE /speedtests/{id}`, `POST /speedtests/delete`, `GET /speedtests/summary`, `GET /speedtests/export` (CSV) and `GET`/`PUT /speedtests/settings`; see the API reference.

## Notes

- Which RAT a test ran on: when a phone moves between 4G and 5G the MME can keep its old context for a while, listing the same addresses under 4G and 5G. The lookup then picks the context that holds the session now: an active session first, then a registered context, a connected UE, and the most recent attach or registration.
- A result's numbers are what the phone's browser measured; the radio, the phone and the browser all take part. Compare results of the same phone and place.
- The user-plane setup is read when the result arrives. If you deploy a new core plan while a phone is mid-test, that result carries the new setup.
