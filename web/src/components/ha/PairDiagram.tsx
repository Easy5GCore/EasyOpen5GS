import { type ReactNode } from "react";
import { ageText, heartbeatTone, replicationText, roleView, termText, type HAStatusLike, type Tone } from "@/lib/ha";
import { pairDiagramModel, type DiagramIdentity, type DiagramNode } from "@/lib/hapage";

/*
 * The pair as a reference-architecture picture, in the visual language of the
 * EasyIMS "IMS reference network" diagram: one SVG on a viewBox, an upstream
 * router box on top, the transit bus (thick accent line) with a drop and a
 * port circle per node, each node a titled card with its figures and its
 * service /32s as pills, and labelled wires between the cards (pair link,
 * management heartbeat, replication). Every colour is a theme token, so it
 * follows light and dark; every state is also written as text.
 */

const W = 860;
const M = 14;
const CW = 310;
const AX = M;
const BX = W - M - CW;
const BUS = 132;
const CY = 196;

const tok: Record<Tone, { c: string; s: string }> = {
  ok: { c: "var(--color-ok)", s: "var(--color-ok-soft)" },
  warn: { c: "var(--color-warn)", s: "var(--color-warn-soft)" },
  err: { c: "var(--color-err)", s: "var(--color-err-soft)" },
  info: { c: "var(--color-info)", s: "var(--color-info-soft)" },
  neutral: { c: "var(--color-fg-subtle)", s: "var(--color-neutral-soft)" },
};
const INK = "var(--color-fg)";
const MUTE = "var(--color-fg-muted)";
const LINE = "var(--color-line)";
const PANEL = "var(--color-surface)";
const PG = "var(--color-surface-2)";
const BLUE = "var(--color-accent)";
const BFILL = "var(--color-accent-soft)";
const VIOLET = "var(--color-violet)";

const clip = (s: string, n: number) => (s.length > n ? `${s.slice(0, n - 1)}…` : s);
const word: Record<Tone, string> = { ok: "ok", warn: "late", err: "down", info: "ok", neutral: "unknown" };

type TProps = { x: number; y: number; children: ReactNode; anchor?: "start" | "middle" | "end"; fill?: string; size?: number; weight?: number; mono?: boolean };
function T({ x, y, children, anchor, fill = INK, size = 12.5, weight = 400, mono }: TProps) {
  return (
    <text x={x} y={y} textAnchor={anchor} fill={fill} fontSize={size} fontWeight={weight} fontFamily={mono ? "var(--font-mono)" : undefined}>
      {children}
    </text>
  );
}

function RolePill({ x, y, role }: { x: number; y: number; role: string }) {
  const v = roleView(role);
  const t = tok[v.tone];
  const w = v.word.length * 8 + 22;
  return (
    <g>
      <rect x={x - w} y={y} width={w} height={22} rx={11} fill={t.s} stroke={t.c} />
      <T x={x - w / 2} y={y + 15.5} anchor="middle" fill={t.c} size={11.5} weight={700}>
        {v.word.toUpperCase()}
      </T>
    </g>
  );
}

function Pill({ x, y, w, left, right, tone, dashed }: { x: number; y: number; w: number; left: string; right: string; tone: Tone; dashed?: boolean }) {
  const t = tone === "ok" ? { c: BLUE, s: BFILL } : tok[tone];
  return (
    <g>
      <rect x={x} y={y} width={w} height={22} rx={11} fill={t.s} stroke={t.c} strokeDasharray={dashed ? "4 3" : undefined} />
      <T x={x + 11} y={y + 15.5} fill={tone === "ok" ? BLUE : t.c} size={12} weight={500} mono>
        {left}
      </T>
      <T x={x + w - 11} y={y + 15.5} anchor="end" fill={tone === "ok" ? BLUE : t.c} size={11.5}>
        {right}
      </T>
    </g>
  );
}

function VmIcon({ x, y }: { x: number; y: number }) {
  return (
    <g stroke={BLUE} strokeWidth={1.6} fill="none">
      <rect x={x} y={y} width={16} height={12} rx={2} />
      <line x1={x + 4} y1={y + 15} x2={x + 12} y2={y + 15} />
    </g>
  );
}

