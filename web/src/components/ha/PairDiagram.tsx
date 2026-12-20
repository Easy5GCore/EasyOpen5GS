import { ArrowLeft, ArrowRight, Router } from "lucide-react";
import { roleView, type HAStatusLike, type Tone } from "@/lib/ha";
import { holderTone, pairPicture } from "@/lib/hapage";
import { Badge } from "@/components/ui";
import { cn } from "@/lib/utils";

const toneText: Record<Tone, string> = { ok: "text-ok", warn: "text-warn", err: "text-err", info: "text-info", neutral: "text-fg-subtle" };
const toneBorder: Record<Tone, string> = { ok: "border-ok", warn: "border-warn", err: "border-err", info: "border-info", neutral: "border-line" };

function NodeBox({ id, role, self, attached, cost, holds }: { id: string; role: string; self: boolean; attached: boolean; cost?: number; holds: boolean }) {
  const v = roleView(role);
  return (
    <div className={cn("min-w-0 rounded-lg border-2 bg-surface px-2.5 py-2 text-center", holds ? toneBorder.ok : "border-line")}>
      <div className="text-[13px] font-semibold">Node {id}</div>
      <div className="text-[11px] text-fg-muted">{self ? "this node" : "the peer"}</div>
      <div className="mt-1">
        <Badge tone={v.tone}>{v.word}</Badge>
      </div>
      <div className={cn("mt-1 text-[11px]", attached ? "text-fg-muted" : "text-err")}>{attached ? "attached" : "not attached"}</div>
      {holds && cost ? <div className="mono text-[11px] text-fg-muted">cost {cost}</div> : null}
    </div>
  );
}

/**
 * PairDiagram draws the pair: the upstream router on top, the two nodes below
 * (node a left, node b right, whichever is active), and between them the
 * service addresses with an arrow to the node that announces them. The lines
 * to the router are solid when the node is attached, dashed red when not.
 * Plain HTML (no fixed-size SVG text), so it reads at 390 px too.
 */
export function PairDiagram({ status }: { status: HAStatusLike }) {
  const p = pairPicture(status);
  const a = status.node === "b" ? { ...p.peer, self: false } : { ...p.self, self: true, routed: true };
  const b = status.node === "b" ? { ...p.self, self: true, routed: true } : { ...p.peer, self: false };
  const holdsA = (p.holder === "self" && status.node !== "b") || (p.holder === "peer" && status.node === "b") || p.holder === "both";
  const holdsB = (p.holder === "self" && status.node === "b") || (p.holder === "peer" && status.node !== "b") || p.holder === "both";
  const tone = holderTone(p.holder, status.maintenance);
  const line = (ok: boolean) => (ok ? "var(--color-ok)" : "var(--color-err)");
  let holderWords = "";
  switch (p.holder) {
    case "none":
      holderWords = "announced by no node";
      break;
    case "both":
      holderWords = "announced by both nodes";
      break;
    case "foreign":
      holderWords = `also announced outside the pair: ${p.foreign.join(", ")}`;
      break;
    default:
      holderWords = `announced by node ${holdsA ? "a" : "b"}`;
  }
  return (
    <figure className="mx-auto w-full max-w-2xl" aria-label="The pair: upstream router, the two nodes and the service addresses">
      <div className="flex justify-center">
        <div className="flex items-center gap-2 rounded-lg border border-line bg-surface-2 px-3 py-1.5 text-[12px]">
          <Router className="size-4 text-accent" />
          <span>
            Upstream router <span className="mono">{p.upstream}</span>
            {p.dr && p.dr !== p.upstream && <span className="text-warn"> · DR {p.dr}</span>}
          </span>
        </div>
      </div>
      <svg className="block h-8 w-full" viewBox="0 0 100 32" preserveAspectRatio="none" aria-hidden>
        <line x1="50" y1="0" x2="17" y2="32" stroke={line(a.attached)} strokeWidth="1.5" vectorEffect="non-scaling-stroke" strokeDasharray={a.attached ? undefined : "4 3"} />
        <line x1="50" y1="0" x2="83" y2="32" stroke={line(b.attached)} strokeWidth="1.5" vectorEffect="non-scaling-stroke" strokeDasharray={b.attached ? undefined : "4 3"} />
      </svg>
      <div className="grid grid-cols-[minmax(0,1fr)_minmax(0,1.15fr)_minmax(0,1fr)] items-center gap-1.5 sm:gap-3">
        <NodeBox id="a" role={a.role} self={a.self} attached={a.attached} cost={a.cost} holds={holdsA} />
        <div className="flex min-w-0 flex-col items-center gap-1">
          <div className={cn("flex items-center gap-1", toneText[tone])}>
            {holdsA && <ArrowLeft className="size-4 shrink-0" aria-label="to node a" />}
            <div className={cn("min-w-0 rounded-md border px-1.5 py-1 text-center", toneBorder[tone])}>
              <div className="text-[10px] font-medium text-fg-muted uppercase">Service addresses</div>
              {p.addresses.length === 0 ? (
                <div className="text-[11px] text-fg-muted">{p.known ? "none read" : "unknown"}</div>
              ) : (
                p.addresses.slice(0, 4).map((x) => (
                  <div key={x} className="mono truncate text-[11px] text-fg">
                    {x}
                  </div>
                ))
              )}
              {p.addresses.length > 4 && <div className="text-[10px] text-fg-muted">+{p.addresses.length - 4} more</div>}
            </div>
            {holdsB && <ArrowRight className="size-4 shrink-0" aria-label="to node b" />}
          </div>
          <div className={cn("text-center text-[11px]", toneText[tone])}>{p.known ? holderWords : "no fresh OSPF reading"}</div>
        </div>
        <NodeBox id="b" role={b.role} self={b.self} attached={b.attached} cost={b.cost} holds={holdsB} />
      </div>
    </figure>
  );
}
