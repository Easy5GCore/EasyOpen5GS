// The EasyDNS servers this core owns (GET /easydns and its actions) as the
// core's administrator sees them: words, tones and explanations for the
// adoption's states, steps, codes and checks, the owner-code boxes and the
// address form's draft. Pure functions; tested in easydns.test.ts (every
// code the core sends has its explanation: internal/easydns's
// TestUIExplainsEveryCode reads this file).
import type { Schemas } from "./api.ts";

export type EasyDNSStatus = Schemas["EasyDNSStatus"];
export type EasyDNSAddresses = Schemas["EasyDNSAddresses"];
export type EasyDNSNodeAddress = Schemas["EasyDNSNodeAddress"];
export type EasyDNSNodeStatus = Schemas["EasyDNSNodeStatus"];
export type Tone = "neutral" | "ok" | "warn" | "err" | "info";

/** Every owner code starts with this (the ownerclaim package of EasyCore-HA, EasyDNS spec). */
export const CODE_PREFIX = "edns-owner1:";

type Info = { word: string; tone: Tone; explain: string };

/** The adoption's states (internal/easydns store.go). */
export const adoptionStates: Record<string, Info> = {
  none: {
    word: "Not Owned",
    tone: "neutral",
    explain:
      "This core owns no EasyDNS server. Paste the owner codes EasyDNS shows on its first start and the core sets EasyDNS up: its network, its pair, this core as its source and its DNS.",
  },
  running: {
    word: "Setting Up",
    tone: "info",
    explain:
      "A background job works through the steps below. It goes on after a restart or a core failover (the active core node resumes it).",
  },
  needs_input: {
    word: "Waiting For You",
    tone: "warn",
    explain:
      "The setup stopped for something only you can give: the addresses to confirm, or a new owner code. Nothing is lost; it goes on from this step.",
  },
  failed: {
    word: "Failed",
    tone: "err",
    explain:
      "A step failed. Its detail says why; fix the cause and choose Retry: the setup goes on from the failed step, never from the start.",
  },
  done: {
    word: "Owned",
    tone: "ok",
    explain:
      "This core owns EasyDNS and it serves this core's zones. The core keeps reading its nodes' roles; Run Again repeats the checks and redeploys only what changed.",
  },
  releasing: {
    word: "Releasing",
    tone: "info",
    explain:
      "The core unpairs itself as a source and gives up ownership. EasyDNS keeps its network, pair and zones and runs on its own.",
  },
  released: {
    word: "Released",
    tone: "neutral",
    explain:
      "This core no longer owns EasyDNS. EasyDNS runs on its own with what it had; a new owner code lets this or another core own it again.",
  },
};

export function adoptionState(state?: string): Info {
  return (
    adoptionStates[state ?? "none"] ?? {
      word: state ?? "",
      tone: "neutral",
      explain: "",
    }
  );
}

/** The adoption's steps, in order (internal/easydns run.go planSteps). */
export const steps: Record<string, { title: string; explain: string }> = {
  claim: {
    title: "Claim",
    explain:
      "Sends each owner code to its EasyDNS node (POST /owner/claim over HTTPS, the node's certificate checked against the code's fingerprint). Each node answers with an owner token, kept in this core's secret store, never shown or logged.",
  },
  addresses: {
    title: "Addresses",
    explain:
      "Reads what each EasyDNS node's network already has (GET /network) and fills the plan: the floating authoritative and recursive addresses, each node's transit interface, transit, loopback and pair link. You confirm them before anything changes.",
  },
  network: {
    title: "Network",
    explain:
      "Applies the L3 network on EasyDNS A (POST /network/preview, then /network/apply with a timed confirm): the transit interface, OSPF towards the upstream router and the /32 loopbacks. A change that cuts the core off reverts on its own.",
  },
  pair: {
    title: "Pair",
    explain:
      "Forms the EasyDNS pair: checks both nodes are ready (GET /ha/prerequisites), joins EasyDNS B to EasyDNS A with a one-time join code and waits until the pair is formed. Only on a core pair (two EasyDNS nodes).",
  },
  token: {
    title: "Pair Token",
    explain:
      "Moves to one owner token for the pair (the active node's), so the core follows whichever EasyDNS node is active.",
  },
  source: {
    title: "Source",
    explain:
      "Adds this core as an EasyDNS source (a one-time pairing link from this core, POST /sources/pair on EasyDNS): EasyDNS reads this core's DNS manifest and follows every deployment.",
  },
  dns: {
    title: "DNS",
    explain:
      "Sets EasyDNS's DNS plan: the authoritative and recursive servers on the floating addresses, the name servers and this core's zones (POST /dns/plan/preview, then /dns/plan/deploy), and waits for the deploy job.",
  },
  bgp: {
    title: "BGP",
    explain:
      "Peers every core node with every EasyDNS node over BGP, loopback to loopback (multihop 2, BFD): the core announces the UE pools whose phones ask the core's DNS and accepts nothing; EasyDNS accepts those pools alone and announces nothing. Then waits until EasyDNS has the sessions up and a route back to every pool. Skipped when the core has no BGP loopback or no such pool.",
  },
  verify: {
    title: "Verify",
    explain:
      "Checks the result: the source follows the current revision, every zone is loaded, the pair serves the same version on both nodes, and each name server answers for one of this core's names.",
  },
  release: {
    title: "Release",
    explain:
      "Unpairs this core as a source (unless kept) and releases ownership on every EasyDNS node (POST /owner/release); the owner tokens are deleted here.",
  },
};

