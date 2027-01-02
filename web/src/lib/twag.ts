// Trusted Wi-Fi (TWAG, Hotspot 2.0): the pool proposal and preview for the
// "wifi" data network. The server holds the same rule (core.WifiDNN).
import type { CoreDNN as DNN } from "./api.ts";
import { cidrIP, firstHost, parseCIDR, formatIPv4 } from "./core.ts";

export const WIFI_DNN = "wifi";

/** The site's Wi-Fi data network (by purpose, else the name "wifi"). */
export function wifiDNN(dnns: readonly DNN[] | undefined): DNN | undefined {
  return (dnns ?? []).find((d) => d.purpose === "wifi") ?? (dnns ?? []).find((d) => d.name.toLowerCase() === WIFI_DNN);
}

const overlaps = (a: string, b: string): boolean => {
  const x = parseCIDR(a);
  const y = parseCIDR(b);
  if (!x || !y) return false;
  const bits = Math.min(x.bits, y.bits);
  const mask = bits === 0 ? 0 : (0xffffffff << (32 - bits)) >>> 0;
  return ((x.ip & mask) >>> 0) === ((y.ip & mask) >>> 0);
};

/** The first free /24 from 10.64.0.0 on, for a new Wi-Fi pool. */
export function proposeWifiPool(dnns: readonly DNN[] | undefined): string {
  for (let i = 0; i < 256; i++) {
    const c = `10.64.${i}.0/24`;
    if (!(dnns ?? []).some((d) => overlaps(d.subnet, c))) return c;
  }
  return "";
}

/** A new Wi-Fi DNN like the server's: NATed like the first DNN, never announced, gateway .1. */
export function newWifiDNN(dnns: readonly DNN[] | undefined, subnet = proposeWifiPool(dnns)): DNN {
  const first = (dnns ?? [])[0];
  return {
    name: WIFI_DNN,
    subnet,
    gateway: subnet ? firstHost(subnet) : "",
    dns: first?.dns ? [...first.dns] : ["8.8.8.8", "1.1.1.1"],
    mtu: first?.mtu ?? 1400,
    nat: first?.nat ?? true,
    announce: false,
    purpose: "wifi",
  };
}

export interface PoolPreview {
  /** The TWAG's virtual gateway on the access points' VLAN: the pool's first host. */
  gateway: string;
  /** The first address a phone gets. */
  first: string;
  last: string;
  /** Addresses for phones (the network, the gateway and the broadcast excluded). */
  phones: number;
}

/** What the pool consumes: the gateway (.1) is the TWAG's, the first phone gets .2. */
export function previewWifiPool(subnet: string): PoolPreview | null {
  const p = parseCIDR(subnet);
  if (!p || p.bits > 29 || p.bits < 8) return null;
  const mask = (0xffffffff << (32 - p.bits)) >>> 0;
  const net = (p.ip & mask) >>> 0;
  const bcast = (net | (~mask >>> 0)) >>> 0;
  return {
    gateway: formatIPv4(net + 1),
    first: formatIPv4(net + 2),
    last: formatIPv4(bcast - 1),
    phones: bcast - net - 2,
  };
}

/** The pool's addresses listed in one line for the preview. */
export const previewText = (subnet: string): string => {
  const v = previewWifiPool(subnet);
  return v
    ? `Gateway ${v.gateway} (the TWAG's virtual gateway, not handed to phones); phones get ${v.first} to ${v.last} (${v.phones.toLocaleString()} addresses). Not in OSPF, not announced over BGP.`
    : "Give an IPv4 pool of /29 or larger.";
};

export { cidrIP };
