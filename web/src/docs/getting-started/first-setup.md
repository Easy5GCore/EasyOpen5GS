---
title: First setup
summary: The core setup wizard step by step, from the core type and PLMN to networking, data networks, review and deploy, and the first subscriber.
order: 2
routes: [/core, /]
tags: [setup, wizard, core setup, core settings, PLMN, MCC, MNC, TAC, network name, slices, S-NSSAI, DNN, APN, UE pool, NAT, review, deploy, history, rollback, first subscriber]
---

The core setup wizard at [Core settings](/core) builds one desired state for the whole Open5GS core, shows you exactly what it will change, and deploys it as one job. The defaults are chosen so that a fresh host can go **Next → Next → Review → Deploy** and end up with a working 4G + 5G core on its own address.

The page is called **Core setup** until the first deployment and **Core settings** after it. It is the same wizard: run it again whenever you want to change something.

## How the wizard works

- The steps sit in the centred strip at the top: **1 Core**, **2 Networking**, **3 Data networks**, **4 Review**, **5 Deploy**. **Back** and **Next** under each step move through them; you can also click a step directly.
- Every change is kept in a **draft**. **Save draft** in the bar at the bottom stores it without touching the running core; **Discard** goes back to the saved draft. Nothing changes on the host until you deploy.
- **Review & deploy** saves the draft and opens the review. The review always shows the saved draft.
- If the saved draft has problems, a box above the steps lists them, each with a link to the step that fixes it. The deployment refuses a draft with errors; warnings are only advice.
- **History** at the top right lists every deployed version. Previewing one shows what rolling back would change; rolling back redeploys that version.

## Step 1: Core

**Core type** decides which Open5GS network functions run; the others stay stopped and disabled.

| Choice | Runs | When |
|---|---|---|
| 4G (EPC) | MME, SGW-C, SGW-U, SMF, UPF, HSS, PCRF, NRF, SCP | LTE phones and eNodeBs only. |
| 5G standalone | AMF, SMF, UPF, AUSF, UDM, UDR, PCF, NSSF, BSF, NRF, SCP | 5G SA phones and gNodeBs only. |
| 4G + 5G (default) | all 16 | Both at once, sharing one SMF, one UPF and one subscriber database. |

**Network identity**:

- **MCC** (Mobile Country Code), 3 digits. `999` and `001` are reserved for test networks; the default is `999`.
- **MNC** (Mobile Network Code), 2 or 3 digits. Leading zeros count: `01` and `001` are different networks. The default is `70`.
- Together they form the **PLMN** (public land mobile network) identity. Every SIM's IMSI starts with the MCC and MNC, so they must match your SIMs.
- **Tracking area codes (TAC)**: the area numbers your base stations broadcast, comma-separated. A phone in an area the core doesn't list is refused. The default is `1`.
- **Network name** and **Short network name**: what phones show as the operator. The MME and AMF send them when a phone attaches.

**Advanced: core identifiers and slices** (folded away; keep the defaults unless another MME or AMF shares the network):

- **MME group ID** (0–65535, default 2) and **MME code** (0–255, default 1) form the GUMMEI, the MME's identity towards eNodeBs and phones. 4G only.
- **AMF region ID** (0–255, default 2), **AMF set ID** (0–1023, default 1) and **AMF pointer** (0–63, default 0) form the GUAMI, the AMF's identity. 5G only.
- **Network slices (S-NSSAI)**: the slices the AMF offers. **SST** (Slice/Service Type) says what a slice is for: 1 mobile broadband, 2 low latency, 3 IoT. **SD** (Slice Differentiator) is optional, 6 hex digits, to tell slices of one type apart. The default is one slice, SST 1 without SD. Your gNodeBs must offer the same slice.

## Step 2: Networking

Pick how base stations reach the core: **L3 — routed** (the default) or **L2 — simple**. [L2 or L3 networking](/docs/getting-started/l2-vs-l3) explains the difference in detail.

In **L2**, one row per RAN interface the core type needs:

| Interface | Function | Protocol | Carries |
|---|---|---|---|
| S1-MME | MME | SCTP 36412 | eNodeB signalling |
| S1-U | SGW-U | GTP-U, UDP 2152 | eNodeB user data |
| N2 | AMF | SCTP 38412 | gNodeB signalling |
| N3 | UPF | GTP-U, UDP 2152 | gNodeB user data |