/** The order the card lists the steps in. */
export const stepOrder = [
  "claim",
  "addresses",
  "network",
  "pair",
  "token",
  "source",
  "dns",
  "bgp",
  "verify",
  "release",
];

/** A step's state (internal/easydns store.go). */
export const stepStates: Record<string, { word: string; tone: Tone }> = {
  pending: { word: "Pending", tone: "neutral" },
  running: { word: "Running", tone: "info" },
  done: { word: "Done", tone: "ok" },
  failed: { word: "Failed", tone: "err" },
  skipped: { word: "Skipped", tone: "neutral" },
  waiting: { word: "Waiting For You", tone: "warn" },
};

export function stepState(state?: string) {
  return (
    stepStates[state ?? "pending"] ?? {
      word: state ?? "",
      tone: "neutral" as Tone,
    }
  );
}

/** What each code the core answers or stops with means, and what to do. */
export const codes: Record<string, string> = {
  "easydns.account_exists":
    "The EasyDNS node already has an owner account from another claim. Release it on EasyDNS (or reset its ownership) and make a new owner code.",
  "easydns.addresses_needed":
    "Some addresses could not be read from the EasyDNS nodes. Fill in the missing ones and confirm.",
  "easydns.already_transferred":
    "EasyManager owns the EasyDNS servers already: this core is their delegate. To change their network, pair or handover, open EasyManager.",
  "easydns.already_owned":
    "The EasyDNS node is already owned (or the code was used). Make a new owner code on the node; a node owned by another core must be released there first.",
  "managed_by_easymanager":
    "EasyManager owns the EasyDNS servers: this core manages their DNS plan, the appliances and telecom DNS only. Change the network, pair or handover in EasyManager.",
  "easydns.busy": "Another setup step runs now. Wait for it to finish.",
  "easydns.not_ready":
    "The EasyDNS adoption is not finished. Let it finish (state Done) before EasyManager takes the servers over.",
  "easydns.sync":
    "A change of the core's DNS did not reach EasyDNS: it did not take the new revision in time, or a name server does not answer a changed record as published (the Records tab's Last Change lists which).",
  "easydns.bgp":
    "The BGP peering with EasyDNS could not be set: EasyDNS refused its network change, or the core plan with the EasyDNS neighbors failed. Its detail says which; fix it and re-run.",
  "easydns.bgp_down":
    "The BGP sessions with EasyDNS did not come up, or EasyDNS has no route back to a UE pool. Check the router passes TCP 179 and BFD between the loopbacks, then re-run.",
  "easydns.caller_addresses":
    "This core has more addresses than EasyDNS accepts for its owner (16). Remove unused host addresses.",
  "easydns.claim_refused":
    "The EasyDNS node refused the claim. Its detail says why; make a new owner code and try again.",
  "easydns.claim_unverified":
    "The claim's answer could not be checked (the node did not confirm the owner). Make a new owner code and retry.",
  "easydns.clock":
    "This core's clock and the EasyDNS node's differ too much for the owner code. Fix NTP on both, then retry.",
  "easydns.code_invalid":
    "This is not an EasyDNS owner code. Paste all of it: it starts with edns-owner1:.",
  "easydns.code_needed":
    "The EasyDNS node must be claimed again (its code expired, was used, or its owner token no longer works). Make a new owner code on the node and paste it.",
  "easydns.confirm_addresses":
    "The addresses are read from the EasyDNS nodes and this core. Check them and confirm: nothing changes on EasyDNS before you do.",
  "easydns.core_address":
    "This core's own address for EasyDNS could not be found. Check this core's management address and HTTPS listener.",
  "easydns.core_peer":
    "The other core node's certificate could not be read, so EasyDNS could not be told to trust it. Check the pair link between the core nodes, then retry.",
  "easydns.deploy_failed":
    "EasyDNS's DNS deploy failed. Its detail names the cause; fix it on EasyDNS or here, then retry.",
  "easydns.deploy_timeout":
    "EasyDNS's DNS deploy did not finish in time. Check its Jobs page, then retry.",
  "easydns.dns":
    "Setting EasyDNS's DNS plan failed. Its detail names the call; retry once EasyDNS answers.",
  "easydns.dns_problems":
    "EasyDNS's DNS preview found errors in the plan. Its detail lists them; fix the addresses or zones and retry.",
  "easydns.confirm":
    "Hand Over needs your confirmation (confirm: true): the core's names move to EasyDNS and BIND on the core nodes only forwards to it.",
  "easydns.handover_active":
    "The EasyDNS servers answer the core's names (the handover is done, running or failed). Take DNS Back on the DNS page first, then release.",
  "easydns.handover_adopt":
    "EasyDNS could not take over the core's DNS /32 (its network or its DNS plan refused). The handover rolled back: BIND answers again. Its detail names the call.",
  "easydns.handover_bind":
    "After the rollback the core's BIND does not answer its names. Check BIND on the core nodes (systemctl status named) and the core's deployment.",
  "easydns.handover_blocked":
    "The handover cannot run now. Its detail lists why (a setup not done, a deployment running, a failed check); fix those and look again.",
  "easydns.handover_checks":
    "EasyDNS is not verified (its source, DNS, pair or lookups failed a check). Nothing changed on the core; fix EasyDNS and retry.",
  "easydns.handover_deploy":
    "The core deployment in DNS mode easydns failed or would not start. Nothing stays changed: the deployment rolled itself back and the handover went back to BIND.",
  "easydns.handover_failed":
    "A handover step failed. Its detail says why; the handover rolled back in reverse.",
  "easydns.handover_not_done":
    "The core's BIND already answers its names: there is nothing to take back.",
  "easydns.handover_peer":
    "The other core node does not get the core's names from ns1 or ns2 (or could not be asked). Nothing changed; check the route from that node to the EasyDNS loopbacks.",
  "easydns.handover_resolve":
    "This core node does not get the core's names right from ns1 or ns2. Nothing changed; check the route to the EasyDNS loopbacks and that EasyDNS serves the core's zones.",
  "easydns.handover_restore":
    "Going back to DNS mode local (BIND) failed. Deploy the core plan again from Review & deploy; its detail names the job.",
  "easydns.handover_rollback_failed":
    "Taking the DNS back failed part way. The steps say which; fix that and run Take DNS Back again.",
  "easydns.handover_route":
    "The core's DNS /32 is still announced into OSPF after the core dropped it, so another router announces it. Remove it there and retry; the handover rolled back.",
  "easydns.handover_unadopt":
    "EasyDNS would not drop the core's DNS /32 (its network or DNS plan refused). Remove the address on EasyDNS by hand only if the retry keeps failing.",
  "easydns.handover_verify":
    "After the handover EasyDNS did not answer the core's names at ns1, ns2 or the /32, or a check failed. The handover rolled back: BIND answers again.",
  "easydns.exists":
    "This core already owns EasyDNS (or a setup runs). Release it first to start over.",
  "easydns.failed":
    "The step failed. Its detail says why; retry once the cause is fixed.",
  "easydns.fingerprint":
    "The EasyDNS node's certificate does not match the code's fingerprint. Check that you reach the right node and that nobody sits in between; make a new code if the node's certificate changed.",
  "easydns.invalid": "A value is not valid. The message names the field.",
  "easydns.network":
    "Reading or applying EasyDNS's network failed. Its detail names the call; retry once EasyDNS answers.",
  "easydns.network_pending":
    "A network change waits for its confirmation on EasyDNS. Confirm or revert it there, then retry.",
  "easydns.network_problems":
    "EasyDNS's network preview found errors. Its detail lists them; fix the addresses and retry.",
  "easydns.network_reverted":
    "The network change reverted on EasyDNS: the core could not reach the node at its new address in time. Check the transit and the upstream router, then retry.",
  "easydns.network_unconfirmed":
    "The network change could not be confirmed. Check EasyDNS's Network page, then retry.",
  "easydns.no_such_node":
    "EasyDNS has no such node. Use a or b.",
  "easydns.not_adopted":
    "This core owns no EasyDNS server. Start with the owner codes.",
  "easydns.not_claimed":
    "The EasyDNS node is not claimed yet. Retry from the Claim step.",
  "easydns.not_paired":
    "The EasyDNS servers are not a pair, so there is nothing to switch over.",
  "easydns.pairing":
    "Forming the EasyDNS pair failed. Its detail names the call; retry once both nodes answer.",
  "easydns.pairing_checks":
    "The pairing checks failed on EasyDNS. The pair section lists which; fix them and retry.",
  "easydns.pairing_failed":
    "The EasyDNS pairing failed. Its detail says why; retry.",
  "easydns.pairing_timeout":
    "The EasyDNS pair did not form in time. Check both nodes' pair link, then retry.",
  "easydns.peer_error":
    "The other EasyDNS node answered with an error. Its detail says which; retry.",
  "easydns.prerequisites":
    "An EasyDNS node is not ready to pair. The pair section lists the checks that fail.",
  "easydns.rate_limited":
    "The EasyDNS node limits claims. Wait a minute, then retry.",
  "easydns.release":
    "Releasing an EasyDNS node failed. Its detail says which; retry the release.",
  "easydns.source_pair":
    "Adding this core as an EasyDNS source failed. Its detail says why; retry.",
  "easydns.sources":
    "Reading or changing EasyDNS's sources failed. Its detail names the call; retry.",
  "easydns.token_refused":
    "The EasyDNS node no longer accepts this core's owner token. Make a new owner code and paste it.",
  "easydns.unavailable":
    "EasyDNS ownership is not available on this core (no database, secret store or link service).",
  "easydns.unreachable":
    "The EasyDNS node does not answer. Check the address, the port and the network path, then retry.",
  "easydns.verify_failed":
    "A verification check failed. The Verification list says which; fix it and choose Run Again.",
};

