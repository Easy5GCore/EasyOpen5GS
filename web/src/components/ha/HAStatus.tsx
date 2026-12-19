import { type ReactNode, useEffect, useState } from "react";
import type { Schemas } from "@/lib/api";
import { fmtTime } from "@/lib/utils";
import { Badge, Callout, Card, CardHeader } from "@/components/ui";
import {
  ageText,
  healthText,
  heartbeatTone,
  positionText,
  replicationText,
  roleView,
  transitionText,
  type HAStatusLike,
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
  return (
    <div className="space-y-5">
      {body.stale && (
        <Callout tone="warn">
          {body.detail || "The HA controller is not answering; these figures may be old."} Last update {ageText(s.updated, now)}.
        </Callout>
      )}
      <div className="grid items-start gap-5 lg:grid-cols-2">
        <Card>
          <CardHeader title={`Node ${s.node || "?"}`} description="This node" actions={<Badge tone={self.tone}>{self.word}</Badge>} />
          <Rows
            rows={[
              ["Term", s.term],
              ["OSPF", yesNo(s.ospf.full, "Full adjacency", "No Full adjacency")],
              ["Health", <span className={s.health.ok ? "" : "text-err"}>{healthText(s.health)}</span>],
              ["Maintenance", s.maintenance ? <Badge tone="warn">On</Badge> : "Off"],
              ["Data position", <span className="mono text-[12px]">{positionText(s.position, now)}</span>],
            ]}
          />
        </Card>
        <Card>
          <CardHeader title={`Node ${peerName}`} description="The peer, as last heard" actions={<Badge tone={peer.tone}>{peer.word}</Badge>} />
          <Rows
            rows={[
              ["Term", s.peer.term],
              ["OSPF", yesNo(s.peer.ospf.full, "Full adjacency", "No Full adjacency")],
              ["Health", <span className={s.peer.health.ok ? "" : "text-err"}>{healthText(s.peer.health)}</span>],
              ["VM state", s.peer.vm_state || "not read yet"],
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
            ["Replication", replicationText(s.position, s.peer.position)],
            ["Last change", transitionText(s.last_transition, now)],
            ["Status updated", s.updated ? fmtTime(s.updated) : "—"],
          ]}
        />
      </Card>
    </div>
  );
}
