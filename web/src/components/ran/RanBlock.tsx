// The radio block: header buttons (Block 4G, Block 5G, Block all), the
// confirm dialog that says what it takes down, and the banner on Radio
// access. The core cannot switch a radio's RF off; blocking cuts the radios'
// S1AP (4G) / NGAP (5G) link to the MME / AMF and holds it down, and radios
// take their cells out of service when that link is lost. State and rules
// live in the agent (internal/ranblock), so the block survives restarts,
// deployments, network applies, upgrades and reboots.
import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { ShieldAlert } from "lucide-react";
import { api, errorMessage, unwrap } from "@/lib/api";
import { useLiveQuery } from "@/lib/live";
import { useCan } from "@/lib/auth";
import { has4G, has5G } from "@/lib/core";
import { BLOCK, blockActions, blockImpact, blockWho, blockedRats, isBlocked, type BlockAction, type BlockRat } from "@/lib/ranblock";
import { Badge, Button, Confirm, Tip } from "@/components/ui";
import { useRAN } from "@/components/ran/parts";

/** useRanBlock reads GET /core/ran/block every 5 s and gives the setter. */
export function useRanBlock() {
  const can = useCan();
  const qc = useQueryClient();
  const q = useLiveQuery({
    topic: "status:ran-block", queryKey: ["core-ran-block"],
    queryFn: () => unwrap(api.GET("/core/ran/block")),
    enabled: can("config.read"),
  });
  const site = useQuery({ queryKey: ["core-site"], queryFn: () => unwrap(api.GET("/core/site")), enabled: can("config.read") });
  const ct = site.data?.applied?.core_type ?? "both";
  const rats: BlockRat[] = [...(has4G(ct) ? (["4g"] as const) : []), ...(has5G(ct) ? (["5g"] as const) : [])];
  const set = useMutation({
    mutationFn: (v: { rats: BlockRat[]; to: boolean }) => {
      const body: { "4g"?: boolean; "5g"?: boolean } = {};
      for (const r of v.rats) body[r] = v.to;
      return unwrap(api.PUT("/core/ran/block", { body }));
    },
    onSuccess: (st, v) => {
      qc.setQueryData(["core-ran-block"], st);
      void qc.invalidateQueries({ queryKey: ["core-ran"] });
      const names = v.rats.map((r) => BLOCK[r].label).join(" and ");
      toast.success(v.to ? `${names} blocked: the radios' link to the core is cut` : `${names} unblocked: the radios will set the link up again`);
    },
    onError: (e) => {
      toast.error(errorMessage(e));
      void qc.invalidateQueries({ queryKey: ["core-ran-block"] });
    },
  });
  return { block: q.data, rats, set, can: can("services.control") };
}

/** BlockedBadges are the red "4G blocked" badges (shown to everyone who can
 * read the core). */
export function BlockedBadges() {
  const { block } = useRanBlock();
  return (
    <>
      {blockedRats(block).map((r) => (
        <Tip
          key={r}
          side="bottom"
          content={`${BLOCK[r].label} is blocked ${blockWho(block?.[r])}: inbound ${BLOCK[r].link} (${BLOCK[r].port}) to the ${BLOCK[r].nf} is dropped, so the ${BLOCK[r].label} radios have no link to the core and stay out of service. ${block?.[r].in_force ? "The rule is loaded." : "The rule is not loaded right now; the agent is re-applying it."}`}
        >
          <Badge tone="err" className="cursor-default">
            {BLOCK[r].label} blocked
          </Badge>
        </Tip>
      ))}
    </>
  );
}

