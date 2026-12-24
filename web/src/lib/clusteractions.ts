/*
 * EasyOpen5GS's Make Active wiring for the shared cluster diagram: what this
 * core can switch, pair by pair, and the call for each.
 *
 * - The core pair: this node's own controller (POST /ha/switchover, needs
 *   ha.write), from the active node's page; the standby must be healthy,
 *   attached and eligible (the same rule as the Actions tab).
 * - The EasyDNS pair: through the core that owns it (POST
 *   /easydns/switchover, needs easydns.manage), once its setup is done and
 *   its pair formed (the same rule as the EasyDNS card).
 * - EasyIMS switches its own pair; the ePDG pair has no switchover API (its
 *   CLI on its active node does it).
 */
import { fromActive, peerBlock, type ClusterHAStatusLike, type ClusterKind, type ClusterNo, type ClusterSwitch, type ClusterSwitchResult } from "./cluster.ts";
import { actions, type EasyDNSStatus } from "./easydns.ts";

/** Every reason this core's wiring gives, each explained (the button shows the word, its tooltip the sentence). */
export const CORE_NO = {
  haWrite: { word: "Needs the Admin Role", why: "Switching the core pair over needs the admin role (the ha.write permission)." },
  dnsManage: { word: "Needs the Admin Role", why: "Switching the EasyDNS pair over needs the admin role (the easydns.manage permission)." },
  ims: { word: "Switch in EasyIMS", why: "EasyIMS runs its own pair: switch it over on EasyIMS's High Availability page." },
  epdg: { word: "Use the ePDG's CLI", why: "The ePDG pair has no switchover API: on its active node, run easycore-ha switchover." },
  dnsNone: { word: "Not Owned by This Core", why: "This core owns no EasyDNS servers: EasyDNS switches its own pair on its High Availability page." },
  dnsReading: { word: "EasyDNS Not Read Yet", why: "This core's EasyDNS record has not been read yet (GET /easydns)." },
  dnsRunning: { word: "EasyDNS Run Going On", why: "An EasyDNS run (adopt, retry or release) is going on: wait for it to stop." },
  dnsNotDone: { word: "EasyDNS Setup Not Done", why: "The core's EasyDNS setup is not done: finish it on the EasyDNS card first." },
  dnsNotPaired: { word: "EasyDNS Not a Pair", why: "The EasyDNS servers are not a formed pair: there is no standby to switch to." },
} satisfies Record<string, ClusterNo>;

/** What the core's wiring reads: this node's HA status (null: a single node), the user's permissions, the core's EasyDNS record (null: none; undefined: not read). */
export interface CoreSwitchIn {
  status: ClusterHAStatusLike | null;
  canHA: boolean;
  canDNS: boolean;
  dns: Pick<EasyDNSStatus, "state" | "running" | "pair" | "last_error"> | null | undefined;
}

/** dnsBlock is why the core cannot switch its EasyDNS pair now (the EasyDNS card's rule: setup done, nothing running, the pair formed). */
function dnsBlock(st: CoreSwitchIn["dns"]): ClusterNo | null {
  if (st === undefined) return CORE_NO.dnsReading;
  if (st === null || actions(st).switchover) return null;
  if (st.running) return CORE_NO.dnsRunning;
  if (st.state !== "done") return CORE_NO.dnsNotDone;
  return CORE_NO.dnsNotPaired;
}

/** coreSwitchCaps is what this core can switch, per pair (see the file's head). */
export function coreSwitchCaps(i: CoreSwitchIn): Record<ClusterKind, ClusterSwitch> {
  const page = fromActive(i.status);
  return {
    core: { elsewhere: page, denied: i.canHA ? null : CORE_NO.haWrite, block: peerBlock(i.status) },
    dns: { elsewhere: page ?? (i.dns === null ? CORE_NO.dnsNone : null), denied: i.canDNS ? null : CORE_NO.dnsManage, block: dnsBlock(i.dns) },
    ims: { elsewhere: CORE_NO.ims, denied: null, block: null },
    epdg: { elsewhere: CORE_NO.epdg, denied: null, block: null },
  };
}

/** The calls the core's Make Active makes: its own pair's switchover, and its EasyDNS pair's. */
export interface CoreSwitchCalls {
  ha: () => Promise<ClusterSwitchResult>;
  easydns: () => Promise<ClusterSwitchResult>;
}

/** coreSwitchCall asks the right pair to switch over (the node is the pair's standby: a switchover makes it active); the other pairs are not switched from here. */
export function coreSwitchCall(kind: ClusterKind, calls: CoreSwitchCalls): Promise<ClusterSwitchResult> {
  if (kind === "core") return calls.ha();
  if (kind === "dns") return calls.easydns();
  return Promise.reject(new Error(`The ${kind} pair is not switched from this core.`));
}
