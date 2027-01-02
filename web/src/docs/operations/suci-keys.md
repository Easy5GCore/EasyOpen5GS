---
title: SUCI keys (5G subscriber privacy)
summary: The home-network keys the UDM uses to reveal the identity a 5G SIM conceals in its SUCI: profiles A and B, key IDs, rotation, retiring and deleting, and what to give the SIM vendor.
order: 7.6
routes: [/suci]
tags: [suci, supi, privacy, home network key, hnet, ecies, profile a, profile b, x25519, secp256r1, sim, pysim, ueransim, ef.suci_calc_info, routing indicator]
---

## Concepts

A SIM's permanent identity, the **SUPI** (its IMSI), must not travel over the radio in clear. A 5G phone sends a **SUCI** (subscription concealed identifier, TS 33.501 §6.12) instead: the MSIN part of the IMSI encrypted with the operator's **home-network public key**, plus the PLMN, a routing indicator, the **protection scheme** and the **key ID**. Only the UDM holds the matching private key, so only the UDM can reveal the SUPI.

- **Protection scheme 0, the null scheme**: no concealment; the identity goes in clear. A phone uses it when the SIM carries no key.
- **Scheme 1, ECIES profile A**: X25519 key agreement; the public key is 32 bytes.
- **Scheme 2, ECIES profile B**: secp256r1 (NIST P-256) key agreement; the public key is the compressed 33-byte point (02 or 03 followed by X).
- **Key ID** (home network public key identifier): 1 to 254 in Open5GS. The phone sends it in every SUCI so the UDM picks the right private key; several keys can be loaded at once.

Anyone holding a private key can reveal every SUCI made with its public key. The six sample keys every Open5GS source tree and package ships (`curve25519-1.key` … `secp256r1-6.key`) and the 3GPP test keys have public private halves: EasyOpen5GS never uses them and refuses to import them.

## How EasyOpen5GS does it

- The keys are part of the core plan (`suci.keys`: ID, scheme, public key, label, created, retired). The first save of the plan creates **profile A key 1** and **profile B key 2**; a plan without keys (an older installation) gets them at its next review or deployment, so the UDM stops loading the sample keys.
- A private key is generated on this host (or imported), checked against the exact format the UDM loads, and kept encrypted in the secret store. A deployment writes it to `/etc/open5gs/hnet/eo5gs-hnet-<id>-<curve>.key` (mode 0600, owner open5gs) and lists the keys the UDM loads in `udm.yaml`. No page, API call, job log or history entry ever shows a private key.
- Every change goes into the core draft: **Review & deploy** shows the files (key files appear without their content) and restarts only the UDM. Each deployment is a version in the core's **History**; a rollback never loses a key (keys added since come back retired).

## The page

- **Keys**: one card per key with its profile, status, the public key in every format (compressed and uncompressed hex, PEM) with copy buttons, and the scheme/key-ID pair to program. **What the UDM loads now** reads the running `udm.yaml` and checks each key file on the host.
  - *active*: the deployed UDM loads it. *new*: loaded after the next deployment. *retiring* / *reinstating*: the next deployment stops / starts loading it. *retired*: stored, not loaded. *deleting*: the next deployment removes it for good.
- **Generate key** (permission `suci.keys`): pick the profile, an optional key ID (default: the lowest free one) and a label. A key ID in use is refused: a key is never replaced in place.
- **Import key**: for SIMs already programmed with a key made elsewhere. Paste the private key as PEM (`PRIVATE KEY`, or `EC PRIVATE KEY` for profile B, unencrypted) or as 64 hex digits, under the key ID those SIMs carry.
- **Retire**: once deployed, the UDM stops loading the key; SIMs still using it can't register on 5G (4G is unaffected). The last key the UDM loads can't be retired. **Reinstate** undoes it.
- **Delete**: only a retired key whose retirement is deployed. The next deployment removes the file and the stored private key. There is no undo.
- **SIM programming**: for one key, or for every key the UDM loads (newest first), the values to give the SIM vendor, `EF.SUCI_Calc_Info` as pySim JSON and as hex, a worked pySim-shell session, and the UERANSIM `ue.yaml` fields.

## What to give the SIM vendor

- The **protection scheme** and **key ID**, and the **public key** (profile B: the compressed form).
- **Routing indicator** `0000` (Open5GS has one UDM and doesn't route on it).
- USIM service **n°124** (subscription identifier privacy) on. Service **n°125** off when the phone computes the SUCI (any 5G phone can), on when the SIM computes it (the SIM must support the profile).
- Or simply the `EF.SUCI_Calc_Info` JSON from the SIM programming section.

## Rotation, step by step

1. Generate a new key (a new ID; same or other profile) and deploy it. Both keys now work.
2. Program new SIMs with the new key and reprogram old ones as you can.
3. When no SIM uses the old key any more, retire it and deploy. Keep it retired a while: Reinstate is instant.
4. Delete it once you are sure.

## Best practices

- Never program SIMs with a key that isn't deployed: they can't register on 5G until it is.
- Keep EasyOpen5GS's database backed up: its secret store holds the private keys, and without them every 5G SIM programmed with them is dead after a rebuild.
- Prefer giving SIMs both a profile A and a profile B key: phones use the first one they support.

## See also

- [Configuration and deployment](/docs/operations/configuration-and-deploy)
- [Secret rotation and history masking](/docs/operations/secret-rotation)
