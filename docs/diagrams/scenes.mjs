// The diagrams: each function lays the model out on the shared grid and
// returns a Diagram. Every diagram uses the same canvas width, the same
// "outside world" band and the same product slots, so the HA set and each
// product's standalone set line up.
import { Diagram } from './engine.mjs';
import { NET, PRODUCTS, MANAGER, SLOT, PHYS_ORDER } from './model.mjs';

const W = 1900, X0 = 48, X1 = W - 48, M = 24;
const BUS_Y = 312, ROW1_Y = 348, ROW_GAP = 130;
const FRAME_W = 812, NODE_W = 320, LINK_GAP = 140;
const SLOT_X = [X0, X1 - FRAME_W];
const ONE_W = 360; // a standalone box

const nodeTitle = (k, ab) => `${{ core: 'Core', ims: 'EasyIMS', epdg: 'ePDG', dns: 'EasyDNS' }[k]} Node ${ab.toUpperCase()}`;
const ACTIVE = { t: 'Active', tone: 'ok' }, STANDBY = { t: 'Standby', tone: 'blue', w: 78 }, SINGLE = { t: 'Single Host', tone: 'grey', w: 96 }, EXTERNAL = { t: 'External', tone: 'grey', w: 78 }, OPTIONAL = { t: 'Optional', tone: 'grey', w: 78 };
const pills = (list, k) => list.map(([a, l, kk]) => ({ a, l, k: kk || k || 'svc' }));
const poolPills = () => NET.pools.map(([a, l]) => ({ a, l, k: 'pool' }));

// ------------------------------------------------------------ the outside world
function world(d, { l2 = false, ha = false } = {}) {
  d.box({ id: 'phones', kind: 'world', icon: 'phone', x: X0, y: 80, w: 250, title: 'Phones', tsub: 'UEs',
    rows: [{ t: 'text', v: 'VoLTE, VoNR and Wi-Fi Calling' }, { t: 'text', v: 'DNS: ns1 and ns2, Set per DNN' }] });
  d.box({ id: 'ran', kind: 'world', icon: 'ran', x: 380, y: 80, w: 330, title: 'RAN', tsub: 'eNB, gNB',
    rows: [{ t: 'text', v: 'S1-MME: MME 10.10.51.30, N2: AMF 10.10.51.32' }, { t: 'text', v: 'S1-U: SGW-U 10.10.51.31, N3: UPF 10.10.51.33' }] });
  d.box({ id: 'wifi', kind: 'world', icon: 'wifi', x: 380, y: 190, w: 330, title: 'Wi-Fi Access', tsub: NET.wifi,
    rows: [{ t: 'text', v: 'Phones Reach the ePDG 10.10.52.30' }, { t: 'text', v: 'IKEv2 and ESP: UDP 500, 4500' }] });
  const router = d.box({ id: 'router', kind: 'world', icon: 'router', x: 790, y: 176, w: 340, title: l2 ? 'Router' : 'Upstream Router',
    rows: l2 ? [{ t: 'text', v: 'Gateway .1 on Each Subnet' }, { t: 'text', v: 'Static Routes: UE Pools via UPF 10.10.51.33' }, { t: 'text', v: 'No OSPF and No BGP on the Hosts' }]
      : [{ t: 'text', v: `OSPF DR, Area 0, Transit: ${NET.router}` }, { t: 'text', v: 'Learns Every Service /32, Never the UE Pools' }, { t: 'text', v: ha ? 'Failover Referee: Each Node\'s OSPF View' : 'Every Host an OSPF Neighbour, Priority 0' }] });
  d.box({ id: 'internet', kind: 'world', icon: 'globe', x: 1240, y: 80, w: 190, title: 'Internet', rows: [{ t: 'text', v: 'Default Route' }] });
  d.box({ id: 'carrier', kind: 'world', icon: 'carrier', x: 1530, y: 80, w: X1 - 1530, title: 'SIP Carrier', tsub: 'PSTN',
    rows: [{ t: 'text', v: 'SIP Trunk to the PSTN Gateway: Port 5080' }, { t: 'text', v: 'Asterisk 22 on EasyIMS, Media 10.10.50.35' }] });
  d.box({ id: 'mgmt', kind: 'world', icon: 'mgmt', dashed: true, x: 1240, y: 190, w: X1 - 1240, title: `Management Network: ${NET.mgmt}`,
    rows: [{ t: 'text', v: 'Every Host\'s Management NIC: Web GUI and API on HTTPS 8443' }, { t: 'text', v: ha ? 'Second Heartbeat Path of Every Pair, Never in OSPF' : 'Separate from the Service Addresses, Never in OSPF' }] });

  d.edge({ id: 'ue-ran', kind: 'radio', from: { box: 'phones', side: 'right', dy: 44 }, to: { box: 'ran', side: 'left', dy: 44 }, labels: [{ text: 'LTE, NR', color: '#c3ced5' }] });
  d.edge({ id: 'ue-wifi', kind: 'radio', from: { box: 'phones', side: 'bottom', at: 0.5 }, to: { box: 'wifi', side: 'left', dy: 44 }, labels: [{ text: 'Wi-Fi', seg: 1, color: '#c3ced5' }] });
  d.edge({ id: 'ran-rtr', kind: 'link', from: { box: 'ran', side: 'right', dy: 44 }, to: { box: 'router', side: 'top', dx: 40 } });
  d.edge({ id: 'wifi-rtr', kind: 'link', from: { box: 'wifi', side: 'right', dy: 44 }, to: { box: 'router', side: 'left', y: 234 }, labels: [{ text: 'IKEv2, ESP', color: '#c3ced5' }] });
  d.edge({ id: 'inet-rtr', kind: 'link', from: { box: 'internet', side: 'left', dy: 35 }, to: { box: 'router', side: 'top', dx: router.w - 40 } });
  d.edge({ id: 'inet-sip', kind: 'link', from: { box: 'internet', side: 'right', dy: 35 }, to: { box: 'carrier', side: 'left', dy: 35 }, labels: [{ text: 'SIP Trunk', color: '#c3ced5' }] });
  return router;
}

