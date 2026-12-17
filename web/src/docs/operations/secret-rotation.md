---
title: Secret rotation and history masking
summary: How to give EasyOpen5GS's generated passwords and keys new values from the Secrets page, what a rotation restarts, and how secrets are kept out of the configuration history and job logs.
order: 7.5
routes: [/secrets]
tags: [secrets, rotation, rotate, password, database password, masking, placeholder, history, scrub, redaction]
---

EasyOpen5GS generates the passwords and keys the deployed core's components use to talk to each other. They live encrypted in the secret store (see [Security best practices](/docs/operations/security-best-practices)). Rotate one whenever it may have been exposed, and as routine hygiene.

## Rotating a generated secret

**Secrets → Generated secrets** lists every secret EasyOpen5GS made for the deployed core, with the files and services each one is used by. Until the core is deployed it shows "Nothing to rotate until the core is deployed". **Rotate** (needs `config.advanced` and `config.write`) shows exactly what will be touched, then:

1. stores a new random value in place of the old one, which is not kept;
2. deploys the core in force again, as a job you can follow: every file holding the secret is written again, and only the services whose files changed restart;
3. records `secret.rotate` in the audit log, and the job in **Jobs**, without any value.

Your saved but undeployed core setup is left as it is: a rotation deploys what is in force, not the draft.
<!-- verify: rotation comes with the core provisioner; list the generated secrets and what each restarts once it is built -->

The log-shipping SSH keys are rotated from **Logs → Shipping**. Secrets EasyOpen5GS found in the packages' files are not generated: **Change** them on the Secrets page and apply the component that uses them.

## How secrets stay out of the history

Every file is shown, diffed and stored with each secret replaced by a `«secret:name»` placeholder; only the file on disk holds the value. A value counts as a secret when:

- its key is one the component declares secret, or that the settings catalog marks secret; or
- its key's words name a secret: password, passwd, secret, token, credential, passphrase, psk, a word ending in *pass* (`requirepass`, `DB_PASS`), or *key* after a qualifier (`api_key`, `secret_key`), in any common syntax: YAML (nested, quoted, list items), INI-style `key = value`, environment files, systemd `Environment=`; or
- it is the password in a URL (`mongodb://user:password@host`).

Keys whose last word says the value is *about* a secret are not masked: `password_format`, `secret_file`, `token_expiry`, `max-password-errors`. Neither are switches (`yes`, `no`, `on`, `off`) or a path under a *key* name (`private_key = /etc/tls/key.pem`). Job logs also replace every known secret value wherever it appears, and log and audit details redact keys with these names.

### Re-masking what is already stored

When the rules improve, values stored under the older rules are re-masked. **History masking** on the Secrets page shows the last run. It runs by itself at startup once per rules version, and **Re-mask now** runs it on demand (**Check now** only counts). It covers configuration revisions, the file diffs of jobs, drafts, deployed-configuration versions, settings versions and job logs, in two passes:

- **by key**: stored configuration content is masked again with the current rules;
- **by value**: every value the secret store holds that is distinctive enough to search for (at least 10 characters, mixed) is replaced by its placeholder wherever it appears, also inside JSON.

A value found under a newly recognised key takes the name of the stored secret it belongs to, so restoring that revision writes today's value. If the store has no such secret, the value is kept there under the placeholder's name, so the restore still works.

The run is audited as `secret.history_scrub` with counts only: values masked, rows changed, values kept, and what is left (should be 0). The audit log is append-only and hash-chained, so it is searched but never changed. If **Audit records** is not 0, a secret value reached an audit record: rotate that secret.

## After a secret was exposed

1. Rotate it on the Secrets page and wait for the job to succeed.
2. Run **Re-mask now** and check that **Left in history** is 0.
3. Check the services the job restarted on the **Services** page, and that the RAN reconnects and a test UE attaches.
4. Old database dumps and copies of `/etc` still hold the previous value: treat them accordingly.
