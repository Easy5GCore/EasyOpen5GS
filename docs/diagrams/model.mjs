// The EasyCore stack as data: every product, node, address and link the
// diagrams draw. Service addresses follow the published plan (one /24 per
// product, handed out from .30). Transit, management and Wi-Fi use the
// documentation ranges of RFC 5737, never a real site's.

export const NET = {
  transit: '192.0.2.0/24', router: '192.0.2.1',
  mgmt: '198.51.100.0/24', mgmtGw: '198.51.100.1',
  wifi: '203.0.113.0/24',
  pools: [['10.45.0.0/24', 'internet'], ['10.46.0.0/24', 'ims'], ['10.47.0.0/24', 'xcap']],
  ha0Port: 'UDP 51844', hbPort: 'UDP 7843',
};

// One entry per product. `a` and `b` are the two nodes of its pair; a single
// host (standalone) uses node a's addresses.
export const PRODUCTS = {
  core: {
    name: 'EasyOpen5GS', what: '4G and 5G Packet Core', short: 'Core', host: 'EASYOPEN5GS-00101',
    size: '16 vCPU, 16 GB RAM', subnet: '10.0.51.0/24', gw: '10.0.51.1',
    a: { transit: '192.0.2.11', mgmt: '198.51.100.11', loop: ['BGP Loopback', '10.0.51.47', 'bgp'], ha0: '10.0.51.48' },
    b: { transit: '192.0.2.12', mgmt: '198.51.100.12', loop: ['BGP Loopback', '10.0.53.30', 'bgp'], ha0: '10.0.53.31' },
    floats: [['10.0.51.30', 'MME'], ['10.0.51.40', 'NRF'], ['10.0.51.31', 'SGW-U'], ['10.0.51.41', 'AUSF'], ['10.0.51.32', 'AMF'], ['10.0.51.42', 'UDM'],
      ['10.0.51.33', 'UPF'], ['10.0.51.43', 'UDR'], ['10.0.51.34', 'PCRF'], ['10.0.51.44', 'PCF'], ['10.0.51.35', 'SCP'], ['10.0.51.45', 'NSSF'],
      ['10.0.51.36', 'HSS'], ['10.0.51.46', 'BSF'], ['10.0.51.37', 'SMF'], ['10.0.51.49', 'NTP'], ['10.0.51.38', 'SGW-C'], ['10.0.51.39', 'Adopted', 'adopt']],
    repl: ['Replication', 'MariaDB, MongoDB'],
    pools: true,
  },
  ims: {
    name: 'EasyIMS', what: 'IMS Voice and Messaging', short: 'IMS', host: 'EASYIMS-00101',
    size: '8 vCPU, 16 GB RAM', subnet: '10.0.50.0/24', gw: '10.0.50.1',
    a: { transit: '192.0.2.21', mgmt: '198.51.100.21', loop: ['BGP Loopback', '10.0.50.36', 'bgp'], ha0: '10.0.50.37' },
    b: { transit: '192.0.2.22', mgmt: '198.51.100.22', loop: ['BGP Loopback', '10.0.54.30', 'bgp'], ha0: '10.0.54.31' },
    floats: [['10.0.50.30', 'P-CSCF'], ['10.0.50.33', 'XCAP'], ['10.0.50.31', 'Media'], ['10.0.50.34', 'Rx, N5'], ['10.0.50.32', 'IMS DNS'], ['10.0.50.35', 'PSTN']],
    repl: ['Replication', 'MariaDB, Files'],
    l2Skip: ['IMS DNS'],             // L2 plans place no IMS DNS address: DNS answers where it is listed
    runs: 'P-, I-, S-CSCF, pyHSS, rtpengine, Asterisk, SMSC',
  },
  epdg: {
    name: 'ePDG and AAA', what: 'EasyCore-ePDG, Wi-Fi Calling', short: 'ePDG', host: 'EPDG-00101',
    size: '8 vCPU, 16 GB RAM', subnet: '10.0.52.0/24', gw: '10.0.52.1', mtu: 3000,
    a: { transit: '192.0.2.31', mgmt: '198.51.100.31', loop: ['Node Loopback', '10.0.52.34', 'loop'], ha0: '10.0.52.33' },
    b: { transit: '192.0.2.32', mgmt: '198.51.100.32', loop: ['Node Loopback', '10.0.55.31', 'loop'], ha0: '10.0.55.30' },
    floats: [['10.0.52.30', 'ePDG'], ['10.0.52.31', 'AAA']],
    repl: ['File Sync', 'TCP 7845'],
    ha0Port: 'UDP 51852',            // the ePDG pair's WireGuard port; the other pairs use NET.ha0Port
  },
  dns: {
    name: 'EasyDNS', what: 'BIND 9, ns1 and ns2', short: 'DNS', host: 'EASYDNS-00101',
    size: '4 vCPU, 6 GB RAM', subnet: '10.0.57.0/24', gw: '10.0.57.1',
    a: { transit: '192.0.2.41', mgmt: '198.51.100.41', loop: ['ns1', '10.0.57.32', 'loop'], ha0: '10.0.57.33' },
    b: { transit: '192.0.2.42', mgmt: '198.51.100.42', loop: ['ns2', '10.0.58.30', 'loop'], ha0: '10.0.58.31' },
    floats: [['10.0.57.30', 'Authoritative'], ['10.0.57.31', 'Recursive']],
    repl: ['Replication', 'MariaDB: Zones'],
    cols: 1,
    bgpPeer: true,                   // ns1 and ns2 are also its eBGP ends: each peers with each core node, and the core announces it the UE pools
  },
};

// Where each product sits on the shared grid (same in every diagram)
export const SLOT = { core: [0, 0], ims: [1, 0], dns: [0, 1], epdg: [1, 1] };
export const PHYS_ORDER = ['core', 'ims', 'epdg', 'dns'];

// Which repository gets which standalone set (a product without an L2 mode gets only L3)
export const REPOS = {
  EasyOpen5GS: { product: 'core', modes: ['l3', 'l2'] },
  EasyIMS: { product: 'ims', modes: ['l3', 'l2'] },
  EasyDNS: { product: 'dns', modes: ['l3', 'l2'] },
  'EasyCore-ePDG': { product: 'epdg', modes: ['l3'] },
  'EasyCore-HA': { product: null, modes: [] },
};