function RouterIcon({ cx, cy }: { cx: number; cy: number }) {
  return (
    <g stroke={BLUE} strokeWidth={1.6} fill="none">
      <circle cx={cx} cy={cy} r={10} />
      <path d={`M${cx - 6} ${cy}h12M${cx} ${cy - 6}v12`} />
    </g>
  );
}

function rowsOf(n: DiagramNode): [string, string][] {
  const r: [string, string][] = [];
  if (n.loopback) r.push(["Node /32", n.loopback]);
  if (n.link) r.push(["ha0 link", n.link]);
  if (n.management) r.push(["MGMT", n.management]);
  r.push(
    ["Term", n.self ? termText(n.term, n.cost ?? 0) : String(n.term)],
    ["Data term", String(n.dataTerm)],
    ["Health", clip(n.healthWords, 30)],
  );
  if (n.notEligible) r.push(["Takeover", clip(n.notEligible, 30)]);
  r.push(["MariaDB", clip(n.mariadb || "—", 30)]);
  r.push(["MongoDB", n.mongo || "—"]);
  return r;
}

function NodeCard({ n, x, h, cx, rowsN }: { n: DiagramNode; x: number; h: number; cx: number; rowsN: number }) {
  const rows = rowsOf(n);
  const shown = n.addresses.slice(0, 4);
  const y0 = CY + 58 + rowsN * 19 + 14;
  const holdTone: Tone = n.holdsOk ? "ok" : "err";
  return (
    <g role="group" aria-label={`Node ${n.id}, ${roleView(n.role).word}${n.holds ? ", announces the service addresses" : ""}`}>
      <title>{`Node ${n.id}: ${roleView(n.role).word}`}</title>
      <rect x={x} y={CY} width={CW} height={h} rx={4} fill={PG} stroke={n.holds ? tok[holdTone].c : LINE} strokeWidth={n.holds ? 2 : 1} />
      <VmIcon x={x + 12} y={CY + 12} />
      <T x={x + 36} y={CY + 22} weight={700} size={14}>
        Node {n.id}
        <tspan dx={8} fill={MUTE} fontWeight={400} fontSize={12}>
          {n.self ? "this node" : "the peer, as last heard"}
        </tspan>
      </T>
      <T x={x + 36} y={CY + 40} fill={MUTE} size={12}>
        {n.attached ? "attached to the upstream router" : "not attached to the router"}
      </T>
      <RolePill x={x + CW - 12} y={CY + 10} role={n.role} />
      {rows.map(([k, v], i) => (
        <g key={k}>
          <T x={x + 14} y={CY + 68 + i * 19} fill={MUTE} size={12}>
            {k}
          </T>
          <T x={x + 104} y={CY + 68 + i * 19} size={12} mono={k !== "Health" && k !== "Takeover"} fill={k === "Takeover" ? tok.warn.c : undefined}>
            {v}
          </T>
        </g>
      ))}
      <line x1={x + 12} y1={y0 - 8} x2={x + CW - 12} y2={y0 - 8} stroke={LINE} />
      <T x={x + 14} y={y0 + 8} fill={MUTE} size={12} weight={600}>
        Service /32s
      </T>
      {shown.length === 0 ? (
        <Pill x={x + 12} y={y0 + 16} w={CW - 24} left={n.known ? (n.otherHolds ? "none: the peer announces them" : "none announced") : "unknown"} right="" tone={n.known && !n.otherHolds ? "warn" : "neutral"} dashed />
      ) : (
        shown.map((a, i) => <Pill key={a} x={x + 12} y={y0 + 16 + i * 28} w={CW - 24} left={a} right={n.holds ? `cost ${n.cost ?? "?"}` : "floating"} tone={holdTone} />)
      )}
      {n.addresses.length > shown.length && (
        <T x={x + 14} y={y0 + 16 + shown.length * 28 + 14} fill={MUTE} size={12}>
          +{n.addresses.length - shown.length} more
        </T>
      )}
      <T x={cx + 8} y={BUS + 50} size={12} fill={n.attached ? MUTE : tok.err.c} weight={n.attached ? 400 : 600}>
        {n.attached ? (n.holds ? `announcing · cost ${n.cost ?? "?"}` : "attached · not announcing") : "not attached"}
      </T>
    </g>
  );
}