// ------------------------------------------------------------ logical: the shared spine
// L3: one transit segment, drawn as a comb (top run, a riser on the left, a
// bottom run) so both rows of products sit on it without a line crossing.
// L2: the same shape is the router's side of each subnet.
function spine(d, router, bus2Y, l2, { lowLabelX = X0 } = {}) {
  d.bus({ id: 'net', kind: l2 ? 'rtr' : 'transit', pts: [[W - M, BUS_Y], [M, BUS_Y], [M, bus2Y], [W - M, bus2Y]],
    labels: l2 ? [
      { x: X0, y: BUS_Y - 11, text: 'Router: One Interface per Subnet, Gateway .1', cls: 'bl' },
      { x: X0, y: bus2Y + 24, text: 'Router: One Interface per Subnet, the Same Router', cls: 'bl' },
    ] : [
      { x: X0, y: BUS_Y - 11, text: `Transit: ${NET.transit}, OSPF Area 0`, cls: 'bl' },
      { x: X1, y: BUS_Y - 11, anchor: 'end', text: 'Every Host: OSPF Priority 0, Announces Only Its Own /32s, MTU 9000 (ePDG 3000)', cls: 'bls' },
      { x: lowLabelX, y: bus2Y + 24, text: `Transit: ${NET.transit}, the Same Segment`, cls: 'bl' },
    ] });
  d.edge({ id: 'rtr-net', kind: l2 ? 'rtr' : 'drop', from: { box: 'router', side: 'bottom', at: 0.5 }, to: { bus: 'net', seg: 0 },
    labels: l2 ? [] : [{ text: NET.router, side: 'right', cls: 'ad', color: '#e4e9ec' }] });
}

// Host box content, logical view
function hostRows(k, ab, { standalone = false, l2 = false } = {}) {
  const p = PRODUCTS[k], n = p[ab];
  const rows = [];
  if (!l2) rows.push({ t: 'kv', k: 'Transit', v: n.transit });
  if (!standalone || (!l2 && n.loop[2] === 'bgp')) rows.push({ t: 'kv', k: n.loop[0], v: n.loop[1], tone: n.loop[2] === 'bgp' || (!standalone && p.bgpPeer) ? 'vb' : '' });
  if (!standalone) rows.push({ t: 'kv', k: 'ha0', v: n.ha0 });
  if (l2) rows.push({ t: 'kv', k: 'Service NIC', v: `${p.subnet}, Gateway ${p.gw}` });
  if (ab === 'a') {
    rows.push({ t: 'head', v: standalone ? (l2 ? 'Service Addresses on the NIC, No Dummies' : 'Service /32s on Dummy Interfaces') : 'Floating /32s: Active Node Only', tone: standalone ? '' : 'okt' });
    rows.push({ t: 'pills', cols: p.cols || 2, items: pills(l2 && p.l2Skip ? p.floats.filter(f => !p.l2Skip.includes(f[1])) : p.floats) });
    if (k === 'core') rows.push({ t: 'text', v: `Adopted: the DNS ${l2 ? 'Address' : '/32'}, Now Answered by EasyDNS` });
    if (p.pools) {
      rows.push({ t: 'head', v: l2 ? 'UE Pools: Static Routes on the Router' : 'UE Pools on ogstun: Never in OSPF', tone: 'amt' });
      rows.push({ t: 'pills', cols: 1, items: poolPills() });
    }
    if (standalone) for (const v of FOCUS_NOTES[k](l2)) rows.push({ t: 'text', v });
  } else {
    rows.push({ t: 'gap', h: 8 });
    rows.push({ t: 'pills', cols: 1, items: [{ l: 'Floating /32s: Taken Over if Node A Fails', k: 'adopt' }] });
  }
  return rows;
}

// Extra lines in a standalone host's box
const FOCUS_NOTES = {
  core: () => [],
  ims: l2 => ['Kamailio CSCFs, pyHSS, rtpengine, Asterisk, SMSC', l2 ? 'CSCFs, HSS and SMSC Stay on Loopback' : 'CSCFs, HSS and SMSC on Loopback',
    ...(l2 ? ['IMS DNS: Answers on the Addresses You List'] : []),
    l2 ? 'UE Pools: Default Gateway, Static Routes on the Router' : 'UE Pools: Learned over eBGP from the Core'],
  epdg: () => ['EasyCore-ePDG, with vectorcore-aaa as Its AAA', `Wi-Fi Route: ${NET.wifi}, Source 10.10.52.30`],
  dns: () => ['BIND 9: Authoritative and Recursive', 'Records from the Core over HTTPS 8443'],
};

const EXT_ROWS = {
  core: l2 => [{ t: 'text', v: '4G and 5G Packet Core: Pair or Single Host' }, { t: 'text', v: 'MME .30, AMF .32, UPF .33, SMF .37 (10.10.51.0/24)' }, { t: 'text', v: 'PCRF .34, SCP .35, HSS .36' }, { t: 'text', v: l2 ? 'Its Own Subnet or Transit, via the Router' : 'BGP Loopbacks: 10.10.51.47, 10.10.53.30' }],
  ims: l2 => [{ t: 'text', v: 'IMS Voice and Messaging: Pair or Single Host' }, { t: 'text', v: 'P-CSCF 10.10.50.30, Media .31, Rx and N5 .34' }, { t: 'text', v: l2 ? 'Its Own Subnet or Transit, via the Router' : 'BGP Loopbacks: 10.10.50.36, 10.10.54.30' }],
  epdg: l2 => [{ t: 'text', v: 'Wi-Fi Calling: Pair or Single Host' }, { t: 'text', v: 'ePDG 10.10.52.30, AAA 10.10.52.31' }, { t: 'text', v: l2 ? 'Its Own Subnet or Transit, via the Router' : 'OSPF Host on the Transit' }],
  dns: l2 => [{ t: 'text', v: 'DNS: Pair (ns1, ns2) or Single Host' }, { t: 'text', v: 'Authoritative 10.10.57.30, Recursive 10.10.57.31' }, { t: 'text', v: l2 ? 'Its Own Subnet or Transit, via the Router' : 'ns1 10.10.57.32, ns2 10.10.58.30' }],
};

