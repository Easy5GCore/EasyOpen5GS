// Unlink EasyIMS from the core side (DELETE /link). Detach keeps every IMS
// setting in force, now managed by hand; Remove turns the IMS settings off
// through a reviewed, disruptive plan. Either way the link token is revoked.
import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { Eye, Unlink } from "lucide-react";
import { api, unwrap, type Schemas } from "@/lib/api";
import { cn } from "@/lib/utils";
import { Button, Callout, Dialog, ErrorBox } from "@/components/ui";
import { DeployStep } from "@/components/core/CoreDeploy";
import { PlanSummary } from "./parts";

type Mode = "detach" | "remove";

const modes: { value: Mode; title: string; core: string; ims: string }[] = [
  {
    value: "detach",
    title: "Detach (keep the settings)",
    core: "The IMS settings, the ims and xcap data networks, BGP to EasyIMS, DNS and the firewall stay exactly as they are; voice keeps working. They become ordinary settings you edit on the Settings tab. Nothing restarts.",
    ims: "EasyIMS stops managing this core. Its Rx, N5, BGP and DNS settings stay as derived, now as manual settings.",
  },
  {
    value: "remove",
    title: "Remove (turn the IMS settings off)",
    core: "A plan turns the IMS settings off: the P-CSCF list, the Rx peer and BGP neighbor, the IMS DNS delegation, the NAT exemption, SMS over IMS, AAA peers and metrics sharing go. The SMF restarts (disruptive: every data session drops). You review the plan first.",
    ims: "EasyIMS offers to remove its own half (BGP neighbor, pool routes, Rx/N5) with its own review.",
  },
];

export function UnlinkDialog({
  open,
  onOpenChange,
  peer,
}: {
  open: boolean;
  onOpenChange: (v: boolean) => void;
  peer?: string;
}) {
  const qc = useQueryClient();
  const [mode, setMode] = useState<Mode>("detach");
  const [plan, setPlan] = useState<Schemas["LinkPlan"] | null>(null);
  const [ack, setAck] = useState(false);
  const [jobId, setJobId] = useState<number | undefined>();

  const call = useMutation({
    mutationFn: (q: {
      mode: Mode;
      acknowledge_impact?: "disruptive";
      expect?: string;
    }) => unwrap(api.DELETE("/link", { params: { query: q } })),
    onSuccess: (r, q) => {
      void qc.invalidateQueries({ queryKey: ["link"] });
      void qc.invalidateQueries({ queryKey: ["core-ims"] });
      void qc.invalidateQueries({ queryKey: ["core-site"] });
      if (q.mode === "detach") {
        toast.success(
          "Detached: the IMS settings stay in force and are yours to edit",
        );
        close(false);
      } else if (!q.acknowledge_impact) {
        setPlan(r.plan ?? null);
      } else {
        toast.success(
          "Removing the IMS settings: the link ends when the job finishes",
        );
        setJobId(r.job_id ?? undefined);
      }
    },
  });

  const close = (v: boolean) => {
    if (!v) {
      setPlan(null);
      setAck(false);
      setJobId(undefined);
      setMode("detach");
      call.reset();
    }
    onOpenChange(v);
  };

  return (
    <Dialog
      open={open}
      onOpenChange={close}
      wide
      title={`Unlink EasyIMS${peer ? ` (${peer})` : ""}`}
      description="Unlinking ends EasyIMS's control of this core: its link token stops working (at once with Detach, when the removal job finishes with Remove; EasyIMS then gets link.token_revoked and offers the same choice for its own half). History keeps the record."
      footer={
        jobId ? (
          <Button variant="primary" onClick={() => close(false)}>
            Close
          </Button>
        ) : (
          <>
            <Button variant="ghost" onClick={() => close(false)}>
              Cancel
            </Button>
            {mode === "detach" && (
              <Button
                variant="danger"
                onClick={() => call.mutate({ mode: "detach" })}
                loading={call.isPending}
              >
                <Unlink className="size-3.5" /> Detach
              </Button>
            )}
            {mode === "remove" && !plan && (
              <Button
                variant="primary"
                onClick={() => call.mutate({ mode: "remove" })}
                loading={call.isPending}
              >
                <Eye className="size-3.5" /> Review the removal
              </Button>
            )}
            {mode === "remove" && plan && (
              <Button
                variant="danger"
                disabled={!ack}
                loading={call.isPending}
                onClick={() =>
                  call.mutate({
                    mode: "remove",
                    acknowledge_impact: "disruptive",
                    expect: plan.expect,
                  })
                }
              >
                <Unlink className="size-3.5" /> Remove and unlink
              </Button>
            )}
          </>
        )
      }
    >
      {jobId ? (
        <DeployStep jobId={jobId} onBack={() => setJobId(undefined)} />
      ) : (
        <div className="space-y-4">
          <div className="grid gap-2 md:grid-cols-2" role="radiogroup">
            {modes.map((m) => (
              <label
                key={m.value}
                className={cn(
                  "flex cursor-pointer flex-col gap-1 rounded-md border px-3 py-2.5",
                  mode === m.value
                    ? "border-accent bg-accent-soft/40"
                    : "border-line hover:bg-surface-2",
                )}
              >
                <span className="flex items-center gap-2 text-[13px] font-medium">
                  <input
                    type="radio"
                    name="unlink-mode"
                    checked={mode === m.value}
                    onChange={() => {
                      setMode(m.value);
                      setPlan(null);
                      setAck(false);
                    }}
                  />
                  {m.title}
                </span>
                <span className="text-[12.5px]">
                  <span className="label-caps mr-1">This core</span>
                  {m.core}
                </span>
                <span className="text-[12.5px] text-fg-muted">
                  <span className="label-caps mr-1">EasyIMS</span>
                  {m.ims}
                </span>
              </label>
            ))}
          </div>
          {mode === "detach" && (
            <Callout tone="info" title="Detach is the safe default">
              Phones keep their voice service. To pair again later, make a new
              pairing link: EasyIMS's settings then come back as a plan for you
              to review.
            </Callout>
          )}
          {mode === "remove" && plan && (
            <>
              <Callout tone="warn" title="Review the removal">
                The plan below is what the core deploys. The link token is
                revoked when the job finishes.
              </Callout>
              <PlanSummary plan={plan} />
              <label className="flex items-start gap-2 text-[13px]">
                <input
                  type="checkbox"
                  className="mt-0.5"
                  checked={ack}
                  onChange={(e) => setAck(e.target.checked)}
                />
                <span>
                  I understand that the SMF restarts and every data session on
                  this core drops; VoLTE and VoNR stop.
                </span>
              </label>
            </>
          )}
          <ErrorBox error={call.error} />
        </div>
      )}
    </Dialog>
  );
}
