# Upgrade and roll back

How to move an EasyOpen5GS host to a new release, what the upgrade restarts, and how to go back. The
installer's behaviour is also summarised in the [installation guide](installation.md#upgrading).

## Upgrade

1. Back up first if the core is in use: `sudo easyopen5gsctl backup create` (see
   [Backups](installation.md#backups)). Keep the file and its passphrase off the host.
2. Download the new `easyopen5gs-<version>-linux-amd64.tar.gz` and `SHA256SUMS` from
   [GitHub Releases](https://github.com/Easy5GCore/EasyOpen5GS/releases) and check them:

   ```sh
   sha256sum --check --ignore-missing SHA256SUMS
   ```

3. Extract and run the installer again:

   ```sh
   tar -xzf easyopen5gs-<version>-linux-amd64.tar.gz
   cd easyopen5gs-<version>-linux-amd64
   sudo ./install.sh --yes
   ```

The configuration, the database, the encryption key and a deployed core are kept. Database
migrations run when the API starts.

## What an upgrade restarts

| Release changes | Restarted | Effect |
|---|---|---|
| Only the application | `easyopen5gs-api` and `easyopen5gs-agent` | The GUI and API are unavailable for a few seconds. The network functions keep running; phones and data sessions are not affected. |
| The core pin (`packaging/open5gs/source.env`) | The API and agent, **and every running network function**, once each, after the installer rebuilds the core | Phones lose their attachment and attach again. **Toggle airplane mode on the phones** if they do not come back. Plan a maintenance window. |

The release notes say when the core pin changed. You can also compare `packaging/open5gs/source.env`
in the new tarball with the one on the host.

## Roll back

Database migrations only go forward, so going back to an older release means going back to the data
from before the upgrade too:

1. Install the old release's tarball (checked against its `SHA256SUMS`) with `sudo ./install.sh --yes`.
   If the core pin differs, this rebuilds the older core and restarts every network function, with the
   same airplane-mode toggle on the phones.
2. Restore the backup from step 1 of the upgrade: `sudo easyopen5gsctl backup restore FILE`.
3. Open the core page and review and deploy the configuration again if it shows differences.

If the new release only misbehaves and the data is fine, installing the old tarball without the
restore can work when the release notes list no database migration. When in doubt, restore.