// The links between products, drawn between whatever stands in each slot
function productLinks(d, ends, { l2 = false, ha = false, show, bgpDy = 110, polDy = 230, dnsBgpX = 650, ownerX = null, sigY = null }) {
  const [core, ims, dns, epdg] = ['core', 'ims', 'dns', 'epdg'].map(k => ends[k]);
  const c = d.get(core), i = d.get(ims), s = d.get(dns), e = d.get(epdg);
  const rowBottom = Math.max(c.y + c.h, i.y + i.h), rowTop2 = Math.min(s.y, e.y);
  const gapMid = (rowBottom + rowTop2) / 2;
  if (show.bgp && !l2) d.edge({ id: 'bgp', kind: 'bgp', from: { box: core, side: 'right', dy: bgpDy }, to: { box: ims, side: 'left', dy: bgpDy },
    labels: [{ lines: [ha ? 'eBGP: 4 Sessions' : show.peer ? `eBGP: One Session per ${show.peer} Node` : 'eBGP: One Session', 'Loopback to Loopback'], side: 'above' }, { lines: ['Multihop 2, BFD', 'UE Pools Only'], side: 'below', color: '#cfa8f5' }] });
  // The core's second eBGP bundle, to EasyDNS: down the gap between the rows, right of the owner and DNS lines
  if (show.dnsBgp && !l2) {
    const bx = c.x + dnsBgpX;
    d.edge({ id: 'bgp-dns', kind: 'bgp', from: { box: core, side: 'bottom', x: bx }, to: { box: dns, side: 'top', x: bx },
      labels: [{ lines: ha ? ['eBGP: 4 Sessions, Loopback to Loopback', 'Multihop 2, BFD, UE Pools Only'] : ['eBGP: One Session', 'UE Pools Only'], side: 'right', t: 0.75 }] });
  }
  if (show.policy) d.edge({ id: 'policy', kind: 'policy', from: { box: ims, side: 'left', dy: polDy }, to: { box: core, side: 'right', dy: polDy },
    labels: [{ lines: ['Rx: PCRF 10.10.51.34', 'N5: SCP 10.10.51.35'], side: 'above' }] });
  if (show.owner) {
    const ox = c.x + (ownerX ? ownerX[0] : ha ? 150 : 40), dx = c.x + (ownerX ? ownerX[1] : ha ? 450 : 190);
    d.edge({ id: 'owner', kind: 'owner', from: { box: core, side: 'bottom', x: ox }, to: { box: dns, side: 'top', x: ox },
      labels: [{ lines: ha ? ['Records: the Core Feeds ns1, ns2', 'Owner, or EasyManager\'s Delegate'] : ['Records, HTTPS 8443', show.managed ? 'EasyManager\'s Delegate' : 'Owner, or Delegate'], side: 'right' }] });
    d.edge({ id: 'dnsq', kind: 'dns', from: { box: core, side: 'bottom', x: dx }, to: { box: dns, side: 'top', x: dx },
      labels: [{ lines: ha ? ['DNS Queries: UDP and TCP 53', 'Core Resolvers, UEs via the UPF'] : ['DNS: UDP, TCP 53', 'Core and UEs'], side: 'right' }] });
  }
  if (show.sig) {
    const ex = e.x + 200, cx = c.x + c.w - (ha ? 40 : 30), y = sigY ?? (ha ? gapMid : rowBottom + 92);
    d.edge({ id: 'sig', kind: 'sig', pts: [[ex, e.y], [ex, y], [cx, y], [cx, c.y + c.h]],
      labels: [{ lines: ['S2b: SMF and UPF', 'SWx, S6b: HSS and SMF'], seg: 1, side: 'above' }] });
    d.edges.at(-1).from = { box: epdg }; d.edges.at(-1).to = { box: core };
  }
}

function legend(d, y, extra = []) {
  const used = new Set([...d.edges.map(e => e.kind), ...d.buses.map(b => b.kind)]);
  const order = ['transit', 'vlan', 'rtr', 'link', 'ha0', 'hb', 'repl', 'bgp', 'policy', 'sig', 'owner', 'dns', 'radio', 'nic', 'mgmt', 'trunk'];
  const items = order.filter(k => used.has(k)).map(style => ({ style }));
  const b = d.box({ id: 'legend', kind: 'legend', x: X0, y, w: X1 - X0, items: [...items, ...extra] });
  return y + b.h;
}

