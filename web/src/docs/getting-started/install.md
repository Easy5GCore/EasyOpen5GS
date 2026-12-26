---
title: Install
summary: Installing EasyOpen5GS on a fresh Ubuntu host, the setup token, and the first administrator account.
order: 1
routes: [/]
tags: [install, installer, install.sh, setup token, Ubuntu, Open5GS PPA, MongoDB, FRR, first administrator, certificate]
---

EasyOpen5GS turns one Ubuntu host into a complete Open5GS 4G/5G core with a web interface. The installer puts every piece in place; everything after that (networking, the core itself, subscribers) is done in the web interface.

## What you need

- A fresh **Ubuntu 26.04 amd64** host (a VM is fine) with at least 4 GB of memory and 8 GB free on `/`. The installer checks both and stops if they are short.
- Internet access during the install: the installer adds the Open5GS PPA (`ppa:open5gs/latest`) and the MongoDB repository.
- One network interface for management. Base stations can reach the core on that same interface (L2 mode) or on a dedicated transit interface towards a router (L3 mode, see [L2 or L3 networking](/docs/getting-started/l2-vs-l3)).

## Running the installer

Copy the release tarball to the host, extract it and run the installer as root from the extracted directory:

```sh
tar xzf easyopen5gs-*.tar.gz
cd easyopen5gs-*/
sudo ./install.sh
```

| Option | Default | Meaning |
|---|---|---|
| `--listen ADDRESS` | the address of the default-route interface | The address the web interface listens on. It never listens on every address by default. |
| `--port PORT` | `8443` | The web interface's HTTPS port. |
| `--yes` | off | Don't ask for confirmation (unattended installs). |
| `--force-os` | off | Install on a release other than Ubuntu 26.04. Unsupported. |

The installer:

1. installs **Open5GS** with every 4G and 5G network function, holds the package at the installed version and leaves the services stopped until you deploy a core;
2. installs **MongoDB 8.0**, where Open5GS keeps the subscribers;
3. installs the host services EasyOpen5GS relies on: MariaDB (its own settings and history), chrony (time), nftables (firewall and UE NAT) and FRR (OSPF in L3 mode);
4. installs EasyOpen5GS: the API and web interface, the privileged agent that writes configuration files and restarts services, and the network guard;
5. prints the web interface's address and a one-time **setup token**.

Later releases are installed by API (see [Upgrades](/docs/operations/upgrades)); running the installer again from a release is the break-glass way. Either way EasyOpen5GS is upgraded in place. The configuration, the database, the encryption key and a deployed core are kept. The install log is `/var/log/easyopen5gs-install.log`.

## The first administrator

Open the printed address (`https://<host>:8443`) in a browser. The browser warns about the certificate: the appliance makes its own certificate authority, which you can download from [System](/system) after signing in and trust on your computer.

The first page asks for the setup token and the administrator's user name and password. The token is also in `/var/lib/easyopen5gs/setup-token` and is removed once the administrator exists.

> [!TIP]
> Turn on two-step sign-in (an authenticator app or a passkey) for the administrator under your profile once you are in.

## Next

The [Overview](/) shows **Set up your core** until a core is deployed. Continue with [First setup](/docs/getting-started/first-setup).

## See also

- [First setup](/docs/getting-started/first-setup)
- [L2 or L3 networking](/docs/getting-started/l2-vs-l3)
- [Users, roles and tokens](/docs/operations/users-roles-and-tokens)
