// One EasyIMS link change, reviewed by the core's administrator
// (GET /link/changes/{id}). A change that waits for approval shows its
// impact, what it changes (fields, services, files, network) and its
// network risks; Approve (POST …/approve, with every risk acknowledged)
// starts the core's normal deployment job, followed here live; Reject
// (POST …/reject) drops it.
import { useState } from "react";
import { Link } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { Check, X } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { changeKinds, impactInfo } from "@/lib/link";
import { fmtRelative, fmtTime } from "@/lib/utils";
import {
  Button,
  Callout,
  Confirm,
  Dialog,
  ErrorBox,
  Spinner,
} from "@/components/ui";
import { DeployStep } from "@/components/core/CoreDeploy";
import { ChangeStatusBadge, ImpactBadge, PlanSummary } from "./parts";

export function ChangeDialog({
  id,
  onOpenChange,
  canManage,
}: {
  id: string | null;
  onOpenChange: (v: boolean) => void;
  canManage: boolean;
}) {
  const qc = useQueryClient();
  const q = useQuery({
    queryKey: ["link-change", id],
    queryFn: () =>
      unwrap(api.GET("/link/changes/{id}", { params: { path: { id: id! } } })),
    enabled: !!id,
    refetchInterval: (query) =>
      query.state.data?.status === "running" ? 3000 : false,
  });
  // The stored intent's plan with file diffs (GET /link/ims?include=diffs):
  // a pending apply plans exactly that intent, so when the expect hashes
  // match its diffs are this change's.
  const intent = useQuery({
    queryKey: ["link-intent-diffs", id],
    queryFn: () =>
      unwrap(api.GET("/link/ims", { params: { query: { include: "diffs" } } })),
    enabled:
      !!id && q.data?.status === "pending_approval" && q.data.kind === "apply",
    retry: false,
  });
  const [acked, setAcked] = useState<string[]>([]);
  const [impactOK, setImpactOK] = useState(false);
  const [rejecting, setRejecting] = useState(false);
  const [jobId, setJobId] = useState<number | undefined>();

  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ["link"] });
    void qc.invalidateQueries({ queryKey: ["link-change", id] });
  };
  const approve = useMutation({
    mutationFn: () =>
      unwrap(
        api.POST("/link/changes/{id}/approve", {
          params: { path: { id: id! } },
          body: { acknowledge_risks: acked },
        }),
      ),
    onSuccess: (r) => {
      toast.success("Approved: the core is applying EasyIMS's change");
      setJobId(r.job_id ?? undefined);
      refresh();
    },
  });
  const reject = useMutation({
    mutationFn: () =>
      unwrap(
        api.POST("/link/changes/{id}/reject", {
          params: { path: { id: id! } },
        }),
      ),
    onSuccess: () => {
      toast.success("Rejected: EasyIMS sees that on its next sync");
      setRejecting(false);
      refresh();
      close(false);
    },
  });

  const close = (v: boolean) => {
    if (!v) {
      setAcked([]);
      setImpactOK(false);
      setJobId(undefined);
      approve.reset();
      reject.reset();
    }
    onOpenChange(v);
  };

  const c = q.data;
  const plan = c?.plan;
  const risks = plan?.network?.risks ?? [];
  const pending = c?.status === "pending_approval";
  const disruptive = c?.impact === "disruptive";
  const ready =
    risks.every((r) => acked.includes(r.id)) && (!disruptive || impactOK);
  const shownJob =
    jobId ?? (c?.status === "running" ? (c.job_id ?? undefined) : undefined);
  const info = impactInfo(c?.impact);

  return (
    <Dialog
      open={!!id}
      onOpenChange={close}
      wide
      title={c ? changeKinds[c.kind] : "Link change"}
      description={
        c ? (
          <>
            <span className="mono">{c.id}</span> · requested by {c.requested_by}{" "}
            · {fmtRelative(c.created_at)} · intent revision {c.intent_revision}
          </>
        ) : undefined
      }
      footer={
        pending && canManage && !shownJob ? (
          <>
            <Button
              variant="ghost"
              onClick={() => setRejecting(true)}
              disabled={approve.isPending}
            >
              <X className="size-3.5" /> Reject
            </Button>
            <Button
              variant="primary"
              onClick={() => approve.mutate()}
              loading={approve.isPending}
              disabled={!ready}
            >
              <Check className="size-3.5" /> Approve and apply
            </Button>
          </>
        ) : (
          <Button variant="primary" onClick={() => close(false)}>
            Close
          </Button>
        )
      }
    >
      {q.error && <ErrorBox error={q.error} />}
      {!c && !q.error && <Spinner />}
      {c && (
        <div className="space-y-4">
          <div className="flex flex-wrap items-center gap-2 text-[13px]">
            <ChangeStatusBadge status={c.status} />
            <ImpactBadge impact={c.impact} />
            {c.approved_by && (
              <span className="text-fg-muted">approved by {c.approved_by}</span>
            )}
            {c.finished_at && (
              <span className="text-fg-muted">
                finished {fmtTime(c.finished_at)}
              </span>
            )}
            {c.core_version_id != null && (
              <span className="text-fg-muted">
                recorded as core version {c.core_version_id} (History: one-click
                rollback)
              </span>
            )}
          </div>
          {pending && (
            <Callout
              tone={disruptive ? "warn" : "info"}
              title={`This change waits for you. Impact: ${info.word}`}
            >
              {info.explain} It was held here because{" "}
              {risks.length > 0
                ? "it touches this core's management address or transit, which only this core's administrator may approve."
                : "the link's policy says Ask me first."}{" "}
              Approving runs the core's normal deployment (written files,
              restarts, checks) with undo in History.
            </Callout>
          )}
          {c.error && (
            <Callout tone="err" title="Error">
              {c.error}
            </Callout>
          )}
          {c.draft_rebase === "conflict" && (
            <Callout tone="warn" title="Your draft was left untouched">
              {c.draft_rebase_why ||
                "Your core draft changes the data networks EasyIMS needs: keep EasyIMS's values or unlink."}
            </Callout>
          )}
          {shownJob ? (
            <DeployStep jobId={shownJob} onBack={() => setJobId(undefined)} />
          ) : (
            <>
              {plan ? (
                <PlanSummary
                  plan={plan}
                  diffs={
                    intent.data?.plan?.expect === plan.expect
                      ? intent.data.plan.files
                      : undefined
                  }
                />
              ) : c.kind === "restart_mobility" ? (
                <p className="text-[13px]">
                  Restarts {c.units.join(", ") || "the MME and AMF"}.
                </p>
              ) : null}
              {pending && canManage && (risks.length > 0 || disruptive) && (
                <section className="space-y-2 rounded-md border border-line p-3">
                  <h4 className="label-caps">Acknowledge</h4>
                  {risks.map((r) => (
                    <label
                      key={r.id}
                      className="flex items-start gap-2 text-[13px]"
                    >
                      <input
                        type="checkbox"
                        className="mt-0.5"
                        checked={acked.includes(r.id)}
                        onChange={(e) =>
                          setAcked(
                            e.target.checked
                              ? [...acked, r.id]
                              : acked.filter((x) => x !== r.id),
                          )
                        }
                      />
                      <span>
                        {r.message}{" "}
                        <span className="mono text-[11.5px] text-fg-subtle">
                          ({r.id})
                        </span>
                      </span>
                    </label>
                  ))}
                  {disruptive && (
                    <label className="flex items-start gap-2 text-[13px]">
                      <input
                        type="checkbox"
                        className="mt-0.5"
                        checked={impactOK}
                        onChange={(e) => setImpactOK(e.target.checked)}
                      />
                      <span>
                        I understand that every data session through the
                        restarted functions drops and phones reconnect.
                      </span>
                    </label>
                  )}
                  {risks.length > 0 && (
                    <p className="text-[12px] text-fg-muted">
                      A network change is confirmed from this browser within 3
                      minutes after it applies, or the core rolls it back.
                    </p>
                  )}
                </section>
              )}
              {c.job_id != null && (
                <Link
                  to="/jobs/$id"
                  params={{ id: String(c.job_id) }}
                  className="text-[12.5px] text-accent hover:underline"
                >
                  Job {c.job_id}: full log and file diffs →
                </Link>
              )}
            </>
          )}
          <ErrorBox error={approve.error} />
        </div>
      )}
      <Confirm
        open={rejecting}
        onOpenChange={setRejecting}
        title="Reject EasyIMS's change?"
        confirmLabel="Reject"
        danger
        loading={reject.isPending}
        onConfirm={() => reject.mutate()}
      >
        Nothing is applied. EasyIMS sees the rejection on its next sync and
        keeps its own settings; the link shows out of step until EasyIMS sends a
        plan you approve, or you take the settings over locally.
        <ErrorBox error={reject.error} className="mt-2" />
      </Confirm>
    </Dialog>
  );
}