/**
 * PairDiagram draws the pair from live status: the upstream router, the
 * transit bus, the two nodes (a left, b right) with their term, health,
 * replication positions and the service /32s on whichever node announces
 * them, and the pair link, management heartbeat and replication between them.
 */
export function PairDiagram({ status, now, identities }: { status: HAStatusLike; now: number; identities?: DiagramIdentity[] }) {
  const m = pairDiagramModel(status, identities);
  const [a, b] = m.nodes;
  const rowsN = Math.max(rowsOf(a).length, rowsOf(b).length);
  const maxAddr = Math.min(4, Math.max(a.addresses.length, b.addresses.length, 1));
  const extra = Math.max(a.addresses.length, b.addresses.length) > 4 ? 18 : 0;
  const CH = Math.max(58 + rowsN * 19 + 14 + 24 + maxAddr * 28 + extra + 10, 236 + 70);
  const acx = AX + CW / 2;
  const bcx = BX + CW / 2;
  const gx0 = AX + CW;
  const gx1 = BX;
  const gm = (gx0 + gx1) / 2;
  const NOTE = 28;
  const noteY = CY + CH + 12;
  const H = noteY + m.notices.length * NOTE + 24 + 16;
  const link = heartbeatTone(status.peer.seen_link, now);
  const mgmt = heartbeatTone(status.peer.seen_mgmt, now);
  const lineY = { link: CY + 78, mgmt: CY + 150, repl: CY + 236 };
  const act = a.role === "active" ? a : b.role === "active" ? b : null;
  const aFirst = act === a;
  const holdsTone = tok[m.holderTone];
  const alertsN = status.alerts?.length ?? 0;
  const label = `The pair: upstream router ${m.upstream}; node a ${roleView(a.role).word}, node b ${roleView(b.role).word}; ${m.holderWords}; pair link heard ${ageText(status.peer.seen_link, now)}, management heartbeat heard ${ageText(status.peer.seen_mgmt, now)}; ${replicationText(status.position, status.peer.position)}.`;

  return (
    <figure className="w-full">
      <div className="overflow-x-auto">
        <svg viewBox={`0 0 ${W} ${H}`} className="block h-auto w-full min-w-[680px]" role="img" aria-label={label}>
          <title>{label}</title>
          {/* alerts, top right */}
          {alertsN > 0 && (
            <g>
              <rect x={W - M - 150} y={22} width={150} height={24} rx={12} fill={tok.err.s} stroke={tok.err.c} />
              <T x={W - M - 75} y={38} anchor="middle" fill={tok.err.c} size={12} weight={600}>
                {alertsN} alert{alertsN > 1 ? "s" : ""} raised
              </T>
            </g>
          )}
          {/* upstream router */}
          <rect x={W / 2 - 110} y={14} width={220} height={66} rx={5} fill={PG} stroke={LINE} />
          <RouterIcon cx={W / 2 - 84} cy={38} />
          <T x={W / 2 - 64} y={43} weight={700} size={14}>
            Upstream router · OSPF
          </T>
          <T x={W / 2 - 96} y={64} size={12} mono>
            {m.upstream}
            {m.dr && m.dr !== m.upstream ? <tspan fill={tok.warn.c}>{`  DR ${m.dr}`}</tspan> : m.dr ? <tspan fill={MUTE}>{"  · is the DR"}</tspan> : null}
          </T>
          <line x1={W / 2} y1={80} x2={W / 2} y2={BUS} stroke={BLUE} strokeWidth={2.5} />
          {/* transit bus */}
          <line x1={M} y1={BUS} x2={W - M} y2={BUS} stroke={BLUE} strokeWidth={5} strokeLinecap="round" />
          <T x={M} y={BUS - 12} weight={700} size={13}>
            Transit<tspan dx={8} fill={MUTE} fontWeight={400} fontSize={12}>OSPF area 0 · the pair's service /32s ride on it</tspan>
          </T>
          {[
            [acx, a],
            [bcx, b],
          ].map(([cx, n]) => {
            const nn = n as DiagramNode;
            return (
              <g key={nn.id}>
                <line x1={cx as number} y1={BUS} x2={cx as number} y2={CY} stroke={nn.attached ? BLUE : tok.err.c} strokeWidth={nn.holds ? 3 : 1.75} strokeDasharray={nn.attached ? undefined : "6 4"} />
                <circle cx={cx as number} cy={BUS} r={4.5} fill={PANEL} stroke={nn.attached ? BLUE : tok.err.c} strokeWidth={2} />
              </g>
            );
          })}
          <NodeCard n={a} x={AX} h={CH} cx={acx} rowsN={rowsN} />
          <NodeCard n={b} x={BX} h={CH} cx={bcx} rowsN={rowsN} />
          {/* pair link and management heartbeat */}
          {(
            [
              ["Pair link · ha0 (WireGuard)", lineY.link, link, status.peer.seen_link, false],
              ["Management heartbeat", lineY.mgmt, mgmt, status.peer.seen_mgmt, true],
            ] as const
          ).map(([name, y, tone, ts, dashed]) => (
            <g key={name}>
              <title>{`${name}: last valid heartbeat ${ageText(ts, now)}`}</title>
              <line x1={gx0} y1={y} x2={gx1} y2={y} stroke={tok[tone].c} strokeWidth={2} strokeDasharray={dashed || tone === "err" ? "6 4" : undefined} />
              <circle cx={gx0} cy={y} r={4} fill={PANEL} stroke={tok[tone].c} strokeWidth={2} />
              <circle cx={gx1} cy={y} r={4} fill={PANEL} stroke={tok[tone].c} strokeWidth={2} />
              <T x={gm} y={y - 18} anchor="middle" fill={tok[tone].c} size={12} weight={600}>
                {name}
              </T>
              <T x={gm} y={y + 20} anchor="middle" fill={MUTE} size={12}>
                {`heard ${ageText(ts, now)} · ${word[tone]}`}
              </T>
            </g>
          ))}
          {/* replication: active to standby */}
          <g>
            <title>{`Replication (MariaDB, MongoDB): ${replicationText(status.position, status.peer.position)}`}</title>
            <line x1={aFirst || !act ? gx0 : gx1} y1={lineY.repl} x2={aFirst || !act ? gx1 : gx0} y2={lineY.repl} stroke={VIOLET} strokeWidth={2} strokeDasharray="6 4" />
            {act && (
              <polygon
                points={aFirst ? `${gx1 - 2},${lineY.repl} ${gx1 - 12},${lineY.repl - 5} ${gx1 - 12},${lineY.repl + 5}` : `${gx0 + 2},${lineY.repl} ${gx0 + 12},${lineY.repl - 5} ${gx0 + 12},${lineY.repl + 5}`}
                fill={VIOLET}
              />
            )}
            <T x={gm} y={lineY.repl - 18} anchor="middle" fill={VIOLET} size={12} weight={600}>
              {act ? `Replication · ${act.id} to ${act === a ? b.id : a.id}` : "Replication · no active node"}
            </T>
            {replicationText(status.position, status.peer.position)
              .split(" · ")
              .slice(0, 3)
              .map((t, i) => (
                <T key={t} x={gm} y={lineY.repl + 20 + i * 15} anchor="middle" fill={MUTE} size={12}>
                  {t}
                </T>
              ))}
          </g>
          {/* who announces the service addresses */}
          <g>
            {m.notices.map((nt, i) => (
              <g key={nt.text}>
                <rect x={M} y={noteY + i * NOTE} width={W - 2 * M} height={24} rx={12} fill={tok[nt.tone].s} stroke={tok[nt.tone].c} />
                <T x={W / 2} y={noteY + i * NOTE + 16} anchor="middle" fill={tok[nt.tone].c} size={12} weight={600}>
                  {nt.text}
                </T>
              </g>
            ))}
            <rect x={M} y={noteY + m.notices.length * NOTE} width={W - 2 * M} height={24} rx={12} fill={holdsTone.s} stroke={holdsTone.c} strokeDasharray={m.holderTone === "err" ? "4 3" : undefined} />
            <T x={W / 2} y={noteY + m.notices.length * NOTE + 16} anchor="middle" fill={holdsTone.c} size={12.5} weight={600}>
              {`Service addresses: ${m.holderWords}`}
            </T>
          </g>
        </svg>
      </div>
      <figcaption className="mt-2 flex flex-wrap gap-x-5 gap-y-1 text-[12px] text-fg-muted">
        <LegendItem color={BLUE} text="OSPF transit, bold to the node that announces" />
        <LegendItem color="var(--color-ok)" text="heartbeat healthy (3 s)" />
        <LegendItem color="var(--color-warn)" text="late (over 3 s)" />
        <LegendItem color="var(--color-err)" text="down or not attached (dashed)" dashed />
        <LegendItem color={VIOLET} text="replication, active to standby" dashed />
      </figcaption>
    </figure>
  );
}

