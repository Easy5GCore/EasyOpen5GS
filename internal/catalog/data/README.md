# Settings catalogs

Generated `<project>.json.gz` files documenting the settings of a project,
written by `make catalog` (cmd/catalog-gen) from the upstream sources of the
versions the appliance installs. Do not edit them by hand.

| File | Documents |
| --- | --- |
| `open5gs.json.gz` | EasyCore-gOpen5GS (Open5GS) NF YAML files |
| `freediameter.json.gz` | freeDiameter `*.conf` |
| `chrony.json.gz` | chrony `chrony.conf` and `sources.d` |
| `bind.json.gz` | BIND `named.conf*` |
| `mongodb.json.gz` | MongoDB `mongod.conf` |
| `prometheus.json.gz` | Prometheus `prometheus.yml` and `/etc/default/prometheus` |
| `prometheus-node-exporter.json.gz` | `/etc/default/prometheus-node-exporter` |
| `prometheus-bind-exporter.json.gz` | `/etc/default/prometheus-bind-exporter` |
| `grafana.json.gz` | Grafana `grafana.ini` |

A file no catalog documents still works: the config engine edits it
without per-setting help.
