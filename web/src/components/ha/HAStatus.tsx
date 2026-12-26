import { type CSSProperties, type ReactNode, useEffect, useState } from "react";
import { Info } from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import { api, unwrap, type Schemas } from "@/lib/api";
import { useLiveQuery } from "@/lib/live";
import { useCan } from "@/lib/auth";
import { fmtTime } from "@/lib/utils";
import { Badge, Callout, Card, CardHeader, Tip } from "@/components/ui";
import { SystemTabStack } from "@/components/system/SystemTabStack";
import { useHASettings } from "@/components/ha/shared";
import { ClusterDiagram } from "@/components/ha/ClusterDiagram";
import type { ClusterActions, ClusterHAStatusLike, ClusterHere, ClusterModel, ClusterSwitchBody, ClusterSwitchResult } from "@/lib/cluster";
import { coreSwitchCall, coreSwitchCaps } from "@/lib/clusteractions";
import {
  ageText,
  ageTitle,
  alertTone,
  floatingCostText,
  healthText,
  heartbeatTone,
  holdersText,
  positionText,
  replicationText,
  roleView,
  routingText,
  transitionText,
  watchdogText,
  type HAStatusLike,
  type Tone,
} from "@/lib/ha";
import { alignRows, alertHelp, capFirst, fieldHelp, imsModel, imsName, nodeName, nodeRoles, takeoverView, type IMSBodyLike, type IMSModel, type DiagramIdentity, type RoutingStatusLike } from "@/lib/hapage";

export type HAStatusBody = Schemas["HAStatusBody"];

/** useNow re-renders every second so the ages stay current. */
export function useNow(): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, []);
  return now;
}

/** HelpLabel is a field's label with its explanation on hover or focus. */
export function HelpLabel({ label, help }: { label: ReactNode; help?: string }) {
  const text = help ? fieldHelp(help) || help : "";
  if (!text) return <>{label}</>;
  return (
    <span className="inline-flex items-center gap-1">
      {label}
      <Tip content={<span className="block max-w-xs">{text}</span>}>
        <button type="button" className="text-fg-subtle hover:text-fg" aria-label={`About ${typeof label === "string" ? label : "this field"}`}>
          <Info className="size-3" />
        </button>
      </Tip>
    </span>
  );
}

/** A row: label, value, and the key of its explanation. */
export type Row = [string, ReactNode, string?];

export function Rows({ rows, labelWidth = "9.5rem" }: { rows: Row[]; labelWidth?: string }) {
  return (
    <dl className="divide-y divide-line/70">
      {rows.map(([k, v, help]) => (
        <div key={k} className="grid gap-x-3 gap-y-0.5 px-4 py-2 text-[13px] sm:grid-cols-[var(--lw)_1fr]" style={{ "--lw": labelWidth } as CSSProperties}>
          <dt className="text-fg-muted">
            <HelpLabel label={k} help={help} />
          </dt>
          <dd className="min-w-0 break-words">{v}</dd>
        </div>
      ))}
    </dl>
  );
}

const yesNo = (ok: boolean, yes: string, no: string) => <Badge tone={ok ? "ok" : "err"}>{ok ? yes : no}</Badge>;
const toned = (v: { text: string; tone: Tone }) => <Badge tone={v.tone}>{v.text}</Badge>;
const mono = (v: ReactNode) => <span className="mono text-[12px]">{v}</span>;

/** NodePanel is one node's column in the Nodes card. */
function NodePanel({ title, role, rows, self }: { title: string; role: string; rows: Row[]; self?: boolean }) {
  const v = roleView(role);
  return (
    <div className="h-full min-w-0 rounded-lg border border-line">
      <div className="flex items-center justify-between gap-2 border-b border-line px-4 py-2">
        <div className="text-[13px] font-semibold">
          {title} <span className="ml-1 font-normal text-fg-muted">{self ? "This Node" : "Peer, as Last Heard"}</span>
        </div>
        <Badge tone={v.tone}>{v.word}</Badge>
      </div>
      <Rows rows={rows} labelWidth="8.5rem" />
    </div>
  );
}