function LegendItem({ color, text, dashed }: { color: string; text: string; dashed?: boolean }) {
  return (
    <span className="inline-flex items-center gap-1.5">
      <svg width="22" height="6" aria-hidden>
        <line x1="0" y1="3" x2="22" y2="3" stroke={color} strokeWidth="2.5" strokeDasharray={dashed ? "5 3" : undefined} />
      </svg>
      {text}
    </span>
  );
}


/**
 * SingleNodeDiagram is the same picture for a node that is not (or no longer)
 * paired: the upstream router, this node with its role, and an empty dashed
 * slot where the standby would join.
 */
export function SingleNodeDiagram({ node = "a", upstream }: { node?: string; upstream?: string }) {
  const H = 250;
  const cx = M + CW / 2;
  const ex = W - M - CW;
  return (
    <figure className="w-full">
      <div className="overflow-x-auto">
        <svg viewBox={`0 0 ${W} ${H}`} className="block h-auto w-full min-w-[680px]" role="img" aria-label="A single node, not paired: no standby, no failover.">
          <title>A single node, not paired: no standby, no failover.</title>
          <rect x={W / 2 - 110} y={14} width={220} height={52} rx={5} fill={PG} stroke={LINE} />
          <RouterIcon cx={W / 2 - 84} cy={40} />
          <T x={W / 2 - 64} y={45} weight={700} size={14}>
            {upstream ? "Upstream router · OSPF" : "Router"}
          </T>
          <line x1={W / 2} y1={66} x2={W / 2} y2={BUS - 40} stroke={BLUE} strokeWidth={2.5} />
          <line x1={M} y1={BUS - 40} x2={W - M} y2={BUS - 40} stroke={BLUE} strokeWidth={5} strokeLinecap="round" />
          <line x1={cx} y1={BUS - 40} x2={cx} y2={BUS + 4} stroke={BLUE} strokeWidth={3} />
          <circle cx={cx} cy={BUS - 40} r={4.5} fill={PANEL} stroke={BLUE} strokeWidth={2} />
          <rect x={AX} y={BUS + 4} width={CW} height={100} rx={4} fill={PG} stroke={BLUE} strokeWidth={2} />
          <VmIcon x={AX + 12} y={BUS + 16} />
          <T x={AX + 36} y={BUS + 26} weight={700} size={14}>
            Node {node}
            <tspan dx={8} fill={MUTE} fontWeight={400} fontSize={12}>
              this node
            </tspan>
          </T>
          <T x={AX + 14} y={BUS + 56} fill={MUTE} size={12}>
            Serves the core on its own
          </T>
          <T x={AX + 14} y={BUS + 76} fill={MUTE} size={12}>
            No failover: if it stops, the core stops
          </T>
          <rect x={ex} y={BUS + 4} width={CW} height={100} rx={4} fill="none" stroke={LINE} strokeDasharray="6 4" />
          <T x={ex + CW / 2} y={BUS + 50} anchor="middle" fill={MUTE} size={13} weight={600}>
            No standby
          </T>
          <T x={ex + CW / 2} y={BUS + 70} anchor="middle" fill={MUTE} size={12}>
            Pair or join to add one
          </T>
          <line x1={AX + CW} y1={BUS + 54} x2={ex} y2={BUS + 54} stroke={LINE} strokeWidth={2} strokeDasharray="6 4" />
          <T x={W / 2} y={BUS + 40} anchor="middle" fill={MUTE} size={12}>
            no pair link
          </T>
        </svg>
      </div>
    </figure>
  );
}