// ------------------------------------------------------------ EasyManager
const OWNS = [
  'Adopts Read-Only through the Core, Then Owns Each Pair',
  'Core and EasyIMS: Their Owner Codes',
  'EasyDNS: Transferred from the Core, Now Its Delegate',
  'ePDG: Each Node through the Kit\'s Management API',
  'All over the Management Network, HTTPS 8443',
  'Never in the Data Path: the Cluster Runs without It',
];
function managerRows(ab, { single = false } = {}) {
  const n = MANAGER[ab], rows = [{ t: 'kv', k: 'Transit', v: n.transit }];
  if (!single) rows.push({ t: 'kv', k: 'Loopback', v: n.loop }, { t: 'kv', k: 'ha0', v: n.ha0 });
  if (ab === 'a') {
    rows.push({ t: 'head', v: single ? 'Service /32 on a Dummy Interface' : 'Floating /32: Active Node Only', tone: single ? '' : 'okt' });
    rows.push({ t: 'pills', cols: 1, items: [{ a: MANAGER.service, l: 'Web GUI and API', k: 'svc' }] });
  } else {
    rows.push({ t: 'gap', h: 8 });
    rows.push({ t: 'pills', cols: 1, items: [{ l: 'Second Node: install.sh --join', k: 'adopt' }] });
  }
  return rows;
}
// The manager below the lower transit run: its node(s) drop to the run, and a
// note beside it says what it owns (no line to the pairs, so nothing crosses)
function managerBand(d, bus2Y, { pair = true } = {}) {
  const y = bus2Y + 56, fx = X0;
  let bottom;
  if (pair) {
    const nodeH = Math.max(...['a', 'b'].map(ab => new Diagram({ id: 'm' }).box({ id: 'x', x: 0, y: 0, w: NODE_W, title: 'x', rows: managerRows(ab), minH: 170 }).h));
    d.box({ id: 'em-pair', kind: 'frame', x: fx, y, w: FRAME_W, h: 52 + nodeH + 16, title: 'EasyManager', tsub: 'One Node, or an Active/Standby Pair', titleX: 64 });
    for (const ab of ['a', 'b']) {
      d.box({ id: `em-${ab}`, parent: 'em-pair', kind: 'host', icon: 'vm', dashed: ab === 'b', x: fx + 16 + (ab === 'b' ? NODE_W + LINK_GAP : 0), y: y + 52, w: NODE_W, minH: 170,
        title: `EasyManager Node ${ab.toUpperCase()}`, badge: ab === 'a' ? ACTIVE : OPTIONAL, rows: managerRows(ab) });
      d.edge({ id: `em-${ab}-drop`, kind: 'drop', from: { bus: 'net', seg: 2 }, to: { box: `em-${ab}`, side: 'top', dx: 28 },
        labels: [{ text: MANAGER[ab].transit, side: 'right', t: 0.22, cls: 'ad', color: '#e4e9ec' }] });
    }
    d.edge({ id: 'em-ha0', kind: 'ha0', from: { box: 'em-a', side: 'right', dy: 76 }, to: { box: 'em-b', side: 'left', dy: 76 }, labels: [{ lines: ['ha0 WireGuard', NET.ha0Port], side: 'above', gap: 5 }] });
    d.edge({ id: 'em-hb', kind: 'hb', from: { box: 'em-a', side: 'right', dy: 128 }, to: { box: 'em-b', side: 'left', dy: 128 }, labels: [{ lines: [`Heartbeat: ${NET.hbPort}`, 'ha0 and MGMT'], side: 'above', gap: 5 }] });
    bottom = d.get('em-pair').y + d.get('em-pair').h;
  } else {
    d.box({ id: 'em', kind: 'focus', icon: 'vm', x: fx, y, w: 520, title: 'EasyManager', tsub: MANAGER.host, badge: SINGLE, rows: managerRows('a', { single: true }) });
    d.edge({ id: 'em-drop', kind: 'drop', from: { bus: 'net', seg: 2 }, to: { box: 'em', side: 'top', dx: 28 },
      labels: [{ text: MANAGER.a.transit, side: 'right', t: 0.4, cls: 'ad', color: '#e4e9ec' }] });
    bottom = d.get('em').y + d.get('em').h;
  }
  const nx = X1 - FRAME_W;
  const note = d.box({ id: 'em-owns', kind: 'note', x: nx, y, w: FRAME_W, title: 'EasyManager Owns Every Pair by API', rows: OWNS.map(v => ({ t: 'text', v })) });
  return Math.max(bottom, note.y + note.h);
}

// ------------------------------------------------------------ HA: L3 logical
export function haLogical() {
  const d = new Diagram({ id: 'ha-l3-logical', title: 'EasyCore HA: L3 Logical', subtitle: 'Four Active/Standby Pairs and EasyManager, Nine Hosts (Ten with an EasyManager Pair): OSPF for Every Service /32, eBGP for the UE Pools', width: W, height: 0 });
  const router = world(d, { ha: true });
  const rows = [['core', 'ims'], ['dns', 'epdg']];
  // measure node heights first, so each row of frames shares one height
  const nodeH = (k, ab) => new Diagram({ id: 'm' }).box({ id: 'x', x: 0, y: 0, w: NODE_W, title: 'x', rows: hostRows(k, ab), minH: 200 }).h;
  let y = ROW1_Y; const frameAt = {};
  rows.forEach((row) => {
    const hA = Math.max(...row.flatMap(k => [nodeH(k, 'a'), nodeH(k, 'b')]));
    for (const k of row) {
      const [col] = SLOT[k], fx = SLOT_X[col], p = PRODUCTS[k];
      d.box({ id: `${k}-pair`, kind: 'frame', x: fx, y, w: FRAME_W, h: 52 + hA + 16, title: `${p.name} Pair`, tsub: p.what, titleX: 64 });
      for (const ab of ['a', 'b']) {
        const nx = fx + 16 + (ab === 'b' ? NODE_W + LINK_GAP : 0);
        d.box({ id: `${k}-${ab}`, parent: `${k}-pair`, kind: 'host', icon: 'vm', x: nx, y: y + 52, w: NODE_W, minH: 200,
          title: nodeTitle(k, ab), badge: ab === 'a' ? ACTIVE : STANDBY, rows: hostRows(k, ab) });
      }
      // the pair's own links: ha0, heartbeat, replication
      const L = [['ha0', ['ha0 WireGuard', p.ha0Port || NET.ha0Port], 76], ['hb', [`Heartbeat: ${NET.hbPort}`, 'ha0 and MGMT'], 128], ['repl', [p.repl[0], p.repl[1]], 180]];
      for (const [kind, lines, dy] of L) d.edge({ id: `${k}-${kind}`, kind, from: { box: `${k}-a`, side: 'right', dy }, to: { box: `${k}-b`, side: 'left', dy }, labels: [{ lines, side: 'above', gap: 5 }] });
      frameAt[k] = d.get(`${k}-pair`);
    }
    y += 52 + hA + 16 + ROW_GAP;
  });
  const bus2Y = d.get('dns-pair').y + d.get('dns-pair').h + 40;
  spine(d, router, bus2Y, false, { lowLabelX: X0 + FRAME_W + 24 });
  for (const k of ['core', 'ims', 'dns', 'epdg']) for (const ab of ['a', 'b']) {
    const n = d.get(`${k}-${ab}`), top = SLOT[k][1] === 0;
    d.edge({ id: `${k}-${ab}-drop`, kind: 'drop', from: { bus: 'net', seg: top ? 0 : 2 }, to: { box: n.id, side: top ? 'top' : 'bottom', dx: 28 },
      labels: [{ text: PRODUCTS[k][ab].transit, side: 'right', t: 0.24, cls: 'ad', color: '#e4e9ec' }] });
  }
  productLinks(d, { core: 'core-pair', ims: 'ims-pair', dns: 'dns-pair', epdg: 'epdg-pair' }, { ha: true, show: { bgp: 1, dnsBgp: 1, policy: 1, owner: 1, sig: 1 } });
  const emBottom = managerBand(d, bus2Y);
  d.H = legend(d, emBottom + 32, [{ tone: 'ok', t: 'Active', name: 'Holds the Floats' }, { tone: 'blue', t: 'Standby', name: 'Takes Over on Failover' }, { tone: 'grey', t: 'Optional', name: 'A Second EasyManager Node' }]) + 24;
  return d;
}