/** ImsCard is the "IMS link" section: the linked EasyIMS, its last contact and its BGP session to each node, with the warnings. */
export function ImsCard({ m }: { m: IMSModel }) {
  return (
    <Card>
      <CardHeader
        title="EasyIMS Link"
        description="The EasyIMS linked to this core: when it last called the link API, which node answered, and its BGP session to each node (EasyIMS peers with both; only the active node announces the UE pools)."
        actions={<Badge tone={!m.linked ? "neutral" : m.warnings.some((w) => w.tone === "err") ? "err" : m.warnings.length ? "warn" : "ok"}>{!m.linked ? "Not Linked" : m.warnings.length ? "Attention" : "Healthy"}</Badge>}
      />
      {m.warnings.length > 0 && (
        <div className="space-y-2 px-4 py-3">
          {m.warnings.map((w) => (
            <Callout key={w.text} tone={w.tone === "err" ? "err" : "warn"}>
              {w.text}
            </Callout>
          ))}
        </div>
      )}
      {!m.linked ? (
        <div className="px-4 py-3 text-[13px] text-fg-muted">No EasyIMS is linked to this core. Pair one from EasyIMS (Core link) and its BGP sessions to both nodes appear here.</div>
      ) : (
        <Rows
          rows={[
            ["EasyIMS", mono(m.name), "ims.link"],
            ["Link", mono(m.linkId), "ims.link"],
            ["Paired", fmtTime(m.paired), "ims.link"],
            ["Last Contact", <Badge tone={m.contact.tone}>{m.contact.text}</Badge>, "ims.contact"],
            ...(m.bgp && !m.pair ? ([["EasyIMS BGP", mono(m.bgp), "ims.session"]] as Row[]) : []),
            ...(m.pair
              ? m.pair.cards.map(
                  (c): Row => [
                    c.title,
                    <span key={c.id} className="inline-flex flex-wrap items-center gap-x-2 gap-y-1">
                      <Badge tone={roleView(c.role).tone}>{roleView(c.role).word}</Badge>
                      {c.hostname && <span className="font-mono">{c.hostname}</span>}
                      <span className="text-fg-muted">{c.rows.map((r) => `${r.k}: ${r.v}`).join(", ")}</span>
                    </span>,
                    "ims.pair",
                  ],
                )
              : []),
            ...(m.pair
              ? m.pair.lines.map((l): Row => [`EasyIMS ${l.title.replace(/:.*$/, "")}`, <Badge tone={l.tone}>{[l.title.includes(":") ? l.title.replace(/^[^:]*: /, "") : "", l.detail || (l.tone === "ok" ? "Up" : "")].filter(Boolean).join(", ")}</Badge>, "ims.pair"])
              : []),
            ...(m.pair ? ([["EasyIMS Service /32s", mono(m.pair.cards.flatMap((c) => c.service.map((a) => `${a} (${c.title})`)).join(", ") || m.pair.cards[0]?.serviceNote || "—"), "ims.pair"]] as Row[]) : []),
            ...(m.pair
              ? m.pair.wires.map(
                  (w): Row => [
                    `${nodeName(w.node)} to ${imsName(w.ims)}`,
                    <span key={`${w.node}${w.ims}`} className="inline-flex flex-wrap items-center gap-x-2 gap-y-1">
                      <Badge tone={w.tone}>{w.line1}</Badge>
                      <span className="text-fg-muted">{w.line2}</span>
                    </span>,
                    w.announcing ? "ims.announcing" : "ims.session",
                  ],
                )
              : []),
            ...(m.pair ? [] : m.wires).map(
              (w): Row => [
                `Session to ${nodeName(w.node)}`,
                <span key={w.node} className="inline-flex flex-wrap items-center gap-x-2 gap-y-1">
                  <Badge tone={w.tone}>{w.line1}</Badge>
                  <span className="text-fg-muted">{w.line2}</span>
                </span>,
                w.announcing ? "ims.announcing" : "ims.session",
              ],
            ),
          ]}
        />
      )}
    </Card>
  );
}

/**
 * HAStatusView is the pair's state as this node reads it: a picture of who
 * holds the service addresses, the two nodes side by side, the OSPF reading,
 * the heartbeats, the replication, whether the standby can take over, and the
 * alerts with what they mean. Read-only: the High availability page's
 * Overview and the standby page both use it. Its cards stack in one column.
 */