export function codeExplain(code?: string): string {
  return (code && codes[code]) || "";
}

/** The verification checks (internal/easydns run.go checks). */
export const checks: Record<string, { title: string; explain: string }> = {
  easydns: {
    title: "EasyDNS",
    explain:
      "The core reaches the EasyDNS pair's active node with its owner token.",
  },
  source: {
    title: "Source",
    explain:
      "This core is a linked source on EasyDNS, its current revision accepted, nothing held and no conflicts; on a core pair both core nodes' pins are verified.",
  },
  dns_status: {
    title: "DNS Status",
    explain:
      "EasyDNS's DNS is deployed, named runs and every zone is loaded at its current serial.",
  },
  pair: {
    title: "Pair",
    explain:
      "The EasyDNS pair is formed and not degraded, and its standby serves the same version and zone serials as the active node.",
  },
  lookup: {
    title: "Lookup",
    explain:
      "A name server answers for one of this core's names (an A record from the DNS manifest), asked without recursion.",
  },
};

export function checkInfo(name: string) {
  const base = name.split(" ")[0];
  const c = checks[base] ?? { title: name, explain: "" };
  const rest = name.slice(base.length).trim();
  return { title: rest ? `${c.title}: ${rest}` : c.title, explain: c.explain };
}

/** A node role's tone: active green, standby blue. */
export function roleTone(role?: string): Tone {
  switch (role) {
    case "active":
    case "single":
      return "ok";
    case "standby":
      return "info";
    case "down":
    case "lost":
      return "err";
    default:
      return "neutral";
  }
}