/** RanBlockControls are the three header buttons with their confirm dialog. */
export function RanBlockControls() {
  const { block, rats, set, can } = useRanBlock();
  const [pending, setPending] = useState<BlockAction | undefined>();
  const ran = useRAN(!!pending);
  if (!can || rats.length === 0 || !block) return null;
  const acts = blockActions(block, rats);
  const imp = blockImpact(ran.data, pending?.rats ?? []);
  const names = (pending?.rats ?? []).map((r) => BLOCK[r].label).join(" and ");
  return (
    <>
      <div className="hidden items-center gap-1.5 lg:flex" role="group" aria-label="Radio block">
        {acts.map((a) => (
          <Tip key={a.id} side="bottom" content={a.tip}>
            <Button size="sm" variant={a.to ? "secondary" : "danger"} onClick={() => setPending(a)} data-testid={`ranblock-${a.id}`}>
              {!a.to && <ShieldAlert className="size-3.5" aria-hidden />}
              {a.label}
            </Button>
          </Tip>
        ))}
      </div>
      <Confirm
        open={!!pending}
        onOpenChange={(v) => !v && setPending(undefined)}
        title={pending?.to ? `Block ${names}?` : `Unblock ${names}?`}
        danger={pending?.to}
        confirmLabel={pending?.to ? `Block ${names}` : `Unblock ${names}`}
        loading={set.isPending}
        onConfirm={() => {
          if (!pending) return;
          set.mutate({ rats: pending.rats, to: pending.to }, { onSettled: () => setPending(undefined) });
        }}
      >
        {pending?.to ? (
          <div className="space-y-2.5">
            <p>
              The core cannot switch a radio off. This cuts the radios' link to it: inbound {pending.rats.map((r) => `${BLOCK[r].link} (${BLOCK[r].port}) to the ${BLOCK[r].nf}`).join(" and ")} is
              dropped and held down, and the {pending.rats.map((r) => BLOCK[r].nf).join(" and ")} restarts once so the links close at once. Radios take their cells out of service when
              the link is lost and stay out until you unblock.
            </p>
            <p className="font-medium">
              {imp.known
                ? `${imp.phones} ${imp.phones === 1 ? "phone" : "phones"} attached on ${names} now will lose service.`
                : ran.isLoading
                  ? "Counting the phones attached now…"
                  : "Phones attached on this RAT will lose service (their number is hidden: you lack subscribers.read)."}
            </p>
            {imp.radios.length > 0 ? (
              <ul className="space-y-0.5 text-[13px]">
                {imp.radios.map((r) => (
                  <li key={`${r.name}/${r.address}`}>
                    <span className="font-medium">{r.name}</span> <span className="mono text-fg-muted">{r.address}</span>
                    {imp.known && <span className="text-fg-muted"> · {r.phones} {r.phones === 1 ? "phone" : "phones"}</span>} loses its link
                  </li>
                ))}
              </ul>
            ) : (
              !ran.isLoading && <p className="text-fg-muted">No radio is connected on {names} now.</p>
            )}
            <p className="text-fg-muted">The block survives restarts, deployments and reboots until someone unblocks it.</p>
          </div>
        ) : (
          <p>
            This removes the drop rule for {names}. The radios set up their link to the core again on their own retry timers (seconds to a minute or two), then the cells come back and
            phones re-attach. Nothing restarts.
          </p>
        )}
      </Confirm>
    </>
  );
}

/** RanBlockBanner is the Radio access page's block notice. */
export function RanBlockBanner() {
  const { block, set, can } = useRanBlock();
  const on = blockedRats(block);
  if (!block || on.length === 0) return null;
  return (
    <div className="mb-4 flex flex-wrap items-center gap-3 rounded-lg border border-err/40 bg-err-soft px-4 py-3 text-sm" role="alert">
      <ShieldAlert className="size-4 shrink-0 text-err" aria-hidden />
      <div className="min-w-0 flex-1">
        <p className="font-medium text-err">{on.map((r) => BLOCK[r].label).join(" and ")} blocked: the radios have no link to the core</p>
        <ul className="mt-0.5 text-[12.5px] text-fg-muted">
          {on.map((r) => (
            <li key={r}>
              {BLOCK[r].label}: inbound {BLOCK[r].link} ({BLOCK[r].port}) to the {BLOCK[r].nf} is dropped {blockWho(block[r])}
              {isBlocked(block, r) && !block[r].in_force && " · the rule is not loaded right now, the agent is re-applying it"}.
            </li>
          ))}
        </ul>
      </div>
      {can && (
        <Tip content="Remove the drop rules. The radios set up their link again on their own retry timers.">
          <Button variant="danger" size="sm" loading={set.isPending} onClick={() => set.mutate({ rats: on, to: false })}>
            Unblock {on.length > 1 ? "all" : BLOCK[on[0]].label}
          </Button>
        </Tip>
      )}
    </div>
  );
}