// ------------------------------------------------------------ standalone: logical
export function standaloneLogical(focus, l2) {
  const P = PRODUCTS[focus];
  const d = new Diagram({ id: `standalone-${l2 ? 'l2' : 'l3'}-logical`, title: `${P.name} Standalone: ${l2 ? 'L2' : 'L3'} Logical`,
    subtitle: l2 ? 'One Host, Service Addresses on a Shared Subnet: No OSPF, No BGP, the Router Is the Gateway' : 'One Host, Every Service a /32 on a Dummy Interface, Announced over OSPF', width: W, height: 0 });
  const router = world(d, { l2 });
  const ids = {};
  const boxH = {};
  // first pass: heights of what stands in each slot
  const mk = (k, y, draft) => {
    const [col] = SLOT[k], x = col ? X1 - ONE_W : X0; // the slot's outer edge, as in the HA grid
    const spec = k === focus
      ? { id: k, kind: 'focus', icon: 'vm', x, y, w: ONE_W, title: `${P.name} Host`, badge: SINGLE, rows: hostRows(k, 'a', { standalone: true, l2 }) }
      : { id: k, kind: 'ext', icon: 'ext', x, y, w: ONE_W, title: PRODUCTS[k].name, badge: EXTERNAL, rows: EXT_ROWS[k](l2), minH: 160 };
    return draft ? new Diagram({ id: 'm' }).box({ ...spec }).h : d.box(spec);
  };
  const off1 = l2 ? 72 : 40;                   // row 1: room for the subnet bar in L2
  const row1H = Math.max(mk('core', 0, 1), mk('ims', 0, 1));
  const row2Y = ROW1_Y + off1 + row1H + ROW_GAP;
  for (const k of ['core', 'ims']) ids[k] = mk(k, ROW1_Y + off1);
  for (const k of ['dns', 'epdg']) ids[k] = mk(k, row2Y);
  const row2H = Math.max(ids.dns.h, ids.epdg.h);
  const bus2Y = row2Y + row2H + (l2 ? 100 : 44);
  spine(d, router, bus2Y, l2);
  for (const k of ['core', 'ims', 'dns', 'epdg']) {
    const b = ids[k], top = SLOT[k][1] === 0;
    if (!l2) {
      d.edge({ id: `${k}-drop`, kind: 'drop', from: { bus: 'net', seg: top ? 0 : 2 }, to: { box: k, side: top ? 'top' : 'bottom', dx: 28 },
        labels: k === focus ? [{ text: P.a.transit, side: 'right', t: 0.3, cls: 'ad', color: '#e4e9ec' }] : [] });
    } else if (k !== focus) {
      d.edge({ id: `${k}-routed`, kind: 'rtr', from: { bus: 'net', seg: top ? 0 : 2 }, to: { box: k, side: top ? 'top' : 'bottom', dx: 28 },
        labels: [{ text: 'Routed', side: 'right', t: 0.3, color: '#a3b4be' }] });
    } else {
      // the shared subnet: a bar the host and the router's .1 sit on
      const barY = top ? b.y - 40 : b.y + b.h + 40;
      d.bus({ id: 'vlan', kind: 'vlan', pts: [[b.x, barY], [b.x + b.w, barY]],
        labels: [{ x: b.x + 52, y: top ? barY + 22 : barY - 12, text: `Shared Subnet: ${P.subnet}`, cls: 'bl' }] });
      d.edge({ id: `${k}-drop`, kind: 'drop', from: { bus: 'vlan' }, to: { box: k, side: top ? 'top' : 'bottom', dx: 28 } });
      d.edge({ id: 'gw', kind: 'rtr', from: { bus: 'net', seg: top ? 0 : 2 }, to: { bus: 'vlan' }, at: { x: b.x + b.w - 28 },
        labels: [{ text: `Gateway: ${P.gw}`, side: 'left', color: '#e4e9ec', cls: 'ad' }] });
    }
  }
  const show = {
    core: { bgp: 1, policy: 1, owner: 1, sig: 1, peer: 'IMS' }, ims: { bgp: 1, policy: 1, peer: 'Core' }, dns: { owner: 1 }, epdg: { sig: 1 },
  }[focus];
  productLinks(d, { core: 'core', ims: 'ims', dns: 'dns', epdg: 'epdg' }, { l2, show, bgpDy: 44, polDy: l2 ? 64 : 134 });
  const extra = [{ tone: 'grey', t: 'External', name: 'The Rest of the Stack' }];
  d.H = legend(d, bus2Y + 44, extra) + 24;
  return d;
}

// ------------------------------------------------------------ physical
// Hosts in one column. The management switch runs down the left, the
// transit (L3) or service (L2) switch down the right; each host reaches
// each one with a single horizontal NIC line, so nothing can cross.
const MBAR = 110, TBAR = 1130, HX = 166, HW = 888, PX = 1440;