export function roleWord(role?: string): string {
  if (!role) return "Unknown";
  return role.charAt(0).toUpperCase() + role.slice(1);
}

/** The owner-code boxes: EasyDNS A only on a single core, A and B on a core pair. */
export function codeNodes(corePaired: boolean): ("a" | "b")[] {
  return corePaired ? ["a", "b"] : ["a"];
}

export function nodeTitle(node: string, corePaired: boolean): string {
  return corePaired ? `EasyDNS ${node.toUpperCase()}` : "EasyDNS";
}

/** looksLikeCode is true once a pasted text could be a whole owner code. */
export function looksLikeCode(s: string): boolean {
  const t = s.trim();
  return t.startsWith(CODE_PREFIX) && t.length > CODE_PREFIX.length + 8;
}

/** The codes to send: trimmed, empty boxes left out. */
export function codesBody(codes: Record<string, string>): {
  a?: string;
  b?: string;
} {
  const out: { a?: string; b?: string } = {};
  for (const k of ["a", "b"] as const) {
    const v = (codes[k] ?? "").trim();
    if (v) out[k] = v;
  }
  return out;
}

/** The address form's fields (internal/easydns run.go missing). */
export const addressFields: Record<string, { label: string; explain: string }> =
  {
    zone: {
      label: "Zone",
      explain:
        "The zone the EasyDNS name servers are named in (ns1 and ns2.<zone>): one of this core's zones.",
    },
    upstream_rid: {
      label: "Upstream Router",
      explain:
        "The router ID of the OSPF router both EasyDNS nodes peer with (the router this core peers with).",
    },
    auth: {
      label: "Authoritative Address",
      explain:
        "The floating /32 the authoritative server answers on. On a pair the active node holds it; OSPF announces it from there.",
    },
    recursive: {
      label: "Recursive Address",
      explain:
        "The floating /32 the recursive resolver answers on (what UEs and NFs use as their DNS server).",
    },
    transit_interface: {
      label: "Transit Interface",
      explain:
        "The EasyDNS node's interface towards the upstream router (OSPF runs on it).",
    },
    transit: {
      label: "Transit",
      explain:
        "The node's transit address with its prefix length (CIDR), on the transit interface.",
    },
    loopback: {
      label: "Loopback",
      explain:
        "The node's own /32 (its router ID and management loopback), announced by OSPF.",
    },
    link: {
      label: "Pair Link",
      explain:
        "The node's address on the pair link between the two EasyDNS nodes (heartbeat and replication). Only on a pair.",
    },
  };

