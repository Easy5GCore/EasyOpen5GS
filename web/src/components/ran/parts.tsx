// Radio access building blocks shared by the Radio access, Subscribers and
// Data networks pages: the live RAN query, the RAT badge, a UE's live state.
import { useQuery } from "@tanstack/react-query";
import { api, unwrap } from "@/lib/api";
import { useCan } from "@/lib/auth";
import { RAT, ratOf, sinceTip, ueState, type RANUE } from "@/lib/ran";
import { fmtRelative } from "@/lib/utils";
import { Badge, Dot, Tip } from "@/components/ui";

/** useRAN reads GET /core/ran (radios, UEs, sessions per DNN), every 5 s. */
export function useRAN(enabled = true) {
  const can = useCan();
  return useQuery({
    queryKey: ["core-ran"],
    queryFn: () => unwrap(api.GET("/core/ran")),
    enabled: enabled && can("config.read"),
    refetchInterval: 5000,
  });
}

/** RatBadge is the one 4G/5G badge (same words and tones everywhere). */
export function RatBadge({ rat }: { rat: string }) {
  const r = RAT[ratOf(rat)];
  return (
    <Tip content={r.tip}>
      <Badge tone={r.tone} className="cursor-default">
        {r.label}
      </Badge>
    </Tip>
  );
}

/** LiveState is a UE's state in one line: dot, RAT badge, state, since. */
export function LiveState({ ues, compact }: { ues: RANUE[] | undefined; compact?: boolean }) {
  if (!ues || ues.length === 0) {
    return (
      <Tip content="Neither the MME nor the AMF holds a context for this IMSI now: the phone is off, out of coverage, or detached.">
        <span className="inline-flex cursor-default items-center gap-1.5 text-[12.5px] text-fg-subtle">
          <Dot /> not attached
        </span>
      </Tip>
    );
  }
  return (
    <span className="inline-flex flex-wrap items-center gap-x-2 gap-y-1">
      {ues.map((u) => {
        const st = ueState(u);
        const core = RAT[ratOf(u.rat)].core;
        return (
          <Tip
            key={u.rat}
            content={
              <span>
                {st.tip}
                {u.since ? ` Since ${new Date(u.since).toLocaleString()}: ${sinceTip(u.since_source, "ue", core)}` : ""}
              </span>
            }
          >
            <span className="inline-flex cursor-default items-center gap-1.5 text-[12.5px]">
              <Dot tone={st.tone === "info" ? "ok" : st.tone} pulse={st.tone === "ok"} />
              <RatBadge rat={u.rat} />
              <span className={st.tone === "warn" ? "text-warn" : "text-fg"}>{compact ? st.word.split(" · ")[0] : st.word}</span>
              {u.since && <span className="text-fg-subtle">{fmtRelative(u.since)}</span>}
            </span>
          </Tip>
        );
      })}
    </span>
  );
}
