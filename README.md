# EasyOpen5GS

EasyOpen5GS is a wizard-driven appliance that installs and manages an
[Open5GS](https://open5gs.org) 4G/5G core on a single Ubuntu 26.04 host. It
covers every Open5GS network function (MME, SGW-C/U, SMF, UPF, AMF, NRF, SCP,
AUSF, UDM, UDR, PCF, NSSF, BSF, HSS and PCRF), the subscriber store
(MongoDB), and the host around them: interfaces, routing, firewall, time,
logs and TLS. Everything is managed from a web UI and an HTTP API.

## Networking modes

- **L2**: you give the core's interface addresses (S1-MME, S1-U, N2, N3).
  They are configured on the host's interfaces and the RAN reaches them
  directly on the attached networks.
- **L3**: each network function gets its own /32 on the host, and FRR
  advertises them over OSPF, so the RAN and peers reach the core through
  your routers.

Every host network change is checked, applied, and rolled back automatically
unless you confirm that the host is still reachable.

## How it works

- `easyopen5gs-api`: the web UI and REST API (OpenAPI 3.1 in
  `api/openapi.json`), with users, roles, API tokens, two-factor sign-in and
  an audit log. It runs unprivileged.
- `easyopen5gs-agent`: a small privileged agent on a Unix socket. It writes
  only allow-listed files (`/etc/open5gs`, `/etc/freeDiameter`,
  `/etc/systemd/network`, ...) and manages only allow-listed units.
- `easyopen5gsctl`: a command-line tool for administration on the host.
- Configuration files are edited as drafts, validated, reviewed as a diff
  and applied. Each change is kept in a version history with one-click
  rollback.
- State is kept in MariaDB. Secrets are encrypted with a key sealed by
  `systemd-creds`.

## Install

Build a release tarball (see below), copy it to a fresh Ubuntu 26.04 amd64
host, and run:

```sh
tar xzf easyopen5gs-<version>-linux-amd64.tar.gz
cd easyopen5gs-<version>-linux-amd64
sudo ./install.sh            # --listen ADDRESS, --port PORT, --yes
```

The installer sets up MariaDB, chrony, nftables, FRR, BIND, MongoDB 8.0, the
monitoring stack (Prometheus and Grafana) and the core: Globex5GS, an Open5GS
2.8 fork, built on the host from the commit pinned in
`packaging/open5gs/source.env` (every NF stays stopped until the core is
deployed). It then installs EasyOpen5GS and prints
the web UI's address and a one-time setup token. Open the address, create
the first administrator, and run **Core > Setup**.

Running `install.sh` again upgrades EasyOpen5GS in place.

## Build

You need Go 1.27 or later and Node.js 22 or later.

```sh
make build        # web UI (web/dist) + bin/easyopen5gs-{api,agent} + bin/easyopen5gsctl
make test         # go test ./...
make dist         # dist/easyopen5gs-<version>-linux-amd64.tar.gz
make openapi      # regenerate api/openapi.json and web/src/api/schema.d.ts
```

Web UI only: `cd web && npm ci && npm run lint && npm run build && npm test`.

`scripts/dev-deploy.sh user@host` builds the project and installs it on a
development host over SSH. Run `packaging/install.sh` on that host once first.

## Repository layout

| Path | Contents |
| --- | --- |
| `cmd/` | The three binaries |
| `internal/` | API, agent, configuration engine, network, logs, auth, jobs, secrets |
| `migrations/` | MariaDB schema (goose) |
| `web/` | React web UI and the built-in documentation (`web/src/docs`) |
| `packaging/` | Installer, systemd units, default config, FRR and coredump setup |
| `api/` | The OpenAPI description of the REST API |

## Documentation

The user and API documentation is built into the web UI (`web/src/docs`, and
the API reference generated from `api/openapi.json`). How the core is built
from source and upgraded: [packaging/open5gs/README.md](packaging/open5gs/README.md).
