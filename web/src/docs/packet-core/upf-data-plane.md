---
title: UPF data plane
summary: The UPF's two forwarding backends, socket and native (worker threads on a multi-queue TUN), the SGW-U's (native relay workers for 4G), every field of the UPF and SGW-U data plane cards, and what a switch does.
order: 6
routes: [/core]
tags: [UPF, SGW-U, data plane, backend, socket, native, workers, relay workers, CPU affinity, pinning, N6 steering, receive batch, transmit batch, multi-queue, ogstun, CAP_BPF, throughput, LTE, 4G]
---

The UPF forwards every packet of every phone: uplink from the radios (GTP-U on S1-U/N3) to the data networks (the **ogstun** interface), and downlink back. The **UPF data plane** card at the bottom of the **Data networks** step of [Core settings](/core) chooses how it does that.

## Backends

| Backend | What it does | When |
|---|---|---|
| **Socket** (default) | One thread reads and writes ogstun and the GTP-U socket. This is Open5GS's classic path. | Small sites, labs, or when in doubt. |
| **Native** | Several worker threads. Each has its own queue on a multi-queue ogstun and its own GTP-U socket. The kernel spreads the radios' tunnels over the workers. | Many phones or high throughput. This is part of the Globex5GS core that EasyOpen5GS builds. |

## Fields (native only)

| Field | Meaning |
|---|---|
| **Workers** | Forwarding threads, 1–32. 0: one per CPU in **Worker CPUs**, or up to four that the UPF picks when that list is empty. |
| **Worker CPUs** | CPU numbers, one per worker; each worker then runs only on its CPU. Leave some CPUs for the other functions. A host with 8 CPUs might give the UPF CPUs 4–7. Empty: the workers run on any CPU. Each listed CPU must exist on this host. |
| **N6 steering** | **Fixed** (default) keeps each downlink flow on one worker, so its packets stay in order. **Kernel** uses Linux's own spread: it is for diagnostics and can reorder a flow. |
| **Receive batch** / **Transmit batch** | Packets read or sent per system call, 1–32. 0: 16. |

## What a deployment does

- **Native:** writes `upf.performance` into `upf.yaml`, makes ogstun multi-queue (`MultiQueue=yes` in its networkd file), and gives the UPF `CAP_BPF`. Fixed steering with several workers loads a small socket-steering program, and Ubuntu doesn't allow unprivileged BPF.
- **Switching the backend:** networkd never changes an existing device. The deployment stops the UPF, deletes ogstun so networkd creates it again in the new mode, then starts the UPF. Phones lose their data sessions for those seconds, as with any UPF restart. If the deployment fails, it puts ogstun back in its old mode with the old files.
- **Socket:** no performance block, a single-queue ogstun, no extra capability.

The UPF logs `UPF native socket backend` with its worker count when it starts natively. Check it in [Logs](/logs) for the UPF.

## SGW-U data plane (4G)

LTE data crosses two GTP-U hops: the eNodeB sends it to the SGW-U (S1-U), and the SGW-U relays it to the UPF (S5/S8-U), and the same way back. With the socket backend one SGW-U thread relays every packet, which caps LTE throughput even when the UPF is native. The **SGW-U data plane** card, below the UPF's and shown when the core runs 4G, chooses how the SGW-U relays.

| Backend | What it does |
|---|---|
| **Socket** (default) | One thread relays every packet. |
| **Native** | Relay worker threads, each with its own GTP-U socket on the SGW-U's S1-U address, so the eNodeBs and the UPF still see one endpoint. The kernel spreads the bearers' flows over the workers and keeps each flow on one. A worker swaps the tunnel header and sends the packet on; it never reads the phone's packet. Anything else stays on the SGW-U's own thread: idle phones (their downlink is buffered while they are paged), End Markers, handover forwarding tunnels and GTP-U signalling. Part of the Globex5GS core that EasyOpen5GS builds. |

| Field (native only) | Meaning |
|---|---|
| **Workers** | Relay threads, 1–32. 0: one per CPU in **Worker CPUs**, or up to four that the SGW-U picks when that list is empty. One or two workers carry an LTE cell. |
| **Worker CPUs** | CPU numbers, one per worker; each worker then runs only on its CPU. Keep them off the UPF's worker CPUs: LTE traffic crosses both, and a shared CPU makes them wait for each other. A host with 8 CPUs and UPF workers on CPUs 4–7 might give the SGW-U CPUs 2 and 3. Empty: the workers run on any CPU. |
| **Receive batch** / **Transmit batch** | Packets read or sent per system call, 1–32. 0: 16. |

A deployment writes `sgwu.performance` into `sgwu.yaml` and restarts the SGW-U; 4G data stops for those seconds. The SGW-U needs no extra capability. It logs `SGW-U native relay backend` with its worker count when it starts natively, and each worker's relayed packets, bytes and drops when it stops. Check them in [Logs](/logs) for the SGW-U.

The native UPF also forwards LTE default bearers on its workers; a PDN connection with a dedicated bearer, such as a VoLTE call, stays on the UPF's own thread for as long as that bearer exists.
