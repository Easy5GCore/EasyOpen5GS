---
title: Speed test results
summary: Every test a phone runs on the built-in speed test is saved with the UE that ran it and the user-plane setup in force; the Speed tests page lists, filters, summarises, compares and exports them, and Settings sets how long they are kept.
order: 8
routes: [/speedtests]
tags: [speed test, results, history, UE, IMSI, MSISDN, RAT, 4G, 5G, UPF, SGW-U, native, socket, workers, batch, A/B, median, CSV, export, retention, telemetry, LibreSpeed]
---

The **Speed tests** page (under **Packet core**) keeps the result of every test a phone runs on the core's [speed test](/docs/packet-core/speed-test) page. Nothing is switched on or entered: when a test finishes, the page reports its result and the core stores it. Use it to see what each phone, radio and user-plane setup really delivers, and to compare them.

## What is saved with each result

| Part | Contents |
|---|---|
| **Result** | Time, the phone's address, download and upload in Mbit/s, ping and jitter in ms, the test's duration (the phases summed), the browser's User-Agent, the speed-test address the phone used, and the page's timing log (the time each phase took). |
| **UE** | The UE that held the phone's address **when the test finished**, copied into the result: IMSI, MSISDN, the phone's name when EasyIMS reports it over the link, data network (APN/DNN), access (4G, 5G or Wi-Fi), the last cell and tracking area, the serving radio, and the IMEI when the AMF knows it. Addresses are reused later, so the copy is what keeps the result tied to the right UE. When no session holds the address, the result is still stored and shown as **Unknown UE** (filter **UE not found**). |
| **User-plane setup** | The UPF and SGW-U backend (socket or native), worker threads, CPU pinning and receive and transmit batch sizes from the core plan in force, and the installed core build. Results with the same setup and build are summarised together, so two runs with different settings compare themselves. |

Only phones on the core's UE pools can report a result: anything else is refused. A test that is aborted before it finishes is not stored. The same phone can report a few results in a row, then one every 10 seconds; the page needs no setting for this.

## Results

The **Results** tab is a table, newest first, with times in your browser's local time zone: the UE (phone name, MSISDN and IMSI), access, data network, cell, download, upload, ping, jitter and the user-plane setup (hover for the full line with the core build). Click a time for the full result and its timing log, or a UE name for all results of that UE. With **speedtests.write** each row has a delete button.

**Filters** (above the table, shared with the Summary):

| Filter | Meaning |
|---|---|
| **Time** | All time, the last hour, 24 hours, 7 or 30 days, or a custom range (**From** and **To** in local time). |
| **IMSI** | The start of an IMSI. |
| **MSISDN** | Part of one of the UE's numbers. |
| **Access** | 4G, 5G, Wi-Fi, or **UE not found**. |
| **Data network** | The APN/DNN name, exactly. |
| **User-plane setup** | One of the setups seen so far. |

**Export CSV** downloads the results the filters select, one row per result with times in UTC.

## Summary

The **Summary** tab shows the median, minimum and maximum download and upload and the median ping, for the filtered results:

- **By user-plane setup**: one row per setup, newest setup first. The right column compares each setup's median download with the oldest setup's. The fastest one is marked.
- **By UE**: one row per phone, most tests first.

Click a row to see its results. The **Speed tests** button on a subscriber's page opens the page filtered to that UE.

## Server

The **Server** tab holds the speed test server's own settings (port, data networks, the test duration, streams and other page parameters, and **Log results**, which turns saving off): see [Speed test](/docs/packet-core/speed-test). It edits the core draft and has its own **Save draft** and **Review & deploy** bar; the History button at the top right shows the core's change history.

## Settings

Results are kept until a limit is reached, then the oldest are deleted: **Results to keep** (default 10000) and **Days to keep** (default 90). 0 turns a limit off. Saving applies the limits at once; they are applied again every hour.

## Permissions

| Permission | Allows |
|---|---|
| `speedtests.read` | See the page and its summaries, and export CSV. In **viewer**, **operator** and **admin**. |
| `speedtests.write` | Delete results and change the retention. In **operator** and **admin**. |

## API

The page uses `GET /api/v1/speedtests` (filters `from`, `to`, `imsi`, `msisdn`, `rat`, `dnn`, `setup`, `client_ip`), `GET /speedtests/{id}`, `DELETE /speedtests/{id}`, `POST /speedtests/delete`, `GET /speedtests/summary`, `GET /speedtests/export` (CSV) and `GET`/`PUT /speedtests/settings`; see the API reference.

## Notes

- A result's numbers are what the phone's browser measured; the radio, the phone and the browser all take part. Compare results of the same phone and place.
- The user-plane setup is read when the result arrives. If you deploy a new core plan while a phone is mid-test, that result carries the new setup.
