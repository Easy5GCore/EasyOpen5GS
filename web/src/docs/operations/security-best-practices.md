---
title: Security best practices
summary: What needs protecting on a 4G/5G core, how EasyOpen5GS protects secrets, subscriber keys, logs and the GUI, and a checklist for management access, the firewall, TLS and component updates.
order: 7
routes: [/secrets, /system]
tags: [security, hardening, secrets, KEK, encryption, TPM, subscriber keys, Ki, K, OPc, redaction, TLS, certificate, CA, management network, firewall, updates, upgrades, two-factor, MongoDB]
---

A mobile core holds the keys that authenticate every SIM, the identities and locations of its subscribers, and the controls of a mobile network. This page explains how EasyOpen5GS protects each of them, and what you should do on top.

## What needs protecting

| Asset | If it leaks or is misused |
|---|---|
| **Subscriber keys** (K, OPc) | Anyone with them can clone the SIM's identity and attach as that subscriber |
| **Management access** (GUI, API tokens, SSH) | Full control of the network, its subscribers and its configuration |
| **Signalling and logs** | Subscriber identities (IMSI, MSISDN), locations (cell IDs) and session details |
| **RAN-facing interfaces** (S1-MME, N2, S1-U, N3) | Rogue base stations, forged signalling, or user-plane traffic injected into GTP tunnels |
| **Internal interfaces** (SBI, PFCP, Diameter, MongoDB) | Forged authentication, session or policy requests, or direct access to subscriber data |

## How EasyOpen5GS protects them

### Secrets

Passwords and keys found in configuration files (database passwords, the log-shipping SSH keys…) are moved into an encrypted secret store:

- A 256-bit key-encryption key is sealed with `systemd-creds`, bound to the host's TPM when it has one, in `/etc/easyopen5gs/credentials/`. Each secret is encrypted with its own data key (AES-256-GCM).
- Files show `«secret:name»` placeholders, on screen and in every stored revision. The real value is written only into the file on disk.
- The **Secrets** page lists each secret, the files it is found in and when it changed. Values are never displayed or logged; **Change secret** (needs `config.advanced`) replaces one, and is audited as `secret.set`.
- Secrets EasyOpen5GS generates for the deployed core can be **rotated** from the Secrets page: a new random value is deployed everywhere it is used, restarting only the services concerned. Secrets stored in the configuration history under older masking rules are re-masked automatically. See [Secret rotation and history masking](/docs/operations/secret-rotation).

### Subscriber keys

K and OPc are **write-only**: they can be set when creating or importing a subscriber, or replaced, but no page or API returns them, and every change is audited without the values. Open5GS keeps them in MongoDB, which should listen on loopback only; protect the host's disk accordingly.
<!-- verify: the Subscribers page is still being built; check the write-only keys, the audit action and mongod's bind address -->

### Logs

Before any log line leaves the agent, secrets are masked: K and OPc, authentication vectors (RAND, CK, IK, KASME), passwords in database URLs, Authorization headers, PEM private keys, and any long run of hex digits. Logs still contain identities and addresses. See [Logs](/docs/operations/logs).

### The GUI

- **HTTPS only.** The installer creates a self-signed certificate. On the [System](/system?tab=tls) page, **Certificate** section, the card **Certificate the GUI is served with** shows its subject, issuer, validity and SHA-256 fingerprint, and offers **Issue from the appliance CA** (certificates valid 397 days, renewed automatically within 30 days of expiry; the **Appliance CA** is valid 10 years and can be downloaded) or **Upload your own** (PEM certificate, intermediates and key; the key is never shown again). List the names and addresses you reach the GUI by, so the issued certificate matches.
- **One address.** The GUI listens on one explicit address (by default the one holding the default route) on port 8443, never on all addresses.
- **Sign-in protection**: argon2id passwords of at least 12 characters, two-factor sign-in with passkeys or TOTP, 12-hour sessions with a 30-minute idle timeout, lockout after 10 failures. See [Users, roles and tokens](/docs/operations/users-roles-and-tokens).

### Internal interfaces

Only the RAN-facing addresses (S1-MME, S1-U, N2, N3), the GUI and SSH need to face the outside, and the built-in firewall decides who may reach each. The interfaces between the NFs (SBI, PFCP, Diameter) and MongoDB stay inside the host. See [Firewall](/docs/network/firewall).
<!-- verify: the NF bindings come from the core setup wizard, still being built -->

### Accountability

Every change, sign-in and denied attempt is in the hash-chained [audit log](/docs/operations/audit).

## The appliance owns its components

EasyOpen5GS installs, configures and tests a specific version of each component together: Open5GS (from the Open5GS PPA), MongoDB 8.0 (the subscriber store), MariaDB (EasyOpen5GS's own database), chrony, nftables and FRR. The Open5GS packages are held at the installed version, so the operating system's updates don't replace them.

> [!IMPORTANT]
> Don't upgrade, rebuild or replace these components yourself (with `apt` or a source build). A different version can change configuration syntax or behaviour that EasyOpen5GS relies on. Component updates come with EasyOpen5GS releases, tested together: running a new release's `install.sh` upgrades in place and keeps the configuration, the database, the encryption key and a deployed core.
<!-- verify: no upgrade page in the GUI yet; the signed APT repository of ADR-0018 is still proposed, so a release is installed by rerunning its install.sh -->

Keep the rest of the operating system patched according to your policy.

## Checklist

### Management access

- **Put management on its own network**, separate from the RAN and the data network, and never expose it to the internet.
- **Fill the firewall's `@mgmt` set** with your administrators' subnets; an empty set means anyone may reach the GUI and SSH.
- **Restrict or close SSH** (port 22 in the firewall settings, or 0 to block it) if you don't need it, and use keys rather than passwords.
- **Replace the self-signed certificate** with one from the appliance CA (and install the CA on admin workstations) or from your organisation's CA.
- **Require two-factor sign-in**, prefer passkeys, give people personal accounts with the least privilege they need, and scope and expire API tokens.

### Network and firewall

- Keep the firewall in **appliance** mode.
- **Keep the RAN on its own network.** Only your eNodeBs and gNodeBs should reach the S1-MME, N2, S1-U and N3 addresses; check **Exposure** on the Firewall section.
- **Limit `@ue` and `@core`** to the UE pools and the packet-core hosts that need them.
- **Watch firewall drops** (Logs, function Firewall) for scanning and misconfigured peers.

### Subscribers and data

- Transfer SIM key files (K, OPc) over a secure channel, import them, then delete the source files. Never email them.
- Treat log downloads and shipped logs as personal data: limit who has `logs.read`, and store shipped logs securely.
- Ship logs off the host and review the audit log regularly.

### Operations

- Make changes through EasyOpen5GS, not by editing files over SSH, so they are validated, reviewed and recorded.
- Don't install unrelated software on the core host.
- Keep the host clock synchronised (Components → [Chrony](/config/chrony), **Time** tab, **Time servers**): authentication, TLS and logs depend on it.

## See also

- [Firewall](/docs/network/firewall)
- [Users, roles and tokens](/docs/operations/users-roles-and-tokens)
- [Audit](/docs/operations/audit)
- [Logs](/docs/operations/logs)
- [Secret rotation and history masking](/docs/operations/secret-rotation)