function physWorld(d, l2, sw, ha = false) {
  d.box({ id: 'internet', kind: 'world', icon: 'globe', x: PX, y: 80, w: 150, title: 'Internet', rows: [{ t: 'text', v: 'Default Route' }] });
  d.box({ id: 'carrier', kind: 'world', icon: 'carrier', x: 1690, y: 80, w: X1 - 1690, title: 'SIP Carrier', rows: [{ t: 'text', v: 'PSTN, SIP Port 5080' }] });
  const router = d.box({ id: 'router', kind: 'world', icon: 'router', x: PX, y: 200, w: X1 - PX, title: l2 ? 'Router' : 'Upstream Router',
    rows: l2 ? [{ t: 'text', v: 'Gateway .1 on Each Subnet' }, { t: 'text', v: 'Static Routes: UE Pools via UPF 10.10.51.33' }, { t: 'text', v: 'No OSPF and No BGP on the Hosts' }]
      : [{ t: 'text', v: `Transit: ${NET.router}, OSPF DR, Area 0` }, { t: 'text', v: 'Learns Every Service /32, Never the UE Pools' }, { t: 'text', v: ha ? 'Failover Referee: Each Node\'s OSPF View' : 'Every Host an OSPF Neighbour, Priority 0' }] });
  d.box({ id: 'ran', kind: 'world', icon: 'ran', x: PX, y: 370, w: 196, title: 'RAN', rows: [{ t: 'text', v: 'eNB, gNB' }] });
  d.box({ id: 'wifi', kind: 'world', icon: 'wifi', x: X1 - 196, y: 370, w: 196, title: 'Wi-Fi Access', rows: [{ t: 'text', v: NET.wifi }] });
  d.box({ id: 'phones', kind: 'world', icon: 'phone', x: PX, y: 520, w: X1 - PX, title: 'Phones', tsub: 'UEs', rows: [{ t: 'text', v: 'VoLTE and VoNR over the RAN, Wi-Fi Calling over Wi-Fi' }] });
  d.edge({ id: 'inet-rtr', kind: 'link', from: { box: 'internet', side: 'bottom', dx: 75 }, to: { box: 'router', side: 'top', dx: 75 } });
  d.edge({ id: 'inet-sip', kind: 'link', from: { box: 'internet', side: 'right', dy: 35 }, to: { box: 'carrier', side: 'left', dy: 35 }, labels: [{ text: 'SIP Trunk', color: '#c3ced5' }] });
  d.edge({ id: 'rtr-ran', kind: 'link', from: { box: 'router', side: 'bottom', dx: 98 }, to: { box: 'ran', side: 'top', dx: 98 } });
  d.edge({ id: 'rtr-wifi', kind: 'link', from: { box: 'router', side: 'bottom', x: X1 - 98 }, to: { box: 'wifi', side: 'top', dx: 98 } });
  d.edge({ id: 'ran-ue', kind: 'radio', from: { box: 'ran', side: 'bottom', dx: 98 }, to: { box: 'phones', side: 'top', dx: 98 }, labels: [{ text: 'LTE, NR', side: 'right', color: '#c3ced5' }] });
  d.edge({ id: 'wifi-ue', kind: 'radio', from: { box: 'wifi', side: 'bottom', dx: 98 }, to: { box: 'phones', side: 'top', x: X1 - 98 }, labels: [{ text: 'Wi-Fi', side: 'right', color: '#c3ced5' }] });
  d.box({ id: 'msw', kind: 'switch', icon: 'switch', x: X0 - 8, y: 200, w: 420, title: 'Management Switch', tsub: 'Management VLAN',
    rows: [{ t: 'text', v: `${NET.mgmt}, Gateway ${NET.mgmtGw}` }, { t: 'text', v: ha ? 'Web GUI and API: HTTPS 8443, Heartbeat Path 2' : 'Web GUI and API: HTTPS 8443' }] });
  d.box({ id: 'tsw', kind: 'switch', icon: 'switch', x: 980, y: 200, w: 320, ...sw });
  d.edge({ id: 'uplink', kind: 'trunk', from: { box: 'tsw', side: 'right', y: 244 }, to: { box: 'router', side: 'left', y: 244 }, labels: [{ lines: l2 ? ['Trunk', 'Every Subnet'] : ['Uplink', 'Transit VLAN'], color: '#e4e9ec' }] });
  return router;
}

// The two switch bars are created long and trimmed to the last host once it is placed
function physBars(d) {
  const ms = d.get('msw'), ts = d.get('tsw');
  d.bus({ id: 'mbar', kind: 'mgmt', pts: [[MBAR, ms.y + ms.h], [MBAR, 9999]] });
  d.bus({ id: 'tbar', kind: 'trunk', pts: [[TBAR, ts.y + ts.h], [TBAR, 9999]] });
}
function trimBars(d, lastM, lastT) {
  d.buses.find(b => b.id === 'mbar').pts[1][1] = lastM + 30;
  d.buses.find(b => b.id === 'tbar').pts[1][1] = lastT + 30;
}

// EasyManager in the host column: one host, or a frame with node A and an optional node B
function managerPhys(d, y, { pair }) {
  const host = (id, ab, parent, hy, badge) => {
    const n = MANAGER[ab];
    d.box({ id, parent, kind: pair ? 'host' : 'focus', icon: 'vm', dashed: ab === 'b', x: HX, y: hy, w: HW, title: pair ? `EasyManager Node ${ab.toUpperCase()}` : 'EasyManager Host',
      tsub: `${MANAGER.host}${ab === 'b' ? '-B' : ''}, ${MANAGER.size}`, badge,
      rows: [{ t: 'nics', id: 'nic', items: [{ k: 'mgmt', a: n.mgmt, l: 'Management NIC', w: 300, side: 'left' }, { k: 'nic', a: n.transit, l: 'Transit NIC, MTU 9000', w: 330, side: 'right' }] }] });
    d.edge({ id: `${id}-m`, kind: 'mgmt', from: { box: id, side: 'left', row: 'nic' }, to: { bus: 'mbar' } });
    d.edge({ id: `${id}-t`, kind: 'nic', from: { box: id, side: 'right', row: 'nic' }, to: { bus: 'tbar' } });
    return d.get(id).rowY.nic;
  };
  if (!pair) return host('em', 'a', undefined, y, SINGLE);
  d.box({ id: 'em-pair', kind: 'frame', x: HX - 16, y, w: HW + 32, h: 44 + 2 * 80 + 10 + 12, title: 'EasyManager', tsub: 'One Node, or an Active/Standby Pair' });
  host('em-a', 'a', 'em-pair', y + 44, ACTIVE);
  return host('em-b', 'b', 'em-pair', y + 44 + 90, OPTIONAL);
}
function managerNote(d, after) {
  const prev = d.get(after);
  d.box({ id: 'em-note', kind: 'note', x: PX, y: prev.y + prev.h + 16, w: X1 - PX, title: 'EasyManager',
    rows: [{ t: 'text', v: 'Owns Every Pair over the Management NIC' }, { t: 'text', v: 'Owner Calls to Each Node: HTTPS 8443' }, { t: 'text', v: 'Its Own /32 over OSPF on the Transit NIC' }, { t: 'text', v: 'Never in the Data Path' }] });
}