/** missingLabel words one of the status's missing fields. */
export function missingLabel(m: string): string {
  const parts = m.split(".");
  if (parts.length === 3 && parts[0] === "nodes") {
    return `EasyDNS ${parts[1].toUpperCase()} ${addressFields[parts[2]]?.label ?? parts[2]}`;
  }
  return addressFields[m]?.label ?? m;
}

/** addressDraft is the address form's start: what the status has, one row per node. */
export function addressDraft(
  st: Pick<EasyDNSStatus, "addresses" | "nodes" | "core_paired" | "mode">,
  prefill?: { zone?: string; upstream_rid?: string },
): EasyDNSAddresses {
  const a = st.addresses;
  const ids = st.nodes.length
    ? st.nodes.map((n) => n.node)
    : codeNodes(st.mode ? st.mode === "pair" : st.core_paired);
  return {
    zone: a?.zone || prefill?.zone || "",
    upstream_rid: a?.upstream_rid || prefill?.upstream_rid || "",
    auth: a?.auth ?? "",
    recursive: a?.recursive ?? "",
    nodes: ids.map((id) => {
      const n = (a?.nodes ?? []).find((x) => x.node === id);
      const ns = st.nodes.find((x) => x.node === id);
      return {
        node: id,
        management: n?.management || ns?.management || "",
        transit_interface: n?.transit_interface ?? "",
        transit: n?.transit ?? "",
        loopback: n?.loopback ?? "",
        link: n?.link ?? "",
      };
    }),
  };
}

/** addressesComplete mirrors the core's check: what must be set before the run goes on. */
export function addressesMissing(a: EasyDNSAddresses, pair: boolean): string[] {
  const out: string[] = [];
  const need = (v: string, f: string) => {
    if (!v.trim()) out.push(f);
  };
  need(a.auth, "auth");
  need(a.recursive, "recursive");
  if (pair) {
    need(a.upstream_rid, "upstream_rid");
    need(a.zone, "zone");
  }
  for (const n of a.nodes) {
    const p = `nodes.${n.node}.`;
    if (n.node === "a") need(n.transit_interface, p + "transit_interface");
    need(n.transit, p + "transit");
    need(n.loopback, p + "loopback");
    if (pair) need(n.link, p + "link");
  }
  return out;
}

/** What the card offers, by state. */
export function actions(
  st: Pick<EasyDNSStatus, "state" | "running" | "pair" | "last_error">,
) {
  const s = st.state;
  const code = st.last_error?.code;
  const releaseFailed = s === "failed" && st.last_error?.step === "release";
  return {
    /** Retry the failed step (a failed release: POST /easydns/release again). */
    retry: !st.running && s === "failed",
    releaseFailed,
    rerun: !st.running && s === "done",
    confirm:
      !st.running &&
      s === "needs_input" &&
      (code === "easydns.confirm_addresses" ||
        code === "easydns.addresses_needed"),
    newCode:
      !st.running &&
      (s === "needs_input" || s === "failed") &&
      (code === "easydns.code_needed" || code === "easydns.token_refused"),
    switchover: !st.running && s === "done" && !!st.pair?.formed,
    release:
      !st.running && (s === "done" || s === "failed" || s === "needs_input"),
  };
}

/** isDelegate: EasyManager owns the EasyDNS servers and this core is their
 * delegate (the DNS plan, the appliances and telecom DNS only; the network,
 * HA pair, upgrades and the handover are EasyManager's). */
export function isDelegate(st: Pick<EasyDNSStatus, "owner"> | undefined): boolean {
  return st?.owner?.role === "delegate";
}