/**
 * useCluster polls the whole cluster (GET /ha/cluster, every 3 s): every
 * pair of the stack, the same model every product's HA page draws.
 */
export function useCluster() {
  return useLiveQuery({ topic: "status:cluster", queryKey: ["ha-cluster"], queryFn: () => unwrap(api.GET("/ha/cluster")) });
}

/**
 * postClusterSwitch is POST /ha/cluster/switchover through the API client
 * (its CSRF token, and unwrap's problem message on an error). The path is
 * not in the generated client yet: the call is typed here until it is.
 */
const postClusterSwitch = (path: string, body: ClusterSwitchBody): Promise<ClusterSwitchResult> =>
  unwrap((api.POST as unknown as (p: string, init: { body: ClusterSwitchBody }) => Promise<{ data?: ClusterSwitchResult; error?: unknown; response: Response }>)(path, { body }));

/**
 * useClusterActions is this core's Make Active wiring for the diagram: every
 * pair through this core's POST /ha/cluster/switchover (lib/clusteractions.ts
 * says what stands against it); after a call the cluster view, the HA status
 * and the EasyDNS record are read again.
 */
function useClusterActions(status: ClusterHAStatusLike | null): ClusterActions {
  const can = useCan();
  const qc = useQueryClient();
  const call = coreSwitchCall(postClusterSwitch);
  return {
    caps: coreSwitchCaps(status, can("ha.write")),
    onMakeActive: async (kind, node) => {
      try {
        return await call(kind, node);
      } finally {
        for (const k of ["ha-cluster", "ha-status", "easydns"]) void qc.invalidateQueries({ queryKey: [k] });
      }
    },
  };
}

/**
 * ClusterCard is the EasyCore cluster at a glance: the same diagram on the
 * HA page of every product (the core, EasyIMS, EasyDNS), drawn live for the
 * node this page is served from (here gets the This Host pill), with each
 * card's Make Active button wired to switch any pair (status: this node's
 * HA status; none on a single node).
 */
export function ClusterCard({ here, status = null }: { here: ClusterHere; status?: ClusterHAStatusLike | null }) {
  const cluster = useCluster();
  const now = useNow();
  const actions = useClusterActions(status);
  return (
    <Card>
      <CardHeader
        title="The Cluster at a Glance"
        description="Every pair of the stack: the packet core, EasyIMS, the ePDG and EasyDNS. Each node with its role and addresses, the floating addresses on the node that holds them, each pair's link, heartbeat and replication, and the pairs' links to the core, as the core reads them; this node is marked This Host."
      />
      <div className="p-4">
        <ClusterDiagram model={cluster.data as ClusterModel | undefined} now={now} here={here} actions={actions} />
        {cluster.error && <p className="mt-2 text-[12px] text-fg-muted">The cluster view could not be read: {String((cluster.error as Error).message ?? cluster.error)}</p>}
      </div>
    </Card>
  );
}