export function haPhysical() {
  const d = new Diagram({ id: 'ha-l3-physical', title: 'EasyCore HA: L3 Physical', subtitle: 'Nine Hosts (Ten with an EasyManager Pair), Two NICs Each: Management on the Left, the OSPF Transit on the Right', width: W, height: 0 });
  physWorld(d, false, { title: 'Transit Switch', tsub: 'Transit VLAN', rows: [{ t: 'text', v: `${NET.transit}, OSPF Area 0` }, { t: 'text', v: 'MTU 9000 (ePDG 3000)' }] }, true);
  physBars(d);
  let y = 330; let lastY = 0;
  for (const k of PHYS_ORDER) {
    const p = PRODUCTS[k];
    const fy = y;
    d.box({ id: `${k}-pair`, kind: 'frame', x: HX - 16, y: fy, w: HW + 32, h: 44 + 2 * 80 + 10 + 12, title: `${p.name} Pair`, tsub: p.what });
    ['a', 'b'].forEach((ab, i) => {
      const n = p[ab], id = `${k}-${ab}`;
      d.box({ id, parent: `${k}-pair`, kind: 'host', icon: 'vm', x: HX, y: fy + 44 + i * 90, w: HW, title: nodeTitle(k, ab), tsub: `${p.host}${ab === 'b' ? '-B' : ''}, ${p.size}`,
        badge: ab === 'a' ? ACTIVE : STANDBY,
        rows: [{ t: 'nics', id: 'nic', items: [{ k: 'mgmt', a: n.mgmt, l: 'Management NIC', w: 300, side: 'left' }, { k: 'nic', a: n.transit, l: `Transit NIC, MTU ${p.mtu || 9000}`, w: 330, side: 'right' }] }] });
      d.edge({ id: `${id}-m`, kind: 'mgmt', from: { box: id, side: 'left', row: 'nic' }, to: { bus: 'mbar' } });
      d.edge({ id: `${id}-t`, kind: 'nic', from: { box: id, side: 'right', row: 'nic' }, to: { bus: 'tbar' } });
      lastY = d.get(id).rowY.nic;
    });
    y += d.get(`${k}-pair`).h + 16;
  }
  lastY = managerPhys(d, y, { pair: true });
  y = d.get('em-pair').y + d.get('em-pair').h + 16;
  trimBars(d, lastY, lastY);
  d.box({ id: 'notes', kind: 'note', x: PX, y: 660, w: X1 - PX, title: 'Inside Each Pair',
    rows: [{ t: 'text', v: `ha0 WireGuard (${NET.ha0Port}, ePDG ${PRODUCTS.epdg.ha0Port.replace('UDP ', '')}) and Replication: Transit NIC` }, { t: 'text', v: 'Heartbeat UDP 7843: over ha0 and the Management NIC' },
      { t: 'text', v: 'Floating /32s: Dummy Interfaces, Active Node Only' }, { t: 'text', v: 'No Hypervisor Fencing: the Router Is the Referee' }] });
  const notes = d.get('notes');
  d.box({ id: 'between', kind: 'note', x: PX, y: notes.y + notes.h + 16, w: X1 - PX, title: 'Between the Pairs: eBGP',
    rows: [{ t: 'text', v: 'Core to EasyIMS and Core to EasyDNS' }, { t: 'text', v: 'Each Core Node with Each Peer Node: 4 Sessions Each' },
      { t: 'text', v: 'Loopback to Loopback over the Transit NIC' }, { t: 'text', v: 'UE Pools Only: the Core Announces, Accepts Nothing' }] });
  managerNote(d, 'between');
  d.H = legend(d, y + 8, [{ tone: 'ok', t: 'Active', name: 'Holds the Floats' }, { tone: 'blue', t: 'Standby', name: 'Takes Over on Failover' }, { tone: 'grey', t: 'Optional', name: 'A Second EasyManager Node' }]) + 24;
  return d;
}

export function standalonePhysical(focus, l2) {
  const P = PRODUCTS[focus];
  const d = new Diagram({ id: `standalone-${l2 ? 'l2' : 'l3'}-physical`, title: `${P.name} Standalone: ${l2 ? 'L2' : 'L3'} Physical`,
    subtitle: l2 ? 'One Host: a Management NIC and a Service NIC on a Shared Subnet' : 'One Host: a Management NIC and a Transit NIC to the OSPF Router', width: W, height: 0 });
  physWorld(d, l2, l2
    ? { title: 'Site Switch', tsub: 'Service VLANs', rows: [{ t: 'text', v: `This Host: ${P.subnet}, Shared` }, { t: 'text', v: 'Others: Their Own Subnet or the Transit' }] }
    : { title: 'Transit Switch', tsub: 'Transit VLAN', rows: [{ t: 'text', v: `${NET.transit}, OSPF Area 0` }, { t: 'text', v: 'MTU 9000 (ePDG 3000)' }] });
  physBars(d);
  let y = 330, lastM = 0, lastT = 0;
  for (const k of PHYS_ORDER) {
    const p = PRODUCTS[k];
    if (k === focus) {
      const nic = l2 ? { k: 'nic', a: P.subnet, l: `Service NIC, Gateway .1`, w: 330, side: 'right' } : { k: 'nic', a: P.a.transit, l: `Transit NIC, MTU ${P.mtu || 9000}`, w: 330, side: 'right' };
      const extra = l2 ? `Service Addresses on the Service NIC: ${P.floats[0][0]} and Up` : `Service /32s on Dummy Interfaces: ${P.floats[0][0]} and Up, Announced over OSPF`;
      d.box({ id: k, kind: 'focus', icon: 'vm', x: HX, y, w: HW, title: `${p.name} Host`, tsub: `${p.host}, ${p.size}`, badge: SINGLE,
        rows: [{ t: 'nics', id: 'nic', items: [{ k: 'mgmt', a: P.a.mgmt, l: 'Management NIC', w: 300, side: 'left' }, nic] }, { t: 'text', v: extra }] });
      d.edge({ id: `${k}-m`, kind: 'mgmt', from: { box: k, side: 'left', row: 'nic' }, to: { bus: 'mbar' } });
      lastM = d.get(k).rowY.nic;
    } else {
      d.box({ id: k, kind: 'ext', icon: 'ext', x: HX, y, w: HW, title: p.name, tsub: `${p.what}: Pair or Single Host`, badge: EXTERNAL,
        rows: [{ t: 'nics', id: 'nic', items: [{ k: 'loop', l: l2 ? 'Its Own Subnet or the Transit' : 'Transit NIC: OSPF Host', w: 330, side: 'right' }] }] });
    }
    d.edge({ id: `${k}-t`, kind: 'nic', from: { box: k, side: 'right', row: 'nic' }, to: { bus: 'tbar' } });
    lastT = d.get(k).rowY.nic;
    y += d.get(k).h + 16;
  }
  trimBars(d, lastM, lastT);
  d.H = legend(d, Math.max(y + 8, 680), [{ tone: 'grey', t: 'External', name: 'The Rest of the Stack' }]) + 24;
  return d;
}

