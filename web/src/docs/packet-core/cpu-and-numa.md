---
title: CPU and NUMA
summary: The CPU & NUMA section of the System page. It shows the host's sockets, NUMA nodes, physical cores and logical CPUs, each NIC on its NUMA node, per-CPU load, NIC queue IRQs and where the UPF's workers, the SGW-U's relays and the control plane run. You can move, add and remove workers by drag and drop. The page also covers the checks, the suggested layout and what a VM sees.
order: 6.5
routes: [/system]
tags: [CPU, NUMA, socket, core, SMT, hyper-threading, thread siblings, pinning, CPU affinity, cpu_affinity, workers, relay, glbx-fwd, glbx-relay, IRQ, smp_affinity, queues, isolated, isolcpus, offline, utilisation, heat, drag and drop, VM, hypervisor, suggested layout, reserved CPUs, control plane, MongoDB]
---

**System → CPU & NUMA** draws this host's processors as a grid and shows how the user plane uses them. It also lets you change where the [UPF's workers and the SGW-U's relays](/docs/packet-core/upf-data-plane) are pinned. Those are the `workers` and `cpu_affinity` fields of the UPF and SGW-U data plane cards in [Core setup](/core), and the same draft: a change made on either page shows on the other.

Everything here is read from the local `/sys` and `/proc`. EasyOpen5GS never calls a hypervisor. The page refreshes every three seconds. The same data is `GET /system/cpu`.

## Processors

| Field | Meaning |
|---|---|
| **Logical CPUs** | The CPUs the kernel numbers (`/sys/devices/system/cpu/online`), and any present CPU that is offline. Offline CPUs are listed under the map and can't take a worker. |
| **Sockets** | Physical packages (`physical_package_id`). |
| **NUMA nodes** | Each node's CPUs and memory (`/sys/devices/system/node`). A kernel without NUMA shows one node 0 with all CPUs and the host's memory. |
| **Physical cores** | Cores grouped by `thread_siblings_list`. **SMT** (Hyper-Threading) means two or more logical CPUs share one core's execution units. |
| **Isolated CPUs** | CPUs taken out of the scheduler's balancing (`isolcpus`, `/sys/devices/system/cpu/isolated`). Threads run there only when pinned there, so they suit workers. |
| **Kept for the control plane** | Every thread of the first physical cores, counted from CPU 0's, enough to hold CPU 0 and 1 on a small host and about a quarter of the CPUs on a large one. The suggestion never uses them; the grid hatches them. |
| **Machine** | Bare metal, or a virtual machine and its hypervisor (kvm, vmware, microsoft, xen, oracle...), from the DMI vendor and product and the CPU's `hypervisor` flag, as `systemd-detect-virt` names them. |

### Inside a virtual machine

A VM sees the vCPUs, sockets and NUMA nodes the hypervisor presents, not the host's own cores. Pinning a worker to vCPU 5 keeps it on vCPU 5. Which host core vCPU 5 runs on is the hypervisor's choice. For the pinning to help:

- pin the VM's vCPUs to host cores on the hypervisor;
- give the VM the host's NUMA layout (or keep it on one host node);
- keep its NICs (or virtual-function NICs) on the same node.

This is configured on the hypervisor, not in EasyOpen5GS. A VM's NICs usually report NUMA node "unknown".

## The CPU map

The grid nests **sockets**, then **NUMA nodes** inside each socket, then **physical cores**, then **logical CPUs**. On a host with SMT, a core's threads sit side by side in a dashed box. A host without SMT shows one cell per core. One socket and one node are not boxed. The grid wraps to the window: up to 32 CPUs the cells show the CPU number, the load and full chip names; up to 128 they are compact; above that each cell is small and its details are in its tooltip and its screen-reader label.

### Colours and markers

| On a CPU cell | Meaning |
|---|---|
| Background | Load over the last few seconds, from `/proc/stat`: plain under 5 %, then pale to deep amber at 5–25, 25–50 and 50–75 %, red from 75 %. A thin bar at the bottom shows the exact share; the larger cells also print it. |
| Hatched | Kept for the control plane and the rest of the host. |
| **iso** | An isolated CPU. |
| Short cyan bars | NIC queue IRQs that fire on this CPU (up to four, then a count). |
| Amber or red border | A warning or an error about a worker on this CPU (see Checks). |