For each, pick the **interface** and an **address** it already has, or **Add a new address…** with its prefix length (for example `192.0.2.11/24`). New addresses are put on the interface when you deploy. The wizard starts with every interface on the management address, except N3 in 4G + 5G, for which it proposes the next free address on the same subnet. Make sure no other device on that network uses it.

> [!IMPORTANT]
> In 4G + 5G, **S1-U and N3 need different addresses**. The SGW-U and the UPF both receive GTP-U on UDP port 2152, and only one program can listen on an address and port. S1-MME and N2 can share an address with each other and with either, because they use different SCTP ports.

In **L3**, fill in the transit link and the service block; [L2 or L3 networking](/docs/getting-started/l2-vs-l3#l3-routed) lists every field.

## Step 3: Data networks

A **data network** (DNN in 5G, APN in 4G) is what a phone asks for to get a data session and an address. The wizard starts with `internet`.

- **Name**: what phones request in their APN setting. Subscribers list the data networks they may use.
- **UE address pool**: the addresses phones get, as a prefix (default `10.45.0.0/16`, 65,534 phones). It must not overlap another pool or a host interface.
- **Gateway**: the core's own address in the pool, on the `ogstun` interface. Empty means the first address.
- **DNS servers**: handed to phones (default `8.8.8.8, 1.1.1.1`). Open5GS gives every data network the same list, so all lists are combined.
- **MTU**: the largest packet phones send (default 1400, which leaves room for the GTP-U tunnel headers). One value applies to every data network.
- **NAT to the internet**: masquerade the pool behind this host's address, so the internet can answer without routes back to the phones. On by default.

**Add IMS data network** adds `ims` with its own pool and a **P-CSCF addresses** list: the SIP entry point of an IMS core (for example EasyIMS) that phones register with for voice.

**Internet access → NAT interface**: where phone traffic leaves the host. The default, *Default route*, follows the interface that holds the default route.

## Step 4: Review

The review renders the saved draft and compares it with the host:

- **Problems**: errors stop the deployment; each links to the step that fixes it.
- **Network**: what changes on the host network (addresses added, OSPF, the UE NAT). Changes that could cut the host off or interrupt traffic are listed with a checkbox each; tick them all to confirm you expect them.
- **Listeners**: every socket the network functions will open, with the RAN-facing ones marked.
- **Files**: every Open5GS and host network file, new, changed, unchanged or removed. Click one to compare it with what is on the host now.
- **Services**: which Open5GS services start, restart or stop, and why. Restarting the MME or AMF makes phones attach again; restarting a gateway drops data sessions until phones set them up again.

**Deploy** asks once more, then starts the deployment.

## Step 5: Deploy

The deployment is one job: write the files (the current ones are kept in the history), apply the network change, then start or restart the services in dependency order and check each one is running and listening on its addresses. If a step fails, the previous files and addresses are put back and the services restarted with them. **Full log and file diffs** opens the job's complete log.

## After the deployment

1. The [Overview](/) shows the network functions, base stations, phones and sessions, refreshed every 5 seconds. **Where base stations connect** lists the addresses to configure in your eNodeBs and gNodeBs.
2. Add your SIMs under [Subscribers](/subscribers): IMSI, K and OPc (or OP) from the SIM sheet, and the data networks they may use. **Import CSV** adds many at once.
3. Point your base stations at the core: the MCC, MNC, TAC and slice must match step 1.

## Common mistakes

- **The MNC doesn't match the SIMs.** `70` and `070` are different networks. Check the first five or six digits of the IMSI.
- **S1-U and N3 on one address** in 4G + 5G. The review refuses it; add a second address for N3.
- **A UE pool that overlaps the LAN.** Phones then get addresses that collide with real hosts. Keep the pools in a range nothing else uses.
- **A new address someone else uses.** The wizard can't see other devices; pick a free one.

## See also

- [L2 or L3 networking](/docs/getting-started/l2-vs-l3)
- [Install](/docs/getting-started/install)
- [Configuration and deploy](/docs/operations/configuration-and-deploy)
- [Firewall](/docs/network/firewall)
