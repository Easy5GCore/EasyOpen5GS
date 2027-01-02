# Ownership by EasyManager

EasyManager manages an EasyCore cluster, on one VM or as an active/standby pair. An EasyOpen5GS core can be owned by it. This guide is the
contract between the two: the endpoints, their exact shapes, what ownership covers and how it ends. The protocol that
hands over the owner token is EasyCore-HA's `ownerclaim` package (v0.5.0), spec `ownerclaim.EasyOpen5GS`: product
`easyopen5gs`, code prefix `eo5gs-owner1:`, paths `/api/v1/owner/claim/hello` and `/api/v1/owner/claim`.

An HA pair is claimed once: the owner record, the code and the owner's service account live in the management database,
which the pair replicates.

## Becoming owned

1. A local administrator opens **Administration → Owner** and makes an owner code (`POST /api/v1/owner/code`,
   `users.manage`). The code names the core's management address and port, its HTTPS certificate fingerprint and a
   one-time secret. It is shown once, works once, lasts one hour and burns after 5 wrong attempts.
2. EasyManager runs the two-step claim (`ownerclaim.EasyOpen5GS.NewClient(code, timeout).Claim(ctx, coreInfo, owner)`).
   The claim's `owner` is the record EasyManager registers: `instance_id`, `name`, `product` (`easymanager`), `version`,
   `nodes` (1 to 4, each `{name, url, fingerprint}`) and `caller_addresses`.
3. The core makes the service account `easymanager-owner` (role `easymanager-owner`: every permission, like admin) and a
   token `eo5g_<prefix>_<secret>`, sealed in the claim's answer. The token works only from `caller_addresses`
   (empty: from anywhere).
4. EasyManager then tells the core its web URL and addresses with `PUT /api/v1/owner`.

A node EasyManager creates is claimed without a code: see [Unattended install](unattended-install.md) (claim at birth,
EasyCore-HA v0.5.0's preseed mode). The same endpoints serve it; a caller outside the preseed's `caller_addresses` gets
`403 owner.caller_not_allowed`. A root user makes a code locally with `easyopen5gsctl owner code --json`.

Claim errors are `ownerclaim`'s (`owner.no_code`, `owner.code_expired`, `owner.code_burnt`, `owner.code_used`,
`owner.already_owned`, `owner.bad_proof`, `owner.replay`, `owner.stale`, `owner.malformed`, `owner.rate_limited` with
`Retry-After`, `owner.invalid`, `owner.account_exists`). The claim endpoints are public (the proof is the authentication)
and rate limited per address (a burst of 6, then one every 10 seconds).

## Endpoints

| Endpoint | Who | Purpose |
| --- | --- | --- |
| `POST /api/v1/owner/claim/hello` | public | claim step 1 |
| `POST /api/v1/owner/claim` | public | claim step 2 |
| `GET /api/v1/owner` | any signed-in user | state and record (the code only for `users.manage`) |
| `POST /api/v1/owner/code` | `users.manage` | make the owner code (body `{address?}`) |
| `DELETE /api/v1/owner/code` | `users.manage` | revoke it |
| `POST /api/v1/owner/release` | `users.manage` (or the owner token) | release; audited |
| `PUT /api/v1/owner` | owner token | update the record |
| `POST /api/v1/owner/rotate` | owner token | rotate the token |
| `POST /api/v1/owner/sso` | owner token | one-time sign-in link |
| `GET /api/v1/owner/nodes` | owner token or owner sign-in | both nodes with their pins |
| `POST /api/v1/owner/dns/sso` | owner token | the core relays a sign-in link for an EasyDNS node (until EasyManager owns EasyDNS itself) |
| `POST /api/v1/owner/dns/transfer` | owner token | EasyDNS's transfer code, so EasyManager takes EasyDNS over |
| `GET /api/v1/ui/nav` | any signed-in user | the navigation the caller may open |
| `GET /sso?ticket=` | the browser | spend a ticket (not under /api/v1) |

Any other caller of an owner-only endpoint gets `409 managed_by_easymanager`.

### GET /owner

```json
{"owned": true,
 "owner": {"instance_id": "...", "name": "...", "product": "easymanager", "version": "...", "url": "https://...",
           "management": "192.0.2.50", "transit": "198.51.100.50", "address": "203.0.113.50",
           "nodes": [{"name": "a", "url": "https://...", "fingerprint": "..."}], "caller_addresses": ["..."],
           "claimed_at": "...", "claimed_from": "...", "updated_at": "...", "account_id": 7,
           "account": "easymanager-owner", "token_prefix": "1a2b3c4d"},
 "areas": ["core","network","ha","links","dns","backup","config","system"],
 "code": {"id": "...", "state": "used", "address": "...", "fingerprint": "...", "created_at": "...", "expires_at": "...",
          "created_by": "...", "failures": 0},
 "instance_id": "<this core's instance ID>"}
```