| Chip | Meaning |
|---|---|
| Blue **UPF n** (**Un** when compact) | UPF worker *n*, a `glbx-fwd-n` thread, where the draft pins it. |
| Violet **SGW-U n** (**Sn**) | SGW-U relay *n*, a `glbx-relay-n` thread. |
| Dashed amber outline | Not deployed yet: the draft puts the worker here, but the running thread is pinned elsewhere or doesn't exist. |
| Dashed outline, no fill | Where that worker runs now, until the next deployment. |
| **UPF·m**, **SGW-U·m** (outline) | The function's main thread, on the CPU it last ran on. It handles signalling, timers and the bearers that stay off the workers. |
| **CP** with a count | Control-plane functions (AMF, SMF, MME...) whose main thread last ran here. Hover for their names. |
| **DB** | MongoDB, the subscriber database. |

Each NIC shows as a badge on its NUMA node, with the user-plane interfaces the core plan uses (**S1-U** for 4G radios, **N3** for 5G radios, **N6** for the data networks' egress) and its receive-queue count. A NIC whose node is unknown sits on the only node of a single-node host. On a multi-node host it is listed above the map as "NUMA node unknown". A VLAN, bond or bridge takes its node from the device under it.

## Changing the pinning

Only the native backend has workers. With the socket backend, choose **Native** in the UPF or SGW-U data plane card first.

- **Move:** drag a UPF or SGW-U chip onto another CPU. Dropping it on a CPU that holds another worker of the same function swaps them. That worker's `cpu_affinity` entry changes in the draft.
- **Add:** drag **+ UPF worker** or **+ SGW-U relay** onto a CPU. The worker is added at the end of the list, and **Workers** grows with it. Workers set to 0 (one per listed CPU) stays 0.
- **Remove:** select a chip, then **Remove worker** (or **Remove relay**). Later workers move up one number. The last worker can't be removed: switch the function to the socket backend instead.
- **Not pinned yet:** workers counted in **Workers** but missing from the CPU list. Place each on a CPU.
- **Without a mouse:** click or press Enter on a chip to select it, then click a CPU, Tab to a CPU and press Enter, or pick one in **Move to CPU…**. Escape cancels. Screen readers hear each CPU's number, node, sibling, load and what is on it, and each change is announced.

Changes go into the core draft. **Save draft** keeps them; **Review & deploy** shows the core's review with the `performance:` blocks of `upf.yaml` and `sgwu.yaml` that change. Deploying restarts the UPF, the SGW-U or both, whichever changed. Data stops for a few seconds, then the workers start on their new CPUs; phones stay attached. If the draft holds other core changes, they are deployed too. A hand edit to `upf.yaml` or `sgwu.yaml` wins: the plan follows the file's `performance:` block, so the map then shows the edited CPUs.

The table under the map lists each function's backend, its workers and CPUs in the draft, and where its worker threads run now.

### Use suggested layout

**Use suggested layout** asks the server (`GET /core/cpu-suggestion`, its `layout`) to place both functions from scratch, keeping each function's worker count, or up to four:

- one worker per **physical core**, never two on SMT siblings;
- the NUMA node of the function's NIC first: N3 (else N6) for the UPF, S1-U for the SGW-U;
- the control plane's cores and CPU 0 left alone, as are CPUs a control-plane function or MongoDB is pinned to;
- the UPF first, then the SGW-U on other cores;
- neighbouring cores when possible.

It fills the draft only; review and deploy as usual. On a host without SMT and with one node this gives the same CPUs as **Use suggested CPUs** on the cards.

## Checks

The grid applies the core plan's rules, the same as the UPF and SGW-U cards. An error blocks deploying:

- a CPU that doesn't exist on this host;
- a CPU listed twice;
- workers and CPUs that don't match;
- more than 32.

They are warnings, not errors:

- a CPU shared by the UPF and the SGW-U;
- every CPU pinned.

The grid adds warnings of its own:

| Warning | Why |
|---|---|
| A worker on a different NUMA node than its NIC | Every packet crosses between the nodes' memory and PCIe. Only on hosts with several nodes and a NIC whose node is known. |
| Two workers on SMT siblings of one core | They share one core's execution units, so each forwards less. |
| A worker on a control-plane CPU | It competes with the signalling functions, which are kept on those CPUs (or pinned there). |
| A worker on CPU 0 | CPU 0 handles much of the host's own work: timers and many interrupts. |
| A worker on an offline CPU | The function can't pin a thread there. |

## Shown only

These two are read here but not changed in this version:

- **Control-plane pinning.** The **Where the core runs** card lists the UPF's and SGW-U's threads, then each other Open5GS function and MongoDB, with the CPUs each may run on (`Cpus_allowed_list`) and the CPU it last ran on. Without pinning they may run on any CPU.
- **IRQ affinity.** The **Network interfaces** card lists each device-backed interface: its driver and bus address, NUMA node, receive and send queues, and each queue IRQ with the CPUs it may fire on (`smp_affinity_list`) → the CPU it fires on now (`effective_affinity_list`). The driver or irqbalance sets these. Configuration IRQs (virtio `-config` and the like) are left out.
