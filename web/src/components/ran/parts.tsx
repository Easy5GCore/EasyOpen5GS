// Radio access building blocks shared by the Radio access, Subscribers and
// Data networks pages: the live RAN query, the RAT badge, a UE's live state.
import { useQuery } from "@tanstack/react-query";
import { api, unwrap } from "@/lib/api";
import { useCan } from "@/lib/auth";
import { RAT, ratOf, ratTip, sinceTip, ueIPs, ueState, wifiSourceTip, type RANUE } from "@/lib/ran";
import { fmtRelative } from "@/lib/utils";
import { Badge, Dot, Tip } from "@/components/ui";
import { cn } from "@/lib/utils";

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
export function RatBadge({ rat, epdg }: { rat: string; epdg?: string | null }) {
  const r = RAT[ratOf(rat)];
  return (
    <Tip content={ratTip(rat, epdg)}>
      <Badge tone={r.tone} className="cursor-default">
        {r.label}
      </Badge>
    </Tip>
  );
}

/** LiveState is a UE's state: dot, RAT badge, state, since. One line per
 * context; compact (the Subscribers table) stacks a 4G and a 5G context. */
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
    <span className={compact ? "inline-flex flex-col items-start gap-1.5" : "inline-flex flex-wrap items-center gap-x-2 gap-y-1"}>
      {ues.map((u) => {
        const st = ueState(u);
        const core = RAT[ratOf(u.rat)].core;
        return (
          <Tip
            key={u.rat}
            content={
              <span>
                {st.tip}
                {u.rat === "wifi" ? ` ${wifiSourceTip(u.wifi_source)}` : ""}
                {u.since ? ` Since ${new Date(u.since).toLocaleString()}: ${sinceTip(u.since_source, "ue", core)}` : ""}
              </span>
            }
          >
            <span className={`inline-flex cursor-default items-center text-[12.5px] ${compact ? "gap-2" : "gap-1.5"}`}>
              <Dot tone={st.tone === "info" ? "ok" : st.tone} pulse={st.tone === "ok"} />
              <RatBadge rat={u.rat} epdg={u.epdg} />
              <span className={st.tone === "warn" ? "text-warn" : "text-fg"}>{compact ? st.word.split(" · ")[0] : st.word}</span>
              {u.since && <span className={compact ? "ml-0.5 text-[12px] text-fg-subtle" : "text-fg-subtle"}>{fmtRelative(u.since)}</span>}
              {u.rat === "wifi" && <WifiAddress u={u} />}
            </span>
          </Tip>
        );
      })}
    </span>
  );
}

/** WifiAddress is a Wi-Fi Calling UE's IMS address (the address its
 * REGISTER is sent from), shown after its state. */
function WifiAddress({ u }: { u: RANUE }) {
  const ims = ueIPs(u).find((x) => x.dnn.toLowerCase() === "ims") ?? ueIPs(u)[0];
  if (!ims) return null;
  return (
    <Tip content={`The phone's address on the ${ims.dnn} data network, held by the SMF; its SIP signalling reaches EasyIMS from it.`}>
      <span className="mono text-[12px] text-fg-muted">{ims.ip}</span>
    </Tip>
  );
}

/** The kinds of identifier a radio shows as a tag, each with its own colour
 * (theme tokens only) so the same field reads the same on every row. */
export type TagKind = "id" | "pci" | "plmn" | "tac" | "streams" | "core" | "slice" | "addr";
const TAG_TONE: Record<TagKind, string> = {
  id: "bg-accent-soft text-accent ring-accent/25",
  pci: "bg-warn-soft text-warn ring-warn/25",
  plmn: "bg-pink-soft text-pink ring-pink/25",
  tac: "bg-ok-soft text-ok ring-ok/25",
  streams: "bg-neutral-soft text-fg-muted ring-line-strong",
  core: "bg-violet-soft text-violet ring-violet/25",
  slice: "bg-info-soft text-info ring-info/25",
  addr: "bg-surface-3 text-fg ring-line-strong",
};

/** Tag is one identifier as a coloured bubble: a small label and the value.
 * The tooltip names the field. */
export function Tag({
  kind,
  label,
  value,
  tip,
  className,
  labelClassName,
}: {
  kind: TagKind;
  label?: string;
  value: React.ReactNode;
  tip: React.ReactNode;
  className?: string;
  /** labelClassName styles the small label, e.g. to hide it where a column header already names the field. */
  labelClassName?: string;
}) {
  return (
    <Tip content={tip}>
      <span
        className={cn(
          "inline-flex cursor-default items-center gap-1.5 rounded-full px-2 py-0.5 text-[11.5px] leading-4 font-medium whitespace-nowrap ring-1 ring-inset",
          TAG_TONE[kind],
          className,
        )}
      >
        {label && <span className={cn("text-[10px] font-semibold tracking-wide uppercase opacity-70", labelClassName)}>{label}</span>}
        <span className="mono">{value}</span>
      </span>
    </Tip>
  );
}