### PUT /owner (owner token)

Request (the record is replaced as a whole, except what is left out):

```json
{"name": "manager-west", "product": "easymanager", "version": "0.1.0", "url": "https://manager.example.com",
 "management": "192.0.2.50", "transit": "198.51.100.50", "address": "203.0.113.50",
 "nodes": [{"name": "a", "url": "https://198.51.100.5", "fingerprint": "<sha256 hex>"}],
 "caller_addresses": ["198.51.100.5/32"]}
```

`name` (1-128) and `nodes` (1-4) and `caller_addresses` (up to 16) are required; `product`, `version`, `url`,
`management`, `transit` and `address` are optional. `url` is an http(s) URL without credentials, query or fragment;
the three addresses are IP addresses. The owner token's allowed sources follow `caller_addresses`. Response: 200 with
the record (as in GET /owner's `owner`). Errors: 409 `managed_by_easymanager` (not the owner token), 404
`owner.not_owned`, 422 `owner.invalid`.

### POST /owner/rotate (owner token)

Request: `{"grace_minutes": 0}` (0-60, optional; the old token stops at once or after the grace). Response 201:

```json
{"token": "eo5g_..._...", "token_prefix": "...", "old_prefix": "...", "old_valid_until": null}
```

`old_valid_until` is a time when a grace was given. The new token has the same account and allowed sources.

### POST /owner/sso (owner token)

Request: `{"user": "alice", "display_name": "Alice", "role": "admin", "return_to": "/network"}`. `user` is 1-64 of
`A-Za-z0-9._@+-`; `role` is any role of the core except `easymanager-owner`, `ims-link` and `dns-link` (never more than
admin); `display_name` and `return_to` are optional. `return_to` must be a path on this core: one leading `/`, not `//`,
no backslash, no control character, not `/sso`.

Response 201: `{"url": "/sso?ticket=...", "expires_at": "..."}`. The URL is relative to the core's origin. It works once,
within 60 seconds. `GET /sso?ticket=...` spends it, opens a normal web session (cookie `easyopen5gs_session`) and
answers `303` to `return_to`. A used, expired or unknown ticket answers `401`; opening links is rate limited (429).
The session is marked via-owner (`GET /auth/me` has `via_owner: true`), takes the given role, shows as
`<user> via EasyManager` in the audit log, passes the owned-write check, lasts at most 8 hours and ends when the
ownership does. The role decides the permissions: a via-owner `admin` is the full built-in admin (users, full backups,
Advanced editing, power), `operator` and `viewer` likewise. It can never act on the `easymanager-owner` account
(tokens, edit, disable, delete, role: `403 owner.sso_session`). It has no password, second factor, passkeys or API tokens of its own (`403 sso.personal_scope`).

### POST /owner/release

No body. 200 with the released record. The owner record, the service account (with its tokens and sign-ins) and the code
go; every setting stays; the core runs standalone. Audited (`owner.release`, by `local` or `owner`).

## What is owned

While owned, every configuration write answers **409** with problem code and type `managed_by_easymanager`
(`urn:easyopen5gs:problem:managed_by_easymanager`), a plain-English `detail` and `manager_url`, unless the caller is the
owner token or an owner SSO session. A caller who lacks the operation's permission still gets 401 or 403.

| Area | Covers |
| --- | --- |
| `core` | core plan and site, deploy, IMS settings, SUCI key changes |
| `network` | apply, confirm and revert host network changes |
| `ha` | pairing, join codes, switchover, rekey, reseed, dissolve, upstream and BFD settings, ePDG pair settings |
| `links` | EasyIMS pairing codes, link settings, approving or rejecting link changes, unlinking |
| `dns` | EasyDNS adopt, network, handover, switchover and release |
| `backup` | backup settings, schedule, targets, age key, full-backup restore |
| `config` | components (settings, drafts, Advanced files, review, apply, rollback), chrony, secrets, history rollbacks |
| `system` | host settings, time, TLS, log shipping destinations |

Not owned: subscribers (import, export, edit), SUCI key reads, local users, roles, service accounts and passwords,
alert acknowledgement, maintenance on/off, previews and lookups, diagnostics and tools (iperf, speed tests, traces,
logs, destination tests), operational actions (service restarts, reboot, RAN block, backup files) and the link and HA
peer protocols. The list is `internal/api/owned.go`; a test fails when a new write operation is in neither list.

## The cluster view

`GET /api/v1/ha/cluster` carries `manager` while owned:
`{name, version, management, transit, address, url, health, seen_at}`. `health` is `ok` when the owner token was used in
the last 2 minutes, `unknown` up to 10 minutes and `failing` after. `seen_at` is the last use (the claim, at least).

## The nodes and the console

`GET /owner/nodes` answers `{"nodes":[{"letter":"a","name":"...","url":"https://...:port","fingerprint":"AA:BB:..."}]}`:
each node writes its own row into the replicated management database at startup and whenever its certificate changes
(the active node also records its peer's, verified against the peer's CA), so either node answers for both. Pin the
other node from the answer and call its own `/owner/sso`.

`POST /owner/dns/sso` (owner token) takes `{user, display_name, role, return_to, node?}` (`node` is `a` or `b`; absent: the
active EasyDNS node), calls that node's `/owner/sso` with the DNS owner token the core holds and answers 201
`{"url":"/sso?ticket=...","node":{"name","letter","url","fingerprint"}}`, using the pin the core already holds.

## EasyDNS: EasyManager owns it itself

EasyManager owns every subsystem directly. EasyDNS starts out owned by the core (the core adopts it with its owner
codes); EasyManager then takes it over:

1. EasyManager (owner token) calls **`POST /owner/dns/transfer`** on the core. The core asks the EasyDNS pair's active
   node, with the DNS owner token it holds, for a transfer code (EasyDNS `POST /owner/transfer`) and answers 201
   `{"code":"edns-owner1:...","fingerprint":"AA:BB:...","address":"192.0.2.53:8443","node":"a","expires_at":"..."}`. The code is
   one use and valid one hour. Show the fingerprint to the operator, pin it.
2. EasyManager claims EasyDNS directly with that code (the standard owner claim of EasyDNS, claimer product
   `easymanager`). See EasyDNS's guide `easymanager-ownership.md`. If EasyDNS has no owner, EasyManager claims it with a
   local owner code the same way and no transfer is needed.
3. EasyDNS makes EasyManager the owner and this core its **delegate**: the same token with the role `core-delegate`. The
   core's next live read (within 15 seconds) sees it (`GET /owner/role` on EasyDNS says `delegate`) and `GET /easydns`
   carries `owner: {role: "delegate", product: "easymanager", name, manager_url}`; `GET /ha/cluster` carries
   `pairs[dns].owner: {product: "easymanager", name, url}`.

As a delegate the core keeps the DNS plan, the appliances and telecom DNS, its link and the lookups. It no longer
adopts, retries, releases, changes the servers' network or runs the handover and its rollback: each
answers `409 managed_by_easymanager` with `manager_url` (the DNS page shows **Managed by EasyManager** and **Open
EasyManager**), and `POST /owner/dns/sso` answers the same: EasyManager signs in to EasyDNS directly with EasyDNS's own
`/owner/sso`, so the DNS console proxy goes straight to EasyDNS. The EasyDNS pair's Make Active still works from the core's diagram
(and from EasyIMS's, which reaches it through the core): the switchover is an operation, not configuration, and
EasyDNS's delegate scope holds it and nothing else of high availability. EasyManager switches the pair directly with its
owner token.

If EasyManager releases EasyDNS, ownership goes back to this core with the token it kept; the next live read clears the
delegate state and the core owns EasyDNS again.

`GET /ui/nav` is the sidebar as data (`{product, sections:[{id,title,items:[{path,label,icon,permission,scope,exact,children}]}]}`),
only the items the caller's role allows. `scope` is `pair` (the active node serves it) or `node` (each node has its own).
Component groups have `path: ""` and `children`.

Embedded (EasyManager's proxy sends `X-Forwarded-Prefix: /p/<node>` and `X-Easy-Embed: 1`): `index.html` carries
`the prefixed asset URLs` and `window.__EASY__ = {base, embed}` (its hash is in the CSP), absolute redirects include the prefix, the
page has no sidebar, top bar or sign-in page, and framing by the same origin is allowed (`X-Frame-Options: SAMEORIGIN`,
`frame-ancestors 'self'`; without `X-Easy-Embed` it stays `DENY` / `'none'`). A `401` posts `{source:"easy-app",type:"auth"}`
to the parent; the page posts `{source:"easy-app",type:"ready"|"route",path,title}`; the console may post
`{source:"easymanager",type:"navigate",path}` (same origin only).

## Ending it

A local administrator releases from **Administration → Owner** (confirmation, audited), or `POST /owner/release`. The
owner's service account cannot be edited, deleted or given tokens while the core is owned.

## TLS key changes

The API certificate renews itself 30 days before it ends and keeps its key, so a pin on the key (the `spki` in `GET /api/v1/owner/nodes`) survives every renewal. A deliberate key change is made in two steps: `POST /api/v1/system/tls/stage` (source `issue`, or `upload` with `certificate` and `key`) makes the next key and shows `next_spki`; the owner records it and acknowledges it with `POST /api/v1/owner/pins/ack {"spki"}`; `POST /api/v1/system/tls/activate {"spki"}` serves it, and answers `409 tls.not_acknowledged` before the acknowledgement unless `"force": true`. EasyManager does all three in one call (`POST /api/v1/cluster/pins/roll`).
