// Pieces the iperf3 page and the Run test card share.
import { Badge } from "@/components/ui";
import { Sparkline } from "@/components/overview/parts";
import { ratBadge } from "@/lib/iperf";

export function RatBadge({ start, end }: { start?: string; end?: string }) {
  const b = ratBadge(start, end);
  return (
    <Badge tone={b.tone} title={b.changed ? "The phone changed RAT during the test" : undefined}>
      {b.label}
    </Badge>
  );
}

/** A series drawn with the overview's Sparkline, with its range on top. */
export function SeriesChart({ label, unit, points }: { label: string; unit: string; points: { t: number; v: number }[] }) {
  const max = Math.max(...points.map((p) => p.v));
  const min = Math.min(...points.map((p) => p.v));
  const from = points[0].t;
  const to = points[points.length - 1].t;
  return (
    <div className="rounded-md border border-line p-3">
      <div className="mb-1 flex items-baseline justify-between gap-3 text-xs">
        <span className="font-medium">{label}</span>
        <span className="text-fg-muted tabular-nums">
          min {min.toFixed(max >= 100 ? 0 : 1)} · max {max.toFixed(max >= 100 ? 0 : 1)} {unit}
        </span>
      </div>
      <Sparkline points={points} from={from} to={to > from ? to : from + 1} kind="rate" step={1} label={`${label}, ${unit}`} className="h-24" />
      <div className="mt-1 flex justify-between text-[11px] text-fg-subtle">
        <span>{from.toFixed(0)} s</span>
        <span>{to.toFixed(0)} s</span>
      </div>
    </div>
  );
}
