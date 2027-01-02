/*
 * EasyOpen5GS's Make Active wiring for the shared cluster diagram. Every pair
 * switches from here (the core, EasyIMS, the ePDG, EasyDNS): the button asks
 * this core's own backend (POST /ha/cluster/switchover with the pair and the
 * node, needs ha.write), which forwards it to the pair. Each pair's switch
 * path is in the cluster view (whether this core can reach the pair now);
 * on the core pair, its own HA status adds the standby's rule (healthy,
 * attached, eligible: the same as the Actions tab).
 */
import { clusterSwitchCall, clusterSwitchCaps, type ClusterActions, type ClusterHAStatusLike, type ClusterKind, type ClusterSwitch } from "./cluster.ts";

/** OWN_PAIR is the pair this product runs: its HA status is the core pair's. */
export const OWN_PAIR: ClusterKind = "core";

/** coreSwitchCaps is what stands against each pair's switchover on this core's page (status: this node's HA status, null on a single node). */
export function coreSwitchCaps(status: ClusterHAStatusLike | null, canHA: boolean): Record<ClusterKind, ClusterSwitch> {
  return clusterSwitchCaps(OWN_PAIR, status, canHA);
}

/** coreSwitchCall is Make Active's call through this core's API client (post: its POST, which sends the session's CSRF token). */
export const coreSwitchCall = (post: Parameters<typeof clusterSwitchCall>[0]): ClusterActions["onMakeActive"] => clusterSwitchCall(post);
