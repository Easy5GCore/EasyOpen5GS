# Architecture diagrams

One generator draws every architecture diagram of the EasyCore stack. The same set is published in
EasyManager, EasyOpen5GS, EasyIMS, EasyDNS, EasyCore-ePDG and EasyCore-HA, so the stack has one
picture of itself. The diagrams are drawn from data, never by hand. Change the model, regenerate, and copy the
PNGs.

## The set

| File | What it shows | Published in |
|---|---|---|
| `ha-l3-logical.png` | The HA cluster: four active/standby pairs and EasyManager, nine hosts (ten with an EasyManager pair). It shows every service /32 and the floats on the active node, OSPF on the transit, the core's two eBGP bundles (to EasyIMS and to EasyDNS), ha0, the heartbeat and replication of each pair, the core feeding EasyDNS its records, DNS use by the core and the UEs, EasyManager (node A and an optional node B) and what it owns, and the outside world | every repository, byte-identical |
| `ha-l3-physical.png` | The same hosts with their two NICs (management and transit), the two switches, the router, the RAN, Wi-Fi access, the recommended sizes, and the eBGP sessions between the pairs | every repository, byte-identical |
| `managed-single-l3-logical.png` | The single-node managed cluster: one host per product, all L3, and EasyManager owning all four; no failover | EasyManager |
| `managed-single-l3-physical.png` | Its five hosts and their two NICs | EasyManager |
| `standalone-l3-logical.png` | One host of the product, with the rest of the stack as external boxes. Every service is a /32 on a dummy interface, announced over OSPF | EasyOpen5GS, EasyIMS, EasyDNS, EasyCore-ePDG |
| `standalone-l3-physical.png` | That host's management NIC and transit NIC | EasyOpen5GS, EasyIMS, EasyDNS, EasyCore-ePDG |
| `standalone-l2-logical.png` | That host with its service addresses on a shared subnet, the router as gateway `.1`, and no OSPF or BGP | EasyOpen5GS, EasyIMS, EasyDNS |
| `standalone-l2-physical.png` | That host's management NIC and service NIC | EasyOpen5GS, EasyIMS, EasyDNS |

The ePDG has no L2 diagrams because it has no L2 mode. Its host network is routed: the service /32s
sit on a dummy interface and are announced over OSPF. The HA pairs are L3 only, because every pair
refuses an L2 plan. Each repository also gets `HASHES.txt`, which holds the SHA-256 of the two HA
images, so you can check that a copy is unchanged.

Every diagram uses the same canvas, the same outside-world band and the same product slots:

- the core is top left
- EasyIMS is top right
- EasyDNS is bottom left
- the ePDG is bottom right
- EasyManager, when drawn, is below the lower transit run, with a note on what it owns beside it
  (no line runs from it to the pairs, so nothing crosses the transit)

The transit is drawn as one comb, a run on top, a riser on the left and a run below. Both rows of
products sit on it, and no line has to cross it.

## Addresses

The service addresses follow the published plan. Each product has its own /24, and its services are
handed out from `.30`. For example, the core is `10.10.51.0/24` and EasyIMS is `10.10.50.0/24`.
Everything else uses the documentation ranges of RFC 5737:

| Network | Range |
|---|---|
| Transit (OSPF area 0) | `192.0.2.0/24`, router `.1`, hosts `.11` to `.42`, EasyManager `.51` and `.52` |
| Management | `198.51.100.0/24`, the same host numbers |
| Wi-Fi access | `203.0.113.0/24` |

No real site's values belong in the model.

## Regenerate

You need Node.js 22 or later and a Chromium. The generator looks for Playwright's
`chrome-headless-shell` under `~/.cache/ms-playwright`, then for `chromium` or `google-chrome`. To
use another binary, set `CHROME=/path/to/chrome`. The fonts (Montserrat, Open Sans and Roboto Mono)
load from Google Fonts, so the machine needs to reach `fonts.googleapis.com`. The run fails if they do
not load.

```sh
cd docs/diagrams
node selftest.mjs           # proves the checks reject a crossing, a line through a box and overlapping text
node generate.mjs --check   # draw and check every diagram, write nothing
node generate.mjs           # draw, check, and write build/<repository>/*.png and HASHES.txt
```

`build/` is ignored by git. Copy each folder into its repository's `docs/images/architecture/`. From
the workspace that holds the checkouts:

```sh
B=EasyCore/EasyOpen5GS/docs/diagrams/build
cp $B/EasyOpen5GS/*   EasyCore/EasyOpen5GS/docs/images/architecture/
cp $B/EasyIMS/*       EasyCore/EasyIMS/docs/images/architecture/
cp $B/EasyDNS/*       EasyDNS/docs/images/architecture/
cp $B/EasyCore-ePDG/* EasyCore-ePDG/docs/images/architecture/
cp $B/EasyCore-HA/*   EasyCore/EasyCore-HA/docs/images/architecture/
cp $B/EasyManager/*   EasyCore/EasyManager/docs/images/architecture/
```

The output is deterministic. The same model gives the same bytes, so an unchanged diagram never shows
up as a change.

## What is checked

A diagram is written only if it passes every check. Otherwise the run prints each problem and exits
with an error. The checks work on the real geometry. Lines and boxes come from the model. Every text,
pill and label is measured in Chromium with `getBBox()` after the fonts have loaded.

- **No two lines cross.** Every line is cut into its straight segments. A bus, such as the transit, is
  also cut at every point where a host taps it. Then every pair of segments is tested for
  intersection. Two segments may meet only at an endpoint that both of them share: a bend, a tap, or
  two lines that end at the same port. A crossing, a T-touch or two segments that run on top of each
  other is an error.
- **No line passes through a box**, except the group frames that hold its own ends. For example, a
  host's drop enters its pair's frame.
- **No text overlaps.** Every text, pill and line label is tested against every other one. Each is
  also tested against every line segment and every box it does not belong to.
- **Everything fits.** Each text stays inside its box, each pill's text stays inside its pill, and each
  box stays inside its parent and the canvas. Sibling boxes never overlap.

Each run prints, per diagram, the number of segments, segment pairs and texts it tested.

## Files

| File | What it holds |
|---|---|
| `model.mjs` | The stack as data: products, nodes, addresses, sizes, pair links, and which repository gets which set |
| `scenes.mjs` | The layouts: the shared grid, the outside world, the HA and standalone scenes |
| `engine.mjs` | Boxes, buses and orthogonal lines rendered to SVG, and the checks |
| `render.mjs` | Headless Chromium over the DevTools protocol: load, measure, screenshot |
| `page.mjs` | The page a diagram is rendered in: fonts and text styles |
| `generate.mjs` | The command line: draws, checks and writes everything |
| `selftest.mjs` | Small diagrams with a known fault each, which the checks must reject |

To change a diagram, edit the model or the scene, then run `node generate.mjs`. If it reports a
problem, move the box or the line the message names. Look at every changed PNG at full size before
you publish it.
