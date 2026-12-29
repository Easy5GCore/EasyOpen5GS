---
title: DNS
summary: The DNS page: the EasyDNS servers this core owns and their link, every record the core publishes to them and why, their network (OSPF, announced addresses) changed from the core, lookups at ns1, ns2 and the floating addresses, the handover that makes EasyDNS the only authoritative DNS, and this core's own BIND (a forward-only cache after the handover).
order: 7
routes: [/dns]
tags: [DNS, EasyDNS, zone editor, override, SRV, NAPTR, CNAME, TXT, AAAA, BGP, eBGP, UE pools, multihop, BFD, dns.bgp, BIND, named, forward-only cache, dns.mode, Take DNS Back, ns1, ns2, records, zones, DNS manifest, dns-link, owner code, lookup, dig, OSPF, transit, floating address, handover, resolver, UE DNS]
---

The **DNS** page holds everything about this core's DNS. Once the core owns EasyDNS servers, EasyDNS's own UI leaves their network and records to this page: EasyDNS shows "Managed by EasyOpen5GS" and points here.

## Concepts

- **EasyDNS servers.** One EasyDNS node, or a pair (Node A and Node B), that this core owns with their owner codes. ns1 is Node A's loopback and ns2 Node B's: each always answers on its own. The floating authoritative and recursive addresses move with the active node.
- **The DNS manifest.** Every zone and record this core's plan makes (`GET /link/dns`), with the rule that made each record and the plan field behind it. EasyDNS follows it and serves the records; nothing in it is secret.
- **One network model.** A pair keeps one network model on its active node, and each node renders it with its own transit address, router ID and loopback. The core changes the model on the active node only, then brings the standby up to date; it never pushes Node B's network on its own.
- **Core BIND (Local).** Until the handover, this core's own BIND (named) holds the core's zones and answers the core's network functions and UEs on the core's DNS address. After it, BIND holds no zone: it is a forward-only cache of ns1 and ns2 for its own host (127.0.0.1), and EasyDNS is the only authoritative server.
- **BGP with the core.** Phones ask EasyDNS by their own addresses (the UE pools are not NATed toward EasyDNS), so EasyDNS must route its answers back to them. The adoption's **BGP** step peers every core node with every EasyDNS node, loopback to loopback (multihop 2, BFD): the core announces the UE pools whose phones ask the core's DNS (and the announced ones) and accepts nothing; EasyDNS accepts those pools alone (a custom import policy behind its guard) and announces nothing over BGP, its addresses stay in OSPF. EasyDNS runs AS 65020 unless its network already has BGP. The EasyDNS neighbors are in the core plan (`dns.bgp`) and show on the Network page's routing views as "EasyDNS Node A" and "EasyDNS Node B", next to EasyIMS.
- **DNS mode.** `dns.mode` in the core plan: `local` (BIND authoritative) or `easydns` (after the handover, with `dns.servers` the EasyDNS name servers).

## Tabs

The sections sit centred above the page; **History** at the top right lists the core plan's versions.

### EasyDNS Servers