// ------------------------------------------------------------ the single-node managed cluster (L3)
// One host per product, every one L3, and EasyManager owning all four: the
// HA cluster without failover.
const SW = 560;
export function managedSingleLogical() {
  const d = new Diagram({ id: 'managed-single-l3-logical', title: 'EasyCore Single-Node Managed Cluster: L3 Logical',
    subtitle: 'One Host per Product and EasyManager Owning All Four, Five Hosts: OSPF for Every Service /32, eBGP for the UE Pools, No Failover', width: W, height: 0 });
  const router = world(d, {});
  const spec = (k, y) => {
    const [col] = SLOT[k];
    return { id: k, kind: 'focus', icon: 'vm', x: col ? X1 - SW : X0, y, w: SW, title: `${PRODUCTS[k].name} Host`, tsub: PRODUCTS[k].host, badge: SINGLE, rows: hostRows(k, 'a', { standalone: true }) };
  };
  const h = k => new Diagram({ id: 'm' }).box(spec(k, 0)).h;
  const y1 = ROW1_Y + 40, row2Y = y1 + Math.max(h('core'), h('ims')) + ROW_GAP;
  for (const k of ['core', 'ims']) d.box(spec(k, y1));
  for (const k of ['dns', 'epdg']) d.box(spec(k, row2Y));
  const bus2Y = row2Y + Math.max(d.get('dns').h, d.get('epdg').h) + 44;
  spine(d, router, bus2Y, false, { lowLabelX: X0 + SW + 24 });
  for (const k of ['core', 'ims', 'dns', 'epdg']) {
    const top = SLOT[k][1] === 0;
    d.edge({ id: `${k}-drop`, kind: 'drop', from: { bus: 'net', seg: top ? 0 : 2 }, to: { box: k, side: top ? 'top' : 'bottom', dx: 28 },
      labels: [{ text: PRODUCTS[k].a.transit, side: 'right', t: 0.3, cls: 'ad', color: '#e4e9ec' }] });
  }
  productLinks(d, { core: 'core', ims: 'ims', dns: 'dns', epdg: 'epdg' },
    { show: { bgp: 1, dnsBgp: 1, policy: 1, owner: 1, sig: 1, managed: 1 }, bgpDy: 44, polDy: 134, dnsBgpX: 400, ownerX: [40, 190] });
  const emBottom = managerBand(d, bus2Y, { pair: false });
  d.H = legend(d, emBottom + 32, [{ tone: 'grey', t: 'Single Host', name: 'No Pair, No Failover' }]) + 24;
  return d;
}

export function managedSinglePhysical() {
  const d = new Diagram({ id: 'managed-single-l3-physical', title: 'EasyCore Single-Node Managed Cluster: L3 Physical',
    subtitle: 'Five Hosts, Two NICs Each: Management on the Left, the OSPF Transit on the Right', width: W, height: 0 });
  physWorld(d, false, { title: 'Transit Switch', tsub: 'Transit VLAN', rows: [{ t: 'text', v: `${NET.transit}, OSPF Area 0` }, { t: 'text', v: 'MTU 9000 (ePDG 3000)' }] });
  physBars(d);
  let y = 330, last = 0;
  for (const k of PHYS_ORDER) {
    const p = PRODUCTS[k];
    d.box({ id: k, kind: 'focus', icon: 'vm', x: HX, y, w: HW, title: `${p.name} Host`, tsub: `${p.host}, ${p.size}`, badge: SINGLE,
      rows: [{ t: 'nics', id: 'nic', items: [{ k: 'mgmt', a: p.a.mgmt, l: 'Management NIC', w: 300, side: 'left' }, { k: 'nic', a: p.a.transit, l: `Transit NIC, MTU ${p.mtu || 9000}`, w: 330, side: 'right' }] },
        { t: 'text', v: `Service /32s on Dummy Interfaces: ${p.floats[0][0]} and Up, Announced over OSPF` }] });
    d.edge({ id: `${k}-m`, kind: 'mgmt', from: { box: k, side: 'left', row: 'nic' }, to: { bus: 'mbar' } });
    d.edge({ id: `${k}-t`, kind: 'nic', from: { box: k, side: 'right', row: 'nic' }, to: { bus: 'tbar' } });
    y += d.get(k).h + 16;
  }
  last = managerPhys(d, y, { pair: false });
  y = d.get('em').y + d.get('em').h + 16;
  trimBars(d, last, last);
  d.box({ id: 'notes', kind: 'note', x: PX, y: 660, w: X1 - PX, title: 'Single Hosts',
    rows: [{ t: 'text', v: 'No Pairs: No ha0, No Heartbeat, No Failover' }, { t: 'text', v: 'Every Service /32 on a Dummy, over OSPF' },
      { t: 'text', v: 'eBGP: Core to EasyIMS, Core to EasyDNS' }, { t: 'text', v: 'Any Host Can Be Paired Later by API' }] });
  managerNote(d, 'notes');
  d.H = legend(d, Math.max(y + 8, d.get('em-note').y + d.get('em-note').h + 24), [{ tone: 'grey', t: 'Single Host', name: 'No Pair, No Failover' }]) + 24;
  return d;
}
