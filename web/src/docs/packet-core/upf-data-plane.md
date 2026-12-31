---
title: UPF data plane
summary: The UPF's two forwarding backends, socket and native (worker threads on a multi-queue TUN), the SGW-U's (native relay workers for 4G), every field of the UPF and SGW-U data plane cards, and what a switch does.
order: 6
routes: [/core]
tags: [UPF, SGW-U, data plane, backend, socket, native, workers, relay workers, CPU affinity, pinning, NUMA, N6 steering, receive batch, transmit batch, GTP-U buffer, receive buffer, send buffer, rmem_max, wmem_max, multi-queue, ogstun, CAP_BPF, throughput, LTE, 4G]
---

The UPF forwards every packet of every phone: uplink from the radios (GTP-U on S1-U/N3) to the data networks (the **ogstun** interface), and downlink back. The **UPF data plane** card at the bottom of the **Data networks** step of [Core settings](/core) chooses how it does that.

## Backends

| Backend | What it does | When |
|---|---|---|
| **Socket** (default) | One thread reads and writes ogstun and the GTP-U socket. This is Open5GS's classic path. | Small sites, labs, or when in doubt. |
| **Native** | Several worker threads. Each has its own queue on a multi-queue ogstun and its own GTP-U socket. The kernel spreads the radios' tunnels over the workers. | Many phones or high throughput. This is part of the EasyCore-gOpen5GS core that EasyOpen5GS builds. |

## Fields (native only)

| Field | Meaning |
|---|---|
| **Workers** | Forwarding threads, 1–32. 0: one per CPU in **Worker CPUs**, or up to four that the UPF picks when that list is empty. |
| **Worker CPUs** | CPU numbers, one per worker; each worker then runs only on its CPU. Leave some CPUs for the other functions. A host with 8 CPUs might give the UPF CPUs 4–7. Empty: the workers run on any CPU. Each listed CPU must exist on this host. [CPU and NUMA](/docs/packet-core/cpu-and-numa) shows which CPUs share a core or a NUMA node with the NIC. |
| **N6 steering** | **Fixed** (default) keeps each downlink flow on one worker, so its packets stay in order. **Kernel** uses Linux's own spread: it is for diagnostics and can reorder a flow. |
| **Receive batch** / **Transmit batch** | Packets read or sent per system call, 1–32. 0: 16. |

## GTP-U socket buffers (both backends)

