// After a subscriber's data networks (APN/DNN) change: offer to restart the
// MME and AMF (POST /core/restart-mobility). They cache subscriber profiles,
// so the change reaches an attached phone only after that restart.
import { useState } from "react";
import { Link } from "@tanstack/react-router";
import { useMutation } from "@tanstack/react-query";
import { toast } from "sonner";
import { ListChecks, RotateCw, X } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { useCan } from "@/lib/auth";
import { Button, Callout, Confirm, ErrorBox } from "@/components/ui";

export function RestartMobility({
  reason,
  onDismiss,
  className,
  title,
  intro,
  after,
}: {
  /** Heading before the restart (default: about data networks). */
  title?: string;
  /** Why a restart is needed (default: the cached subscriber profile). */
  intro?: React.ReactNode;
  /** What happens to phones after the restart (default: new data networks). */
  after?: string;
  /** Why, shown on the job ("data networks of 001010000000001 changed"). */
  reason: string;
  onDismiss?: () => void;
  className?: string;
}) {
  const can = useCan();
  const [ask, setAsk] = useState(false);
  const [job, setJob] = useState<number>();
  const run = useMutation({
    mutationFn: () => unwrap(api.POST("/core/restart-mobility", { body: { reason } })),
    onSuccess: (r) => {
      setAsk(false);
      setJob(r.job_id);
      toast.success("Restarting the MME and AMF");
    },
  });
  return (
    <Callout tone={job ? "info" : "warn"} title={job ? "The MME and AMF are restarting" : (title ?? "Phones attached now keep the old data networks")} className={className}>
      {job ? (
        <p>
          Phones attached now are detached for a few seconds and attach again by themselves{after ?? ", with the new data networks"}.{" "}
          <Link to="/jobs/$id" params={{ id: String(job) }} className="text-accent hover:underline">
            Follow the job
          </Link>
          .
        </p>
      ) : (
        <>
          {intro ? <p>{intro}</p> : <p>
            The MME (4G) and the AMF (5G) keep a copy of each attached subscriber's profile, including its APNs/DNNs, and read it again only when the
            phone registers from scratch. Turning airplane mode on and off is not enough: the phone comes back with its old context. Restart the MME
            and AMF so every phone attaches again with the profile now stored.
          </p>}
          <div className="mt-2 flex flex-wrap items-center gap-2">
            {can("config.write") ? (
              <Button size="sm" variant="primary" onClick={() => setAsk(true)}>
                <RotateCw className="size-3.5" /> Restart MME and AMF now
              </Button>
            ) : (
              <span className="text-[12px] text-fg-muted">Restarting them needs the config.write permission: ask an administrator.</span>
            )}
            {onDismiss && (
              <Button size="sm" variant="ghost" onClick={onDismiss}>
                <X className="size-3.5" /> Later
              </Button>
            )}
            <Link to="/jobs" className="ml-auto inline-flex items-center gap-1 text-[12px] text-accent hover:underline">
              <ListChecks className="size-3.5" /> Jobs
            </Link>
          </div>
        </>
      )}
      <Confirm
        open={ask}
        onOpenChange={setAsk}
        title="Restart the MME and AMF?"
        confirmLabel="Restart now"
        loading={run.isPending}
        onConfirm={() => run.mutate()}
      >
        <p>
          Every attached phone, 4G and 5G, loses its connection for a few seconds and attaches again by itself. Calls and data sessions in progress
          drop. The radios lose their S1/NG links too and reconnect by themselves within seconds.
        </p>
        <p className="mt-2 text-fg-muted">Runs as a job (open5gs-mmed, open5gs-amfd), recorded in the audit log with the reason: {reason}.</p>
        <ErrorBox error={run.error} className="mt-3" />
      </Confirm>
    </Callout>
  );
}