export function HAStatusView({ body, maintenanceReason, ims, identities }: { body: HAStatusBody; maintenanceReason?: string; ims?: IMSBodyLike | null; identities?: DiagramIdentity[]; routingView?: RoutingStatusLike | null }) {
  const now = useNow();
  const settings = useHASettings();
  // The standby page passes the identities and routing (it has no sign-in for /ha/settings or the routing status).
  const idents = identities ?? (settings.data ? [settings.data.node.self, settings.data.node.peer] : undefined);
  const s = body.status as unknown as HAStatusLike;
  const peerName = s.peer.node || (s.node === "a" ? "b" : "a");
  const r = s.routing ?? { known: false, attached: false, upstream: "", exclusive: false, peer_routed: false, peer_holds: false };
  const take = takeoverView(s, now);
  const imsM = imsModel(ims, nodeRoles(s), now);
  const doingText = (a: HAStatusLike["action"], detail: string | undefined) =>
    a ? `${capFirst(a.kind)}: ${capFirst(a.reason)} (Deadline ${fmtTime(a.deadline)})` : detail ? capFirst(detail) : "Nothing in Progress";
  const maintText = (on: boolean, reason?: string) => (on ? <Badge tone="warn">{reason ? `On: ${reason}` : "On"}</Badge> : "Off");
  const stallText = (sec: number) => `${sec.toFixed(2)} s`;
  // A cost is a number (monospaced); "Not Announcing" and "Unknown" are words.
  const costCell = (t: string) => (/^\d+$/.test(t) ? mono(t) : t);
  const selfRows: Row[] = [
    ["Term", s.term, "status.term"],
    ["Floating Cost", costCell(floatingCostText(s.cost)), "status.cost"],
    ["Data Term", s.data_term === s.term || s.role !== "active" ? s.data_term : <Badge tone="warn">{s.data_term} (Behind Its Term)</Badge>, "status.data_term"],
    ["Health", <span className={s.health.ok ? "" : "text-err"}>{healthText(s.health)}</span>, "status.health"],
    ["Attached (Its View)", s.isolated ? <Badge tone="err">Not Attached: This Node's API Refuses Writes</Badge> : yesNo(r.attached, "Attached", "Not Attached"), "status.routing.attached"],
    ["Same Pair Settings", yesNo(s.peer.identity_ok, "Yes", "No: The Identities Differ"), "identity.id"],
    ["Management", mono(idents?.find((i) => i.id === s.node)?.management || "—"), "identity.management"],
    ["Watchdog", s.watchdog ? toned(watchdogText(s.watchdog)) : "—", "status.watchdog"],
    ["Maintenance", maintText(s.maintenance, maintenanceReason), "status.maintenance"],
    ["Doing", doingText(s.action, s.detail), "status.action"],
  ];
  if (s.max_stall_s !== undefined) selfRows.push(["Longest Stall", stallText(s.max_stall_s), "status.max_stall"]);
  const pw = s.peer.watchdog;
  const peerRows: Row[] = [
    ["Term", s.peer.term, "status.term"],
    ["Floating Cost", costCell(r.known ? floatingCostText(r.peer_holds ? r.peer_cost : 0) : "Unknown"), "status.cost"],
    ["Data Term", s.peer.data_term, "status.data_term"],
    ["Health", <span className={s.peer.health.ok ? "" : "text-err"}>{healthText(s.peer.health)}</span>, "status.health"],
    ["Attached (Its View)", yesNo(s.peer.attached, "Attached", "Not Attached"), "status.routing.attached"],
    ["Same Pair Settings", yesNo(s.peer.identity_ok, "Yes", "No: The Identities Differ"), "identity.id"],
    ["Management", mono(s.peer.management || "—"), "identity.management"],
    // An older peer's heartbeat carries no watchdog, action or stall: those rows read Not Reported.
    ...(pw ? ([["Watchdog", toned(watchdogText(pw)), "status.watchdog"]] as Row[]) : []),
    ["Maintenance", maintText(!!s.peer.maintenance), "status.maintenance"],
    ...(pw
      ? ([
          ["Doing", s.peer.doing ? capFirst(s.peer.doing) : "Nothing in Progress", "status.action"],
          ["Longest Stall", stallText(s.peer.max_stall_s ?? 0), "status.max_stall"],
        ] as Row[])
      : []),
  ];
  const [selfAligned, peerAligned] = alignRows(selfRows, peerRows, <span className="text-fg-muted">Not Reported</span>);
  const self = <NodePanel key="self" title={nodeName(s.node || "?")} role={s.role} rows={selfAligned} self />;
  const peer = <NodePanel key="peer" title={nodeName(peerName)} role={s.peer.role} rows={peerAligned} />;
  return (
    <SystemTabStack>
      {body.stale && (
        <Callout tone="warn">
          {body.detail || "The HA controller is not answering; these figures may be old."} Last update {ageText(s.updated, now)}.
        </Callout>
      )}
      {(s.alerts ?? []).map((a) => (
        <Callout key={a.key} tone={alertTone(a.level)}>
          <div className="font-medium">
            {a.text} <span className="font-normal text-fg-muted">(since {ageText(a.since, now)})</span>
          </div>
          {alertHelp(a.key) && <div className="mt-1 text-[12px] text-fg-muted">{alertHelp(a.key)}</div>}
        </Callout>
      ))}
      <ClusterCard here={{ kind: "core", node: s.node || "a" }} status={s} />
      {imsM && <ImsCard m={imsM} />}
      <Card>
        <CardHeader title="Nodes" description="Both nodes side by side: this node's own figures, the peer's from its last heartbeat." />
        <div className="grid items-stretch gap-4 p-4 lg:grid-cols-2">{s.node === "b" ? [peer, self] : [self, peer]}</div>
      </Card>
      <Card>
        <CardHeader
          title="Can the Standby Take Over?"
          description="All of it must hold for a failover or a switchover; the controller checks again before it acts."
          actions={<Badge tone={take.ok ? "ok" : s.maintenance ? "warn" : "err"}>{take.ok ? "Yes" : "No"}</Badge>}
        />
        <div className="px-4 py-3 text-[13px]">
          <p>{take.text}</p>
          {take.reasons.length > 0 && (
            <ul className="mt-1.5 list-disc space-y-0.5 pl-5 text-fg-muted">
              {take.reasons.map((x) => (
                <li key={x}>{x}</li>
              ))}
            </ul>
          )}
        </div>
      </Card>
      <Card>
        <CardHeader title="Routing (OSPF)" description="This node's reading of the routers' link-state database: the walk from the upstream router." />
        <Rows
          rows={[
            ["Attached", toned(routingText(r)), "status.routing.attached"],
            ["Upstream Router", mono(r.upstream || "—"), "upstream_rid"],
            ["Designated Router", r.dr ? mono(r.dr) : "—", "status.routing.dr"],
            ["Service Addresses", toned(holdersText(s)), "status.routing.holders"],
            ["This Node's Cost", r.own_cost ? mono(r.own_cost) : "Not Announcing", "status.cost"],
            ["Peer's Cost", r.peer_holds ? mono(r.peer_cost ?? "?") : r.known ? (r.peer_routed ? "Routed, Not Announcing" : "Not Routed") : "Unknown", "status.cost"],
            ["Exclusive", r.exclusive ? "Yes: No Other Holder" : "No", "status.routing.exclusive"],
            ...(r.foreign && r.foreign.length > 0 ? ([["Outside the Pair", <Badge tone="err">{r.foreign.join(", ")}</Badge>]] as Row[]) : []),
          ]}
        />
      </Card>
      <Card>
        <CardHeader title="Heartbeats" description="The last valid heartbeat from the peer on each path." />
        <Rows
          rows={[
            ["Pair Link (ha0)", <Badge tone={heartbeatTone(s.peer.seen_link, now)}>{ageTitle(s.peer.seen_link, now)}</Badge>, "heartbeat.link"],
            ["Management", <Badge tone={heartbeatTone(s.peer.seen_mgmt, now)}>{ageTitle(s.peer.seen_mgmt, now)}</Badge>, "heartbeat.management"],
            ["Authentication", s.peer.bad_mac ? <Badge tone="err">Heartbeats Arrive but Fail Authentication</Badge> : "Accepted", "heartbeat.port"],
          ]}
        />
      </Card>
      <Card>
        <CardHeader title="Replication" description="Where each node's databases are; the standby follows the active node." />
        <Rows
          rows={[
            [`${nodeName(s.node || "?")} (This Node)`, mono(positionText(s.position, now)), "status.replication"],
            [nodeName(peerName), mono(positionText(s.peer.position, now)), "status.replication"],
            ["Lag", replicationText(s.position, s.peer.position), "status.replication"],
            ["Caught Up", s.peer.role === "active" ? "—" : yesNo(s.peer.caught_up, "The Standby Is Caught Up", "The Standby Is Behind")],
            ["Newest Served Term", s.served_term, "status.term"],
          ]}
        />
      </Card>
      <Card>
        <CardHeader title="Last Role Change" />
        <Rows
          rows={[
            ["Change", transitionText(s.last_transition, now), "status.role"],
            ["Status Updated", s.updated ? `${fmtTime(s.updated)} (${ageTitle(s.updated, now)})` : "—"],
          ]}
        />
      </Card>
    </SystemTabStack>
  );
}