**GTP-U receive buffer** and **GTP-U send buffer** set the kernel buffer of every GTP-U socket the UPF opens (each native worker's socket too): `receive_buffer` and `transmit_buffer` in the `performance:` block of `upf.yaml`, in bytes, 0–16777216. The choices are **Kernel default** (0, the key is left out), 1, 2, 4, 8 and 16 MiB; a size the plan holds that is not one of them is listed too. Unlike the fields above they apply to the socket backend as well, so a socket-backend UPF with a buffer gets `backend: socket` plus the buffer keys.

A bigger buffer absorbs bursts (a radio sending a whole window at once) that would otherwise be dropped before the UPF reads them. Linux reserves twice the size you ask for, and caps the request at `net.core.rmem_max` (receive) or `net.core.wmem_max` (send). So when any UPF or SGW-U buffer is set, the deployment also writes `/etc/sysctl.d/90-easyopen5gs.conf` with `net.core.rmem_max` (and `wmem_max` for send buffers) at the larger of 4 MiB and the biggest size configured, and applies it before it restarts the UPF and SGW-U. If the kernel still caps a buffer, the function logs `Kernel limited GTP-U ... buffer, see net.core.rmem_max`. A new plan starts with a 4 MiB receive buffer on the UPF and the SGW-U and the default send buffer; a plan stored earlier keeps the kernel default until you change it.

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
| **Native** | Relay worker threads, each with its own GTP-U socket on the SGW-U's S1-U address, so the eNodeBs and the UPF still see one endpoint. The kernel keeps each bearer on one worker, so its packets leave in the order they arrived, and spreads the bearers of different phones over the workers. Some eNodeBs lose much of their throughput when one bearer's packets arrive interleaved from several CPUs. A worker swaps the tunnel header and sends the packet on; it never reads the phone's packet. Anything else stays on the SGW-U's own thread: idle phones (their downlink is buffered while they are paged), End Markers, handover forwarding tunnels and GTP-U signalling. Part of the EasyCore-gOpen5GS core that EasyOpen5GS builds. |

| Field (native only) | Meaning |
|---|---|
| **Workers** | Relay threads, 1–32. 0: one per CPU in **Worker CPUs**, or up to four that the SGW-U picks when that list is empty. One or two workers carry an LTE cell. Each bearer uses one worker, so more workers help when many phones are busy at once. |
| **Worker CPUs** | CPU numbers, one per worker; each worker then runs only on its CPU. Keep them off the UPF's worker CPUs: LTE traffic crosses both, and a shared CPU makes them wait for each other. A host with 8 CPUs and UPF workers on CPUs 4–7 might give the SGW-U CPUs 2 and 3. Empty: the workers run on any CPU. |
| **Receive batch** / **Transmit batch** | Packets read or sent per system call, 1–32. 0: 16. |

The SGW-U card also has **GTP-U receive buffer** and **GTP-U send buffer**, which work for both backends exactly as described under [GTP-U socket buffers](#gtp-u-socket-buffers-both-backends).

A deployment writes `sgwu.performance` into `sgwu.yaml` and restarts the SGW-U; 4G data stops for those seconds. The SGW-U needs no extra capability. It logs `SGW-U native relay backend` with its worker count when it starts natively, and each worker's relayed packets, bytes and drops when it stops. Check them in [Logs](/logs) for the SGW-U.

The native UPF also forwards LTE default bearers on its workers; a PDN connection with a dedicated bearer, such as a VoLTE call, stays on the UPF's own thread for as long as that bearer exists.

## Suggested CPUs

Choosing **Native** for the SGW-U or the UPF fills **Workers** and **Worker CPUs** from a suggestion when the list is empty or can't work. The server proposes up to four workers on neighbouring CPUs of this host, one per physical core, on the NUMA node of the function's NIC first. It leaves out the first cores kept for the control plane and the rest of the host (CPU 0 and 1 on a small host, about a quarter of the CPUs on a large one, with their SMT siblings), the CPUs a control-plane function is pinned to, and the cores of the CPUs the other function is pinned to. On a host with 12 CPUs and the UPF on CPUs 4–7, the SGW-U gets 8–11. A list you already have stays as it is when it works. You can change the suggestion.

**Use suggested CPUs** appears under **Worker CPUs** whenever the field has a problem: a CPU that doesn't exist (for example after the VM was resized), a CPU listed twice, or a CPU shared with the other function. The same proposal is `GET /core/cpu-suggestion?avoid=4,5,6,7`.

To see the CPUs as sockets, NUMA nodes and physical cores, with each NIC on its node, and to move, add or remove workers by drag and drop, use [CPU and NUMA](/docs/packet-core/cpu-and-numa) (**System → CPU & NUMA**). Its **Use suggested layout** places both functions together, one worker per physical core on the NIC's NUMA node. The cards' suggestion uses the same rules (`GET /core/cpu-suggestion?nf=sgwu&avoid=...`).

With the **Socket** backend the SGW-U or UPF runs one thread, so workers and CPU pinning don't apply. The card says so, the file leaves them out, and the plan keeps them for a later switch back.

## The files and the plan agree

The SGW-U and UPF files (`sgwu.yaml`, `upf.yaml`) have a `performance:` block. Two things connect it to the plan:

- **Review applies the plan's rules.** Reviewing a draft of either file checks its `performance:` block with the same rules as the Core page: the same errors (a CPU that doesn't exist, a CPU listed twice, workers and CPUs that don't match) and warnings (a CPU shared with the other function). An error blocks Apply. With backend `socket`, a note says that `workers` and `cpu_affinity` are ignored and offers **Remove workers and cpu_affinity**, which puts the corrected text into the draft.
- **The plan follows the file.** When the block changes through the file page (an apply or a rollback) or by a hand edit that EasyOpen5GS detects, the plan's SGW-U or UPF fields, both the draft and the plan in force, are set to match. The Core page then shows what runs, and the next core deployment neither fights the file nor renders it again. Only the data-plane fields (backend, workers, CPUs, N6 steering, batches, GTP-U buffers) follow the file; with the socket backend only the backend and the buffers change, because the buffers apply to both backends. A `receive_buffer` added to the file by hand is therefore read back into the plan. Following has three rules. A file touched without changing the block's values (a comment, another key) changes nothing in the plan, so your saved draft stays as it is. When the block's values did change, the draft takes them too; a draft value you had changed since the last deployment is replaced, and the review then shows a warning naming the field, your value and the file's value (saving the draft again or deploying clears it). Lines the plan adopted this way count as written by EasyOpen5GS, so a later change of them in the plan merges with your other hand edits without a conflict; the edits the plan did not adopt, such as a comment or another key, are still kept or flagged.
