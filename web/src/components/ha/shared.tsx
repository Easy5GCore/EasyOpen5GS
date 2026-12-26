// Shared pieces of the High availability page: its queries and the step
// list of a pairing or an operation (adopt, join, dissolve...).
import { useQuery } from "@tanstack/react-query";
import { CheckCircle2, Circle, CircleX, Loader2 } from "lucide-react";
import { api, unwrap, type Schemas } from "@/lib/api";
import { useLiveQuery } from "@/lib/live";
import { progressView, stepTone, type ProgressLike } from "@/lib/hapage";
import { Badge } from "@/components/ui";
import { cn } from "@/lib/utils";

export type HASettings = Schemas["HASettingsBody"];
export type HAPairing = Schemas["HAPairingBody"];
export type HAEvent = Schemas["HAEvent"];
export type Progress = Schemas["Progress"];

/** The product's words, so EasyIMS can use the same components. */
export const PRODUCT = { name: "EasyOpen5GS", agent: "easyopen5gs-agent", what: "the core" };

/** The pair's status, live (status:ha); poll is the fallback period while the socket is down (at most 5 s). */
export function useHAStatus(poll = 2_000) {
  return useLiveQuery({ topic: "status:ha", pollMs: poll, queryKey: ["ha-status"], queryFn: () => unwrap(api.GET("/ha/status")) });
}

/** The linked EasyIMS: its BGP session to each node and its last contact (the active node answers). */
export function useHAIMS(enabled = true, poll = 5_000) {
  return useLiveQuery({ topic: "status:ha-ims", pollMs: poll, queryKey: ["ha-ims"], queryFn: () => unwrap(api.GET("/ha/ims")), enabled });
}

export function useHASettings() {
  return useQuery({ queryKey: ["ha-settings"], queryFn: () => unwrap(api.GET("/ha/settings")), refetchInterval: 10_000 });
}

export function useHAPairing(poll = 3_000) {
  return useLiveQuery({ topic: "status:ha-pairing", pollMs: poll, queryKey: ["ha-pairing"], queryFn: () => unwrap(api.GET("/ha/pairing")) });
}

export function useHAEvents(kind: "all" | "role" | "alert" | "action" = "all", days = 14) {
  return useLiveQuery({
    topic: "status:ha", mode: "invalidate", queryKey: ["ha-events", kind, days],
    queryFn: () => unwrap(api.GET("/ha/events", { params: { query: { kind, days, limit: 500 } } })),
  });
}

const icon = (state: string) => {
  switch (state) {
    case "done":
      return <CheckCircle2 className="size-4 text-ok" />;
    case "running":
      return <Loader2 className="size-4 animate-spin text-info" />;
    case "failed":
      return <CircleX className="size-4 text-err" />;
    default:
      return <Circle className="size-4 text-fg-subtle" />;
  }
};

/**
 * ProgressSteps lists a command's steps with their state, what each disrupts
 * and its notes (the same lines the CLI prints; never a secret).
 */
export function ProgressSteps({ progress, title, compact }: { progress?: ProgressLike | null; title?: string; compact?: boolean }) {
  if (!progress || progress.steps.length === 0) return null;
  const v = progressView(progress);
  return (
    <div className="min-w-0">
      <div className="mb-2 flex flex-wrap items-center gap-2 text-[13px]">
        {title && <span className="font-medium">{title}</span>}
        <Badge tone={progress.state === "failed" ? "err" : progress.state === "done" ? "ok" : progress.state === "running" ? "info" : "neutral"}>
          {progress.dry_run ? "dry run" : progress.state}
        </Badge>
        {!progress.dry_run && (
          <span className="text-fg-muted">
            {v.done} of {v.total} steps
          </span>
        )}
      </div>
      {!progress.dry_run && progress.state === "running" && (
        <div className="mb-2 h-1.5 overflow-hidden rounded-full bg-surface-2" role="progressbar" aria-valuenow={v.pct} aria-valuemin={0} aria-valuemax={100}>
          <div className="h-full bg-accent transition-all" style={{ width: `${v.pct}%` }} />
        </div>
      )}
      <ol className="space-y-1.5">
        {progress.steps.map((s, i) => (
          <li key={`${i}-${s.name}`} className={cn("flex gap-2 text-[13px]", stepTone(s.state) === "neutral" && !progress.dry_run && "text-fg-muted")}>
            <span className="mt-0.5 shrink-0">{progress.dry_run ? <span className="mono text-[11px] text-fg-subtle">{i + 1}.</span> : icon(s.state)}</span>
            <div className="min-w-0">
              <div>{s.name}</div>
              {s.disrupts && <div className="text-[12px] text-warn">Disrupts: {s.disrupts}</div>}
              {!compact &&
                (s.notes ?? []).map((n, j) => (
                  <div key={j} className="text-[12px] break-words text-fg-muted">
                    {n}
                  </div>
                ))}
            </div>
          </li>
        ))}
      </ol>
      {progress.error && <div className="mt-2 text-[13px] break-words text-err">{progress.error}</div>}
    </div>
  );
}