The EasyDNS servers this core owns and the EasyDNS link (see [Pairing with EasyDNS](/docs/packet-core/ims-and-voice#pairing-with-easydns)). **Pair with EasyDNS** starts with the owner codes; the card then follows the setup step by step (claim, addresses, network, pair, token, source, DNS, verify), shows each node's role (Active green, Standby blue), and offers **Retry**, **Switchover** and **Release**.

### Records

**Your Records** is the zone editor: records of your own in the core plan (`dns.records`), next to the generated ones. Each has a **Name** (absolute, without the trailing dot; SRV and NAPTR names may start with underscore labels such as `_sip._udp`), a **Type** and its **Value**, and an optional **TTL** (empty: the zone's):

| Type | Value |
| --- | --- |
| A | An IPv4 address. With **Override** ticked, the name is one of the core's own (amf, nrf...) and this address answers it instead of the generated one: every NF and phone that reaches it by name follows, while the NF itself still listens on its own address. |
| AAAA | An IPv6 address. |
| CNAME | Another name (a CNAME's name holds no other record, so never one of the core's own names). |
| SRV | Priority, weight, port and target: `0 0 5060 sip.example.net.` |
| NAPTR | Order, preference, `"flags"`, `"service"`, `"regexp"` and the replacement: `10 50 "s" "SIP+D2U" "" _sip._udp.example.net.` |
| TXT | Text, quoted when it is not already. |
| MX | Preference and mail server: `10 mail.example.net.` |
| PTR | A name, in a reverse zone. |

A name inside one of the core's zones joins it; any other name gets a zone of its own, shared by the records under the shortest such name. Target names are made absolute. **Table** lists them with any problem the draft has; **Advanced** shows them as zone-file lines (`name [ttl] [IN] type value`, `; override` after an override) in the code editor, taken back as you type once every line reads (a line that does not is named and nothing is taken until it does). **Save** stores the draft; **Review & deploy** is the same review and deployment as Core setup, after which EasyDNS gets the new revision (and, in DNS mode local, this core's BIND serves them). **History** at the top right lists the core plan's versions. Generated records are not in the editor: they follow the core plan.

**Hand edits of the NF files.** The core renders every NF's listeners and peers as names of its zones (`amf.5gc...`, `http://nrf.5gc...:7777`). When an NF file is edited by hand (its Advanced editor, a file apply or rollback, or over SSH), the core compares it with its own rendering and gives EasyDNS the names the file now needs (rule **Hand Edit**, `nf.hand-edit`): another name in place of the plan's answers the address the plan's name has; a listener moved to an address takes the plan's name along, so the peers that use the name follow; an advertised name (`advertise:`) answers the listener's address. The files are only read, never written. A change is seen at once from the UI and within the file watcher's scan (about 20 seconds) from SSH; EasyDNS gets the new revision from its next long poll.

**Last Change** on the Source Link card is the check after every new revision (a deployment, your records, EasyIMS's IMS zones, a hand edit): EasyDNS must take the revision within two minutes, then every name server must answer each changed record (up to 16) as published. **In Step** is green; **Not In Step** is red and lists what failed (it is also in the audit log, action `easydns.sync`).

Every zone the core publishes, its purpose and its records grouped by rule. Open a zone to see each record's name, type, TTL and data, **Generated From** (the rule and the plan field) and its **Scope**:

| Scope | Meaning |
| --- | --- |
| Global | Answered to every client EasyDNS serves. |
| Host Local | A loopback address that means something on this core only: EasyDNS answers it only to this core's own addresses. |

The **Source Link** card shows EasyDNS's own view of this core: its state, the revision it accepted against the one published, its zone and record counts, conflicts, and a hold with its reason. The generated records are read-only: change the core plan and they follow its next deployment.

### Network

Each node's identity (role, management, transit, name server, pair link), then the shared model: interfaces with what the active node runs live, OSPF on each transit, the announced prefixes, BGP neighbors and static routes. Cost, priority, hello, dead and BFD are edited in place on each transit; **Advanced: Whole Model** opens the whole model as JSON for every other field.

**BGP With The Core** lists every core node's session with every EasyDNS node (state, how long it has been up, prefixes sent and received, BFD), read from each core node's own FRR, then **Routes Back To The Phones**: whether EasyDNS's active node has a BGP route to each UE pool. Re-run the adoption on the EasyDNS Servers section to set the peering up again.

**Review & Apply** in the bottom bar runs EasyDNS's own preview on the active node: whether anything changes, its problems and warnings, and the files it rewrites, as diffs. The core adds a problem when the model drops the management address it reaches the node at. **Apply** starts a job: the active node applies the change, the core confirms it before EasyDNS's deadline (unconfirmed, EasyDNS reverts it by itself), then the standby is brought up to date. **Last Change** shows the outcome:

| Outcome | Meaning |
| --- | --- |
| Running | The core is applying the change and will confirm it. |
| Unchanged | The node already ran the model. |
| Applied | Applied and confirmed in time: it is kept. |
| Failed | EasyDNS refused or reverted it; the error says why. |

### Lookup

Asks an EasyDNS name server for a name, as a phone or a network function would: **ns1 (Node A)**, **ns2 (Node B)** on a pair, the **Authoritative Floating** or **Recursive Floating** address, or **Another Address**. EasyDNS's active node sends the query. **No Recursion** asks without the RD flag (the server answers from its own zones only), **TCP** asks over TCP, **DNSSEC** asks for signatures. The answer shows its response code (NOERROR, NXDOMAIN, SERVFAIL, REFUSED...), the header flags in words, the time taken, and the answer, authority and additional sections. The last ten lookups stay listed.

### Handover

Makes EasyDNS the only authoritative DNS of the core's names. The section shows what changes on the core (the name servers, BIND on each core node, the resolver for the core's zones, each data network's UE DNS, the SMF's DNS list, the DNS address), the checks run now and the steps. **Hand Over to EasyDNS** in the bottom bar asks one confirmation, then runs a job:

| Step | What it does |
| --- | --- |
| EasyDNS Checks | EasyDNS is verified: this core is its source with every record accepted, its DNS is deployed, the pair is in step, its lookups answer; the BGP sessions with the core are up and EasyDNS routes every UE pool back to the core. |
| Lookups From This Core Node | This core node gets the core's names right from ns1 and ns2, and so does a query sent from each UE pool's gateway address (it proves the answer finds its way back to the phones). |
| Lookups From The Other Core Node | So does the other core node (a request signed with the pair key, answered signed; a single core skips it). |
| Core Deployment | The core plan in force is deployed in DNS mode easydns: the phones keep their DNS address (on L3 EasyDNS answers the core's DNS /32 as a floating address; on L2 they get EasyDNS's floating recursive address), the resolver uses ns1 and ns2, BIND becomes a forward-only cache of them (127.0.0.1, no zones), the names must resolve through it, and the core's DNS /32 leaves the host. |
| Route Withdrawn | No router announces the core's DNS /32 into OSPF any more (L3 only). |
| EasyDNS Takes The Address | EasyDNS holds the /32 on its own dummy, announced into OSPF, with a floating listener; the standby is brought up to date (L3 only). |
| Verify | Lookups at ns1, ns2 and the adopted address, and EasyDNS's checks again. |

Any failed step rolls back in reverse: **EasyDNS Drops The Address**, **Core Back To BIND** (DNS mode local: BIND holds the zones again, the /32 comes back), **BIND Answers**. **Take DNS Back** runs the same rollback on request. The core cannot release its EasyDNS servers while the handover is done (`easydns.handover_active`): take the DNS back first.

**The phones keep their DNS address.** On an L3 core the data networks' DNS list does not change: the core's DNS /32 stays in it and EasyDNS takes it over as a floating address, so smf.yaml is identical before and after, no function restarts and no session drops. On an L2 core there is no /32 to move, so the core's DNS address in the list becomes EasyDNS's floating recursive address (never ns1 or ns2, which are per-node); the handover refuses when EasyDNS has no recursive float, and that change restarts the SMF.

**SMF DNS Slots: Two.** Open5GS's SMF hands UEs the first two IPv4 DNS servers of all data networks combined; the preview warns which servers are dropped.

### Core BIND (Local)

This core's own BIND: the state of `named.service`, the addresses it listens on, and in DNS mode local its recursion, the DNS servers handed to UEs and its zones; after the handover, the EasyDNS servers it forwards to (and no zones). **Edit the BIND Files** opens the BIND component (`/config/dns`), whose files are rendered from the core plan (hand edits are kept). Once EasyDNS is owned and before the handover, the section says "EasyDNS is linked: hand over to make it the only authoritative DNS".

## API

| Operation | Permission |
| --- | --- |
| `GET /easydns/network` | easydns.read |
| `POST /easydns/network/preview` | easydns.manage |
| `POST /easydns/network/apply` (a job) | easydns.manage |
| `POST /easydns/lookup` | easydns.read |
| `GET /easydns/bgp` (the sessions and the routes back) | easydns.read |
| `GET /easydns/handover` (preview and checks) | easydns.read |
| `POST /easydns/handover/apply` (a job, `confirm: true`) | easydns.manage |
| `POST /easydns/handover/rollback` (a job) | easydns.manage |
| `GET /link/dns` | config.read |
| `PUT /link/ims/dns` (EasyIMS publishes its IMS zones) | the EasyIMS link token |
| `GET /link/ims/dns` | the EasyIMS link token or config.read |
| `POST /link/dns/lookup` (EasyIMS asks ns1, ns2, auth or recursive) | the EasyIMS link token or config.read |

## Troubleshooting

| Symptom | Cause | Fix |
| --- | --- | --- |
| `easydns.not_adopted` on Network or Lookup | The core owns no EasyDNS server | Claim them on the EasyDNS Servers section |
| `easydns.busy` on Apply | The setup, a release or another network change is running | Wait for it to finish |
| Review shows "drops the management address" | The model no longer has the address the core reaches the node at | Keep that address, or change it on EasyDNS's console |
| Last Change: Failed, reverted | The change cut the core off from EasyDNS before it confirmed | EasyDNS rolled it back by itself; fix the model and apply again |
| Hand Over stays disabled | A blocker or a failed check (listed above the changes) | Fix what it names, then **Run Checks Again** |
| Check "routes to the UE pools" failed | EasyDNS has no BGP route back to a pool | Check the sessions on the Network section (TCP 179 and BFD through the router), re-run the adoption |
| Check "phones on <DNN>" failed | A query from the pool's gateway gets no answer | The same: EasyDNS cannot route the answer back |
| Last Change says Not In Step: revision | EasyDNS did not take the new revision | The Source Link card's state and last error (held, conflicts, unreachable) |
| Last Change says Not In Step: a record at ns1 or ns2 | EasyDNS took the revision but answers otherwise (a conflict with another source, an override on EasyDNS) | Look the name up on the Lookup section |
| Rolled Back at Route Withdrawn | Another router still announces the core's DNS /32 | Remove it there and hand over again |
| Lookup: REFUSED | The name is outside EasyDNS's zones and recursion is not allowed for that server | Ask the recursive floating address, or check the zone on Records |
