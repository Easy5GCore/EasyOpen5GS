# EasyOpen5GS guides

Step-by-step guides for installing EasyOpen5GS and building the reference lab around it. For a whole
cluster, start with EasyManager's
[deployment workflows](https://github.com/Easy5GCore/EasyManager/blob/main/docs/guides/deployment-workflows.md);
for this product, the installation guide, then the reference lab. Every setting these guides mention is also documented
inside the GUI.

| Guide | What it covers |
|---|---|
| [Installation](installation.md) | The full stack, requirements, what your router provides, site inputs, building the release, `install.sh` and its options, what gets installed and built, first sign-in, the appliance CA, first setup (L3, with L2 as the alternative), upgrades, file locations, backups and troubleshooting. |
| [Unattended install](unattended-install.md) | `install.sh --answers FILE` from cloud-init: the answer file, the preseeded setup token, claim at birth by EasyManager and `easyopen5gsctl owner code --json`. |
| [Upgrade by API](upgrade.md) | Release push: build and sign a release, push it to a node (`/system/releases`, `/system/upgrade`), the pair order (standby first), the error codes and job kinds EasyManager's orchestrator relies on, offline releases. |
| [Upgrade and roll back](upgrading.md) | Updating to a new release: backup first, verify the download, what restarts (and when every network function does, so phones need an airplane-mode toggle), and how to roll back. |
| [Build the reference lab](reference-lab.md) | The whole lab by hand: the Proxmox VMs, the router, the core setup wizard step by step (PLMN, L3 addressing with a /32 per network function, data networks, UPF, EasyIMS), BGP loopback to loopback, DNS, the EasyIMS and ePDG hosts, radios, SUCI keys and subscribers. |
| [High availability](high-availability.md) | A core pair: active and standby, how split brain is prevented without fencing (each node decides from its own OSPF database), the High availability page (overview, settings, actions, history), pairing from the web UI or the command line, replacing a failed node, dissolving a pair, what survives a failover and how the standby's API behaves. |
| [Reference architecture](reference-architecture.md) | The HA cluster and a standalone core as diagrams: who routes what, every service /32, the nine hosts of the four pairs and EasyManager, and the standalone L3 and L2 layouts. |

More reading:

- The in-app guides, also readable here: [web/src/docs/](../../web/src/docs/README.md)
- The sister project [EasyIMS](https://github.com/Easy5GCore/EasyIMS) and its
  [guides](https://github.com/Easy5GCore/EasyIMS/blob/main/docs/guides/README.md)
