import { type ReactNode, useEffect, useState } from "react";
import type { Schemas } from "@/lib/api";
import { fmtTime } from "@/lib/utils";
import { Badge, Callout, Card, CardHeader } from "@/components/ui";
import {
  ageText,
  alertTone,
  healthText,
  heartbeatTone,
  holdersText,
  positionText,
  replicationText,
  roleView,
  routingText,
  termText,
  transitionText,
  watchdogText,
  type HAStatusLike,
  type Tone,
} from "@/lib/ha";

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

function Rows({ rows }: { rows: [string, ReactNode][] }) {
  return (
    <dl className="divide-y divide-line/70">
      {rows.map(([k, v]) => (
        <div key={k} className="grid grid-cols-[9rem_1fr] gap-3 px-4 py-2 text-[13px]">
          <dt className="text-fg-muted">{k}</dt>
          <dd className="min-w-0 break-words">{v}</dd>
        </div>
      ))}
    </dl>
  );
}

const yesNo = (ok: boolean, yes: string, no: string) => <Badge tone={ok ? "ok" : "err"}>{ok ? yes : no}</Badge>;
const toned = (v: { text: string; tone: Tone }) => <Badge tone={v.tone}>{v.text}</Badge>;

/**
 * HAStatusView shows both nodes of the pair side by side, as this node sees
 * them, and the pair's heartbeats, replication and last transition. Read-only:
 * the active node's page and the standby page both use it.
 */
export function HAStatusView({ body }: { body: HAStatusBody }) {
  const now = useNow();
  const s = body.status as unknown as HAStatusLike;
  const self = roleView(s.role);
  const peer = roleView(s.peer.role);
  const peerName = s.peer.node || (s.node === "a" ? "b" : "a");
  const r = s.routing ?? { known: false, attached: false, upstream: "", exclusive: false, peer_routed: false, peer_holds: false };
  const selfRows: [string, ReactNode][] = [
    ["Term", termText(s.term, s.cost)],
    ["Data term", s.data_term === s.term || s.role !== "active" ? s.data_term : <Badge tone="warn">{s.data_term} (behind its term)</Badge>],
    ["Routing", toned(routingText(r))],
    ["Holds the addresses", toned(holdersText(s))],
  ];
  if (s.role !== "active") {
    selfRows.push(["Can take over", s.eligible ? <Badge tone="ok">Eligible</Badge> : <Badge tone="warn">{`Not eligible: ${s.not_eligible || "—"}`}</Badge>]);
    selfRows.push(["Exclusive", r.exclusive ? "yes (no other holder)" : "no"]);
  }
  if (s.isolated) selfRows.push(["Isolated", <Badge tone="err">Not attached: this node's API refuses writes</Badge>]);
  if (s.action) selfRows.push(["Doing", `${s.action.kind}: ${s.action.reason} (deadline ${fmtTime(s.action.deadline)})`]);
  else if (s.detail) selfRows.push(["Doing", s.detail]);
  selfRows.push(
    ["Health", <span className={s.health.ok ? "" : "text-err"}>{healthText(s.health)}</span>],
    ["Watchdog", s.watchdog ? toned(watchdogText(s.watchdog)) : "—"],
    ["Longest stall", s.max_stall_s !== undefined ? `${s.max_stall_s.toFixed(2)} s since the controller started` : "—"],
    ["Maintenance", s.maintenance ? <Badge tone="warn">On</Badge> : "Off"],
    ["Data position", <span className="mono text-[12px]">{positionText(s.position, now)}</span>],
  );
  return (
    <div className="space-y-5">
      {body.stale && (
        <Callout tone="warn">
          {body.detail || "The HA controller is not answering; these figures may be old."} Last update {ageText(s.updated, now)}.
        </Callout>
      )}
      {(s.alerts ?? []).map((a) => (
        <Callout key={a.key} tone={alertTone(a.level)}>
          {a.text} <span className="text-fg-muted">(since {ageText(a.since, now)})</span>
        </Callout>
      ))}
      <div className="grid items-start gap-5 lg:grid-cols-2">
        <Card>
          <CardHeader title={`Node ${s.node || "?"}`} description="This node" actions={<Badge tone={self.tone}>{self.word}</Badge>} />
          <Rows rows={selfRows} />
        </Card>
        <Card>
          <CardHeader title={`Node ${peerName}`} description="The peer, as last heard" actions={<Badge tone={peer.tone}>{peer.word}</Badge>} />
          <Rows
            rows={[
              ["Term", s.peer.term],
              ["Data term", s.peer.data_term],
              ["Routed (this node's view)", r.known ? yesNo(r.peer_routed, "Reached", "Not reached") : "unknown"],
              ["Attached (its view)", yesNo(s.peer.attached, "Attached", "Not attached")],
              ["Can take over", s.peer.role === "active" ? "—" : yesNo(s.peer.eligible, "Eligible", "Not eligible")],
              ["Caught up", yesNo(s.peer.caught_up, "Caught up", "Behind")],
              ["Same pair settings", yesNo(s.peer.identity_ok, "Yes", "No: the identities differ")],
              ["Health", <span className={s.peer.health.ok ? "" : "text-err"}>{healthText(s.peer.health)}</span>],
              ["Data position", <span className="mono text-[12px]">{positionText(s.peer.position, now)}</span>],
            ]}
          />
        </Card>
      </div>
      <Card>
        <CardHeader title="The pair" description="Heartbeats, replication and the last role change." />
        <Rows
          rows={[
            [
              "Heartbeat, pair link",
              <Badge tone={heartbeatTone(s.peer.seen_link, now)}>{ageText(s.peer.seen_link, now)}</Badge>,
            ],
            [
              "Heartbeat, management",
              <Badge tone={heartbeatTone(s.peer.seen_mgmt, now)}>{ageText(s.peer.seen_mgmt, now)}</Badge>,
            ],
            ["Heartbeat keys", s.peer.bad_mac ? <Badge tone="err">Heartbeats arrive but fail authentication</Badge> : "accepted"],
            ["Newest served term", s.served_term],
            ["Replication", replicationText(s.position, s.peer.position)],
            ["Last change", transitionText(s.last_transition, now)],
            ["Status updated", s.updated ? fmtTime(s.updated) : "—"],
          ]}
        />
      </Card>
    </div>
  );
}
